//go:build desktop

package hubdesktop

import (
	"fmt"
	"path/filepath"
	"time"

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

// softNativeTileColor concentrates semantic category color inside compact
// 20x20 rounded-square icon badges (white linear glyph, flat, zero shadow)
// for top-level navigation landmarks and Settings categories.
func softNativeTileColor(key string, selected bool) (ui.Color, bool) {
	switch key {
	case "workspace-bot", "team-bot-home", "settings-models":
		return ui.RGB(0x00, 0x7A, 0xFF), true // Soft Native Blue
	case "workspace-automations", "watch-automations-home", "settings-plugins":
		return ui.RGB(0xF5, 0x9E, 0x0B), true // Warm Amber
	case "assistant-memory", "settings-rules":
		return ui.RGB(0x8B, 0x5C, 0xF6), true // Soft Violet
	case "watch-caffeinate":
		if selected {
			return ui.RGB(0x10, 0xB9, 0x81), true // Active Emerald
		}
		return ui.RGB(0x64, 0x74, 0x8B), true // Calm Slate
	case "watch-remote", "settings-remote":
		return ui.RGB(0x0E, 0xA5, 0xE9), true // Sky Blue
	case "settings-general":
		return ui.RGB(0x64, 0x74, 0x8B), true // Cool Slate
	case "settings-security":
		return ui.RGB(0x10, 0xB9, 0x81), true // Emerald
	case "settings-data":
		return ui.RGB(0x0D, 0x94, 0x88), true // Teal
	case "settings-gateway":
		return ui.RGB(0x06, 0xB6, 0xD4), true // Cyan
	case "settings-developer":
		return ui.RGB(0x63, 0x66, 0xF1), true // Indigo
	}
	if len(key) > 9 && key[:9] == "team-grp-" {
		return ui.RGB(0x0D, 0x94, 0x88), true
	}
	if len(key) > 9 && key[:9] == "team-bot-" {
		return ui.RGB(0x63, 0x66, 0xF1), true
	}
	return ui.Color{}, false
}

func workspaceAction(c *ui.Context, key, label, icon string, selected bool) ui.Element {
	t := c.Theme()
	button := ui.ButtonBase(c.Key(key)).Label(label).FillWidth().MinWidth(0).
		Padding(4, 8).Gap(8).AlignItems(ui.Center).Radius(8).TextColor(t.Text).Selected(selected)
	switch {
	case selected:
		button.Background(workspacePalette(c).selection)
	case button.Pressed():
		button.Background(workspacePressFill(c))
	case button.Hovered() || button.FocusVisible():
		button.Background(workspacePalette(c).hover)
	}
	button.Children(func() {
		iconColor, labelColor := t.TextMuted, t.Text
		if selected {
			iconColor, labelColor = t.Accent, t.Accent
		} else if icon == "folder" || icon == "calendar" || icon == "users-round" || icon == "bot" {
			iconColor = navigationSecondary(c)
		}
		if tileBg, ok := softNativeTileColor(key, selected); ok {
			bg, fg := tileBg, ui.RGB(0xFF, 0xFF, 0xFF)
			if t.Dark {
				bg, fg = tileBg.Alpha(.18), tileBg
			}
			ui.Box(c.Key("tile")).Size(20, 20).Radius(6).Shrink(0).Background(bg).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon(icon)).Size(12, 12).TextColor(fg)
			})
		} else {
			ui.Icon(c, workspaceIcon(icon)).Size(workspaceIconSize, workspaceIconSize).TextColor(iconColor).Shrink(0)
		}
		title := ui.Text(c, label).TextColor(labelColor).FontSize(workspaceFontBody).LineHeight(1.5).Grow(1).MinWidth(0).SingleLine()
		if selected || icon == "bot" || icon == "calendar" {
			title.FontSize(workspaceFontBody).FontWeight(500)
		}
	})
	return button
}

func navigationIconAction(c *ui.Context, key, label, icon string) ui.Element {
	return workspaceIconActionWithColor(c, key, label, icon, navigationSecondary(c))
}

func workspaceIconAction(c *ui.Context, key, label, icon string) ui.Element {
	return workspaceIconActionWithColor(c, key, label, icon, c.Theme().TextMuted)
}

