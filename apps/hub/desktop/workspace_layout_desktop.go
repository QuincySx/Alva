//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceConversationMinWidth float32 = 432
	workspaceCompactSidebarWidth  float32 = 192 // Room for the native left band and navigation controls.
	workspaceResourceMinWidth     float32 = 320
	workspaceResourceMaxWidth     float32 = 960
	workspaceWindowInset          float32 = 6
	workspaceRegionGap            float32 = 6
	workspacePaneRadius           float32 = theme.RadiusPane
	workspaceShellWidth                   = 2*workspaceWindowInset + workspaceRegionGap
	workspacePaneMotionDuration           = theme.MotionNormal
)

func workspacePaneTransition() ui.ElementTransition {
	return ui.ElementTransition{Duration: workspacePaneMotionDuration, Position: true, Size: true}
}

func workspaceShell(c *ui.Context) ui.Element {
	return ui.Row(c).Fill().Padding(workspaceTopInset(c), workspaceWindowInset, workspaceWindowInset, workspaceWindowInset).
		Gap(workspaceRegionGap).AlignItems(ui.Stretch).Background(c.Theme().Background)
}

func workspaceMainSurface(c *ui.Context, key, label string) ui.Element {
	t := c.Theme()
	stroke := ui.RGBA(15, 23, 42, .06)
	if t.Dark {
		stroke = ui.RGBA(255, 255, 255, .07)
	}
	surface := ui.Column(c.Key(key)).Label(label).Grow(1).MinWidth(0).FillHeight().Gap(0).
		Background(t.Surface).Radius(workspacePaneRadius)
	if t.Dark {
		surface.Shadow(0, 10, 28, -8, ui.RGBA(0, 0, 0, .42))
	} else {
		surface.Shadow(0, 6, 24, -8, ui.RGBA(15, 23, 42, .09))
	}
	return surface.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		pt.Stroke(r, stroke, workspacePaneRadius, 1)
	})
}

func workspaceNavigationSurface(c *ui.Context, key, label string) ui.Element {
	stroke := ui.RGBA(15, 23, 42, .05)
	if c.Theme().Dark {
		stroke = ui.RGBA(255, 255, 255, .05)
	}
	return ui.Column(c.Key(key)).Label(label).Grow(1).MinWidth(0).FillHeight().Gap(0).
		Background(theme.UI(theme.Of(c).Sidebar)).Radius(workspacePaneRadius).
		DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Stroke(r, stroke, workspacePaneRadius, 1)
		})
}

func workspaceAuxiliarySurface(c *ui.Context, key, label string) ui.Element {
	return ui.Column(c.Key(key)).Label(label).Grow(1).MinWidth(0).FillHeight().Gap(0).
		Background(workspacePalette(c).subtle).Radius(workspacePaneRadius).Border(1, c.Theme().Border)
}

type workspaceLayoutState struct {
	sidebarWidth                            float32 // Zero restores Foundation size.sidebar.
	sidebarCollapsed                        bool
	changed, widthChanged, collapsedChanged uint64
	sidebarResize                           workspaceSplitterState
	sessionPaneOpener                       ui.Handle
}

type workspaceSplitterState struct {
	handle             ui.Handle
	dragging           bool
	startX, startWidth float32
}

type workspaceSplitterSpec struct {
	key, label, tooltip                string
	minimum, maximum, width, direction float32
	valid                              func() bool
	resize                             func(float32)
	reset                              func()
}

// Both pane edges use window coordinates: their own bounds move while dragging.
// Keeping the initial absolute pointer position avoids accumulating that motion.
func workspaceSplitter(c *ui.Context, state *workspaceSplitterState, spec workspaceSplitterSpec) ui.Element {
	edge := ui.Box(c.Key(spec.key)).Absolute().Top(0).Width(8).FillHeight().Cursor(ui.CursorResizeEW).
		Focusable().Role(ui.RoleSplitter).Label(spec.label).Tooltip(spec.tooltip).
		Range(float64(spec.minimum), float64(spec.maximum), float64(spec.width)).Disabled(!spec.valid()).Bind(&state.handle)
	edge.HandleInput(func(ev ui.InputEvent) bool {
		if !spec.valid() {
			state.dragging = false
			return false
		}
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			state.handle.Focus(c)
			state.dragging = true
			state.startX = state.handle.Bounds(c).X + ev.X
			state.startWidth = spec.width
			return true
		case ui.InputPointerMove:
			if ev.Button == 0 && state.dragging {
				spec.resize(state.startWidth + spec.direction*(state.handle.Bounds(c).X+ev.X-state.startX))
				return true
			}
		case ui.InputPointerUp:
			if ev.Button == 0 && state.dragging {
				state.dragging = false
				return true
			}
		case ui.InputKeyDown:
			if ev.Mods != 0 {
				return false
			}
			switch ev.Key {
			case ui.KeyLeft:
				spec.resize(spec.width - spec.direction*16)
			case ui.KeyRight:
				spec.resize(spec.width + spec.direction*16)
			case ui.KeyHome:
				spec.reset()
			case ui.KeyEnd:
				spec.resize(spec.maximum)
			default:
				return false
			}
			return true
		}
		return false
	})
	if edge.Hovered() || edge.Focused() || state.dragging {
		color := c.Theme().Accent
		edge.Draw(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X + r.W/2, Y: r.Y, W: 1, H: r.H}, color, 0)
		})
	}
	return edge
}

