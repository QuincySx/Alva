// INPUT: Application WorkspaceFeaturesStore, the committed snapshot bootstrap opened with, an injected Git detector and the live savepoint switch
// OUTPUT: WorkspaceFeaturesService (cold snapshot, Git detection, explicit Git enable/disable and savepoint switch with CAS) and the Git/savepoint row states
// POS: [L7 Hub product] Owns the settings counterpart of --git-executable/--git-host-approved and --turn-changes; wiring stays in bootstrap, detection in localcli
package product

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

// Git access row states for the settings UI. The approved Git owner is shared
// by Worker worktrees, repository navigation, conversation tabs and Git
// savepoints and is closed after the runtime, so it is never swapped while the
// application runs: every change applies on the next start.
const (
	GitAccessUndetected  = "undetected"  // not detected yet in this process
	GitAccessAvailable   = "available"   // a runnable Git was detected, not enabled
	GitAccessEnabled     = "enabled"     // approved and serving this process
	GitAccessRestart     = "restart"     // approved; takes effect after restart
	GitAccessStopping    = "stopping"    // disabled; this process keeps it until restart
	GitAccessFailed      = "failed"      // approved but unusable at start (Problem says why)
	GitAccessStartup     = "startup"     // configured by explicit startup flags; read-only here
	GitAccessNeedsTools  = "needs-tools" // only the macOS shim exists; nothing was run
	GitAccessUnavailable = "unavailable" // not found or `git --version` failed
)

// Savepoint switch states. Recording changes live: a Turn admitted after the
// switch follows it, and a Turn already being recorded finishes its record.
const (
	TurnChangesOff         = "off"
	TurnChangesOn          = "on"
	TurnChangesStartup     = "startup"     // --turn-changes keeps it on; read-only here
	TurnChangesUnsupported = "unsupported" // the selected product storage keeps no savepoints
)

type WorkspaceFeaturesView struct {
	Revision   uint64
	Saved      hub.WorkspaceFeatures
	Candidate  hub.GitCandidate
	Detected   bool
	Detecting  bool
	GitState   string
	GitProblem string
	// ActiveGit is the Git executable serving this process; empty means none.
	ActiveGit   string
	TurnChanges string
}

type WorkspaceFeaturesOptions struct {
	// DetectGit locates Git; only its path and `git --version` are consulted.
	DetectGit func(context.Context) hub.GitCandidate
	// GitStartup and TurnChangesStartup report explicit startup flags; they win.
	GitStartup         bool
	TurnChangesStartup bool
	// ActiveGit is the executable bootstrap gave the Git owner at start.
	ActiveGit string
	// GitProblem explains why the saved Git could not be used at start.
	GitProblem string
	// SetTurnChanges switches savepoint recording in this process; nil means
	// the selected product storage has no savepoint store.
	SetTurnChanges func(bool)
	Now            func() time.Time
}

type WorkspaceFeaturesService struct {
	store   hub.WorkspaceFeaturesStore
	options WorkspaceFeaturesOptions
	// opened is the saved executable this process tried at start; a start
	// failure stays on the row only while that same choice is saved.
	opened string

	mu        sync.Mutex
	saved     hub.WorkspaceFeatures
	candidate hub.GitCandidate
	detected  bool
	detecting bool
	closed    bool
	cancel    context.CancelFunc
	done      chan struct{}
	access    chan struct{}
	stopped   chan struct{}
}

