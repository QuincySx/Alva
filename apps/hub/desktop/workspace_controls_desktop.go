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

// Both Kit and the workspace use the same action state machine. The host
// only resolves its product-specific SVG assets and legacy intent names.
func workspaceControlButton(c *ui.Context, key, text, kind string, disabled ...bool) ui.Element {
	return workspaceControlAction(c, key, text, "", kind, false, nil, disabled...)
}

func workspaceControlIconButton(c *ui.Context, key, text, icon, kind string, disabled ...bool) ui.Element {
	return workspaceControlAction(c, key, text, icon, kind, false, nil, disabled...)
}

func (p *NativePage) workspaceControlAction(c *ui.Context, key, text, icon, kind string, busy bool, action func(), disabled ...bool) ui.Element {
	return workspaceControlAction(c, key, text, icon, kind, busy, action, disabled...)
}

func workspaceControlAction(c *ui.Context, key, text, icon, kind string, busy bool, action func(), disabled ...bool) ui.Element {
	props := kit.ButtonProps{Key: key, Busy: busy, Disabled: len(disabled) > 0 && disabled[0], OnClick: action}
	switch kind {
	case "primary":
		props.Kind = kit.Primary
	case "ghost", "suggestion":
		props.Kind = kit.Ghost
	case "danger":
		props.Kind = kit.Danger
	}
	if icon != "" {
		props.LeadingSVG = workspaceIcon(icon)
		props.IconOnly = text == ""
	}
	return kit.Button(c, text, props)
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