func (p *NativePage) workspaceSidebarDisplayedWidth(viewport float32) float32 {
	if p.layout.sidebarCollapsed {
		return 0
	}
	width := p.layout.sidebarWidth
	if width == 0 {
		width = hub.DefaultSidebarWidth
	}
	// A smaller viewport changes only the display, never the saved preference.
	minimum, maximum := p.workspaceSidebarWidthBounds(viewport)
	return min(max(minimum, width), maximum)
}

func (p *NativePage) workspaceSidebarWidthBounds(viewport float32) (minimum, maximum float32) {
	minimum = hub.MinSidebarWidth
	maximum = viewport - workspaceShellWidth - 48 - workspaceConversationMinWidth
	if p.workspaceResourcesVisible() && !p.workspaceResourcesFullWidth() {
		maximum = viewport - workspaceShellWidth - workspaceRegionGap - p.workspaceSplitConversationWidth(viewport) - workspaceResourceMinWidth
		minimum = min(minimum, max(workspaceCompactSidebarWidth, maximum))
	}
	return minimum, max(minimum, min(hub.MaxSidebarWidth, maximum))
}

func (p *NativePage) workspaceSplitConversationWidth(viewport float32) float32 {
	regular := workspaceConversationMinWidth + 2*float32(theme.Space4) // Transcript and composer side padding.
	if p.layout.sidebarCollapsed {
		return regular
	}
	// When both auxiliary panes are open, share the narrow-window space
	// between navigation and conversation before compressing the resources.
	available := viewport - workspaceShellWidth - workspaceRegionGap - workspaceCompactSidebarWidth - workspaceResourceMinWidth
	return max(workspaceConversationMinWidth, min(regular, available))
}

func (p *NativePage) workspaceResourceWidth(preferred, viewport float32) float32 {
	if preferred == 0 {
		preferred = theme.SizePanel(false)
	}
	insets := workspaceShellWidth
	if !p.layout.sidebarCollapsed {
		insets += workspaceRegionGap
	}
	available := max(float32(0), viewport-insets-p.workspaceSidebarDisplayedWidth(viewport))
	// Even below the native window minimum, keep both panes in the layout.
	conversation := min(p.workspaceSplitConversationWidth(viewport), available*2/3)
	return min(preferred, workspaceResourceMaxWidth, available-conversation)
}

func (p *NativePage) resizeWorkspaceResources(s *workspaceResourceSession, value, viewport float32) {
	if s != p.workspaceResourceSession() || !s.loaded || p.workspaceResourcesFullWidth() {
		return
	}
	value = p.workspaceResourceWidth(max(workspaceResourceMinWidth, value), viewport)
	if value >= workspaceResourceMinWidth && value != p.workspaceResourceWidth(s.view.Width, viewport) {
		s.view.Width = value
		p.changedWorkspaceResources()
	}
}

func (p *NativePage) buildWorkspaceResourceResize(c *ui.Context, s *workspaceResourceSession, viewport float32) {
	maximum := p.workspaceResourceWidth(workspaceResourceMaxWidth, viewport)
	workspaceSplitter(c, &p.resources.resize, workspaceSplitterSpec{
		key: "resource-resize", label: "Resize resource workspace",
		tooltip: "拖动调整资料宽度；方向键调整，Home 恢复默认宽度",
		minimum: min(workspaceResourceMinWidth, maximum), maximum: maximum, width: p.workspaceResourceWidth(s.view.Width, viewport), direction: -1,
		valid: func() bool {
			return maximum > workspaceResourceMinWidth && p.workspaceResourceSession() == s && s.loaded && !p.workspaceResourcesFullWidth()
		},
		resize: func(value float32) { p.resizeWorkspaceResources(s, value, viewport) },
		reset: func() {
			if s.view.Width != 0 {
				s.view.Width = 0
				p.changedWorkspaceResources()
			}
		},
	}).Left(-8)
}

func (p *NativePage) changeWorkspaceSidebar(width float32, collapsed bool) {
	if width != 0 {
		width = max(float32(hub.MinSidebarWidth), min(float32(hub.MaxSidebarWidth), width))
	}
	if p.layout.sidebarWidth == width && p.layout.sidebarCollapsed == collapsed {
		return
	}
	p.layout.changed++
	if p.layout.sidebarWidth != width {
		p.layout.widthChanged = p.layout.changed
	}
	if p.layout.sidebarCollapsed != collapsed {
		p.layout.sidebarResize.dragging = false
		p.layout.collapsedChanged = p.layout.changed
	}
	p.layout.sidebarWidth, p.layout.sidebarCollapsed = width, collapsed
}

func (p *NativePage) toggleWorkspaceSidebar() {
	p.changeWorkspaceSidebar(p.layout.sidebarWidth, !p.layout.sidebarCollapsed)
}

func (p *NativePage) buildWorkspaceSidebarResize(c *ui.Context, viewport float32) {
	width := p.workspaceSidebarDisplayedWidth(viewport)
	minimum, maximum := p.workspaceSidebarWidthBounds(viewport)
	workspaceSplitter(c, &p.layout.sidebarResize, workspaceSplitterSpec{
		key: "sidebar-resize", label: "Resize session navigation",
		tooltip: "拖动调整导航宽度；方向键调整，Home 恢复默认宽度",
		minimum: minimum, maximum: maximum, width: width, direction: 1,
		valid: func() bool { return minimum < maximum && !p.layout.sidebarCollapsed && !p.isWorkspaceSettings() },
		resize: func(value float32) {
			if value = max(minimum, min(value, maximum)); value != width {
				p.changeWorkspaceSidebar(value, false)
			}
		},
		reset: func() { p.changeWorkspaceSidebar(0, false) },
	}).Left(width - 8)
}