func workspaceIconActionWithColor(c *ui.Context, key, label, icon string, restingColor ui.Color) ui.Element {
	t := c.Theme()
	button := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Size(workspaceIconControlSize, workspaceIconControlSize).
		Padding(6).Radius(8).AlignItems(ui.Center).Justify(ui.Center).TextColor(restingColor)
	if button.Pressed() {
		button.Background(workspaceToolbarPressFill(c)).TextColor(t.Text)
	} else if button.Hovered() || button.FocusVisible() {
		button.Background(workspaceToolbarHoverFill(c)).TextColor(t.Text)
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
			navigationIconAction(c, "workspace-search", "Search saved sessions", "search").Tooltip("搜索任务  ⌘K").
				OnClick(p.openWorkspaceSearch)
			if conversationMode(p.activeMode().ID) {
				navigationIconAction(c, "workspace-new-task", "新任务", "new-conversation").Label("New session").TextColor(c.Theme().Text).Tooltip("新建任务  ⌘N").
					Disabled(p.busy).OnClick(p.startWorkspaceTask)
			}
			ui.Box(c).Size(workspaceIconControlSize, workspaceIconControlSize).Shrink(0) // The shell owns the moving toggle above both panes.
		})
		workspaceNavigationSurface(c, "session-navigation", "Session navigation").FillWidth().Children(func() {
			ui.Column(c.Key("workspace-navigation")).Label("Navigation").Fill().Padding(theme.SpaceSidebarY, theme.SpaceSidebarX).Gap(2).Children(func() {
				p.buildWorkspaceModeBar(c)
				p.buildWorkspaceMiniappSidebarGroup(c)
				active := p.activeMode()
				switch active.UI.Sidebar {
				case hub.ModeSidebarSimple:
					m := p.ensureModes()
					memLabel := "记忆"
					if n := m.memoryCount(); n > 0 {
						memLabel = fmt.Sprintf("记忆 %d", n)
					}
					workspaceAction(c, "workspace-assistant-memory", memLabel, "book-open", m.memoryOpen).
						Height(workspaceNavigationRowHeight).Padding(0, 8).Label("记忆管理").Tooltip("管理记忆").
						OnClick(p.toggleWorkspaceMemory)
					p.buildWorkspaceInboxStrip(c)
					p.buildWorkspaceSimpleNavigation(c)
				case hub.ModeSidebarTeam:
					p.buildWorkspaceTeamSidebar(c)
				case hub.ModeSidebarAutomation:
					p.buildWorkspaceAutomationSidebar(c)
				default:
					p.buildWorkspaceInboxStrip(c)
					p.buildWorkspaceNavigation(c)
				}
				ui.Row(c).Gap(4).Padding(4, 2).AlignItems(ui.Center).Children(func() {
					p.buildWorkspaceLocalIdentity(c)
					p.buildRuntimeIndicator(c)
					navigationIconAction(c, "workspace-preferences", "Open settings", "settings").
						Tooltip("设置  ⌘,").OnClick(p.openApplicationSettings)
				})
			})
		})
		p.buildWorkspaceSidebarResize(c, viewport)
	})
}

// The product has no declared human profile source. A local-mode label is a
// product mode, never an inferred OS user, CLI account or design sample name.
func (p *NativePage) buildWorkspaceLocalIdentity(c *ui.Context) {
	button := kit.ListRow(c, "本地工作台", kit.ListRowProps{
		Key: "workspace-actions", Dense: true,
		Leading: func() {
			ui.Box(c).Label("Local mode avatar").Size(28, 28).Shrink(0).Radius(14).
				Background(workspaceToolbarHoverFill(c)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon("circle-user-round")).Size(workspaceIconSize, workspaceIconSize).TextColor(navigationSecondary(c))
			})
		},
		Trailing: func() {
			ui.Icon(c, workspaceIcon("chevron-down")).Size(12, 12).TextColor(navigationSecondary(c)).Shrink(0)
		},
	}).Width(0).Grow(1).Padding(0).Label("Workbench actions").Role(ui.RoleAuto).Menu(func(m *ui.Menu) {
		p.buildWorkbenchActions(m)
		if owner := p.resourceWindows; owner != nil {
			owner.share.menu(c, m, p)
		}
	})
	if button.Pressed() {
		button.Background(workspacePressFill(c))
	} else if button.Hovered() || button.FocusVisible() {
		button.Background(workspacePalette(c).hover)
	}
}

