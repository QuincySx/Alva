//go:build desktop

package kit

import (
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/audit"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/force"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// ListRowProps configure ListRow.
type ListRowProps struct {
	// Leading and Trailing build the slots; either may be nil.
	Leading, Trailing func()
	// Content builds the row contents in place of the default slots and text.
	// The title and description still describe the row to assistive technology.
	Content            func()
	Description        string
	Selected, Disabled bool
	// Dense uses the 28px navigation row height instead of the 32px list row.
	Dense bool
	// Indent shifts the content in steps of space.4 (tree levels).
	Indent  int
	OnClick func()
	Key     string
}

// ListRow is a full-width activatable row: label (and description) with optional leading and trailing slots.
func ListRow(c *ui.Context, title string, p ListRowProps) ui.Element {
	audit.Named("ListRow", title)
	pl, fs := pal(c), force.Take()
	height := float32(theme.ControlHeight)
	if p.Dense {
		height = theme.ControlRow
	}
	// Without OnClick the row is information, not a control: no button role, no tab stop, no hover.
	interactive := p.OnClick != nil
	var b ui.Element
	if interactive {
		b = ui.ButtonBase(keyed(c, p.Key)).FocusRing(false)
	} else {
		b = ui.Row(keyed(c, p.Key))
	}
	b.Label(title).Role(ui.RoleListItem).FillWidth().MinHeight(height).Padding(theme.Space1, theme.Space2).
		PaddingStart(theme.Space2 + float32(p.Indent)*theme.Space4).Gap(theme.Space2).Radius(theme.RadiusCtrl).AlignItems(ui.Center).Selected(p.Selected).Disabled(p.Disabled)
	if p.Description != "" {
		b.Description(p.Description)
	}
	text := col(pl.Text)
	switch {
	case p.Disabled:
		text = col(pl.Secondary)
		if p.Selected {
			b.Background(col(pl.Hover))
		}
	case p.Selected:
		b.Background(col(pl.AccentSoft))
	case interactive && fs.Pressed(b.Pressed()):
		b.Background(col(pl.Hover))
	case interactive && fs.Hovered(b.Hovered()):
		b.Background(col(pl.Subtle))
	}
	b.TextColor(text)
	focused := interactive && !p.Disabled && fs.Focused(b.FocusVisible())
	accent, selBorder := col(pl.Accent), col(pl.Border).Alpha(.75)
	b.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if focused {
			inlineFocus(pt, r, theme.RadiusCtrl, accent)
		} else if p.Selected && !p.Disabled {
			pt.Stroke(r, selBorder, theme.RadiusCtrl, 1)
		}
	})
	if p.OnClick != nil {
		off, action := p.Disabled, p.OnClick
		b.OnClick(func() {
			if !off {
				action()
			}
		})
	}
	if p.Content != nil {
		return b.Children(p.Content)
	}
	return b.Children(func() {
		if p.Leading != nil {
			p.Leading()
		}
		ui.Column(c.Key("copy")).Grow(1).MinWidth(0).Children(func() {
			label := Text(c, title, TextProps{SingleLine: true, Key: "title"})
			if p.Selected {
				label.FontWeight(500)
			}
			if p.Description != "" {
				Text(c, p.Description, TextProps{Role: RoleCaption, Tone: ToneSecondary, SingleLine: true, Key: "desc"})
			}
		})
		if p.Trailing != nil {
			p.Trailing()
		}
	})
}

// NavItemProps configure NavItem.
type NavItemProps struct {
	Icon               icon.Name
	Selected, Disabled bool
	OnClick            func()
	Key                string
}

// NavItem is a 28px navigation row with an icon and a label.
func NavItem(c *ui.Context, label string, p NavItemProps) ui.Element {
	return ListRow(c, label, ListRowProps{Dense: true, Selected: p.Selected, Disabled: p.Disabled, OnClick: p.OnClick, Key: p.Key, Leading: func() {
		tone := ToneSecondary
		if p.Selected && !p.Disabled {
			tone = ToneInherit
		}
		Icon(c, p.Icon, IconProps{Small: true, Tone: tone, Key: "g"})
	}})
}

// TreeKind is the design Kind axis of TreeRow; Folder is the zero value.
type TreeKind uint8

const (
	TreeFolder TreeKind = iota
	TreeFile
)

