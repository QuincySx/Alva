// INPUT: Real product SQLite, explicit fake Git facts and actual headless MyGo controls.
// OUTPUT: Cold draft isolation/reopen, atomic first-Send retries and archive-without-Stop regressions.
// POS: [L7 Hub UI tests] No real Git discovery, external model accounts or user data are used.
//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type workspaceDeveloperSourceFixture struct{ root string }

func (s workspaceDeveloperSourceFixture) InspectDeveloperRepository(context.Context, string) (hub.DeveloperRepositoryIdentity, error) {
	return hub.DeveloperRepositoryIdentity{Path: s.root, CommonDir: filepath.Join(s.root, ".git")}, nil
}
func (s workspaceDeveloperSourceFixture) ListDeveloperWorktrees(_ context.Context, id, _ string) ([]hub.DeveloperWorktree, error) {
	return []hub.DeveloperWorktree{{RepositoryID: id, Path: s.root, Name: filepath.Base(s.root), Branch: "main", Head: strings.Repeat("a", 40), Main: true}}, nil
}

func installWorkspaceDeveloperFixture(t *testing.T, service *product.HubService) hub.WorktreeScope {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "alva-worktree-fixture")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	workspaces, err := product.NewDeveloperWorkspacesService(service.Store.(hub.DeveloperRepositoryStore), workspaceDeveloperSourceFixture{root: root})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := workspaces.Import(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	tabs, err := product.NewConversationTabsService(service.Store.(hub.ConversationTabStore), service.DefaultTarget, service.ComposerDrafts, workspaces)
	if err != nil {
		t.Fatal(err)
	}
	service.DeveloperWorkspaces, service.ConversationTabs = workspaces, tabs
	t.Cleanup(func() { _ = tabs.Close(context.Background()); _ = workspaces.Close(context.Background()) })
	return hub.WorktreeScope{RepositoryID: repo.ID, Path: root}
}

func awaitWorkspaceDeveloper(t *testing.T, p *NativePage, tester *ui.Tester, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		p.observeWorkspaceDraft()
		if done() {
			return
		}
		p.poll()
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("developer flow did not settle: tab=%s session=%s loading=%v busy=%v draft=%q problem=%s", p.workspaces.tabID, p.selected, p.workspaces.loading, p.busy, p.model.Draft, p.problem)
}

func newWorkspaceDeveloperTab(t *testing.T, p *NativePage, tester *ui.Tester) string {
	t.Helper()
	previous := p.workspaces.tabID
	if err := tester.Click("New worktree conversation"); err != nil {
		t.Fatal(err)
	}
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.busy && p.workspaces.tabID != "" && p.workspaces.tabID != previous && p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known
	})
	return p.workspaces.tabID
}

