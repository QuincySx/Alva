//go:build desktop

package hubdesktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

// The Hub owns the GUI conversation. Terminal tabs own independent hc
// attachments. A nil selection shows the GUI without ending any terminal.
type terminalDeck struct {
	display           workspaceDisplay
	recovery          recoveryState
	core              workbench.Core
	guiOpen, termOpen bool
	visible           []*terminalWorkspace
	painted           []*terminalWorkspace
	dirs              map[string]*terminalGroup
	serial            int
	gui               []hub.Session
}
type terminalGroup struct {
	panes                 []*terminalWorkspace
	stacked               bool
	paneWidth             float32
	paneDivider           workspaceSplitterState
	confirm               *terminalWorkspace
	tabs                  []*terminalWorkspace
	active                *terminalWorkspace
	side                  int // -1 before chat, 1 after chat, 0 single
	width                 float32
	splitter              workspaceSplitterState
	dragging, dropPending bool
}

func (p *NativePage) currentGroup() *terminalGroup {
	if p.pane != "" || len(p.termDeck.dirs) == 0 {
		return nil
	}
	return p.termDeck.dirs[p.terminalScope()]
}
func (p *NativePage) terminalScope() string {
	if p.workspaces.scope.RepositoryID != "" {
		return p.workspaces.scope.Path
	}
	if p.selected != "" && p.detail.Session.ID == p.selected {
		return p.detail.Session.Workspace
	}
	return p.workspace
}
func (p *NativePage) showDeckChat() {
	if g := p.currentGroup(); g != nil && g.side == 0 {
		g.selectTab(nil)
	}
}
func (g *terminalGroup) selectTab(r *terminalWorkspace) {
	if g.active != nil && g.active.view != nil {
		g.active.display.open = false
		g.active.view.release()
	}
	g.confirm = nil
	g.active = r
	if r != nil {
		r.takeFocus = true
	}
}
func (p *NativePage) closeManaged(g *terminalGroup, r *terminalWorkspace) {
	i := slices.Index(g.tabs, r)
	if i < 0 {
		return
	}
	var neighbor *terminalWorkspace
	if j := slices.Index(g.panes, r); j >= 0 && len(g.panes) > 1 {
		neighbor = g.panes[(j+1)%len(g.panes)]
	}
	if g.confirm == r {
		g.confirm = nil
	}
	g.removePane(r)
	g.tabs = slices.Delete(g.tabs, i, i+1)
	r.disconnect()
	if g.active != nil && g.active != r {
		g.active.takeFocus = true
	}
	if g.active == r {
		g.active = nil
		if neighbor != nil {
			g.selectTab(neighbor)
		} else if len(g.tabs) > 0 {
			g.selectTab(g.tabs[min(i, len(g.tabs)-1)])
		} else {
			g.side = 0
		}
	}
}
func (p *NativePage) closeManagedTabs() {
	for _, g := range p.termDeck.dirs {
		for _, r := range g.tabs {
			r.disconnect()
		}
	}
	p.termDeck.dirs = nil
	p.termDeck.visible = nil
	p.termDeck.painted = nil
}
func (p *NativePage) launchTerminal(cfg workbench.CLILaunch) {
	if p.pane != "" || p.busy || p.workspaceComposerLoading() && !p.workspaceDeveloperEmpty() {
		return
	}
	dir, err := p.terminalDirectory()
	if err != nil {
		p.problem = err.Error()
		return
	}
	p.launchTerminalIn(dir, cfg)
}
func (p *NativePage) launchTerminalIn(dir string, cfg workbench.CLILaunch) {
	if p.pane != "" {
		return
	}
	client, err := p.termDeck.core.Open(dir, cfg)
	if err != nil {
		p.problem = err.Error()
		return
	}
	p.problem = ""
	p.composer.closePopovers()
	p.finishWorkspaceVoiceForNavigation()
	p.mountTerminal(p.terminalScope(), dir, cfg, client)
}
func (p *NativePage) mountTerminal(key, dir string, cfg workbench.CLILaunch, client *workbench.Local) *terminalWorkspace {
	client.SetVisible(false)
	d := &p.termDeck
	if d.dirs == nil {
		d.dirs = map[string]*terminalGroup{}
	}
	g := d.dirs[key]
	if g == nil {
		g = &terminalGroup{}
		d.dirs[key] = g
	}
	d.serial++
	r := &terminalWorkspace{managed: true, launchConfig: cfg, local: client, client: client, launchDir: dir, tabKey: fmt.Sprintf("hc-%d", d.serial)}
	g.tabs = append(g.tabs, r)
	g.selectTab(r)
	r.watch(p, client.Terminal())
	return r
}
func (p *NativePage) quickGUI(target hub.Target) {
	p.showDeckChat()
	if p.workspaces.scope.RepositoryID != "" {
		p.newConversationWithTarget(target)
		return
	}
	dir := p.terminalScope()
	title := "Alva Agent"
	if target.EngineID != "" {
		title = hub.LocalEngineShortName(target.EngineID)
	}
	p.busy = true
	go func() {
		session, err := p.api().CreateWithRoute(p.ctx, title, dir, target)
		p.dispatch(func() {
			p.busy = false
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.termDeck.gui = append(p.termDeck.gui, session)
			p.selectSession(session.ID)
			p.refreshWorkspaceNavigation()
		})
	}()
}
func (p *NativePage) applyQuickTarget(target hub.Target) {
	if target.EngineID == "" || p.selected != "" {
		return
	}
	if err := p.api().ValidateTarget(target); err != nil {
		p.problem = err.Error()
		return
	}
	p.composer.target = target
	p.markWorkspaceDraftEdited()
}
func (p *NativePage) quickButton(c *ui.Context, terminal bool) {
	d := &p.termDeck
	open, other := &d.guiOpen, &d.termOpen
	if terminal {
		open, other = other, open
	}
	anchor := workspaceIconAction(c, "quick-open", "Quick open tab", "plus").Tooltip("快捷打开").Shrink(0).Disabled(p.busy || p.workspaces.loading).OnClick(func() { *other = false; *open = !*open })
	if !*open {
		return
	}
	width, height := c.Size()
	kit.Popover(c.Key("launch-menu"), anchor, open, kit.PopoverProps{Label: "Quick launcher", Width: 300, Configure: func(panel ui.Element) {
		if anchor.Bounds().X+302 > width {
			panel.AttachTo(anchor, ui.AnchorBottomRight, ui.AnchorTopRight)
		} else {
			panel.AttachTo(anchor, ui.AnchorBottomLeft, ui.AnchorTopLeft)
		}
		panel.MaxWidthPercent(95).MaxHeight(max(150, height-58)).Margin(5, 0, 0, 0)
	}}, func() {
		selectAction := func(action func()) func() {
			return func() {
				*open = false
				if !p.busy && !p.workspaces.loading {
					action()
				}
			}
		}
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			workspaceAction(c, "new-chat", "新建 Alva 对话", "message-square", false).OnClick(selectAction(func() { p.quickGUI(hub.Target{}) }))
			workspaceAction(c, "shell", "打开终端", "terminal", false).Disabled(!localTerminalSupported).OnClick(selectAction(func() { p.launchTerminal(workbench.CLILaunch{}) }))
			ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border)
			for _, v := range p.quickRoutes() {
				target, cfg, ok, enabled := v.target, v.cli, v.terminal, v.target.EngineID != ""
				ui.Row(c.Key(v.key)).FillWidth().Gap(6).Padding(0, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, v.title).FontSize(workspaceFontBody).FontWeight(550).Grow(1).MinWidth(0).SingleLine()
					workspaceControlIconButton(c, "cli", "终端", "terminal", "secondary", !localTerminalSupported || !ok).Label(v.title + " · 终端").OnClick(selectAction(func() { p.launchTerminal(cfg) }))
					gui := workspaceControlButton(c, "gui", "GUI", "secondary", !enabled).Label(v.title + " · GUI").OnClick(selectAction(func() { p.quickGUI(target) }))
					if !enabled {
						gui.Tooltip("先在本机 CLI 中启用账号")
					} else {
						gui.Tooltip(target.ProviderID + " · " + target.ModelID)
					}
				})
			}
			ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border)
			workspaceAction(c, "cli-settings", "管理本机 CLI…", "settings", false).OnClick(selectAction(p.openConnections))
			workspaceAction(c, "herdr", "连接 herdr…", "terminal", false).OnClick(selectAction(p.openTerminalWorkspace))
		})
	})
}
func (p *NativePage) managedHeaders(c *ui.Context, g *terminalGroup, split bool) {
	pal := terminalColors(p.readingPreferences().TerminalTheme)
	var size float32
	counts := map[string]int{}
	for _, r := range g.tabs {
		counts[r.local.Terminal().Title]++
	}
	if !split && g.active != nil {
		size = 134
	}
	labels := make(map[*terminalWorkspace]string, len(g.tabs))
	for _, r := range g.tabs {
		name := r.local.Terminal().Title
		if counts[name] > 1 {
			name += " " + r.tabKey[3:]
		}
		labels[r] = name
		tw, _ := c.MeasureText(0, ui.Span{Text: name, Size: workspaceFontBody})
		size += tw + 68
	}
	tabStrip(c, ui.ScrollHorizontal(c.Key("local-tabs")).Label("Terminal tabs")).Width(size).Shrink(1).MinWidth(0).Children(func() {
		ui.Row(c).Height(tabHeight + tabTail(c)).Gap(2).Children(func() {
			if !split && g.active != nil {
				back := workspaceControlIconButton(c, "back-gui", "Alva Agent", "message-square", "ghost").AlignSelf(ui.Start).Margin((tabHeight-workspaceIconControlSize)/2, 0, 0, 0).Label("Show GUI conversation").OnClick(func() { g.selectTab(nil) }).Drag(terminalDrop{g.active, true})
				g.dragging = g.dragging || back.Dragging()
			}
			for _, r := range slices.Clone(g.tabs) {
				name := labels[r]
				active := g.active == r
				fill := ui.Transparent
				if active {
					fill = pal.paper
				}
				tab := ear(c, r.tabKey, fill).Label("Terminal ear " + r.tabKey)
				tabHovered := tab.Hovered() || tab.FocusWithin()
				if !active && tabHovered {
					if c.Theme().Dark {
						tab.Background(c.Theme().SurfaceHover.Alpha(.6))
					} else {
						tab.Background(c.Theme().Surface.Alpha(.5))
					}
				}
				tab.Children(func() {
					color := c.Theme().TextMuted
					if active {
						color = pal.ink
					}
					button := ui.ButtonBase(c.Key("choose")).Drag(terminalDrop{r, false}).Label("Select "+r.tabKey).Tooltip("本机 · "+r.launchDir).Role(ui.RoleTab).AccessSelected(active).Height(28).Padding(0, 5).Gap(7).AlignItems(ui.Center).OnClick(func() { g.selectTab(r) }).ContextMenu(func(m *ui.Menu) { p.splitMenu(c, m, g, r) })
					g.dragging = g.dragging || button.Dragging()
					button.Children(func() {
						ui.Icon(c, workspaceIcon("terminal")).Size(15, 15).TextColor(color)
						ui.Text(c, name).SingleLine().MaxWidth(188).TruncateMiddle().FontSize(workspaceFontBody).TextColor(color)
					})
					tip := "结束终端及运行中的程序"
					if r.view == nil || r.view.ctx.Err() != nil {
						tip = "关闭标签"
					}
					closeButton := workspaceIconAction(c, "close", "Close "+r.tabKey, "x").Size(24, 24).Padding(4).Radius(6).Tooltip(tip).OnClick(func() { p.requestTerminalClose(g, r) })
					closeActive := closeButton.Hovered() || closeButton.FocusVisible() || closeButton.Pressed()
					closeColor := color
					if !active && !tabHovered && !closeActive {
						closeColor = color.Alpha(.45)
					}
					closeButton.TextColor(closeColor)
					if closeActive {
						if active {
							closeButton.Background(pal.paper.Mix(pal.ink, .14))
						} else {
							closeButton.Background(workspacePalette(c).hover)
						}
					}
				})
			}
		})
	})
	p.quickButton(c, true)
	ui.Spacer(c)
}
func (p *NativePage) splitMenu(c *ui.Context, m *ui.Menu, g *terminalGroup, r *terminalWorkspace) {
	if v := r.launchConfig.Vendor; v == "codex" || v == "claude" || v == "antigravity-cli" {
		if m.Item("绑定剪贴板中的会话 ID").Chosen() {
			id := strings.TrimSpace(c.Services().ReadClipboard())
			if workbench.ValidSessionID(id) {
				r.launchConfig.SessionID = id
				r.problem = ""
			} else {
				r.problem = "需要 UUID 格式的会话 ID"
			}
		}
		if r.launchConfig.SessionID != "" && m.Item("解除绑定 · "+r.launchConfig.SessionID).Chosen() {
			r.launchConfig.SessionID = ""
		}
	}
	for _, v := range []struct {
		label string
		stack bool
	}{{"向右拆分终端", false}, {"向下拆分终端", true}} {
		if m.Item(v.label).Disabled(len(g.panes) >= 4).Chosen() && slices.Contains(g.tabs, r) {
			g.selectTab(r)
			p.splitShell(g, v.stack)
		}
	}
	if m.Item("在终端中查找").Disabled(r.view == nil || r.view.screen == nil).Chosen() && slices.Contains(g.tabs, r) {
		g.selectTab(r)
		r.view.startSearch(p)
	}
	m.Separator()
	for _, choice := range []struct {
		label string
		side  int
	}{{"终端在左", -1}, {"终端在右", 1}, {"合并标签页", 0}} {
		if m.Item(choice.label).Chosen() && slices.Contains(g.tabs, r) {
			g.selectTab(r)
			g.panes = nil
			g.side = choice.side
		}
	}
}
func (p *NativePage) hasQuickGUI() bool {
	return p.selected != "" && slices.ContainsFunc(p.termDeck.gui, func(s hub.Session) bool { return s.ID == p.selected })
}
func (p *NativePage) quickGUITabs(c *ui.Context) bool {
	first, leading := true, false
	dir := p.terminalScope()
	tabStrip(c, ui.ScrollHorizontal(c.Key("quick-gui")).Label("GUI tabs")).Width(float32(130 * len(p.termDeck.gui))).Shrink(1).MinWidth(0).Children(func() {
		ui.Row(c).Height(tabHeight + tabTail(c)).Gap(2).Children(func() {
			for _, session := range slices.Clone(p.termDeck.gui) {
				if session.Workspace != dir && session.ID != p.selected {
					continue
				}
				if first {
					leading = session.ID == p.selected
					first = false
				}
				active := session.ID == p.selected
				fill, color := ui.Transparent, c.Theme().TextMuted
				if active {
					fill, color = c.Theme().Surface, c.Theme().Accent
				}
				tab := ear(c, session.ID, fill).MaxWidth(188).Shrink(0).Label("GUI ear " + session.ID)
				tabHovered := tab.Hovered() || tab.FocusWithin()
				if !active && tabHovered {
					if c.Theme().Dark {
						tab.Background(c.Theme().SurfaceHover.Alpha(.6))
					} else {
						tab.Background(c.Theme().Surface.Alpha(.5))
					}
				}
				tab.Children(func() {
					ui.ButtonBase(c.Key("pick")).Label("GUI "+session.ID).Tooltip(session.Title+"\n本机 · GUI · "+session.Workspace).Role(ui.RoleTab).AccessSelected(active).MinWidth(0).Shrink(1).Disabled(p.busy).Padding(0, 5).Height(28).AlignItems(ui.Center).Gap(6).OnClick(func() { p.selectSession(session.ID) }).Children(func() {
						ui.Icon(c, workspaceIcon("message-square")).Size(15, 15).TextColor(color)
						ui.Text(c, session.Title).MinWidth(0).Shrink(1).FontSize(workspaceFontBody).TextColor(color).SingleLine().TruncateMiddle()
					})
					closeButton := workspaceIconAction(c, "close", "Close GUI "+session.ID, "x").Size(24, 24).Shrink(0).Padding(4).Radius(6).Disabled(p.busy).Tooltip("关闭标签，保留会话").OnClick(func() {
						p.termDeck.gui = slices.DeleteFunc(p.termDeck.gui, func(s hub.Session) bool { return s.ID == session.ID })
						if p.selected != session.ID {
							return
						}
						for _, other := range p.termDeck.gui {
							if other.Workspace == dir {
								p.selectSession(other.ID)
								return
							}
						}
						p.startWorkspaceTaskInProject(dir)
					})
					closeActive := closeButton.Hovered() || closeButton.FocusVisible() || closeButton.Pressed()
					closeColor := c.Theme().TextMuted
					if !active && !tabHovered && !closeActive {
						closeColor = closeColor.Alpha(.45)
					} else if closeActive {
						closeColor = c.Theme().Text
						closeButton.Background(workspacePalette(c).hover)
					}
					closeButton.TextColor(closeColor)
				})
			}
		})
	})
	return leading
}
func (p *NativePage) buildManagedColumn(c *ui.Context, g *terminalGroup, split bool, viewport float32) {
	col := ui.Column(c.Key("hc-column")).Label("Terminal column").MinWidth(0).FillHeight().Gap(workspaceHeaderGap)
	if split && g.width > 0 {
		col.Width(min(g.width, viewport*.62)).Shrink(1)
	} else {
		col.Grow(1)
	}
	col.Children(func() {
		left, right := float32(0), float32(4)
		if p.layout.sidebarCollapsed && (!split || g.side < 0) {
			left = c.TitleBar().Left + workspaceIconControlSize + 12
		}
		if !p.workspaceResourcesVisible() && (!split || g.side > 0) {
			right = workspaceRightSafeInset(c) + workspaceIconControlSize
		}
		workspaceColumnToolbar(c, "term-header", "Terminal header", left, right, func() { p.managedHeaders(c, g, split) })
		surface := terminalColors(p.readingPreferences().TerminalTheme).scoped(c, "hc-content").Label("Managed terminal").Grow(1).MinWidth(0).FillHeight().Gap(0).Radius(workspacePaneRadius)
		surface.Padding(10, 0, 14, 0).Children(func() {
			if g.active == nil {
				return
			}
			if !split || g.side > 0 {
				p.workspaceShortcuts(c, true, split)
			}
			p.terminalPanes(c, g)
			if !split && viewport >= 790 {
				g.dropTargets(c)
			}
		})
		if split {
			direction := float32(-1)
			if g.side < 0 {
				direction = 1
			}
			width := col.Bounds().W
			edge := workspaceSplitter(c, &g.splitter, workspaceSplitterSpec{key: "hc-divider", label: "Resize terminal pane", tooltip: "调整终端宽度", minimum: 250, maximum: viewport * .62, width: width, direction: direction, valid: func() bool { return g.active != nil }, resize: func(v float32) { g.width = max(250, min(v, viewport*.62)) }, reset: func() { g.width = 0 }})
			if g.side < 0 {
				edge.Right(-4)
			} else {
				edge.Left(-4)
			}
		}
	})
}

