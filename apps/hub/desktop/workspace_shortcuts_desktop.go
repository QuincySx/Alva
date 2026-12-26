//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

func shortcutGlyph(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linejoin="round" stroke-linecap="round"><path d="` + path + `"/></svg>`))
}

var (
	chatShortcut  = shortcutGlyph("M5 3H19Q22 3 22 6V15Q22 18 19 18H8L3 22V6Q3 3 5 3Z M9 11H16 M12.5 7.5V14.5")
	shellShortcut = shortcutGlyph("M5 3H19Q22 3 22 6V18Q22 21 19 21H5Q2 21 2 18V6Q2 3 5 3Z M6 8L9 11L6 14 M12 14H17")
	splitShortcut = shortcutGlyph("M8 4H5Q2 4 2 7V17Q2 20 5 20H8 M16 4H19Q22 4 22 7V17Q22 20 19 20H16 M12 3V21")
)

func (p *NativePage) toggleTerminalSplit() {
	g := p.currentGroup()
	if g == nil || len(g.tabs) == 0 {
		p.launchTerminal(workbench.CLILaunch{})
		g = p.currentGroup()
		if g == nil || g.active == nil {
			return
		}
	}
	if g.active == nil {
		g.selectTab(g.tabs[len(g.tabs)-1])
	}
	g.active.takeFocus = true
	if g.side != 0 {
		g.side = 0
	} else {
		g.side = 1
	}
}

// Keep compact 24x24 targets across GUI and terminal surfaces. An open
// popover or split stays identifiable after the pointer moves away.
func shortcutButton(c *ui.Context, key, label, hint string, icon *ui.SVG, terminal, disabled, active bool) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(hint).Size(24, 24).Shrink(0).Padding(0).Radius(6).AlignItems(ui.Center).Justify(ui.Center).Disabled(disabled)
	t := c.Theme()
	fg, ink, hover, press := t.TextMuted, t.Text, t.SurfaceHover, t.SurfacePressed

	switch {
	case disabled:
	case b.Pressed():
		b.Background(press)
		fg = ink
	case active:
		b.Background(workspacePalette(c).selection)
		fg = t.Accent
		if terminal {
			b.Background(press)
		}
	case b.Hovered() || b.FocusVisible():
		b.Background(hover)
		fg = ink
	}
	b.Children(func() { ui.Icon(c, icon).Size(14, 14).TextColor(fg) })
	return b
}

func (p *NativePage) activeSessionRecord() (hub.Session, bool) {
	if p.selected == "" {
		return hub.Session{}, false
	}
	if p.detail.Session.ID == p.selected {
		return p.detail.Session, true
	}
	for _, s := range p.sessions {
		if s.ID == p.selected {
			return s, true
		}
	}
	return hub.Session{}, false
}

// Conversation controls belong to the compact 32px GUI session header bar.
// On empty welcome only [>_] and [⫿] remain in a 28px borderless top-right row.
func (p *NativePage) workspaceShortcuts(c *ui.Context, terminal, split bool) {
	shared := true
	if g := p.currentGroup(); !terminal && split && g != nil && g.side > 0 {
		shared = false
	}
	conversation := !terminal && p.selected != "" && !p.subagentViewing()
	if !shared && !conversation {
		return
	}
	if terminal {
		ui.Row(c.Key("workspace-shortcuts")).Label("Workspace shortcuts").FillWidth().Height(32).Shrink(0).AlignItems(ui.Center).Justify(ui.End).Gap(2).Padding(4, 12, 0, 12).Children(func() {
			p.buildWorkspaceShortcutControls(c, true, split, false, shared, false)
		})
		return
	}
	if !conversation {
		ui.Row(c.Key("workspace-shortcuts")).Label("Workspace shortcuts").FillWidth().Height(28).Shrink(0).AlignItems(ui.Center).Justify(ui.End).Gap(2).Padding(2, 12).Children(func() {
			if shared {
				p.buildWorkspaceShortcutControls(c, false, split, false, true, true)
			}
		})
		return
	}
	t := c.Theme()
	border := t.Border.Alpha(.38)
	bar := ui.Row(c.Key("workspace-shortcuts")).Label("Workspace shortcuts").FillWidth().Height(32).Shrink(0).AlignItems(ui.Center).Gap(10).Padding(0, 14).
		DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
			painter.Fill(ui.Rect{X: bounds.X, Y: bounds.Y + bounds.H - 1, W: bounds.W, H: 1}, border, 0)
		})
	bar.Children(func() {
		title := p.workspaceTitle()
		titleEl := ui.Text(c.Key("session-header-title"), title).FontSize(12.5).FontWeight(500).
			TextColor(t.Text.Alpha(.82)).SingleLine().Grow(1).MinWidth(0)
		kit.RichTooltip(c, titleEl, kit.RichTooltipProps{
			Title: title,
			Meta:  []kit.TooltipMeta{{Label: "目录", Value: p.workspaceLocation()}},
		})
		if session, ok := p.activeSessionRecord(); ok {
			titleEl.ContextMenu(func(m *ui.Menu) { p.buildSessionMenu(m, session) })
		}
		ui.Row(c.Key("session-controls")).AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
			p.buildWorkspaceViewSwitch(c)
			if shared {
				ui.Box(c).Width(1).Height(12).Margin(0, 4).Background(t.Border.Alpha(.55))
				p.buildWorkspaceShortcutControls(c, false, split, false, true, false)
			}
			p.conversationActionsButton(c)
		})
	})
}

func (p *NativePage) buildWorkspaceShortcutControls(c *ui.Context, terminal, split, conversation, shared, welcome bool) {
	w, _ := c.Size()
	busy := p.busy || p.workspaces.loading
	hint := "向右拆分  ⌘D"
	if split {
		hint = "合并标签页"
	}
	if conversation {
		p.buildWorkspaceViewSwitch(c)
		p.conversationActionsButton(c)
		if shared {
			ui.Box(c).Width(1).Height(12).Margin(0, 4).Background(c.Theme().Border.Alpha(.55))
		}
	}
	if !shared {
		return
	}
	if terminal {
		p.agentHandoff(c, true)
	}
	label, tip, blocked, run := p.continueAction(terminal)
	shortcutButton(c, "shell", label, tip, shellShortcut, terminal, blocked || !localTerminalSupported, false).OnClick(run)
	splitActive := split
	splitAction := p.toggleTerminalSplit
	if terminal && !split {
		g := p.currentGroup()
		if len(g.displayed()) > 1 {
			splitActive = true
			hint = "合并终端"
			splitAction = func() { g.panes = nil; g.active.takeFocus = true }
		} else {
			splitAction = func() { p.splitShell(g, false) }
		}
	}
	if !splitActive && w < 790 {
		hint = "拉宽窗口后可分栏"
	}
	shortcutButton(c, "split", "Toggle workspace split", hint, splitShortcut, terminal, busy || !splitActive && w < 790 || !localTerminalSupported, splitActive).OnClick(splitAction)
	if !welcome {
		d := p.displayFor(terminal)
		anchor := shortcutButton(c, "settings", "Workspace shortcut settings", "显示设置", workspaceIcon("sliders-horizontal"), terminal, false, d.open).OnClick(func() { d.open = !d.open })
		p.displayMenu(c, anchor, terminal)
	}
}
