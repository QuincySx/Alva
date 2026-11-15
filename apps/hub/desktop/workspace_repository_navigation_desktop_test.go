// INPUT: Gated, counted approved-Git fixture with real temporary SQLite and native Kit sidebar controls.
// OUTPUT: No-I/O disclosure, stable read receipts, explicit new-path acceptance and retry regressions.
// POS: [L7 Hub UI tests] View snapshots never grant execution or mutate persisted sessions; no user Git or accounts.
//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

type repositoryReadResult struct {
	trees []hub.DeveloperWorktree
	err   error
}
type countedRepositorySource struct {
	root           string
	inspect, lists atomic.Int32
	requests       chan chan repositoryReadResult
}

func (s *countedRepositorySource) InspectDeveloperRepository(context.Context, string) (hub.DeveloperRepositoryIdentity, error) {
	s.inspect.Add(1)
	return hub.DeveloperRepositoryIdentity{Path: s.root, CommonDir: filepath.Join(s.root, ".git")}, nil
}
func (s *countedRepositorySource) ListDeveloperWorktrees(ctx context.Context, _, _ string) ([]hub.DeveloperWorktree, error) {
	s.lists.Add(1)
	reply := make(chan repositoryReadResult, 1)
	select {
	case s.requests <- reply:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case result := <-reply:
		return result.trees, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func repositoryReadFixture(t *testing.T) (*NativePage, *ui.Tester, hub.WorktreeScope, *countedRepositorySource) {
	t.Helper()
	p, tester, scope := movingSidebarFixture(t)
	source := &countedRepositorySource{root: scope.Path, requests: make(chan chan repositoryReadResult, 4)}
	service, err := product.NewDeveloperWorkspacesService(p.Service.Store.(hub.DeveloperRepositoryStore), source)
	if err != nil {
		t.Fatal(err)
	}
	p.Service.DeveloperWorkspaces = service
	t.Cleanup(func() {
		if err := service.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return p, tester, scope, source
}
func repositoryRequest(t *testing.T, s *countedRepositorySource) chan repositoryReadResult {
	t.Helper()
	select {
	case reply := <-s.requests:
		return reply
	case <-time.After(5 * time.Second):
		t.Fatal("Git read was not issued")
		return nil
	}
}
func finishRepositoryRead(t *testing.T, p *NativePage, tester *ui.Tester, reply chan repositoryReadResult, trees []hub.DeveloperWorktree, err error) {
	t.Helper()
	reply <- repositoryReadResult{trees: trees, err: err}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for p.workspaces.navLoading {
		select {
		case apply := <-p.updates:
			apply()
		case <-timer.C:
			t.Fatal("Git read receipt did not settle")
		}
	}
	tester.Frame()
}
func assertRepositoryReads(t *testing.T, s *countedRepositorySource, n int32) {
	t.Helper()
	if s.inspect.Load() != n || s.lists.Load() != n {
		t.Fatalf("unexpected Git reads: inspect=%d list=%d want=%d", s.inspect.Load(), s.lists.Load(), n)
	}
}
func repositoryRowKeys(p *NativePage) []string {
	var keys []string
	for _, row := range p.workspaceDeveloperRows() {
		keys = append(keys, row.key)
	}
	return keys
}
func additionalRepositoryTree(main hub.DeveloperWorktree, name string) hub.DeveloperWorktree {
	main.Path = filepath.Join(main.Path, name)
	main.Name = name
	main.Branch = name
	main.Main = false
	return main
}

func TestWorkspaceRepositoryExpansionUsesCachedSnapshot(t *testing.T) {
	p, tester, scope, source := repositoryReadFixture(t)
	id := scope.RepositoryID
	main := p.workspaces.worktrees[id][0]
	name := p.workspaces.repositories[0].Name
	delete(p.workspaces.worktrees, id)
	p.workspaces.expanded[id] = false
	tester.Frame()
	if err := tester.Click(name); err != nil {
		t.Fatal(err)
	}
	reply := repositoryRequest(t, source)
	if !p.workspaces.expanded[id] || !p.workspaces.navLoading {
		t.Fatal("first click did not disclose while reading")
	}
	p.toggleWorkspaceDeveloperRepository(id)
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main}, nil)
	if p.workspaces.expanded[id] {
		t.Fatal("late first-read receipt reopened collapsed repository")
	}
	for range 12 {
		if err := tester.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	assertRepositoryReads(t, source, 1)
	if p.workspaces.navLoading {
		t.Fatal("cached disclosure started loading")
	}
	// A loaded empty snapshot also counts as cached, even though real Git always has its main worktree.
	p.workspaces.worktrees["cached-empty"] = nil
	p.refreshWorkspaceDeveloperWorktrees(id)
	reply = repositoryRequest(t, source)
	p.toggleWorkspaceDeveloperRepository("cached-empty")
	if !p.workspaces.expanded["cached-empty"] {
		t.Fatal("another repository read blocked a cached disclosure")
	}
	p.toggleWorkspaceDeveloperRepository(id)
	wantOpen := p.workspaces.expanded[id]
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main}, nil)
	if p.workspaces.expanded[id] != wantOpen {
		t.Fatal("refresh owned disclosure state")
	}
	assertRepositoryReads(t, source, 2)
}

func TestWorkspaceRepositoryRefreshRequiresAcceptForNewPaths(t *testing.T) {
	p, tester, scope, source := repositoryReadFixture(t)
	id := scope.RepositoryID
	main := p.workspaces.worktrees[id][0]
	name := p.workspaces.repositories[0].Name
	b, c := additionalRepositoryTree(main, "feature-b"), additionalRepositoryTree(main, "feature-c")
	p.model.Draft = "keep this draft"
	tab := p.workspaces.tabID
	beforeKeys := repositoryRowKeys(p)
	arrowLabel := "Toggle worktree sessions " + id + " " + scope.Path
	initial, ok := tester.Find(arrowLabel)
	if !ok {
		t.Fatal("worktree disclosure missing")
	}
	if err := tester.RightClick(name); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("刷新 Worktree"); err != nil {
		t.Fatal(err)
	}
	reply := repositoryRequest(t, source)
	tester.Frame()
	during, ok := tester.Find(arrowLabel)
	if !ok || during != initial || !reflect.DeepEqual(beforeKeys, repositoryRowKeys(p)) {
		t.Fatal("refresh replaced or moved cached tree", initial, during)
	}
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main, b}, nil)
	if len(p.workspaces.worktrees[id]) != 1 || workspaceDeveloperAddedTrees(p.workspaces.worktrees[id], p.workspaces.pendingWorktrees[id]) != 1 {
		t.Fatal("new path auto-imported or count wrong")
	}
	displayed := slices.Clone(p.workspaces.pendingWorktrees[id])
	p.refreshWorkspaceDeveloperWorktrees(id)
	reply = repositoryRequest(t, source)
	p.acceptWorkspaceDeveloperPending(id, displayed)
	if len(p.workspaces.worktrees[id]) != 1 {
		t.Fatal("accepted a snapshot during refresh")
	}
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main, c}, nil)
	p.acceptWorkspaceDeveloperPending(id, displayed)
	if len(p.workspaces.worktrees[id]) != 1 {
		t.Fatal("old button accepted an undisplayed replacement batch")
	}
	wasOpen := p.workspaces.expanded[id]
	saveSessionScreenshot(t, tester, "repository-new-worktree.png")
	if err := tester.Click("显示新增的 1 个 Worktree"); err != nil {
		t.Fatal(err)
	}
	got := p.workspaces.worktrees[id]
	if len(got) != 2 || got[1].Path != c.Path || p.workspaces.expanded[id] != wasOpen {
		t.Fatal("new-path button also toggled parent or accepted wrong batch", got)
	}
	if p.workspaces.scope != scope || p.workspaces.tabID != tab || p.model.Draft != "keep this draft" || p.Service.Runtime.HasActive() {
		t.Fatal("view acceptance changed active conversation or executed")
	}
	assertRepositoryReads(t, source, 2)
	p.refreshWorkspaceDeveloperWorktrees(id)
	reply = repositoryRequest(t, source)
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main, b}, nil)
	if len(p.workspaces.pendingWorktrees[id]) != 2 {
		t.Fatal("later added path was not offered")
	}
	p.refreshWorkspaceDeveloperWorktrees(id)
	reply = repositoryRequest(t, source)
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main}, nil)
	if len(p.workspaces.pendingWorktrees[id]) != 0 || len(p.workspaces.worktrees[id]) != 1 {
		t.Fatal("latest refresh left obsolete pending paths")
	}
}

