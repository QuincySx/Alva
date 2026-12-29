//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

type workspaceNavigationStoreProbe struct {
	product.ServiceStore
	port       hub.WorkspaceNavigationStore
	reads      atomic.Int32
	childReads atomic.Int32
	entered    chan struct{}
	release    chan struct{}
}

func (s *workspaceNavigationStoreProbe) PageWorkspaces(ctx context.Context, q hub.WorkspaceNavigationQuery, cursor hub.WorkspaceCursor, limit int) (hub.WorkspacePage, error) {
	s.reads.Add(1)
	return s.port.PageWorkspaces(ctx, q, cursor, limit)
}

func (s *workspaceNavigationStoreProbe) PageWorkspaceSessions(ctx context.Context, path, query string, cursor hub.SessionCursor, limit int) (hub.SessionPage, error) {
	page, err := s.port.PageWorkspaceSessions(ctx, path, query, cursor, limit)
	if s.childReads.Add(1) == 1 && s.entered != nil {
		close(s.entered)
		select {
		case <-s.release:
		case <-ctx.Done():
			return hub.SessionPage{}, ctx.Err()
		}
		if len(page.Sessions) > 0 {
			page.Sessions[0].Title = "stale child snapshot"
		}
	}
	return page, err
}

func settleWorkspaceNavigation(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		loading := p.navigation.loading || p.settingsScope.loading || p.polling || p.paneBusy || p.sessionLoading || p.busy
		for _, child := range p.navigation.projects {
			loading = loading || child.loading
		}
		if !loading {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("navigation reads did not settle")
}

func createNavigationProject(t *testing.T, service *product.HubService, path string, count int) []hub.Session {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	var sessions []hub.Session
	for i := 0; i < count; i++ {
		s, err := service.Create(t.Context(), fmt.Sprintf("Saved task %02d", i), path)
		if err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, s)
	}
	return sessions
}

func TestWorkspaceNavigationProjectsAreIndependentColdPages(t *testing.T) {
	service, requests := fixture(t)
	root := t.TempDir()
	for i := 0; i < 10; i++ {
		count := 1
		if i == 0 {
			count = 17
		}
		createNavigationProject(t, service, filepath.Join(root, fmt.Sprintf("project-%02d", i)), count)
	}
	probe := &workspaceNavigationStoreProbe{ServiceStore: service.Store, port: service.Store.(hub.WorkspaceNavigationStore)}
	service.Store = probe
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	if probe.reads.Load() != 0 || len(p.sessions) != 0 {
		t.Fatal("Build or constructor read the navigation store")
	}
	p.refreshWorkspaceProjects()
	settleWorkspaceNavigation(t, p, tester)
	if len(p.navigation.page.Items) != 8 || !p.navigation.page.HasMore || len(p.sessions) != 0 {
		t.Fatal("project index was derived from the recent page or lost its cursor", p.navigation.page)
	}
	path := p.navigation.page.Items[0].Path
	p.toggleWorkspaceProject(path)
	settleWorkspaceNavigation(t, p, tester)
	child := p.navigation.projects[path]
	if !child.open || len(child.page.Sessions) != 16 || !child.page.HasMore {
		t.Fatal("project tasks lost their independent bounded page", child)
	}
	for _, session := range child.page.Sessions {
		if session.Workspace != path {
			t.Fatal("project hierarchy borrowed another workspace", session)
		}
	}
	firstProjectPage, firstChildPage := p.navigation.page, child.page
	p.loadWorkspaceProjectSessions(path, child.page.Next)
	settleWorkspaceNavigation(t, p, tester)
	if len(child.page.Sessions) != 1 || child.page.HasMore || p.navigation.page.Next != firstProjectPage.Next || child.page.Sessions[0].ID == firstChildPage.Sessions[0].ID {
		t.Fatal("child paging replaced the project index or repeated its first page")
	}
	before := probe.reads.Load()
	for range 8 {
		tester.Frame()
	}
	if probe.reads.Load() != before || service.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("rendering caused reads or execution")
	}
}