// TreeRowProps configure TreeRow.
type TreeRowProps struct {
	Kind TreeKind
	// Compact shows a 28px row with a single leading glyph, tinted selection
	// and tree guides. The standard layout has separate chevron and icon slots.
	Compact bool
	// Icon replaces the default file glyph. Leading takes precedence.
	Icon icon.Name
	// Level is the nesting depth; the caller manages expansion and loading.
	Level    int
	Expanded bool
	Selected bool
	// Focused draws the keyboard focus on the row (Focus, SelectedFocus), as
	// a tree whose list holds the focus does on its chosen row.
	Focused bool
	// Unavailable shows the entry secondary and inert (skipped, protected,
	// a link or a missing path); a folder then shows no chevron.
	Unavailable bool
	// Meta is the trailing caption: a count, or why the entry is unavailable.
	Meta string
	// Leading replaces the icon or the compact layout's single glyph slot.
	Leading func()
	// Trailing builds after the label in place of Meta, as an inline action.
	Trailing func()
	// Tone colors the label of a status row (secondary, danger); zero
	// follows the state.
	Tone    Tone
	OnClick func()
	Key     string
}

// TreeRow is a file or folder row with a label and optional trailing metadata.
// Without OnClick it is presentation for a list that owns choice and keys.
func TreeRow(c *ui.Context, label string, p TreeRowProps) ui.Element {
	audit.Named("TreeRow", label)
	pl, fs := pal(c), force.Take()
	interactive := p.OnClick != nil && !p.Unavailable
	var b ui.Element
	if interactive {
		b = ui.ButtonBase(keyed(c, p.Key)).FocusRing(false).Role(ui.RoleTreeItem).Selected(p.Selected)
	} else {
		b = ui.Row(keyed(c, p.Key))
	}
	height, step, gap, level := theme.ControlHeight, theme.Space4, theme.Space2, p.Level
	if p.Compact {
		height, gap = theme.ControlRow, theme.Space1
		step, level = compactTreeIndent(p.Level, b.Bounds().W)
	}
	b.Label(label).FillWidth().MinWidth(0).Height(float32(height)).Shrink(0).Padding(0, theme.Space2).
		PaddingStart(theme.Space2 + float32(level*step)).Gap(float32(gap)).Radius(theme.RadiusSmall).AlignItems(ui.Center)
	text, glyph := col(pl.Text), ToneInherit
	if p.Compact {
		glyph = ToneSecondary
	}
	switch {
	case p.Unavailable:
		text, glyph = col(pl.Secondary), ToneSecondary
	case p.Selected && p.Compact:
		glyph = ToneInherit
		b.Background(col(pl.AccentSoft))
	case p.Selected:
		text = col(pl.Accent)
		b.Background(col(pl.AccentSoft))
	default:
		b.Background(col(pl.Transparent))
	}
	if color, ok := toneColor(pl, p.Tone); ok {
		text = color
	}
	b.TextColor(text)
	focused := p.Focused || fs.Focused(interactive && b.FocusVisible())
	accent := col(pl.Accent)
	guide := col(pl.Border)
	b.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if p.Compact {
			if nextStep, nextLevel := compactTreeIndent(p.Level, r.W); nextStep != step || nextLevel != level {
				c.AnimationFrame()
			}
			for depth := range level {
				x := r.X + theme.Space2 + theme.IconSmall/2 + float32(depth*step)
				pt.Fill(ui.Rect{X: x, Y: r.Y, W: 1, H: r.H}, guide, 0)
			}
		}
		if focused {
			inlineFocus(pt, r, theme.RadiusSmall, accent)
		}
	})
	if interactive {
		b.OnClick(p.OnClick)
	}
	return b.Children(func() {
		var chevron icon.Name
		if p.Kind == TreeFolder && !p.Unavailable && p.Leading == nil {
			chevron = icon.ChevronRight
			if p.Expanded {
				chevron = icon.ChevronDown
			}
		}
		if !p.Compact {
			Icon(c, chevron, IconProps{Small: true, Key: "chevron"})
		}
		switch {
		case p.Leading != nil:
			p.Leading()
		case p.Compact && p.Kind == TreeFolder:
			name := chevron
			if name == "" {
				name = icon.Folder
			}
			Icon(c, name, IconProps{Small: true, Tone: glyph, Key: "g"})
		case p.Kind == TreeFolder:
			Icon(c, icon.Folder, IconProps{Small: true, Tone: glyph, Key: "g"})
		default:
			name := p.Icon
			if name == "" {
				name = icon.File
			}
			Icon(c, name, IconProps{Small: true, Tone: glyph, Key: "g"})
		}
		Text(c, label, TextProps{SingleLine: true, Key: "label"}).Grow(1).MinWidth(0)
		switch {
		case p.Trailing != nil:
			p.Trailing()
		case p.Meta != "":
			tone := ToneSecondary
			if p.Compact && p.Selected && !p.Unavailable {
				tone = ToneInherit
			}
			Text(c, p.Meta, TextProps{Role: RoleCaption, Tone: tone, SingleLine: true, Key: "meta"}).Shrink(0)
		}
	})
}

