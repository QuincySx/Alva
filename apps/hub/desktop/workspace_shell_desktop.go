//go:build desktop

package hubdesktop

import (
	"fmt"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceSidebarWidth float32 = hub.DefaultSidebarWidth
	workspaceReadingWidth float32 = 760
)

// Keep quiet navigation labels neutral in both appearances. Accent is
// reserved for the selected destination and actionable state.
func navigationSecondary(c *ui.Context) ui.Color {
	t := c.Theme()
	return t.TextMuted.Mix(t.Text, .125)
}

func workspaceAction(c *ui.Context, key, label, icon string, selected bool) ui.Element {
	t := c.Theme()
	button := ui.ButtonBase(c.Key(key)).Label(label).FillWidth().MinWidth(0).
		Padding(4, 8).Gap(8).AlignItems(ui.Center).Radius(8).TextColor(t.Text).Selected(selected)
	switch {
	case selected:
		button.Background(workspacePalette(c).selection)
	case button.Pressed():
		button.Background(t.SurfacePressed)
	case button.Hovered():
		button.Background(t.SurfaceHover)
	}
	button.Children(func() {
		iconColor, labelColor := t.TextMuted, t.Text
		if selected {
			iconColor, labelColor = t.Accent, t.Accent
		} else if icon == "folder" || icon == "calendar" || icon == "users-round" || icon == "bot" {
			iconColor = t.Accent.Mix(t.TextMuted, .25)
		}
		ui.Icon(c, workspaceIcon(icon)).Size(workspaceIconSize, workspaceIconSize).TextColor(iconColor).Shrink(0)
		ui.Text(c, label).TextColor(labelColor).FontSize(workspaceFontBody).LineHeight(1.5).Grow(1).MinWidth(0).SingleLine()
	})
	return button
}

func navigationIconAction(c *ui.Context, key, label, icon string) ui.Element {
	return workspaceIconAction(c, key, label, icon).TextColor(navigationSecondary(c))
}

func workspaceIconAction(c *ui.Context, key, label, icon string) ui.Element {
	t := c.Theme()
	button := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Size(workspaceIconControlSize, workspaceIconControlSize).
		Padding(6).Radius(8).AlignItems(ui.Center).Justify(ui.Center).TextColor(t.TextMuted)
	if button.Pressed() {
		button.Background(t.SurfacePressed)
	} else if button.Hovered() || button.FocusVisible() {
		button.Background(t.SurfaceHover)
	}
	button.Children(func() { ui.Icon(c, workspaceIcon(icon)).Size(workspaceIconSize, workspaceIconSize) })
	return button
}

// Paint the shared surface behind sibling actions; each child keeps its own
// hit area, focus ring and callback without adding a second hover background.
func workspaceNavigationRowSurface(c *ui.Context, key string, selected, disabled bool) ui.Element {
	row := ui.Row(c.Key(key)).FillWidth().MinWidth(0).Height(workspaceNavigationRowHeight).Gap(0).Radius(8)
	if selected {
		row.Background(workspacePalette(c).selection)
	} else if !disabled && row.Hovered() {
		row.Background(workspacePalette(c).hover)
	}
	return row
}

