//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare/hubadapter"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/egoist/mygo/ui"
)

const (
	hostRefreshCooldown = time.Second
	hostRefreshTimeout  = 5 * time.Second
	hostMutationTimeout = 12 * time.Second
)

// One explicit invitation per application, never per visible tab. Closing
// the page cannot transfer its invitation to another selected conversation.
// Embedded mode owns a guishare.Slot directly; hosted mode caches invitation
// state asynchronously so menu rendering never blocks on api.Current RPCs.
type workspaceShare struct {
	config          relay.Config
	slot            guishare.Slot
	mu              sync.Mutex
	failed          bool
	busy            bool
	hostCurrent     guishare.Invitation
	hostLoaded      bool
	hostRefreshing  bool
	hostErr         bool
	hostOpGen       uint64
	hostLastRefresh time.Time
	hostOpCancel    context.CancelFunc
	hostCancel      context.CancelFunc
	hostClosed      bool
	hostWG          sync.WaitGroup
}

func invalidateSharePage(p *NativePage) {
	if p == nil || p.window == nil {
		return
	}
	p.window.Update(func() {})
}

func (s *workspaceShare) close() {
	s.mu.Lock()
	s.hostClosed = true
	if s.hostOpCancel != nil {
		s.hostOpCancel()
	}
	cancel := s.hostCancel
	s.hostCancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.hostWG.Wait()
	s.slot.Close()
}

func (s *workspaceShare) start(p *NativePage, write bool) {
	s.startSession(p, p.selected, write)
}

func (s *workspaceShare) startSession(p *NativePage, sessionID string, write bool) {
	if sessionID == "" {
		return
	}
	if p.client != nil && p.client.Invitations != nil {
		api := p.client.Invitations
		s.runHostOp(p, func(ctx context.Context) (guishare.Invitation, error) {
			return api.Open(ctx, sessionID, write)
		}, true)
		return
	}
	service := p.Service
	s.mu.Lock()
	cfg := s.config
	s.failed = false
	s.mu.Unlock()
	cfg.Lifetime = 30 * time.Minute
	cfg.AllowInput = write
	s.slot.StartAsync(context.Background(), sessionID, write, func(ctx context.Context, announce func(string) error) error {
		return guishare.Share(ctx, hubadapter.Wrap(service), sessionID, cfg, announce)
	}, nil, func(err error, current bool) {
		if !current {
			return
		}
		s.mu.Lock()
		s.failed = err != nil && err != context.Canceled
		closed := s.hostClosed
		s.mu.Unlock()
		if !closed {
			invalidateSharePage(p)
		}
	})
}

func (s *workspaceShare) revokeActive(p *NativePage) {
	if p.client != nil && p.client.Invitations != nil {
		api := p.client.Invitations
		s.mu.Lock()
		cur := s.hostCurrent
		s.mu.Unlock()
		if cur.ID == "" {
			return
		}
		s.runHostOp(p, func(ctx context.Context) (guishare.Invitation, error) {
			return guishare.Invitation{}, api.Revoke(ctx, cur.ID)
		}, true)
		return
	}
	if cur := s.slot.Current(); cur.ID != "" {
		_ = s.slot.Revoke(cur.ID)
		invalidateSharePage(p)
	}
}

func (s *workspaceShare) menu(c *ui.Context, m *ui.Menu, p *NativePage) {
	if p.client != nil {
		s.hostMenu(c, m, p)
		return
	}
	current := s.slot.Current()
	if current.ID == "" && p.selected == "" {
		return
	}
	s.mu.Lock()
	failed := s.failed
	s.mu.Unlock()
	m.Separator()
	if current.ID != "" {
		if current.Session == p.selected {
			label := "复制只读链接"
			if current.Write {
				label = "复制可操作链接"
			}
			if m.Item(label).Disabled(current.Link == "").Chosen() {
				c.WriteClipboard(current.Link)
			}
		}
		if m.Item("停止分享会话").Chosen() {
			_ = s.slot.Revoke(current.ID)
		}
		return
	}
	if failed {
		m.Item("分享失败，请检查中继配置").Disabled(true)
	}
	where := "本机"
	if s.config.Server != "" {
		where = "远程"
	}
	if m.Item(where + "分享当前会话（只读 · 30m）").Chosen() {
		s.start(p, false)
	}
	if m.Item(where + "分享当前会话（可操作 · 30m）").Chosen() {
		s.start(p, true)
	}
}

