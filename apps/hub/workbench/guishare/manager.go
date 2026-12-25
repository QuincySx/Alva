package guishare

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
)

// Invitation is private host-to-desktop state. Never send it to a guest.
type Invitation struct {
	ID, Session, Link string
	Write             bool
}

var (
	// ErrInvitationActive is returned when opening a second invitation while one is live.
	ErrInvitationActive = errors.New("invitation already active")
	// ErrInvitationChanged is returned when revoking an invitation that is no longer current.
	ErrInvitationChanged = errors.New("invitation changed")
	// ErrInvitationTimeout is returned when an invitation does not announce a link in time.
	ErrInvitationTimeout = errors.New("invitation startup timed out")
	// ErrInvitationFailed is returned when an invitation exits before announcing a link.
	ErrInvitationFailed = errors.New("invitation ended before ready")
	// ErrInvitationAborted is returned when the caller's abort channel closes before ready.
	ErrInvitationAborted = errors.New("invitation aborted")
)

// Slot owns at most one active sharing invitation at a time. Its zero value is
// ready to use. Current is lock-free so observers never stall behind a slow
// Open; mu serializes Open, StartAsync, Revoke and Close and joins the active
// goroutine before clearing or replacing it.
type Slot struct {
	mu       sync.Mutex
	stateMu  sync.Mutex
	gen      uint64
	current  Invitation
	cancel   context.CancelFunc
	done     chan struct{}
	snapshot atomic.Pointer[Invitation]
}

func (s *Slot) clearExpiredLocked() {
	if s.done == nil {
		return
	}
	select {
	case <-s.done:
		s.stopLocked()
	default:
	}
}

func (s *Slot) stopLocked() {
	s.stateMu.Lock()
	s.gen++
	s.current = Invitation{}
	s.snapshot.Store(nil)
	s.stateMu.Unlock()
	if s.cancel != nil {
		s.cancel()
		<-s.done
	}
	s.cancel = nil
	s.done = nil
}

// Current returns the active invitation snapshot without blocking on Open.
func (s *Slot) Current() Invitation {
	p := s.snapshot.Load()
	if p == nil {
		return Invitation{}
	}
	return *p
}

// Open starts a single invitation and waits up to timeout for announce(link).
// If abort is non-nil and closes before ready, Open stops the run and returns
// ErrInvitationAborted without deadlocking a concurrent Close that closes abort
// before calling Slot.Close.
func (s *Slot) Open(ctx, parent context.Context, abort <-chan struct{}, session string, write bool, timeout time.Duration, run func(context.Context, func(string) error) error) (Invitation, error) {
	if parent == nil {
		parent = context.Background()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Invitation{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Invitation{}, err
	}
	if err := parent.Err(); err != nil {
		return Invitation{}, err
	}
	s.clearExpiredLocked()
	if abort != nil {
		select {
		case <-abort:
			return Invitation{}, ErrInvitationAborted
		default:
		}
	}
	if s.cancel != nil {
		return Invitation{}, ErrInvitationActive
	}
	share, cancel := context.WithCancel(parent)
	ready := make(chan string, 1)
	done := make(chan struct{})
	var exited bool
	s.stateMu.Lock()
	s.gen++
	gen := s.gen
	s.current = Invitation{}
	s.snapshot.Store(nil)
	s.stateMu.Unlock()
	s.cancel, s.done = cancel, done
	go func() {
		defer func() {
			cancel()
			s.stateMu.Lock()
			if s.gen == gen {
				exited = true
				s.current = Invitation{}
				s.snapshot.Store(nil)
			}
			s.stateMu.Unlock()
			close(done)
			// stopLocked waits for done under mu. Acquire only after
			// signaling and never clear a newer invitation.
			s.mu.Lock()
			if s.done == done {
				s.cancel = nil
				s.done = nil
			}
			s.mu.Unlock()
		}()
		announce := func(link string) error {
			select {
			case ready <- link:
			default:
			}
			return nil
		}
		_ = run(share, announce)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case link := <-ready:
		if abort != nil {
			select {
			case <-abort:
				s.stopLocked()
				return Invitation{}, ErrInvitationAborted
			default:
			}
		}
		inv := Invitation{ID: rand.Text(), Session: session, Link: link, Write: write}
		s.stateMu.Lock()
		if ctx.Err() != nil || parent.Err() != nil {
			s.stateMu.Unlock()
			s.stopLocked()
			if err := ctx.Err(); err != nil {
				return Invitation{}, err
			}
			return Invitation{}, parent.Err()
		}
		if exited || s.gen != gen {
			s.stateMu.Unlock()
			s.stopLocked()
			return Invitation{}, ErrInvitationFailed
		}
		s.current = inv
		copyInv := inv
		s.snapshot.Store(&copyInv)
		s.stateMu.Unlock()
		return inv, nil
	case <-abort:
		s.stopLocked()
		return Invitation{}, ErrInvitationAborted
	case <-ctx.Done():
		s.stopLocked()
		return Invitation{}, ctx.Err()
	case <-parent.Done():
		s.stopLocked()
		return Invitation{}, parent.Err()
	case <-done:
		s.stopLocked()
		return Invitation{}, ErrInvitationFailed
	case <-timer.C:
		s.stopLocked()
		return Invitation{}, ErrInvitationTimeout
	}
}

// StartAsync replaces any active invitation without waiting for announce(link).
// Callbacks run outside slot locks. onDone receives current=true only if this
// run was still the active generation when it exited.
func (s *Slot) StartAsync(parent context.Context, session string, write bool, run func(context.Context, func(string) error) error, onReady func(string), onDone func(err error, current bool)) {
	if parent == nil {
		parent = context.Background()
	}
	s.mu.Lock()
	s.stopLocked()
	share, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	inv := Invitation{ID: rand.Text(), Session: session, Write: write}
	s.stateMu.Lock()
	s.gen++
	gen := s.gen
	s.current = inv
	copyInv := inv
	s.snapshot.Store(&copyInv)
	s.stateMu.Unlock()
	s.cancel, s.done = cancel, done
	s.mu.Unlock()
	go func() {
		var err error
		defer func() {
			s.stateMu.Lock()
			isCurrent := s.gen == gen
			if isCurrent {
				s.current = Invitation{}
				s.snapshot.Store(nil)
			}
			s.stateMu.Unlock()
			cancel()
			close(done)
			if onDone != nil {
				onDone(err, isCurrent)
			}
		}()
		announce := func(link string) error {
			s.stateMu.Lock()
			if s.gen == gen {
				s.current.Link = link
				updated := s.current
				s.snapshot.Store(&updated)
			}
			s.stateMu.Unlock()
			if onReady != nil {
				onReady(link)
			}
			return nil
		}
		err = run(share, announce)
	}()
}

// Revoke stops the active invitation if its ID matches id.
func (s *Slot) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearExpiredLocked()
	s.stateMu.Lock()
	match := s.cancel != nil && s.current.ID == id
	s.stateMu.Unlock()
	if !match {
		return ErrInvitationChanged
	}
	s.stopLocked()
	return nil
}