func (p *NativePage) buildWorkspaceSidebar(c *ui.Context) {
	if p.layout.sidebarCollapsed {
		return
	}
	viewport, _ := c.Size()
	width := p.workspaceSidebarDisplayedWidth(viewport)
	ui.Column(c.Key("workspace-sidebar")).Label("Session sidebar").Width(width).Shrink(0).
		FillHeight().Gap(workspaceHeaderGap).
		Transition(ui.ElementTransition{Duration: workspacePaneMotionDuration, Position: true, Size: true,
			Enter: &ui.Motion{X: -width, Opacity: 1},
			Exit:  &ui.Motion{X: -width, Opacity: 0}}).Children(func() {
		workspaceColumnToolbar(c, "sidebar-tools", "Sidebar tools", workspaceLeftSafeInset(c, workspaceWindowInset), workspaceWindowInset, func() {
			ui.Spacer(c)
			searchBtn := workspaceIconAction(c, "workspace-search", "Search saved sessions", "search").Tooltip("").
				OnClick(p.openWorkspaceSearch)
			kit.RichTooltip(c, searchBtn, kit.RichTooltipProps{Title: "搜索任务", Shortcut: "⌘K"})
			newTaskBtn := workspaceIconAction(c, "workspace-new-task", "新任务", "plus").Label("New session").TextColor(c.Theme().Accent).Tooltip("").
				Disabled(p.busy).OnClick(p.startWorkspaceTask)
			kit.RichTooltip(c, newTaskBtn, kit.RichTooltipProps{Title: "新建任务", Shortcut: "⌘N"})
			ui.Box(c).Size(workspaceIconControlSize, workspaceIconControlSize).Shrink(0) // The shell owns the moving toggle above both panes.
		})
		workspaceNavigationSurface(c, "session-navigation", "Session navigation").FillWidth().Children(func() {
			ui.Column(c.Key("workspace-navigation")).Label("Navigation").Fill().Padding(theme.SpaceSidebarY, theme.SpaceSidebarX).Gap(2).Children(func() {
				if p.api().Teams() != nil || p.api().Companions() != nil {
					workspaceAction(c, "workspace-bot", "Alva Bot", "bot", p.pane == "bot" || p.pane == "companions").Height(workspaceNavigationRowHeight).Padding(0, 8).
						Label("Alva Bot").Disabled(p.busy).OnClick(p.openWorkspaceBotUnified)
				}
				workspaceAction(c, "workspace-automations", "自动化", "calendar", p.pane == "automation-index" || p.pane == "automations").
					Height(workspaceNavigationRowHeight).Padding(0, 8).Label("Automations").Disabled(p.busy || p.api().Automations() == nil).OnClick(p.openWorkspaceAutomations)
				p.buildWorkspaceNavigation(c)
				ui.Row(c).Gap(4).Padding(4, 2).AlignItems(ui.Center).Children(func() {
					p.buildWorkspaceLocalIdentity(c)
					p.buildRuntimeIndicator(c)
					settingsBtn := workspaceIconAction(c, "workspace-preferences", "Open settings", "settings").
						Tooltip("").OnClick(p.openApplicationSettings)
					kit.RichTooltip(c, settingsBtn, kit.RichTooltipProps{Title: "应用设置", Shortcut: "⌘,"})
				})
			})
		})
		p.buildWorkspaceSidebarResize(c, viewport)
	})
}

// The product has no declared human profile source. A local-mode label is a
// product mode, never an inferred OS user, CLI account or design sample name.
func (p *NativePage) buildWorkspaceLocalIdentity(c *ui.Context) {
	t := c.Theme()
	button := kit.ListRow(c, "本地工作台", kit.ListRowProps{
		Key: "workspace-actions", Dense: true,
		Leading: func() {
			ui.Box(c).Label("Local mode avatar").Size(28, 28).Shrink(0).Radius(14).
				Background(workspacePalette(c).selection).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon("circle-user-round")).Size(workspaceIconSize, workspaceIconSize).TextColor(t.Accent)
			})
		},
		Trailing: func() {
			ui.Icon(c, workspaceIcon("chevron-down")).Size(12, 12).TextColor(t.TextMuted).Shrink(0)
		},
	}).Width(0).Grow(1).Padding(0).Label("Workbench actions").Role(ui.RoleAuto).Menu(func(m *ui.Menu) {
		p.buildWorkbenchActions(m)
		if owner := p.resourceWindows; owner != nil {
			owner.share.menu(c, m, p)
		}
	})
	kit.RichTooltip(c, button, kit.RichTooltipProps{Title: "本地工作台", Subtitle: "工作台操作与偏好设置"})
	if button.Pressed() {
		button.Background(t.SurfacePressed)
	} else if button.Hovered() || button.FocusVisible() {
		button.Background(t.SurfaceHover)
	}
}

func (p *NativePage) buildWorkspaceSession(c *ui.Context, session hub.Session) {
	p.buildWorkspaceNavigationSession(c, session, false, "session:"+session.ID, 0)
}

