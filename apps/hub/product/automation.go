package product

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

type automationAuthPinStore interface {
	SetAutomationEnabledWithAuthFingerprint(ctx context.Context, owner, id string, revision uint64, enabled, approved bool, authFP string) (hub.Automation, error)
}

// AutomationCoordinatorDependencies explicitly supplies the narrow storage,
// route validation, authorization-fingerprint and Turn admission ports needed
// by ordinary Session automations without coupling the scheduler to HubService.
type AutomationCoordinatorDependencies struct {
	Store           hub.AutomationStore
	ValidateRoute   func(hub.Target) bool
	AuthFingerprint func(context.Context, hub.Target) (string, error)
	StartAutomation func(owner, admission context.Context, tick hub.AutomationTick, at int64) (string, <-chan error, error)
}

type AutomationCoordinator struct {
	Store           hub.AutomationStore
	validateRoute   func(hub.Target) bool
	authFingerprint func(context.Context, hub.Target) (string, error)
	startAutomation func(owner, admission context.Context, tick hub.AutomationTick, at int64) (string, <-chan error, error)
	mu              sync.Mutex
	gate            chan struct{}
	owner           context.Context
	cancel          context.CancelFunc
	exited          chan struct{}
	approvedAuthFP  map[string]string
	closed          bool
	problem         bool
}

func NewAutomationCoordinator(deps AutomationCoordinatorDependencies) (*AutomationCoordinator, error) {
	if deps.Store == nil || deps.ValidateRoute == nil || deps.StartAutomation == nil {
		return nil, errors.New("automation store, route validator and execution starter required")
	}
	owner, cancel := context.WithCancel(context.Background())
	return &AutomationCoordinator{
		Store:           deps.Store,
		validateRoute:   deps.ValidateRoute,
		authFingerprint: deps.AuthFingerprint,
		startAutomation: deps.StartAutomation,
		gate:            make(chan struct{}, 1),
		owner:           owner,
		cancel:          cancel,
		approvedAuthFP:  make(map[string]string),
	}, nil
}

func newAutomationCoordinator(service *HubService, store hub.AutomationStore) *AutomationCoordinator {
	coord, err := NewAutomationCoordinator(AutomationCoordinatorDependencies{
		Store:           store,
		ValidateRoute:   service.configuredAutomationRoute,
		AuthFingerprint: service.automationAuthFingerprint,
		StartAutomation: service.Runtime.StartAutomation,
	})
	if err != nil {
		panic(err)
	}
	return coord
}

func (a *AutomationCoordinator) recordAuthFingerprint(id, fp string) {
	a.mu.Lock()
	if a.approvedAuthFP == nil {
		a.approvedAuthFP = make(map[string]string)
	}
	if fp == "" {
		delete(a.approvedAuthFP, id)
	} else {
		a.approvedAuthFP[id] = fp
	}
	a.mu.Unlock()
}

func (a *AutomationCoordinator) approvedFingerprint(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.approvedAuthFP[id]
}

// automationAuthFingerprint computes a connection authorization fingerprint over
// protocol, resolved endpoint, auth mode, key count, and sorted header names so
// cosmetic renames survive while endpoint/protocol/auth/header changes pause.
func (s *HubService) automationAuthFingerprint(ctx context.Context, target hub.Target) (string, error) {
	if !IsConnectionTarget(target) {
		return "", nil
	}
	if s == nil || s.Connections == nil {
		return "", errors.New("model connection service is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for _, c := range s.Connections.Snapshot() {
		for _, m := range c.Models {
			if !matchesConnectionModel(c, m, target) {
				continue
			}
			if !c.Enabled || !m.Enabled {
				return "", errors.New("model connection or model is disabled")
			}
			proto, ep := c.ResolveModelEndpoint(m)
			if target.ProviderID != proto {
				return "", errors.New("model connection protocol changed")
			}
			// Include masked KeyHints so same-count credential replacements change
			// the fingerprint while cosmetic renames (which bump Revision) survive.
			base := hub.ConnectionAuthorizationFingerprint(proto, ep, 0, c.HeaderNames)
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%t\x00%d\x00%s", base, c.Auth, c.HasAPIKey, len(c.KeyHints), strings.Join(c.KeyHints, "\x1f"))))
			return hex.EncodeToString(sum[:]), nil
		}
	}
	return "", errors.New("saved model connection route changed or was deleted")
}

func (a *AutomationCoordinator) verifyAuthFingerprint(ctx context.Context, config hub.Automation) bool {
	if !IsConnectionTarget(config.Target) {
		return true
	}
	if a.authFingerprint == nil {
		return false
	}
	approvedFP := config.ApprovedAuthFingerprint
	if approvedFP == "" {
		approvedFP = a.approvedFingerprint(config.ID)
	}
	// Fail closed if an enabled connection-backed automation has no persisted/recorded fingerprint.
	if approvedFP == "" {
		return false
	}
	currentFP, err := a.authFingerprint(ctx, config.Target)
	if err != nil {
		return false
	}
	return currentFP == approvedFP
}

// Start is an explicit application-owner action, not a side effect of Open,
// settings reads or HTTP observers. A restart first moves idle due times a full
// interval forward in the store; this timer never catches up missed intervals.
func (a *AutomationCoordinator) Start() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return errors.New("automation owner is closed")
	}
	if a.exited != nil {
		return nil
	}
	ctx := a.owner
	a.exited = make(chan struct{})
	go func() {
		defer close(a.exited)
		timer := time.NewTicker(15 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				query, stop := context.WithTimeout(ctx, 10*time.Second)
				err := a.Tick(query, time.Now().UTC().UnixMilli())
				stop()
				if err != nil && ctx.Err() == nil {
					a.mu.Lock()
					a.problem = true
					a.mu.Unlock()
				}
			}
		}
	}()
	return nil
}

