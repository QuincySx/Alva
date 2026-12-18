//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const workspaceSidebarTabReadLimit = 16

type workspaceSidebarTabs struct {
	open, loading bool
	epoch         uint64
	order         uint64
	tabs          []hub.ConversationTab
	problem       string
	cancel        context.CancelFunc
}

func openSidebarTabs(tabs []hub.ConversationTab) []hub.ConversationTab {
	result := make([]hub.ConversationTab, 0, len(tabs))
	for _, tab := range tabs {
		if !tab.Archived && !tab.Unavailable {
			result = append(result, tab)
		}
	}
	return result
}
func (p *NativePage) sidebarTabsOpen(scope hub.WorktreeScope) bool {
	state := p.workspaces.sidebarTabs[scope]
	return state != nil && state.open
}
func (p *NativePage) snapshotCurrentSidebarTabs() {
	if state := p.workspaces.sidebarTabs[p.workspaces.scope]; state != nil && state.open {
		state.epoch++
		if state.cancel != nil {
			state.cancel()
			state.cancel = nil
		}
		state.loading, state.problem = false, ""
		state.tabs = openSidebarTabs(p.workspaces.tabs.Tabs)
	}
}
func (p *NativePage) toggleSidebarTabs(scope hub.WorktreeScope) {
	if p.busy || p.Service.ConversationTabs == nil {
		return
	}
	if p.workspaces.sidebarTabs == nil {
		p.workspaces.sidebarTabs = map[hub.WorktreeScope]*workspaceSidebarTabs{}
	}
	state := p.workspaces.sidebarTabs[scope]
	if state == nil {
		if len(p.workspaces.sidebarTabs) >= workspaceSidebarTabReadLimit {
			var oldest hub.WorktreeScope
			var order uint64 = ^uint64(0)
			for key, other := range p.workspaces.sidebarTabs {
				if other.order < order {
					oldest, order = key, other.order
				}
			}
			if old := p.workspaces.sidebarTabs[oldest]; old != nil && old.cancel != nil {
				old.cancel()
			}
			delete(p.workspaces.sidebarTabs, oldest)
		}
		p.workspaces.sidebarTabSerial++
		state = &workspaceSidebarTabs{order: p.workspaces.sidebarTabSerial}
		p.workspaces.sidebarTabs[scope] = state
	}
	state.epoch++
	if state.cancel != nil {
		state.cancel()
		state.cancel = nil
	}
	if state.open {
		delete(p.workspaces.sidebarTabs, scope)
		return
	}
	state.open = true
	state.problem = ""
	state.tabs = nil
	if scope == p.workspaces.scope {
		state.tabs = openSidebarTabs(p.workspaces.tabs.Tabs)
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	state.cancel = cancel
	state.loading = true
	epoch := state.epoch
	go func() {
		defer cancel()
		value, err := p.Service.ConversationTabs.Read(ctx, scope)
		var tabs []hub.ConversationTab
		if err == nil {
			tabs = openSidebarTabs(value.Tabs)
		}
		p.dispatch(func() {
			if p.workspaces.sidebarTabs[scope] != state || !state.open || state.epoch != epoch {
				return
			}
			state.loading = false
			state.cancel = nil
			if err != nil {
				state.problem = "会话读取失败，收起后重试。"
				return
			}
			state.tabs = tabs
		})
	}()
}
func (p *NativePage) sidebarTabRows(scope hub.WorktreeScope) []workspaceNavigationRow {
	state := p.workspaces.sidebarTabs[scope]
	if state == nil || !state.open {
		return nil
	}
	prefix := "worktree-tabs:" + scope.RepositoryID + ":" + scope.Path
	if state.loading && p.workspaces.scope != scope {
		return []workspaceNavigationRow{{kind: "worktree-tab-status", key: prefix + ":loading", label: "正在读取会话…", tabScope: scope}}
	}
	if state.problem != "" && p.workspaces.scope != scope {
		return []workspaceNavigationRow{{kind: "worktree-tab-status", key: prefix + ":problem", label: state.problem, tabScope: scope}}
	}
	tabs := state.tabs
	if p.workspaces.scope == scope {
		tabs = p.workspaces.tabs.Tabs
	}
	var rows []workspaceNavigationRow
	for _, tab := range tabs {
		if tab.Archived || tab.Unavailable {
			continue
		}
		rows = append(rows, workspaceNavigationRow{kind: "worktree-tab", key: prefix + ":" + tab.ID, label: tab.Title, tabScope: scope, tab: tab})
	}
	return rows
}
func (p *NativePage) buildSidebarWorktree(c *ui.Context, r workspaceNavigationRow) {
	scope := hub.WorktreeScope{RepositoryID: r.worktree.RepositoryID, Path: r.worktree.Path}
	open := p.sidebarTabsOpen(scope)
	selected := p.workspaces.scope == scope
	disabled := p.busy || p.workspaces.loading
	var counts worktreeAttention
	if !open {
		counts = p.worktreeAttention(scope)
	}
	count, pending, details := workspaceWorktreeSummary(counts)
	height := workspaceNavigationRowHeight
	if pending != "" || count != "" {
		height += theme.Space4
	}
	tip := r.worktree.Path
	if details != "" {
		tip += "\n" + details
	}
	t := c.Theme()
	ink, iconColor := t.Text, t.TextMuted
	weight := theme.FontWeightRegular
	if selected {
		if open {
			weight = theme.FontWeightStrong
		} else {
			ink, iconColor = t.Accent, t.Accent
		}
	}
	workspaceNavigationRowSurface(c, r.key, selected && !open, disabled).Height(height).AlignItems(ui.Start).Children(func() {
		kit.ListRow(c, r.label, kit.ListRowProps{
			Key: r.key + ":select", Description: details, Dense: true, Selected: selected && !open, Disabled: disabled,
			OnClick: func() { p.openWorkspaceDeveloper(scope, "", false) },
			Content: func() {
				ui.Row(c.Key("heading")).FillWidth().Height(workspaceNavigationRowHeight).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
					ui.Icon(c, workspaceIcon("git-branch")).Size(workspaceIconSize, workspaceIconSize).TextColor(iconColor).Shrink(0)
					ui.Text(c, r.label).TextColor(ink).FontSize(workspaceFontBody).FontWeight(weight).LineHeight(1.5).SingleLine().Grow(1).MinWidth(0)
					if counts.Unread > 0 {
						workspaceUnreadDot(c)
					}
				})
				if count != "" || pending != "" {
					ui.Row(c.Key("summary")).FillWidth().AlignItems(ui.Center).Gap(theme.Space1).Children(func() {
						if count != "" {
							ui.Text(c, count).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().MinWidth(0)
						}
						if pending != "" {
							label, color := "打开下一个待处理任务", t.Warning
							if counts.Approval+counts.Question+counts.Waiting == 0 {
								label, color = "打开下一个失败或中断的任务", t.Danger
							}
							ui.ButtonBase(c.Key("attention")).Label(label).Tooltip(label).Height(theme.Space4).Shrink(0).
								Disabled(disabled || p.Service.ConversationTabs == nil || counts.Next == "").
								Background(ui.Transparent).Padding(0).OnClick(func() { p.openWorktreeAttention(scope, counts.Next) }).
								Children(func() { ui.Text(c, pending).FontSize(workspaceFontCaption).TextColor(color).SingleLine() })
						}
					})
				}
			},
		}).Tooltip(tip).Width(0).Grow(1).MinWidth(0).Height(height).Column().Gap(0).
			Padding(0, theme.Space2).PaddingStart(theme.Space4).Background(ui.Transparent)
		arrow := icon.ChevronRight
		if open {
			arrow = icon.ChevronDown
		}
		kit.IconButton(c, arrow, "Toggle worktree sessions "+scope.RepositoryID+" "+scope.Path, kit.IconButtonProps{Key: "disclose", Disabled: p.busy || p.Service.ConversationTabs == nil, Tooltip: "展开或收起会话", OnClick: func() { p.toggleSidebarTabs(scope) }}).
			Height(height).Justify(ui.Start).Padding((workspaceNavigationRowHeight-theme.IconSmall)/2, 0, 0).
			Background(ui.Transparent).Expanded(open)
	})
}

