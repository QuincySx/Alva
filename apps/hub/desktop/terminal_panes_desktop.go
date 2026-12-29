//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
	"slices"
)

// Panes are references to existing tabs. Only the focused tab owns a writer.
func (p *NativePage) splitShell(g *terminalGroup, stacked bool) {
	if g == nil || g != p.currentGroup() || g.active == nil || g.confirm != nil || p.busy || p.workspaces.loading {
		return
	}
	prev := g.active
	panes := slices.Clone(g.panes)
	if !slices.Contains(panes, prev) {
		panes = []*terminalWorkspace{prev}
	}
	if len(panes) >= 4 {
		return
	}
	p.launchTerminalIn(prev.launchDir, workbench.CLILaunch{})
	if g.active == prev {
		prev.problem = p.problem
		return
	}
	g.panes = slices.Insert(panes, slices.Index(panes, prev)+1, g.active)
	g.stacked = stacked
	g.side = 0
}
func (g *terminalGroup) removePane(r *terminalWorkspace) {
	if i := slices.Index(g.panes, r); i >= 0 {
		g.panes = slices.Delete(g.panes, i, i+1)
	}
	if len(g.panes) < 2 {
		g.panes = nil
	}
}
func (g *terminalGroup) displayed() []*terminalWorkspace {
	if len(g.panes) > 1 && slices.Contains(g.panes, g.active) {
		return g.panes
	}
	return []*terminalWorkspace{g.active}
}
func (p *NativePage) terminalPanes(c *ui.Context, g *terminalGroup) {
	if g.active == nil {
		return
	}
	panes := slices.Clone(g.displayed())
	d := &p.termDeck
	d.painted = append(d.painted, panes...)
	layout := ui.Row(c.Key("terminal-body")).Grow(1).MinHeight(0).FillWidth().Gap(0)
	if g.stacked && len(panes) > 1 {
		layout.Column()
	}
	layout.Children(func() {
		for i, r := range panes {
			col := ui.Column(c.Key("pane-"+r.tabKey)).Label("Terminal pane "+r.tabKey).MinWidth(0).MinHeight(0).Grow(1).Basis(0).Padding(0, 16)
			// Search and history controls own focus without a PTY writer.
			if col.FocusWithin() {
				d.focused = r
			}
			if len(panes) == 1 {
				col.FillHeight()
			} else {
				if g.stacked {
					col.FillWidth()
				} else {
					col.FillHeight()
				}
				if len(panes) == 2 && !g.stacked && i == 0 && g.paneWidth > 0 {
					col.Grow(0).Basis(g.paneWidth).MaxWidthPercent(80)
				}
				if i > 0 {
					divider := c.Theme().Border
					stacked := g.stacked
					col.DrawOver(func(pt *ui.Painter, r ui.Rect) {
						if stacked {
							pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, divider, 0)
						} else {
							pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: 1, H: r.H}, divider, 0)
						}
					})
				}
			}
			col.Children(func() {
				v := r.view
				if v == nil {
					return
				}
				if len(panes) > 1 {
					color := c.Theme().Border.Alpha(.45)
					if r == g.active {
						color = c.Theme().Accent
					}
					ui.Box(c).Width(24).Height(2).Radius(1).Margin(2, 0, 6, 0).AlignSelf(ui.Start).Background(color)
					if len(panes) == 2 && !g.stacked && i == 0 {
						width := col.Bounds().W
						workspaceSplitter(c, &g.paneDivider, workspaceSplitterSpec{key: "terminal-divider", label: "Resize terminal split", tooltip: "调整分屏宽度", minimum: 140, maximum: max(160, layout.Bounds().W-140), width: width, direction: 1, valid: func() bool { return len(g.panes) == 2 }, resize: func(n float32) { g.paneWidth = max(140, min(n, layout.Bounds().W-140)) }, reset: func() { g.paneWidth = 0 }}).Right(-4)
					}
				}
				p.terminalNotice(c, g, r)
				if g.active == r && g.confirm == nil && !v.history.search && v.input == nil && v.problem == "" && r.takeFocus {
					v.enableInput(p)
					if v.input != nil {
						r.takeFocus = false
					}
				}
				v.history.buildBar(c, v)
				v.build(c.Key(r.tabKey), p)
				p.buildTerminalCLITranslateBar(c, r)
			})
		}
	})
}
func (d *terminalDeck) syncVisible() {
	for _, old := range d.visible {
		if !slices.Contains(d.painted, old) {
			old.local.SetVisible(false)
			if old.view != nil {
				old.view.release()
			}
		}
	}
	for _, r := range d.painted {
		if !slices.Contains(d.visible, r) {
			r.local.SetVisible(true)
		}
	}
	d.visible = append(d.visible[:0], d.painted...)
}