func (s *workspaceShare) refreshHost(p *NativePage) {
	api := p.client.Invitations
	if api == nil {
		return
	}
	s.mu.Lock()
	if s.hostClosed || s.hostRefreshing || s.busy {
		s.mu.Unlock()
		return
	}
	if !s.hostLastRefresh.IsZero() && time.Since(s.hostLastRefresh) < hostRefreshCooldown {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostRefreshTimeout)
	refreshGen := s.hostOpGen
	s.hostRefreshing = true
	s.hostLastRefresh = time.Now()
	s.hostCancel = cancel
	s.hostWG.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.hostWG.Done()
		defer cancel()
		current, err := api.Current(ctx)
		s.mu.Lock()
		s.hostRefreshing = false
		s.hostCancel = nil
		if !s.hostClosed && refreshGen == s.hostOpGen {
			if err == nil {
				s.hostCurrent = current
				s.hostLoaded = true
				s.hostErr = false
			} else if ctx.Err() != context.Canceled {
				// Retain last-known-good hostCurrent on transient RPC failure.
				s.hostErr = true
			}
		}
		closed := s.hostClosed
		s.mu.Unlock()
		if !closed {
			invalidateSharePage(p)
		}
	}()
}

// Cancel pending mutations on detach. Published invitations belong to the Hub.
func (s *workspaceShare) runHostOp(p *NativePage, op func(context.Context) (guishare.Invitation, error), setCurrent bool) {
	s.mu.Lock()
	if s.hostClosed || s.busy {
		s.mu.Unlock()
		return
	}
	s.hostOpGen++
	opGen := s.hostOpGen
	s.busy = true
	ctx, cancel := context.WithTimeout(context.Background(), hostMutationTimeout)
	s.hostOpCancel = cancel
	s.hostWG.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.hostWG.Done()
		defer cancel()
		inv, e := op(ctx)
		s.mu.Lock()
		s.hostOpCancel = nil
		if opGen == s.hostOpGen {
			s.failed = e != nil
			s.busy = false
			s.hostLastRefresh = time.Time{}
			if e == nil && setCurrent {
				s.hostCurrent = inv
				s.hostLoaded = true
				s.hostErr = false
			}
		}
		closed := s.hostClosed
		s.mu.Unlock()
		if !closed {
			invalidateSharePage(p)
		}
	}()
}

// The GUI only owns pending UI requests and a cached invitation snapshot. An
// established invitation lives in the Hub and remains revocable by the next
// desktop lease.
func (s *workspaceShare) hostMenu(c *ui.Context, m *ui.Menu, p *NativePage) {
	api := p.client.Invitations
	if api == nil {
		return
	}
	s.refreshHost(p)
	s.mu.Lock()
	busy, failed := s.busy, s.failed
	current, hostErr := s.hostCurrent, s.hostErr
	s.mu.Unlock()
	if busy {
		m.Separator()
		m.Item("正在更新分享…").Disabled(true)
		return
	}
	if current.ID == "" && p.selected == "" {
		return
	}
	m.Separator()
	if failed || hostErr {
		m.Item("分享失败，请检查中继配置").Disabled(true)
	}
	if current.ID != "" {
		if current.Session == p.selected {
			label := "复制只读链接"
			if current.Write {
				label = "复制可操作链接"
			}
			if m.Item(label).Chosen() {
				c.WriteClipboard(current.Link)
			}
		}
		if m.Item("停止分享会话").Chosen() {
			id := current.ID
			s.runHostOp(p, func(ctx context.Context) (guishare.Invitation, error) {
				return guishare.Invitation{}, api.Revoke(ctx, id)
			}, true)
		}
		return
	}
	id := p.selected
	where := "本机"
	if s.config.Server != "" {
		where = "远程"
	}
	for i, label := range []string{"分享当前会话（只读 · 30m）", "分享当前会话（可操作 · 30m）"} {
		if m.Item(where + label).Chosen() {
			write := i == 1
			s.runHostOp(p, func(ctx context.Context) (guishare.Invitation, error) {
				return api.Open(ctx, id, write)
			}, true)
		}
	}

	dir := p.detail.Session.Workspace
	if dir == "" || p.detail.Session.ID != id || p.terminalScope() != dir {
		return
	}
	ids := []string{id}
	for _, session := range p.termDeck.gui {
		if session.ID != id && session.Workspace == dir {
			ids = append(ids, session.ID)
		}
	}
	var names []string
	if g := p.currentGroup(); g != nil {
		for _, r := range g.tabs {
			if r.local != nil {
				names = append(names, r.local.Terminal().Identity)
			}
		}
	}
	n := len(ids) + len(names)
	if n < 2 || n > relay.MaxTabs {
		return
	}
	for i, access := range []string{"只读", "可操作"} {
		if m.Item(fmt.Sprintf("%s分享工作台（%d 对话 · %d 终端 · %s · 30m）", where, len(ids), len(names), access)).Chosen() {
			write := i == 1
			s.runHostOp(p, func(ctx context.Context) (guishare.Invitation, error) {
				return api.OpenWorkspace(ctx, ids, names, write)
			}, true)
		}
	}
}
