// INPUT: Explicitly disclosed Worktree scope, shared conversation-tab service and the current header's tab snapshot.
// OUTPUT: Optional bounded sidebar tab indexes with isolated cold reads and existing guarded navigation.
// POS: [L7 Hub UI] Read-only view disclosure; no session creation, archive, execution observer or Stop ownership.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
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
	fill := ui.Transparent
	if selected && !open {
		fill = c.Theme().Surface
	}
	ui.Row(c.Key(r.key)).FillWidth().MinWidth(0).Height(workspaceNavigationRowHeight).Gap(0).Radius(8).Background(fill).Children(func() {
		p.workspaceNavigationAction(c, r.key+":select", r.label, "git-branch", selected && !open).Grow(1).MinWidth(0).PaddingStart(16).
			Tooltip(r.worktree.Path).Disabled(p.busy || p.workspaces.loading).OnClick(func() { p.openWorkspaceDeveloper(scope, "", false) })
		arrow := icon.ChevronRight
		if open {
			arrow = icon.ChevronDown
		}
		kit.IconButton(c, arrow, "Toggle worktree sessions "+scope.RepositoryID+" "+scope.Path, kit.IconButtonProps{Key: "disclose", Disabled: p.busy || p.Service.ConversationTabs == nil, Tooltip: "展开或收起会话", OnClick: func() { p.toggleSidebarTabs(scope) }}).Expanded(open)
	})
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
