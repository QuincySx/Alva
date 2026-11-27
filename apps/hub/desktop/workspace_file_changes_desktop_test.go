// INPUT: Temporary Git repositories, shared Git review and workspace services, and the Hub desktop test fixture.
// OUTPUT: Regressions for staged and unstaged diff, editing an already-modified file, untracked and removed files, and clean/restored pins.
// POS: [L7 Hub UI tests] Exercise live, read-only Git observation without a native window or user repository.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func observeFileGit(t *testing.T, p *NativePage, tester *ui.Tester, done func() bool) {
	t.Helper()
	settleGit(t, tester, func() bool {
		p.pollWorkspaceFileChanges()
		return done()
	})
}

func TestWorkspaceFileLiveGitShowsBothSidesAndDetectsEditsWhileModified(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	settleGit(t, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	branch := p.detail.Session.ActiveBranchID
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "项目文件", BranchID: branch})
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.statusReady })

	const head = "first line\nsecond line\nthird line\n"
	const staged = "staged content\n"
	const unstaged = "local edit one\n"
	const edited = "local edit two\n"
	f.write(t, "tracked.txt", staged)
	f.git(t, "add", "--", "tracked.txt")
	f.write(t, "tracked.txt", unstaged)
	if err := os.Mkdir(filepath.Join(f.repo, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	f.write(t, "docs/new.md", "# New\n")

	observeFileGit(t, p, tester, func() bool {
		return p.workspaceFileChange("tracked.txt", false).Badge == "M" &&
			p.workspaceFileChange("docs", true).Badge == "M" &&
			p.workspaceFileChange("docs/new.md", false).Badge == "U"
	})
	tree := p.workspaceActiveFileTree()
	p.selectWorkspaceTreeFile(p.workspaceActiveResource(), tree, "docs/new.md", false)
	p.toggleWorkspaceFileDiff()
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.loaded })
	if diff := p.resources.fileChanges.diff.value; diff.Path != "docs/new.md" || diff.Old != "" || diff.New != "# New\n" {
		t.Fatalf("untracked diff = %+v", diff)
	}

	tab, err := p.Service.WorkspaceFileTab(t.Context(), f.session.ID, "tracked.txt")
	if err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceResource(tab)
	if p.workspaceFileDiffOpen() {
		t.Fatal("normal pinned file opens in Git diff")
	}
	tester.Frame()
	connectionClick(t, tester, "查看改动")
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.loaded })
	if diff := p.resources.fileChanges.diff.value; diff.Side != hub.GitDiffUnstaged || diff.Old != staged || diff.New != unstaged {
		t.Fatalf("unstaged diff = %+v", diff)
	}
	requireTexts(t, tester, "已暂存", "未暂存", "返回文件")
	hoverGitControl(t, tester, "未暂存")
	requireTexts(t, tester, "当前差异 · 未暂存 · 比较暂存区与工作区")

	// No status-letter transition or explicit refresh accompanies the edit.
	f.write(t, "tracked.txt", edited)
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.value.New == edited })
	if change := p.workspaceFileChange("tracked.txt", false); change.Badge != "M" ||
		!strings.Contains(change.Label, "已暂存") || !strings.Contains(change.Label, "未暂存") {
		t.Fatalf("changed pin status = %+v", change)
	}

	connectionClick(t, tester, "已暂存")
	observeFileGit(t, p, tester, func() bool {
		diff := p.resources.fileChanges.diff
		return diff.loaded && diff.value.Side == hub.GitDiffStaged
	})
	if diff := p.resources.fileChanges.diff.value; diff.Old != head || diff.New != staged {
		t.Fatalf("staged diff = %+v", diff)
	}
	hoverGitControl(t, tester, "已暂存")
	requireTexts(t, tester, "当前差异 · 已暂存 · 比较 HEAD 与暂存区")
	if status := f.git(t, "status", "--porcelain", "--", "tracked.txt"); status != "MM tracked.txt" {
		t.Fatalf("read-only observation changed the worktree/index: %q", status)
	}
	connectionClick(t, tester, "返回文件")
	if p.workspaceFileDiffOpen() {
		t.Fatal("return to the file kept the diff open")
	}
	connectionClick(t, tester, "查看改动")

	f.write(t, "tracked.txt", head)
	f.git(t, "add", "--", "tracked.txt")
	observeFileGit(t, p, tester, func() bool {
		return !p.workspaceFileDiffOpen() && p.workspaceFileChange("tracked.txt", false).Badge == ""
	})
	if p.workspaceActiveFilePreview() == nil || p.workspaceActiveFilePreview().File.Path != "tracked.txt" {
		t.Fatal("return to clean file lost the active pin")
	}
}