// region is the row's unique place in the list (pinned group, project, recent):
// one session can appear in two regions, and widget keys must not collide.
func (p *NativePage) buildWorkspaceNavigationSession(c *ui.Context, session hub.Session, recent bool, region string, leadingInset float32) {
	symbol := "message-square"
	switch {
	case session.Pinned:
		symbol = "star"
	case recent:
		symbol = ""
	}
	row := workspaceTaskRow{
		key: region, title: session.Title, label: p.sessionLabel(session), symbol: symbol,
		selected: p.selected == session.ID, muted: recent, disabled: p.busy,
		indent: theme.Space2 + leadingInset, attention: p.sessionAttention(session),
		open: func() { p.selectSession(session.ID) },
		menu: func(m *ui.Menu) { p.buildSessionMenu(m, session) }, menuLabel: "Session actions " + session.ID,
	}
	p.buildWorkspaceTaskRow(c, row)
}

type workspaceTaskRow struct {
	key, title, label, symbol, menuLabel string
	selected, muted, disabled            bool
	indent                               float32
	attention                            sessionAttention
	open                                 func()
	menu                                 func(*ui.Menu)
}

func (p *NativePage) buildWorkspaceTaskRow(c *ui.Context, r workspaceTaskRow) {
	t := c.Theme()
	summary := ""
	switch {
	case r.attention.Approval && r.attention.Question:
		summary = "待审批 · 待回答"
	case r.attention.Approval:
		summary = "待审批"
	case r.attention.Question:
		summary = "待回答"
	case r.attention.Waiting:
		summary = "等待中"
	}
	details := summary
	if r.attention.Unread {
		if details == "" {
			details = "未读"
		} else {
			details += " · 未读"
		}
	}
	tip := r.label
	if details != "" {
		tip += "\n" + details
	}
	row := workspaceNavigationRowSurface(c, "row:"+r.key, r.selected, r.disabled).AlignItems(ui.Center)
	row.Children(func() {
		body := ui.ButtonBase(c.Key(r.key)).Label(r.label).Description(details).Tooltip(tip).
			Grow(1).MinWidth(0).Height(workspaceNavigationRowHeight).Padding(0, theme.Space1).Gap(theme.Space1).
			AlignItems(ui.Center).Radius(theme.RadiusCtrl).PaddingStart(r.indent).
			Selected(r.selected).Disabled(r.disabled).Background(ui.Transparent).OnClick(r.open)
		if r.menu != nil {
			body.ContextMenu(r.menu)
		}
		body.Children(func() {
			iconColor, titleColor := t.TextMuted, t.Text
			if r.selected {
				iconColor, titleColor = t.Accent, t.Accent
			} else if r.muted {
				titleColor = t.TextMuted
			}
			if r.symbol != "" {
				ui.Icon(c, workspaceIcon(r.symbol)).Size(workspaceIconSize, workspaceIconSize).TextColor(iconColor).Shrink(0).MarginEnd(theme.Space1)
			}
			ui.Text(c, r.title).TextColor(titleColor).FontSize(workspaceFontBody).LineHeight(1.5).SingleLine().Grow(1).MinWidth(0)
			if r.attention.Unread {
				workspaceUnreadDot(c)
			}
			switch {
			case summary != "":
				color := t.TextMuted
				if r.attention.Approval || r.attention.Question {
					color = t.Warning
				}
				ui.Text(c.Key("attention"), summary).FontSize(workspaceFontCaption).TextColor(color).SingleLine().Shrink(0)
			case r.attention.Running:
				p.workspaceLoadingIcon(c.Key("running"), 12, t.Accent).Label("运行中")
			case r.attention.Failed:
				ui.Icon(c, workspaceIcon("triangle-alert")).Size(12, 12).TextColor(t.Danger).Shrink(0)
			}
		})
		if r.menu != nil && !p.layout.sidebarCollapsed {
			// Reserve the target even when the glyph is hidden so the title
			// and attention indicator stay still on hover and keyboard focus.
			more := workspaceIconAction(c, "session-more:"+r.key, r.menuLabel, "ellipsis").Background(ui.Transparent).Shrink(0).Tooltip("任务操作").Menu(r.menu)
			if !r.selected && !row.Hovered() && !row.FocusWithin() && !more.FocusVisible() && !more.Hovered() {
				more.TextColor(ui.Transparent)
			}
		}
	})
}

func workspaceUnreadDot(c *ui.Context) {
	ui.Box(c.Key("unread")).Label("未读").Size(6, 6).Radius(3).Shrink(0).Background(theme.UI(theme.Of(c).Unread))
}

