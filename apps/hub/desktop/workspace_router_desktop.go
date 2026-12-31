//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/sdk/agent/memory"
	"github.com/egoist/mygo/ui"
)

type workspaceRouteScope uint8

const (
	routeScopeConversation workspaceRouteScope = iota
	routeScopeWorkspace
	routeScopeSession
	routeScopeSettings
)

// workspaceRoute identifies one navigable destination in the Hub window.
type workspaceRoute struct {
	Pane      string
	SessionID string
	ModeID    string // two empty homes are distinct history entries
	MiniappID string
}

type workspaceRouteInfo struct {
	Title           string
	Icon            string
	Scope           workspaceRouteScope
	BackText        string
	BackLabel       string
	BackIconOnly    bool
	ShowConvActions bool
}

type workspaceRouter struct {
	history    kit.NavStack[workspaceRoute]
	navigating bool
}

// workspaceRouteMeta is the single source of truth for every Hub desktop pane's
// header identity, return button semantics, and chrome contract.
func workspaceRouteMeta(pane string) workspaceRouteInfo {
	if workspaceSettingsPane(pane) {
		return workspaceRouteInfo{
			Title:     "设置",
			Icon:      "settings",
			Scope:     routeScopeSettings,
			BackText:  "返回工作台",
			BackLabel: "Back to workspace",
		}
	}
	switch pane {
	case "":
		return workspaceRouteInfo{
			Scope: routeScopeConversation,
		}
	case "board":
		return workspaceRouteInfo{
			Title:     "工作区板",
			Icon:      "panels-top-left",
			Scope:     routeScopeWorkspace,
			BackText:  "返回工作台",
			BackLabel: "Back to workspace",
		}
	case "bot":
		return workspaceRouteInfo{
			Title:     "Alva Bot",
			Icon:      "bot",
			Scope:     routeScopeWorkspace,
			BackText:  "返回工作台",
			BackLabel: "Back to workspace",
		}
	case "companions":
		return workspaceRouteInfo{
			Title:     "团队协作",
			Icon:      "users-round",
			Scope:     routeScopeWorkspace,
			BackText:  "返回工作台",
			BackLabel: "Back to workspace",
		}
	case "automation-index":
		return workspaceRouteInfo{
			Title:     "自动化",
			Icon:      "calendar",
			Scope:     routeScopeWorkspace,
			BackText:  "返回工作台",
			BackLabel: "Back to workspace",
		}
	case runtimeStatusPane:
		return workspaceRouteInfo{
			Title:     "运行状态",
			Icon:      "cpu",
			Scope:     routeScopeWorkspace,
			BackText:  "返回工作台",
			BackLabel: "返回工作台",
		}
	case miniappStagePane:
		return workspaceRouteInfo{
			Title:     "应用",
			Icon:      "puzzle",
			Scope:     routeScopeWorkspace,
			BackText:  "返回工作台",
			BackLabel: "Back to workspace",
		}
	case "workspace-scope":
		return workspaceRouteInfo{
			Title:        "选择任务",
			Icon:         "search",
			Scope:        routeScopeWorkspace,
			BackText:     "返回",
			BackLabel:    "Cancel scope selection",
			BackIconOnly: true,
		}
	case "waits":
		return workspaceRouteInfo{
			Title:           "等待处理",
			Icon:            "clock",
			Scope:           routeScopeSession,
			BackText:        "返回对话",
			BackLabel:       "返回对话",
			ShowConvActions: true,
		}
	case "inspector":
		return workspaceRouteInfo{
			Title:           "诊断记录",
			Icon:            "terminal",
			Scope:           routeScopeSession,
			BackText:        "返回对话",
			BackLabel:       "返回对话",
			ShowConvActions: true,
		}
	case "routing":
		return workspaceRouteInfo{
			Title:           "执行路由",
			Icon:            "git-branch",
			Scope:           routeScopeSession,
			BackText:        "返回对话",
			BackLabel:       "返回对话",
			ShowConvActions: true,
		}
	case "media":
		return workspaceRouteInfo{
			Title:           "媒体资料",
			Icon:            "paperclip",
			Scope:           routeScopeSession,
			BackText:        "返回对话",
			BackLabel:       "返回对话",
			ShowConvActions: true,
		}
	case "team":
		return workspaceRouteInfo{
			Title:           "协作",
			Icon:            "users-round",
			Scope:           routeScopeSession,
			BackText:        "返回对话",
			BackLabel:       "返回对话",
			ShowConvActions: true,
		}
	case "automations":
		return workspaceRouteInfo{
			Title:           "定时任务",
			Icon:            "calendar",
			Scope:           routeScopeSession,
			BackText:        "返回对话",
			BackLabel:       "返回对话",
			ShowConvActions: true,
		}
	default:
		return workspaceRouteInfo{
			Title:     pane,
			Scope:     routeScopeWorkspace,
			BackText:  "返回工作台",
			BackLabel: "Back to workspace",
		}
	}
}

