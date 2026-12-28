//go:build desktop

package kit

import (
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/audit"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/force"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const invalidMessage = "输入无效"

// InputProps configure Input. The zero value is an enabled single-line text input.
type InputProps struct {
	// Label is the accessible name and is required unless the Input sits in a Field with a Title.
	Label, Placeholder string
	// Leading and Trailing are static 14px icon slots (Search uses Leading: icon.Search).
	Leading, Trailing icon.Name
	// Invalid marks the value invalid; Problem is the message assistive technology reads with it
	// (setting it implies Invalid).
	Invalid  bool
	Problem  string
	ReadOnly bool
	Disabled bool
	// Busy shows the loader in the trailing slot; the text stays editable.
	Busy bool
	// Width fixes the width; zero fills the available width.
	Width float32
	// OnClear, when set, shows a Close action in the trailing slot while the
	// value is not empty (the Search kind's clear); it empties the value
	// before calling OnClear.
	OnClear func()
	Key     string
}

// merge applies the enclosing Field's name and states.
func (p InputProps) merge() InputProps {
	f := fieldDefaults()
	if p.Label == "" {
		p.Label = f.Title
	}
	if p.Problem == "" {
		p.Problem = f.Error
	}
	p.Invalid = p.Invalid || f.Error != ""
	p.Disabled = p.Disabled || f.Disabled
	p.ReadOnly = p.ReadOnly || f.ReadOnly
	p.Busy = p.Busy || f.Busy
	return p
}

// FieldState styles a field even when the native editor and its frame are
// separate elements (search, password, and custom Hub controls).
// Focused is a visible keyboard focus. Editing includes pointer and programmatic focus.
type FieldState struct {
	Focused, Editing, Hovered, Invalid, ReadOnly, Disabled bool
	HighContrast                                           bool
}

// Apply paints the field surface without changing its size or its native hit area.
func (s FieldState) Apply(c *ui.Context, box ui.Element) {
	t := c.Theme()
	s.HighContrast = c.Preferences().HighContrast
	// Idle editors read as a tinted surface. A pointer changes only that
	// surface, so moving across a row of fields never lights up a frame.
	fill := t.SurfaceHover
	switch {
	case s.Disabled:
	case s.Editing || s.Focused || s.Invalid || s.ReadOnly:
		fill = t.Surface
	case s.Hovered:
		fill = fill.Mix(t.SurfacePressed, .55)
	}
	box.Radius(theme.RadiusCtrl).Background(fill).DrawOver(func(pt *ui.Painter, r ui.Rect) { s.DrawFrame(pt, r, theme.RadiusCtrl, t) })
}

// DrawFrame also serves custom triggers which own their background and radius.
func (s FieldState) DrawFrame(pt *ui.Painter, r ui.Rect, radius float32, t *ui.Theme) {
	var border ui.Color
	width := float32(1)
	switch {
	case s.Invalid:
		border = t.Danger
		if (s.Focused || s.Editing) && !s.Disabled {
			width = theme.BorderFocus
		}
	case s.Disabled:
		return
	case s.Focused:
		border, width = t.Accent, theme.BorderFocus
	case s.HighContrast:
		border = t.Border.Mix(t.Text, .56)
	case s.Editing:
		border = t.Border.Mix(t.TextMuted, .18)
	case s.ReadOnly:
		border = t.Border
	default:
		return
	}
	pt.Stroke(r, border, radius, width)
}

func placeholderColor(c *ui.Context) ui.Color {
	return c.Theme().TextMuted
}

// StyleFieldText applies the same typography to native and composite editors.
func StyleFieldText(c *ui.Context, e ui.Element) ui.Element {
	return e.FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightRegular).LineHeight(theme.LineNormal).
		TextColor(c.Theme().Text).PlaceholderColor(placeholderColor(c)).FocusRing(false)
}

func markInvalid(e ui.Element, invalid bool, problem string) {
	if !invalid {
		return
	}
	if problem == "" {
		problem = invalidMessage
	}
	e.Error(problem)
}

// Input draws a single-line text input editing *value and returns the editable element.
func Input(c *ui.Context, value *string, p InputProps) ui.Element {
	return inputBox(c, value, p.merge(), nil, "Input")
}

// slotBuilder lets a sibling control (the masked-text variant) own the trailing slot.
type slotBuilder func(c *ui.Context, pl theme.Palette, disabled bool)