func (p *NativePage) workspaceTitle() string {
	switch p.pane {
	case "bot", "companions":
		return "Alva Bot"
	case "automation-index":
		return "自动化"
	case "workspace-scope":
		return "选择任务"
	}
	if p.selected == "" {
		return "新任务"
	}
	if p.detail.Session.ID == p.selected && p.detail.Session.Title != "" {
		return p.detail.Session.Title
	}
	for _, session := range p.sessions {
		if session.ID == p.selected {
			return session.Title
		}
	}
	return "会话"
}

func (p *NativePage) workspaceLocation() string {
	path := p.workspace
	if p.selected != "" && p.detail.Session.ID == p.selected {
		path = p.detail.Session.Workspace
	}
	if p.workspacePrivate(path) {
		return "私有工作区"
	}
	return filepath.Base(filepath.Clean(path))
}

// workspacePrivate reports that path is no project folder: empty, or one of
// the application's own private task workspaces.
func (p *NativePage) workspacePrivate(path string) bool {
	return path == "" || p.api().DataDirectory() != "" && filepath.Dir(filepath.Clean(path)) == filepath.Join(p.api().DataDirectory(), "workspaces")
}

// workspaceHasProject reports that the selected task works in a project
// folder the person chose.
func (p *NativePage) workspaceHasProject() bool {
	return p.selected != "" && p.detail.Session.ID == p.selected && !p.workspacePrivate(p.detail.Session.Workspace)
}

func (p *NativePage) buildWorkspaceHeader(c *ui.Context, terminalLeft bool) bool {
	leading := false
	t := c.Theme()
	viewport, _ := c.Size()
	windowX := workspaceWindowInset
	if !p.layout.sidebarCollapsed {
		windowX += p.workspaceSidebarDisplayedWidth(viewport) + workspaceRegionGap
	}
	left := workspaceLeftSafeInset(c, windowX)
	if p.layout.sidebarCollapsed {
		toggle := max(workspaceWindowInset+3*workspaceRegionGap, c.TitleBar().Left+workspaceWindowInset)
		left = max(left, toggle-windowX)
	}
	reserveRight := !p.workspaceResourcesVisible()
	right := float32(workspaceWindowInset)
	if reserveRight {
		right = workspaceRightSafeInset(c)
	}
	if p.pane == "" && (!p.layout.sidebarCollapsed || terminalLeft) {
		left = 0
	}
	workspaceColumnToolbar(c, "workspace-header", "Workspace header", left, right, func() {
		if p.layout.sidebarCollapsed && !terminalLeft {
			ui.Box(c).Size(workspaceIconControlSize, workspaceIconControlSize).Shrink(0) // Reserve room before the title for the shell toggle.
		}
		if p.pane == runtimeStatusPane {
			p.buildRuntimeHeader(c)
			return
		}
		if p.pane == "workspace-scope" {
			navigationIconAction(c, "scope-cancel", "Cancel scope selection", "chevron-left").Tooltip("返回").Disabled(p.busy).OnClick(p.cancelWorkspaceScopeSelection)
		}
		p.buildSessionPaneBack(c)
		worktree := p.workspaces.scope.RepositoryID != "" && p.pane == ""
		if worktree {
			row := ui.Row(c.Key("worktree-tabs")).Grow(1).Basis(0).MinWidth(0).Gap(4).AlignItems(ui.Center)
			width := tabStripWidth(c, row)
			row.Children(func() {
				leading = p.buildWorkspaceConversationTabs(c)
				if g := p.currentGroup(); g != nil && len(g.tabs) > 0 && g.active == nil {
					// Keep one conversation, history and the launcher visible.
					available := max(workspaceIconControlSize, width-conversationTabWidth-2*workspaceIconControlSize-3*4)
					p.managedTabs(c, g, false, available)
					p.quickButton(c, true)
				} else {
					p.quickButton(c, false)
				}
			})
		} else if p.pane == "" && p.hasQuickGUI() {
			leading = p.quickGUITabs(c)
		} else {
			titleRow := ui.Row(c.Key("workspace-title")).MinWidth(0).Gap(8).AlignItems(ui.Center)
			if p.pane == "" {
				leading = true
				tabStyle(c, tabStrip(c, titleRow.Label("Workspace ear")), t.Surface, 10).MaxWidth(250).Shrink(1)
			} else {
				titleRow.Grow(1)
			}
			titleRow.Transition(ui.ElementTransition{Duration: workspacePaneMotionDuration, Position: true}).Children(func() {
				title := p.workspaceTitle()
				location := p.workspaceLocation()
				if p.selected != "" {
					titleIcon := "message-square"
					if p.pane == "bot" {
						titleIcon = "bot"
					}
					ui.Icon(c, workspaceIcon(titleIcon)).Size(workspaceIconSize, workspaceIconSize).TextColor(t.Accent).Shrink(0)
					titleEl := ui.Text(c, title).Label("Workspace title " + title).FontSize(workspaceFontBody).FontWeight(500).
						LineHeight(1.5).SingleLine().MinWidth(0).Shrink(1).TextColor(t.Text)
					kit.RichTooltip(c, titleEl, kit.RichTooltipProps{Title: title, Meta: []kit.TooltipMeta{{Label: "目录", Value: location}}})
					if p.pane == "" {
						if session, ok := p.activeSessionRecord(); ok {
							titleEl.ContextMenu(func(m *ui.Menu) { p.buildSessionMenu(m, session) })
						}
						navigationIconAction(c, "close-gui", "Close GUI tab", "x").Tooltip("关闭会话标签").Disabled(p.busy).OnClick(func() { p.startWorkspaceTaskInProject(p.terminalScope()) })
					}
					return
				}
				ui.Text(c, title).Label("Workspace title " + title).Tooltip(location).FontSize(workspaceFontBody).FontWeight(500).
					LineHeight(1.5).SingleLine().MinWidth(0).Shrink(1).TextColor(t.Text)
			})

		}
		if p.pane == "" && !worktree {
			if g := p.currentGroup(); g != nil && len(g.tabs) > 0 && g.active == nil {
				p.managedTabs(c, g, false, 0)
				p.quickButton(c, true)
			} else {
				p.quickButton(c, false)
			}
			ui.Spacer(c)
		}
		if p.workspaceComposerIsDemo() {
			ui.Text(c, "演示模式").FontSize(workspaceFontCaption).TextColor(navigationSecondary(c)).SingleLine().Shrink(0)
		}
		if p.pane != "" {
			p.conversationActionsButton(c)
		}
		if reserveRight {
			ui.Box(c).Size(workspaceIconControlSize, workspaceIconControlSize).Shrink(0)
		}
	})
	return left == 0 && leading
}

