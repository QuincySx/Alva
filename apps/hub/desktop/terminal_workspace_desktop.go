//go:build desktop

package hubdesktop

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
)

// A separate window view keeps Hub drafts, session selection and runs in place.
// The page owns and drains all workers, including ones retired by a view change.
type terminalWorkspace struct {
	display                         workspaceDisplay
	managed, takeFocus, unavailable bool
	binding                         string
	tabKey                          string
	newClient                       func(workbench.Config) (workbench.Client, error)
	location                        int
	host, problem                   string
	client                          workbench.Client
	local                           *workbench.Local
	launchConfig                    workbench.CLILaunch
	launchDir                       string
	listCancel                      context.CancelFunc
	terminals                       []workbench.Terminal
	view                            *terminalView
	retired                         *sync.WaitGroup
}

type terminalView struct {
	readEpoch         uint64
	history           terminalHistory
	owner             *terminalWorkspace
	target            workbench.Terminal
	ctx               context.Context
	stop              context.CancelFunc
	screen            *workbench.Screen
	scroll            ui.ScrollState
	problem           string
	input, closing    *workbench.Keyboard
	inputReady        bool
	focus, follow     bool
	sentKey           ui.Key
	preedit           string
	preeditCaret      int
	applicationCursor bool
	operations        sync.WaitGroup
	retryCancel       context.CancelFunc
	reconnecting      bool
}

func (p *NativePage) openTerminalWorkspace() {
	p.leaveTerminalWorkspace()
	p.composer.closePopovers()
	p.closeWorkspacePicker()
	p.finishWorkspaceVoiceForNavigation()
	p.stopPlayback()
	p.remote = &terminalWorkspace{newClient: workbench.New}
	if s := p.termDeck.recovery.remote; s.Backend == coreEndpoint && s.Host != "" {
		p.remote.location, p.remote.host = 1, s.Host
	}
}

func (p *NativePage) leaveTerminalWorkspace() {
	if p.remote != nil {
		p.remote.disconnect()
		p.remote = nil
		p.returningFromTerminal = true
	}
}

func (r *terminalWorkspace) disconnect() {
	if r.listCancel != nil {
		r.listCancel()
		r.listCancel = nil
	}
	r.closeView()
	r.client, r.terminals, r.problem = nil, nil, ""
}

func (r *terminalWorkspace) closeView() {
	if r.view != nil {
		r.view.release()
		r.view.stop()
		if r.view.retryCancel != nil {
			r.view.retryCancel()
		}
		r.view.screen = nil
		r.retired = &r.view.operations
		r.view = nil
	}
}

func (r *terminalWorkspace) config() workbench.Config {
	var cfg workbench.Config
	if r.location == 1 {
		cfg.Host = strings.TrimSpace(r.host)
	}
	return cfg
}

func (r *terminalWorkspace) list(p *NativePage) {
	if p.remote != r || r.listCancel != nil {
		return
	}
	cfg := r.config()
	if r.location == 1 && cfg.Host == "" {
		r.problem = "请输入 SSH 主机。"
		return
	}
	client := r.client
	if client == nil {
		var err error
		client, err = r.newClient(cfg)
		if err != nil {
			r.problem = err.Error()
			return
		}
	}
	r.closeView()
	r.problem, r.terminals = "", nil
	ctx, cancel := context.WithCancel(p.ctx)
	r.listCancel = cancel
	p.remoteTasks.Go(func() {
		terms, err := client.List(ctx)
		p.dispatch(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			r.listCancel = nil
			if err != nil {
				r.problem = err.Error()
				return
			}
			r.client, r.terminals = client, terms
			saved := p.termDeck.recovery.remote
			if cfg.Host != "" && saved.Host == cfg.Host && saved.Backend == coreEndpoint && saved.Identity != "" {
				for _, term := range terms {
					if term.Identity == saved.Identity && term.ID == saved.ID {
						r.watch(p, term)
						break
					}
				}
			}
		})
	})
}

