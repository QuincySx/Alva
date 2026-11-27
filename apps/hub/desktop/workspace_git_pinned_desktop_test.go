// INPUT: A temporary repository, a delayed approved Git review source and the headless workspace.
// OUTPUT: Pinned comparison identity, restore, budget, and stale-read isolation regressions.
// POS: [L7 Hub UI tests] Exercises read-only Git tabs without user files, accounts or OS windows.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceGitPinnedOpensFromARealTreeDoubleClick(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	f.write(t, "tracked.txt", "staged edit\n")
	f.git(t, "add", "--", "tracked.txt")
	f.write(t, "tracked.txt", "working-tree edit\n")
	before := f.revision(t)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openGitTab(t, f, tester)
	settleGit(t, tester, func() bool { return p.git.loaded })
	requireGitReadOnlyControls(t, tester)
	overview := p.workspaceActiveResource().ID
	const row = "Open Git change tracked.txt"
	connectionClick(t, tester, row)
	settleGit(t, tester, func() bool { return p.git.diff.New == "working-tree edit\n" })
	if p.workspaceActiveResource().ID != overview || len(p.workspaceResourceSession().view.Tabs) != 1 {
		t.Fatal("a single tree click opened a durable tab")
	}
	doubleClickWorkspaceFile(t, tester, row)
	settleGit(t, tester, func() bool { return p.resources.gitPinned.loaded })
	active := p.workspaceActiveResource()
	if active.Kind != "git-diff" || active.GitDiff.Path != "tracked.txt" || active.GitDiff.Side != hub.GitDiffUnstaged || p.resources.gitPinned.diff.New != "working-tree edit\n" {
		t.Fatal("a real double-click did not open the chosen comparison", active, p.resources.gitPinned.diff)
	}
	p.activateWorkspaceResource(overview)
	tester.Frame()
	doubleClickWorkspaceFile(t, tester, row)
	if tab := p.workspaceActiveResource(); tab.ID != active.ID || len(p.workspaceResourceSession().view.Tabs) != 2 {
		t.Fatal("another double-click opened a duplicate comparison", tab)
	}
	p.activateWorkspaceResource(overview)
	tester.Frame()
	connectionClick(t, tester, "已暂存")
	settleGit(t, tester, func() bool { return p.git.diff.New == "staged edit\n" })
	doubleClickWorkspaceFile(t, tester, row)
	settleGit(t, tester, func() bool { return p.resources.gitPinned.loaded })
	if tab := p.workspaceActiveResource(); tab.ID == active.ID || tab.GitDiff.Side != hub.GitDiffStaged || len(p.workspaceResourceSession().view.Tabs) != 3 || p.resources.gitPinned.diff.New != "staged edit\n" {
		t.Fatal("double-click lost the preview's selected side", tab, p.resources.gitPinned.diff)
	}
	requireGitReadOnlyControls(t, tester)
	f.requireUnchangedRevision(t, before)
}

