//go:build desktop

package hubdesktop

import (
	"context"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func (i *transcriptInspector) FileChanges(ctx context.Context, scope engine.InspectionScope, ref engine.Reference, callID string) ([]engine.FileChange, error) {
	if reader, ok := i.Inspector.(engine.FileChangeInspector); ok {
		return reader.FileChanges(ctx, scope, ref, callID)
	}
	return nil, nil
}

func TestWorkspaceToolDiffReviewMixedBatch(t *testing.T) {
	f := newToolBlocksFixture(t)
	start := f.intent(t, "run", "group", "write", `{"files":[{"path":"src/main.go","edits":[{"old":"func main() {}","new":"func main() { run() }"},{"old":"return nil","new":"return err","all":true}]},{"path":"notes.txt","content":"new notes\n"},{"path":"draft.go","content":"package draft"}]}`)
	const result = `{"files":[{"path":"src/main.go","status":"applied"},{"path":"notes.txt","status":"failed"},{"path":"draft.go","status":"skipped"}]}`
	end := f.outcome(t, "run", "group", result, true)
	history := []hub.HistoryEntry{{Sequence: 1, SessionID: f.session.ID, TurnID: "t1", Input: "调整启动流程和笔记"}}
	f.sequence = 1
	history = append(history, f.entries("t1", "group", "write", show(engine.ToolDisplay{Kind: engine.ToolEdit, Files: 3}), show(engine.ToolDisplay{Kind: engine.ToolEdit, Files: 3, FileReceipt: &engine.FileChangeReceipt{Applied: 1, FailedPath: "notes.txt"}}), result, true, start, end)...)
	f.p.Service.Transcripts = &product.TranscriptService{Store: fixedHistory(history)}
	replaceTranscript(t, f.p, history...)
	f.p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(f.p), 1440, 960)
	openFixtureToolProcesses(t, tester, f.p)
	connectionClick(t, tester, "Tool activity attempt-t1/group")
	if !tester.HasText("已应用 1 · 失败 1 · 已跳过 1") || tester.HasText(result) {
		t.Fatal("write overview missing or raw receipt visible")
	}
	connectionClick(t, tester, "Open tool diff attempt-t1/group")
	waitToolBlocks(t, tester, f.p, func() bool { return toolDiffLoaded(f.p, "attempt-t1/group") })
	check := func(path, status, text string, partial bool) {
		t.Helper()
		tester.Frame()
		got, _, _, _ := f.p.resources.toolDiffSelection()
		v := f.p.resources.toolDiff
		if got != path || !tester.HasText(status) || v == nil || v.New.String() != text || v.NoLineNumbers != partial {
			t.Fatalf("unexpected review for %s status %s, selected %s: %+v", path, status, got, v)
		}
	}
	check("src/main.go", "已应用", "func main() { run() }\n", true)
	connectionClick(t, tester, "下一处修改")
	check("src/main.go", "已应用", "return err\n", true)
	if !tester.HasText("替换全部匹配") {
		t.Fatal("all=true absent from review")
	}
	saveChatScreenshot(t, tester, "ade-batch-edits.png")
	connectionClick(t, tester, "将这处修改加入对话")
	if got := capturedExcerpt(t, f.p, tester, 1); got != "Workspace snapshot \"src/main.go\" (修改 2 · 已应用 · 全部匹配)\n"+`{"edits":[{"old":"return nil","new":"return err","all":true}]}` {
		t.Fatalf("wrong replacement attached %q", got)
	}
	for _, name := range []string{"notes.txt", "draft.go", "src/main.go"} {
		connectionClick(t, tester, "选择改动文件")
		if name == "notes.txt" {
			saveChatScreenshot(t, tester, "ade-batch-picker.png")
		}
		connectionClick(t, tester, name)
		switch name {
		case "notes.txt":
			check(name, "失败", "new notes\n", false)
		case "draft.go":
			check(name, "已跳过", "package draft", false)
		default:
			check(name, "已应用", "func main() { run() }\n", true)
		}
	}
}

func toolDiffTabs(p *NativePage) []hub.WorkspaceTab {
	var tabs []hub.WorkspaceTab
	if s := p.workspaceResourceSession(); s != nil {
		for _, tab := range s.view.Tabs {
			if tab.Kind == "tool-diff" {
				tabs = append(tabs, tab)
			}
		}
	}
	return tabs
}

func toolDiffLoaded(p *NativePage, block string) bool {
	tab := p.workspaceActiveResource()
	return tab != nil && tab.Kind == "tool-diff" && tab.URI == block && !p.resources.loading && p.resources.page.ToolDiff != nil
}

