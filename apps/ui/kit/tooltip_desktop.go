//go:build desktop

package kit

import (
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/audit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// Tooltip attaches a tip to anchor and returns the tip element, or an absent element while it is hidden.
// The text is required; an empty text attaches nothing.
func Tooltip(c *ui.Context, anchor ui.Element, text string) ui.Element {
	return tooltip(c, anchor, text, false)
}

// TooltipMeta is one key-value metadata row inside a RichTooltip.
type TooltipMeta struct {
	Label string
	Value string
}

// RichTooltipProps describes a structured hover card with typographic hierarchy,
// optional shortcut keycap badge, status badge, and key-value metadata rows.
type RichTooltipProps struct {
	Title       string
	Subtitle    string
	Badge       string
	Shortcut    string
	Meta        []TooltipMeta
	Danger      string
	Description string // Optional explicit accessibility description override.
}

func (p RichTooltipProps) empty() bool {
	return strings.TrimSpace(p.Title) == "" && strings.TrimSpace(p.Subtitle) == "" &&
		strings.TrimSpace(p.Danger) == "" && len(p.Meta) == 0
}

func (p RichTooltipProps) accessibleDescription() string {
	if strings.TrimSpace(p.Description) != "" {
		return p.Description
	}
	var parts []string
	if t := strings.TrimSpace(p.Title); t != "" {
		parts = append(parts, t)
	}
	if b := strings.TrimSpace(p.Badge); b != "" {
		parts = append(parts, b)
	}
	if s := strings.TrimSpace(p.Subtitle); s != "" {
		parts = append(parts, s)
	}
	for _, m := range p.Meta {
		if m.Label != "" && m.Value != "" {
			parts = append(parts, m.Label+"："+m.Value)
		} else if m.Value != "" {
			parts = append(parts, m.Value)
		}
	}
	if d := strings.TrimSpace(p.Danger); d != "" {
		parts = append(parts, d)
	}
	return strings.Join(parts, " · ")
}

// RichTooltip attaches a structured design hover card to anchor (title,
// subtitle, shortcut keycap, status badge, key-value metadata).
func RichTooltip(c *ui.Context, anchor ui.Element, props RichTooltipProps) ui.Element {
	if props.empty() {
		return ui.Element{}
	}
	desc := props.accessibleDescription()
	audit.Named("Tooltip", desc)
	audit.Described("Tooltip", desc)
	anchor.Description(desc)
	pl := pal(c)
	return attachTooltip(c, anchor, func(tip ui.Element) {
		richTipSurface(tip, pl).Children(func() {
			buildRichTipBody(c, props, pl)
		})
	})
}

// Help adds a small, focusable tooltip anchor beside a static label.
func Help(c *ui.Context, label, text string) ui.Element {
	if strings.TrimSpace(text) == "" {
		return ui.Element{}
	}
	pl := pal(c)
	anchor := Icon(c, icon.Info, IconProps{Small: true, Tone: ToneSecondary, Label: label + "的说明", Key: "help"}).Focusable()
	if anchor.Hovered() || anchor.FocusVisible() {
		anchor.TextColor(col(pl.Text))
	} else {
		anchor.TextColor(col(pl.Secondary).Alpha(.55))
	}
	Tooltip(c, anchor, text)
	return anchor
}

// tooltip is Tooltip that also keeps the busy hint: the anchor's one Description reads "tip. busy hint".
func tooltip(c *ui.Context, anchor ui.Element, text string, busy bool) ui.Element {
	if strings.TrimSpace(text) == "" {
		return ui.Element{}
	}
	audit.Named("Tooltip", text)
	pl := pal(c)
	description := text
	if busy {
		description = text + "。" + busyHint
	}
	audit.Described("Tooltip", description)
	anchor.Description(description)
	return attachTooltip(c, anchor, func(tip ui.Element) {
		tipSurface(tip, pl).Children(func() { buildTipTextBody(c, text, pl) })
	})
}

func attachTooltip(c *ui.Context, anchor ui.Element, render func(ui.Element)) ui.Element {
	if overlayDepth.Load() > 0 {
		overlayCustomTip(c, anchor, render)
		return ui.Element{}
	}
	// TooltipBase builds nothing while hidden. A pending Context.Key would
	// then change the next sibling's identity and steal its keyboard focus.
	return ui.TooltipBase(c, anchor, func(tip ui.Element) {
		tip.Key(anchor.ID()).Margin(tipGap, 0, tipGap, 0)
		render(tip)
	})
}

// tipSurface is the refined design tip: surface, 1px hairline border, 8px radius and popup shadow.
func tipSurface(tip ui.Element, pl theme.Palette) ui.Element {
	tip.Column().MaxWidth(theme.SizeSidebar+theme.Space8).Padding(6, 10).Radius(theme.RadiusCtrl).
		Background(col(pl.Surface)).Border(1, col(pl.Border).Alpha(.9)).TextColor(col(pl.Text))
	return popupShadow(tip, pl)
}

func richTipSurface(tip ui.Element, pl theme.Palette) ui.Element {
	tip.Column().MinWidth(160).MaxWidth(theme.SizeSidebar+theme.Space8+theme.Space4).Padding(9, 12).Radius(10).
		Background(col(pl.Surface)).Border(1, col(pl.Border).Alpha(.9)).TextColor(col(pl.Text))
	return popupShadow(tip, pl)
}

func buildTipTextBody(c *ui.Context, text string, pl theme.Palette) {
	lines := strings.Split(text, "\n")
	if len(lines) <= 1 {
		Text(c, text, TextProps{Role: RoleCaption, Key: "tip"})
		return
	}
	ui.Column(c.Key("tip-lines")).Gap(3).Children(func() {
		first := strings.TrimSpace(lines[0])
		if first != "" {
			ui.Text(c.Key("tip-head"), first).FontSize(12).FontWeight(600).LineHeight(1.35).TextColor(col(pl.Text)).Wrap()
		}
		rest := strings.TrimSpace(strings.Join(lines[1:], "\n"))
		if rest != "" {
			ui.Text(c.Key("tip-body"), rest).FontSize(11.5).LineHeight(1.45).TextColor(col(pl.Secondary)).Wrap()
		}
	})
}

func buildRichTipBody(c *ui.Context, props RichTooltipProps, pl theme.Palette) {
	ui.Column(c.Key("rich-tip")).FillWidth().Gap(6).MinWidth(0).Children(func() {
		if props.Title != "" || props.Badge != "" || props.Shortcut != "" {
			ui.Row(c.Key("head")).FillWidth().Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				ui.Row(c.Key("title-wrap")).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					if props.Title != "" {
						ui.Text(c.Key("title"), props.Title).
							FontSize(12.5).FontWeight(600).LineHeight(1.35).
							TextColor(col(pl.Text)).SingleLine().TruncateMiddle().MinWidth(0)
					}
					if props.Badge != "" {
						ui.Row(c.Key("badge")).Padding(1, 6).Radius(5).Shrink(0).
							Background(col(pl.AccentSoft)).AlignItems(ui.Center).Children(func() {
							ui.Text(c, props.Badge).FontSize(10.5).FontWeight(600).LineHeight(1.3).TextColor(col(pl.Accent)).SingleLine()
						})
					}
				})
				if props.Shortcut != "" {
					ui.Row(c.Key("shortcut")).Padding(1, 5).Radius(5).Shrink(0).
						Background(col(pl.Subtle)).Border(1, col(pl.Border).Alpha(.85)).AlignItems(ui.Center).Children(func() {
						ui.Text(c, props.Shortcut).FontSize(10.5).FontWeight(600).LineHeight(1.3).TextColor(col(pl.Secondary)).SingleLine()
					})
				}
			})
		}
		if props.Subtitle != "" {
			ui.Text(c.Key("subtitle"), props.Subtitle).
				FontSize(11.5).LineHeight(1.45).TextColor(col(pl.Secondary)).Wrap()
		}
		if len(props.Meta) > 0 {
			ui.Box(c.Key("meta-sep")).FillWidth().Height(1).Background(col(pl.Border).Alpha(.55))
			ui.Column(c.Key("meta-list")).FillWidth().Gap(4).Children(func() {
				for i, item := range props.Meta {
					if item.Label == "" && item.Value == "" {
						continue
					}
					ui.Row(c.Key(i)).FillWidth().Gap(16).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						if item.Label != "" {
							ui.Text(c, item.Label).FontSize(11).LineHeight(1.35).TextColor(col(pl.Secondary)).Shrink(0)
						}
						if item.Value != "" {
							ui.Text(c, item.Value).FontSize(11.5).FontWeight(500).LineHeight(1.35).
								TextColor(col(pl.Text)).SingleLine().TruncateMiddle().MinWidth(0)
						}
					})
				}
			})
		}
		if props.Danger != "" {
			ui.Text(c.Key("danger"), props.Danger).
				FontSize(11.5).LineHeight(1.4).TextColor(col(pl.Danger)).Wrap()
		}
	})
}

