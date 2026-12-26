package product

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

const (
	// DefaultSchedulerMaxGlobal matches hub.Runtime's 64-run hard budget.
	DefaultSchedulerMaxGlobal = 64
	// DefaultInteractiveReserve keeps global slots available for interactive
	// user turns even when background Workers or Automations are busy.
	DefaultInteractiveReserve = 2
	// DefaultPerConnectionLimit caps concurrent requests on one saved connection.
	DefaultPerConnectionLimit = 3
	// DefaultPerEngineLimit caps concurrent subprocesses per external CLI engine.
	DefaultPerEngineLimit = 3

	// Cooldown bounds for HTTP 429 / 529 Retry-After tracking.
	MinCooldown     = 1 * time.Second
	DefaultCooldown = 5 * time.Second
	MaxCooldown     = 120 * time.Second
)

// CooldownTracker tracks per-(connectionID, keyIndex) rate-limit / overload
// cooldown windows without storing or exposing raw API keys.
type CooldownTracker struct {
	mu      sync.Mutex
	now     func() time.Time
	cooling map[cooldownKey]time.Time
}

type cooldownKey struct {
	connectionID string
	keyIndex     int
}

// CoolingKeyStatus is a read-only observation of one active cooldown window.
type CoolingKeyStatus struct {
	ConnectionID string    `json:"connection_id"`
	KeyIndex     int       `json:"key_index"`
	Until        time.Time `json:"until"`
}

// NewCooldownTracker creates an owned CooldownTracker backed by time.Now.
func NewCooldownTracker() *CooldownTracker {
	return NewCooldownTrackerWithClock(time.Now)
}

// NewCooldownTrackerWithClock creates an owned CooldownTracker with an
// explicit clock (for deterministic tests).
func NewCooldownTrackerWithClock(now func() time.Time) *CooldownTracker {
	if now == nil {
		now = time.Now
	}
	return &CooldownTracker{
		now:     now,
		cooling: make(map[cooldownKey]time.Time),
	}
}

func clampCooldown(d time.Duration) time.Duration {
	if d <= 0 {
		return DefaultCooldown
	}
	if d < MinCooldown {
		return MinCooldown
	}
	if d > MaxCooldown {
		return MaxCooldown
	}
	return d
}

// ParseRetryAfter parses an HTTP Retry-After header (delta-seconds or
// HTTP-date) and clamps valid values into [MinCooldown, MaxCooldown] (1s..120s).
// Empty or unparseable headers return 0.
func ParseRetryAfter(header string) time.Duration {
	return parseRetryAfterAt(header, time.Now())
}

// ParseRetryAfter parses an HTTP Retry-After header relative to the tracker's
// clock and clamps valid values into [1s, 120s]. Empty or invalid values return 0.
func (t *CooldownTracker) ParseRetryAfter(header string) time.Duration {
	now := time.Now()
	if t != nil && t.now != nil {
		now = t.now()
	}
	return parseRetryAfterAt(header, now)
}

func parseRetryAfterAt(header string, now time.Time) time.Duration {
	value := strings.TrimSpace(header)
	if value == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(value, 10, 64); err == nil {
		if secs <= 0 {
			return MinCooldown
		}
		if secs > int64(MaxCooldown/time.Second) {
			return MaxCooldown
		}
		d := time.Duration(secs) * time.Second
		if d < MinCooldown {
			return MinCooldown
		}
		return d
	}
	for _, layout := range []string{http.TimeFormat, time.RFC1123, time.RFC850, time.ANSIC} {
		if target, err := time.Parse(layout, value); err == nil {
			delta := target.Sub(now)
			if delta < MinCooldown {
				return MinCooldown
			}
			if delta > MaxCooldown {
				return MaxCooldown
			}
			return delta
		}
	}
	return 0
}

// RecordRateLimit records a 429/529 cooldown window for (connID, keyIdx),
// clamping retryAfter into [1s, 120s] (using DefaultCooldown when <= 0).
func (t *CooldownTracker) RecordRateLimit(connID string, keyIdx int, retryAfter time.Duration) {
	if t == nil || connID == "" || keyIdx < 0 {
		return
	}
	d := clampCooldown(retryAfter)
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.pruneExpiredLocked(now)
	k := cooldownKey{connectionID: connID, keyIndex: keyIdx}
	until := now.Add(d)
	if existing, ok := t.cooling[k]; !ok || until.After(existing) {
		t.cooling[k] = until
	}
}

