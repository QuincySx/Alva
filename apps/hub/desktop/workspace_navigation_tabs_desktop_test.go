// INPUT: Real shared SQLite conversation-tab reads and queued native UI receipts.
// OUTPUT: Optional hierarchy, bounded sidebar indexes, stale-read rejection and task attention in the native tree.
// POS: [L7 Hub UI tests] No execution, user files or external accounts.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func sidebarFixtureTab(id string) hub.ConversationTab {
	return hub.ConversationTab{ID: id, DraftID: hub.ConversationTabDraftID(id), Title: id, CreatedAt: 1, SelectedAt: 1}
}
func TestWorkspaceSidebarTabsRejectQueuedOldReadAfterCurrentSnapshot(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	old := sidebarFixtureTab("old")
	if _, err := service.ConversationTabs.Save(t.Context(), hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{old}, ActiveTabID: old.ID}, 0); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.toggleSidebarTabs(scope)
	var receipt func()
	select {
	case receipt = <-p.updates:
	case <-time.After(5 * time.Second):
		t.Fatal("cold read never returned")
	}
	fresh := sidebarFixtureTab("fresh")
	old.Archived = true
	p.workspaces.scope = scope
	p.workspaces.tabs = hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{old, fresh}}
	// Current header is authoritative even while a cold sidebar receipt is queued.
	rows := p.sidebarTabRows(scope)
	if len(rows) != 1 || rows[0].tab.ID != "fresh" {
		t.Fatal("current header was hidden by stale loading", rows)
	}
	p.snapshotCurrentSidebarTabs()
	p.workspaces.scope = hub.WorktreeScope{}
	receipt()
	state := p.workspaces.sidebarTabs[scope]
	if state.loading || state.problem != "" || state.cancel != nil || len(state.tabs) != 1 || state.tabs[0].ID != "fresh" {
		t.Fatal("late read replaced current snapshot", state)
	}
	if service.Runtime.HasActive() {
		t.Fatal("disclosure executed")
	}
}
func TestWorkspaceSidebarTabsStayBoundedAcrossCurrentScopes(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	p.ctx = t.Context()
	var cancelled bool
	var first hub.WorktreeScope
	for i := range 24 {
		current := hub.WorktreeScope{RepositoryID: scope.RepositoryID, Path: fmt.Sprintf("%s/tree-%d", scope.Path, i)}
		p.workspaces.scope = current
		p.workspaces.tabs = hub.ConversationTabSet{Scope: current, Tabs: []hub.ConversationTab{sidebarFixtureTab(fmt.Sprint(i))}}
		p.toggleSidebarTabs(current)
		if i == 0 {
			first = current
			p.workspaces.sidebarTabs[first].cancel = func() { cancelled = true }
		}
		if len(p.workspaces.sidebarTabs) > workspaceSidebarTabReadLimit {
			t.Fatal("current fast path bypassed budget")
		}
		if !p.sidebarTabsOpen(current) {
			t.Fatal("newest current scope was evicted")
		}
	}
	if _, ok := p.workspaces.sidebarTabs[first]; ok || !cancelled {
		t.Fatal("old scope not cancelled/evicted")
	}
	before := len(p.workspaces.sidebarTabs)
	p.toggleSidebarTabs(p.workspaces.scope)
	if len(p.workspaces.sidebarTabs) != before-1 || p.sidebarTabsOpen(p.workspaces.scope) {
		t.Fatal("collapse retained index")
	}
}
func TestWorkspaceSidebarTabsDefaultHiddenAndCurrentOrderMatchesHeader(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.workspaces.scope = scope
	a, b, c := sidebarFixtureTab("a"), sidebarFixtureTab("b"), sidebarFixtureTab("c")
	b.Archived = true
	p.workspaces.tabs = hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{c, b, a}}
	if len(p.sidebarTabRows(scope)) != 0 {
		t.Fatal("extra hierarchy opened by default")
	}
	p.toggleSidebarTabs(scope)
	rows := p.sidebarTabRows(scope)
	if len(rows) != 2 || rows[0].tab.ID != "c" || rows[1].tab.ID != "a" {
		t.Fatal("sidebar diverged from header order", rows)
	}
	ctx, cancel := context.WithCancel(p.ctx)
	_ = ctx
	p.workspaces.sidebarTabs[scope].cancel = cancel
	p.toggleSidebarTabs(scope)
	if ctx.Err() != context.Canceled || len(p.sidebarTabRows(scope)) != 0 {
		t.Fatal("collapse did not cancel/read-only close")
	}
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if service.Runtime.HasActive() {
		t.Fatal("rendering executed")
	}
	renderDensityReview(t, tester, "sidebar-after-disclosure.png")
}

