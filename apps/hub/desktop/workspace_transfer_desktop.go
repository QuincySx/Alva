//go:build desktop

package hubdesktop

import (
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
)

// Only a native branch of the selected route can supply a resume token.
// Never guess from an Alva session ID, process title or the last CLI session.
func (p *NativePage) continuation(cfg workbench.CLILaunch) workbench.CLILaunch {
	if p.selected == "" || p.detail.Session.ID != p.selected || (cfg.Vendor != "codex" && cfg.Vendor != "claude" && cfg.Vendor != "antigravity-cli") {
		return cfg
	}
	b, err := product.ActiveBranch(p.detail)
	if err != nil || b.SessionID != p.selected || b.Target.EngineID != cfg.Vendor || !workbench.ValidSessionID(b.NativeSessionID) {
		return cfg
	}
	current, ok := p.modelTerminalCLI(b.Target)
	if !ok || current != cfg {
		return cfg
	}
	cfg.SessionID = b.NativeSessionID
	cfg.Resume = true
	return cfg
}
func (p *NativePage) matchingTerminal(dir string, cfg workbench.CLILaunch) *terminalWorkspace {
	g := p.currentGroup()
	if g == nil || !cfg.Resume || cfg.SessionID == "" {
		return nil
	}
	for _, r := range g.tabs {
		if r.launchDir == dir && r.launchConfig.SessionID == cfg.SessionID && launchBinding(r.launchConfig) == launchBinding(cfg) && r.view != nil && r.view.ctx.Err() == nil {
			return r
		}
	}
	return nil
}

func (p *NativePage) openGUIHandoff() {
	s := &p.composer
	if s.handoff && s.targetOpen {
		s.closePopovers()
		return
	}
	if len(p.api().AvailableTargets()) == 0 && p.api().Connections() != nil {
		p.openConnections()
		return
	}
	p.closeWorkspacePicker()
	s.closePopovers()
	s.handoff, s.targetOpen = true, true
}

func (p *NativePage) attachGUIHandoffPicker(c *ui.Context, anchor ui.Element) {
	s := &p.composer
	if !s.handoff {
		return
	}
	h := p.workspaceComposerModelPicker(p.workspaceComposerTarget())
	h.below = true
	h.key, h.label = "handoff-target", "交接给智能体"
	p.buildWorkspaceModelPicker(c, anchor, h)
	if !s.targetOpen {
		s.handoff = false
	}
}

func (p *NativePage) agentHandoff(c *ui.Context, terminal bool) {
	if terminal {
		g := p.currentGroup()
		r := g.active
		key := r.tabKey
		scope := p.toolScope()
		b := shortcutButton(c, "handoff", "Hand off to agent", "交接给智能体", chatShortcut, true, false, false)
		b.Menu(func(m *ui.Menu) {
			if m.Item("返回对话").ID(key+"/chat").Chosen() && p.currentGroup() == g && g.active == r {
				g.side = 0
				g.selectTab(nil)
			}
			if m.Item("将当前终端画面附到草稿…").ID(key+"/draft/"+scope.session+"/"+scope.branch).Disabled(p.workspacePickerBlocked() || r.view == nil || r.view.screen == nil).Chosen() && p.currentGroup() == g && g.active == r && p.toolScope() == scope {
				p.terminalDraft(g, r)
			}
		})
		return
	}
	s := &p.composer
	b := shortcutButton(c, "handoff", "Hand off to agent", "交接给智能体", chatShortcut, false, p.workspacePickerBlocked(), s.handoff && s.targetOpen).OnClick(func() {
		p.openGUIHandoff()
		if s.handoff {
			s.targetFocus.RequestFocus(c)
		}
	})
	p.attachGUIHandoffPicker(c, b)
}

