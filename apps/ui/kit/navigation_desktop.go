//go:build desktop

package kit

import (
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/audit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// NavBackProps configures NavBackButton, the unified top-left return control
// shared by workspace sub-views, settings, and inline drill-downs.
type NavBackProps struct {
	// Text is the visible button copy (e.g. "返回工作台" or "返回对话").
	// When IconOnly is true, Text is omitted visually and used as the fallback
	// accessible label.
	Text string
	// Label overrides the accessible name (defaults to Text or "返回").
	Label string
	// Tooltip overrides the hover hint (defaults to Text when IconOnly).
	Tooltip string
	// IconOnly draws a compact 28x28 chevron-left button for tight chrome.
	IconOnly bool
	Disabled bool
	OnClick  func()
	Key      string
}

// NavBackButton renders the standard top-left return control.
func NavBackButton(c *ui.Context, p NavBackProps) ui.Element {
	key := p.Key
	if key == "" {
		key = "nav-back"
	}
	if p.IconOnly {
		label := p.Label
		if label == "" {
			label = p.Text
		}
		if label == "" {
			label = "返回"
		}
		tip := p.Tooltip
		if tip == "" {
			tip = "返回"
		}
		return IconButton(c, icon.ChevronLeft, label, IconButtonProps{
			Key:      key,
			Tooltip:  tip,
			Disabled: p.Disabled,
			OnClick:  p.OnClick,
		}).AlignSelf(ui.Center)
	}
	text := p.Text
	if text == "" {
		text = "返回"
	}
	btn := Button(c, text, ButtonProps{
		Key:      key,
		Kind:     Ghost,
		Icon:     icon.ChevronLeft,
		Tooltip:  p.Tooltip,
		Disabled: p.Disabled,
		OnClick:  p.OnClick,
	}).AlignSelf(ui.Center)
	if p.Label != "" {
		btn.Label(p.Label)
	}
	return btn
}

// NavHistoryProps configures browser-style back/forward navigation controls.
type NavHistoryProps struct {
	Key        string
	CanBack    bool
	CanForward bool
	BackTip    string
	ForwardTip string
	OnBack     func()
	OnForward  func()
}

// NavHistoryButtons renders compact back/forward chevron controls for route
// history traversal (⌘[ / ⌘]).
func NavHistoryButtons(c *ui.Context, p NavHistoryProps) ui.Element {
	key := p.Key
	if key == "" {
		key = "nav-history"
	}
	backTip := p.BackTip
	if backTip == "" {
		backTip = "后退 (⌘[)"
	}
	forwardTip := p.ForwardTip
	if forwardTip == "" {
		forwardTip = "前进 (⌘])"
	}
	return ui.Row(c.Key(key)).Label("Navigation history").Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
		IconButton(c, icon.ChevronLeft, "Navigate back", IconButtonProps{
			Key:      "back",
			Tooltip:  backTip,
			Disabled: !p.CanBack,
			OnClick:  p.OnBack,
		}).AlignSelf(ui.Center)
		IconButton(c, icon.ChevronRight, "Navigate forward", IconButtonProps{
			Key:      "forward",
			Tooltip:  forwardTip,
			Disabled: !p.CanForward,
			OnClick:  p.OnForward,
		}).AlignSelf(ui.Center)
	})
}

// NavCrumb is one segment in NavBreadcrumbs.
type NavCrumb struct {
	Key      string
	Text     string
	Label    string
	Disabled bool
	OnClick  func()
}

// NavBreadcrumbs renders a uniform parent-to-current navigation trail separated
// by small chevrons.
func NavBreadcrumbs(c *ui.Context, key string, items []NavCrumb) ui.Element {
	if len(items) == 0 {
		return ui.Element{}
	}
	if key == "" {
		key = "nav-breadcrumbs"
	}
	return ui.Row(c.Key(key)).Label("Breadcrumbs").Gap(4).AlignItems(ui.Center).MinWidth(0).Children(func() {
		for i, item := range items {
			item := item
			if i > 0 {
				Icon(c, icon.ChevronRight, IconProps{Small: true, Tone: ToneSecondary, Key: "sep-" + item.Key})
			}
			if item.OnClick != nil {
				btn := Button(c, item.Text, ButtonProps{
					Key:      item.Key,
					Kind:     Ghost,
					Disabled: item.Disabled,
					OnClick:  item.OnClick,
				}).AlignSelf(ui.Center)
				if item.Label != "" {
					btn.Label(item.Label)
				}
			} else {
				Text(c, item.Text, TextProps{
					Key:        item.Key,
					Role:       RoleBody,
					Strong:     i == len(items)-1,
					SingleLine: true,
				}).MinWidth(0).Shrink(1)
			}
		}
	})
}

// ViewHeaderProps configures ViewHeader, the uniform in-surface header bar for
// workspace pages and sub-views. Return/Back lives in the top shell bar or
// Leading slot—never duplicated as a close button on the trailing right.
type ViewHeaderProps struct {
	Key     string
	Label   string
	Title   string
	Meta    string
	Icon    icon.Name
	Leading func()
	Actions func()
	Divider bool
	Padding float32
}

// ViewHeader renders a single consistent header row for in-surface page content.
func ViewHeader(c *ui.Context, p ViewHeaderProps) ui.Element {
	audit.Named("ViewHeader", p.Title)
	pl := pal(c)
	key := p.Key
	if key == "" {
		key = "view-header"
	}
	padX := p.Padding
	return ui.Column(c.Key(key)).FillWidth().Shrink(0).Children(func() {
		row := ui.Row(c.Key("row")).FillWidth().Height(theme.SizeHeader + theme.Space3).
			Padding(0, padX).Gap(theme.Space2).AlignItems(ui.Center)
		if p.Label != "" {
			row.Label(p.Label)
		}
		row.Children(func() {
			if p.Leading != nil {
				p.Leading()
			}
			ui.Row(c.Key("title-group")).Gap(theme.Space2).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				if p.Icon != "" {
					Icon(c, p.Icon, IconProps{Tone: ToneAccent, Key: "icon"})
				}
				Text(c, p.Title, TextProps{Role: RoleHeading, Strong: true, SingleLine: true, Key: "title"}).MinWidth(0).Shrink(1)
				if p.Meta != "" {
					Text(c, p.Meta, TextProps{Role: RoleCaption, Tone: ToneSecondary, SingleLine: true, Key: "meta"}).Shrink(0)
				}
			})
			if p.Actions != nil {
				ui.Row(c.Key("actions")).Gap(theme.Space2).AlignItems(ui.Center).Shrink(0).Children(p.Actions)
			}
		})
		if p.Divider {
			ui.Box(c.Key("divider")).FillWidth().Height(1).Background(col(pl.Border).Alpha(.55))
		}
	})
}