// workspaceSettingsSubpageTitle returns the leaf title for Settings sub-pages
// under 插件与工具 so Settings renders a uniform breadcrumb trail.
func workspaceSettingsSubpageTitle(pane string) string {
	switch pane {
	case "settings":
		return "MCP 服务"
	case "plugins":
		return "AEP 扩展"
	case "tools":
		return "内置工具"
	case "commands":
		return "斜杠命令"
	case "media-settings":
		return "媒体工具"
	case "browser-settings":
		return "网页阅读"
	case "ui-plugins":
		return "界面插件"
	case "addon-rtk":
		return "RTK 终端降噪"
	case "addon-cua":
		return "Cua 桌面操控"
	case "addon-translate":
		return "自动互译与润色"
	default:
		return ""
	}
}

func (p *NativePage) currentRoute() workspaceRoute {
	route := workspaceRoute{Pane: p.pane, SessionID: p.selected}
	if p.pane == "" {
		route.ModeID = p.modes.chatID
	}
	if p.pane == miniappStagePane {
		route.MiniappID = p.miniapp.activePluginID
	}
	return route
}

func (p *NativePage) recordRouteTransition(prev, next workspaceRoute) {
	if p.router.navigating {
		return
	}
	if cur, ok := p.router.history.Current(); !ok || cur != prev {
		p.router.history.Push(prev)
	}
	if prev == next {
		return
	}
	// Peer Settings category switches replace in place so one click always exits Settings.
	if workspaceSettingsPane(prev.Pane) && workspaceSettingsPane(next.Pane) {
		p.router.history.Replace(next)
		return
	}
	p.router.history.Push(next)
}

// popInnerSubview closes one level of nested drill-down, inline confirmation,
// or transient drawer inside the current pane without leaving the outer route.
func (p *NativePage) popInnerSubview() bool {
	if p.isWorkspaceSettings() && p.settingsFind.open {
		p.settingsFind.close()
		return true
	}
	if p.pane == "settings-scope" {
		if p.busy {
			return true
		}
		p.cancelWorkspaceScopeSelection()
		return true
	}
	if p.modes.memoryOpen {
		p.modes.memoryOpen = false
		return true
	}
	if p.pane == "" && p.subagentViewing() {
		p.leaveSubagent()
		return true
	}
	if p.pane == "inspector" && len(p.inspectFrames) > 0 {
		if !p.paneBusy {
			p.parentInspector()
		}
		return true
	}
	if p.pane == "companions" {
		v := &p.companions
		if v.busy || v.knowledge.busy {
			return true
		}
		if v.deleteConfirm {
			v.deleteConfirm = false
			return true
		}
		if v.terminationRound != "" {
			v.terminationRound = ""
			return true
		}
		if v.kind == "triggers" {
			s := p.botTriggerState()
			if s.busy {
				return true
			}
			if s.deleteID != "" {
				s.deleteID, s.deleteRevision = "", 0
				return true
			}
			if s.adding {
				s.adding = false
				s.problem = ""
				return true
			}
		}
		if v.experience.open {
			if v.experience.busy {
				return true
			}
			if v.experience.deleteID != "" {
				v.experience.deleteID = ""
				return true
			}
			if v.experience.adding {
				v.experience.adding = false
				v.experience.problem = ""
				return true
			}
			// Shared specs ("公共规范") is a top-level roster view, not a nested subview.
			if v.experience.scope != hub.CompanionScopeShared {
				v.experience.open = false
				return true
			}
		}
		if v.knowledge.open {
			if v.knowledge.deleteConfirmID != "" {
				v.knowledge.deleteConfirmID = ""
				return true
			}
			if v.knowledge.formMode != "" {
				v.knowledge.formMode = ""
				v.knowledge.problem = ""
				return true
			}
			p.closeWorkspaceCompanionKnowledge()
			return true
		}
		if v.memberHistory != "" {
			v.memberHistory = ""
			return true
		}
		if v.editor == "group" {
			p.cancelWorkspaceCompanionGroup()
			return true
		}
		if v.editor == "profile" {
			p.cancelWorkspaceCompanionProfile()
			return true
		}
	}
	if p.pane == "automations" {
		if p.paneBusy {
			return true
		}
		if p.automation.DeleteID != "" {
			p.automation.DeleteID, p.automation.DeleteRevision = "", 0
			return true
		}
		if p.automation.EditID != "" || (p.automation.creating && len(p.automation.Entries) > 0) {
			p.automation.EditID = ""
			p.automation.creating = false
			return true
		}
	}
	if p.pane == "team" {
		if p.paneBusy {
			return true
		}
		if p.worktreeConfirm != "" {
			p.worktreeConfirm = ""
			return true
		}
		if p.teamAdding && len(p.team.Workers) > 0 {
			p.teamAdding = false
			return true
		}
	}
	if p.pane == "waits" && p.wait.AbandonReview {
		if !p.paneBusy {
			p.wait.AbandonReview = false
		}
		return true
	}
	if p.pane == "connections" && p.connections.deleteReview {
		if !p.connections.connectionWriteBlocked() {
			p.connections.deleteReview = false
		}
		return true
	}
	if p.pane == "ui-plugins" && (p.uiPluginSettings.inspectReceipt != nil || p.uiPluginSettings.packagePathOpen) {
		if !p.uiPluginSettings.packagesBusy {
			if p.uiPluginSettings.inspectReceipt != nil {
				p.uiPluginSettings.inspectReceipt = nil
			} else {
				p.uiPluginSettings.packagePathOpen = false
			}
		}
		return true
	}
	if p.pane == "memory-settings" && p.projectMemory != nil && (p.projectMemory.confirm || p.projectMemory.current.Path != "") {
		if !p.projectMemory.loading {
			if p.projectMemory.confirm {
				p.projectMemory.confirm = false
			} else {
				p.projectMemory.current, p.projectMemory.problem = memory.File{}, ""
			}
		}
		return true
	}
	return false
}