func (p *NativePage) openWorktreeAttention(scope hub.WorktreeScope, session string) {
	if session == "" || p.busy || p.workspaces.loading || p.worktreeAttention(scope).Next != session {
		return
	}
	// Re-resolve inside this worktree. No archive recovery, first Send or
	// automatic answer may be triggered by a stale sidebar observation.
	p.openWorkspaceDeveloperTarget(scope, workspaceConversationSelection{session: session}, nil)
}

// The available width of a worktree row can be small. Keep the pending count
// visible while making the exact reasons and all other counts available on the row.
func workspaceWorktreeSummary(counts worktreeAttention) (count, pending, details string) {
	var parts []string
	if counts.Tasks > 0 {
		count = fmt.Sprintf("%d 个子任务", counts.Tasks)
		parts = append(parts, count)
	}
	if counts.Approval > 0 {
		pending = fmt.Sprintf("%d 项待审批", counts.Approval)
		parts = append(parts, pending)
	}
	if counts.Question > 0 {
		question := fmt.Sprintf("%d 项待回答", counts.Question)
		parts = append(parts, question)
		if pending == "" {
			pending = question
		} else {
			pending = fmt.Sprintf("%d 项待处理", counts.Approval+counts.Question)
		}
	}
	if counts.Unread > 0 {
		unread := fmt.Sprintf("%d 个未读", counts.Unread)
		parts = append(parts, unread)
	}
	if counts.Running > 0 {
		parts = append(parts, fmt.Sprintf("%d 个运行中", counts.Running))
	}
	if counts.Waiting > 0 {
		waiting := fmt.Sprintf("%d 个等待中", counts.Waiting)
		parts = append(parts, waiting)
		if pending == "" {
			pending = waiting
		}
	}
	if counts.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d 个失败或中断", counts.Failed))
		if pending == "" {
			pending = fmt.Sprintf("%d 个异常", counts.Failed)
		}
	}
	details = strings.Join(parts, " · ")
	if pending == "" {
		count = details
	} else if count != "" {
		count += " ·"
	}
	return count, pending, details
}

