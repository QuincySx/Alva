//go:build desktop

package kit

import (
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// StyleComposer frames the editor and its actions as a single writing surface.
// Focus returns here after navigation. Reserve the accent outline for file
// drops and high-contrast keyboard navigation, keeping the text inset fixed.
func StyleComposer(c *ui.Context, box, input ui.Element, dropOver bool) {
	p := theme.Of(c)
	t := c.Theme()
	border, width := theme.UI(p.ComposerBorder), float32(1)
	switch {
	case dropOver || input.FocusVisible() && c.Preferences().HighContrast:
		border, width = t.Accent, theme.BorderFocus
	case input.FocusVisible():
		border = t.TextMuted
	case c.Preferences().HighContrast:
		border = border.Mix(t.Text, .56)
	case input.Focused():
		border = t.Border.Mix(t.TextMuted, .22)
	}
	box.Radius(theme.RadiusCard).Background(theme.UI(p.ComposerSurface))
	if t.Dark {
		box.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, .38))
	} else {
		box.Shadow(0, 4, 18, -4, ui.RGBA(15, 23, 42, .08))
	}
	box.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		pt.Stroke(r, border, theme.RadiusCard, width)
	})
}

// ComposerControl gives icon-only and text actions one calm hover response.
func ComposerControl(c *ui.Context, label string) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c).Label(label).Radius(theme.RadiusCtrl).AlignItems(ui.Center).Justify(ui.Center).TextColor(t.TextMuted)
	hoverFill, pressFill := t.Text.Alpha(.065), t.Text.Alpha(.11)
	if t.Dark {
		hoverFill, pressFill = t.Text.Alpha(.08), t.Text.Alpha(.13)
	}
	if b.Pressed() {
		b.TextColor(t.Text).Background(pressFill)
	} else if b.Hovered() || b.FocusVisible() {
		b.TextColor(t.Text).Background(hoverFill)
	}
	return b
}