// NewWorkspaceFeaturesService keeps the snapshot bootstrap read before it
// assembled the Git owner and the savepoint recorder; it reads nothing else.
func NewWorkspaceFeaturesService(store hub.WorkspaceFeaturesStore, saved hub.WorkspaceFeatures, options WorkspaceFeaturesOptions) (*WorkspaceFeaturesService, error) {
	if storage.Missing(store) {
		return nil, errors.New("application Git and savepoint storage required")
	}
	if options.DetectGit == nil {
		return nil, errors.New("Git and savepoint settings require explicit Git detection")
	}
	if err := saved.Validate(); err != nil {
		return nil, err
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	s := &WorkspaceFeaturesService{store: store, options: options, opened: saved.Git.Executable, saved: saved, access: make(chan struct{}, 1), stopped: make(chan struct{})}
	s.access <- struct{}{}
	return s, nil
}

// Snapshot is a cold read for the UI; it never detects or executes anything.
func (s *WorkspaceFeaturesService) Snapshot() WorkspaceFeaturesView {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.options
	view := WorkspaceFeaturesView{Revision: s.saved.Revision, Saved: s.saved, Candidate: s.candidate, Detected: s.detected, Detecting: s.detecting, ActiveGit: o.ActiveGit}
	saved := s.saved.Git
	switch {
	case o.GitStartup:
		view.GitState = GitAccessStartup
	case saved.Enabled() && saved.Executable == o.ActiveGit:
		view.GitState = GitAccessEnabled
	case saved.Enabled() && o.GitProblem != "" && saved.Executable == s.opened:
		view.GitState, view.GitProblem = GitAccessFailed, o.GitProblem
	case saved.Enabled():
		view.GitState = GitAccessRestart
	case o.ActiveGit != "":
		view.GitState = GitAccessStopping
	case !s.detected:
		view.GitState = GitAccessUndetected
	case s.candidate.Usable():
		view.GitState = GitAccessAvailable
	case s.candidate.NeedsCommandLineTools:
		view.GitState, view.GitProblem = GitAccessNeedsTools, s.candidate.Problem
	default:
		view.GitState, view.GitProblem = GitAccessUnavailable, s.candidate.Problem
	}
	switch {
	case o.TurnChangesStartup:
		view.TurnChanges = TurnChangesStartup
	case o.SetTurnChanges == nil:
		view.TurnChanges = TurnChangesUnsupported
	case s.saved.TurnChanges:
		view.TurnChanges = TurnChangesOn
	default:
		view.TurnChanges = TurnChangesOff
	}
	return view
}

// DetectGit locates Git. Only executable paths and `git --version` are
// consulted, and the macOS /usr/bin/git shim is never run.
func (s *WorkspaceFeaturesService) DetectGit(ctx context.Context) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	s.detecting = true
	s.mu.Unlock()
	found := s.options.DetectGit(owned)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detecting = false
	if owned.Err() != nil {
		return owned.Err()
	}
	s.candidate, s.detected = found, true
	return nil
}

// EnableGit is the user's explicit approval after the confirmation: it saves
// the detected executable at the expected revision. The Git owner is built at
// start, so the approval takes effect after restart.
func (s *WorkspaceFeaturesService) EnableGit(ctx context.Context, expected uint64) error {
	return s.save(ctx, expected, func(saved hub.WorkspaceFeatures, candidate hub.GitCandidate) (hub.WorkspaceFeatures, error) {
		if s.options.GitStartup {
			return saved, errors.New("Git is configured by startup options")
		}
		access, err := hub.GitAccessFromCandidate(candidate, s.options.Now().UnixMilli())
		saved.Git = access
		return saved, err
	}, nil)
}

// DisableGit withdraws the approval; this process keeps its Git owner until restart.
func (s *WorkspaceFeaturesService) DisableGit(ctx context.Context, expected uint64) error {
	return s.save(ctx, expected, func(saved hub.WorkspaceFeatures, _ hub.GitCandidate) (hub.WorkspaceFeatures, error) {
		if s.options.GitStartup {
			return saved, errors.New("Git is configured by startup options")
		}
		saved.Git = hub.GitAccess{}
		return saved, nil
	}, nil)
}

// SetTurnChanges saves the savepoint choice and applies it to the next
// admitted Turn in this process.
func (s *WorkspaceFeaturesService) SetTurnChanges(ctx context.Context, expected uint64, on bool) error {
	return s.save(ctx, expected, func(saved hub.WorkspaceFeatures, _ hub.GitCandidate) (hub.WorkspaceFeatures, error) {
		if s.options.TurnChangesStartup {
			return saved, errors.New("savepoints are configured by startup options")
		}
		if s.options.SetTurnChanges == nil {
			return saved, errors.New("the selected storage keeps no savepoints")
		}
		saved.TurnChanges = on
		return saved, nil
	}, func(committed hub.WorkspaceFeatures) { s.options.SetTurnChanges(committed.TurnChanges) })
}

func (s *WorkspaceFeaturesService) save(ctx context.Context, expected uint64, change func(hub.WorkspaceFeatures, hub.GitCandidate) (hub.WorkspaceFeatures, error), apply func(hub.WorkspaceFeatures)) error {
	owned, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer s.release()
	s.mu.Lock()
	saved, candidate := s.saved, s.candidate
	s.mu.Unlock()
	if saved.Revision != expected {
		return hub.ErrWorkspaceFeaturesConflict
	}
	next, err := change(saved, candidate)
	if err != nil {
		return err
	}
	committed, err := s.store.SaveWorkspaceFeatures(owned, expected, next)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.saved = committed
	s.mu.Unlock()
	if apply != nil {
		apply(committed)
	}
	return nil
}

func (s *WorkspaceFeaturesService) acquire(ctx context.Context) (context.Context, error) {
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

func (s *WorkspaceFeaturesService) release() {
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
func (s *WorkspaceFeaturesService) Close(ctx context.Context) error {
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