// navigateBackRoute executes an explicit route-level back navigation (top-left
// < 返回工作台 / < 返回对话, conversation ← button, ⌘[, or hardware Back).
// Unlike Escape, it is never hijacked by transient drawers or search bars.
func (p *NativePage) navigateBackRoute(c *ui.Context) {
	if p.busy || p.hasBlockingOverlayForEscape() {
		return
	}
	if p.isWorkspaceSettings() {
		p.leaveSettingsRoute()
		return
	}
	if p.pane == "workspace-scope" {
		p.cancelWorkspaceScopeSelection()
		return
	}
	if p.pane == "automations" && p.automation.fromScope {
		p.navigateBackFromScopedAutomations(c)
		return
	}
	fromPane := p.pane
	if fromPane == "board" {
		p.ensureModes().kanbanOpen = false
	}
	if fromPane == runtimeStatusPane {
		p.runtimeStatus.confirm = false
	}
	if cur, ok := p.router.history.Current(); ok && cur == p.currentRoute() && p.router.history.CanBack() {
		if target, popped := p.router.history.Back(); popped {
			p.applyRoutedTarget(target, fromPane, c)
			return
		}
	}
	if fromPane != "" {
		p.applyRoutedTarget(workspaceRoute{Pane: "", SessionID: p.selected}, fromPane, c)
	}
}

func (p *NativePage) navigateBackFromScopedAutomations(c *ui.Context) {
	fromPane := p.pane
	if cur, ok := p.router.history.Current(); ok && cur == p.currentRoute() && p.router.history.CanBack() {
		if prev, hasPrev := p.router.history.Previous(); hasPrev && prev.Pane == "workspace-scope" {
			if target, popped := p.router.history.Back(); popped {
				p.applyRoutedTarget(target, fromPane, c)
				return
			}
		}
	}
	prevNav := p.router.navigating
	p.router.navigating = true
	p.setPane("workspace-scope")
	p.router.history.Replace(p.currentRoute())
	p.router.navigating = prevNav
	if c != nil {
		p.layout.sessionPaneOpener.Focus(c)
	}
}

func (p *NativePage) navigateForward(c *ui.Context) {
	if p.busy || p.hasBlockingOverlayForEscape() || !p.router.history.CanForward() {
		return
	}
	fromPane := p.pane
	if target, ok := p.router.history.Forward(); ok {
		p.applyRoutedTarget(target, fromPane, c)
	}
}