// Pane controls live in the unanimated shell. Only the left control changes
// position, from the navigation's trailing corner to the native controls' right.
func (p *NativePage) buildWorkspacePaneControls(c *ui.Context) {
	viewport, _ := c.Size()
	left := workspaceWindowInset + p.workspaceSidebarDisplayedWidth(viewport) - workspaceWindowInset - workspaceIconControlSize
	label, hint := "Collapse session navigation", "收起导航"
	if p.layout.sidebarCollapsed {
		left = max(workspaceWindowInset+3*workspaceRegionGap, c.TitleBar().Left+workspaceWindowInset)
		label, hint = "Expand session navigation", "展开导航"
	}
	navigationIconAction(c, "workspace-toggle-sidebar", label, "panel-left").
		Absolute().Left(left).Top(workspaceTopInset(c) + (workspaceHeaderHeight-workspaceIconControlSize)/2).
		Transition(ui.ElementTransition{Duration: workspacePaneMotionDuration, Position: true}).
		Tooltip(hint).OnClick(p.toggleWorkspaceSidebar)
	if p.pane == runtimeStatusPane {
		return // 运行状态 replaces the main area and offers no resource pane.
	}
	p.buildWorkspaceResourceToggle(c, workspaceTopInset(c), workspaceWindowInset)
}

// A single shell-owned control keeps the same hit target while panes animate.
// The resource-only test harness supplies its own insets without a window shell.
func (p *NativePage) buildWorkspaceResourceToggle(c *ui.Context, top, inset float32) {
	label, hint, action := "Open resource workspace", "展开资料栏", p.openWorkspacePanel
	if p.workspaceResourcesVisible() {
		label, hint, action = "Collapse resource workspace", "收起资料栏", p.collapseWorkspaceResources
	}
	right := workspaceRightSafeInset(c)
	workspaceIconAction(c, "workspace-resources", label, "panel-right").
		Absolute().Right(inset + right).Top(top + (workspaceHeaderHeight-workspaceIconControlSize)/2).
		Tooltip(hint).OnClick(action)
}