// RevokeSession stops the active invitation if it belongs to session.
func (s *Slot) RevokeSession(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearExpiredLocked()
	s.stateMu.Lock()
	match := s.cancel != nil && s.current.Session == session
	s.stateMu.Unlock()
	if !match {
		return false
	}
	s.stopLocked()
	return true
}

// Close cancels and waits for any active invitation.
func (s *Slot) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

// Manager belongs to the host. A viewer remains attached while the desktop
// leaves and rejoins, until expiry, explicit revocation or host shutdown.
type Manager struct {
	Owner    context.Context
	Service  *product.HubService
	Commands hub.RemoteCommandStore
	Config   relay.Config
	slot     Slot
}

func (m *Manager) Current(ctx context.Context) (Invitation, error) {
	return m.slot.Current(), ctx.Err()
}

func (m *Manager) Revoke(ctx context.Context, id string) error {
	if err := m.slot.Revoke(id); err != nil {
		return errors.New("分享已变更")
	}
	return nil
}

func (m *Manager) Close() { m.slot.Close() }

func (m *Manager) Open(ctx context.Context, id string, write bool) (Invitation, error) {
	return m.open(ctx, id, write, nil, nil)
}

// Freeze the grant at creation. New tabs never join an existing invitation.
func (m *Manager) OpenWorkspace(ctx context.Context, ids, names []string, write bool) (Invitation, error) {
	if len(ids) == 0 || len(ids)+len(names) < 2 || len(ids)+len(names) > relay.MaxTabs {
		return Invitation{}, errors.New("无效标签数量")
	}
	return m.open(ctx, ids[0], write, ids, names)
}

func (m *Manager) workspace(ctx context.Context, cfg relay.Config, ids, names []string, announce func(string) error) error {
	var tabs []relay.Tab
	var dir string
	seen := map[string]bool{}
	for _, id := range ids {
		tab, path, err := bind(ctx, m.Service, m.Commands, id, cfg)
		if err != nil {
			return err
		}
		if path == "" || (dir != "" && dir != path) || seen[id] {
			return errors.New("会话重复或目录不一致")
		}
		dir = path
		seen[id] = true
		tabs = append(tabs, tab)
	}
	if len(names) > 0 {
		c, terms, err := workbench.SharedTabs(ctx, m.Service.DataDirectory, names)
		if err != nil {
			return err
		}
		for _, t := range terms {
			tabs = append(tabs, relay.Tab{Client: c, Terminal: t})
		}
	}
	labelWorkspace(tabs)
	return relay.ShareWorkspace(ctx, cfg, tabs, announce)
}

func labelWorkspace(tabs []relay.Tab) {
	for i := range tabs {
		kind := "终端"
		if tabs[i].Conversation != nil {
			kind = "对话"
		}
		tabs[i].Label = fmt.Sprintf("%s %d", kind, i+1)
	}
}

func (m *Manager) open(ctx context.Context, id string, write bool, ids, names []string) (Invitation, error) {
	cfg := m.Config
	cfg.AllowInput = write
	cfg.Lifetime = 30 * time.Minute
	inv, err := m.slot.Open(ctx, m.Owner, nil, id, write, 10*time.Second, func(share context.Context, announce func(string) error) error {
		if ids != nil {
			return m.workspace(share, cfg, ids, names, announce)
		}
		return ShareWithStore(share, m.Service, m.Commands, id, cfg, announce)
	})
	if errors.Is(err, ErrInvitationActive) {
		return Invitation{}, errors.New("请先停止当前分享")
	}
	if err != nil {
		return Invitation{}, errors.New("无法建立分享")
	}
	return inv, nil
}
