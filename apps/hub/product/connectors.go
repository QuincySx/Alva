package product

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/imbridge"
)

const connectorStoreVersion = 1

type connectorStoreFile struct {
	Version    int               `json:"version"`
	Connectors []hub.IMConnector `json:"connectors,omitempty"`
	Revoked    []hub.IMConnector `json:"revoked,omitempty"`
}

// ConnectorService manages global IM connectors (Feishu/Telegram) and their
// downstream route bindings with atomic JSON persistence, clone isolation,
// live imbridge.Router synchronization, and fail-closed revocation cascade.
type ConnectorService struct {
	mu         sync.RWMutex
	path       string
	connectors map[string]hub.IMConnector
	revoked    map[string]hub.IMConnector
	router     *imbridge.Router
	nowFn      func() time.Time
}

// NewConnectorService opens a file-backed ConnectorService at path (usually
// `<hubDataDir>/connectors.json`). An empty path runs purely in memory.
func NewConnectorService(path string) (*ConnectorService, error) {
	s := &ConnectorService{
		path:       strings.TrimSpace(path),
		connectors: make(map[string]hub.IMConnector),
		revoked:    make(map[string]hub.IMConnector),
		nowFn:      time.Now,
	}
	if s.path != "" {
		if err := s.loadFromDisk(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *ConnectorService) loadFromDisk() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read connectors store: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	var payload connectorStoreFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("decode connectors store: %w", err)
	}
	for _, entry := range payload.Connectors {
		clean := entry.Normalize().StripSecrets()
		if clean.ID == "" {
			return errors.New("invalid persisted connector: missing id")
		}
		if _, dup := s.connectors[clean.ID]; dup {
			return fmt.Errorf("duplicate persisted connector id %q", clean.ID)
		}
		if err := clean.Validate(); err != nil {
			return fmt.Errorf("invalid persisted connector %q: %w", clean.ID, err)
		}
		if clean.Enabled {
			if err := s.checkChatConflictsLocked(clean); err != nil {
				return fmt.Errorf("persisted connector %q conflict: %w", clean.ID, err)
			}
		}
		s.connectors[clean.ID] = clean
	}
	for _, entry := range payload.Revoked {
		clean := entry.Normalize().StripSecrets()
		if clean.ID == "" {
			return errors.New("invalid persisted revoked connector: missing id")
		}
		if _, dup := s.revoked[clean.ID]; dup {
			return fmt.Errorf("duplicate persisted revoked connector id %q", clean.ID)
		}
		if _, overlap := s.connectors[clean.ID]; overlap {
			return fmt.Errorf("persisted connector id %q appears in both active and revoked lists", clean.ID)
		}
		clean.Enabled = false
		clean.Revoked = true
		s.revoked[clean.ID] = clean
	}
	return nil
}