func TestWorkspaceToolDiffOpensInRightPaneFocusesAndRestores(t *testing.T) {
	f := newToolBlocksFixture(t)
	var history []hub.HistoryEntry
	history = append(history, hub.HistoryEntry{Sequence: 1, SessionID: f.session.ID, TurnID: "t1", Input: "Update main and add notes"})
	f.sequence = 1
	history = append(history, f.entries("t1", "edit", "editor", show(engine.ToolDisplay{Kind: engine.ToolEdit, Path: "src/main.go", Files: 1, Added: n(1), Removed: n(1), Diff: &engine.ToolDiff{Old: "func main() {}", New: "func main() { run() }", Partial: true}}), nil, `{"written_bytes":30}`, false, nil, nil)...)
	history = append(history, f.entries("t1", "write", "writer", show(engine.ToolDisplay{Kind: engine.ToolEdit, Path: "notes.txt", Files: 1, Added: n(2), Diff: &engine.ToolDiff{New: "first note\nsecond note\n"}}), nil, `{"written_bytes":23}`, false, nil, nil)...)
	history = append(history, f.entries("t1", "read", "reader", show(engine.ToolDisplay{Kind: engine.ToolRead, Path: "src/main.go"}), nil, "package main", false, nil, nil)...)
	f.p.Service.Transcripts = &product.TranscriptService{Store: fixedHistory(history)}
	replaceTranscript(t, f.p, history...)
	f.p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(f.p), 1440, 960)
	openFixtureToolProcesses(t, tester, f.p)
	for _, id := range []string{"edit", "write", "read"} {
		connectionClick(t, tester, "Tool activity attempt-t1/"+id)
	}
	tester.Frame()
	for _, id := range []string{"edit", "write"} {
		if _, ok := tester.Find("Open tool diff attempt-t1/" + id); !ok {
			t.Fatal("edit block does not offer its diff in the right pane", id)
		}
	}
	if _, ok := tester.Find("Open tool diff attempt-t1/read"); ok {
		t.Fatal("a read block offered a diff")
	}
	if _, ok := tester.Find("Open tool file attempt-t1/read"); !ok {
		t.Fatal("a read block lost its file jump")
	}
	saveChatScreenshot(t, tester, "fx2-1-edit-block-actions.png")

	connectionClick(t, tester, "Open tool diff attempt-t1/edit")
	waitToolBlocks(t, tester, f.p, func() bool { return toolDiffLoaded(f.p, "attempt-t1/edit") })
	tab := f.p.workspaceActiveResource()
	change := f.p.resources.page.ToolDiff
	if tab.Title != "main.go 改动" || tab.Cursor == 0 || change.Path != "src/main.go" || change.Diff == nil || !change.Diff.Partial {
		t.Fatalf("diff tab is not this call's located diff: %+v %+v", tab, change)
	}
	if _, ok := tester.Find("Select resource main.go 改动"); !ok {
		t.Fatal("diff tab title is not the file name and 改动")
	}
	if view, ok := tester.Find("Tool diff view"); !ok || view.H < 80 {
		t.Fatal("diff tab did not render the shared diff viewer", view)
	}
	// A snippet is never a file's end: each side gets a line feed so the
	// viewer does not mark it "No newline at end of file".
	state := f.p.resources.toolDiff
	if state == nil || state.Old.String() != "func main() {}\n" || state.New.String() != "func main() { run() }\n" || !state.NoLineNumbers {
		t.Fatal("diff viewer does not show the call's old/new texts as a partial diff")
	}
	if inline := f.p.toolBlocks.diffs["attempt-t1/edit"].state; inline == nil || inline.Old.String() != state.Old.String() || inline.New.String() != state.New.String() {
		t.Fatal("the inline edit block and the diff tab compare different texts")
	}
	if _, ok := tester.Find("差异范围的说明"); !ok {
		t.Fatal("partial diff is not called out", tester.Texts())
	}
	if _, ok := tester.Find("打开当前文件"); !ok {
		t.Fatal("partial diff does not offer the current file")
	}
	saveChatScreenshot(t, tester, "fx2-2-partial-diff-tab.png")

	// Clicking again focuses the same tab; another call opens its own tab.
	first := tab.ID
	connectionClick(t, tester, "Open tool diff attempt-t1/edit")
	waitToolBlocks(t, tester, f.p, func() bool { return toolDiffLoaded(f.p, "attempt-t1/edit") })
	if tabs := toolDiffTabs(f.p); len(tabs) != 1 || f.p.workspaceActiveResource().ID != first {
		t.Fatal("a repeated click did not reuse the call's tab", tabs)
	}
	connectionClick(t, tester, "Open tool diff attempt-t1/write")
	waitToolBlocks(t, tester, f.p, func() bool { return toolDiffLoaded(f.p, "attempt-t1/write") })
	if tabs := toolDiffTabs(f.p); len(tabs) != 2 || f.p.workspaceActiveResource().Title != "notes.txt 改动" {
		t.Fatal("another call did not get its own diff tab", tabs)
	}
	if _, partial := tester.Find("差异范围的说明"); partial || f.p.resources.toolDiff == nil || f.p.resources.toolDiff.NoLineNumbers {
		t.Fatal("a whole-file diff was labelled partial")
	}
	saveChatScreenshot(t, tester, "fx2-3-write-diff-tab.png")
	connectionClick(t, tester, "Open tool diff attempt-t1/edit")
	waitToolBlocks(t, tester, f.p, func() bool { return toolDiffLoaded(f.p, "attempt-t1/edit") })
	if tabs := toolDiffTabs(f.p); len(tabs) != 2 || f.p.workspaceActiveResource().ID != first {
		t.Fatal("returning to a call did not focus its existing tab", tabs)
	}

	// The partial notice opens the current file in its own tab.
	connectionClick(t, tester, "打开当前文件")
	waitToolBlocks(t, tester, f.p, func() bool {
		tab := f.p.workspaceActiveResource()
		return tab != nil && tab.Kind == "file" && tab.File != nil && tab.File.Path == "src/main.go" && !f.p.resources.loading && f.p.resources.page.Body.Title == "src/main.go"
	})
	connectionClick(t, tester, "Select resource main.go 改动")
	waitToolBlocks(t, tester, f.p, func() bool { return toolDiffLoaded(f.p, "attempt-t1/edit") })
	s := f.p.workspaceResourceSession()
	waitToolBlocks(t, tester, f.p, func() bool { return !s.saving && s.saved == s.changed })
	saved, err := f.p.panelLayouts().Bind().Read(t.Context(), f.p.Service.WorkspaceViews, f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored := 0
	for _, tab := range saved.Tabs {
		if tab.Kind == "tool-diff" {
			stored++
			if tab.URI == "" || tab.Cursor == 0 || tab.File != nil || tab.Query != "" {
				t.Fatal("a diff tab saved more than the call's location", tab)
			}
		}
	}
	if stored != 2 || saved.Active != first {
		t.Fatal("diff tabs were not durable", saved)
	}

	// A reopened window restores the active diff tab by re-reading history.
	reopened := NewNativePage(f.p.Service)
	reopened.ctx = t.Context()
	reopened.selected = f.session.ID
	reopened.detail = f.p.detail
	reopened.selectWorkspaceResources(f.session.ID)
	reopenedTester := ui.NewTester(workspaceStaticView(reopened), 1440, 960)
	waitToolBlocks(t, reopenedTester, reopened, func() bool { return toolDiffLoaded(reopened, "attempt-t1/edit") })
	if reopened.workspaceActiveResource().ID != first || reopened.resources.page.ToolDiff.Diff.New != "func main() { run() }" {
		t.Fatal("reopened window did not restore the call's diff")
	}
	if _, partial := reopenedTester.Find("差异范围的说明"); !partial {
		t.Fatal("restored partial diff lost its notice")
	}
	if view, ok := reopenedTester.Find("Tool diff view"); !ok || view.H < 80 {
		t.Fatal("restored diff tab did not render", view)
	}
	saveChatScreenshot(t, reopenedTester, "fx2-4-restored-after-reopen.png")
	connectionClick(t, reopenedTester, "Select resource notes.txt 改动")
	waitToolBlocks(t, reopenedTester, reopened, func() bool { return toolDiffLoaded(reopened, "attempt-t1/write") })

	// A call no longer in history says so instead of showing a stale diff.
	reopened.Service.Transcripts = &product.TranscriptService{Store: fixedHistory(nil)}
	connectionClick(t, reopenedTester, "重新读取差异")
	waitToolBlocks(t, reopenedTester, reopened, func() bool { return !reopened.resources.loading && reopened.resources.problem != "" })
	if !reopened.resources.notFound || !reopenedTester.HasText("这次改动不在对话记录中") || reopened.resources.page.ToolDiff != nil {
		t.Fatal("a vanished call did not show its missing state", reopened.resources.problem)
	}
	saveChatScreenshot(t, reopenedTester, "fx2-5-call-missing.png")
	if f.p.Service.Runtime.HasActive() {
		t.Fatal("opening diff tabs executed")
	}
}
