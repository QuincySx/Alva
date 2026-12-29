//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceWorktreeAttentionPrioritizesInputAndCyclesOnlyLiveTabs(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	p.workspaces.scope = scope
	p.workspaces.tabs = hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{
		{SessionID: "archived", Archived: true}, {SessionID: "unavailable", Unavailable: true}, {SessionID: "failed"}, {SessionID: "ask"}, {SessionID: "approval"}, {SessionID: "active"},
	}}
	p.attention.sessions = map[string]navigationAttentionEntry{
		"archived":    {status: engine.Waiting},
		"unavailable": {status: engine.Interrupted},
		"failed":      {status: engine.Failed},
		"ask":         {status: hub.Running, questions: 1},
		"approval":    {status: hub.Running, approvals: 2},
		"active":      {status: hub.Running},
	}
	got := p.worktreeAttention(scope)
	if got.Next != "ask" || got.Failed != 1 || got.Tasks != 4 || got.Running != 3 || got.Question != 1 || got.Approval != 2 {
		t.Fatal(got)
	}
	p.selected = "ask"
	if got = p.worktreeAttention(scope); got.Next != "approval" {
		t.Fatal(got)
	}
	delete(p.attention.sessions, "ask")
	delete(p.attention.sessions, "approval")
	if got = p.worktreeAttention(scope); got.Next != "failed" {
		t.Fatal(got)
	}
	p.openWorktreeAttention(scope, "ask")
	if p.workspaces.loading {
		t.Fatal("an expired status selected an unrelated tab")
	}
}

func TestWorkspaceWorktreeAttentionOpensOnlyTheBoundConversation(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	admission := createWorkspaceDeveloperSession(t, service, scope, "review")
	id := admission.Session.ID
	p := NewNativePage(service)
	p.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	connectionClick(t, tester, "Switch to 编码工作台")
	repos, err := service.DeveloperWorkspaces.Repositories(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	trees, err := service.DeveloperWorkspaces.Worktrees(t.Context(), scope.RepositoryID)
	if err != nil {
		t.Fatal(err)
	}
	p.workspaces.repositories = repos
	p.acceptWorkspaceDeveloperTrees(scope.RepositoryID, trees)
	p.navigation.loaded = true
	p.attention.worktrees = map[hub.WorktreeScope]navigationAttentionWorktree{scope: {tasks: 1, sessions: []string{id}}}
	p.attention.sessions = map[string]navigationAttentionEntry{id: {status: hub.Running, approvals: 1}}
	tester.Frame()
	connectionClick(t, tester, "打开下一个待处理任务")
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.selected == id && p.detail.Session.ID == id })
	if p.workspaces.tabID != "review" || p.workspaces.scope != scope || p.sidebarTabsOpen(scope) || service.Runtime.HasActive() {
		t.Fatal("wrong worktree jump, disclosure, or task started", p.workspaces.tabID, p.workspaces.scope)
	}
	// Simulate an archive from a second window while the badge is still visible.
	tabs, err := service.ConversationTabs.Read(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	tabs.ActiveTabID = ""
	tabs.Tabs[0].Archived = true
	if _, err = service.ConversationTabs.Save(t.Context(), tabs, tabs.Revision); err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceDeveloperTarget(scope, workspaceConversationSelection{session: id}, nil)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading })
	check, err := service.ConversationTabs.Read(t.Context(), scope)
	if err != nil || !check.Tabs[0].Archived || p.problem == "" || service.Runtime.HasActive() {
		t.Fatal("archive was reopened", err, p.problem, check)
	}
}