func (s *ConnectorService) persistLocked() error {
	if s.path == "" {
		return nil
	}
	payload := connectorStoreFile{
		Version:    connectorStoreVersion,
		Connectors: s.sortedConnectorsLocked(s.connectors),
		Revoked:    s.sortedConnectorsLocked(s.revoked),
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("encode connectors store: %w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create connectors directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".connectors-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp connectors file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("replace connectors store: %w", err)
	}
	cleanup = false
	return nil
}

func (s *ConnectorService) sortedConnectorsLocked(src map[string]hub.IMConnector) []hub.IMConnector {
	if len(src) == 0 {
		return nil
	}
	out := make([]hub.IMConnector, 0, len(src))
	for _, c := range src {
		out = append(out, c.StripSecrets())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// List returns defensive deep clones of all non-deleted global IM connectors.
func (s *ConnectorService) List() []hub.IMConnector {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sortedConnectorsLocked(s.connectors)
}

// Get returns a defensive deep clone of the named connector or hub.ErrNotFound.
func (s *ConnectorService) Get(id string) (hub.IMConnector, error) {
	if s == nil {
		return hub.IMConnector{}, hub.ErrNotFound
	}
	key := strings.TrimSpace(id)
	if key == "" {
		return hub.IMConnector{}, hub.ErrNotFound
	}
	s.mu.RLock()
	c, ok := s.connectors[key]
	s.mu.RUnlock()
	if !ok {
		return hub.IMConnector{}, hub.ErrNotFound
	}
	return c.StripSecrets(), nil
}

// Save creates or updates a global IM connector after strict validation and
// Fail-Closed verification. Raw secret fields are stripped and never persisted.
func (s *ConnectorService) Save(connector hub.IMConnector) (hub.IMConnector, error) {
	if s == nil {
		return hub.IMConnector{}, errors.New("connector service unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	clean := connector.Normalize().StripSecrets()
	if clean.ID == "" {
		id, err := newConnectorID("im_")
		if err != nil {
			return hub.IMConnector{}, err
		}
		clean.ID = id
	}
	if _, wasRevoked := s.revoked[clean.ID]; wasRevoked {
		return hub.IMConnector{}, &hub.ConnectorUnavailableError{
			ConnectorID: clean.ID,
			Status:      hub.ConnectorStatusRevoked,
			Detail:      "deleted connector id cannot be reused",
		}
	}
	for i := range clean.Bindings {
		if clean.Bindings[i].ID == "" {
			bid, err := newConnectorID("bind_")
			if err != nil {
				return hub.IMConnector{}, err
			}
			clean.Bindings[i].ID = bid
		}
	}
	if err := clean.Validate(); err != nil {
		return hub.IMConnector{}, err
	}
	if clean.Enabled {
		if err := s.checkChatConflictsLocked(clean); err != nil {
			return hub.IMConnector{}, err
		}
	}

	now := s.nowFn().Unix()
	prev, existed := s.connectors[clean.ID]
	if existed && prev.CreatedAt > 0 {
		clean.CreatedAt = prev.CreatedAt
	} else if clean.CreatedAt == 0 {
		clean.CreatedAt = now
	}
	clean.UpdatedAt = now

	s.connectors[clean.ID] = clean
	if err := s.persistLocked(); err != nil {
		if existed {
			s.connectors[clean.ID] = prev
		} else {
			delete(s.connectors, clean.ID)
		}
		return hub.IMConnector{}, err
	}
	if s.router != nil {
		if err := s.syncRouterLocked(s.router); err != nil {
			return clean.StripSecrets(), err
		}
	}
	return clean.StripSecrets(), nil
}

// SetEnabled toggles a connector's enabled state. Enabling enforces all
// Fail-Closed binding rules and rejects revoked connectors.
func (s *ConnectorService) SetEnabled(id string, enabled bool) (hub.IMConnector, error) {
	if s == nil {
		return hub.IMConnector{}, errors.New("connector service unavailable")
	}
	key := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, wasRevoked := s.revoked[key]; wasRevoked {
		return hub.IMConnector{}, &hub.ConnectorUnavailableError{
			ConnectorID: key,
			Status:      hub.ConnectorStatusRevoked,
		}
	}
	prev, ok := s.connectors[key]
	if !ok {
		return hub.IMConnector{}, hub.ErrNotFound
	}
	if prev.Revoked && enabled {
		return hub.IMConnector{}, &hub.ConnectorUnavailableError{
			ConnectorID: key,
			Status:      hub.ConnectorStatusRevoked,
		}
	}
	next := prev.Clone()
	next.Enabled = enabled
	if err := next.Validate(); err != nil {
		return hub.IMConnector{}, err
	}
	if next.Enabled {
		if err := s.checkChatConflictsLocked(next); err != nil {
			return hub.IMConnector{}, err
		}
	}
	next.UpdatedAt = s.nowFn().Unix()

	s.connectors[key] = next
	if err := s.persistLocked(); err != nil {
		s.connectors[key] = prev
		return hub.IMConnector{}, err
	}
	if s.router != nil {
		if err := s.syncRouterLocked(s.router); err != nil {
			return next.StripSecrets(), err
		}
	}
	return next.StripSecrets(), nil
}

// Delete removes a global IM connector from active configuration and records a
// revocation tombstone so downstream consumers observe ConnectorStatusRevoked
// and fail closed with hub.ErrConnectorUnavailable.
func (s *ConnectorService) Delete(id string) error {
	if s == nil {
		return errors.New("connector service unavailable")
	}
	key := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()

	prev, ok := s.connectors[key]
	if !ok {
		return hub.ErrNotFound
	}
	tombstone := prev.StripSecrets()
	tombstone.Enabled = false
	tombstone.Revoked = true
	tombstone.UpdatedAt = s.nowFn().Unix()

	delete(s.connectors, key)
	s.revoked[key] = tombstone
	if err := s.persistLocked(); err != nil {
		s.connectors[key] = prev
		delete(s.revoked, key)
		return err
	}
	if s.router != nil {
		if err := s.syncRouterLocked(s.router); err != nil {
			return err
		}
	}
	return nil
}

// ResolveBinding checks the exact global connector + chatID route binding.
// It NEVER falls back to another connector: disabled, revoked/deleted, or
// missing connectors return an explicit status and typed hub.ErrConnectorUnavailable.
func (s *ConnectorService) ResolveBinding(connectorID, chatID string) (hub.ResolvedConnectorBinding, error) {
	cid := strings.TrimSpace(connectorID)
	chat := strings.TrimSpace(chatID)
	if s == nil || cid == "" {
		return hub.ResolvedConnectorBinding{
				ConnectorID: cid,
				Status:      hub.ConnectorStatusMissing,
			}, &hub.ConnectorUnavailableError{
				ConnectorID: cid,
				Status:      hub.ConnectorStatusMissing,
			}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	if c, ok := s.connectors[cid]; ok {
		binding, found := findConnectorBindingByChat(c, chat)
		resolved := hub.ResolvedConnectorBinding{
			ConnectorID:   c.ID,
			ConnectorName: c.Name,
			Platform:      c.Platform,
			Status:        c.Status(),
			Binding:       binding.Clone(),
		}
		if c.Revoked {
			return resolved, &hub.ConnectorUnavailableError{ConnectorID: c.ID, Status: hub.ConnectorStatusRevoked}
		}
		if !c.Enabled {
			return resolved, &hub.ConnectorUnavailableError{ConnectorID: c.ID, Status: hub.ConnectorStatusDisabled}
		}
		if !found {
			resolved.Status = hub.ConnectorStatusMissing
			return resolved, &hub.ConnectorUnavailableError{
				ConnectorID: c.ID,
				Status:      hub.ConnectorStatusMissing,
				Detail:      fmt.Sprintf("chat %q is not bound", chat),
			}
		}
		return resolved, nil
	}

	if rev, ok := s.revoked[cid]; ok {
		binding, _ := findConnectorBindingByChat(rev, chat)
		return hub.ResolvedConnectorBinding{
				ConnectorID:   rev.ID,
				ConnectorName: rev.Name,
				Platform:      rev.Platform,
				Status:        hub.ConnectorStatusRevoked,
				Binding:       binding.Clone(),
			}, &hub.ConnectorUnavailableError{
				ConnectorID: rev.ID,
				Status:      hub.ConnectorStatusRevoked,
			}
	}

	return hub.ResolvedConnectorBinding{
			ConnectorID: cid,
			Status:      hub.ConnectorStatusMissing,
		}, &hub.ConnectorUnavailableError{
			ConnectorID: cid,
			Status:      hub.ConnectorStatusMissing,
		}
}

// BindingsForTarget returns every binding targeting (targetKind, targetID)
// together with its owning global connector's explicit status (Active,
// Disabled, or Revoked). When any bound connector is disabled or revoked, it
// returns the full status list alongside typed hub.ErrConnectorUnavailable so
// downstream consumers fail closed rather than silently falling back.
func (s *ConnectorService) BindingsForTarget(targetKind, targetID string) ([]hub.ResolvedConnectorBinding, error) {
	if s == nil {
		return nil, nil
	}
	kind := strings.ToLower(strings.TrimSpace(targetKind))
	id := strings.TrimSpace(targetID)
	if kind == "" || id == "" {
		return nil, nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var (
		results      []hub.ResolvedConnectorBinding
		unavailable  *hub.ConnectorUnavailableError
	)
	collect := func(src map[string]hub.IMConnector) {
		for _, c := range s.sortedConnectorsLocked(src) {
			status := c.Status()
			for _, b := range c.Bindings {
				if b.TargetKind != kind || b.TargetID != id {
					continue
				}
				results = append(results, hub.ResolvedConnectorBinding{
					ConnectorID:   c.ID,
					ConnectorName: c.Name,
					Platform:      c.Platform,
					Status:        status,
					Binding:       b.Clone(),
				})
				if status != hub.ConnectorStatusActive && unavailable == nil {
					unavailable = &hub.ConnectorUnavailableError{
						ConnectorID: c.ID,
						Status:      status,
					}
				}
			}
		}
	}
	collect(s.connectors)
	collect(s.revoked)

	if unavailable != nil {
		return results, unavailable
	}
	return results, nil
}

// AttachRouter binds a live imbridge.Router to stay synchronized whenever
// connectors are saved, toggled, or deleted, and performs an initial sync.
func (s *ConnectorService) AttachRouter(router *imbridge.Router) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.router = router
	if router == nil {
		return nil
	}
	return s.syncRouterLocked(router)
}

// SyncRouter pushes all active bindings from enabled, non-revoked connectors
// into router and removes disabled/deleted bindings. When no active bindings
// remain, the router is switched OFF (zero inbound routing or network I/O).
func (s *ConnectorService) SyncRouter(router *imbridge.Router) error {
	if s == nil || router == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.syncRouterLocked(router)
}

func (s *ConnectorService) syncRouterLocked(router *imbridge.Router) error {
	if router == nil {
		return nil
	}
	var active []imbridge.ChannelBinding
	for _, c := range s.sortedConnectorsLocked(s.connectors) {
		if !c.Enabled || c.Revoked {
			continue
		}
		for _, b := range c.Bindings {
			active = append(active, imbridge.ChannelBinding{
				ConnectorID:    c.ID,
				Platform:       c.Platform,
				ChatID:         b.ChatID,
				TargetKind:     b.TargetKind,
				TargetID:       b.TargetID,
				Workspace:      b.Workspace,
				CustomPrompt:   b.CustomPrompt,
				OwnerID:        b.OwnerID,
				AllowedSenders: append([]string(nil), b.AllowedSenders...),
				ReplyOnMention: b.ReplyOnMention,
				DraftOnly:      b.DraftOnly,
			})
		}
	}
	if err := router.ReplaceBindings(active); err != nil {
		return err
	}
	router.SetEnabled(len(active) > 0)
	return nil
}

// Close detaches and disables any attached imbridge.Router during Hub shutdown.
func (s *ConnectorService) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	router := s.router
	s.router = nil
	s.mu.Unlock()
	if router != nil {
		router.SetEnabled(false)
		_ = router.ReplaceBindings(nil)
	}
	return nil
}

func (s *ConnectorService) checkChatConflictsLocked(candidate hub.IMConnector) error {
	for id, other := range s.connectors {
		if id == candidate.ID || !other.Enabled || other.Revoked || other.Platform != candidate.Platform {
			continue
		}
		for _, cb := range candidate.Bindings {
			for _, ob := range other.Bindings {
				if cb.ChatID == ob.ChatID {
					return fmt.Errorf("chat %q on %s is already bound by enabled connector %q", cb.ChatID, candidate.Platform, other.Name)
				}
			}
		}
	}
	return nil
}

func findConnectorBindingByChat(c hub.IMConnector, chatID string) (hub.ConnectorRouteBinding, bool) {
	for _, b := range c.Bindings {
		if b.ChatID == chatID {
			return b, true
		}
	}
	return hub.ConnectorRouteBinding{}, false
}

func newConnectorID(prefix string) (string, error) {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate connector id: %w", err)
	}
	return prefix + hex.EncodeToString(buf[:]), nil
}
