//go:build desktop

package hubdesktop

import (
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestWorkspaceExcerptCodeSelectionHasExactUTF8Range(t *testing.T) {
	state := &editor.State{Buffer: editor.NewBuffer("unselected\r\n第一行\r\n第二行\r\nend\r\n"), ReadOnly: true}
	start, end := state.Buffer.Offset(editor.Pos{Line: 1}), state.Buffer.Offset(editor.Pos{Line: 3})
	state.Select(end, start)
	excerpt, err := codeExcerpt("src/file.go", state)
	if err != nil || excerpt.Label != "L2–3" || excerpt.Text != "第一行\n第二行\n" {
		t.Fatalf("%+v %v", excerpt, err)
	}
	state.SetSelections(editor.Selection{Anchor: start, Head: start + len("第")}, editor.Selection{Anchor: end + 3, Head: end})
	excerpt, err = codeExcerpt("src/file.go", state)
	if err != nil || excerpt.Text != "L2\n第\n\nL4\nend" {
		t.Fatalf("multi selection %+v %v", excerpt, err)
	}
	state.Select(0, 0)
	if _, err := codeExcerpt("file.go", state); err == nil {
		t.Fatal("empty caret captured")
	}
	state = &editor.State{Buffer: editor.NewBuffer(strings.Repeat("a", product.MaxWorkspaceExcerptBytes+1))}
	state.Select(0, state.Buffer.Len())
	if _, err := codeExcerpt("file.go", state); err != errExcerptTooLarge {
		t.Fatal("oversize silently clipped", err)
	}
}

func capturedExcerpt(t *testing.T, p *NativePage, tester *ui.Tester, count int) string {
	t.Helper()
	settleGit(t, tester, func() bool { return !p.busy })
	items := p.composerFiles[p.selected]
	if len(items) != count {
		t.Fatalf("found %d attachments, want %d, problem %s", len(items), count, p.problem)
	}
	page, err := p.Service.ReadComposerFile(t.Context(), items[count-1], false, 0, hub.ComposerFileReadBytes)
	if err != nil {
		t.Fatal(err)
	}
	return string(page.Data)
}

func TestWorkspaceExcerptAttachCodeAndOnlyTheCurrentGitHunk(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	const name = "service.go"
	const original = "package demo\n\n// 第一行\nfunc first() int { return 1 }\n" + "func unrelated() {}\n\n\n\n\n\n\nfunc last() int { return 2 }\n"
	f.write(t, name, original)
	f.git(t, "add", "--", name)
	f.git(t, "commit", "-m", "test selection")
	f.write(t, name, strings.NewReplacer("return 1", "return 10", "return 2", "return 20").Replace(original))
	tester := ui.NewTester(workspaceStaticView(p), 1250, 820)
	settleGit(t, tester, func() bool { return p.workspaceResourceSession() != nil && p.workspaceResourceSession().loaded })
	p.model.Draft = "请检查返回值"
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) > 0 })
	connectionClick(t, tester, "Open resource "+name)
	observeFileGit(t, p, tester, func() bool { return p.resources.code != nil && p.workspaceFileChange(name, false).CanDiff })
	if _, ok := tester.Find("将选中代码加入对话"); ok {
		t.Fatal("action shown for a caret")
	}
	code := p.resources.code
	code.Select(code.Buffer.Offset(editor.Pos{Line: 4}), code.Buffer.Offset(editor.Pos{Line: 2}))
	tester.Frame()
	saveChatScreenshot(t, tester, "ade-code-selected.png")
	connectionClick(t, tester, "将选中代码加入对话")
	got := capturedExcerpt(t, p, tester, 1)
	if got != "Workspace snapshot \"service.go\" (L3–4)\n// 第一行\nfunc first() int { return 10 }\n" {
		t.Fatalf("unexpected attachment %q", got)
	}
	if p.model.Draft != "请检查返回值" {
		t.Fatal("capture rewrote draft", p.model.Draft)
	}
	connectionClick(t, tester, "查看改动")
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.hunkCount == 2 })
	if _, ok := tester.Find("将选中代码加入对话"); ok {
		t.Fatal("old selection is available inside another view")
	}
	connectionClick(t, tester, "下一处改动")
	connectionClick(t, tester, "将当前改动加入对话")
	got = capturedExcerpt(t, p, tester, 2)
	if !strings.Contains(got, "未暂存 · 改动 2") || !strings.Contains(got, "@@ -12,1 +12,1 @@\n-func last() int { return 2 }\n+func last() int { return 20 }") || strings.Contains(got, "first") || strings.Contains(got, "unrelated") {
		t.Fatalf("wrong hunk %q", got)
	}
	tester.SetDark(true)
	tester.Frame()
	saveChatScreenshot(t, tester, "ade-git-draft-dark.png")
	view := p.resources.fileChanges.diff.view
	view.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffOld, Start: 3, End: 3}, true)
	tester.Frame()
	connectionClick(t, tester, "将选中差异行加入对话")
	got = capturedExcerpt(t, p, tester, 3)
	if !strings.Contains(got, "旧 L4") || !strings.HasSuffix(got, "func first() int { return 1 }\n") || strings.Contains(got, "return 10") {
		t.Fatalf("old line selection %q", got)
	}
	if p.model.Draft != "请检查返回值" || p.model.ActiveRunID != "" {
		t.Fatal("draft changed or execution started")
	}
}

func TestWorkspaceExcerptNavigatesBothGitComparisonsBeforeAttaching(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	const path = "checks.txt"
	const gap = "\nunchanged\n1\n2\n3\n4\n5\n6\n7\n8\n"
	f.write(t, path, "a"+gap+"old")
	f.git(t, "add", "--", path)
	f.git(t, "commit", "-m", "test comparisons")
	f.write(t, path, "b"+gap+"staged")
	f.git(t, "add", "--", path)
	f.write(t, path, "c"+gap+"worktree")
	p := f.p
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openGitTab(t, f, tester)
	settleGit(t, tester, func() bool { return p.git.loaded && !p.git.loading })
	p.selectWorkspaceGitDiff(hub.GitDiffRequest{Path: path, Side: hub.GitDiffStaged})
	settleGit(t, tester, func() bool { return p.git.hunkCount == 2 })
	attach := func(view *editor.DiffState, index int, side, old, next string) {
		t.Helper()
		if !tester.HasText("1/2") {
			t.Fatal("first change was not selected", tester.Texts())
		}
		view.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffOld, Start: 0, End: 0}, true)
		tester.Frame()
		connectionClick(t, tester, "下一处改动")
		if !tester.HasText("2/2") {
			t.Fatal("second change was not selected", tester.Texts())
		}
		connectionClick(t, tester, "将当前改动加入对话")
		got := capturedExcerpt(t, p, tester, index)
		if !strings.Contains(got, side+" · 改动 2") || strings.Contains(got, "unchanged") ||
			!strings.HasSuffix(got, "-"+old+"\n\\ No newline at end of file\n+"+next+"\n\\ No newline at end of file\n") {
			t.Fatalf("unexpected selected diff %q", got)
		}
	}
	attach(p.git.diffView, 1, "已暂存", "old", "staged")
	p.openWorkspaceGitPinned(hub.GitDiffRequest{Path: path, Side: hub.GitDiffUnstaged})
	settleGit(t, tester, func() bool { return p.resources.gitPinned.hunkCount == 2 })
	attach(p.resources.gitPinned.view, 2, "未暂存", "staged", "worktree")
	saveChatScreenshot(t, tester, "ade-pinned-diff.png")
}
