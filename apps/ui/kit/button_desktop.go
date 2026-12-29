//go:build desktop

package kit

import (
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/audit"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/force"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// ButtonKind is the design Kind axis. Secondary is the zero value, the design default.
type ButtonKind uint8

const (
	Secondary ButtonKind = iota
	Primary
	Ghost
	Danger
)

// ButtonProps configure Button. The zero value is an enabled Secondary text button.
type ButtonProps struct {
	Kind ButtonKind
	// Icon is the leading icon; while Busy the loader replaces it.
	Icon icon.Name
	// LeadingSVG lets a host use its own glyph in the same slot and loading state as Icon.
	LeadingSVG *ui.SVG
	// TrailingIcon sits after the label; while Busy and without a leading Icon the loader replaces it.
	TrailingIcon icon.Name
	// IconOnly shows just the icon: the label stays as the accessible name and tooltip.
	IconOnly bool
	// Busy keeps width, name and focus, exposes a busy state and ignores repeated activation.
	Busy bool
	// Disabled removes the control from input and Tab order. Busy takes priority while it lasts.
	Disabled bool
	// Tooltip overrides the tooltip text; IconOnly buttons default to the label.
	Tooltip string
	// OnClick runs on activation unless Busy or Disabled. Use it instead of Clicked(), which MyGo cannot gate.
	OnClick func()
	Key     string
}

type buttonLook struct {
	fill, text, border ui.Color
}

// Resolve intent before interaction state. A busy action retains its normal
// silhouette and contrast even if its caller also requests Disabled.
func buttonColors(p theme.Palette, kind ButtonKind, hovered, pressed, busy, disabled bool) buttonLook {
	surface, text, muted := col(p.Surface), col(p.Text), col(p.Secondary)
	border, ctrlBorder := col(p.Border), col(p.ControlBorder)
	if disabled {
		fill, edge := col(p.Subtle), border.Alpha(.7)
		if kind == Ghost {
			fill, edge = ui.Transparent, ui.Transparent
		}
		return buttonLook{fill: fill, text: muted, border: edge}
	}
	if busy {
		hovered, pressed = false, false
	}
	switch kind {
	case Primary:
		// Soft Native vibrant accent primary CTA ("用一支强调色贯穿主按钮、选中项和焦点环").
		fill := col(p.Accent)
		if pressed {
			fill = fill.Mix(text, .20)
		} else if hovered {
			fill = fill.Mix(text, .10)
		}
		return buttonLook{fill: fill, text: col(p.OnAccent)}
	case Ghost:
		if pressed {
			return buttonLook{fill: col(p.Hover), text: text}
		}
		if hovered {
			return buttonLook{fill: col(p.Subtle), text: text}
		}
		return buttonLook{text: muted}
	case Danger:
		if pressed {
			return buttonLook{fill: col(p.Danger), text: surface}
		}
		if hovered {
			return buttonLook{fill: col(p.DangerBg), text: col(p.Danger), border: col(p.Danger).Alpha(.28)}
		}
		return buttonLook{text: col(p.Danger)}
	default:
		// Soft Native flat in-card control: calm subtle fill + whisper hairline, zero shadow.
		fill, edge := col(p.Subtle), border.Alpha(.75)
		if pressed {
			fill, edge = col(p.Hover).Mix(text, .06), border.Mix(ctrlBorder, .35)
		} else if hovered {
			fill, edge = col(p.Hover), border.Mix(ctrlBorder, .20)
		}
		return buttonLook{fill: fill, text: text, border: edge}
	}
}

func styleButton(b ui.Element, kind ButtonKind, look buttonLook, focused, highContrast bool, pl theme.Palette) {
	b.TextColor(look.text)
	if !focused && look.fill.A == 0 && look.border.A == 0 {
		return
	}
	accent, hcEdge := col(pl.Accent), col(pl.ControlBorder)
	b.Draw(func(pt *ui.Painter, r ui.Rect) {
		// Keep the full hit target while matching the adjacent 28px controls.
		if r.H == theme.ControlHeight {
			r.Y += (theme.ControlHeight - theme.ControlRow) / 2
			r.H = theme.ControlRow
		}
		if look.fill.A != 0 {
			pt.Fill(r, look.fill, theme.RadiusCtrl)
		}
		switch {
		case focused && kind == Primary:
			// Leave a gap so the ring stays visible against the solid ink fill.
			outer := ui.Rect{X: r.X - 3, Y: r.Y - 3, W: r.W + 6, H: r.H + 6}
			pt.Stroke(outer, accent, theme.RadiusCtrl+3, 1.5)
		case focused:
			pt.Stroke(r, accent, theme.RadiusCtrl, theme.BorderFocus)
		case highContrast && kind == Secondary:
			pt.Stroke(r, hcEdge, theme.RadiusCtrl, 1)
		case look.border.A != 0:
			pt.Stroke(r, look.border, theme.RadiusCtrl, 1)
		}
	})
}

// Button draws a design Button. label is the visible text and the accessible name.
func Button(c *ui.Context, label string, p ButtonProps) ui.Element {
	audit.Named("Button", label)
	pl, fs := pal(c), force.Take()
	b := ui.ButtonBase(keyed(c, p.Key)).Label(label)
	hasIcon := p.LeadingSVG != nil || p.Icon != ""
	left, right := float32(theme.Space2+2), float32(theme.Space2+2)
	if hasIcon {
		left = theme.Space2
	}
	if p.TrailingIcon != "" {
		right = theme.Space2
	}
	b.Height(theme.ControlHeight).Padding(0, right, 0, left).Gap(5).
		AlignItems(ui.Center).Justify(ui.Center).AlignSelf(ui.Start).Radius(theme.RadiusCtrl).
		FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightRegular).LineHeight(theme.LineNormal).FocusRing(false)
	if p.IconOnly {
		b.Width(theme.ControlHeight).Padding(0)
	}
	b.Disabled(!p.Busy && p.Disabled)
	disabled := b.IsDisabled()
	realPressed := b.Pressed()
	look := buttonColors(pl, p.Kind, fs.Hovered(b.Hovered()), fs.Pressed(realPressed), p.Busy, disabled)
	styleButton(b, p.Kind, look, !disabled && fs.Focused(b.FocusVisible()), c.Preferences().HighContrast, pl)
	// Soft Native tactile press feedback (0.98) on standalone buttons when motion is enabled.
	if realPressed && !disabled && !p.Busy && !theme.ReducedMotion(c) {
		b.Scale(0.98, 0.98)
	}
	if tip := p.Tooltip; tip != "" || p.IconOnly {
		if tip == "" {
			tip = label
		}
		defer tooltip(c, b, tip, p.Busy)
	} else if p.Busy {
		b.Description(busyHint)
	}
	leading, trailing := p.Icon, p.TrailingIcon
	b.Children(func() {
		slot := func(name icon.Name, custom *ui.SVG, loading bool, key string) {
			if loading {
				loader(c.Key(key), theme.IconSmall, look.text)
			} else if custom != nil {
				ui.Icon(c, custom).Size(theme.IconSmall, theme.IconSmall).Shrink(0)
			} else {
				Icon(c, name, IconProps{Small: true})
			}
		}
		switch {
		case p.IconOnly:
			slot(leading, p.LeadingSVG, p.Busy, "activity")
			return
		case hasIcon:
			slot(leading, p.LeadingSVG, p.Busy, "activity")
		}
		if label != "" {
			weight := theme.FontWeightRegular
			if p.Kind == Primary {
				weight = 500
			}
			text := ui.Text(c, label).FontSize(theme.FontSizeBody).FontWeight(weight).LineHeight(theme.LineNormal).SingleLine().MinWidth(0).Shrink(1)
			if p.Busy && !hasIcon && trailing == "" {
				text.Opacity(0)
				ui.Box(c.Key("loading-overlay")).Absolute().Top(0).Right(0).Bottom(0).Left(0).Center().Children(func() {
					loader(c.Key("activity"), theme.IconSmall, look.text)
				})
			}
		}
		if trailing != "" {
			slot(trailing, nil, p.Busy && !hasIcon, "activity-trailing")
		}
	})
	if p.OnClick != nil {
		busy, off, action := p.Busy, p.Disabled, p.OnClick
		b.OnClick(func() {
			if !busy && !off {
				action()
			}
		})
	}
	return b
}