func inputBox(c *ui.Context, value *string, p InputProps, trailing slotBuilder, kind string) ui.Element {
	audit.Named(kind, p.Label)
	pl, fs := pal(c), force.Take()
	invalid := p.Invalid || p.Problem != ""
	boxKey := ""
	if p.Key != "" {
		boxKey = p.Key + "-control"
	}
	var input ui.Element
	box := ui.Row(keyed(c, boxKey)).Height(theme.ControlHeight).Padding(0, theme.Space2).Gap(theme.Space2).
		AlignItems(ui.Center).Radius(theme.RadiusCtrl).Disabled(p.Disabled)
	if p.Width > 0 {
		box.Width(p.Width).Shrink(0)
	} else {
		box.FillWidth()
	}
	box.Children(func() {
		if p.Leading != "" {
			Icon(c, p.Leading, IconProps{Small: true, Tone: ToneSecondary})
		}
		// The outer row owns disabled semantics and dims the whole field once.
		input = StyleFieldText(c, ui.TextInputBase(keyed(c, p.Key), value)).Grow(1).MinWidth(0).Height(theme.ControlHeight).Padding(0).
			Label(p.Label).Placeholder(p.Placeholder).ReadOnly(p.ReadOnly)
		markInvalid(input, invalid, p.Problem)
		if p.Busy {
			loader(c.Key("busy"), theme.IconSmall, col(pl.Secondary))
		}
		switch {
		case trailing != nil:
			trailing(c, pl, p.Disabled)
		case p.OnClear != nil && *value != "" && !p.Busy && !p.ReadOnly:
			clear := p.OnClear
			InlineAction(c, icon.Close, "Clear "+p.Label, InlineActionProps{Key: "clear", Tooltip: "清除", Disabled: p.Disabled, OnClick: func() {
				*value = ""
				clear()
			}})
		case p.Trailing != "" && !p.Busy:
			Icon(c, p.Trailing, IconProps{Small: true, Tone: ToneSecondary})
		}
	})
	FieldState{
		Focused: fs.Focused(input.FocusVisible()), Editing: input.Focused(), Hovered: fs.Hovered(input.Hovered()),
		Invalid: invalid, ReadOnly: p.ReadOnly, Disabled: p.Disabled,
	}.Apply(c, box)
	return input
}

// Password draws a masked single-line input editing *value. *reveal shows the
// text; the trailing eye toggles it and carries its own accessible name. The
// key icon leads unless Props name another.
func Password(c *ui.Context, value *string, reveal *bool, p InputProps) ui.Element {
	p = p.merge()
	if p.Leading == "" {
		p.Leading = icon.Key
	}
	toggleKey := ""
	if p.Key != "" {
		toggleKey = p.Key + "-reveal"
	}
	input := inputBox(c, value, p, func(c *ui.Context, _ theme.Palette, disabled bool) {
		label := "显示内容"
		if *reveal {
			label = "隐藏内容"
		}
		InlineAction(c, icon.Eye, label, InlineActionProps{Selected: *reveal, Disabled: disabled, Key: toggleKey, OnClick: func() { *reveal = !*reveal }})
	}, "Password")
	if !*reveal {
		input.Password()
	}
	return input
}

// TextAreaProps configure TextArea. The zero value is an enabled multi-line input.
type TextAreaProps struct {
	Label, Placeholder string
	Invalid            bool
	Problem            string
	ReadOnly           bool
	Disabled           bool
	// MinLines and MaxLines grow the area with its text; zero leaves the default height.
	MinLines, MaxLines int
	Key                string
}

// TextArea draws a multi-line text input editing *value.
func TextArea(c *ui.Context, value *string, p TextAreaProps) ui.Element {
	f := fieldDefaults()
	if p.Label == "" {
		p.Label = f.Title
	}
	if p.Problem == "" {
		p.Problem = f.Error
	}
	p.Invalid = p.Invalid || f.Error != ""
	p.Disabled, p.ReadOnly = p.Disabled || f.Disabled, p.ReadOnly || f.ReadOnly
	audit.Named("TextArea", p.Label)
	fs := force.Take()
	invalid := p.Invalid || p.Problem != ""
	e := StyleFieldText(c, ui.TextAreaBase(keyed(c, p.Key), value)).Padding(theme.Space3).Radius(theme.RadiusCtrl).
		Label(p.Label).Placeholder(p.Placeholder).ReadOnly(p.ReadOnly).Disabled(p.Disabled)
	if p.MinLines > 0 || p.MaxLines > 0 {
		e.Lines(max(p.MinLines, 1), max(p.MaxLines, p.MinLines, 1))
	}
	markInvalid(e, invalid, p.Problem)
	FieldState{
		Focused: fs.Focused(e.FocusVisible()), Editing: e.Focused(), Hovered: fs.Hovered(e.Hovered()),
		Invalid: invalid, ReadOnly: p.ReadOnly, Disabled: p.Disabled,
	}.Apply(c, e)
	return e
}
