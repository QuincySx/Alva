//go:build desktop

package hubdesktop

import (
	"context"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func TestADESidebarSingleProjectAndScopedActions(t *testing.T) {
	svc := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, svc)
	saved := createNavigationProject(t, svc, scope.Path, 1)[0]
	views, err := product.NewWorkspaceViewsService(svc.Store.(hub.WorkspaceViewStore))
	if err != nil {
		t.Fatal(err)
	}
	svc.WorkspaceViews = views
	t.Cleanup(func() { _ = views.Close(context.Background()) })
	p := NewNativePage(svc)
	p.ctx = t.Context()
	tester := workspaceShellTester(p, 1136, 744)
	connectionClick(t, tester, "Switch to 编码工作台")
	p.refreshWorkspaceProjects()
	p.refreshWorkspaceDeveloperRepositories()
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.repositoriesLoading && p.navigation.loaded })
	if len(p.workspaces.repositories) != 1 || len(p.navigation.page.Items) != 1 {
		t.Fatal("missing fixture")
	}
	name := p.workspaces.repositories[0].Name
	count := 0
	for _, r := range p.workspaceNavigationRows() {
		if r.label == name {
			count++
		}
	}
	saveChatScreenshot(t, tester, "ade-collapsed.png")
	if count != 1 {
		t.Fatalf("same directory shown as %d project roots", count)
	}
	connectionClick(t, tester, name)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		child := p.navigation.projects[scope.Path]
		return !p.workspaces.navLoading && child != nil && child.loaded
	})
	if _, ok := tester.Find(p.sessionLabel(saved)); !ok {
		t.Fatal("ordinary task missing after grouping")
	}
	if _, ok := tester.Find("项目文件"); ok {
		t.Fatal("sidebar should not render a redundant 项目文件 row under projects")
	}
	action := "在此工作树新建会话 " + scope.Path
	box, ok := tester.Find(action)
	if !ok || box.W < 24 || box.H < 24 {
		t.Fatal("missing worktree action", box)
	}
	tester.Move(box.X+10, box.Y+10)
	tester.Frame()
	saveChatScreenshot(t, tester, "ade-expanded.png")
	connectionClick(t, tester, action)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && !p.busy && p.workspaceDeveloperTab() != nil })
	if p.workspaces.scope != scope || p.selected != "" || p.workspaceDeveloperTab().SessionID != "" {
		t.Fatal("wrong scope or unexpected first send")
	}
	if !p.sidebarTabsOpen(scope) {
		t.Fatal("new tab hidden in tree")
	}
	connectionClick(t, tester, "Switch to 自动化值守")
	if p.pane == "" {
		t.Fatal("automation did not open")
	}
	connectionClick(t, tester, "Switch to 编码工作台")
	connectionClick(t, tester, "在此项目新建任务 "+name)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return p.pane == "" && !p.busy && !p.workspaces.loading })
	if p.workspace != scope.Path || p.workspaces.scope != (hub.WorktreeScope{}) || !tester.Focused("Message") {
		t.Fatal("new project task should focus the right composer", p.workspace, p.workspaces.scope)
	}
	if svc.Runtime.HasActive() {
		t.Fatal("navigation ran a task")
	}
}

func TestADEEmptyTreeHasWorkingNewConversation(t *testing.T) {
	svc := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, svc)
	p := NewNativePage(svc)
	p.ctx = t.Context()
	tester := workspaceShellTester(p, 960, 680)
	p.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.scope == scope })
	saveChatScreenshot(t, tester, "ade-empty.png")
	if _, ok := tester.Find("Message"); ok {
		t.Fatal("empty tree exposes inert composer")
	}
	connectionClick(t, tester, "新建会话")
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return p.workspaceDeveloperTab() != nil && !p.workspaces.loading && !p.busy })
	if _, ok := tester.Find("Active project folder"); ok {
		t.Fatal("worktree must not present a menu with both items disabled")
	}
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return tester.Focused("Message") })
	tester.Type("local draft")
	tester.Frame()
	if p.model.Draft != "local draft" || p.selected != "" || svc.Runtime.HasActive() {
		t.Fatal("typing must stay in a local worktree draft")
	}
}

func TestADESidebarLeavesSingleTerminal(t *testing.T) {
	svc, _ := fixture(t)
	p := NewNativePage(svc)
	path := t.TempDir()
	g := &terminalGroup{active: &terminalWorkspace{}}
	p.termDeck.dirs = map[string]*terminalGroup{path: g}
	p.pane = "automation-index"
	p.startWorkspaceTaskInProject(path)
	if g.active != nil {
		t.Fatal("a single terminal still covers the new project draft")
	}
	g.active = &terminalWorkspace{}
	g.side = 1
	p.startWorkspaceTaskInProject(path)
	if g.active == nil {
		t.Fatal("navigation destroyed the split terminal")
	}
}

