//go:build desktop

package hubdesktop

import (
	"time"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// Inline recovery is a secondary action. The status owns the error color.
// Only use Refresh for retrying the same operation, never for starting a new session.
func workspaceRetry(c *ui.Context, key, label string, disabled bool, retry func()) ui.Element {
	return kit.Button(c, label, kit.ButtonProps{Key: key, Kind: kit.Ghost, Icon: icon.Refresh, Disabled: disabled, OnClick: retry}).AlignSelf(ui.Center)
}

// These values map cmp_alva_button / cmp_alva_input, rather than MyGo's
// density-dependent defaults. Colors remain the committed Alva theme roles.
func workspaceControlButton(c *ui.Context, key, text, kind string, disabled ...bool) ui.Element {
	return workspaceControlIconButton(c, key, text, "", kind, disabled...)
}

func workspaceControlIconButton(c *ui.Context, key, text, icon, kind string, disabled ...bool) ui.Element {
	return workspaceControlButtonState(c, key, text, icon, kind, false, disabled...)
}

// Busy actions stay focusable and keep their name. The callback is gated here;
// service handlers still own admission and reject duplicate in-flight work.
func workspaceControlAction(c *ui.Context, key, text, icon, kind string, busy bool, action func(), disabled ...bool) ui.Element {
	return workspaceControlActionMotion(c, key, text, icon, kind, busy, c.Preferences().ReduceMotion, action, disabled...)
}
func (p *NativePage) workspaceControlAction(c *ui.Context, key, text, icon, kind string, busy bool, action func(), disabled ...bool) ui.Element {
	return workspaceControlActionMotion(c, key, text, icon, kind, busy, p.reducedMotion(c), action, disabled...)
}
func workspaceControlActionMotion(c *ui.Context, key, text, icon, kind string, busy, reduced bool, action func(), disabled ...bool) ui.Element {
	return workspaceControlButtonMotion(c, key, text, icon, kind, busy, reduced, disabled...).OnClick(func() {
		if !busy {
			action()
		}
	})
}

func workspaceControlButtonState(c *ui.Context, key, text, icon, kind string, busy bool, disabled ...bool) ui.Element {
	return workspaceControlButtonMotion(c, key, text, icon, kind, busy, c.Preferences().ReduceMotion, disabled...)
}
func workspaceControlButtonMotion(c *ui.Context, key, text, icon, kind string, busy, reduced bool, disabled ...bool) ui.Element {
	t := c.Theme()
	palette := workspacePalette(c)
	suggestion := kind == "suggestion"
	if suggestion {
		kind = "ghost"
	}
	fill, color := t.Surface, t.Text
	border := t.Border
	switch kind {
	case "primary":
		fill, color = t.Accent, theme.UI(theme.Of(c).OnAccent)
		border = fill
	case "ghost":
		fill, color = ui.Transparent, t.TextMuted
		border = ui.Transparent
	case "danger":
		fill, color = ui.Transparent, t.Danger
		border = ui.Transparent
	default:
		if busy {
			fill, border = palette.subtle, palette.subtle
		}
	}
	b := ui.ButtonBase(c.Key(key)).Label(text).Height(workspaceControlHeight).Padding(0, 8).Gap(8).
		AlignItems(ui.Center).Justify(ui.Center).AlignSelf(ui.Start).Radius(8).
		Disabled(!busy && len(disabled) != 0 && disabled[0]).Background(fill).TextColor(color).FontSize(workspaceFontBody).FontWeight(400).LineHeight(1.5).FocusRing(false)
	// Disabled intent arrives before the children are built. MyGo owns input,
	// focus, accessibility and its native 0.5 disabled subtree opacity.
	if b.IsDisabled() {
		fill, border, color = palette.subtle, palette.subtle, t.TextMuted
		if kind == "ghost" {
			fill, border = ui.Transparent, ui.Transparent
		}
		b.Background(fill)
	}
	switch {
	case !busy && !b.IsDisabled() && b.Pressed():
		if kind == "primary" {
			b.Opacity(.96)
		} else {
			fill = palette.hover
			if kind == "danger" {
				fill, color = t.Danger, t.Surface
			} else if kind == "ghost" {
				color = t.Text
			}
			if kind != "ghost" && kind != "danger" {
				border = fill
			}
			b.Background(fill)
		}
	case !busy && !b.IsDisabled() && b.Hovered():
		if kind == "primary" {
			b.Opacity(.98)
		} else {
			fill = palette.hover
			if kind == "ghost" {
				fill = palette.subtle
			} else if kind == "danger" {
				fill = palette.dangerBg
			}
			if kind != "ghost" && kind != "danger" {
				border = fill
			}
			b.Background(fill)
		}
	}
	b.TextColor(color)
	if busy {
		b.Description("正在处理，请等待完成。")
	}
	// Exit transitions can retain this painting after its build pass ends.
	// Keep immutable paint state, not a frame-scoped Element, in the callback.
	focused := !b.IsDisabled() && b.FocusVisible()
	b.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if focused {
			outer := ui.Rect{X: r.X - 1.5, Y: r.Y - 1.5, W: r.W + 3, H: r.H + 3}
			p.Stroke(outer, t.Accent.Alpha(.18), 9.5, 3)
			p.Stroke(r, t.Accent, 8, 1)
		} else {
			p.Stroke(r, border, 8, 1)
		}
	})
	b.Children(func() {
		if icon != "" {
			if busy {
				workspaceLoadingIconMotion(c.Key("activity"), workspaceIconSmall, color, reduced)
			} else {
				glyph := ui.Icon(c, workspaceIcon(icon)).Size(workspaceIconSmall, workspaceIconSmall).Shrink(0)
				if suggestion && !b.IsDisabled() {
					glyph.TextColor(t.Accent)
				}
			}
		}
		if text != "" {
			label := ui.Text(c, text).FontSize(workspaceFontBody).FontWeight(400).LineHeight(1.5).SingleLine()
			if busy && icon == "" {
				label.Opacity(0)
				ui.Box(c.Key("loading-overlay")).Absolute().Top(0).Right(0).Bottom(0).Left(0).Center().Children(func() {
					workspaceLoadingIconMotion(c.Key("activity"), workspaceIconSmall, color, reduced)
				})
			}
		}
	})
	return b
}

