// INPUT: Alva DialogHeader/DialogFooter definitions, the popover and dialog block recipes, MyGo PopoverBase and DialogBase.
// OUTPUT: Popover, Dialog (centered) and Sheet (right edge) with DialogHeader and DialogFooter; every floating surface uses shadow.popup.
// POS: [L7 Kit] Focus lock, Escape, backdrop dismissal and focus return are MyGo's DialogBase/PopoverBase; the kit supplies the look and the Esc/focus tests.
//go:build desktop

package kit

import (
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/audit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	dialogWidth = 480
	scrimAlpha  = .35
	// dialogMargins is the margin on both sides of a dialog together.
	dialogMargins = 2 * theme.Space6
	// dialogIconBleed pulls 28x28 header icon buttons outward so their 14px glyph aligns with the 24px content grid.
	dialogIconBleed = theme.Space2
)

// PopoverProps configure Popover.
type PopoverProps struct {
	// Label names the panel for assistive technology.
	Label string
	// Width fixes the panel width; zero hugs the content.
	Width float32
	// Configure customizes placement, geometry and bindings after the shared surface is applied.
	Configure func(ui.Element)
	// Transparent leaves the outer panel unstyled for grouped PanelSurface children.
	Transparent bool
}

// Popover shows content in a floating panel below anchor while *open is true. Escape or a press outside closes it and MyGo
// returns the focus to the element that had it; where there is no room below it flips above.
func Popover(c *ui.Context, anchor ui.Element, open *bool, p PopoverProps, content func()) ui.Element {
	audit.Named("Popover", p.Label)
	return buildPopover(c, anchor, open, p, content)
}

func buildPopover(c *ui.Context, anchor ui.Element, open *bool, p PopoverProps, content func()) ui.Element {
	return ui.PopoverBase(c, anchor, open, func(panel ui.Element) {
		panel.Label(p.Label)
		if p.Transparent {
			panel.Margin(theme.Space1, 0, 0)
		} else {
			anchoredPopupSurface(panel, pal(c))
		}
		if p.Width > 0 {
			panel.Width(p.Width)
		}
		if p.Configure != nil {
			p.Configure(panel)
		}
		panel.Children(func() { inOverlay(content) })
	})
}

// DialogProps configure Dialog and Sheet.
type DialogProps struct {
	// Label names the dialog for assistive technology.
	Label string
	// Width fixes the panel width; zero uses the design dialog width (or the panel width for a Sheet).
	Width float32
	// Height fixes the panel height of a centered dialog, within its available space.
	Height float32
	// MaxHeight optionally limits a centered dialog further than the window margins.
	MaxHeight float32
	// Header builds fixed content above the scrollable body.
	Header func()
	// Footer builds fixed content below the scrollable body.
	Footer func()
	// BodyLabel optionally names the scrollable body for assistive technology.
	BodyLabel string
	// BodyKey distinguishes scroll state when a dialog changes steps.
	BodyKey string
	// DismissLocked ignores Escape and backdrop clicks while an operation must finish.
	DismissLocked bool
	// OnDismiss runs after Escape or a backdrop click closes the dialog.
	OnDismiss func()
	// Sheet docks the panel to the right edge at full height instead of centering it.
	Sheet bool
}

// Dialog shows content over a scrim while *open is true. Focus stays inside, Escape or a click on the scrim closes it,
// and the focus returns to the element that opened it.
func Dialog(c *ui.Context, open *bool, p DialogProps, content func()) {
	audit.Named("Dialog", p.Label)
	pl := pal(c)
	w, h := c.Size()
	// Centered dialogs also clear the reserved native title-bar band.
	top := max(float32(theme.Space6), c.TitleBar().Height+theme.Space2)
	fitW, fitH := max(0, w-dialogMargins), max(0, h-2*top)
	if p.MaxHeight > 0 {
		fitH = min(fitH, p.MaxHeight)
	}
	modal := ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(col(pl.Scrim).Alpha(scrimAlpha))
		panel.Label(p.Label).Background(col(pl.Surface)).Border(1, col(pl.Border)).Padding(theme.Space6)
		popupShadow(panel, pl)
		if p.Sheet {
			backdrop.Row().Justify(ui.End).AlignItems(ui.Stretch)
			panel.Width(theme.SizePanel(false)).Radius(0).MaxWidth(w)
			if p.Width > 0 {
				panel.Width(p.Width)
			}
		} else {
			// A dialog never outgrows the window: it keeps a space.6 margin and its content scrolls instead.
			panel.Radius(theme.RadiusCard).Width(dialogWidth).MaxWidth(fitW).MaxHeight(fitH)
			if p.Width > 0 {
				panel.Width(p.Width)
			}
			if p.Height > 0 {
				panel.Height(min(p.Height, fitH))
			}
		}
		if p.Header != nil || p.Footer != nil {
			panel.Gap(theme.Space3)
		}
		panel.Children(func() {
			if p.Header != nil {
				inOverlay(p.Header)
			}
			bodyContext := c.Key("kit-dialog-body")
			if p.BodyKey != "" {
				bodyContext = bodyContext.Key(p.BodyKey)
			}
			// Use the panel's end padding for the scrollbar so its whole hit area clears the content.
			body := ui.Scroll(bodyContext).Grow(1).MinHeight(0).
				MarginEnd(-theme.Space4).PaddingEnd(theme.Space4).
				ScrollbarStyle(ui.ScrollbarStyle{TrackWidth: theme.Space3})
			if p.BodyLabel != "" {
				body.Label(p.BodyLabel)
			}
			body.Children(func() {
				ui.Column(c.Key("kit-dialog-content")).FillWidth().Gap(theme.Space4).Children(func() { inOverlay(content) })
			})
			if p.Footer != nil {
				inOverlay(p.Footer)
			}
		})
	})
	if modal.Dismissed() {
		if p.DismissLocked {
			*open = true
		} else if p.OnDismiss != nil {
			p.OnDismiss()
		}
	}
}

// DialogHeader is the dialog title block: title, optional description and a close action when onClose is set.
func DialogHeader(c *ui.Context, title, description string, onClose func()) ui.Element {
	return ui.Row(c).FillWidth().Gap(theme.Space4).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("copy")).Grow(1).MinWidth(0).Gap(theme.Space1).Children(func() {
			Text(c, title, TextProps{Role: RoleSubtitle, Strong: true, Key: "title"})
			if description != "" {
				Text(c, description, TextProps{Tone: ToneSecondary, Key: "desc"})
			}
		})
		if onClose != nil {
			IconButton(c, icon.Close, "关闭", IconButtonProps{OnClick: onClose, Key: "close"}).MarginEnd(-dialogIconBleed)
		}
	})
}

// DialogFooter right-aligns the dialog actions (Buttons) with space.2 between them.
func DialogFooter(c *ui.Context, actions func()) ui.Element {
	return ui.Row(c).FillWidth().Justify(ui.End).Gap(theme.Space2).Children(actions)
}