// Copy only after an explicit choice. Keep the text editable and never submit it.
func (p *NativePage) terminalDraft(g *terminalGroup, r *terminalWorkspace) {
	if g == nil || p.currentGroup() != g || g.active != r || r == nil || r.view == nil || r.view.screen == nil || p.workspacePickerBlocked() {
		return
	}
	if e := p.durableDrafts.entries[p.workspaceComposerDraftScope()]; e != nil && e.loading {
		return
	}
	body := strings.TrimSpace(strings.Join(r.view.history.visible(r.view.screen).Lines, "\n"))
	if body == "" {
		return
	}
	if len(body)+len(p.model.Draft) > 16*1024 {
		r.problem = "终端内容过长，请选择需要的部分复制。"
		return
	}
	if p.model.Draft != "" {
		p.model.Draft += "\n\n"
	}
	p.model.Draft += "终端画面（" + r.launchDir + "）\n" + body
	p.markWorkspaceDraftEdited()
	p.trace.active = false
	g.side = 0
	g.selectTab(nil)
}

// A plain shell stays available via + and Ctrl-backquote for every route.
func (p *NativePage) continueAction(terminal bool) (label, hint string, disabled bool, run func()) {
	if !terminal {
		if cfg, ok := p.modelTerminalCLI(p.workspaceComposerTarget()); ok {
			name := "打开本机 " + cfg.Title()
			hint = "新开 " + cfg.Title() + " 终端"
			if p.continuation(cfg).Resume {
				hint = "在终端中继续"
			}
			return name, hint, p.modelTerminalBusy(), p.openModelTerminal
		}
		if g := p.currentGroup(); g != nil && len(g.tabs) > 0 {
			return "Show workspace terminal", "在终端中继续", false, func() { g.selectTab(g.tabs[len(g.tabs)-1]) }
		}
	}
	return "New workspace terminal", "新建终端", p.busy || p.workspaces.loading, func() { p.launchTerminal(workbench.CLILaunch{}) }
}

// Keep tab navigation out of the PTY byte stream. Only capture these chords
// when a managed terminal owns the keyboard.
func (p *NativePage) terminalTabKeys(c *ui.Context, g *terminalGroup) {
	if g == nil || g.active == nil || g.active.view == nil {
		return
	}
	if g.confirm != nil {
		r := g.confirm
		c.OnShortcut(0, ui.KeyEscape, func() { g.cancelClose(r) })
		return
	}
	r := g.active
	v := r.view
	if v.screen != nil && (v.input != nil || v.history.search || g.side == 0) {
		c.OnShortcut(ui.Cmd, ui.KeyF, func() { v.startSearch(p) })
	}
	if v.history.frozen != nil {
		c.OnShortcut(ui.Cmd, ui.KeyC, func() {
			if v.history.frozen != nil {
				if str := v.history.selection.text(v.history.frozen.Lines); str != "" {
					c.WriteClipboard(str)
				}
			}
		})
	}
	if v.history.search || v.history.offset > 0 || v.history.frozen != nil || v.history.problem != "" {
		c.OnShortcut(0, ui.KeyEscape, v.endHistory)
	}
	if v.input == nil {
		return
	}
	if v.screen != nil {
		for _, k := range []struct {
			key  ui.Key
			step int
		}{{ui.KeyPageUp, 1}, {ui.KeyPageDown, -1}} {
			c.OnShortcut(ui.Shift, k.key, func() { v.loadHistory(p); v.history.scroll(k.step * max(1, len(v.screen.Lines)-1)) })
		}
	}
	c.OnShortcut(ui.Cmd, ui.KeyT, func() {
		if p.currentGroup() == g && g.active == r && !p.busy && !p.workspaces.loading {
			p.launchTerminalIn(r.launchDir, workbench.CLILaunch{})
		}
	})
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyC, func() {
		if p.currentGroup() == g && g.active == r && r.view != nil && r.view.screen != nil {
			c.WriteClipboard(strings.TrimRight(strings.Join(r.view.history.visible(r.view.screen).Lines, "\n"), " \n"))
		}
	})
	cycle := func(step int) func() {
		return func() {
			i := slices.Index(g.tabs, r)
			if p.currentGroup() == g && g.active == r && i >= 0 && len(g.tabs) > 1 {
				g.selectTab(g.tabs[(i+step+len(g.tabs))%len(g.tabs)])
			}
		}
	}
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketLeft, cycle(-1))
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyBracketRight, cycle(1))
}