func (a *AutomationCoordinator) HasError() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.problem }

// Tick consumes only a bounded read-only candidate index. Admission is still
// atomic with the ordinary Turn in the store, and a caller cannot supply the
// prompt, native ID, route or a fabricated delivery outcome.
func (a *AutomationCoordinator) Tick(ctx context.Context, at int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The application owner's cancellation propagates synchronously to the
	// actual DB claim, not via an asynchronously scheduled AfterFunc window.
	admission, cancel := context.WithCancel(a.owner)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	ctx = admission
	select {
	case a.gate <- struct{}{}:
		defer func() { <-a.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return errors.New("automation owner is closed")
	}
	ticks, err := a.Store.DueAutomations(ctx, at)
	if err != nil {
		return err
	}
	for _, tick := range ticks {
		if err := ctx.Err(); err != nil {
			return err
		}
		config, err := a.Store.Automation(ctx, tick.SessionID, tick.ID)
		if err != nil {
			return err
		}
		if !a.validateRoute(config.Target) || !a.verifyAuthFingerprint(ctx, config) {
			if err := a.Store.PauseInvalidAutomation(ctx, tick); err != nil && !errors.Is(err, hub.ErrAutomationStale) {
				return err
			}
			continue
		}
		// A request timeout/detach is not the execution owner. Runtime.Close
		// remains responsible for admitted ordinary Turns on app shutdown.
		if err := ctx.Err(); err != nil {
			return err
		}
		_, _, err = a.startAutomation(context.Background(), ctx, tick, at)
		if errors.Is(err, hub.ErrSessionBusy) || errors.Is(err, hub.ErrRuntimeCapacity) {
			err = a.Store.SkipBusyAutomation(ctx, tick, at)
		}
		if err == nil || errors.Is(err, hub.ErrAutomationStale) || errors.Is(err, hub.ErrAutomationSkipped) || errors.Is(err, hub.ErrAutomationRouteChanged) {
			continue
		}
		pauseErr := a.Store.PauseInvalidAutomation(ctx, tick)
		if errors.Is(pauseErr, hub.ErrAutomationStale) {
			pauseErr = nil
		}
		if pauseErr != nil {
			return errors.Join(err, pauseErr)
		}
	}
	return nil
}

// Close stops only the timer/admission seam; it does not synthesize Stop on a
// current Turn. Application.Close runs this concurrently with Runtime.Close in
// Phase 1 so a slow owner cannot starve other pending shutdowns (guarded by
// TestApplicationCloseConcurrentPhase1DoesNotStarvePendingOwners).
func (a *AutomationCoordinator) Close(ctx context.Context) error {
	a.mu.Lock()
	a.closed = true
	if a.cancel != nil {
		a.cancel()
	}
	exited := a.exited
	a.mu.Unlock()
	if exited != nil {
		select {
		case <-exited:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case a.gate <- struct{}{}:
		<-a.gate
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *HubService) configuredAutomationRoute(target hub.Target) bool {
	return s.ValidateTarget(target) == nil
}

func (s *HubService) SetAutomationEnabled(ctx context.Context, owner, id string, revision uint64, enabled, approved bool) (hub.Automation, error) {
	if s.Automations == nil {
		return hub.Automation{}, errors.New("durable automation service unavailable")
	}
	var authFP string
	if enabled {
		if !approved {
			return hub.Automation{}, errors.New("automation account/billing route requires explicit approval")
		}
		config, err := s.Automations.Store.Automation(ctx, owner, id)
		if err != nil {
			return hub.Automation{}, err
		}
		if !s.configuredAutomationRoute(config.Target) {
			return hub.Automation{}, errors.New("automation target is not an actually configured model/account route")
		}
		if IsConnectionTarget(config.Target) {
			if s.Connections == nil {
				return hub.Automation{}, errors.New("model connection service is unavailable")
			}
			authFP, err = s.automationAuthFingerprint(ctx, config.Target)
			if err != nil {
				return hub.Automation{}, err
			}
			if authFP == "" {
				return hub.Automation{}, errors.New("automation connection fingerprint unavailable")
			}
		}
	}
	var (
		updated hub.Automation
		err     error
	)
	if pinStore, ok := s.Automations.Store.(automationAuthPinStore); ok {
		updated, err = pinStore.SetAutomationEnabledWithAuthFingerprint(ctx, owner, id, revision, enabled, approved, authFP)
	} else {
		updated, err = s.Automations.Store.SetAutomationEnabled(ctx, owner, id, revision, enabled, approved)
	}
	if err != nil {
		return hub.Automation{}, err
	}
	if enabled {
		s.Automations.recordAuthFingerprint(id, authFP)
	} else {
		s.Automations.recordAuthFingerprint(id, "")
	}
	return updated, nil
}