func TestWorkspaceGitPinnedComparisonsRestoreAndRefresh(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	f.write(t, "deleted.txt", "original deletion\n")
	f.write(t, "original.txt", "original rename\n")
	f.git(t, "add", "--", "deleted.txt", "original.txt")
	f.git(t, "commit", "-m", "rename and deletion sources")
	f.git(t, "mv", "--", "original.txt", "renamed.txt")
	f.git(t, "rm", "--", "deleted.txt")
	f.write(t, "tracked.txt", "staged\n")
	f.git(t, "add", "--", "tracked.txt")
	f.write(t, "tracked.txt", "worktree\n")
	status := f.git(t, "status", "--porcelain")
	before := f.revision(t)

	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openGitTab(t, f, tester)
	overview := p.workspaceActiveResource().ID
	pin := func(request hub.GitDiffRequest) string {
		t.Helper()
		p.activateWorkspaceResource(overview)
		p.openWorkspaceGitPinned(request)
		settleGit(t, tester, func() bool { return p.resources.gitPinned.loaded })
		active := p.workspaceActiveResource()
		if active.Kind != "git-diff" || active.GitDiff == nil || *active.GitDiff != request || p.resources.gitPinned.problem != "" {
			t.Fatalf("wrong active comparison: %+v, %q", active, p.resources.gitPinned.problem)
		}
		return active.ID
	}
	staged := hub.GitDiffRequest{Path: "tracked.txt", Side: hub.GitDiffStaged}
	unstaged := hub.GitDiffRequest{Path: "tracked.txt", Side: hub.GitDiffUnstaged}
	stagedID := pin(staged)
	if diff := p.resources.gitPinned.diff; diff.Old != "first line\nsecond line\nthird line\n" || diff.New != "staged\n" {
		t.Fatal("staged comparison used the wrong sides", diff)
	}
	unstagedID := pin(unstaged)
	if diff := p.resources.gitPinned.diff; stagedID == unstagedID || diff.Old != "staged\n" || diff.New != "worktree\n" {
		t.Fatal("working-tree comparison reused the staged pin or used the wrong sides", diff)
	}
	if id := pin(staged); id != stagedID || len(p.workspaceResourceSession().view.Tabs) != 3 {
		t.Fatal("opening the same path and side did not focus its existing tab", id)
	}
	pin(hub.GitDiffRequest{Path: "deleted.txt", Side: hub.GitDiffStaged})
	if diff := p.resources.gitPinned.diff; diff.Old != "original deletion\n" || diff.New != "" {
		t.Fatal("deleted file did not compare against an empty side", diff)
	}
	rename := hub.GitDiffRequest{Path: "renamed.txt", OrigPath: "original.txt", Side: hub.GitDiffStaged}
	renameID := pin(rename)
	if diff := p.resources.gitPinned.diff; diff.Old != "original rename\n" || diff.New != diff.Old {
		t.Fatal("renamed file did not use or show its source", diff)
	}
	const renameTip = "renamed.txt · 已暂存 · 原路径 original.txt"
	if tester.HasText(renameTip) {
		t.Fatal("the pinned comparison showed path details outside its tooltip")
	}
	hoverGitControl(t, tester, "Resource path")
	requireTexts(t, tester, renameTip)
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return !s.saving && s.saved == s.changed && s.problem == ""
	})
	reopened := NewNativePage(p.Service)
	reopened.ctx, reopened.selected, reopened.detail = t.Context(), f.session.ID, p.detail
	reopened.selectWorkspaceResources(f.session.ID)
	reopenedTester := resourceTester(reopened, 1240, 850)
	settleGit(t, reopenedTester, func() bool { return reopened.resources.gitPinned.loaded })
	if tab, diff := reopened.workspaceActiveResource(), reopened.resources.gitPinned.diff; tab.ID != renameID || *tab.GitDiff != rename || diff.Old != "original rename\n" {
		t.Fatal("restore lost the owned rename comparison", tab, diff)
	}
	reopened.activateWorkspaceResource(unstagedID)
	settleGit(t, reopenedTester, func() bool { return reopened.resources.gitPinned.loaded })
	f.write(t, "tracked.txt", "new worktree content\n")
	connectionClick(t, reopenedTester, "重新读取差异")
	settleGit(t, reopenedTester, func() bool { return reopened.resources.gitPinned.loaded })
	if diff := reopened.resources.gitPinned.diff; diff.Old != "staged\n" || diff.New != "new worktree content\n" || diff.Side != hub.GitDiffUnstaged {
		t.Fatal("refresh changed sides or kept outdated content", diff)
	}
	f.requireUnchangedRevision(t, before)
	if got := f.git(t, "status", "--porcelain"); got != status {
		t.Fatalf("read-only diff changed index or worktree status: %q, before %q", got, status)
	}
}

