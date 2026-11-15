// INPUT: Application LocalEnginesStore, an injected detector/prober and the assembly's live engine registrar
// OUTPUT: LocalEnginesService (cold snapshot, detection, explicit enable/disable with CAS, live Targets) and LocalEngineRow states
// POS: [L7 Hub product] Owns the user's explicit choice to use a locally installed Agent CLI; registration stays in bootstrap, detection in localcli
package product

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

// ErrLocalEngineRestart reports that the saved choice cannot replace an engine
// already registered in this process (the Hub runtime never swaps a registered
// engine while native bindings may exist); it applies on the next start.
var ErrLocalEngineRestart = errors.New("local engine change applies after restart")

// Local engine row states for the settings UI.
const (
	LocalEngineAvailable   = "available"   // detected and runnable, not enabled
	LocalEngineEnabled     = "enabled"     // enabled and registered in this process
	LocalEngineRestart     = "restart"     // saved; takes effect after restart
	LocalEngineFailed      = "failed"      // saved but could not be registered (Problem says why)
	LocalEngineStartup     = "startup"     // configured by explicit startup flags; read-only here
	LocalEngineUnavailable = "unavailable" // not found or `--version` failed
	LocalEngineSoon        = "soon"        // detected; enabling is not offered yet
)

// LocalEngineRow is one settings line: the detection, the saved choice and the
// effective state in this process.
type LocalEngineRow struct {
	Vendor    string
	Name      string
	Candidate hub.LocalEngineCandidate
	Saved     *hub.LocalEngine
	State     string
	Problem   string
	// Supported reports whether this vendor may be enabled here at all.
	Supported bool
}

type LocalEnginesView struct {
	Revision  uint64
	Rows      []LocalEngineRow
	Detected  bool
	Detecting bool
}

type LocalEnginesOptions struct {
	// Detect locates installed CLIs; Probe checks one hand-chosen executable.
	Detect func(context.Context) []hub.LocalEngineCandidate
	Probe  func(context.Context, string, string) hub.LocalEngineCandidate
	// Register makes a saved engine selectable in this process and returns its
	// route. It may return ErrLocalEngineRestart.
	Register func(context.Context, hub.LocalEngine) (hub.Target, error)
	// Startup lists vendors configured by explicit startup flags; they win.
	Startup []string
	// Supported lists vendors that may be enabled here; others show "soon".
	Supported []string
	Now       func() time.Time
}

type LocalEnginesService struct {
	store   hub.LocalEnginesStore
	options LocalEnginesOptions

	mu         sync.Mutex
	saved      hub.LocalEngines
	candidates map[string]hub.LocalEngineCandidate
	active     map[string]hub.Target
	pending    map[string]string // vendor -> state restart/failed
	problems   map[string]string
	detected   bool
	detecting  bool
	closed     bool
	cancel     context.CancelFunc
	done       chan struct{}
	access     chan struct{}
	stopped    chan struct{}
}

// NewLocalEnginesService reads the saved set once and registers each enabled
// engine. A registration failure (for example an uninstalled CLI) is shown on
// its row and never blocks the application; a storage failure does.
func NewLocalEnginesService(ctx context.Context, store hub.LocalEnginesStore, options LocalEnginesOptions) (*LocalEnginesService, error) {
	if storage.Missing(store) {
		return nil, errors.New("application local engine storage required")
	}
	if options.Register == nil || options.Detect == nil || options.Probe == nil {
		return nil, errors.New("local engines require explicit detection and registration")
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	saved, err := store.LocalEngines(ctx)
	if err != nil {
		return nil, err
	}
	if err = saved.Validate(); err != nil {
		return nil, err
	}
	s := &LocalEnginesService{store: store, options: options, saved: saved.Clone(), candidates: map[string]hub.LocalEngineCandidate{},
		active: map[string]hub.Target{}, pending: map[string]string{}, problems: map[string]string{}, access: make(chan struct{}, 1), stopped: make(chan struct{})}
	s.access <- struct{}{}
	for _, engine := range saved.Engines {
		if s.startup(engine.Vendor) {
			continue
		}
		s.activate(ctx, engine)
	}
	return s, nil
}

func (s *LocalEnginesService) startup(vendor string) bool {
	for _, v := range s.options.Startup {
		if v == vendor {
			return true
		}
	}
	return false
}

func (s *LocalEnginesService) supported(vendor string) bool {
	for _, v := range s.options.Supported {
		if v == vendor {
			return true
		}
	}
	return false
}

// activate registers one saved engine; callers hold no lock (Register may block).
func (s *LocalEnginesService) activate(ctx context.Context, engine hub.LocalEngine) {
	target, err := s.options.Register(ctx, engine)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, engine.Vendor)
	delete(s.problems, engine.Vendor)
	switch {
	case err == nil:
		s.active[engine.Vendor] = target
	case errors.Is(err, ErrLocalEngineRestart):
		delete(s.active, engine.Vendor)
		s.pending[engine.Vendor] = LocalEngineRestart
	default:
		delete(s.active, engine.Vendor)
		s.pending[engine.Vendor] = LocalEngineFailed
		s.problems[engine.Vendor] = err.Error()
	}
}

// Targets are the live routes of enabled local engines, appended to
// AvailableTargets so the model picker and Send validation see them.
func (s *LocalEnginesService) Targets() []hub.Target {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []hub.Target
	for _, vendor := range hub.LocalEngineVendors {
		if target, ok := s.active[vendor]; ok {
			out = append(out, target)
		}
	}
	return out
}