func (p *NativePage) leaveSettingsRoute() {
	if !p.isWorkspaceSettings() {
		return
	}
	if p.pane == "settings-scope" && p.settingsScope.cancel != nil {
		p.settingsScope.cancel()
		p.settingsScope.selected, p.settingsScope.selectedGeneration = "", 0
	}
	p.router.navigating = true
	if cur, ok := p.router.history.Current(); ok && cur.Pane == p.pane && p.router.history.CanBack() {
		_, _ = p.router.history.Back()
	}
	p.setPane("")
	// Keep the router aligned with the actual restored pane (e.g. media/inspector/board).
	if cur, ok := p.router.history.Current(); !ok || cur != p.currentRoute() {
		p.router.history.Replace(p.currentRoute())
	}
	p.router.navigating = false
}

func (p *NativePage) applyRoutedTarget(target workspaceRoute, fromPane string, c *ui.Context) {
	prevNav := p.router.navigating
	p.router.navigating = true
	defer func() { p.router.navigating = prevNav }()

	if target.Pane == "companions" {
		p.openWorkspaceBotUnified()
		p.router.history.Replace(p.currentRoute())
		return
	}
	if target.Pane == "" && target.ModeID != "" && target.ModeID != p.activeMode().ID {
		p.switchWorkspaceMode(target.ModeID)
		if target.ModeID != p.activeMode().ID {
			return
		}
	}
	if target.SessionID != p.selected {
		if target.SessionID == "" {
			p.startWorkspaceTask()
		} else {
			p.selectSession(target.SessionID)
		}
	}
	switch target.Pane {
	case "":
		p.setPane("")
	case "board":
		p.setPane("board")
		p.ensureModes().kanbanOpen = true
	case "automation-index":
		p.openWorkspaceAutomations()
	case runtimeStatusPane:
		p.openRuntimeStatus()
	case miniappStagePane:
		if target.MiniappID != "" {
			p.openMiniapp(target.MiniappID)
		} else {
			p.setPane("")
		}
	case "bot":
		p.openWorkspaceBot()
	case "media":
		if p.selected != "" {
			p.openMedia()
		} else {
			p.setPane("")
		}
	case "waits":
		if p.selected != "" {
			p.openWaits()
		} else {
			p.setPane("")
		}
	case "inspector":
		if p.selected != "" {
			p.openInspector()
		} else {
			p.setPane("")
		}
	case "team":
		if p.selected != "" {
			p.openTeam()
		} else {
			p.setPane("")
		}
	case "automations":
		if p.selected != "" {
			p.openAutomations()
		} else {
			p.setPane("")
		}
	default:
		p.setPane(target.Pane)
	}
	if c != nil && workspaceRouteMeta(fromPane).Scope == routeScopeSession {
		p.layout.sessionPaneOpener.Focus(c)
	}
}

func (p *NativePage) hasBlockingOverlayForEscape() bool {
	if p.handoffs != nil && p.handoffs.open {
		return true
	}
	if p.search.open || p.goal.open {
		return true
	}
	if p.sessionOps.renameOpen || p.sessionOps.deleteOpen {
		return true
	}
	if p.endTeamReview != "" {
		return true
	}
	if p.pane == "inspector" && p.inspectURI != "" {
		return true
	}
	if p.workspaces.importOpen || p.turnChanges.open || p.features.confirm {
		return true
	}
	if p.connections.defaultModel.open || p.connections.local.confirm != "" {
		return true
	}
	if p.draftPreviews.open != nil {
		return true
	}
	if p.composerPictures.entries[p.composerPictures.open] != nil {
		return true
	}
	if g := p.currentGroup(); g != nil && g.confirm != nil && g.confirm == g.active {
		return true
	}
	if p.runtimeStatus.confirm {
		return true
	}
	if p.isWorkspaceSettings() {
		subEditorOpen := p.settingsForm.editor != nil && (p.pane == "settings" || p.pane == "commands" || p.pane == "plugins")
		if p.connections.mode != "" || p.connections.modelDialog.open || subEditorOpen || p.settingsForm.confirm != nil || p.rules.form.open {
			return true
		}
	}
	return false
}

func (p *NativePage) handleWorkspaceEscape(c *ui.Context) {
	if p.hasBlockingOverlayForEscape() {
		return
	}
	if p.popInnerSubview() {
		return
	}
	if p.pane != "" {
		p.navigateBackRoute(c)
	}
}

