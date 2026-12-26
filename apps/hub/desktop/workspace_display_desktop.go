//go:build desktop

package hubdesktop

import (
	"fmt"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// Quick display overrides are local to this window. The settings page still
// owns the default reading preferences for new windows.
type workspaceDisplay struct {
	open     bool
	size     int
	width    string
	hasWidth bool
}

func (p *NativePage) displayPreferences(terminal bool) hub.Preferences {
	if terminal {
		if g := p.currentGroup(); g != nil && g.active != nil {
			return g.active.displayPreferences()
		}
	}
	pref := p.readingPreferences()
	d := p.displayFor(terminal)
	if d.size != 0 {
		pref.FontSize = d.size
	}
	if d.hasWidth {
		pref.ReadingWidth = d.width
	}
	return pref
}
func (p *NativePage) displayFor(terminal bool) *workspaceDisplay {
	if terminal {
		if g := p.currentGroup(); g != nil && g.active != nil {
			return &g.active.display
		}
	}
	return &p.termDeck.display
}
func (p *NativePage) zoomWorkspace(terminal bool, delta int) {
	d := p.displayFor(terminal)
	if delta == 0 {
		d.size = 0
		return
	}
	d.size = max(10, min(32, p.displayPreferences(terminal).FontSize+delta))
	base := terminalDefaultSize
	if !terminal {
		base = p.readingPreferences().FontSize
	}
	if d.size == base {
		d.size = 0
	}
}
func (p *NativePage) workspaceDisplayKeys(c *ui.Context) {
	if p.pane != "" || p.workspaceResourcesFullWidth() {
		return
	}
	w, _ := c.Size()
	g := p.currentGroup()
	p.terminalTabKeys(c, g)
	terminal := g != nil && g.active != nil && (g.side == 0 || w < 790 || g.active.view != nil && g.active.view.input != nil)
	zoom := func(delta int) func() { return func() { p.zoomWorkspace(terminal, delta) } }
	c.OnShortcut(ui.Cmd, ui.KeyEqual, zoom(1))
	c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyEqual, zoom(1))
	c.OnShortcut(ui.Cmd, ui.KeyMinus, zoom(-1))
	c.OnShortcut(ui.Cmd, ui.Key0, zoom(0))
	if localTerminalSupported && w >= 790 && !p.busy && !p.workspaces.loading {
		if terminal {
			c.OnShortcut(ui.Cmd|ui.Shift, ui.KeyD, func() { p.splitShell(g, true) })
		}
		c.OnShortcut(ui.Cmd, ui.KeyD, func() {
			if terminal {
				p.splitShell(g, false)
				return
			}
			if g != nil && g.active != nil && g.side != 0 {
				g.side = 1
				g.active.takeFocus = true
				return
			}
			p.toggleTerminalSplit()
		})
	}
}
func (p *NativePage) displayMenu(c *ui.Context, anchor ui.Element, terminal bool) {
	d := p.displayFor(terminal)
	if !d.open {
		return
	}
	pref := p.displayPreferences(terminal)
	palette := theme.Of(c)
	text, muted := theme.UI(palette.Text), theme.UI(palette.Secondary)
	kit.Popover(c.Key("display"), anchor, &d.open, kit.PopoverProps{Transparent: terminal, Label: "显示设置", Width: 216, Configure: func(panel ui.Element) {
		if terminal {
			shadow := palette.Popup
			panel.Background(theme.UI(palette.Surface)).Radius(theme.RadiusCard).Gap(theme.Space1).Border(1, theme.UI(palette.Border)).Shadow(shadow.X, shadow.Y, shadow.Blur, shadow.Spread, theme.UI(shadow.Color))
		}
		panel.AttachTo(anchor, ui.AnchorBottomRight, ui.AnchorTopRight).Margin(5, 0, 0, 0).Padding(8)
	}}, func() {
		heading := func(title, value string) {
			ui.Row(c).FillWidth().Height(26).Padding(0, 8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(muted)
				ui.Spacer(c)
				ui.Text(c, value).FontSize(12).TextColor(muted)
			})
		}
		heading("文字大小", fmt.Sprintf("%d px", pref.FontSize))
		for _, item := range []struct {
			title, sign, key string
			step             int
			disabled         bool
		}{
			{"增大字体大小", "＋", "⌘=", 1, pref.FontSize >= 32}, {"减小字体大小", "−", "⌘−", -1, pref.FontSize <= 10}, {"重置", "↺", "⌘0", 0, d.size == 0},
		} {
			button := ui.ButtonBase(c.Key(item.title)).Label(item.title).FillWidth().Height(30).Padding(0, 8).Gap(8).AlignItems(ui.Center).Radius(6).Disabled(item.disabled).OnClick(func() { p.zoomWorkspace(terminal, item.step) })
			if !item.disabled && (button.Hovered() || button.FocusVisible()) {
				button.Background(theme.UI(palette.Hover))
			}
			button.Children(func() {
				ui.Text(c, item.sign).Width(16).TextColor(muted)
				ui.Text(c, item.title).FontSize(13).TextColor(text)
				ui.Spacer(c)
				ui.Text(c, item.key).TextColor(muted).FontSize(12)
			})
		}
		ui.Box(c).Height(1).FillWidth().Background(theme.UI(palette.Border)).Margin(4, 0)
		heading("宽度", "")
		for _, item := range []struct{ name, width string }{{"舒适", ""}, {"宽", "wide"}, {"全宽", "full"}} {
			selected := pref.ReadingWidth == item.width || (item.width == "" && pref.ReadingWidth == "narrow")
			b := ui.ButtonBase(c.Key(item.name)).Label(item.name).FillWidth().Height(30).Padding(0, 8).Gap(8).AlignItems(ui.Center).Justify(ui.Start).Radius(6).Selected(selected).Background(ui.Transparent).TextColor(text).OnClick(func() {
				d.hasWidth = true
				d.width = item.width
				d.open = false
				if terminal {
					if g := p.currentGroup(); g != nil && g.active != nil && d == &g.active.display {
						g.active.takeFocus = true
					}
				}
			})
			if b.Hovered() || b.FocusVisible() {
				b.Background(theme.UI(palette.Hover))
			}
			b.Children(func() {
				mark := ""
				if selected {
					mark = "●"
				}
				ui.Text(c, mark).Width(16).FontSize(10).TextColor(theme.UI(palette.Accent))
				ui.Text(c, item.name).FontSize(13).TextColor(text)
			})
		}
	})
}

func (r *terminalWorkspace) displayPreferences() hub.Preferences {
	pref := hub.Preferences{FontSize: terminalDefaultSize, ReadingWidth: "full"}
	if r.display.size != 0 {
		pref.FontSize = r.display.size
	}
	if r.display.hasWidth {
		pref.ReadingWidth = r.display.width
	}
	return pref
}
