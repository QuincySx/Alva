//go:build desktop

package hubdesktop

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/apps/webreader"
	"github.com/egoist/mygo/ui"
)

// The resource can be docked, split or detached, so only the panel itself
// can tell us whether the address and the surrounding actions fit together.
func browserCompact(c *ui.Context, bar ui.Element, breakpoint float32) bool {
	narrow := func(w float32) bool { return w > 0 && w < breakpoint }
	stack := narrow(bar.Bounds().W)
	bar.DrawOver(func(_ *ui.Painter, r ui.Rect) {
		if narrow(r.W) != stack {
			c.AnimationFrame()
		}
	})
	return stack
}

func (p *NativePage) browserAddressField(c *ui.Context, address string, landing bool) {
	r := &p.webReader
	t := c.Theme()
	height, buttonSize := float32(theme.ControlHeight), float32(24)
	if landing {
		height += theme.Space2
		buttonSize = 28
	}
	invalid := r.addressError != ""
	submit := func() { p.browseWorkspaceURL(r.address) }
	var field ui.Element
	bar := ui.Row(c.Key("location")).Grow(1).MinWidth(0).Height(height).AlignItems(ui.Center).Gap(2).Padding(0, 4, 0, 8)
	bar.Children(func() {
		ui.Row(c.Key("editor")).Grow(1).MinWidth(0).Height(height).AlignItems(ui.Center).Children(func() {
			field = kit.StyleFieldText(c, ui.TextInputBase(c.Key("address"), &r.address)).
				Label("Website address").Placeholder("输入网址").FillWidth().MinWidth(0).Height(height).Padding(0).OnSubmit(submit)
			if !landing {
				field.FontSize(12)
			}
			if !field.Focused() && address != "" && r.address == address {
				// Keep the native editor as the only hit target. At rest the
				// visible address ellipsizes instead of ending in half a glyph.
				// Query and fragment stay in the editor and the navigation target.
				label := browserReference(address)
				if label != address {
					label += "…"
				}
				field.TextColor(ui.Transparent)
				ui.Row(c.Key("display")).Absolute().Left(0).Right(0).Top(0).Bottom(0).PassThrough().AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).FontSize(12).SingleLine().FillWidth().MinWidth(0).PassThrough()
				})
				kit.Tooltip(c, field, label)
			}
		})
		if invalid {
			field.Error(r.addressError).OnChange(func() { r.addressError = "" })
		}
		if r.cancel != nil {
			kit.InlineAction(c, icon.Close, "取消网页读取", kit.InlineActionProps{Key: "cancel", Tooltip: "停止读取  Esc", OnClick: r.stop})
		}
		switch {
		case landing || r.address != address || address == "":
			open := kit.InlineAction(c, icon.ArrowRight, "打开网址", kit.InlineActionProps{
				Key: "go", Tooltip: "打开网址  ↵", Disabled: strings.TrimSpace(r.address) == "", OnClick: submit,
			}).Size(buttonSize, buttonSize).Radius(6)
			if !open.IsDisabled() {
				open.Background(t.Accent).TextColor(t.AccentText)
			}
		case r.cancel == nil && r.problem == "":
			kit.InlineAction(c, icon.Refresh, "刷新网页", kit.InlineActionProps{Key: "reload", OnClick: func() { p.browseWorkspaceURL(address) }})
		}
	})
	kit.FieldState{Focused: field.FocusVisible(), Editing: field.Focused(), Hovered: bar.Hovered(), Invalid: invalid}.Apply(c, bar)
}

func (p *NativePage) browserToolbar(c *ui.Context, address string, readable bool) {
	r := &p.webReader
	previous := r.index - 1
	if r.problem != "" || r.cancel != nil {
		previous = r.index
	}
	history := len(r.history) > 0 && (previous >= 0 || r.index+1 < len(r.history))
	bar := ui.Column(c.Key("toolbar")).FillWidth().Shrink(0).Gap(3)
	minWidth := float32(172)
	if history {
		minWidth += 2*theme.ControlIcon + 4
	}
	if readable {
		minWidth += 2*theme.ControlIcon + 4
	}
	stack := browserCompact(c, bar, minWidth) && (history || readable)
	bar.Children(func() {
		if stack {
			ui.Row(c.Key("location-row")).FillWidth().Children(func() { p.browserAddressField(c, address, false) })
		}
		if stack && r.addressError != "" {
			browserAddressProblem(c, r.addressError)
		}
		ui.Row(c.Key("address-bar")).FillWidth().Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
			if history {
				kit.IconButton(c, icon.ChevronLeft, "后退", kit.IconButtonProps{Key: "back", Disabled: previous < 0, OnClick: func() { r.restore(previous) }}).AlignSelf(ui.Center).Shrink(0)
				next := r.index + 1
				kit.IconButton(c, icon.ChevronRight, "前进", kit.IconButtonProps{Key: "forward", Disabled: next >= len(r.history), OnClick: func() { r.restore(next) }}).AlignSelf(ui.Center).Shrink(0)
			}
			if stack {
				ui.Spacer(c).Grow(1)
			} else {
				p.browserAddressField(c, address, false)
			}
			if readable {
				kit.IconButton(c, icon.Target, "拾取页面元素", kit.IconButtonProps{
					Key: "browser-inspect-toggle", Selected: r.inspecting,
					Tooltip: "拾取页面元素并引用到对话（Esc 退出）",
					OnClick: func() { r.inspecting = !r.inspecting; r.picked = nil },
				}).AlignSelf(ui.Center).Shrink(0)
				kit.IconButton(c, icon.External, "在系统浏览器中打开", kit.IconButtonProps{Key: "external", OnClick: func() { r.openExternal(c, address) }}).AlignSelf(ui.Center).Shrink(0)
			}
		})
		if !stack && r.addressError != "" {
			browserAddressProblem(c, r.addressError)
		}
	})
}

