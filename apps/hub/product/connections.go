package product

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/platform/storage"
)

// DeveloperConnectionTargetID identifies the same saved model in Connections
// and in the developer target list without exposing the endpoint or credentials.
func DeveloperConnectionTargetID(target hub.Target) string {
	sum := sha256.Sum256([]byte(hub.RouteKey(target)))
	return "connection-" + hex.EncodeToString(sum[:26])
}

type ConnectionsService struct {
	store      hub.ConnectionsStore
	owner      serialOwner
	mu         sync.RWMutex
	current    []hub.ModelConnection
	generation uint64
	modelPrefs hub.ModelPreferencesSnapshot
	tests      map[string]connectionTestRecord
}

type connectionTestRecord struct {
	test     hub.ConnectionTest
	revision uint64
}

type connectionStorageError struct {
	operation string
	cause     error
}

func (e connectionStorageError) Error() string {
	return e.operation + " model connection storage failed"
}
func (e connectionStorageError) Unwrap() error { return e.cause }
func connectionError(operation string, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, hub.ErrConnectionConflict):
		return hub.ErrConnectionConflict
	case errors.Is(err, hub.ErrConnectionCreationConflict):
		return hub.ErrConnectionCreationConflict
	case errors.Is(err, hub.ErrModelPreferenceConflict):
		return hub.ErrModelPreferenceConflict
	case errors.Is(err, hub.ErrNotFound):
		return hub.ErrNotFound
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	}
	return connectionStorageError{operation, err}
}

func NewConnectionsService(ctx context.Context, store hub.ConnectionsStore) (*ConnectionsService, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if storage.Missing(store) {
		return nil, errors.New("application model connection storage required")
	}
	value, err := store.Connections(ctx)
	if err != nil {
		return nil, connectionError("read", err)
	}
	prefs, err := store.ModelPreferences(ctx)
	if err != nil {
		return nil, connectionError("read model preferences", err)
	}
	if err = prefs.Validate(); err != nil {
		return nil, err
	}
	s := &ConnectionsService{store: store, owner: newSerialOwner(storage.ErrClosed)}
	s.modelPrefs = prefs.Clone()
	s.tests = map[string]connectionTestRecord{}
	if tests, ok := store.(hub.ConnectionTestStore); ok && !storage.Missing(tests) {
		for _, c := range value {
			test, revision, found, loadErr := tests.LoadConnectionTest(ctx, c.ID)
			if loadErr != nil {
				return nil, connectionError("read connection test", loadErr)
			}
			if found {
				s.tests[c.ID] = connectionTestRecord{test, revision}
			}
		}
	}
	if err = s.publish(value); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *ConnectionsService) Snapshot() []hub.ModelConnection {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneConnections(s.current)
}

// SnapshotAfter returns the current redacted snapshot and its publication
// generation. If generation is current, no copy is made and the snapshot is
// nil. Pass zero for the initial snapshot, including an empty catalog.
func (s *ConnectionsService) SnapshotAfter(generation uint64) ([]hub.ModelConnection, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if generation == s.generation {
		return nil, s.generation
	}
	return cloneConnections(s.current), s.generation
}