// tipStatic draws the tip without an anchor, for the gallery and screenshots.
func tipStatic(c *ui.Context, text string) ui.Element {
	return tipSurface(ui.Row(c), pal(c)).Children(func() { buildTipTextBody(c, text, pal(c)) })
}

// overlayDepth counts the Dialog, Popover and Menu contents being built. MyGo's TooltipBase takes Escape for itself
// while its tip shows, so inside an overlay the first Escape would hide the tip instead of closing the overlay.
// Builds are synchronous on the UI thread, so a counter is a safe scope.
var overlayDepth atomic.Int32

// inOverlay builds content with tooltips switched to the self-drawn form that never touches Escape.
func inOverlay(content func()) {
	overlayDepth.Add(1)
	defer overlayDepth.Add(-1)
	content()
}

// tipDelay is how long the pointer rests before a self-drawn tip shows; keyboard focus shows it at once.
const tipDelay = 450 * time.Millisecond

type tipState struct{ since time.Time }

// overlayCustomTip draws a tip in MyGo's plain overlay layer, positioned above
// the anchor like TooltipBase would, without registering an Escape shortcut.
func overlayCustomTip(c *ui.Context, anchor ui.Element, render func(ui.Element)) {
	st := ui.Local(anchor, "kit-tip", func() tipState { return tipState{} })
	show := anchor.FocusVisible()
	if !show && anchor.Hovered() {
		if st.since.IsZero() {
			st.since = c.Now()
		}
		if wait := tipDelay - c.Now().Sub(st.since); wait <= 0 {
			show = true
		} else {
			c.After(wait)
		}
	} else if !anchor.Hovered() {
		st.since = time.Time{}
	}
	if !show {
		return
	}
	ui.Overlay(c, func() {
		tip := ui.Box(c.Key(anchor.ID())).Absolute().PassThrough().Role(ui.RoleTooltip)
		tip.AttachTo(anchor, ui.AnchorTop, ui.AnchorBottom).Margin(tipGap, 0, tipGap, 0)
		render(tip)
	})
}