func (p *NativePage) buildWorkspaceSession(c *ui.Context, session hub.Session) {
	p.buildWorkspaceNavigationSession(c, session, false, "session:"+session.ID, 0, p.sidebarShowsChat() && p.selected == session.ID)
}

func (p *NativePage) sidebarShowsChat() bool {
	g := p.currentGroup()
	return p.pane == "" && p.remote == nil && (g == nil || g.active == nil || g.side != 0)
}

// region is the row's unique place in the list (pinned group, project, recent):
// one session can appear in two regions, and widget keys must not collide.
func (p *NativePage) buildWorkspaceNavigationSession(c *ui.Context, session hub.Session, recent bool, region string, leadingInset float32, selected bool) {
	symbol := "message-square"
	switch {
	case session.Pinned:
		symbol = "star"
	case recent:
		symbol = ""
	}
	row := workspaceTaskRow{
		key: region, title: session.Title, label: p.sessionLabel(session), symbol: symbol,
		selected: selected, muted: recent, disabled: p.busy,
		indent: theme.Space2 + leadingInset, attention: p.sessionAttention(session),
		updatedAt: session.UpdatedAt,
		open: func() {
			if p.selected != session.ID {
				p.selectSession(session.ID)
			}
			p.showConversation()
			if g := p.termDeck.dirs[session.Workspace]; g != nil && g.side == 0 && g.active != nil {
				g.selectTab(nil)
			}
		},
		menu: func(m *ui.Menu) { p.buildSessionMenu(m, session) }, menuLabel: "Session actions " + session.ID,
	}
	p.buildWorkspaceTaskRow(c, row)
}

type workspaceTaskRow struct {
	key, title, label, symbol, menuLabel string
	selected, muted, disabled            bool
	indent                               float32
	attention                            sessionAttention
	updatedAt                            int64
	open                                 func()
	menu                                 func(*ui.Menu)
}