func TestWorkspaceDeveloperDraftTabsRestoreAndKeepNormalHomeSeparate(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	p.model.Draft = "ordinary home remains separate"
	p.markWorkspaceDraftEdited()
	p.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.scope == scope })
	p.refreshWorkspaceNavigation()
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.navLoading && len(p.workspaces.repositories) == 1 })
	p.toggleWorkspaceDeveloperRepository(scope.RepositoryID)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.navLoading && len(p.workspaces.worktrees[scope.RepositoryID]) == 1 })
	if !tester.HasText("alva-worktree-fixture") || !tester.HasText("main") {
		t.Fatal("repository/worktree navigation not rendered")
	}
	if p.model.Draft != "" {
		t.Fatal("empty worktree borrowed ordinary home")
	}
	a := newWorkspaceDeveloperTab(t, p, tester)
	p.model.Draft = "draft A"
	p.acceptWorkspaceHomePermission(hub.PermissionAuto)
	p.markWorkspaceDraftEdited()
	file, err := service.CaptureComposerText(t.Context(), p.workspaceComposerDraftScope(), strings.Repeat("A reference\n", 4000))
	if err != nil {
		t.Fatal(err)
	}
	p.retainWorkspaceComposerFiles("", []hub.ComposerFile{file})
	p.markWorkspaceDraftEdited()
	p.flushWorkspaceDraft()
	awaitWorkspaceDraft(t, p, tester, func() bool { e := p.workspaceDraftEntry(p.workspaceComposerDraftScope()); return !e.dirty && !e.saving })
	b := newWorkspaceDeveloperTab(t, p, tester)
	if p.model.Draft != "" || len(p.composerFiles[""]) != 0 || p.workspacePermissionPolicy() != hub.PermissionAsk {
		t.Fatal("new Tab borrowed A")
	}
	p.model.Draft = "draft B"
	p.composer.target = service.DefaultTarget
	p.composer.target.ModelID = "saved-other-model"
	p.planModes[""] = true
	p.markWorkspaceDraftEdited()
	p.flushWorkspaceDraft()
	awaitWorkspaceDraft(t, p, tester, func() bool { e := p.workspaceDraftEntry(p.workspaceComposerDraftScope()); return !e.dirty && !e.saving })
	if err = tester.Click("Select conversation " + a); err != nil {
		t.Fatal(err)
	}
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.busy && p.workspaces.tabID == a && p.model.Draft == "draft A" })
	if len(p.composerFiles[""]) != 1 || p.composerFiles[""][0].ID != file.ID || p.workspacePermissionPolicy() != hub.PermissionAuto || p.workspacePlanEnabled() {
		t.Fatal("A lost its attachments/options")
	}
	if header, ok := tester.Find("Workspace header"); !ok || header.H != 36 {
		t.Fatal("tabs added another title row", header)
	}
	if tab, ok := tester.Find("Select conversation " + a); !ok || tab.H != 28 {
		t.Fatal("tab density differs", tab)
	}
	renderDensityReview(t, tester, "worktree-tabs.png")
	p.mutateWorkspaceConversationTabs(func(tabs *hub.ConversationTabSet) error {
		tabs.Tabs[0].Title = strings.Repeat("一个很长的会话标题", 10)
		return nil
	})
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.busy && len(p.workspaces.tabs.Tabs[0].Title) > 100 })
	selectBox, selectOK := tester.Find("Select conversation " + a)
	closeBox, closeOK := tester.Find("Archive conversation " + a)
	if !selectOK || !closeOK || selectBox.X+selectBox.W > closeBox.X || closeBox.W != 16 || closeBox.H != 28 {
		t.Fatal("long title displaced close", selectBox, closeBox)
	}
	renderDensityReview(t, tester, "worktree-tabs-long.png")
	generation := p.generation
	p.closeWorkspaceConversationTab(b)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.busy && p.workspaces.tabs.Tabs[1].Archived })
	if p.workspaces.tabID != a || p.generation != generation || p.model.Draft != "draft A" {
		t.Fatal("closing an inactive tab reset the active view")
	}
	// A new window has no page-local draft entries or transient staging cache.
	reopened := NewNativePage(service)
	reopenedTester := ui.NewTester(workspaceStaticView(reopened), 1440, 960)
	reopened.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, reopened, reopenedTester, func() bool { return !reopened.workspaces.loading && reopened.model.Draft == "draft A" })
	if e := reopened.workspaceDraftEntry(reopened.workspaceComposerDraftScope()); e.conflict || len(reopened.composerFiles[""]) != 1 || reopened.workspacePermissionPolicy() != hub.PermissionAuto {
		t.Fatal("cold reopen failed", e.problem)
	}
	reopened.selectWorkspaceConversationTab(b)
	awaitWorkspaceDeveloper(t, reopened, reopenedTester, func() bool { return !reopened.busy && reopened.model.Draft == "draft B" })
	if !reopened.workspacePlanEnabled() || reopened.workspaceComposerTarget().ModelID != "saved-other-model" || len(reopened.composerFiles[""]) != 0 {
		t.Fatal("B did not restore independent options")
	}
	reopened.closeWorkspaceConversationTab(a)
	awaitWorkspaceDeveloper(t, reopened, reopenedTester, func() bool { return !reopened.busy && reopened.workspaces.tabs.Tabs[0].Archived })
	reopened.closeWorkspaceConversationTab(b)
	awaitWorkspaceDeveloper(t, reopened, reopenedTester, func() bool { return !reopened.busy && reopened.workspaces.tabID == "" })
	if reopened.model.Draft != "" || len(reopened.composerFiles[""]) != 0 || reopened.workspaceComposerSendProblem() == "" {
		t.Fatal("last close exposed ordinary home")
	}
	p.startWorkspaceTask()
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return p.workspaces.scope.RepositoryID == "" && p.model.Draft == "ordinary home remains separate"
	})
	sessions, err := service.Conversations.Page(t.Context(), "", hub.SessionCursor{}, 8)
	if err != nil || len(sessions.Sessions) != 0 || service.Runtime.HasActive() {
		t.Fatal("draft navigation executed or created session", err)
	}
}