func cloneConnections(value []hub.ModelConnection) []hub.ModelConnection {
	out := make([]hub.ModelConnection, len(value))
	for i, c := range value {
		out[i] = c.Clone()
	}
	return out
}
func (s *ConnectionsService) Connection(id string) (hub.ModelConnection, bool) {
	for _, c := range s.Snapshot() {
		if c.ID == id {
			return c, true
		}
	}
	return hub.ModelConnection{}, false
}
func (s *ConnectionsService) publish(value []hub.ModelConnection) error {
	if len(value) > 128 {
		return errors.New("connection store returned too many entries")
	}
	seen := map[string]bool{}
	for _, c := range value {
		if c.Validate() != nil || seen[c.ID] {
			return errors.New("connection store returned an invalid snapshot")
		}
		seen[c.ID] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, previous := range s.current {
		for _, next := range value {
			if previous.ID == next.ID && next.Revision < previous.Revision {
				return errors.New("connection store returned a stale snapshot")
			}
		}
	}
	s.current = cloneConnections(value)
	s.generation++
	return nil
}
func (s *ConnectionsService) Read(ctx context.Context) ([]hub.ModelConnection, error) {
	ctx, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer s.release()
	value, err := s.store.Connections(ctx)
	if err != nil {
		return nil, connectionError("read", err)
	}
	if err = s.publish(value); err != nil {
		return nil, err
	}
	return cloneConnections(value), nil
}
func connectionEdit(c hub.ModelConnection) hub.ConnectionUpdate {
	return hub.ConnectionUpdate{ID: c.ID, ExpectedRevision: c.Revision, Name: c.Name, Protocol: c.Protocol, Endpoint: c.Endpoint, CatalogURL: c.CatalogURL, ProxyURL: c.ProxyURL, Auth: c.Auth, Enabled: c.Enabled, Models: append([]hub.ConnectionModel(nil), c.Models...), ProviderOptions: c.ProviderOptions.Clone()}
}
func (s *ConnectionsService) Save(ctx context.Context, u hub.ConnectionUpdate) (hub.ModelConnection, error) {
	ctx, err := s.acquire(ctx)
	if err != nil {
		return hub.ModelConnection{}, err
	}
	defer s.release()
	return s.save(ctx, u)
}

// Create retains a caller-owned identity across uncertain commits. It never
// falls back to non-idempotent creation when the selected storage lacks the port.
func (s *ConnectionsService) Create(ctx context.Context, request hub.ConnectionCreate) (hub.ModelConnection, error) {
	if err := request.Validate(); err != nil {
		return hub.ModelConnection{}, err
	}
	store, ok := s.store.(hub.ConnectionCreationStore)
	if !ok || storage.Missing(store) {
		return hub.ModelConnection{}, errors.New("recoverable connection creation is unavailable for the selected storage")
	}
	ctx, err := s.acquire(ctx)
	if err != nil {
		return hub.ModelConnection{}, err
	}
	defer s.release()
	return s.saveWith(ctx, request.Update, func(ctx context.Context, _ hub.ConnectionUpdate) (hub.ModelConnection, error) {
		return store.CreateConnection(ctx, request)
	})
}

// ResolveCreation observes the exact original receipt and its current identity.
// It never matches names, recreates a deleted entry or retries a write.
func (s *ConnectionsService) ResolveCreation(ctx context.Context, requestID string) (hub.ConnectionCreationReceipt, error) {
	store, ok := s.store.(hub.ConnectionCreationStore)
	if !ok || storage.Missing(store) {
		return hub.ConnectionCreationReceipt{}, errors.New("connection creation recovery is unavailable for the selected storage")
	}
	ctx, err := s.acquire(ctx)
	if err != nil {
		return hub.ConnectionCreationReceipt{}, err
	}
	defer s.release()
	receipt, err := store.ConnectionCreation(ctx, requestID)
	if err != nil {
		return hub.ConnectionCreationReceipt{}, connectionError("resolve creation", err)
	}
	if err = receipt.Validate(); err != nil || receipt.RequestID != requestID {
		return hub.ConnectionCreationReceipt{}, errors.New("connection storage returned an invalid creation receipt")
	}
	values := s.Snapshot()
	out := values[:0]
	for _, value := range values {
		if value.ID != receipt.Created.ID {
			out = append(out, value)
		}
	}
	if receipt.Current != nil {
		out = append(out, receipt.Current.Clone())
	}
	if err = s.publish(out); err != nil {
		return hub.ConnectionCreationReceipt{}, err
	}
	return receipt.Clone(), nil
}

func (s *ConnectionsService) save(ctx context.Context, u hub.ConnectionUpdate) (hub.ModelConnection, error) {
	return s.saveWith(ctx, u, s.store.SaveConnection)
}

func (s *ConnectionsService) saveWith(ctx context.Context, u hub.ConnectionUpdate, commit func(context.Context, hub.ConnectionUpdate) (hub.ModelConnection, error)) (hub.ModelConnection, error) {
	var current hub.ModelConnection
	var secret hub.ConnectionSecrets
	var err error
	if u.ID != "" {
		var found bool
		current, found = s.Connection(u.ID)
		if !found {
			return hub.ModelConnection{}, hub.ErrNotFound
		}
		if current.Revision != u.ExpectedRevision {
			return hub.ModelConnection{}, hub.ErrConnectionConflict
		}
		secret, err = s.store.ConnectionSecrets(ctx, u.ID, u.ExpectedRevision)
		if err != nil {
			return hub.ModelConnection{}, connectionError("read", err)
		}
	} else {
		if u.ExpectedRevision != 0 {
			return hub.ModelConnection{}, hub.ErrConnectionConflict
		}
		current.ID = "connection-validation"
	}
	check := u
	if check.ID == "" {
		check.ID = current.ID
	}
	validated, secret, err := current.Apply(check, secret)
	if err != nil {
		return hub.ModelConnection{}, err
	}
	models := validated.Models
	if len(models) == 0 {
		models = []hub.ConnectionModel{{ID: "connection-validation"}}
	}
	for _, model := range models {
		proto, ep := validated.ResolveModelEndpoint(model)
		if _, err = provider.Build(provider.Kind(proto), provider.Config{Endpoint: ep, Model: model.ID, ProxyURL: validated.ProxyURL, APIKey: secret.APIKey, Headers: secret.Headers}); err != nil {
			return hub.ModelConnection{}, errors.New("model connection transport configuration is invalid")
		}
	}
	saved, err := commit(ctx, u)
	if err != nil {
		return hub.ModelConnection{}, connectionError("save", err)
	}
	if saved.Validate() != nil || saved.ID == "" || saved.Revision != validated.Revision || u.ID != "" && saved.ID != u.ID || !saved.SameConfiguration(validated) {
		return hub.ModelConnection{}, errors.New("connection store returned an invalid save receipt; reload before retrying")
	}
	values := s.Snapshot()
	replaced := false
	for i, c := range values {
		if c.ID == saved.ID {
			values[i] = saved
			replaced = true
			break
		}
	}
	if !replaced {
		values = append(values, saved)
	}
	if err = s.publish(values); err != nil {
		return hub.ModelConnection{}, err
	}
	return saved.Clone(), nil
}
func (s *ConnectionsService) SetEnabled(ctx context.Context, id string, expected uint64, enabled bool) (hub.ModelConnection, error) {
	ctx, err := s.acquire(ctx)
	if err != nil {
		return hub.ModelConnection{}, err
	}
	defer s.release()
	c, ok := s.Connection(id)
	if !ok {
		return hub.ModelConnection{}, hub.ErrNotFound
	}
	u := connectionEdit(c)
	u.ExpectedRevision = expected
	u.Enabled = enabled
	return s.save(ctx, u)
}
func (s *ConnectionsService) Delete(ctx context.Context, id string, expected uint64) error {
	ctx, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	if err = s.store.DeleteConnection(ctx, id, expected); err != nil {
		return connectionError("delete", err)
	}
	s.mu.Lock()
	delete(s.tests, id)
	s.mu.Unlock()
	values := s.Snapshot()
	out := values[:0]
	for _, c := range values {
		if c.ID != id {
			out = append(out, c)
		}
	}
	return s.publish(out)
}
func (s *ConnectionsService) Targets() []hub.Target {
	var targets []hub.Target
	for _, c := range s.Snapshot() {
		if c.Enabled {
			for _, m := range c.Models {
				if m.Enabled {
					targets = append(targets, c.Target(m))
				}
			}
		}
	}
	return targets
}

// ResolveTarget consumes the exact committed connection revision. Active attempts
// keep their immutable copy; later edits, disable or deletion affect the next attempt.
func (s *ConnectionsService) ResolveTarget(ctx context.Context, target hub.Target) (provider.Kind, provider.Config, bool, error) {
	resolved, err := s.ResolveTargetKeys(ctx, target)
	return resolved.Kind, resolved.Config, resolved.ImageCapable, err
}

// ResolvedTarget is one committed route recipe. Config carries the first API
// key; FallbackKeys are the remaining saved keys in use order, for a caller that
// chooses a key-relay policy (the provider constructor itself has none).
type ResolvedTarget struct {
	Revision                   uint64
	AudioCapable, VideoCapable bool
	Kind                       provider.Kind
	Config                     provider.Config
	ImageCapable               bool
	FallbackKeys               []string
	AuthorizationFingerprint   string
}

func matchesConnectionModel(c hub.ModelConnection, m hub.ConnectionModel, target hub.Target) bool {
	if target.EngineID != "alva" && !hub.ConnectionCompatibleEngine(c.EffectiveProtocol(m), target.EngineID) {
		return false
	}
	base := c.Target(m)
	base.EngineID = target.EngineID
	return hub.RouteKey(base) == hub.RouteKey(target)
}

// ResolveTargetKeys is ResolveTarget plus the remaining saved keys. Callers that
// need a single key (gateway, developer routes) keep using ResolveTarget.
func (s *ConnectionsService) ResolveTargetKeys(ctx context.Context, target hub.Target) (ResolvedTarget, error) {
	ctx, err := s.acquire(ctx)
	if err != nil {
		return ResolvedTarget{}, err
	}
	defer s.release()
	for _, c := range s.Snapshot() {
		for _, m := range c.Models {
			if !matchesConnectionModel(c, m, target) {
				continue
			}
			if !c.Enabled || !m.Enabled {
				return ResolvedTarget{}, errors.New("model connection or model is disabled")
			}
			proto, ep := c.ResolveModelEndpoint(m)
			if target.ProviderID != proto {
				return ResolvedTarget{}, errors.New("model connection protocol changed; select a current route")
			}
			secret, err := s.store.ConnectionSecrets(ctx, c.ID, c.Revision)
			if err != nil {
				return ResolvedTarget{}, connectionError("resolve", err)
			}
			// Revalidate private storage values using the shared pure edit policy.
			// The actual consumer constructs the provider once from this recipe.
			if _, secret, err = c.Apply(connectionEdit(c), secret); err != nil {
				return ResolvedTarget{}, errors.New("saved model connection configuration is invalid")
			}
			config := provider.Config{Endpoint: ep, Model: m.ID, ProxyURL: c.ProxyURL, APIKey: secret.APIKey, Headers: secret.Headers}
			if orProvider := c.ProviderOptions.OpenRouterRequestProvider(); orProvider != nil {
				config.ExtraBody = map[string]any{"provider": orProvider}
			}
			headerNames := make([]string, 0, len(secret.Headers))
			for name := range secret.Headers {
				headerNames = append(headerNames, name)
			}
			resolved := ResolvedTarget{
				Revision:     c.Revision,
				AudioCapable: c.SupportsInput(m, hub.MediaAudio), VideoCapable: c.SupportsInput(m, hub.MediaVideo),
				Kind:                     provider.Kind(proto),
				Config:                   config,
				ImageCapable:             m.ImageCapable,
				AuthorizationFingerprint: hub.ConnectionAuthorizationFingerprint(proto, ep, c.Revision, headerNames),
			}
			if keys := secret.Keys(); len(keys) > 1 {
				resolved.FallbackKeys = keys[1:]
			}
			return resolved, nil
		}
	}
	return ResolvedTarget{}, errors.New("saved model connection route changed or was deleted; select a current route")
}

// LastTest returns the last persisted catalog test of a saved connection and the
// revision it ran against. ok is false when none exists; a consumer shows it as
// current only while revision equals the connection's present revision.
func (s *ConnectionsService) LastTest(id string) (test hub.ConnectionTest, revision uint64, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	record, ok := s.tests[id]
	if !ok {
		return hub.ConnectionTest{}, 0, false
	}
	record.test.Keys = append([]hub.ConnectionKeyTest(nil), record.test.Keys...)
	return record.test, record.revision, true
}

// ResolveRoute revalidates a saved connection route against the newest
// connection: it must still exist, be enabled with the model enabled, and keep
// its protocol. Cosmetic edits and endpoint moves are followed, not refused.
func (s *ConnectionsService) ResolveRoute(ctx context.Context, target hub.Target) (hub.RouteFacts, error) {
	if !IsConnectionTarget(target) {
		return hub.RouteFacts{Target: target}, nil
	}
	if s == nil {
		return hub.RouteFacts{}, errors.New("model connection service is unavailable")
	}
	for _, c := range s.Snapshot() {
		for _, m := range c.Models {
			if !matchesConnectionModel(c, m, target) {
				continue
			}
			if !c.Enabled || !m.Enabled {
				return hub.RouteFacts{}, errors.New("model connection or model is disabled; select a current route")
			}
			if target.ProviderID != c.EffectiveProtocol(m) {
				return hub.RouteFacts{}, errors.New("model connection protocol changed; select a current route")
			}
			fresh := c.Target(m)
			fresh.EngineID = target.EngineID
			fresh.AutomaticAuthorized = target.AutomaticAuthorized
			fresh.RequiredCapabilities = append([]string(nil), target.RequiredCapabilities...)
			proto, ep := c.ResolveModelEndpoint(m)
			fp := hub.ConnectionAuthorizationFingerprint(proto, ep, c.Revision, c.HeaderNames)
			return hub.RouteFacts{Target: fresh, Revision: c.Revision, Endpoint: fresh.BillingRoute, AuthorizationFingerprint: fp}, nil
		}
	}
	return hub.RouteFacts{}, errors.New("saved model connection route was deleted or its model removed; select a current route")
}

// AuthorizationFingerprint returns the current security-relevant route
// fingerprint (protocol, resolved endpoint, credential revision, sorted header
// names) for a saved-connection target. Non-connection targets return "" and
// nil error so callers can distinguish connection drift from static routes.
func (s *ConnectionsService) AuthorizationFingerprint(ctx context.Context, target hub.Target) (string, error) {
	if !IsConnectionTarget(target) {
		return "", nil
	}
	if s == nil {
		return "", errors.New("model connection service is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for _, c := range s.Snapshot() {
		for _, m := range c.Models {
			if !matchesConnectionModel(c, m, target) {
				continue
			}
			if !c.Enabled || !m.Enabled {
				return "", errors.New("model connection or model is disabled; select a current route")
			}
			proto, ep := c.ResolveModelEndpoint(m)
			if target.ProviderID != proto {
				return "", errors.New("model connection protocol changed; select a current route")
			}
			return hub.ConnectionAuthorizationFingerprint(proto, ep, c.Revision, c.HeaderNames), nil
		}
	}
	return "", errors.New("saved model connection route changed or was deleted; select a current route")
}

// ContextWindow is the declared context window of an exact saved route: the
// catalog's explicit statement, else the operator's entry, else 0 (undeclared).
func (s *ConnectionsService) ContextWindow(target hub.Target) int {
	if s == nil {
		return 0
	}
	for _, c := range s.Snapshot() {
		for _, m := range c.Models {
			if matchesConnectionModel(c, m, target) {
				return m.DeclaredContextWindow()
			}
		}
	}
	return 0
}

// AvailableTargets is a cold observation of configured and committed dynamic
// routes, including user-enabled local engines and compatible external-engine
// routes over saved API connections.
func (s *HubService) AvailableTargets() []hub.Target {
	return s.RoutesWithBase(s.Targets)
}

// RoutesWithBase adds the currently committed accounts to the caller's
// immutable program routes, preserving the original billing target.
func (s *HubService) RoutesWithBase(base []hub.Target) []hub.Target {
	out := append([]hub.Target(nil), base...)
	var connTargets []hub.Target
	if s.Connections != nil {
		connTargets = s.Connections.Targets()
		out = append(out, connTargets...)
	}
	if s.LocalEngines != nil {
		activeVendors := s.LocalEngines.ActiveVendors()
		for _, t := range connTargets {
			for _, vendor := range activeVendors {
				if hub.ConnectionCompatibleEngine(t.ProviderID, vendor) {
					ext := t
					ext.EngineID = vendor
					out = append(out, ext)
				}
			}
		}
		out = append(out, s.LocalEngines.Targets()...)
	}
	return out
}
func IsConnectionTarget(target hub.Target) bool {
	return strings.HasPrefix(target.AccountSource, "connection:")
}

func (s *ConnectionsService) acquire(ctx context.Context) (context.Context, error) {
	return s.owner.acquire(ctx)
}
func (s *ConnectionsService) release()                        { s.owner.release() }
func (s *ConnectionsService) Close(ctx context.Context) error { return s.owner.close(ctx) }