func TestWorkspaceFileDiffNavigationStaysWithinTheCurrentSide(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	const file = "changes.go"
	lines := make([]string, 90)
	for i := range lines {
		lines[i] = fmt.Sprintf("// Original line %d", i)
	}
	writeLines := func() { f.write(t, file, strings.Join(lines, "\n")+"\n") }
	writeLines()
	f.git(t, "add", "--", file)
	f.git(t, "commit", "-m", "add diff navigation fixture")
	lines[6] = "// One staged change"
	writeLines()
	f.git(t, "add", "--", file)
	lines[25], lines[70] = "// First unstaged change", "// Second unstaged change"
	writeLines()

	p := f.p
	tester := ui.NewTester(workspaceStaticView(p), 960, 680)
	settleGit(t, tester, func() bool { return p.workspaceResourceSession() != nil && p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 3 })
	connectionClick(t, tester, "Open resource "+file)
	observeFileGit(t, p, tester, func() bool { return p.resources.page.Body.Title == file && p.workspaceFileChange(file, false).CanDiff })
	connectionClick(t, tester, "查看改动")
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.hunkCount == 2 })
	assertHunk := func(position string, index int) {
		t.Helper()
		view := p.resources.fileChanges.diff.view
		current, _ := view.CurrentHunk()
		nav, navOK := tester.Find("File diff navigation")
		body, bodyOK := tester.Find("Resource diff contents")
		if !tester.HasText(position) || current != index || !navOK || !bodyOK || nav.X != body.X || nav.W != body.W || nav.Y+nav.H > body.Y {
			t.Fatal("the hunk indicator, caret or toolbar no longer matches the shown comparison", position, current, nav, body)
		}
	}
	assertHunk("1/2", 0)
	_ = tester.Click("上一处改动")
	assertHunk("1/2", 0)
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-file-diff-navigation.png")
	tester.SetDark(true)
	saveChatScreenshot(t, tester, "project-file-diff-navigation-dark.png")
	tester.SetDark(false)
	connectionClick(t, tester, "下一处改动")
	assertHunk("2/2", 1)
	_ = tester.Click("下一处改动")
	assertHunk("2/2", 1)
	connectionClick(t, tester, "上一处改动")
	assertHunk("1/2", 0)

	connectionClick(t, tester, "已暂存")
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.hunkCount == 1 })
	current, inside := p.resources.fileChanges.diff.view.CurrentHunk()
	if _, shown := tester.Find("File diff navigation"); shown || current != 0 || !inside {
		t.Fatal("the only staged hunk should be located directly without navigation", current, inside)
	}
}