type terminalDrop struct {
	tab  *terminalWorkspace
	chat bool
}

// Keep targets mounted for the release frame, when Dragging becomes false.
func (g *terminalGroup) dropTargets(c *ui.Context) {
	if !g.dragging && !g.dropPending {
		return
	}
	g.dropPending = g.dragging
	for _, side := range []int{-1, 1} {
		zone := ui.Box(c.Key(fmt.Sprint("split-drop-", side))).Absolute().Top(0).FillHeight().WidthPercent(50)
		if side < 0 {
			zone.Left(0)
		} else {
			zone.Right(0)
		}
		if _, ok := ui.DragOver[terminalDrop](zone); ok {
			zone.Background(c.Theme().Accent.Alpha(.12)).Border(2, c.Theme().Accent).Radius(10)
		}
		if d, ok := ui.Drop[terminalDrop](zone); ok && slices.Contains(g.tabs, d.tab) {
			g.selectTab(d.tab)
			g.side = side
			if d.chat {
				g.side = -side
			}
			g.dropPending = false
			c.Invalidate()
		}
	}
}

const tabHeight float32 = 30
const tabRadius float32 = 8

// Extend only the background below the centered 30px control area.
const tabTop = (workspaceHeaderHeight - tabHeight) / 2

func tabTail(c *ui.Context) float32 {
	_ = c
	return 0
}
func tabStrip(c *ui.Context, e ui.Element) ui.Element {
	return e.AlignSelf(ui.Center).Height(tabHeight)
}
func tabStyle(c *ui.Context, e ui.Element, fill ui.Color, inset float32) ui.Element {
	styled := e.Height(tabHeight).Radius(tabRadius).Padding(0, inset).AlignItems(ui.Center).Background(fill)
	if fill != ui.Transparent {
		stroke := c.Theme().Border.Alpha(.55)
		if c.Theme().Dark {
			stroke = ui.RGBA(255, 255, 255, .08)
		}
		styled.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
			painter.Stroke(bounds, stroke, tabRadius, 1)
		})
	}
	return styled
}
func ear(c *ui.Context, key string, fill ui.Color) ui.Element {
	return tabStyle(c, ui.Row(c.Key(key)), fill, 6)
}
func tabSurface(c *ui.Context, key, label string, leading bool) ui.Element {
	_ = leading
	return workspaceMainSurface(c, key, label)
}