func formatCompactRelativeTime(updatedAtMillis int64, now time.Time) string {
	if updatedAtMillis <= 0 {
		return ""
	}
	d := now.Sub(time.UnixMilli(updatedAtMillis))
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d < 14*24*time.Hour:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dw", int(d/(7*24*time.Hour)))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo", int(d/(30*24*time.Hour)))
	default:
		return fmt.Sprintf("%dy", int(d/(365*24*time.Hour)))
	}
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
	tip := details
	row := workspaceNavigationRowSurface(c, "row:"+r.key, r.selected, r.disabled).AlignItems(ui.Center)
	hasTrailingMenu := r.menu != nil && !p.layout.sidebarCollapsed
	row.Children(func() {
		body := ui.ButtonBase(c.Key(r.key)).Label(r.label).Description(details).Tooltip(tip).
			Grow(1).MinWidth(0).Height(workspaceNavigationRowHeight).Padding(0, theme.Space1).Gap(theme.Space1).
			AlignItems(ui.Center).Radius(theme.RadiusCtrl).PaddingStart(r.indent).
			Selected(r.selected).Disabled(r.disabled).Background(ui.Transparent).OnClick(r.open)
		if r.menu != nil {
			body.ContextMenu(r.menu)
		}
		body.Children(func() {
			iconColor, titleColor := navigationSecondary(c), t.Text
			weight := 400
			if r.selected {
				weight = 500
				iconColor = t.Accent
			} else if r.muted {
				titleColor = t.Text.Mix(t.Surface, .23)
			}
			if r.symbol != "" {
				ui.Icon(c, workspaceIcon(r.symbol)).Size(workspaceIconSize, workspaceIconSize).TextColor(iconColor).Shrink(0).MarginEnd(theme.Space1)
			}
			title := ui.Text(c, r.title).TextColor(titleColor).FontSize(workspaceFontBody).FontWeight(weight).LineHeight(1.5).SingleLine().Grow(1).MinWidth(0)
			if body.Hovered() {
				w, _ := c.MeasureText(0, ui.Span{Text: r.title, Font: t.Font, Size: workspaceFontBody})
				if w > title.Bounds().W {
					if details != "" {
						body.Tooltip(r.title + "\n" + details)
					} else {
						body.Tooltip(r.title)
					}
				}
			}
			if r.attention.Unread {
				workspaceUnreadDot(c)
			}
			switch {
			case summary != "":
				color := navigationSecondary(c)
				if r.attention.Approval || r.attention.Question {
					color = t.Warning
				}
				ui.Text(c.Key("attention"), summary).FontSize(workspaceFontCaption).TextColor(color).SingleLine().Shrink(0)
			case !hasTrailingMenu && r.attention.Running:
				p.workspaceLoadingIcon(c.Key("running"), 12, t.Accent).Label("运行中")
			case !hasTrailingMenu && r.attention.Failed:
				ui.Icon(c, workspaceIcon("triangle-alert")).Size(12, 12).TextColor(t.Danger).Shrink(0)
			}
		})
		if hasTrailingMenu {
			// Share the right-aligned trailing slot between the hover/focus "..."
			// menu, active status glyph (spinner/failed), and quiet relative time.
			relTime := ""
			if summary == "" && !r.attention.Running && !r.attention.Failed && r.updatedAt > 0 {
				relTime = formatCompactRelativeTime(r.updatedAt, time.Now())
			}
			more := ui.ButtonBase(c.Key("session-more:"+r.key)).Label(r.menuLabel).
				MinWidth(workspaceIconControlSize).Height(workspaceIconControlSize).Shrink(0).
				Padding(0, 4).Radius(8).AlignItems(ui.Center).Justify(ui.End).
				Background(ui.Transparent).Tooltip("更多").Menu(r.menu)
			showEllipsis := row.Hovered() || row.FocusWithin() || more.FocusVisible() || more.Hovered()
			more.Children(func() {
				switch {
				case showEllipsis:
					ink := navigationSecondary(c)
					if more.Hovered() || more.FocusVisible() || more.Pressed() {
						ink = t.Text
					}
					ui.Icon(c, workspaceIcon("ellipsis")).Size(workspaceIconSize, workspaceIconSize).TextColor(ink)
				case summary == "" && r.attention.Running:
					p.workspaceLoadingIcon(c.Key("running"), 12, t.Accent).Label("运行中")
				case summary == "" && r.attention.Failed:
					ui.Icon(c, workspaceIcon("triangle-alert")).Size(12, 12).TextColor(t.Danger)
				case relTime != "":
					ui.Text(c, relTime).FontSize(11).TextColor(t.TextMuted.Alpha(.72)).SingleLine()
				}
			})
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
	case "board":
		return "工作区板"
	case miniappStagePane:
		return p.miniappTitle()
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

func (p *NativePage) buildWorkspaceHeader(c *ui.Context, terminalLeft, split bool) bool {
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
		if p.pane != "" {
			p.buildWorkspacePaneHeaderNav(c)
			if p.workspaceComposerIsDemo() {
				ui.Text(c, "演示模式").FontSize(workspaceFontCaption).TextColor(navigationSecondary(c)).SingleLine().Shrink(0)
			}
			if workspaceRouteMeta(p.pane).ShowConvActions {
				p.conversationActionsButton(c)
			}
			if reserveRight && p.pane != runtimeStatusPane && p.pane != miniappStagePane {
				ui.Box(c).Size(workspaceIconControlSize, workspaceIconControlSize).Shrink(0)
			}
			return
		}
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
					ui.Icon(c, workspaceIcon(titleIcon)).Size(workspaceIconSize, workspaceIconSize).TextColor(navigationSecondary(c)).Shrink(0)
					titleEl := ui.Text(c, title).Label("Workspace title " + title).Tooltip(location).FontSize(workspaceFontBody).FontWeight(500).
						LineHeight(1.5).SingleLine().MinWidth(0).Shrink(1).TextColor(t.Text)
					if p.pane == "" {
						if session, ok := p.activeSessionRecord(); ok {
							titleEl.ContextMenu(func(m *ui.Menu) { p.buildSessionMenu(m, session) })
						}
						closeBtn := ui.ButtonBase(c.Key("close-gui")).Label("Close GUI tab").Tooltip("关闭标签").
							Size(22, 22).Shrink(0).Padding(0).Radius(6).AlignItems(ui.Center).Justify(ui.Center).
							TextColor(navigationSecondary(c)).Disabled(p.busy).OnClick(func() {
							scope := p.terminalScope()
							if scope == "" || location == "私有工作区" {
								p.startWorkspaceTask()
								p.workspace = ""
								return
							}
							p.startWorkspaceTaskInProject(scope)
						})
						if closeBtn.Pressed() {
							closeBtn.Background(workspaceToolbarPressFill(c)).TextColor(t.Text)
						} else if closeBtn.Hovered() || closeBtn.FocusVisible() {
							closeBtn.Background(workspaceToolbarHoverFill(c)).TextColor(t.Text)
						}
						closeBtn.Children(func() {
							ui.Icon(c, workspaceIcon("x")).Size(13, 13)
						})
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
		p.buildWorkspaceHistoryControls(c)
		if p.workspaceComposerIsDemo() {
			ui.Text(c, "演示模式").FontSize(workspaceFontCaption).TextColor(navigationSecondary(c)).SingleLine().Shrink(0)
		}
		if p.pane == "" && (split || p.selected != "" || p.activeMode().UI.Sidebar != hub.ModeSidebarSimple || p.modelTerminalLabel() != "" || p.currentGroup() != nil && len(p.currentGroup().tabs) > 0) {
			p.workspaceShortcutsInline(c, split)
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
	if p.pane == runtimeStatusPane || p.pane == miniappStagePane {
		return // 运行状态 and miniapp stage replace the main area and own their own right chrome.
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
	navigationIconAction(c, "workspace-resources", label, "panel-right").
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
	if localTerminalSupported {
		m.Separator()
	}
	if m.Item(localTerminalListLabel).Chosen() {
		p.openTerminalConnection(false)
	}
	if m.Item(remoteTerminalListLabel).Chosen() {
		p.openTerminalConnection(true)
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
	// Session-scoped actions only. Trace is a resource tab.
	for _, action := range []struct {
		id, label string
		disabled  bool
		open      func()
	}{
		{"waits", "等待中的任务", p.paneBusy, p.openWaits},
		{"routing", "路由与故障切换", p.paneBusy, func() { p.setPane("routing") }},
		{"handoffs", "交接记录", p.paneBusy, func() { p.openHandoffs("") }},
		{"media", "媒体资料", p.paneBusy, p.openMedia},
	} {
		if m.Item(action.label).ID(key + action.id).Disabled(action.disabled).Chosen() {
			action.open()
		}
	}
	m.Separator()
	if !p.workspacePickerBlocked() && m.Item("交接给智能体").ID(key+"handoff").Chosen() {
		p.openGUIHandoff()
	}
	if p.pane == "" && p.process.scope == p.toolScope() && len(p.process.groups) > 0 {
		label, action := "展开全部执行过程", "expand"
		if p.process.expandAll {
			label, action = "收起全部执行过程", "collapse"
		}
		if m.Item(label).ID(key + action + "\x00" + p.process.scope.branch).Chosen() {
			p.setProcessExpansion(!p.process.expandAll)
		}
	}
	if m.Item("最新消息").ID(key + "latest").Disabled(p.busy || p.polling).Chosen() {
		p.loadTail()
	}
}

func (p *NativePage) buildWorkspaceWelcome(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Label("New task welcome").Grow(1).FillWidth().MinHeight(0).Padding(16, 24, 48, 24).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		if p.workspaceDeveloperEmpty() {
			scope := p.workspaces.scope
			ui.Column(c).FillWidth().MaxWidth(420).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Text(c, "还没有打开的会话").Role(ui.RoleHeading).Level(1).FontSize(21).FontWeight(600)
				p.buildWelcomeFolder(c)
				if p.problem != "" {
					ui.Text(c, p.problem).Role(ui.RoleStatus).Wrap().TextColor(t.Danger)
				}
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
					workspaceControlIconButton(c, "first-tab", "新建会话", "plus", "primary", p.busy || p.workspaces.loading).
						OnClick(func() { p.newConversationInWorktree(scope) })
					if len(p.workspaces.tabs.Tabs) > 0 {
						workspaceControlButton(c, "restore-tab", "查看历史会话", "secondary", p.busy || p.workspaces.loading).
							OnClick(func() { p.workspaces.historyOpen = true })
					}
				})
			})
			return
		}
		active := p.activeMode()
		heading := "今天，想完成什么？"
		if active.ID == hub.ModeIDCoding {
			heading = "想开发什么？"
			if p.workspace != "" {
				heading = "想在 " + filepath.Base(p.workspace) + " 里做什么？"
			}
		} else if !active.Builtin {
			heading = active.Name
		}
		ui.Column(c).FillWidth().MaxWidth(640).Gap(16).Children(func() {
			// Reserve the heading slot when a menu covers it so the editor and
			// the popover anchor stay fixed as the user types or dismisses it.
			ui.Row(c).Label("Welcome heading").FillWidth().Height(34).Justify(ui.Center).Children(func() {
				if p.picker.open || p.composer.permissionOpen || p.composer.addOpen || p.composer.targetOpen || p.composer.folderOpen {
					return
				}
				ui.Text(c, heading).Role(ui.RoleHeading).Level(1).MinWidth(0).SingleLine().TruncateMiddle().
					FontSize(24).FontWeight(600).LineHeight(34.0 / 24).TextColor(t.Text).TextAlign(ui.Center)
			})
			if p.problem != "" {
				ui.Text(c, p.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.Danger)
			}
			p.buildWorkspaceComposer(c)
			p.buildWorkspaceStarters(c, active)
		})
	})
}

// Reserve one row while typing. Moving the editor as a starter disappears
// can put the user's pointer over a different action during the same click.
func (p *NativePage) buildWorkspaceStarters(c *ui.Context, active hub.ModeProfile) {
	width, height := c.Size()
	if len(active.UI.StarterPrompts) == 0 || height < 570 || len(p.workspaceFiles[""])+len(p.composerFiles[""])+len(p.composerFilePending[""]) > 0 {
		return
	}
	available := width - p.workspaceSidebarDisplayedWidth(width) - 72
	if p.workspaceResourcesVisible() {
		available = p.workspaceSplitConversationWidth(width) - 48
	}
	limit := min(3, len(active.UI.StarterPrompts))
	if available < 380 {
		limit = min(limit, 2)
	}
	if available < 230 {
		return
	}
	ui.Box(c.Key("welcome-actions")).FillWidth().Height(32).Center().Children(func() {
		if p.model.Draft != "" || p.workspaceComposerLoading() {
			return
		}
		names := []string{"整理要点", "对比方案", "润色文字"}
		icons := []string{"list", "panels-top-left", "pencil"}
		label := "Assistant starter prompts"
		if active.UI.Sidebar == hub.ModeSidebarWorktree {
			names = []string{"检查改动", "梳理项目", "排查报错"}
			icons = []string{"check", "folder", "terminal"}
			label = "Coding starter prompts"
		}
		ui.Row(c.Key("welcome-prompts-" + active.ID)).Label(label).FillWidth().Gap(8).Justify(ui.Center).Children(func() {
			for i, prompt := range active.UI.StarterPrompts[:limit] {
				name := names[i]
				if !active.Builtin {
					name = prompt
				}
				button := ui.ButtonBase(c.Key(fmt.Sprintf("starter-%d", i))).Label("Starter prompt "+prompt).Tooltip(prompt).
					MinWidth(0).MaxWidth(180).Height(30).Padding(0, 8).Gap(5).Radius(7).AlignItems(ui.Center).OnClick(func() {
					if p.model.Draft == "" && !p.workspaceComposerLoading() && p.activeMode().ID == active.ID {
						p.model.Draft = prompt
						p.markWorkspaceDraftEdited()
						p.composer.editor.RequestFocus(c)
					}
				})
				fg := navigationSecondary(c)
				if button.Hovered() || button.FocusVisible() {
					button.Background(workspaceToolbarHoverFill(c))
					fg = c.Theme().Text
				}
				button.Children(func() {
					ui.Icon(c, workspaceIcon(icons[i])).Size(14, 14).Shrink(0).TextColor(fg)
					ui.Text(c, name).MinWidth(0).FontSize(workspaceFontBody).TextColor(fg).SingleLine()
				})
			}
		})
	})
}

// buildWelcomeFolder renders the compact workspace/worktree folder selector.
// Inside the welcome Composer controls row it aligns with the other inline chips;
// in the empty developer worktree view it sits centered beneath the heading.
func (p *NativePage) buildWelcomeFolder(c *ui.Context) {
	p.buildWelcomeFolderInline(c, true)
}

func (p *NativePage) buildWelcomeFolderInline(c *ui.Context, centered bool) {
	name := "选择目录"
	scope := p.workspaces.scope
	button := ui.ButtonBase(c.Key("welcome-folder")).Height(workspaceComposerControlHeight).Gap(5).Padding(0, 8).
		AlignItems(ui.Center).Radius(theme.RadiusCtrl).MinWidth(0).Disabled(p.busy)
	if centered {
		button.AlignSelf(ui.Center)
	} else {
		button.Shrink(1)
	}
	usePopover := !centered && scope.RepositoryID == ""
	if scope.RepositoryID != "" {
		name = filepath.Base(scope.Path)
		for _, tree := range p.workspaces.worktrees[scope.RepositoryID] {
			if tree.Path == scope.Path && tree.Branch != "" {
				name += " · " + tree.Branch
				break
			}
		}
		button.Label("Reveal worktree folder").Tooltip(revealLabel() + "\n" + scope.Path).OnClick(func() {
			if err := p.dataShowItem(scope.Path); err != nil {
				p.problem = err.Error()
			}
		})
	} else if usePopover {
		if p.workspace == "" {
			button.Label("Choose project folder")
		} else {
			name = filepath.Base(p.workspace)
			button.Label("Active project folder").Tooltip(p.workspace)
		}
		button.Expanded(p.composer.folderOpen).OnClick(func() {
			p.closeWorkspacePicker()
			open := !p.composer.folderOpen
			p.composer.addOpen, p.composer.permissionOpen, p.composer.targetOpen, p.composer.contextOpen = false, false, false, false
			p.composer.folderOpen = open
			if open && !p.navigation.loaded && !p.navigation.loading {
				p.refreshWorkspaceProjects()
			}
		})
	} else if p.workspace == "" {
		button.Label("Choose project folder").OnClick(p.chooseWorkspace)
	} else {
		name = filepath.Base(p.workspace)
		button.Label("Active project folder").Tooltip(p.workspace).Menu(p.buildWorkspaceFolderMenu)
	}
	ink := c.Theme().TextMuted
	if button.Pressed() {
		button.Background(workspaceToolbarPressFill(c))
		ink = c.Theme().Text
	} else if button.Hovered() || button.FocusVisible() || (usePopover && p.composer.folderOpen) {
		button.Background(workspaceToolbarHoverFill(c))
		ink = c.Theme().Text
	}
	maxTextW := float32(240)
	if !centered {
		maxTextW = 136
	}
	button.Children(func() {
		glyph := "folder"
		if scope.RepositoryID != "" {
			glyph = "git-branch"
		}
		ui.Icon(c, workspaceIcon(glyph)).Size(14, 14).TextColor(ink).Shrink(0)
		ui.Text(c, name).FontSize(workspaceFontBody).TextColor(ink).SingleLine().TruncateMiddle().MaxWidth(maxTextW).MinWidth(0)
		if usePopover || (p.workspace != "" && scope.RepositoryID == "") {
			ui.Icon(c, workspaceIcon("chevron-down")).Size(12, 12).TextColor(ink).Shrink(0)
		}
	})
	if usePopover {
		p.buildWelcomeFolderPopover(c, button)
	}
}

func (p *NativePage) buildWelcomeFolderPopover(c *ui.Context, anchor ui.Element) {
	t := c.Theme()
	workspaceComposerPopover(c, anchor, &p.composer.folderOpen, 276, func() {
		ui.Column(c.Key("welcome-folder-menu")).FillWidth().Gap(4).FocusGroup(ui.Vertical).Children(func() {
			// Option 1: No project (isolated temporary directory).
			noProject := p.workspace == ""
			clearItem := workspaceComposerMenuItem(c.Key("folder-none"), "No project directory").Role(ui.RoleMenuItemRadio).Checked(noProject).
				OnClick(func() {
					p.composer.folderOpen = false
					if p.workspace != "" {
						p.workspace = ""
						p.markWorkspaceDraftEdited()
					}
				})
			if noProject {
				clearItem.Background(kit.MenuSelection(c)).TextColor(t.Accent)
			}
			clearItem.Children(func() {
				ui.Icon(c, workspaceIcon("folder")).Size(15, 15).Shrink(0).TextColor(t.TextMuted)
				ui.Text(c, "不选择项目").FontSize(workspaceFontBody).SingleLine().Grow(1).MinWidth(0)
				if noProject {
					ui.Icon(c, workspaceIcon("check")).Size(15, 15).Shrink(0).TextColor(t.Accent)
				}
			})

			// Option 2: Known local project directories from sidebar navigation.
			seen := map[string]bool{}
			var projects []string
			for _, repo := range p.workspaces.repositories {
				if repo.Path != "" && !seen[repo.Path] {
					seen[repo.Path] = true
					projects = append(projects, repo.Path)
				}
			}
			for _, item := range p.navigation.page.Items {
				if item.Path != "" && !seen[item.Path] && !p.workspacePrivate(item.Path) {
					seen[item.Path] = true
					projects = append(projects, item.Path)
				}
			}
			if len(projects) > 8 {
				projects = projects[:8]
			}
			if len(projects) > 0 {
				kit.Divider(c, false)
				for _, path := range projects {
					path := path
					selected := p.workspace == path
					item := workspaceComposerMenuItem(c.Key("folder-proj-"+path), filepath.Base(path)).
						Role(ui.RoleMenuItemRadio).Checked(selected).Tooltip(path).OnClick(func() {
						p.composer.folderOpen = false
						p.startWorkspaceTaskInProject(path)
						p.markWorkspaceDraftEdited()
					})
					if selected {
						item.Background(kit.MenuSelection(c)).TextColor(t.Accent)
					}
					item.Children(func() {
						ui.Icon(c, workspaceIcon("folder")).Size(15, 15).Shrink(0).TextColor(t.TextMuted)
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, filepath.Base(path)).FontSize(workspaceFontBody).SingleLine().TruncateMiddle().MinWidth(0)
							ui.Text(c, path).FontSize(11).TextColor(t.TextMuted).SingleLine().TruncateMiddle().MinWidth(0)
						})
						if selected {
							ui.Icon(c, workspaceIcon("check")).Size(15, 15).Shrink(0).TextColor(t.Accent)
						}
					})
				}
			}

			// Option 3: Browse another folder via native OS dialog.
			kit.Divider(c, false)
			browse := workspaceComposerMenuItem(c.Key("folder-browse"), "Choose folder from disk").
				Disabled(p.busy || p.window == nil).OnClick(func() {
				p.composer.folderOpen = false
				p.chooseWorkspace()
			})
			if p.window == nil {
				browse.TextColor(t.TextMuted)
			}
			browse.Children(func() {
				ui.Icon(c, workspaceIcon("plus")).Size(15, 15).Shrink(0).TextColor(t.TextMuted)
				ui.Text(c, "选择目录…").FontSize(workspaceFontBody).SingleLine().Grow(1).MinWidth(0)
			})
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
	if p.selected != "" && !p.subagentViewing() && p.pane != "workspace-scope" && p.pane != "companions" && p.pane != "automation-index" && p.pane != "bot" && p.pane != "board" {
		t := c.Theme()
		compact := p.pane == ""
		var button ui.Element
		if compact {
			button = ui.ButtonBase(c.Key("conversation-actions:"+p.selected)).Label("Current conversation actions").
				Tooltip("会话操作").Size(24, 24).Shrink(0).Padding(0).Radius(6).
				AlignItems(ui.Center).Justify(ui.Center).TextColor(navigationSecondary(c)).
				Bind(&p.layout.sessionPaneOpener).Menu(p.buildWorkspaceConversationActions)
			if button.Pressed() {
				button.Background(workspaceToolbarPressFill(c)).TextColor(t.Text)
			} else if button.Hovered() || button.FocusVisible() {
				button.Background(workspaceToolbarHoverFill(c)).TextColor(t.Text)
			}
			button.Children(func() {
				ui.Icon(c, workspaceIcon("ellipsis")).Size(14, 14)
			})
		} else {
			button = navigationIconAction(c, "conversation-actions:"+p.selected, "Current conversation actions", "ellipsis").
				Bind(&p.layout.sessionPaneOpener).Tooltip("会话操作").Shrink(0).Menu(p.buildWorkspaceConversationActions)
		}
		p.attachGUIHandoffPicker(c, button)
	}
}