func (r *terminalWorkspace) watch(p *NativePage, t workbench.Terminal) {
	if p.remote == r && r.location == 1 && r.client != nil {
		p.termDeck.recovery.remote = endpointRecord{Host: r.config().Host, Backend: coreEndpoint, ID: t.ID, Identity: t.Identity}
	}
	r.attach(p, t, 0, nil)
}
func (r *terminalWorkspace) attach(p *NativePage, t workbench.Terminal, attempt int, last *workbench.Screen) {
	if (!r.managed && p.remote != r) || r.client == nil || r.listCancel != nil {
		return
	}
	r.closeView()
	ctx, stop := context.WithCancel(p.ctx)
	v := &terminalView{owner: r, target: t, ctx: ctx, stop: stop, screen: last, reconnecting: attempt > 0}
	r.view = v
	client, prior := r.client, r.retired
	v.operations.Add(1)
	p.remoteTasks.Go(func() {
		defer v.operations.Done()
		// A client only accepts one live viewer. Never block the UI on
		// an outgoing reader or writer that is still closing its transport.
		if prior != nil {
			prior.Wait()
		}
		if ctx.Err() != nil {
			return
		}
		// The adapter emits complete screens. Keep at most one redraw queued,
		// even while a native menu or a window drag stalls the UI thread.
		var latest atomic.Pointer[workbench.Screen]
		err := client.Watch(ctx, t, func(screen workbench.Screen) {
			if ctx.Err() != nil || latest.Swap(&screen) != nil {
				return
			}
			p.dispatch(func() {
				if r.view == v {
					next := latest.Swap(nil)
					if v.input != nil && v.screen != nil && (v.screen.CursorX != next.CursorX || v.screen.CursorY != next.CursorY) {
						v.follow = true
					}
					v.screen = next
					v.reconnecting = false
				}
			})
		})
		stop()
		p.dispatch(func() {
			if r.view != v {
				return
			}
			v.release()
			v.problem = "终端连接已断开。"
			if r.local != nil {
				v.problem = ""
			}
			if err != nil {
				v.problem = err.Error()
			}
			cfg := r.config()
			if !r.managed && cfg.Host != "" && t.Identity != "" && v.screen != nil && attempt < 3 && p.ctx.Err() == nil {
				// Reattach only to the same immutable hc identity. Never recreate a
				// writer, even if the connection failed while the view had control.
				retry, cancel := context.WithCancel(p.ctx)
				v.retryCancel = cancel
				v.reconnecting = true
				p.remoteTasks.Go(func() {
					select {
					case <-retry.Done():
					case <-time.After((500 * time.Millisecond) << attempt):
						p.dispatch(func() {
							if retry.Err() == nil && r.view == v && cfg == r.config() {
								r.attach(p, t, attempt+1, v.screen)
							}
						})
					}
				})
			} else {
				v.reconnecting = false
			}
		})
	})
}

func (p *NativePage) releaseTerminalInput() {
	for _, g := range p.termDeck.dirs {
		if g.active != nil && g.active.view != nil {
			g.active.view.release()
			g.active.takeFocus = true
		}
	}
	if p.remote != nil && p.remote.view != nil && p.remote.view.input != nil {
		p.remote.view.release()
		if p.window != nil {
			p.window.Invalidate()
		}
	}
}

func (v *terminalView) release() {
	if v.input != nil {
		v.input.Cancel()
		v.closing, v.input = v.input, nil
		v.inputReady = false
		v.sentKey = ui.KeyUnknown
		v.preedit, v.preeditCaret = "", 0
		v.applicationCursor, v.focus, v.follow = false, false, false
	}
}

func (p *NativePage) terminalFocused(v *terminalView) bool {
	r := v.owner
	if r == nil {
		r = p.remote
	}
	if r == nil || r.view != v {
		return false
	}
	if r.managed {
		g := p.currentGroup()
		if g == nil || g.active != r || p.remote != nil {
			return false
		}
	} else if p.remote != r {
		return false
	}
	return !v.reconnecting && v.ctx.Err() == nil && v.screen != nil &&
		(p.window == nil || p.window.IsFocused())
}

func (v *terminalView) enableInput(p *NativePage) {
	if !p.terminalFocused(v) || v.closing != nil || v.input != nil {
		return
	}
	r := v.owner
	if r == nil {
		r = p.remote
	}
	k := workbench.StartInput(v.ctx, r.client, v.target)
	v.input = k
	v.problem, v.focus = "", true
	v.operations.Add(1)
	showGrant := !r.managed
	p.remoteTasks.Go(func() {
		defer v.operations.Done()
		// Opening a control stream does not mean the backend granted it.
		if showGrant {
			select {
			case <-k.Ready():
				p.dispatch(func() {
					if v.input == k {
						v.inputReady = true
					}
				})
			case <-k.Done():
			}
		}
		err := k.Wait()
		p.dispatch(func() {
			if v.input == k {
				v.release()
				if v.ctx.Err() == nil && err != nil {
					v.problem = err.Error()
				}
			}
			if v.closing == k {
				v.closing = nil
			}
		})
	})
}