func (p *NativePage) openWorkspacePanel() {
	p.resources.suppressed = false
	if p.selected == "" || p.api().WorkspaceViews() == nil {
		p.resources.emptyOpen = true
		return
	}
	p.openWorkspaceResources()
}

func (p *NativePage) workspaceComposerIsDemo() bool {
	target := p.workspaceComposerTarget()
	if !p.api().Demo() || target.EngineID != "alva" {
		return false
	}
	for _, registered := range p.api().Targets() {
		if hub.RouteKey(target) == hub.RouteKey(registered) {
			return true
		}
	}
	return false
}

func (p *NativePage) buildWorkbenchActions(m *ui.Menu) {
	if label := p.modelTerminalLabel(); localTerminalSupported && label != "" && m.Item(label).Shortcut(ui.Ctrl|ui.Shift, ui.KeyBackquote).Disabled(p.modelTerminalBusy()).Chosen() {
		p.openModelTerminal()
	}
	if localTerminalSupported && m.Item("本机终端").Shortcut(ui.Ctrl, ui.KeyBackquote).Chosen() {
		p.openLocalTerminal()
	}
	if m.Item("连接 herdr…").Chosen() {
		p.openTerminalWorkspace()
	}
	m.Separator()
	if m.Item("新窗口").Disabled(p.openWindow == nil).Chosen() {
		if err := p.openWindow(p.selected); err != nil {
			p.problem = err.Error()
		}
	}
	if m.Item("开发者").Chosen() {
		p.openDeveloper()
	}
}

func (p *NativePage) buildWorkspaceFolderMenu(m *ui.Menu) {
	if m.Item("选择项目文件夹").Disabled(p.busy || p.window == nil || p.workspaces.scope.RepositoryID != "").Chosen() {
		p.chooseWorkspace()
	}
	if m.Item("使用私有工作区").Disabled(p.busy || p.workspace == "" || p.workspaces.scope.RepositoryID != "").Chosen() {
		p.workspace = ""
	}
}

func (p *NativePage) buildWorkspaceConversationActions(m *ui.Menu) {
	// MyGo rebuilds menus for the chosen item. A reload of the same widget
	// must match the conversation selection that opened it.
	key := fmt.Sprintf("%s\x00%d\x00", p.selected, p.generation)
	for _, action := range []struct {
		id, label string
		disabled  bool
		open      func()
	}{
		{"chat", "对话", false, p.showConversation},
		{"waits", "等待中的任务", p.paneBusy, p.openWaits},
		{"trace", "执行过程", false, p.showTrace},
		{"routing", "路由与故障切换", p.paneBusy, func() { p.setPane("routing") }},
		{"handoffs", "交接记录", p.paneBusy, func() { p.openHandoffs("") }},
		{"media", "媒体资料", p.paneBusy, p.openMedia},
	} {
		if m.Item(action.label).ID(key + action.id).Disabled(action.disabled).Chosen() {
			action.open()
		}
	}
	_, worker := p.selectedWorker()
	if p.api().Teams() != nil && !worker && m.Item("协作").ID(key+"team").Disabled(p.paneBusy).Chosen() {
		p.openTeam()
	}
	if p.api().Automations() != nil && m.Item("自动化").ID(key+"automations").Disabled(p.paneBusy).Chosen() {
		p.openAutomations()
	}
	m.Separator()
	if !p.workspacePickerBlocked() && m.Item("交接给智能体").ID(key+"handoff").Chosen() {
		p.openGUIHandoff()
	}
	if m.Item("最新消息").ID(key + "latest").Disabled(p.busy || p.polling).Chosen() {
		p.loadTail()
	}
}