func TestWorkspaceRepositoryFailedReadsKeepViewAndRequireExplicitRetry(t *testing.T) {
	p, tester, scope, source := repositoryReadFixture(t)
	id := scope.RepositoryID
	main := p.workspaces.worktrees[id][0]
	before := repositoryRowKeys(p)
	p.refreshWorkspaceDeveloperWorktrees(id)
	reply := repositoryRequest(t, source)
	finishRepositoryRead(t, p, tester, reply, nil, errors.New("Git unavailable"))
	if !reflect.DeepEqual(before, repositoryRowKeys(p)) || len(p.workspaces.worktrees[id]) != 1 || p.workspaces.navProblems[id] == "" {
		t.Fatal("failed refresh replaced cached rows or lost its error")
	}
	for range 10 {
		p.toggleWorkspaceDeveloperRepository(id)
	}
	assertRepositoryReads(t, source, 1)
	p.refreshWorkspaceDeveloperWorktrees(id)
	reply = repositoryRequest(t, source)
	b := additionalRepositoryTree(main, "feature-b")
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main, b}, nil)
	pending := slices.Clone(p.workspaces.pendingWorktrees[id])
	p.refreshWorkspaceDeveloperWorktrees(id)
	reply = repositoryRequest(t, source)
	finishRepositoryRead(t, p, tester, reply, nil, errors.New("Git still unavailable"))
	if !slices.Equal(pending, p.workspaces.pendingWorktrees[id]) {
		t.Fatal("failed refresh discarded last good pending snapshot")
	}
	// A failed cold load is retried explicitly, never on ordinary collapse/reopen.
	delete(p.workspaces.worktrees, id)
	delete(p.workspaces.navAttempted, id)
	p.workspaces.expanded[id] = false
	p.toggleWorkspaceDeveloperRepository(id)
	reply = repositoryRequest(t, source)
	finishRepositoryRead(t, p, tester, reply, nil, errors.New("first read failed"))
	for range 10 {
		p.toggleWorkspaceDeveloperRepository(id)
	}
	assertRepositoryReads(t, source, 4)
	if p.workspaces.navLoading {
		t.Fatal("failed cold load retried from disclosure")
	}
	p.refreshWorkspaceDeveloperWorktrees(id)
	reply = repositoryRequest(t, source)
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main}, nil)
	if len(p.workspaces.worktrees[id]) != 1 || p.workspaces.navProblems[id] != "" {
		t.Fatal("explicit retry did not recover")
	}
	assertRepositoryReads(t, source, 5)
}