func (p *NativePage) browserStatus(c *ui.Context, doc webreader.Document, address, problem string) {
	r := &p.webReader
	t := c.Theme()
	if r.cancel != nil {
		p.browserReading(c, address)
		return
	}
	ui.Column(c.Key("reader-status")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Padding(0, 12).Children(func() {
		if address == "" {
			ui.Column(c.Key("landing")).FillWidth().MaxWidth(420).Gap(12).Children(func() {
				ui.Row(c.Key("identity")).Gap(7).AlignItems(ui.Center).Children(func() {
					kit.Icon(c, icon.Globe, kit.IconProps{Tone: kit.ToneSecondary})
					ui.Text(c, "网页阅读").Role(ui.RoleHeading).FontSize(17).FontWeight(600)
				})
				ui.Row(c.Key("initial-location")).FillWidth().Children(func() { p.browserAddressField(c, address, true) })
				if r.addressError != "" {
					browserAddressProblem(c, r.addressError)
				}
			})
			return
		}
		location := browserHost(address)
		if doc.Title != "" && !browserLoadingLabel(doc.Title) {
			location = doc.Title + "  ·  " + location
		}
		glyph, color := icon.Globe, t.TextMuted
		if r.problem != "" && r.problem != "已停止读取" {
			glyph, color = icon.Warning, t.Warning
		}
		kit.Icon(c, glyph, kit.IconProps{}).Size(24, 24).TextColor(color)
		ui.Text(c, problem).Role(ui.RoleStatus).FontSize(15).FontWeight(600).Wrap().FillWidth().TextAlign(ui.Center).Margin(10, 0, 0, 0)
		ui.Text(c, location).SingleLine().MaxWidthPercent(100).TruncateMiddle().TextColor(t.TextMuted).FontSize(12).Margin(4, 0, 0, 0)
		ui.Row(c.Key("recovery")).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Wrap().Gap(6).Margin(14, 0, 0, 0).Children(func() {
			external := kit.ButtonProps{Key: "external", Icon: icon.External, Kind: kit.Primary, OnClick: func() { r.openExternal(c, address) }}
			if r.problem != "" {
				kit.Button(c, "重试", kit.ButtonProps{Key: "retry", Icon: icon.Refresh, Kind: kit.Primary, OnClick: func() { p.browseWorkspaceURL(address) }}).Shrink(0)
				external.Kind = kit.Ghost
			}
			kit.Button(c, "在系统浏览器中打开", external).Shrink(0)
		})
	})
}

func browserAddressProblem(c *ui.Context, problem string) {
	ui.Text(c, problem).Role(ui.RoleStatus).TextColor(c.Theme().Danger).FontSize(12).FillWidth().Wrap()
}

func browserHost(address string) string {
	if u, err := url.Parse(address); err == nil {
		return u.Host
	}
	return ""
}

func (p *NativePage) browserReading(c *ui.Context, address string) {
	elapsed := time.Since(p.webReader.started)
	c.After(time.Second - elapsed%time.Second)
	t := c.Theme()
	ui.Column(c.Key("reading")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Center).Clip().Children(func() {
		ui.Column(c.Key("progress")).FillWidth().MaxWidth(workspaceReadingWidth).Padding(16, 12).Gap(10).Children(func() {
			ui.Row(c.Key("status")).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
				p.workspaceLoadingIcon(c, 16, t.Accent)
				ui.Text(c, "正在读取网页").Role(ui.RoleStatus).FontSize(14).FontWeight(500).SingleLine().Shrink(0)
				ui.Spacer(c).Grow(1)
				if elapsed >= time.Second {
					ui.Text(c, fmt.Sprintf("%d 秒", int(elapsed.Seconds()))).TextColor(t.TextMuted).FontSize(12).SingleLine().Shrink(0)
				}
			})
			ui.Text(c, browserHost(address)).FillWidth().SingleLine().TruncateMiddle().TextColor(t.TextMuted).FontSize(12)
			// Static lines mark where the article will appear; the reader has no
			// byte-count progress and must not suggest a fictitious percentage.
			ui.Column(c.Key("preview")).FillWidth().Gap(12).Margin(14, 0, 0, 0).Children(func() {
				for i, w := range []float32{56, 95, 88, 69} {
					line := ui.Box(c.Key(i)).WidthPercent(w).Height(9).Radius(4).Background(t.SurfaceHover)
					if i == 0 {
						line.Height(14).Margin(0, 0, 7, 0)
					}
				}
			})
		})
	})
}