func TestWorkspaceFileLiveGitShowsRemovedAndRestoresPin(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	settleGit(t, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	branch := p.detail.Session.ActiveBranchID
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "项目文件", BranchID: branch})

	if err := os.Remove(filepath.Join(f.repo, "tracked.txt")); err != nil {
		t.Fatal(err)
	}
	observeFileGit(t, p, tester, func() bool {
		return slices.Equal(p.workspaceRemovedFiles(), []string{"tracked.txt"})
	})
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "git-file", BranchID: branch, URI: "tracked.txt", Title: "tracked.txt"})
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.loaded })
	diff := p.resources.fileChanges.diff.value
	if diff.Side != hub.GitDiffUnstaged || !strings.HasPrefix(diff.Old, "first line") || diff.New != "" {
		t.Fatalf("deleted file diff = %+v", diff)
	}
	if !p.workspaceFileDiffOpen() || !p.workspaceFileChange("tracked.txt", false).Missing {
		t.Fatal("deleted file pin did not open the deletion")
	}
	connectionClick(t, tester, "文件操作")
	if got := strings.Join(tester.Menu(), "|"); got != "复制路径|复制相对路径" {
		t.Fatal("deleted file fronted unrelated or unavailable actions", got)
	}
	tester.CloseMenu()
	connectionClick(t, tester, "返回文件")
	if p.workspaceFileDiffOpen() || !tester.HasText("无法读取这个文件") {
		t.Fatal("returning to the removed file lost its missing state")
	}
	connectionClick(t, tester, "查看改动")
	f.git(t, "add", "-u", "--", "tracked.txt")
	observeFileGit(t, p, tester, func() bool {
		return p.resources.fileChanges.diff.loaded && p.resources.fileChanges.diff.value.Side == hub.GitDiffStaged
	})
	if diff := p.resources.fileChanges.diff.value; !strings.HasPrefix(diff.Old, "first line") || diff.New != "" {
		t.Fatalf("staged deletion diff = %+v", diff)
	}

	const restored = "first line\nsecond line\nthird line\n"
	f.write(t, "tracked.txt", restored)
	f.git(t, "add", "--", "tracked.txt")
	observeFileGit(t, p, tester, func() bool {
		return len(p.workspaceRemovedFiles()) == 0 && !p.workspaceFileDiffOpen() &&
			p.workspaceFileChange("tracked.txt", false).Badge == ""
	})
	p.pollWorkspaceFile(time.Now())
	settleGit(t, tester, func() bool { return string(p.resources.page.Body.Data) == restored })
	if tab := p.workspaceActiveFilePreview(); tab == nil || workspacePreviewPath(tab) != "tracked.txt" || tab.File != nil ||
		p.resources.code == nil || p.resources.code.Buffer.String() != restored || tester.HasText("查看改动") {
		t.Fatal("restoration lost the pinned path")
	}
}

func TestWorkspaceFilePinStartsDiffWhenCanceledPreviewReadReturns(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	const file = "tracked.txt"
	if err := os.Remove(filepath.Join(f.repo, file)); err != nil {
		t.Fatal(err)
	}
	store := &delayedFileListingStore{
		ServiceStore: p.Service.Store,
		entered:      make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{}),
	}
	review, err := product.NewGitReviewService(store, p.Service.Worktrees)
	if err != nil {
		t.Fatal(err)
	}
	p.Service.GitReview = review
	t.Cleanup(func() { _ = review.Close(context.Background()) })
	defer func() {
		p.stopWorkspaceFileChanges()
		select {
		case <-store.release:
		default:
			close(store.release)
		}
	}()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openWorkspaceFilesForTest(t, p, tester)
	observeFileGit(t, p, tester, func() bool {
		_, row := tester.Find("Open resource " + file)
		return row && p.workspaceFileChange(file, false).Missing && p.resources.fileChanges.statusRead == nil
	})
	connectionClick(t, tester, "Open resource "+file)
	// Hold the old diff read past cancellation, with a fresh status already cached.
	p.resources.fileChanges.after = time.Now().Add(time.Hour)
	store.armed.Store(true)
	p.pollWorkspaceFileChanges()
	select {
	case <-store.entered:
	case <-time.After(time.Second):
		t.Fatal("temporary diff did not start")
	}
	doubleClickWorkspaceFile(t, tester, "Open resource "+file)
	select {
	case <-store.canceled:
	case <-time.After(time.Second):
		t.Fatal("pinning did not cancel the temporary diff")
	}
	if active := p.workspaceActiveResource(); active.Kind != "git-file" || active.URI != file || p.resources.fileChanges.diff.loaded {
		t.Fatal("the pin did not wait for the previous read to finish", active)
	}
	close(store.release)
	settleGit(t, tester, func() bool { return p.resources.fileChanges.diff.loaded })
	diff := p.resources.fileChanges.diff
	if diff.selection.id != p.workspaceActiveResource().ID || !strings.HasPrefix(diff.value.Old, "first line") || diff.value.New != "" {
		t.Fatal("the released slot did not load the pinned deletion", diff)
	}
}

