// INPUT: Real product SQLite service, an approved Manager over a temporary repository with a temporary HOME, and the headless native window
// OUTPUT: Read-only Git tree, side selection, counts, refresh, and unchanged HEAD/index checks, plus optional PNGs
// POS: [L7 Hub UI test] Never touches a user repository, the user's HOME or global Git configuration; never runs a model
//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/worktree"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// saveGitReviewScreenshot writes a PNG only when ALVA_F7_SCREENSHOT_DIR is set.
func saveGitReviewScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_F7_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

type gitDesktopFixture struct {
	p          *NativePage
	session    hub.Session
	repo, home string
}

func (f gitDesktopFixture) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/usr/bin/git", args...)
	cmd.Dir = f.repo
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + f.home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(args, err, string(data))
	}
	return strings.TrimSpace(string(data))
}

func (f gitDesktopFixture) write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.repo, name), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

// newGitDesktopFixture builds a task whose workspace is a temporary repository.
// git=false leaves Git access disabled; extra is appended to the fixture's
// temporary ~/.gitconfig.
func newGitDesktopFixture(t *testing.T, git bool, extra string) gitDesktopFixture {
	t.Helper()
	s, _ := fixture(t)
	port, ok := s.Store.(hub.WorkspaceViewStore)
	if !ok {
		t.Fatal("fixture workspace view capability missing")
	}
	var err error
	if s.WorkspaceViews, err = product.NewWorkspaceViewsService(port); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.WorkspaceViews.Close(context.Background()) })
	f := gitDesktopFixture{repo: t.TempDir(), home: t.TempDir()}
	config := "[user]\n\tname = Desktop Fixture\n\temail = desktop@example.invalid\n[commit]\n\tgpgsign = false\n" + extra
	if err = os.WriteFile(filepath.Join(f.home, ".gitconfig"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	f.git(t, "init", "--initial-branch=main")
	f.write(t, "tracked.txt", "first line\nsecond line\nthird line\n")
	f.git(t, "add", "--", "tracked.txt")
	f.git(t, "commit", "-m", "fixture base")
	if git {
		manager, err := worktree.New(worktree.Config{GitExecutable: "/usr/bin/git", Root: filepath.Join(t.TempDir(), "managed"), ApprovedHostAccess: true, UserGit: worktree.UserGit{Home: f.home}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = manager.Close(context.Background()) })
		s.Worktrees = manager
		if s.GitReview, err = product.NewGitReviewService(s.Store, manager); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.GitReview.Close(context.Background()) })
	}
	if f.session, err = s.Create(t.Context(), "Git 审阅任务", f.repo); err != nil {
		t.Fatal(err)
	}
	f.p = NewNativePage(s)
	f.p.ctx = t.Context()
	f.p.selected = f.session.ID
	if f.p.detail, err = s.Store.Detail(t.Context(), f.session.ID); err != nil {
		t.Fatal(err)
	}
	f.p.applyDetail()
	f.p.acceptWorkspaceNavigationDetail(f.session.ID, f.p.generation)
	f.p.selectWorkspaceResources(f.session.ID)
	return f
}