func TestWorkspaceSidebarTaskAttention(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			service := durableWorkspaceService(t)
			scope := installWorkspaceDeveloperFixture(t, service)
			repos, err := service.DeveloperWorkspaces.Repositories(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			trees, err := service.DeveloperWorkspaces.Worktrees(t.Context(), scope.RepositoryID)
			if err != nil {
				t.Fatal(err)
			}
			p := NewNativePage(service)
			p.ctx = t.Context()
			p.workspaces.repositories = repos
			p.acceptWorkspaceDeveloperTrees(scope.RepositoryID, trees)
			p.navigation.loaded = true
			approval, question, draft := sidebarFixtureTab("approval"), sidebarFixtureTab("question"), sidebarFixtureTab("draft")
			approval.Title, approval.SessionID = "审阅立即发布前的安全设置与权限变更", "approval-session"
			question.Title, question.SessionID = "确认恢复方案", "question-session"
			draft.Title = "整理发布说明"
			p.workspaces.scope = scope
			p.workspaces.tabID = draft.ID
			p.workspaces.tabs = hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{approval, question, draft}, ActiveTabID: draft.ID}
			p.attention.sessions = map[string]navigationAttentionEntry{
				approval.SessionID: {status: hub.Running, approvals: 1, result: 32},
				question.SessionID: {status: engine.Succeeded},
			}
			p.attention.worktrees = map[hub.WorktreeScope]navigationAttentionWorktree{
				scope: {tasks: 3, sessions: []string{approval.SessionID, question.SessionID}},
			}
			var unread ui.Color
			tester := ui.NewTester(func(c *ui.Context) {
				c.DisableAnimations()
				p.applyPreferences(c)
				unread = theme.UI(theme.Of(c).Unread)
				ui.Column(c).Fill().Padding(theme.Space2).Background(workspacePalette(c).subtle).Children(func() {
					p.buildWorkspaceNavigation(c)
				})
			}, 220, 300)
			tester.SetDark(dark)

			find := func(label string) ui.Rect {
				t.Helper()
				r, ok := tester.Find(label)
				if !ok || r.W <= 0 || r.H <= 0 {
					t.Fatal("missing visible navigation item", label, tester.Texts())
				}
				return r
			}
			checkUnread := func() {
				t.Helper()
				dot := find("未读")
				got := tester.Image().RGBAAt(int(dot.X+dot.W/2), int(dot.Y+dot.H/2))
				if got.R != unread.R || got.G != unread.G || got.B != unread.B {
					t.Fatal("unread indicator did not use the blue palette color", got, unread)
				}
			}
			arrowLabel := "Toggle worktree sessions " + scope.RepositoryID + " " + scope.Path
			arrow := find(arrowLabel)
			count, pending := find("3 个子任务 ·"), find("1 项待审批")
			if count.Y != pending.Y || pending.X+pending.W > arrow.X || tester.HasText(draft.Title) {
				t.Fatal("collapsed summary overlaps disclosure or exposes descendants", count, pending, arrow)
			}
			checkUnread()
			saveChatScreenshot(t, tester, fmt.Sprintf("sidebar-task-attention-collapsed-dark=%t.png", dark))

			p.attention.sessions[question.SessionID] = navigationAttentionEntry{status: hub.Running, questions: 1}
			connectionClick(t, tester, arrowLabel)
			if !p.sidebarTabsOpen(scope) || p.workspaces.tabID != draft.ID || p.workspaces.loading || tester.HasText("个子任务") {
				t.Fatal("disclosure changed the active tab or retained the collapsed summary")
			}
			approvalRow := find(approval.Title)
			approvalLabel, questionLabel := find("待审批"), find("待回答")
			if approvalLabel.Y >= questionLabel.Y || approvalLabel.X+approvalLabel.W > arrow.X+arrow.W {
				t.Fatal("expanded display lost pending reasons or clipped the long-title row", approvalRow, approvalLabel, questionLabel)
			}
			checkUnread()
			saveChatScreenshot(t, tester, fmt.Sprintf("sidebar-task-attention-expanded-dark=%t.png", dark))
		})
	}
}