func workspaceLoadingIcon(c *ui.Context, size float32, color ui.Color) ui.Element {
	return workspaceLoadingIconMotion(c, size, color, c.Preferences().ReduceMotion)
}
func (p *NativePage) reducedMotion(c *ui.Context) bool {
	return c.Preferences().ReduceMotion || p.readingPreferences().ReducedMotion
}
func (p *NativePage) workspaceLoadingIcon(c *ui.Context, size float32, color ui.Color) ui.Element {
	return workspaceLoadingIconMotion(c, size, color, p.reducedMotion(c))
}
func workspaceLoadingIconMotion(c *ui.Context, size float32, color ui.Color, reduced bool) ui.Element {
	svg := workspaceIcon("loader-circle")
	return ui.Box(c).Label("Loading indicator").Role(ui.RoleProgress).Size(size, size).Shrink(0).
		Draw(func(p *ui.Painter, r ui.Rect) {
			if reduced {
				p.Icon(svg, r, color)
				return
			}
			// Paint-only rotation shares the unrotated SVG mask. It neither
			// rebuilds the page nor creates a timer/goroutine per control.
			period := theme.MotionSpinner.Milliseconds()
			angle := float32(p.Now().UnixMilli()%period) * 360 / float32(period)
			p.Transform(ui.Rotation(angle), r.X+r.W/2, r.Y+r.H/2, func() { p.Icon(svg, r, color) })
			p.After(35 * time.Millisecond)
		})
}

func workspaceControlInput(c *ui.Context, key string, value *string) ui.Element {
	t := c.Theme()
	e := ui.TextInputBase(c.Key(key), value).Height(workspaceControlHeight).Padding(0, 8).Radius(8).
		FontSize(workspaceFontBody).FontWeight(400).LineHeight(1.5).Background(workspacePalette(c).subtle).
		TextColor(t.Text).FocusRing(false)
	if e.Focused() || e.FocusVisible() {
		e.Background(t.Surface)
	}
	workspaceControlInputBorder(e, t, t.Border)
	return e
}

// workspaceControlSwitch paints the Foundation Alva Switch while SwitchBase
// retains native keyboard, checked-state and accessibility semantics.
func workspaceControlSwitch(c *ui.Context, key string, value *bool, disabled bool) ui.Element {
	t := c.Theme()
	b := ui.SwitchBase(c.Key(key), value).Size(38, 24).Radius(12).Disabled(disabled).FocusRing(false)
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		track, thumb, stroke := workspacePalette(c).subtle, t.TextMuted, t.Border
		x := r.X + 4
		if *value {
			x = r.X + 18
			if !disabled {
				track, thumb, stroke = t.Accent, t.AccentText, t.Accent
			}
		}
		p.Fill(r, track, 12)
		p.Stroke(r, stroke, 12, 1)
		p.Fill(ui.Rect{X: x, Y: r.Y + 4, W: 16, H: 16}, thumb, 8)
		if b.FocusVisible() {
			outer := ui.Rect{X: r.X - 1.5, Y: r.Y - 1.5, W: r.W + 3, H: r.H + 3}
			p.Stroke(outer, t.Accent.Alpha(.18), 13.5, 3)
			p.Stroke(r, t.Accent, 12, 1)
		}
	})
	return b
}