func compactTreeIndent(level int, width float32) (step, visible int) {
	step = theme.Space3
	if width < 4*theme.Space8 {
		step = theme.Space2
	}
	const labelRoom = 3 * theme.FontSizeBody
	const fixedWidth = 2*theme.Space2 + theme.IconSmall + theme.Space1
	visible = min(level, max(0, int((width-fixedWidth-labelRoom)/float32(step))))
	return step, visible
}

// SkillState is the design State axis of SkillRow; Shared is the zero value.
type SkillState uint8

const (
	SkillShared SkillState = iota
	SkillOwned
	SkillUnavailable
)

// SkillRowProps configure SkillRow.
type SkillRowProps struct {
	State       SkillState
	Description string
	OnClick     func()
	Key         string
}

// SkillRow lists a skill with its ownership as a badge.
func SkillRow(c *ui.Context, title string, p SkillRowProps) ui.Element {
	label, tone := "共享", BadgeAccent
	switch p.State {
	case SkillOwned:
		label, tone = "自有", BadgeSuccess
	case SkillUnavailable:
		label, tone = "不可用", BadgeNeutral
	}
	return ListRow(c, title, ListRowProps{Description: p.Description, Disabled: p.State == SkillUnavailable, OnClick: p.OnClick, Key: p.Key,
		Leading:  func() { Icon(c, icon.Sparkles, IconProps{Small: true, Key: "g"}) },
		Trailing: func() { Badge(c, label, BadgeProps{Tone: tone, Key: "badge"}) }})
}

// ResourceKind is the design Kind axis of ResourceRow; File is the zero value.
type ResourceKind uint8

const (
	ResourceFile ResourceKind = iota
	ResourceDirectory
	ResourceLink
	ResourceMedia
)

// ResourceRowProps configure ResourceRow.
type ResourceRowProps struct {
	Kind ResourceKind
	// Detail is the path, address or size shown as the description.
	Detail  string
	OnClick func()
	Key     string
}

// ResourceRow lists a file, directory, link or media resource.
func ResourceRow(c *ui.Context, title string, p ResourceRowProps) ui.Element {
	glyph := map[ResourceKind]icon.Name{ResourceFile: icon.File, ResourceDirectory: icon.Folder, ResourceLink: icon.Link, ResourceMedia: icon.Image}[p.Kind]
	return ListRow(c, title, ListRowProps{Description: p.Detail, OnClick: p.OnClick, Key: p.Key, Leading: func() { Icon(c, glyph, IconProps{Small: true, Key: "g"}) }})
}

// CompanionState is the design State axis of CompanionRow; Default is the zero value.
type CompanionState uint8

const (
	CompanionDefault CompanionState = iota
	CompanionSelected
	CompanionPaused
	CompanionError
)

// CompanionRowProps configure CompanionRow.
type CompanionRowProps struct {
	State       CompanionState
	Description string
	OnClick     func()
	Key         string
}

// CompanionRow lists a long-lived companion with an avatar and a status badge.
func CompanionRow(c *ui.Context, name string, p CompanionRowProps) ui.Element {
	return ListRow(c, name, ListRowProps{Description: p.Description, Selected: p.State == CompanionSelected, OnClick: p.OnClick, Key: p.Key,
		Leading: func() { Avatar(c, AvatarProps{Kind: AvatarAgent, Name: name, Key: "avatar"}) },
		Trailing: func() {
			switch p.State {
			case CompanionPaused:
				Badge(c, "已暂停", BadgeProps{Tone: BadgeWarning, Key: "badge"})
			case CompanionError:
				Badge(c, "出错", BadgeProps{Tone: BadgeDanger, Key: "badge"})
			}
		}})
}

// SettingRowProps configure SettingRow.
type SettingRowProps struct {
	Title, Subtitle, Description string
	SubtitleTone                 Tone
	Key                          string
}

// SettingRow lays out a setting's title, optional visible subtitle (for factual
// data or warnings) and optional help with its control on the right (a Switch,
// a Ghost Button or a Select).
func SettingRow(c *ui.Context, p SettingRowProps, control func()) ui.Element {
	return ui.Row(keyed(c, p.Key)).FillWidth().Padding(6, 0).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
		ui.Column(c.Key("copy")).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c.Key("title-row")).FillWidth().MinWidth(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				Text(c, p.Title, TextProps{Key: "title"}).MinWidth(0)
				Help(c, p.Title, p.Description)
			})
			if p.Subtitle != "" {
				tone := p.SubtitleTone
				if tone == 0 {
					tone = ToneSecondary
				}
				Text(c, p.Subtitle, TextProps{Role: RoleCaption, Tone: tone, Key: "subtitle"}).Wrap()
			}
		})
		control()
	})
}