func TestWorkspaceNavigationRejectsChildReceiptAfterProjectReload(t *testing.T) {
	service, _ := fixture(t)
	path := filepath.Join(t.TempDir(), "real-project")
	createNavigationProject(t, service, path, 1)
	probe := &workspaceNavigationStoreProbe{ServiceStore: service.Store, port: service.Store.(hub.WorkspaceNavigationStore), entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() {
		select {
		case <-probe.release:
		default:
			close(probe.release)
		}
	})
	service.Store = probe
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	p.refreshWorkspaceProjects()
	settleWorkspaceNavigation(t, p, tester)
	path = p.navigation.page.Items[0].Path
	p.toggleWorkspaceProject(path)
	<-probe.entered
	p.refreshWorkspaceProjects()
	settleWorkspaceNavigation(t, p, tester)
	p.toggleWorkspaceProject(path)
	settleWorkspaceNavigation(t, p, tester)
	current := p.navigation.projects[path]
	close(probe.release)
	deadline := time.Now().Add(3 * time.Second)
	for !hasHeadlessUpdates(p) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	tester.Frame()
	if p.navigation.projects[path] != current || len(current.page.Sessions) != 1 || current.page.Sessions[0].Title == "stale child snapshot" {
		t.Fatal("a child receipt from the previous project page replaced the new scope", p.navigation.projects[path] == current, current, p.navigation.problem, probe.childReads.Load())
	}
}

