//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

const (
	modelPickerRowHeight    = 31
	modelPickerHeaderHeight = 44
	modelPickerInset        = 8
	modelPickerMaxRows      = 9
)

type modelPickerColors struct {
	surface, rail, hover, selected, accent ui.Color
}

func modelPickerPalette(c *ui.Context) modelPickerColors {
	if c.Theme().Dark {
		return modelPickerColors{
			surface: ui.Hex("#292A28"), rail: ui.Hex("#232422"), hover: ui.Hex("#353634"),
			selected: ui.Hex("#323A32"), accent: ui.Hex("#B1DABA"),
		}
	}
	return modelPickerColors{
		surface: ui.Hex("#FFFFFF"), rail: ui.Hex("#F7F8F7"), hover: ui.Hex("#F0F2F0"),
		selected: ui.Hex("#EAF6EF"), accent: ui.Hex("#257454"),
	}
}

// Only format unaliased GPT identifiers. Selection, search and details retain
// the exact ID the provider returned.
func workspacePickerModelName(row *workspaceModelRow) string {
	if row.name != row.model {
		return row.name
	}
	rest, ok := strings.CutPrefix(row.name, "gpt-")
	if !ok || rest == "" || rest[0] < '0' || rest[0] > '9' {
		return row.name
	}
	version, suffix, found := strings.Cut(rest, "-")
	name := "GPT-" + version
	if !found {
		return name
	}
	if suffix == "" || suffix[0] < 'a' || suffix[0] > 'z' {
		return "GPT-" + rest
	}
	return name + " " + strings.ToUpper(suffix[:1]) + suffix[1:]
}

func (p *NativePage) modelPickerSearch(c *ui.Context, h workspaceModelPickerHost) {
	s, t := h.state, c.Theme()
	colors := modelPickerPalette(c)
	ui.Row(c.Key("search-row")).FillWidth().Height(modelPickerHeaderHeight).Shrink(0).Padding(0, 9, 0, 8).Gap(5).AlignItems(ui.Center).
		DrawOver(func(pt *ui.Painter, b ui.Rect) {
			pt.Fill(ui.Rect{X: b.X, Y: b.Y + b.H - 1, W: b.W, H: 1}, t.Text.Alpha(.09), 0)
		}).Children(func() {
		ui.Row(c.Key("model-search-box")).Grow(1).MinWidth(0).Height(30).Radius(8).Background(colors.rail).Padding(0, 6, 0, 9).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, workspaceIcon("search")).Size(15, 15).TextColor(t.TextMuted).Shrink(0)
			input := kit.StyleFieldText(c, ui.TextInputBase(c.Key("search"), &s.query)).Bind(&s.searchFocus).
				Label("Search models").Placeholder("搜索模型、账号或执行器").Grow(1).MinWidth(0).Height(30).
				Padding(0, 4).Background(ui.Transparent).OnChange(s.filter)
			input.OnTextKey(func(k ui.TextKey) bool {
				if k.Mods != 0 {
					return false
				}
				switch k.Key {
				case ui.KeyDown:
					p.moveWorkspaceModel(h, 0, false)
				case ui.KeyEnd, ui.KeyHome, ui.KeyUp:
					if s.query != "" {
						return false
					}
					index := len(s.visible) - 1
					if k.Key == ui.KeyHome {
						index = 0
					}
					p.moveWorkspaceModel(h, index, true)
				case ui.KeyEnter:
					if !h.blocked && s.active >= 0 && s.active < len(s.visible) {
						h.choose(s.visible[s.active])
					}
				default:
					return false
				}
				return true
			})
			if s.query != "" {
				workspaceIconAction(c, "clear-model-search", "Clear model search", "x").Tooltip("清空搜索").OnClick(func() {
					s.query = ""
					s.filter()
					s.searchFocus.RequestFocus()
				})
			}
		})
		if s.groups.Active() && len(s.rows) >= 4 {
			if s.group != "" {
				clear := ui.ButtonBase(c.Key("remove-group")).Label("Clear model series").Height(26).Padding(0, 7).Radius(6).Gap(4).Background(colors.selected).AlignItems(ui.Center).OnClick(func() {
					s.group = ""
					s.filter()
					s.searchFocus.RequestFocus()
				})
				clear.Children(func() {
					ui.Text(c, s.group).MaxWidth(70).TextColor(colors.accent).FontSize(12).SingleLine().TruncateMiddle()
					ui.Icon(c, workspaceIcon("x")).Size(12, 12).TextColor(colors.accent)
				})
			}
			filter := kit.IconButton(c, icon.Filter, "Filter model series", kit.IconButtonProps{Key: "model-filter", Tooltip: "筛选模型", OnClick: func() {
				s.filterOpen = !s.filterOpen
				s.config = ""
				s.hover.Reset()
			}}).AlignSelf(ui.Center).Expanded(s.filterOpen)
			if s.group != "" || s.filterOpen {
				filter.TextColor(colors.accent).Background(colors.selected)
			}
			if s.group != "" {
				filter.Tooltip("筛选模型 · " + s.group)
			}
			modelSeriesMenu(c, filter, s)
		}
		if s.codex != nil && (s.provider == s.codex.source || s.provider == "") {
			p.buildCodexRefresh(c, h)
		}
		if !h.actions && !h.autoCurrent {
			workspaceControlButton(c, "reset-default", "恢复自动", "ghost", h.blocked).Label("Reset default model").Tooltip("使用第一个可用模型").OnClick(func() { h.choose(0) })
		}
	})
}

