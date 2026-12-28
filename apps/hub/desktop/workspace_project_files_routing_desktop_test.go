//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceProjectFilesRevealTreeInCurrentConversation(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 1200, 780)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.openWorkspaceProjectFiles(session.Workspace, session.ID)
	settleResource(t, p, tester, func() bool { return p.workspaceActiveFileTree() != nil })
	tab, tree := p.workspaceActiveResource(), p.workspaceActiveFileTree()
	p.toggleWorkspaceFileTree(tab, tree)
	p.collapseWorkspaceResources()
	tester.Frame()
	p.openWorkspaceProjectFiles(session.Workspace, session.ID)
	tester.Frame()
	if _, ok := tester.Find("File preview project tree"); !ok || tree.hidden || p.workspaceActiveFileTree() != tree {
		t.Fatal("reopening project files must reveal the existing tree")
	}

	for _, side := range []int{0, -1, 1} {
		terminal := &terminalWorkspace{}
		group := &terminalGroup{active: terminal, side: side}
		p.termDeck.dirs = map[string]*terminalGroup{session.Workspace: group}
		p.setPane("bot")
		p.openWorkspaceProjectFiles(session.Workspace, session.ID)
		if p.pane != "" || p.selected != session.ID || !p.workspaceResourcesVisible() ||
			(side == 0 && group.active != nil) || (side != 0 && group.active != terminal) {
			t.Fatalf("files must leave Bot and a covering terminal, keeping a split terminal, side=%d", side)
		}
	}
}

func TestWorkspaceProjectFilesKeepBoundWorktree(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	bound := createWorkspaceDeveloperSession(t, service, scope, "files-worktree")
	ordinary := createNavigationProject(t, service, scope.Path, 1)[0]
	if err := os.WriteFile(filepath.Join(scope.Path, "worktree.md"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	views, err := product.NewWorkspaceViewsService(service.Store.(hub.WorkspaceViewStore))
	if err != nil {
		t.Fatal(err)
	}
	service.WorkspaceViews = views
	t.Cleanup(func() { _ = views.Close(context.Background()) })
	p := NewNativePage(service)
	p.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.setPane("bot")
	p.openWorkspaceProjectFiles(scope.Path, bound.Session.ID)
	settleResource(t, p, tester, func() bool {
		return p.workspaceNavigationDetailReady() && !p.workspaces.loading
	})
	if p.pane != "" || p.workspaces.scope != scope || p.selected != bound.Session.ID {
		t.Fatal("files opened the wrong task or left the previous pane visible", p.pane, p.selected)
	}
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	if _, ok := tester.Find("Open resource worktree.md"); !ok {
		t.Fatal("worktree file missing")
	}
	p.collapseWorkspaceResources()
	p.openWorkspaceProjectFiles(scope.Path, ordinary.ID)
	if !p.workspaceResourcesVisible() || p.selected != bound.Session.ID || p.workspaces.loading {
		t.Fatal("opening another listing of the same project changed the worktree conversation")
	}
	p.collapseWorkspaceResources()
	p.openWorkspaceProjectFiles(scope.Path, "")
	if !p.workspaceResourcesVisible() || p.workspaceActiveResource().BranchID != p.detail.Session.ActiveBranchID {
		t.Fatal("current worktree is available without a fallback ordinary session")
	}
	// The worktree knows its bound task before Detail arrives. Ignore a
	// sibling task's ID even during that handoff, and wait for the real branch.
	p.collapseWorkspaceResources()
	detail := p.detail
	p.detail = hub.Detail{}
	p.openWorkspaceProjectFiles(scope.Path, ordinary.ID)
	if p.workspaces.loading || p.resources.projectFiles.session != bound.Session.ID || p.workspaceResourcesVisible() {
		t.Fatal("files request switched tasks before the current worktree detail was ready")
	}
	p.detail = detail
	p.acceptWorkspaceNavigationDetail(bound.Session.ID, p.generation)
	if !p.workspaceResourcesVisible() || p.selected != bound.Session.ID {
		t.Fatal("matching worktree detail did not resume files request")
	}

	// A draft has no branch. Opening the bound task's files must leave the
	// draft available, without creating a new task or submitting its text.
	p.newWorkspaceConversationTab()
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.busy && p.selected == "" && p.workspaceDeveloperTab() != nil && p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known
	})
	draft := p.workspaces.tabID
	p.model.Draft = "keep this draft"
	p.markWorkspaceDraftEdited()
	p.openWorkspaceProjectFiles(scope.Path, bound.Session.ID)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return p.selected == bound.Session.ID && p.workspaceResourcesVisible() && resourceFilesCount(p) == 1
	})
	p.openWorkspaceDeveloper(scope, draft, false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.tabID == draft })
	if p.selected != "" || p.model.Draft != "keep this draft" || service.Runtime.HasActive() {
		t.Fatal("project files damaged or submitted the unbound draft")
	}
}