func TestQuickMenuExplicitDestinationAndEndpointIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		old      int
		label    string
		location int
		host     string
	}{
		{"local despite last SSH", 1, "查看本机已有终端…", 0, ""},
		{"matching core SSH", 1, "连接远程终端（SSH）…", 1, "me@studio"},
		{"never prefill obsolete endpoint", 0, "连接远程终端（SSH）…", 1, ""},
		{"never prefill unknown endpoint", 9, "连接远程终端（SSH）…", 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, requests := fixture(t)
			p := NewNativePage(service)
			p.model.Draft = "保留草稿"
			p.termDeck.recovery.remote = endpointRecord{Host: "me@studio", ID: "t1", Identity: "old", Backend: tc.old}
			v := workspaceShellTester(p, 860, 580)
			connectionClick(t, v, "Quick open tab")
			menu, ok := v.Find("Quick launcher")
			if !ok || menu.Y < 0 || menu.Y+menu.H > 580 || menu.X+menu.W > 860 {
				t.Fatal("unusable launcher", menu)
			}
			if tc.old == 1 && tc.location == 0 {
				saveChatScreenshot(t, v, "launcher.png")
				v.SetDark(true)
				saveChatScreenshot(t, v, "launcher-dark.png")
				v.SetDark(false)
			}
			v.Key(0, ui.KeyEscape)
			v.Frame()
			if p.termDeck.guiOpen || p.remote != nil || p.model.Draft != "保留草稿" {
				t.Fatal("Escape must dismiss the launcher only")
			}
			connectionClick(t, v, "Quick open tab")
			connectionClick(t, v, tc.label)
			r := p.remote
			if r == nil || r.location != tc.location || r.config().Host != tc.host || r.listCancel != nil || r.client != nil || r.view != nil {
				t.Fatal("menu connected, ignored selection or reused the wrong endpoint")
			}
			if _, picker := v.Find("服务"); picker || v.HasText("herdr") {
				t.Fatal("single-backend UI exposes a service picker")
			}
			connectionClick(t, v, "本地工作台")
			if p.remote != nil || p.model.Draft != "保留草稿" || len(requests) != 0 {
				t.Fatal("navigation side effect")
			}
		})
	}
}

func TestQuickMenuFixedPermissionAndAttachments(t *testing.T) {
	svc, req := fixture(t)
	p := NewNativePage(svc)
	p.composer.target = hub.Target{EngineID: "codex", ModelID: "engine-default", ProviderID: "engine-default", AccountSource: "fixture"}
	v := workspaceShellTester(p, 860, 580)
	connectionClick(t, v, "Add attachments")
	saveChatScreenshot(t, v, "attachments.png")
	if _, ok := v.Find("Plan mode"); ok || v.HasText("新建或选择目标") {
		t.Fatal("external engine offered unsupported operations")
	}
	connectionClick(t, v, "Permission policy")
	saveChatScreenshot(t, v, "fixed-permission.png")
	if _, ok := v.Find("Current permission policy"); !ok || v.HasText("每次询问（Ask） · 不可用") || v.HasText("完全访问（Full） · 不可用") || len(req) != 0 {
		t.Fatal("expected a passive description of the real permission policy")
	}
}

func TestADEFilesOnBoundWorktreeWithoutOrdinaryTask(t *testing.T) {
	svc := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, svc)
	bound := createWorkspaceDeveloperSession(t, svc, scope, "only-worktree")
	p := NewNativePage(svc)
	p.ctx = t.Context()
	v := workspaceShellTester(p, 1080, 700)
	connectionClick(t, v, "Switch to 编码工作台")
	p.refreshWorkspaceDeveloperRepositories()
	p.refreshWorkspaceProjects()
	awaitWorkspaceDeveloper(t, p, v, func() bool { return !p.workspaces.repositoriesLoading && p.navigation.loaded })
	connectionClick(t, v, p.workspaces.repositories[0].Name)
	awaitWorkspaceDeveloper(t, p, v, func() bool { return !p.workspaces.navLoading })
	p.toggleSidebarTabs(scope)
	awaitWorkspaceDeveloper(t, p, v, func() bool { return !p.workspaces.sidebarTabs[scope].loading })
	foundBound := false
	for _, r := range p.workspaceNavigationRows() {
		if r.kind == "files" {
			t.Fatalf("sidebar should not emit a redundant files row: %+v", r)
		}
		if r.kind == "worktree-tab" && r.tab.SessionID == bound.Session.ID && r.tabScope == scope {
			foundBound = true
		}
	}
	if !foundBound {
		t.Fatal("worktree conversation row missing from sidebar")
	}
}