func TestProjectWorkspaceFileChangesScopesNestedPathsAndRenames(t *testing.T) {
	top := t.TempDir()
	files, directories, added, removed := projectWorkspaceFileChanges(filepath.Join(top, "src"), hub.GitReviewStatus{
		Toplevel: top,
		Files: []hub.GitChangedFile{
			{Path: "outside.txt", Unstaged: hub.GitModified},
			{Path: "src-sibling/out.txt", Unstaged: hub.GitModified},
			{Path: "src/dir/after.txt", OrigPath: "src/other/before.txt", Staged: hub.GitRenamed},
			{Path: "src/back.txt", Staged: hub.GitDeleted},
			{Path: "src/back.txt", Unstaged: hub.GitUntracked},
		},
	})
	if len(files) != 3 || !directories["dir"] || !directories["other"] || !slices.Equal(added, []string{"back.txt", "dir/after.txt"}) || !slices.Equal(removed, []string{"other/before.txt"}) {
		t.Fatalf("files=%+v directories=%+v added=%q removed=%q", files, directories, added, removed)
	}
	if file := files["dir/after.txt"]; file.Path != "src/dir/after.txt" || file.OrigPath != "src/other/before.txt" {
		t.Fatalf("rename diff lost its repository paths: %+v", file)
	}
	if file := files["back.txt"]; file.Staged != hub.GitDeleted || file.Unstaged != hub.GitUntracked || workspaceFileGitMissing(file) {
		t.Fatalf("re-created path lost one Git side: %+v", file)
	}
}

func TestWorkspaceFileLiveGitIncludesSelectedPathBeyondCap(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	for i := range hub.MaxGitReviewFiles {
		f.write(t, fmt.Sprintf("many-%04d.txt", i), "untracked\n")
	}
	const selected = "selected.md"
	f.write(t, selected, "# Selected\n")
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	settleGit(t, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "项目文件", BranchID: p.detail.Session.ActiveBranchID})
	observeFileGit(t, p, tester, p.workspaceFileChangesOmitted)
	if !tester.HasText("部分 Git 状态未显示") {
		t.Fatal("project files do not indicate that the Git status list is partial")
	}
	if p.workspaceFileChange(selected, false).Badge != "" {
		t.Fatal("selected path was expected outside the unprioritized status")
	}
	tree := p.workspaceActiveFileTree()
	p.selectWorkspaceTreeFile(p.workspaceActiveResource(), tree, selected, false)
	observeFileGit(t, p, tester, func() bool { return p.workspaceFileChange(selected, false).Badge == "U" })
	p.toggleWorkspaceFileDiff()
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.loaded })
	if diff := p.resources.fileChanges.diff.value; diff.Old != "" || diff.New != "# Selected\n" || !p.workspaceFileChangesOmitted() {
		t.Fatalf("prioritized status diff = %+v, omitted = %t", diff, p.workspaceFileChangesOmitted())
	}
	connectionClick(t, tester, "只看改动")
	settleResource(t, p, tester, func() bool { return tree.onlyChanges && len(tree.matches) == hub.MaxGitReviewFiles })
	if !tester.HasText("部分 Git 状态未显示") || !p.workspaceFileDiffOpen() {
		t.Fatal("the capped changed-files filter lost its coverage warning or the active diff", tester.Texts())
	}
}