func settleGit(t *testing.T, tester *ui.Tester, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if done() {
			tester.Frame()
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("Git view did not settle: %q", tester.Texts())
}

func openGitTab(t *testing.T, f gitDesktopFixture, tester *ui.Tester) {
	t.Helper()
	settleGit(t, tester, func() bool { s := f.p.workspaceResourceSession(); return s != nil && s.loaded })
	if err := tester.Click("Open resource workspace"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Open resource tab"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("Git 改动"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tab := f.p.workspaceActiveResource(); tab == nil || tab.Kind != "git" {
		t.Fatal("menu did not open the Git tab", tab)
	}
}

func hoverGitControl(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	box, found := tester.Find(label)
	if !found {
		t.Fatalf("Git control %q is absent", label)
	}
	tester.Move(0, 0)
	tester.Move(box.X+box.W/2, box.Y+box.H/2)
	tester.Advance(time.Second)
}

func requireGitReadOnlyControls(t *testing.T, tester *ui.Tester) {
	t.Helper()
	for _, node := range tester.AccessAll() {
		switch node.Name {
		case "全部暂存", "提交", "提交不可用", "取消提交", "提交说明", "Git commit", "Git commit entry":
			t.Fatalf("read-only Git review exposes %q", node.Name)
		}
		if strings.HasPrefix(node.Name, "暂存 ") || strings.HasPrefix(node.Name, "取消暂存 ") {
			t.Fatalf("read-only Git review exposes %q", node.Name)
		}
	}
}

type gitDesktopRevision struct {
	head  string
	index []byte
}

func (f gitDesktopFixture) revision(t *testing.T) gitDesktopRevision {
	t.Helper()
	head := f.git(t, "rev-parse", "HEAD")
	index, err := os.ReadFile(filepath.Join(f.repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	return gitDesktopRevision{head, index}
}

func (f gitDesktopFixture) requireUnchangedRevision(t *testing.T, before gitDesktopRevision) {
	t.Helper()
	after := f.revision(t)
	if before.head != after.head || !bytes.Equal(before.index, after.index) {
		t.Fatalf("Git review altered repository state: HEAD %s → %s, index identical=%t", before.head, after.head, bytes.Equal(before.index, after.index))
	}
}

func TestWorkspaceGitTabReviewsTextAndBinaryWithoutWrites(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	f.write(t, "tracked.txt", "first line\nsecond line, edited\nthird line\nfourth line\n")
	f.write(t, "notes.md", "# 新笔记\n")
	f.write(t, "logo.png", "\x89PNG\x00\x00binary")
	f.write(t, "oversized.txt", strings.Repeat("x", hub.MaxGitDiffBytes+1))
	before := f.revision(t)
	tester := ui.NewTester(workspaceStaticView(f.p), 1240, 850)
	openGitTab(t, f, tester)
	settleGit(t, tester, func() bool { return f.p.git.loaded && !f.p.git.loading })
	requireTexts(t, tester, "4 个文件有改动", "未暂存 · 修改", "未跟踪", "tracked.txt", "notes.md", "logo.png", "新增 2 行", "删除 1 行")
	requireGitReadOnlyControls(t, tester)
	saveGitReviewScreenshot(t, tester, "git-status.png")

	connectionClick(t, tester, "Open Git change tracked.txt")
	settleGit(t, tester, func() bool { return !f.p.git.diffLoading && f.p.git.diffView != nil })
	if f.p.git.diff.Old != "first line\nsecond line\nthird line\n" || !strings.Contains(f.p.git.diff.New, "fourth line") {
		t.Fatalf("diff sides %+v", f.p.git.diff)
	}
	requireTexts(t, tester, "tracked.txt", "Git diff contents")
	saveGitReviewScreenshot(t, tester, "git-diff.png")

	connectionClick(t, tester, "Open Git change notes.md")
	settleGit(t, tester, func() bool { return !f.p.git.diffLoading && f.p.git.diff.New == "# 新笔记\n" })
	if f.p.git.diff.Old != "" {
		t.Fatal("an untracked file should have no previous contents", f.p.git.diff)
	}
	connectionClick(t, tester, "Open Git change logo.png")
	settleGit(t, tester, func() bool { return !f.p.git.diffLoading && f.p.git.diff.Binary })
	requireTexts(t, tester, "二进制文件")
	connectionClick(t, tester, "Open Git change oversized.txt")
	settleGit(t, tester, func() bool { return !f.p.git.diffLoading && f.p.git.diff.TooLarge })
	requireTexts(t, tester, "差异超过预览上限")
	requireGitReadOnlyControls(t, tester)
	f.requireUnchangedRevision(t, before)
	if f.p.Service.Runtime.HasActive() {
		t.Fatal("the Git tab started execution")
	}
}

func TestWorkspaceGitTabExplainsControlsOnHoverAndFocus(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	f.write(t, "tracked.txt", "staged edit\n")
	f.git(t, "add", "--", "tracked.txt")
	f.write(t, "tracked.txt", "working edit\n")
	before := f.revision(t)
	tester := ui.NewTester(workspaceStaticView(f.p), 1240, 850)
	openGitTab(t, f, tester)
	settleGit(t, tester, func() bool { return f.p.git.loaded && !f.p.git.loading })
	requireTexts(t, tester, "已暂存 1 个文件")
	requireGitReadOnlyControls(t, tester)
	const hideTip = "隐藏改动文件树"
	if tester.HasText(hideTip) {
		t.Fatal("Git tree guidance was visible before interaction")
	}
	hoverGitControl(t, tester, "改动文件树")
	requireTexts(t, tester, hideTip)
	tester.Move(0, 0)

	connectionClick(t, tester, "刷新 Git 状态")
	settleGit(t, tester, func() bool { return !f.p.git.loading })
	tester.Move(0, 0)
	tester.Key(0, ui.KeyTab)
	if !tester.Focused("改动文件树") {
		t.Fatal("Tab did not reach the tree toggle after refresh")
	}
	requireTexts(t, tester, hideTip)
	tester.Key(0, ui.KeyEnter)
	if _, found := tester.Find("Git changes tree"); found {
		t.Fatal("keyboard activation did not hide the tree")
	}
	if toggle, found := tester.Access("改动文件树"); !found || toggle.Expanded || toggle.Description != "显示改动文件树" {
		t.Fatal("the hidden tree's toggle lost its restore hint", toggle)
	}
	// Activating a control dismisses its tooltip until focus and hover leave.
	tester.Key(ui.Shift, ui.KeyTab)
	tester.Key(0, ui.KeyTab)
	requireTexts(t, tester, "显示改动文件树")
	tester.Key(0, ui.KeyEnter)
	if _, shown := tester.Find("Git changes tree"); !shown {
		t.Fatal("keyboard activation did not restore the tree")
	}
	f.requireUnchangedRevision(t, before)
}

func TestWorkspaceGitTabNavigatesOneTreePathWithBothDiffSides(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	if err := os.Mkdir(filepath.Join(f.repo, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	const path = "docs/guide.txt"
	const base = "# Workspace guide\n\n## Review a task\nOpen the project files.\nCheck changes before committing.\n"
	const staged = "# Workspace guide\n\n## Review a task\nOpen the Git changes panel.\nCheck changes before committing.\n"
	const working = staged + "\nUse the file tree to find a diff.\n"
	f.write(t, path, base)
	f.git(t, "add", "--", path)
	f.git(t, "commit", "-m", "add guide")
	f.write(t, path, staged)
	f.git(t, "add", "--", path)
	f.write(t, path, working)
	f.write(t, "docs/checks.md", "# Before committing\n\n- Read every changed file\n- Run the tests\n")
	f.write(t, "other.txt", "other change\n")
	before := f.revision(t)

	tester := ui.NewTester(workspaceStaticView(f.p), 960, 680)
	openGitTab(t, f, tester)
	settleGit(t, tester, func() bool { return f.p.git.loaded && !f.p.git.loading })
	s := &f.p.git
	tree, hasTree := tester.Find("Git changes tree")
	preview, hasPreview := tester.Find("Git diff preview")
	if !hasTree || !hasPreview || preview.X+preview.W > tree.X || tree.Y != preview.Y {
		t.Fatalf("Git tree and preview should share a row at 960dp: preview %+v, tree %+v", preview, tree)
	}
	if s.tree.all.outline.Rows() != 4 {
		t.Fatalf("want one folder and one row per changed file, got %d rows", s.tree.all.outline.Rows())
	}
	requireGitReadOnlyControls(t, tester)
	if err := tester.Click("Git change folder docs"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if _, found := tester.Find("Open Git change " + path); found {
		t.Fatal("collapsed folder still shows a file")
	}

	if err := tester.Click("Search Git changes"); err != nil {
		t.Fatal(err)
	}
	tester.Type("DOCS/GUI")
	tester.Frame()
	requireTexts(t, tester, "guide.txt")
	if _, found := tester.Find("Open Git change other.txt"); found {
		t.Fatal("path filter kept an unrelated file")
	}
	tester.Key(0, ui.KeyEnter)
	settleGit(t, tester, func() bool { return s.selection.Path == path && !s.diffLoading })
	if s.selection.Side != hub.GitDiffUnstaged || s.diff.Old != staged || s.diff.New != working {
		t.Fatal("mixed change did not default to the work tree side", s.selection, s.diff)
	}
	requireTexts(t, tester, "新增 2 行", "删除 0 行")
	hoverGitControl(t, tester, "未暂存")
	requireTexts(t, tester, "当前差异 · 未暂存 · 比较暂存区与工作区")
	if err := tester.Click("已暂存"); err != nil {
		t.Fatal(err)
	}
	settleGit(t, tester, func() bool { return s.selection.Side == hub.GitDiffStaged && !s.diffLoading })
	if s.diff.Old != base || s.diff.New != staged {
		t.Fatal("staged preview compared the wrong content", s.diff)
	}
	requireTexts(t, tester, "新增 1 行", "删除 1 行")
	hoverGitControl(t, tester, "已暂存")
	requireTexts(t, tester, "当前差异 · 已暂存 · 比较 HEAD 与暂存区")

	if err := tester.Click("改动文件树"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if _, found := tester.Find("Git changes tree"); found || s.selection.Path != path {
		t.Fatal("hiding the tree discarded the selected diff or kept the card")
	}
	if err := tester.Click("改动文件树"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	requireTexts(t, tester, "Search Git changes", "Open Git change "+path)
	if err := tester.Click("Search Git changes"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if _, found := tester.Find("Open Git change " + path); found || s.tree.query != "" || s.selection.Path != path {
		t.Fatal("clearing search did not restore the collapsed tree and keep the preview")
	}
	if err := tester.Click("Git change folder docs"); err != nil {
		t.Fatal(err)
	}
	tester.Move(0, 0)
	tester.Frame()
	requireGitReadOnlyControls(t, tester)
	saveGitReviewScreenshot(t, tester, "git-mixed-narrow.png")
	tester.SetSize(1440, 960)
	tester.Frame()
	requireGitReadOnlyControls(t, tester)
	saveGitReviewScreenshot(t, tester, "git-mixed-wide.png")
	f.requireUnchangedRevision(t, before)
	tester.SetSize(960, 680)
	tester.Frame()
	// Update the index through the fixture's Git CLI, then observe the new state.
	f.git(t, "restore", "--staged", "--", path)
	afterExternalEdit := f.revision(t)
	connectionClick(t, tester, "刷新 Git 状态")
	settleGit(t, tester, func() bool { return s.status.Staged == 0 && !s.loading && !s.diffLoading })
	if s.selection.Path != path || s.selection.Side != hub.GitDiffUnstaged || s.diff.Old != base || s.diff.New != working {
		t.Fatal("refresh after an external index edit did not keep the remaining side", s.selection, s.diff)
	}
	if _, shown := tester.Find("已暂存"); shown {
		t.Fatal("single-side file kept the diff selector")
	}
	f.requireUnchangedRevision(t, afterExternalEdit)
}

func TestWorkspaceGitTreeKeepsFileAndDirectoryWithSameName(t *testing.T) {
	var tree workspaceGitTree
	tree.setFiles([]hub.GitChangedFile{
		{Path: "src", Staged: hub.GitDeleted},
		{Path: "src/app.go", Unstaged: hub.GitUntracked},
	})
	if len(tree.all.roots) != 2 || tree.all.roots[0] != "src/" || tree.all.roots[1] != "src" || len(tree.all.children["src/"]) != 1 || tree.all.children["src/"][0] != "src/app.go" {
		t.Fatalf("file/directory collision: roots %q, children %v", tree.all.roots, tree.all.children)
	}
}

func TestWorkspaceGitTabRefreshesOnlyAfterTheTurnFinishes(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	tester := ui.NewTester(workspaceStaticView(f.p), 1240, 850)
	openGitTab(t, f, tester)
	settleGit(t, tester, func() bool { return f.p.git.loaded && !f.p.git.loading })
	requireTexts(t, tester, "没有未提交的改动")
	epoch := f.p.git.epoch
	f.write(t, "written-by-turn.txt", "agent output\n")
	for range 20 {
		tester.Frame()
		f.p.applyDetail()
	}
	if f.p.git.epoch != epoch || tester.HasText("written-by-turn.txt") {
		t.Fatal("the Git tab polled without an explicit refresh or a finished Turn")
	}
	f.p.detail.Session.Status = hub.Running
	f.p.applyDetail()
	if f.p.git.epoch != epoch {
		t.Fatal("a running Turn triggered a read")
	}
	f.p.detail.Session.Status = engine.Succeeded
	f.p.applyDetail()
	settleGit(t, tester, func() bool { return f.p.git.loaded && !f.p.git.loading && f.p.git.status.Untracked == 1 })
	requireTexts(t, tester, "written-by-turn.txt", "未跟踪", "1 个文件有改动")
	f.write(t, "explicit.txt", "refresh button\n")
	if err := tester.Click("刷新 Git 状态"); err != nil {
		t.Fatal(err)
	}
	settleGit(t, tester, func() bool { return !f.p.git.loading && f.p.git.status.Untracked == 2 })
}

func TestWorkspaceGitTabExplainsDisabledGitAndNonRepositories(t *testing.T) {
	f := newGitDesktopFixture(t, false, "")
	tester := ui.NewTester(workspaceStaticView(f.p), 1240, 850)
	openGitTab(t, f, tester)
	requireTexts(t, tester, "Git 访问未启用", "打开数据与存储")
	saveGitReviewScreenshot(t, tester, "git-disabled.png")
	hoverGitControl(t, tester, "打开数据与存储")
	requireTexts(t, tester, "在「Git 与改动保存点」启用 Git 访问，然后重启 Alva。")

	plain := newGitDesktopFixture(t, true, "")
	other, err := plain.p.Service.Create(t.Context(), "普通目录任务", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	plain.p.selected = other.ID
	if plain.p.detail, err = plain.p.Service.Store.Detail(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	plain.p.applyDetail()
	plain.p.acceptWorkspaceNavigationDetail(other.ID, plain.p.generation)
	plain.p.selectWorkspaceResources(other.ID)
	tester = ui.NewTester(workspaceStaticView(plain.p), 1240, 850)
	openGitTab(t, plain, tester)
	settleGit(t, tester, func() bool { return plain.p.git.loaded && plain.p.git.notRepo })
	requireTexts(t, tester, "不是 Git 仓库")
}

func TestGitImageDiffUsesSelectedRepositoryVersions(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	const path = "review.png"
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	// Uncompressed PNG exceeds the text limit, as many real screenshots do.
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	write := func() {
		var data bytes.Buffer
		if err := enc.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		if data.Len() <= hub.MaxGitDiffBytes {
			t.Fatal("fixture does not exercise image budget")
		}
		f.write(t, path, data.String())
	}
	write()
	f.git(t, "add", "--", path)
	f.git(t, "commit", "-m", "original image")
	img.SetRGBA(42, 11, color.RGBA{R: 220, A: 255})
	write()
	f.git(t, "add", "--", path)
	img.SetRGBA(40, 10, color.RGBA{B: 140, A: 255})
	img.SetRGBA(0, 1, color.RGBA{G: 150, A: 255})
	write()
	revision := f.revision(t)
	tester := ui.NewTester(workspaceStaticView(f.p), 1240, 850)
	openGitTab(t, f, tester)
	settleGit(t, tester, func() bool { return f.p.git.loaded && !f.p.git.loading })
	connectionClick(t, tester, "Open Git change "+path)
	settleGit(t, tester, func() bool { return !f.p.git.diffLoading && f.p.git.images != nil })
	requireTexts(t, tester, "修改前图片", "修改后图片", "2 个像素变化")
	for _, label := range []string{"修改前图片", "修改后图片"} {
		box, ok := tester.Find(label)
		if !ok || box.W < 40 || box.H < 40 {
			t.Fatal(label, box)
		}
	}
	connectionClick(t, tester, "差异高亮")
	requireTexts(t, tester, "变化区域")
	connectionClick(t, tester, "已暂存")
	settleGit(t, tester, func() bool { return f.p.git.selection.Side == hub.GitDiffStaged && !f.p.git.diffLoading })
	requireTexts(t, tester, "1 个像素变化")
	f.requireUnchangedRevision(t, revision)
}