func TestWorkspaceRepositoryIndexRefreshCannotSupersedeColdWorktreeRead(t *testing.T) {
	p, tester, scope, source := repositoryReadFixture(t)
	id := scope.RepositoryID
	main := p.workspaces.worktrees[id][0]
	delete(p.workspaces.worktrees, id)
	p.workspaces.expanded[id] = false
	p.toggleWorkspaceDeveloperRepository(id)
	reply := repositoryRequest(t, source)
	p.refreshWorkspaceDeveloperRepositories()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for p.workspaces.repositoriesLoading {
		select {
		case apply := <-p.updates:
			apply()
		case <-timer.C:
			t.Fatal("repository index did not settle")
		}
	}
	if !p.workspaces.navLoading {
		t.Fatal("repository index consumed independent worktree loading")
	}
	finishRepositoryRead(t, p, tester, reply, []hub.DeveloperWorktree{main}, nil)
	if len(p.workspaces.worktrees[id]) != 1 || !p.workspaces.expanded[id] || p.workspaces.navProblems[id] != "" {
		t.Fatal("index refresh discarded the only successful cold read")
	}
	p.toggleWorkspaceDeveloperRepository(id)
	p.toggleWorkspaceDeveloperRepository(id)
	assertRepositoryReads(t, source, 1)
}