func (p *NativePage) buildSidebarProject(c *ui.Context, r workspaceNavigationRow, repository bool) {
	open := false
	symbol := icon.Folder
	disabled := p.navigation.loading || p.navigation.query != p.sessionQuery
	action := func() { p.toggleWorkspaceProject(r.path) }
	if repository {
		open = p.workspaces.expanded[r.repository.ID]
		symbol = icon.Code
		disabled = p.busy
		action = func() { p.toggleWorkspaceDeveloperRepository(r.repository.ID) }
	} else if child := p.navigation.projects[r.path]; child != nil {
		open = child.open
	}
	arrow := icon.ChevronRight
	if open {
		arrow = icon.ChevronDown
	}
	if !repository {
		workspaceNavigationRowSurface(c, "row:"+r.key, false, disabled).AlignItems(ui.Center).Children(func() {
			body := ui.ButtonBase(c.Key(r.key)).Label(r.label).Role(ui.RoleListItem).Expanded(open).Tooltip(r.project.Path).
				Grow(1).MinWidth(0).Height(workspaceNavigationRowHeight).Padding(0, 8).Gap(theme.Space2).
				AlignItems(ui.Center).Radius(theme.RadiusCtrl).Disabled(disabled).Background(ui.Transparent).
				OnClick(func() {
					if !disabled {
						action()
					}
				})
			if r.path != "" {
				body.ContextMenu(func(m *ui.Menu) {
					if m.Item("在此项目新建任务").Disabled(p.busy).Chosen() {
						p.startWorkspaceTaskInProject(r.path)
					}
				})
			}
			body.Children(func() {
				kit.Icon(c, symbol, kit.IconProps{Key: "symbol"})
				kit.Text(c, r.label, kit.TextProps{SingleLine: true, Key: "title"}).Grow(1).MinWidth(0)
				kit.Icon(c, arrow, kit.IconProps{Key: "disclosure", Small: true, Tone: kit.ToneSecondary})
			})
			if !p.layout.sidebarCollapsed && r.path != "" {
				workspaceIconAction(c, "project-new-task:"+r.path, "在此项目新建任务 "+r.label, "plus").
					Background(ui.Transparent).Shrink(0).Tooltip("在此项目新建任务").Disabled(p.busy).
					OnClick(func() { p.startWorkspaceTaskInProject(r.path) })
			}
		})
		return
	}
	pending := p.workspaces.pendingWorktrees[r.repository.ID]
	added := workspaceDeveloperAddedTrees(p.workspaces.worktrees[r.repository.ID], pending)
	hint := fmt.Sprintf("显示新增的 %d 个 Worktree", added)
	row := kit.ListRow(c, r.label, kit.ListRowProps{Key: r.key, Dense: true, Disabled: disabled, OnClick: action,
		Leading: func() { kit.Icon(c, symbol, kit.IconProps{Key: "symbol"}) },
		Trailing: func() {
			if repository && added > 0 {
				kit.Button(c, fmt.Sprintf("+%d", added), kit.ButtonProps{Key: "new-worktrees", Kind: kit.Ghost,
					Disabled: p.busy || p.workspaces.navLoading, Tooltip: hint,
					OnClick: func() { p.acceptWorkspaceDeveloperPending(r.repository.ID, pending) },
				}).Height(workspaceNavigationRowHeight).Label(hint)
			}
			if repository && p.workspaces.navLoading && p.workspaces.navRepository == r.repository.ID {
				p.workspaceLoadingIcon(c.Key("reading-worktrees"), 14, c.Theme().TextMuted)
				return
			}
			if repository && p.workspaces.navProblems[r.repository.ID] != "" {
				kit.Icon(c, icon.Warning, kit.IconProps{Key: "read-error", Small: true, Tone: kit.ToneDanger})
			}
			kit.Icon(c, arrow, kit.IconProps{Key: "disclosure", Small: true, Tone: kit.ToneSecondary})
		},
	}).Height(workspaceNavigationRowHeight).Padding(0, 8).Expanded(open).Tooltip(func() string {
		if repository {
			if problem := p.workspaces.navProblems[r.repository.ID]; problem != "" {
				return r.repository.Path + "\nWorktree 读取失败：" + problem + "\n右键刷新 Worktree 以重试"
			}
			return r.repository.Path
		}
		return r.project.Path
	}())
	if repository {
		row.ContextMenu(func(m *ui.Menu) {
			if m.Item("刷新 Worktree").Disabled(p.busy || p.workspaces.navLoading).Chosen() {
				p.refreshWorkspaceDeveloperWorktrees(r.repository.ID)
			}
			if added > 0 && m.Item(hint).Disabled(p.busy || p.workspaces.navLoading).Chosen() {
				p.acceptWorkspaceDeveloperPending(r.repository.ID, pending)
			}
		})
	}
}
func (p *NativePage) buildSidebarProjectsHeading(c *ui.Context) {
	ui.Row(c).FillWidth().Height(workspaceNavigationRowHeight).Padding(0, 8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "项目").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted).Grow(1)
		workspaceIconAction(c, "add-project", "Add project", "plus").Tooltip("添加项目").Disabled(p.busy).Menu(func(m *ui.Menu) {
			if m.Item("选择文件夹…").Disabled(p.window == nil || p.busy).Chosen() {
				p.startWorkspaceTask()
				p.chooseWorkspace()
			}
			if m.Item("Git 仓库…").Disabled(p.Service.DeveloperWorkspaces == nil || p.busy).Chosen() {
				p.importWorkspaceDeveloperRepository()
			}
		})
	})
}