func TestWorkspaceDeveloperFirstSendRetainsOneIdentityAfterAdmissionFailure(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.scope == scope })
	tabID := newWorkspaceDeveloperTab(t, p, tester)
	p.model.Draft = "a distinguishable retained conversation"
	p.markWorkspaceDraftEdited()
	if err := service.Runtime.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.sendWorkspaceDraft()
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return p.selected != "" && !p.busy && !p.polling && p.problem != "" })
	id := p.selected
	if !p.workspaceDeveloperOwns(id) || p.model.Draft != "a distinguishable retained conversation" || p.workspaces.tabs.Tabs[0].Title != product.SessionTitle("", "a distinguishable retained conversation") {
		t.Fatal("first Send lost tab, title or draft")
	}
	p.sendWorkspaceDraft()
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.busy && !p.polling && p.problem != "" })
	page, err := service.Conversations.Page(t.Context(), "", hub.SessionCursor{}, 8)
	if err != nil || len(page.Sessions) != 1 || p.selected != id || p.workspaces.tabID != tabID {
		t.Fatal("retry duplicated identity", page, err)
	}
	ordinary, err := service.Conversations.NavigationPage(t.Context(), "", hub.SessionCursor{}, 8)
	if err != nil || len(ordinary.Sessions) != 0 {
		t.Fatal("Tab leaked into ordinary navigation", ordinary, err)
	}
}

func TestWorkspaceDeveloperArchiveKeepsPendingExecutionAndSearchRestoresTab(t *testing.T) {
	service := durableWorkspaceService(t)
	target := service.DefaultTarget
	target.EngineID = "worktree-interaction-fixture"
	service.Targets = append(service.Targets, target)
	e := &workspaceInteractionEngine{ready: make(chan struct{}), resolved: make(chan string, 2), answers: make(chan engine.UserInputResponse, 1)}
	if err := service.Runtime.Register(target.EngineID, e); err != nil {
		t.Fatal(err)
	}
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	p.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.scope == scope })
	tabID := newWorkspaceDeveloperTab(t, p, tester)
	p.model.Draft = "本地演示归档保留执行"
	p.composer.target = target
	p.markWorkspaceDraftEdited()
	p.sendWorkspaceDraft()
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		if p.selected == "" || p.busy {
			return false
		}
		pending, e := service.PendingEngineInteractions(t.Context(), p.selected)
		return e == nil && len(pending) > 0 && service.Runtime.HasActive()
	})
	id := p.selected
	branch, err := product.ActiveBranch(p.detail)
	if err != nil || branch.Target.EngineID != target.EngineID {
		t.Fatal("first Send used the default instead of selected target", branch, err)
	}
	p.closeWorkspaceConversationTab(tabID)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.busy && p.workspaces.tabID == "" })
	if !service.Runtime.HasActive() {
		t.Fatal("archive stopped pending execution")
	}
	global, err := service.Conversations.Page(t.Context(), "本地演示归档", hub.SessionCursor{}, 8)
	if err != nil || len(global.Sessions) != 1 || global.Sessions[0].ID != id {
		t.Fatal("search lost archived run", global, err)
	}
	p.navigateWorkspaceConversation(id)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.workspaces.loading && p.selected == id && p.workspaces.tabID == tabID && p.detail.Session.ID == id
	})
	if !service.Runtime.HasActive() || p.workspaces.tabs.Tabs[0].Archived {
		t.Fatal("explicit find did not restore original view")
	}
	pending, err := service.PendingEngineInteractions(t.Context(), id)
	if err != nil || len(pending) == 0 {
		t.Fatal("restored run lost original pending request", err)
	}
	for _, request := range pending {
		if request.Event.Kind == engine.PermissionRequest {
			err = service.RespondEnginePermission(t.Context(), id, request.Handle, true)
		} else {
			err = service.RespondEngineUserInput(t.Context(), id, request.Handle, engine.UserInputResponse{Answers: map[string][]string{"color": {"Blue"}, "secret": {"fixture answer"}}})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !service.Runtime.HasActive() && !p.polling })
}