func TestWorkspaceGitPinnedReportsBudgetAndStillFocusesAnExistingTab(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openGitTab(t, f, tester)
	overview := p.workspaceActiveResource().ID
	branch := p.detail.Session.ActiveBranchID
	var existing string
	for i := range 11 {
		path := fmt.Sprintf("file-%d.txt", i)
		request := &hub.GitDiffRequest{Path: path, Side: hub.GitDiffUnstaged}
		tab := p.openWorkspaceResourceTab(hub.WorkspaceTab{Kind: "git-diff", BranchID: branch, Title: path, GitDiff: request}, false)
		if i == 0 {
			existing = tab.ID
		}
	}
	p.openWorkspaceGitPinned(hub.GitDiffRequest{Path: "additional.txt", Side: hub.GitDiffUnstaged})
	tester.Frame()
	if p.workspaceActiveResource().ID != overview || len(p.workspaceResourceSession().view.Tabs) != 12 || !tester.HasText("最多打开 12 个资料标签，请先关闭一个。") {
		t.Fatal("the full pane did not keep existing tabs and report the budget")
	}
	p.openWorkspaceGitPinned(hub.GitDiffRequest{Path: "file-0.txt", Side: hub.GitDiffUnstaged})
	if p.workspaceActiveResource().ID != existing || len(p.workspaceResourceSession().view.Tabs) != 12 {
		t.Fatal("a full pane prevented focusing the existing comparison")
	}
}

type delayedGitPinnedRead struct {
	ctx     context.Context
	request hub.GitDiffRequest
	result  chan string
}

type delayedGitPinnedSource struct {
	hub.GitReviewSource
	reads chan delayedGitPinnedRead
	done  <-chan struct{}
}

func (s *delayedGitPinnedSource) GitReviewDiff(ctx context.Context, _ string, request hub.GitDiffRequest) (hub.GitFileDiff, error) {
	read := delayedGitPinnedRead{ctx: ctx, request: request, result: make(chan string, 1)}
	s.reads <- read
	select {
	case value := <-read.result:
		return hub.GitFileDiff{Path: request.Path, Side: request.Side, New: value}, nil
	case <-s.done:
		return hub.GitFileDiff{}, context.Canceled
	}
}

func TestWorkspaceGitPinnedLateReadDoesNotCrossTasks(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	done := make(chan struct{})
	source := &delayedGitPinnedSource{GitReviewSource: p.Service.Worktrees, reads: make(chan delayedGitPinnedRead, 4), done: done}
	original := p.Service.GitReview
	service, err := product.NewGitReviewService(p.Service.Store, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		close(done)
		_ = service.Close(context.Background())
		p.Service.GitReview = original
	})
	p.Service.GitReview = service
	tester := resourceTester(p, 1240, 850)
	settleGit(t, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	request := hub.GitDiffRequest{Path: "tracked.txt", Side: hub.GitDiffStaged}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "git-diff", BranchID: p.detail.Session.ActiveBranchID, Title: request.Path, GitDiff: &request})
	var first delayedGitPinnedRead
	settleGit(t, tester, func() bool {
		select {
		case first = <-source.reads:
			return true
		default:
			return false
		}
	})
	if first.request != request {
		t.Fatal("first read used the wrong request", first.request)
	}

	next, err := p.Service.Create(t.Context(), "Different task, same workspace", f.repo)
	if err != nil {
		t.Fatal(err)
	}
	p.selected = next.ID
	if p.detail, err = p.Service.Store.Detail(t.Context(), next.ID); err != nil {
		t.Fatal(err)
	}
	p.selectWorkspaceResources(next.ID)
	settleGit(t, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	if len(p.workspaceResourceSession().view.Tabs) != 0 || first.ctx.Err() != context.Canceled {
		t.Fatal("task change kept the previous tab or left its read uncancelled")
	}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "git-diff", BranchID: next.ActiveBranchID, Title: request.Path, GitDiff: &request})
	select {
	case <-source.reads:
		t.Fatal("replacement read started before the old owner actually returned")
	default:
	}
	first.result <- "late previous task\n"
	var second delayedGitPinnedRead
	settleGit(t, tester, func() bool {
		select {
		case second = <-source.reads:
			return true
		default:
			return false
		}
	})
	if p.resources.gitPinned.loaded || p.resources.gitPinned.diff.New != "" || second.request != request {
		t.Fatal("late read appeared in the replacement task")
	}
	second.result <- "current task\n"
	settleGit(t, tester, func() bool { return p.resources.gitPinned.loaded })
	if got := p.resources.gitPinned.diff.New; got != "current task\n" {
		t.Fatal("replacement never displayed its own read", got)
	}
	p.closeWorkspaceResource(p.workspaceActiveResource().ID)
	if p.workspaceActiveResource() != nil || p.resources.gitPinned.loaded {
		t.Fatal("closing the active pin kept its loaded content")
	}
}