// bindWorkspaceNavigationShortcuts registers uniform Esc, ⌘[, ⌘], and hardware
// Back/Forward (mouse side buttons / macOS two-finger swipe) navigation.
func (p *NativePage) bindWorkspaceNavigationShortcuts(c *ui.Context) {
	c.OnWindowShortcut(0, ui.KeyEscape, func() { p.handleWorkspaceEscape(c) })
	c.OnWindowShortcut(ui.Cmd, ui.KeyBracketLeft, func() { p.navigateBackRoute(c) })
	c.OnWindowShortcut(ui.Cmd, ui.KeyBracketRight, func() { p.navigateForward(c) })
	c.OnWindowShortcut(0, ui.KeyBack, func() { p.navigateBackRoute(c) })
	c.OnWindowShortcut(0, ui.KeyForward, func() { p.navigateForward(c) })
}

func (p *NativePage) routeBackTooltip() string {
	shortcut := " (Esc / ⌘[)"
	if p.pane == "" {
		shortcut = " (⌘[)"
	}
	if prev, ok := p.router.history.Previous(); ok && prev.Pane != "" {
		if title := workspaceRouteMeta(prev.Pane).Title; title != "" {
			return "返回 " + title + shortcut
		}
	}
	return "返回" + shortcut
}

func (p *NativePage) routeForwardTooltip() string {
	if next, ok := p.router.history.Next(); ok && next.Pane != "" {
		if title := workspaceRouteMeta(next.Pane).Title; title != "" {
			return "前进到 " + title + " (⌘])"
		}
	}
	return "前进 (⌘])"
}

// buildWorkspacePaneHeaderNav renders the single consistent top-left Back +
// Route Title bar used by every non-conversation workspace and session pane.
func (p *NativePage) buildWorkspacePaneHeaderNav(c *ui.Context) {
	meta := workspaceRouteMeta(p.pane)
	backText := meta.BackText
	backLabel := meta.BackLabel
	backKey := "route-back"
	switch p.pane {
	case runtimeStatusPane:
		backKey = "runtime-back"
	case "workspace-scope":
		backKey = "scope-cancel"
	case "automations":
		backKey = "session-pane-back"
		if p.automation.fromScope {
			backText, backLabel = "返回任务选择", "返回任务选择"
		}
	case "waits", "inspector", "routing", "media", "team":
		backKey = "session-pane-back"
	}
	kit.NavBackButton(c, kit.NavBackProps{
		Key:      backKey,
		Text:     backText,
		Label:    backLabel,
		Tooltip:  p.routeBackTooltip(),
		IconOnly: meta.BackIconOnly,
		Disabled: p.busy && p.pane == "workspace-scope",
		OnClick:  func() { p.navigateBackRoute(c) },
	})
	if meta.Title != "" && p.pane != runtimeStatusPane {
		t := c.Theme()
		ui.Box(c.Key("route-sep")).Size(1, 14).Background(t.Border.Alpha(0.7)).Margin(0, 4).Shrink(0)
		ui.Row(c.Key("route-title")).Gap(6).AlignItems(ui.Center).MinWidth(0).Grow(1).Children(func() {
			if meta.Icon != "" {
				ui.Icon(c, workspaceIcon(meta.Icon)).Size(workspaceIconSmall, workspaceIconSmall).TextColor(t.Accent).Shrink(0)
			}
			ui.Text(c, meta.Title).Label("Route title " + meta.Title).FontSize(workspaceFontBody).FontWeight(500).
				TextColor(t.Text).SingleLine().MinWidth(0).Shrink(1)
			if meta.Scope == routeScopeSession && p.selected != "" {
				if sessTitle := p.workspaceTitle(); sessTitle != "" {
					ui.Text(c, "· "+sessTitle).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().MinWidth(0).Shrink(1)
				}
			}
		})
	}
	if p.pane == runtimeStatusPane {
		ui.Spacer(c)
	}
}

// buildWorkspaceHistoryControls renders compact ← / → browser-style history
// buttons on the conversation header once the user has navigation history.
func (p *NativePage) buildWorkspaceHistoryControls(c *ui.Context) {
	if !p.router.history.CanBack() && !p.router.history.CanForward() {
		return
	}
	kit.NavHistoryButtons(c, kit.NavHistoryProps{
		Key:        "workspace-nav-history",
		CanBack:    p.router.history.CanBack(),
		CanForward: p.router.history.CanForward(),
		BackTip:    p.routeBackTooltip(),
		ForwardTip: p.routeForwardTooltip(),
		OnBack:     func() { p.navigateBackRoute(c) },
		OnForward:  func() { p.navigateForward(c) },
	})
}