func createWorkspaceDeveloperSession(t *testing.T, service *product.HubService, scope hub.WorktreeScope, id string) hub.ConversationTabAdmission {
	t.Helper()
	now := time.Now().UnixMilli()
	tab := hub.ConversationTab{ID: id, DraftID: hub.ConversationTabDraftID(id), Title: "新会话", CreatedAt: now, SelectedAt: now}
	tabs, err := service.ConversationTabs.Save(t.Context(), hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{tab}, ActiveTabID: id}, 0)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.ComposerDrafts.Save(t.Context(), hub.ComposerDraft{Scope: hub.ComposerDraftScope{Kind: "home", ID: tab.DraftID}, Text: "bound without execution"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := service.ConversationTabs.CreateFirstSession(t.Context(), draft, "Bound conversation", scope, id, tabs.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return admission
}

func TestWorkspaceDeveloperDeletedBindingsDoNotAppearInHistory(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	bound := createWorkspaceDeveloperSession(t, service, scope, "deleted-view")
	if err := service.Conversations.Delete(t.Context(), bound.Session.ID); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.scope == scope })
	if len(p.workspaces.tabs.Tabs) != 1 || !p.workspaces.tabs.Tabs[0].Unavailable {
		t.Fatal("deleted identity was lost or not projected")
	}
	if err := tester.Click("Find worktree conversation"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if _, shown := tester.Find("Restore conversation deleted-view"); shown {
		t.Fatal("deleted session offered a restore action")
	}
	if !tester.HasText("没有匹配的会话") {
		t.Fatal("deleted history did not render empty")
	}
	if service.Runtime.HasActive() {
		t.Fatal("history restored execution")
	}
}

type workspaceDeveloperLookupGate struct {
	hub.ConversationTabStore
	owners           hub.ConversationTabOwnerStore
	entered, release chan struct{}
}

func (s workspaceDeveloperLookupGate) ConversationTabForSession(ctx context.Context, id string) (hub.WorktreeScope, hub.ConversationTab, error) {
	close(s.entered)
	select {
	case <-s.release:
	case <-ctx.Done():
		return hub.WorktreeScope{}, hub.ConversationTab{}, ctx.Err()
	}
	return s.owners.ConversationTabForSession(ctx, id)
}

func TestWorkspaceDeveloperResourceWindowWaitsForOwnerNavigation(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	bound := createWorkspaceDeveloperSession(t, service, scope, "resource-owner")
	gate := workspaceDeveloperLookupGate{ConversationTabStore: service.Store.(hub.ConversationTabStore), owners: service.Store.(hub.ConversationTabOwnerStore), entered: make(chan struct{}), release: make(chan struct{})}
	owner, err := product.NewConversationTabsService(gate, service.DefaultTarget, service.ComposerDrafts, service.DeveloperWorkspaces)
	if err != nil {
		t.Fatal(err)
	}
	service.ConversationTabs = owner
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	windows := &nativeWindows{pages: map[*NativePage]struct{}{p: {}}}
	tab := hub.WorkspaceTab{ID: "tasks", Kind: "tasks", Title: "任务"}
	windows.prepareResourceWindow(p, nil, bound.Session.ID, tab)
	awaitWorkspaceAdmissionBoundary(t, tester, gate.entered)
	if p.resources.popout != "" || windows.resourceKeys[p] == "" {
		t.Fatal("popout was installed before navigation or not reserved")
	}
	close(gate.release)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.workspaces.loading && p.selected == bound.Session.ID && p.resources.popout != ""
	})
	if p.resources.popout != bound.Session.ID+"\x00tasks" || p.workspaces.tabID != "resource-owner" || p.returnResourceWindow == nil {
		t.Fatal("navigation cleared the resource window identity")
	}
	if windows.resourceKeys[p] != "" {
		t.Fatal("completed owner navigation retained its reservation")
	}
	windows.resourceKeys[p] = "cancelled-pending-window"
	p.workspaces.loading = true
	if windows.pendingResourceKey(p) == "" {
		t.Fatal("pending navigation lost deduplication")
	}
	p.workspaces.loading = false
	if windows.pendingResourceKey(p) != "" || windows.resourceKeys[p] != "" {
		t.Fatal("failed/cancelled navigation retained a live reservation")
	}
}

func TestWorkspaceDeveloperExplicitImportDialog(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if err := tester.Click("Add project"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("Git 仓库…"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if _, shown := tester.Find("Import repository dialog"); !shown {
		t.Fatal("import dialog did not open")
	}
	p.workspaces.importPath = "relative/path"
	p.confirmWorkspaceDeveloperImport()
	tester.Frame()
	if p.workspaces.importProblem == "" || p.busy || !p.workspaces.importOpen {
		t.Fatal("relative path did not retain editable dialog")
	}
	if err := tester.Click("Repository path"); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type(scope.Path)
	if err := tester.Click("Import repository"); err != nil {
		t.Fatal(err)
	}
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.busy && !p.workspaces.importOpen && !p.workspaces.navLoading && len(p.workspaces.repositories) == 1
	})
	if !p.workspaces.expanded[scope.RepositoryID] || len(p.workspaces.worktrees[scope.RepositoryID]) != 1 || service.Runtime.HasActive() {
		t.Fatal("import did not publish real navigation or executed")
	}
	page, err := service.Conversations.Page(t.Context(), "", hub.SessionCursor{}, 8)
	if err != nil || len(page.Sessions) != 0 {
		t.Fatal("import created session", page, err)
	}
}