// Password uses Input.Kind=Password's two 16px slots. Revealing is an
// explicit page-local choice and only ever displays the supplied draft.
func workspaceControlPassword(c *ui.Context, key string, value *string, reveal *bool, disabled bool) ui.Element {
	t := c.Theme()
	var input ui.Element
	container := ui.Row(c.Key(key+"-control")).Label("API Key password control").FillWidth().Height(workspaceControlHeight).Padding(0, 8).Gap(8).
		AlignItems(ui.Center).Radius(8).Background(workspacePalette(c).subtle).Disabled(disabled).Children(func() {
		ui.Icon(c, workspaceIcon("key-round")).Label("API Key leading icon").Size(workspaceIconSmall, workspaceIconSmall).Shrink(0).TextColor(t.TextMuted)
		input = ui.TextInputBase(c.Key(key), value).Grow(1).MinWidth(0).Height(workspaceControlHeight).Padding(0).
			FontSize(workspaceFontBody).FontWeight(400).LineHeight(1.5).TextColor(t.Text).FocusRing(false)
		if !*reveal {
			input.Password()
		}
		ui.ButtonBase(c.Key(key + "-reveal")).Label("Toggle API Key visibility").Tooltip("显示或隐藏本窗 Key 草稿").
			Width(workspaceIconSmall).Height(workspaceControlHeight).Padding(0).AlignItems(ui.Center).Justify(ui.Center).TextColor(t.TextMuted).
			OnClick(func() { *reveal = !*reveal }).Children(func() {
			ui.Icon(c, workspaceIcon("eye")).Label("API Key reveal icon").Size(workspaceIconSmall, workspaceIconSmall).Shrink(0)
		})
	})
	active := !disabled && (input.Focused() || input.FocusVisible())
	hovered := !disabled && (container.Hovered() || input.Hovered())
	if active {
		container.Background(t.Surface)
	}
	container.DrawOver(func(p *ui.Painter, r ui.Rect) {
		paintWorkspaceInputStroke(p, r, 8, t, t.Border, active, hovered)
	})
	return input
}

func workspaceControlTextArea(c *ui.Context, key string, value *string) ui.Element {
	t := c.Theme()
	e := ui.TextAreaBase(c.Key(key), value).Padding(12).Radius(8).
		FontSize(workspaceFontBody).FontWeight(400).LineHeight(1.5).Background(workspacePalette(c).subtle).
		TextColor(t.Text).FocusRing(false)
	if e.Focused() || e.FocusVisible() {
		e.Background(t.Surface)
	}
	workspaceControlInputBorder(e, t, t.Border)
	return e
}

func paintWorkspaceInputStroke(p *ui.Painter, r ui.Rect, radius float32, t *ui.Theme, border ui.Color, active, hovered bool) {
	if active {
		ring := t.Accent
		if border != t.Border {
			ring = border
		}
		outer := ui.Rect{X: r.X - 1.5, Y: r.Y - 1.5, W: r.W + 3, H: r.H + 3}
		p.Stroke(outer, ring.Alpha(.16), radius+1.5, 3)
		p.Stroke(r, ring.Mix(t.Border, .12), radius, 1)
		return
	}
	stroke := border
	if hovered && border == t.Border {
		stroke = border.Mix(t.Text, .14)
	}
	p.Stroke(r, stroke, radius, 1)
}

func workspaceControlInputBorder(e ui.Element, t *ui.Theme, border ui.Color) {
	active := !e.IsDisabled() && (e.Focused() || e.FocusVisible())
	hovered := !e.IsDisabled() && e.Hovered()
	e.DrawOver(func(p *ui.Painter, r ui.Rect) {
		paintWorkspaceInputStroke(p, r, 8, t, border, active, hovered)
	})
}

func workspaceControlSelect(c *ui.Context, key string, value *string, options []string) ui.Element {
	return workspaceControlSelectAppearance(c, key, value, options, false)
}

// SettingRow uses a compact value trigger; the same native popup/keyboard
// implementation serves ordinary bordered inputs and borderless value rows.
func workspaceControlValueSelect(c *ui.Context, key string, value *string, options []string) ui.Element {
	return workspaceControlSelectAppearance(c, key, value, options, true)
}

func workspaceControlSelectAppearance(c *ui.Context, key string, value *string, options []string, plain bool) ui.Element {
	choices := make([]kit.Option[string], len(options))
	for i, option := range options {
		choices[i] = kit.Option[string]{Value: option, Label: option}
	}
	return kit.Select(c, value, choices, kit.SelectProps{Key: key, Placeholder: *value, Plain: plain})
}

func workspaceControlCheckbox(c *ui.Context, key string, value *bool, text string) ui.Element {
	t := c.Theme()
	b := ui.CheckboxBase(c.Key(key), value).Label(text).Height(32).Gap(8).AlignItems(ui.Center)
	b.Children(func() {
		boxBorder := workspacePalette(c).controlBorder
		if b.Hovered() {
			boxBorder = boxBorder.Mix(t.Text, .2)
		}
		mark := ui.Box(c).Size(18, 18).Shrink(0).Radius(5).Background(t.Surface).
			Border(1, boxBorder).AlignItems(ui.Center).Justify(ui.Center)
		if *value {
			mark.Background(t.Accent).Border(1, t.Accent).Children(func() {
				ui.Icon(c, workspaceIcon("check")).Size(workspaceIconSmall, workspaceIconSmall).TextColor(t.AccentText)
			})
		}
		ui.Text(c, text).FontSize(workspaceFontBody).LineHeight(1.5).SingleLine().MinWidth(0)
	})
	return b
}