type quickRoute struct {
	key, title string
	target     hub.Target
	cli        workbench.CLILaunch
	terminal   bool
}

func (p *NativePage) quickRoutes() []quickRoute {
	var rows []quickRoute
	targets := p.api().AvailableTargets()
	seen := map[string]bool{}
	add := func(t hub.Target, spec hub.EngineSpec) {
		id := t.EngineID
		if id == "" {
			id = spec.ID
		}
		title := strings.TrimSuffix(hub.LocalEngineShortName(id), " CLI")
		key := fmt.Sprintf("%d", len(rows))
		row := quickRoute{key: key, title: title, target: t}
		if spec.Interactive {
			if t.EngineID != "" {
				row.cli, row.terminal = p.modelTerminalCLI(t)
			} else if spec.Standalone {
				row.cli = workbench.CLILaunch{Vendor: id}
				row.terminal = true
			}
		}
		if t.EngineID != "" || row.terminal {
			rows = append(rows, row)
		}
	}
	for _, spec := range hub.BuiltinEngineSpecs() {
		found := false
		for _, t := range targets {
			if t.EngineID == spec.ID && hub.IsLocalEngineTarget(t) && !hub.IsUnconfiguredTarget(t) {
				if _, connected := hub.ConnectionAccountID(t.AccountSource); connected {
					continue
				}
				add(t, spec)
				found = true
				seen[t.EngineID+"|"+t.AccountSource] = true
				break
			}
		}
		if !found && spec.Standalone {
			add(hub.Target{}, spec)
		}
	}
	for _, t := range targets {
		key := t.EngineID + "|" + t.AccountSource
		if t.EngineID == "" || t.EngineID == "alva" || seen[key] || hub.IsUnconfiguredTarget(t) {
			continue
		}
		seen[key] = true
		add(t, hub.EngineSpec{})
	}
	return rows
}