// IsCoolingDown reports whether (connID, keyIdx) is currently cooling down.
func (t *CooldownTracker) IsCoolingDown(connID string, keyIdx int) bool {
	if t == nil || connID == "" || keyIdx < 0 {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	k := cooldownKey{connectionID: connID, keyIndex: keyIdx}
	until, ok := t.cooling[k]
	if !ok {
		return false
	}
	if !t.now().Before(until) {
		delete(t.cooling, k)
		return false
	}
	return true
}

// CooldownRemaining returns the remaining cooldown duration for (connID, keyIdx),
// or 0 if it is ready to use.
func (t *CooldownTracker) CooldownRemaining(connID string, keyIdx int) time.Duration {
	if t == nil || connID == "" || keyIdx < 0 {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	k := cooldownKey{connectionID: connID, keyIndex: keyIdx}
	until, ok := t.cooling[k]
	if !ok {
		return 0
	}
	now := t.now()
	if !now.Before(until) {
		delete(t.cooling, k)
		return 0
	}
	return until.Sub(now)
}

// PickKey selects the first non-cooling key index in [0, count) starting from
// startIdx. If all keys are currently cooling down, it returns the key whose
// cooldown expires soonest. Returns -1 when count <= 0.
func (t *CooldownTracker) PickKey(connID string, count, startIdx int) int {
	if count <= 0 {
		return -1
	}
	start := ((startIdx % count) + count) % count
	if t == nil || connID == "" {
		return start
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	soonestIdx := start
	var soonestUntil time.Time
	hasSoonest := false
	for offset := 0; offset < count; offset++ {
		idx := (start + offset) % count
		k := cooldownKey{connectionID: connID, keyIndex: idx}
		until, ok := t.cooling[k]
		if !ok || !now.Before(until) {
			if ok {
				delete(t.cooling, k)
			}
			return idx
		}
		if !hasSoonest || until.Before(soonestUntil) {
			soonestUntil = until
			soonestIdx = idx
			hasSoonest = true
		}
	}
	return soonestIdx
}

// CoolingKeys snapshots all currently active cooldown windows in deterministic order.
func (t *CooldownTracker) CoolingKeys() []CoolingKeyStatus {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.pruneExpiredLocked(now)
	if len(t.cooling) == 0 {
		return nil
	}
	out := make([]CoolingKeyStatus, 0, len(t.cooling))
	for k, until := range t.cooling {
		out = append(out, CoolingKeyStatus{
			ConnectionID: k.connectionID,
			KeyIndex:     k.keyIndex,
			Until:        until,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ConnectionID != out[j].ConnectionID {
			return out[i].ConnectionID < out[j].ConnectionID
		}
		return out[i].KeyIndex < out[j].KeyIndex
	})
	return out
}

func (t *CooldownTracker) pruneExpiredLocked(now time.Time) {
	for k, until := range t.cooling {
		if !now.Before(until) {
			delete(t.cooling, k)
		}
	}
}

// SchedulerConfig configures an owned AdmissionScheduler. Zero fields receive
// safe defaults (MaxGlobal=64, InteractiveReserve=2, PerConnectionLimit=3,
// PerEngineLimit=3).
type SchedulerConfig struct {
	MaxGlobal          int
	InteractiveReserve int
	PerConnectionLimit int
	PerEngineLimit     int
	Cooldown           *CooldownTracker
}

// SchedulerCaps records the effective concurrency caps of an AdmissionScheduler.
type SchedulerCaps struct {
	MaxGlobal          int `json:"max_global"`
	InteractiveReserve int `json:"interactive_reserve"`
	PerConnectionLimit int `json:"per_connection_limit"`
	PerEngineLimit     int `json:"per_engine_limit"`
}

// AdmissionRequest describes the capacity dimensions needed by one run.
type AdmissionRequest struct {
	ConnectionID string
	EngineID     string
	Background   bool
	NonBlocking  bool
}

// AdmissionPermit represents one acquired admission slot. Release is idempotent.
type AdmissionPermit struct {
	scheduler  *AdmissionScheduler
	connID     string
	engineID   string
	background bool
	released   bool
}

// Release frees the permit's slots and wakes any eligible FIFO waiters.
// Calling Release multiple times or on a nil permit is a safe no-op.
func (p *AdmissionPermit) Release() {
	if p == nil || p.scheduler == nil {
		return
	}
	p.scheduler.release(p)
}

// SchedulerSnapshot is a point-in-time read-only view of scheduler utilization.
type SchedulerSnapshot struct {
	ActiveGlobal       int                `json:"active_global"`
	ActiveBackground   int                `json:"active_background"`
	ActiveByConnection map[string]int     `json:"active_by_connection,omitempty"`
	ActiveByEngine     map[string]int     `json:"active_by_engine,omitempty"`
	Queued             int                `json:"queued"`
	CoolingKeys        []CoolingKeyStatus `json:"cooling_keys,omitempty"`
	Caps               SchedulerCaps      `json:"caps"`
}

type admissionWaiter struct {
	req     AdmissionRequest
	granted chan struct{}
	permit  *AdmissionPermit
}

// AdmissionScheduler enforces per-connection, per-CLI-engine, and global
// interactive-reserve concurrency caps with fair FIFO queueing and a shared
// CooldownTracker. Instances are owned per Application/HubService (no globals).
type AdmissionScheduler struct {
	mu               sync.Mutex
	caps             SchedulerCaps
	cooldown         *CooldownTracker
	activeGlobal     int
	activeBackground int
	activeByConn     map[string]int
	activeByEngine   map[string]int
	waiters          []*admissionWaiter
}

// NewAdmissionScheduler creates a new owned AdmissionScheduler.
func NewAdmissionScheduler(cfg SchedulerConfig) *AdmissionScheduler {
	if cfg.MaxGlobal <= 0 {
		cfg.MaxGlobal = DefaultSchedulerMaxGlobal
	}
	if cfg.InteractiveReserve < 0 {
		cfg.InteractiveReserve = 0
	} else if cfg.InteractiveReserve == 0 {
		cfg.InteractiveReserve = DefaultInteractiveReserve
	}
	if cfg.InteractiveReserve > cfg.MaxGlobal {
		cfg.InteractiveReserve = cfg.MaxGlobal
	}
	if cfg.PerConnectionLimit <= 0 {
		cfg.PerConnectionLimit = DefaultPerConnectionLimit
	}
	if cfg.PerEngineLimit <= 0 {
		cfg.PerEngineLimit = DefaultPerEngineLimit
	}
	cooldown := cfg.Cooldown
	if cooldown == nil {
		cooldown = NewCooldownTracker()
	}
	return &AdmissionScheduler{
		caps: SchedulerCaps{
			MaxGlobal:          cfg.MaxGlobal,
			InteractiveReserve: cfg.InteractiveReserve,
			PerConnectionLimit: cfg.PerConnectionLimit,
			PerEngineLimit:     cfg.PerEngineLimit,
		},
		cooldown:       cooldown,
		activeByConn:   make(map[string]int),
		activeByEngine: make(map[string]int),
	}
}

// Cooldown returns the scheduler's owned shared CooldownTracker.
func (s *AdmissionScheduler) Cooldown() *CooldownTracker {
	if s == nil {
		return nil
	}
	return s.cooldown
}

// isCLIEngine reports whether engineID is an external CLI engine subject to
// PerEngineLimit subprocess caps (native "alva" is governed by connection caps).
func isCLIEngine(engineID string) bool {
	return engineID != "" && engineID != "alva"
}

// Acquire waits in FIFO order (unless req.NonBlocking is true) for all required
// concurrency slots to become available, honoring ctx.Done() cancellation.
func (s *AdmissionScheduler) Acquire(ctx context.Context, req AdmissionRequest) (*AdmissionPermit, error) {
	if s == nil {
		return &AdmissionPermit{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req.ConnectionID = strings.TrimSpace(req.ConnectionID)
	req.EngineID = strings.TrimSpace(req.EngineID)

	s.mu.Lock()
	if s.canGrantLocked(req) && !s.hasEarlierConflictingWaiterLocked(req, len(s.waiters)) {
		permit := s.grantLocked(req)
		s.mu.Unlock()
		return permit, nil
	}
	if req.NonBlocking {
		s.mu.Unlock()
		return nil, hub.ErrRuntimeCapacity
	}
	w := &admissionWaiter{
		req:     req,
		granted: make(chan struct{}),
	}
	s.waiters = append(s.waiters, w)
	s.mu.Unlock()

	select {
	case <-w.granted:
		return w.permit, nil
	case <-ctx.Done():
		s.mu.Lock()
		if w.permit != nil {
			// A concurrent Release granted this waiter just as ctx cancelled:
			// hand the permit back immediately so no slot is leaked.
			s.releaseLocked(w.permit)
			s.mu.Unlock()
			return nil, ctx.Err()
		}
		for i, candidate := range s.waiters {
			if candidate == w {
				s.waiters = append(s.waiters[:i], s.waiters[i+1:]...)
				break
			}
		}
		s.dispatchWaitersLocked()
		s.mu.Unlock()
		return nil, ctx.Err()
	}
}

// AcquireAdmission adapts AdmissionScheduler to hub.AdmissionController.
func (s *AdmissionScheduler) AcquireAdmission(ctx context.Context, req hub.AdmissionRequest) (func(), error) {
	permit, err := s.Acquire(ctx, AdmissionRequest{
		ConnectionID: req.ConnectionID,
		EngineID:     req.EngineID,
		Background:   req.Background,
		NonBlocking:  req.NonBlocking,
	})
	if err != nil {
		return nil, err
	}
	return permit.Release, nil
}

// Snapshot returns a detached point-in-time summary of active slots, queued
// waiters, cooling keys, and effective caps.
func (s *AdmissionScheduler) Snapshot() SchedulerSnapshot {
	if s == nil {
		return SchedulerSnapshot{}
	}
	s.mu.Lock()
	snap := SchedulerSnapshot{
		ActiveGlobal:     s.activeGlobal,
		ActiveBackground: s.activeBackground,
		Queued:           len(s.waiters),
		Caps:             s.caps,
	}
	if len(s.activeByConn) > 0 {
		snap.ActiveByConnection = make(map[string]int, len(s.activeByConn))
		for k, v := range s.activeByConn {
			snap.ActiveByConnection[k] = v
		}
	}
	if len(s.activeByEngine) > 0 {
		snap.ActiveByEngine = make(map[string]int, len(s.activeByEngine))
		for k, v := range s.activeByEngine {
			snap.ActiveByEngine[k] = v
		}
	}
	s.mu.Unlock()
	snap.CoolingKeys = s.cooldown.CoolingKeys()
	return snap
}

func (s *AdmissionScheduler) release(p *AdmissionPermit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseLocked(p)
}

func (s *AdmissionScheduler) releaseLocked(p *AdmissionPermit) {
	if p == nil || p.released {
		return
	}
	p.released = true
	if s.activeGlobal > 0 {
		s.activeGlobal--
	}
	if p.background && s.activeBackground > 0 {
		s.activeBackground--
	}
	if p.connID != "" {
		if n := s.activeByConn[p.connID] - 1; n <= 0 {
			delete(s.activeByConn, p.connID)
		} else {
			s.activeByConn[p.connID] = n
		}
	}
	if isCLIEngine(p.engineID) {
		if n := s.activeByEngine[p.engineID] - 1; n <= 0 {
			delete(s.activeByEngine, p.engineID)
		} else {
			s.activeByEngine[p.engineID] = n
		}
	}
	s.dispatchWaitersLocked()
}

func (s *AdmissionScheduler) canGrantLocked(req AdmissionRequest) bool {
	if s.activeGlobal >= s.caps.MaxGlobal {
		return false
	}
	if req.Background && s.activeGlobal >= s.caps.MaxGlobal-s.caps.InteractiveReserve {
		return false
	}
	if req.ConnectionID != "" && s.activeByConn[req.ConnectionID] >= s.caps.PerConnectionLimit {
		return false
	}
	if isCLIEngine(req.EngineID) && s.activeByEngine[req.EngineID] >= s.caps.PerEngineLimit {
		return false
	}
	return true
}

func (s *AdmissionScheduler) hasEarlierConflictingWaiterLocked(req AdmissionRequest, upTo int) bool {
	for i := 0; i < upTo && i < len(s.waiters); i++ {
		earlier := s.waiters[i].req
		// Same connection or same CLI engine must preserve strict FIFO order.
		if req.ConnectionID != "" && earlier.ConnectionID == req.ConnectionID {
			return true
		}
		if isCLIEngine(req.EngineID) && earlier.EngineID == req.EngineID {
			return true
		}
		// If global slots are contended by an earlier interactive waiter (or
		// background waiters competing for the same background cap), do not jump
		// ahead of an eligible earlier waiter.
		if !earlier.Background && s.activeGlobal+1 >= s.caps.MaxGlobal {
			return true
		}
		if req.Background && earlier.Background && s.activeGlobal+1 >= s.caps.MaxGlobal-s.caps.InteractiveReserve {
			return true
		}
	}
	return false
}

func (s *AdmissionScheduler) grantLocked(req AdmissionRequest) *AdmissionPermit {
	s.activeGlobal++
	if req.Background {
		s.activeBackground++
	}
	if req.ConnectionID != "" {
		s.activeByConn[req.ConnectionID]++
	}
	if isCLIEngine(req.EngineID) {
		s.activeByEngine[req.EngineID]++
	}
	return &AdmissionPermit{
		scheduler:  s,
		connID:     req.ConnectionID,
		engineID:   req.EngineID,
		background: req.Background,
	}
}

func (s *AdmissionScheduler) dispatchWaitersLocked() {
	for i := 0; i < len(s.waiters); {
		w := s.waiters[i]
		if s.canGrantLocked(w.req) && !s.hasEarlierConflictingWaiterLocked(w.req, i) {
			w.permit = s.grantLocked(w.req)
			s.waiters = append(s.waiters[:i], s.waiters[i+1:]...)
			close(w.granted)
			continue
		}
		i++
	}
}

var _ hub.AdmissionController = (*AdmissionScheduler)(nil)