func modelSeriesMenu(c *ui.Context, anchor ui.Element, s *workspaceModelPickerState) {
	_, height := c.Size()
	colors := modelPickerPalette(c)
	kit.Popover(c.Key("picker-group-filter"), anchor, &s.filterOpen, kit.PopoverProps{
		Label: "Model series", Width: 176, Configure: func(panel ui.Element) { panel.Padding(5).Gap(0).Background(colors.surface) },
	}, func() {
		ui.Scroll(c.Key("filters")).Column().FillWidth().MaxHeight(min(270, height*.55)).Children(func() {
			option := func(key, label string, count int) {
				active := key == s.group
				btn := ui.ButtonBase(c.Key("filter-"+key)).Role(ui.RoleRadio).Label("Filter model series: "+label).Checked(active).
					FillWidth().Height(30).Shrink(0).Radius(6).Padding(0, 9).Gap(6).AlignItems(ui.Center).
					OnClick(func() { s.group = key; s.filterOpen = false; s.filter(); s.searchFocus.RequestFocus() })
				if btn.Hovered() || btn.FocusVisible() {
					btn.Background(colors.hover)
				}
				btn.Children(func() {
					ui.Text(c, label).FontSize(workspaceFontBody).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
					if count > 0 {
						ui.Text(c, fmt.Sprint(count)).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
					}
					if active {
						ui.Icon(c, workspaceIcon("check")).Size(14, 14).TextColor(colors.accent)
					}
				})
			}
			option("", "全部", 0)
			for _, b := range s.groups.Buckets {
				option(b.Label, b.Label, b.Count)
			}
		})
	})
}

func (p *NativePage) modelPickerSources(c *ui.Context, h workspaceModelPickerHost, pickerWidth float32) {
	s, t := h.state, c.Theme()
	colors := modelPickerPalette(c)
	ui.Column(c.Key("sources")).Width(min(137, pickerWidth*.32)).Shrink(0).MinHeight(0).FillHeight().Background(colors.rail).Radius(0, 0, 0, 14).
		Padding(7, 6).Gap(4).Children(func() {
		ui.Scroll(c.Key("providers-scroll")).Label("Model connections").Column().FillWidth().MinHeight(0).Grow(1).Gap(1).Children(func() {
			for _, group := range []struct{ key, title string }{{"", ""}, {"local", "本机账号"}, {"api", "API 连接"}} {
				heading := group.title
				for _, source := range s.sources {
					if source.group != group.key {
						continue
					}
					if heading != "" {
						ui.Text(c, heading).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Padding(8, 9, 2, 9).SingleLine().Shrink(0)
						heading = ""
					}
					current := s.provider == source.key
					btn := ui.ButtonBase(c.Key("src-"+source.key+"-"+source.name)).Label("Filter models: "+source.name).
						FillWidth().MinWidth(0).Height(31).Shrink(0).Padding(0, 9).Gap(8).Radius(7).AlignItems(ui.Center).Justify(ui.Start).
						Selected(current).Tooltip(source.name).OnClick(func() {
						s.provider = source.key
						s.group = ""
						s.filter()
						s.searchFocus.RequestFocus()
						if s.codex != nil && source.key == s.codex.source {
							p.fetchCodexModels(h, false)
						}
					})
					ink, weight := t.Text.Alpha(.77), 400
					if current {
						btn.Background(colors.hover)
						ink, weight = t.Text, 550
					} else if btn.Hovered() || btn.FocusVisible() {
						btn.Background(t.Text.Alpha(.05))
						ink = t.Text
					}
					btn.Children(func() {
						ui.Icon(c, workspaceIcon(source.icon)).Size(15, 15).Shrink(0).TextColor(ink)
						ui.Text(c, source.name).FontSize(workspaceFontBody).FontWeight(weight).TextColor(ink).SingleLine().TruncateMiddle().MinWidth(0).Shrink(1)
					})
				}
			}
		})
		if h.actions {
			configure := ui.ButtonBase(c.Key("configure")).Label("Configure models").Height(31).FillWidth().Shrink(0).Padding(0, 9).Gap(8).
				AlignItems(ui.Center).Radius(7).Justify(ui.Start).TextColor(t.TextMuted).OnClick(func() { p.composer.closePopovers(); p.openConnections() })
			if configure.Hovered() || configure.FocusVisible() {
				configure.Background(colors.hover).TextColor(t.Text)
			}
			configure.Children(func() {
				ui.Icon(c, workspaceIcon("settings")).Size(15, 15)
				ui.Text(c, "配置模型").FontSize(workspaceFontBody).SingleLine()
			})
		}
	})
}