func (p *NativePage) buildWorkspaceWelcome(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Label("New task welcome").Grow(1).FillWidth().MinHeight(0).Padding(16, 24, 48, 24).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Column(c).FillWidth().MaxWidth(640).Gap(10).Children(func() {
			ui.Row(c).Label("Welcome heading").FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "今天，想完成什么？").Role(ui.RoleHeading).Level(1).Grow(1).MinWidth(0).PaddingStart(2).
					FontSize(workspaceFontHeading).FontWeight(600).LineHeight(1.35).TextColor(t.Text)
				folderBorder := t.Border.Alpha(.6)
				if p.workspace != "" {
					folderBtn := ui.ButtonBase(c.Key("welcome-folder")).Label("Active project folder").
						Tooltip("当前工作目录："+p.workspace+"\n点击切换或清除").
						Height(24).Padding(0, 10).Gap(5).Radius(theme.RadiusPill).
						Background(workspacePalette(c).subtle).AlignItems(ui.Center).Disabled(p.busy).
						DrawOver(func(painter *ui.Painter, r ui.Rect) {
							painter.Stroke(r, folderBorder, theme.RadiusPill, 1)
						}).Menu(p.buildWorkspaceFolderMenu)
					if folderBtn.Hovered() || folderBtn.FocusVisible() {
						folderBtn.Background(workspacePalette(c).hover)
					}
					folderBtn.Children(func() {
						ui.Icon(c, workspaceIcon("folder")).Size(12, 12).TextColor(t.TextMuted).Shrink(0)
						ui.Text(c, filepath.Base(p.workspace)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().MaxWidth(180)
						ui.Icon(c, workspaceIcon("chevron-down")).Size(11, 11).TextColor(t.TextMuted).Shrink(0)
					})
				} else if p.window != nil {
					folderBtn := ui.ButtonBase(c.Key("welcome-pick-folder")).Label("Choose project folder").
						Tooltip("为新任务选择一个本地项目目录").
						Height(24).Padding(0, 10).Gap(5).Radius(theme.RadiusPill).
						Background(workspacePalette(c).subtle).AlignItems(ui.Center).Disabled(p.busy).
						DrawOver(func(painter *ui.Painter, r ui.Rect) {
							painter.Stroke(r, folderBorder, theme.RadiusPill, 1)
						}).OnClick(p.chooseWorkspace)
					if folderBtn.Hovered() || folderBtn.FocusVisible() {
						folderBtn.Background(workspacePalette(c).hover)
					}
					folderBtn.Children(func() {
						ui.Icon(c, workspaceIcon("folder")).Size(12, 12).TextColor(t.TextMuted).Shrink(0)
						ui.Text(c, "选择目录").FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
					})
				}
			})
			if p.problem != "" {
				ui.Text(c, p.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.Danger)
			}
			p.buildWorkspaceComposer(c)
		})
	})
}

func workspaceBrandMark(c *ui.Context, label string, size, fontSize float32) ui.Element {
	_ = fontSize
	palette := theme.Of(c)
	glyph := size * 0.75
	return ui.Box(c).Label(label).Size(size, size).Shrink(0).Radius(theme.RadiusCtrl).Background(theme.UI(palette.Brand)).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Icon(c, workspaceIcon("brand:alva")).Size(glyph, glyph).TextColor(theme.UI(palette.OnBrand))
	})
}

func (p *NativePage) conversationActionsButton(c *ui.Context) {
	if p.selected != "" && !p.subagentViewing() && p.pane != "workspace-scope" && p.pane != "companions" && p.pane != "automation-index" && p.pane != "bot" {
		t := c.Theme()
		compact := p.pane == ""
		var button ui.Element
		if compact {
			button = ui.ButtonBase(c.Key("conversation-actions:"+p.selected)).Label("Current conversation actions").
				Tooltip("会话操作").Size(24, 24).Shrink(0).Padding(0).Radius(6).
				AlignItems(ui.Center).Justify(ui.Center).TextColor(t.TextMuted).
				Bind(&p.layout.sessionPaneOpener).Menu(p.buildWorkspaceConversationActions)
			if button.Pressed() {
				button.Background(t.SurfacePressed).TextColor(t.Text)
			} else if button.Hovered() || button.FocusVisible() {
				button.Background(t.SurfaceHover).TextColor(t.Text)
			}
			button.Children(func() {
				ui.Icon(c, workspaceIcon("ellipsis")).Size(14, 14)
			})
		} else {
			button = workspaceIconAction(c, "conversation-actions:"+p.selected, "Current conversation actions", "ellipsis").
				Bind(&p.layout.sessionPaneOpener).Tooltip("会话操作").Shrink(0).Menu(p.buildWorkspaceConversationActions)
		}
		p.attachGUIHandoffPicker(c, button)
	}
}
