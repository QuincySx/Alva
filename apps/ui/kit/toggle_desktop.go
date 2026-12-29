//go:build desktop

package kit

import (
	"github.com/QuincySx/Alva/apps/ui/kit/internal/audit"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/force"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// CheckboxProps configure Checkbox.
type CheckboxProps struct {
	// Mixed shows the indeterminate mark and is exposed to assistive technology as mixed.
	Mixed    bool
	Disabled bool
	Key      string
}

// Checkbox draws a 16px box in an 18px slot with a label row of control height; label is also the accessible name.
func Checkbox(c *ui.Context, checked *bool, label string, p CheckboxProps) ui.Element {
	audit.Named("Checkbox", label)
	b := ui.CheckboxBase(keyed(c, p.Key), checked).Label(label).Height(theme.ControlHeight).Gap(theme.Space2).
		AlignItems(ui.Center).Disabled(p.Disabled).FocusRing(false)
	if p.Mixed {
		b.Mixed()
	}
	return b.Children(func() {
		ChoiceMark(c, b, ChoiceMarkProps{Checked: *checked, Mixed: p.Mixed})
		Text(c, label, TextProps{SingleLine: true, Key: "label"}).MinWidth(0)
	})
}

// ChoiceMarkProps describe the visible state of an existing choice control.
type ChoiceMarkProps struct {
	Checked, Mixed, Radio bool
}

// Use a single stroked path for both raster and native rendering. The
// software renderer does not draw diagonal Painter.Line segments.
var checkboxTick = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M4.75 9 L7.75 12 L13.5 6"/></svg>`))

// Inset the drawing, not the native hit target or accessible row.
func insetChoice(r ui.Rect, d float32) ui.Rect {
	return ui.Rect{X: r.X + d, Y: r.Y + d, W: r.W - 2*d, H: r.H - 2*d}
}

// ChoiceMark paints only the indicator. Its parent owns input, keyboard
// navigation and accessibility, including when an answer spans several lines.
func ChoiceMark(c *ui.Context, parent ui.Element, p ChoiceMarkProps) {
	pl, fs := pal(c), force.Take()
	disabled := parent.IsDisabled()
	focused := !disabled && fs.Focused(parent.FocusVisible())
	on := p.Checked || p.Mixed
	fill, edge := col(pl.Surface), col(pl.ControlBorder)
	ink := col(pl.OnBrand)
	if on {
		fill = col(pl.Brand)
		if c.Preferences().HighContrast {
			fill, ink = col(pl.Accent), col(pl.OnAccent)
		}
	} else if c.Preferences().HighContrast {
		edge = col(pl.Text)
	}
	if !disabled {
		target := col(pl.Text)
		if on {
			target = col(pl.Surface)
		}
		switch {
		case fs.Pressed(parent.Pressed()):
			fill = fill.Mix(target, .22)
		case fs.Hovered(parent.Hovered()):
			fill = fill.Mix(target, .12)
		}
	}
	ui.Box(c.Key("mark")).Size(checkBoxSize, checkBoxSize).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
		radius := float32(theme.RadiusSmall + 1)
		if p.Radio {
			radius = radioSize / 2
		}
		box := insetChoice(r, 1)
		if focused {
			pt.Stroke(r, col(pl.Accent), radius, theme.BorderFocus)
			box = insetChoice(r, 3)
			radius = theme.RadiusSmall
			if p.Radio {
				radius = box.W / 2
			}
		}
		pt.Fill(box, fill, radius)
		if !on {
			pt.Stroke(box, edge, radius, 1)
			return
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		switch {
		case p.Mixed:
			pt.Fill(ui.Rect{X: cx - mixedBarW/2, Y: cy - mixedBarH/2, W: mixedBarW, H: mixedBarH}, ink, mixedBarRadius)
		case p.Radio:
			pt.Fill(ui.Rect{X: cx - radioDot/2, Y: cy - radioDot/2, W: radioDot, H: radioDot}, ink, radioDot/2)
		default:
			pt.Icon(checkboxTick, r, ink)
		}
	})
}

// SwitchProps configure Switch.
type SwitchProps struct {
	Disabled bool
	Key      string
}

// Switch keeps the 38x24 native target and the same white thumb in both states.
func Switch(c *ui.Context, on *bool, label string, p SwitchProps) ui.Element {
	audit.Named("Switch", label)
	pl, fs := pal(c), force.Take()
	b := ui.SwitchBase(keyed(c, p.Key), on).Label(label).Size(switchWidth, switchHeight).Radius(switchRadius).Disabled(p.Disabled).FocusRing(false)
	focused := !p.Disabled && fs.Focused(b.FocusVisible())
	accent := col(pl.Accent)
	thumb := col(pl.OnBrand)
	track := col(pl.Border).Mix(col(pl.ControlBorder), .35)
	x := float32(switchInset)
	if *on {
		x = switchWidth - switchInset - switchThumb
		if !p.Disabled {
			track = col(pl.Brand)
		}
	}
	if c.Preferences().HighContrast {
		track = col(pl.ControlBorder)
		if *on && !p.Disabled {
			track, thumb = accent, col(pl.OnAccent)
		}
	}
	if !p.Disabled {
		target := col(pl.Text)
		if *on {
			target = col(pl.Surface)
		}
		switch {
		case fs.Pressed(b.Pressed()):
			track = track.Mix(target, .22)
		case fs.Hovered(b.Hovered()):
			track = track.Mix(target, .12)
		}
	}
	shadow := col(theme.Light.Text).Alpha(.16)
	b.Draw(func(pt *ui.Painter, r ui.Rect) {
		pt.Fill(insetChoice(r, 2), track, switchRadius)
		knob := ui.Rect{X: r.X + x, Y: r.Y + (r.H-switchThumb)/2, W: switchThumb, H: switchThumb}
		shade := knob
		shade.Y++
		pt.Fill(shade, shadow, thumbRadius)
		pt.Fill(knob, thumb, thumbRadius)
		if focused {
			pt.Stroke(r, accent, switchRadius, theme.BorderFocus)
		}
	})
	return b
}