// G2-16: the sidebar 「项目文件」 row shows that project's files in the right
// pane's project files tab in one click. It selects the project's most recent
// task for the tab's branch (or keeps a current task of the same project) and
// never opens the task chooser.
func TestWorkspaceSidebarProjectFilesOpensTheFilesTab(t *testing.T) {
	for _, mode := range []string{"direct", "conversation-tabs"} {
		t.Run(mode, func(t *testing.T) {
			service, requests := fixture(t)
			views, err := product.NewWorkspaceViewsService(service.Store.(hub.WorkspaceViewStore))
			if err != nil {
				t.Fatal(err)
			}
			service.WorkspaceViews = views
			t.Cleanup(func() { _ = views.Close(context.Background()) })
			if mode == "conversation-tabs" {
				// The real application looks the task up among Worktree tabs
				// first; an ordinary project task is not one.
				installRulesWorktreeFixture(t, service)
			}
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			project := filepath.Join(base, "project")
			sessions := createNavigationProject(t, service, project, 2)
			for _, name := range []string{"README.md", "main.go"} {
				if err = os.WriteFile(filepath.Join(project, name), []byte("content of "+name+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			p := NewNativePage(service)
			p.ctx = t.Context()
			tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
			p.refreshWorkspaceProjects()
			settleWorkspaceNavigation(t, p, tester)
			path := p.navigation.page.Items[0].Path
			p.toggleWorkspaceProject(path)
			settleWorkspaceNavigation(t, p, tester)
			child := p.navigation.projects[path]
			if len(child.page.Sessions) != 2 {
				t.Fatal("project did not list both tasks", child.page.Sessions)
			}
			// Sidebar keeps project children focused on conversations only;
			// project files are opened on demand in the right resource pane.
			if _, ok := tester.Find("项目文件"); ok {
				t.Fatal("sidebar should not render a 项目文件 row under expanded projects")
			}
			latest := child.page.Sessions[0]
			older := child.page.Sessions[1]
			filesOpen := func() bool {
				tab := p.workspaceActiveResource()
				return p.workspaceResourcesVisible() && tab != nil && tab.Kind == "files" && !p.resources.loading && resourceFilesCount(p) == 2
			}
			p.openWorkspaceProjectFiles(path, latest.ID)
			settleResource(t, p, tester, filesOpen)
			if p.selected != latest.ID || p.pane != "" || p.settingsScope.destination != "" || tester.HasText("选择任务") {
				t.Fatal("project files went through the task chooser or selected another task", p.selected, latest.ID, p.pane, p.settingsScope.destination)
			}
			if tab := p.workspaceActiveResource(); tab.BranchID != p.detail.Session.ActiveBranchID || tab.Title != "项目文件" {
				t.Fatal("files tab is not bound to the selected task's branch", tab)
			}
			if _, ok := tester.Find("Open resource main.go"); !ok {
				t.Fatal("project files tab does not list the project's files", tester.Texts())
			}

			// A current task of the same project keeps its place; opening files
			// only brings back its files tab in the right pane.
			p.selectSession(older.ID)
			settleWorkspaceNavigation(t, p, tester)
			settleResource(t, p, tester, p.workspaceNavigationDetailReady)
			p.openWorkspaceProjectFiles(path, older.ID)
			settleResource(t, p, tester, filesOpen)
			if p.selected != older.ID || p.pane != "" {
				t.Fatal("project files moved away from the current task of the same project", p.selected, older.ID, p.pane)
			}
			for _, s := range sessions {
				if s.ID != latest.ID && s.ID != older.ID {
					t.Fatal("unexpected project task", s.ID)
				}
			}
			if service.Runtime.HasActive() || len(requests) != 0 {
				t.Fatal("opening project files executed")
			}
		})
	}
}

func TestSidebarProjectRowStartsNewTaskInProject(t *testing.T) {
	service, requests := fixture(t)
	project := filepath.Join(t.TempDir(), "alpha-project")
	sessions := createNavigationProject(t, service, project, 1)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	connectionClick(t, tester, "Switch to 编码工作台")
	p.refreshWorkspaceProjects()
	settleWorkspaceNavigation(t, p, tester)
	if len(p.navigation.page.Items) != 1 {
		t.Fatalf("expected 1 saved project, got %+v", p.navigation.page.Items)
	}
	projectPath := p.navigation.page.Items[0].Path
	label := p.navigation.page.Items[0].Name
	if label == "" {
		label = filepath.Base(projectPath)
	}

	// Keep an unsent new-task draft, switch into an existing session and a
	// non-settings pane that still shows the sidebar, then click the project row's "+" action.
	p.model.Draft = "keep home draft"
	p.markWorkspaceDraftEdited()
	p.selectSession(sessions[0].ID)
	settleWorkspaceNavigation(t, p, tester)
	p.pane = "automation-index"
	tester.Frame()

	connectionClick(t, tester, "在此项目新建任务 "+label)
	settleWorkspaceNavigation(t, p, tester)
	if p.selected != "" || p.pane != "" || p.workspace != projectPath || p.model.Draft != "keep home draft" {
		t.Fatalf("project + did not start a draft in the project: selected=%q pane=%q workspace=%q want=%q draft=%q", p.selected, p.pane, p.workspace, projectPath, p.model.Draft)
	}
	if child := p.navigation.projects[projectPath]; child != nil && child.open {
		t.Fatal("clicking project + unexpectedly expanded the project row")
	}

	// Context menu on the project row offers the same action without creating a session.
	p.selectSession(sessions[0].ID)
	p.workspace = ""
	settleWorkspaceNavigation(t, p, tester)
	if err := tester.RightClick(label); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("在此项目新建任务"); err != nil {
		t.Fatal(err)
	}
	settleWorkspaceNavigation(t, p, tester)
	if p.selected != "" || p.workspace != projectPath || p.model.Draft != "keep home draft" {
		t.Fatalf("project context menu did not start a draft in the project: selected=%q workspace=%q want=%q draft=%q", p.selected, p.workspace, projectPath, p.model.Draft)
	}
	list, err := service.Store.ListSessions(t.Context(), 10)
	if err != nil || len(list) != 1 || service.Runtime.HasActive() || len(requests) != 0 {
		t.Fatalf("starting a project draft created a session or ran work: sessions=%d active=%v reqs=%d err=%v", len(list), service.Runtime.HasActive(), len(requests), err)
	}
}