// Snapshot is a cold read for the UI; it never detects or executes anything.
func (s *LocalEnginesService) Snapshot() LocalEnginesView {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := LocalEnginesView{Revision: s.saved.Revision, Detected: s.detected, Detecting: s.detecting}
	for _, vendor := range hub.LocalEngineVendors {
		row := LocalEngineRow{Vendor: vendor, Name: hub.LocalEngineName(vendor), Candidate: s.candidates[vendor], Supported: s.supported(vendor)}
		if saved, ok := s.saved.Find(vendor); ok {
			entry := saved
			row.Saved = &entry
		}
		switch {
		case s.startup(vendor):
			row.State = LocalEngineStartup
		case row.Saved != nil && s.active[vendor].EngineID != "":
			row.State = LocalEngineEnabled
		case row.Saved != nil && s.pending[vendor] != "":
			row.State, row.Problem = s.pending[vendor], s.problems[vendor]
		case row.Candidate.Usable() && !s.supported(vendor):
			row.State = LocalEngineSoon
		case row.Candidate.Usable():
			row.State = LocalEngineAvailable
		default:
			row.State, row.Problem = LocalEngineUnavailable, row.Candidate.Problem
		}
		if row.Candidate.Vendor == "" && row.State == LocalEngineUnavailable {
			row.Problem = ""
		}
		view.Rows = append(view.Rows, row)
	}
	return view
}

// Detect locates installed CLIs. Only executable paths and `--version` are
// consulted; no CLI configuration, login or session is read.
func (s *LocalEnginesService) Detect(ctx context.Context) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	s.detecting = true
	s.mu.Unlock()
	found := s.options.Detect(owned)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detecting = false
	if owned.Err() != nil {
		return owned.Err()
	}
	for _, candidate := range found {
		s.candidates[candidate.Vendor] = candidate
	}
	s.detected = true
	return nil
}

// ProbeExecutable checks a hand-chosen executable and, when runnable, keeps it
// as that vendor's candidate so Enable can use it.
func (s *LocalEnginesService) ProbeExecutable(ctx context.Context, vendor, command string) (hub.LocalEngineCandidate, error) {
	owned, err := s.acquire(ctx)
	if err != nil {
		return hub.LocalEngineCandidate{}, err
	}
	defer s.release()
	candidate := s.options.Probe(owned, vendor, command)
	if owned.Err() != nil {
		return hub.LocalEngineCandidate{}, owned.Err()
	}
	if candidate.Usable() {
		s.mu.Lock()
		s.candidates[vendor] = candidate
		s.mu.Unlock()
	}
	return candidate, nil
}

// Enable is the user's explicit "使用本机账号" choice after confirmation. It
// saves the detected executable/PATH/configuration directory at the expected
// revision, then registers the engine in this process.
func (s *LocalEnginesService) Enable(ctx context.Context, expected uint64, vendor string) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	candidate := s.candidates[vendor]
	saved := s.saved.Clone()
	startup := s.startup(vendor)
	supported := s.supported(vendor)
	s.mu.Unlock()
	if startup {
		return errors.New("this CLI is configured by startup options")
	}
	if !supported {
		return errors.New("this CLI cannot be enabled yet")
	}
	if saved.Revision != expected {
		return hub.ErrLocalEnginesConflict
	}
	// "使用本机账号" means the CLI's own configuration directory; without it
	// the CLI would run unauthenticated in a private profile.
	if candidate.ConfigDirectory == "" {
		return errors.New(hub.LocalEngineName(vendor) + " 的本机登录目录不存在：请先在终端登录")
	}
	engine, err := hub.DefaultLocalEngine(candidate, s.options.Now().UnixMilli())
	if err != nil {
		return err
	}
	var next []hub.LocalEngine
	for _, existing := range saved.Engines {
		if existing.Vendor != vendor {
			next = append(next, existing)
		}
	}
	next = append(next, engine)
	committed, err := s.store.SaveLocalEngines(owned, expected, next)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.saved = committed.Clone()
	s.mu.Unlock()
	s.activate(owned, engine)
	return nil
}

// Disable removes the choice; the route disappears from model selection now.
// A registered adapter stays owned by the application until it closes.
func (s *LocalEnginesService) Disable(ctx context.Context, expected uint64, vendor string) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	saved := s.saved.Clone()
	s.mu.Unlock()
	if saved.Revision != expected {
		return hub.ErrLocalEnginesConflict
	}
	var next []hub.LocalEngine
	for _, existing := range saved.Engines {
		if existing.Vendor != vendor {
			next = append(next, existing)
		}
	}
	committed, err := s.store.SaveLocalEngines(owned, expected, next)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved = committed.Clone()
	delete(s.active, vendor)
	delete(s.pending, vendor)
	delete(s.problems, vendor)
	return nil
}

func (s *LocalEnginesService) acquire(ctx context.Context) (context.Context, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.stopped:
		return nil, storage.ErrClosed
	case <-s.access:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.access <- struct{}{}
		return nil, storage.ErrClosed
	}
	owned, cancel := context.WithCancel(ctx)
	s.cancel, s.done = cancel, make(chan struct{})
	return owned, nil
}

func (s *LocalEnginesService) release() {
	s.mu.Lock()
	s.cancel()
	s.cancel = nil
	close(s.done)
	s.done = nil
	s.mu.Unlock()
	s.access <- struct{}{}
}

// Close stops admission, cancels the in-flight detection or save and waits for
// it; a deadline leaves the operation owned for a later Close retry.
func (s *LocalEnginesService) Close(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.stopped)
	}
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
