// INPUT: Real product service and SQLite history, fake native shell/save-dialog hooks, a real TurnChangesService over an out-of-bounds workspace and the headless native window
// OUTPUT: F6 数据与存储 regressions (reveal opens exactly the data directory with no other effect, per-area usage, current/all export through the save hook, cancelled dialog writes nothing) and the G1-09 skipped-savepoint notice without "查看改动"
// POS: [L7 Hub UI test] Headless control behavior with env-gated screenshots; no real model, account, Finder or user data
//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/worktree"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func openDataPage(t *testing.T, p *NativePage) *ui.Tester {
	t.Helper()
	p.openPreferences()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 900)
	if err := tester.Click("Data and storage"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.data.usageBusy && p.data.usageReady })
	tester.Frame()
	return tester
}

// scrollDataPageToEnd shows the end of the page (export results) for screenshots.
func scrollDataPageToEnd(tester *ui.Tester) {
	if viewport, ok := tester.Find("Data settings"); ok {
		tester.Scroll(viewport.X+viewport.W/2, viewport.Y+20, 0, 4000)
	}
	tester.Frame()
}

func listTree(t *testing.T, root string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		names = append(names, rel+"|"+info.ModTime().String())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	return names
}

func writeDataFile(t *testing.T, root, name string, size int) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDataSettingsRevealsDirectoryAndShowsUsagePerArea(t *testing.T) {
	s, _ := fixture(t)
	writeDataFile(t, s.DataDirectory, "turn-changes/blobs/a", 3000)
	writeDataFile(t, s.DataDirectory, "composer-files/x/original", 2000)
	writeDataFile(t, s.DataDirectory, "engines/codex/state", 1500)
	p := NewNativePage(s)
	var opened []string
	p.data.openPath = func(path string) error { opened = append(opened, path); return nil }
	tester := openDataPage(t, p)
	requireTexts(t, tester, "数据目录", s.DataDirectory, revealLabel(), "存储占用",
		"会话记录", "改动保存点", "3.0 KB", "待发送附件", "2.0 KB", "本机引擎状态", "1.5 KB", "其他", "导出会话")
	for _, text := range tester.Texts() {
		if strings.HasPrefix(text, "清理") || strings.HasPrefix(text, "删除") || strings.HasPrefix(text, "Clean") || strings.HasPrefix(text, "Delete") {
			t.Fatalf("data page offers a cleanup action %q", text)
		}
	}
	scrollDataSettingsTo(t, tester, "Storage area 其他")
	tester.Frame()
	saveMCPNoticeScreenshot(t, tester, "f6-data-usage.png")
	scrollDataSettingsTo(t, tester, "Show data directory in Finder")
	tester.Frame()
	before := listTree(t, s.DataDirectory)
	if err := tester.Click("Show data directory in Finder"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(opened) != 1 || opened[0] != s.DataDirectory {
		t.Fatalf("reveal opened %v, want exactly the data directory", opened)
	}
	if after := listTree(t, s.DataDirectory); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatal("reveal changed the data directory")
	}
	p.data.openPath = func(string) error { return os.ErrPermission }
	if err := tester.Click("Show data directory in Finder"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	requireTexts(t, tester, "无法打开文件夹："+os.ErrPermission.Error())
}

func writeDesktopTurn(t *testing.T, s *product.HubService, id, prompt, reply string) {
	t.Helper()
	claim, err := s.Store.BeginTurn(t.Context(), id, prompt)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{
		{Kind: engine.SessionStarted, SessionID: "native-" + id},
		{Kind: engine.ToolStart, ID: "call", Name: "read_file", Display: &engine.ToolDisplay{Kind: engine.ToolRead, Path: "README.md"}},
		{Kind: engine.ToolEnd, ID: "call", Name: "read_file", Text: "file body stays out"},
		{Kind: engine.ReasoningDelta, ID: "thinking", Text: "private reasoning stays out"},
		{Kind: engine.Message, ID: "reply", Text: reply},
		{Kind: engine.Completed, SessionID: "native-" + id, Outcome: engine.Succeeded},
	} {
		if err = s.Store.Record(t.Context(), claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
}

func TestDataSettingsExportsCurrentTaskAndAllConversations(t *testing.T) {
	s, _ := fixture(t)
	a, err := s.Create(t.Context(), "整理发布说明", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeDesktopTurn(t, s, a.ID, "帮我整理发布说明", "已整理成三点。")
	b, err := s.Create(t.Context(), "修复登录", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeDesktopTurn(t, s, b.ID, "登录报错怎么办", "检查令牌是否过期。")
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.selected = a.ID
	if p.detail, err = s.Store.Detail(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	p.applyDetail()
	out := t.TempDir()
	var asked []mygo.SaveDialogOptions
	choose := filepath.Join(out, "当前.md")
	p.data.chooseSave = func(options mygo.SaveDialogOptions) (string, error) {
		asked = append(asked, options)
		return choose, nil
	}
	var shown []string
	p.data.showItem = func(path string) error { shown = append(shown, path); return nil }
	tester := openDataPage(t, p)
	requireTexts(t, tester, "导出会话", "当前任务 · 整理发布说明", "Markdown", "JSON", "两者")
	scrollDataSettingsTo(t, tester, "Export conversations")
	if err = tester.Click("Export conversations"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.data.exporting })
	tester.Frame()
	if len(asked) != 1 || !strings.HasPrefix(asked[0].DefaultPath, "Alva 会话 - 整理发布说明 ") || !strings.HasSuffix(asked[0].DefaultPath, ".md") {
		t.Fatalf("save dialog options %+v", asked)
	}
	current, _ := os.ReadFile(choose)
	if p.data.exported.Sessions != 1 || !strings.Contains(string(current), "帮我整理发布说明") || !strings.Contains(string(current), "已整理成三点。") ||
		!strings.Contains(string(current), "- 工具 · read_file：读取 README.md（完成）") || strings.Contains(string(current), "登录报错") ||
		strings.Contains(string(current), "file body stays out") || strings.Contains(string(current), "private reasoning") {
		t.Fatalf("current-task export %+v:\n%s", p.data.exported, current)
	}
	requireTexts(t, tester, "已导出 1 个会话：2 条消息、1 次工具调用，共", choose)
	scrollDataPageToEnd(tester)
	saveMCPNoticeScreenshot(t, tester, "f6-export-current.png")
	if err = tester.Click("Show exported file 当前.md"); err != nil {
		t.Fatal(err)
	}
	if len(shown) != 1 || shown[0] != choose {
		t.Fatalf("reveal exported file %v", shown)
	}

	p.data.scope, p.data.format = dataExportAll, dataFormatBoth
	choose = filepath.Join(out, "全部.md")
	tester.Frame()
	scrollDataSettingsTo(t, tester, "Export conversations")
	if err = tester.Click("Export conversations"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.data.exporting })
	tester.Frame()
	all, _ := os.ReadFile(choose)
	jsonData, jsonErr := os.ReadFile(filepath.Join(out, "全部.json"))
	if p.data.exported.Sessions != 2 || len(p.data.exported.Files) != 2 || jsonErr != nil || !strings.Contains(string(all), "已整理成三点。") || !strings.Contains(string(all), "检查令牌是否过期。") || !strings.Contains(string(jsonData), `"role":"assistant"`) {
		t.Fatalf("all-sessions export %+v %v", p.data.exported, jsonErr)
	}
	if last := asked[len(asked)-1]; !strings.HasPrefix(last.DefaultPath, "Alva 全部会话 ") || last.Message == "" {
		t.Fatalf("all-sessions dialog %+v", last)
	}
	requireTexts(t, tester, "已导出 2 个会话：4 条消息、2 次工具调用，共")
	scrollDataPageToEnd(tester)
	saveMCPNoticeScreenshot(t, tester, "f6-export-all.png")

	// A cancelled save dialog writes nothing and reports nothing.
	p.data.chooseSave = func(mygo.SaveDialogOptions) (string, error) { return "", nil }
	before := listTree(t, out)
	scrollDataSettingsTo(t, tester, "Export conversations")
	if err = tester.Click("Export conversations"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.data.exporting })
	if after := listTree(t, out); strings.Join(after, "\n") != strings.Join(before, "\n") || p.data.exportProblem != "" || len(p.data.exported.Files) != 0 {
		t.Fatal("cancelled dialog wrote or reported an export")
	}
}

// G1-09 in the window: a Turn whose workspace is outside the savepoint bounds
// shows why in the conversation and offers no "查看改动".
func TestWorkspaceSkippedSavepointShowsNoticeWithoutChangesAction(t *testing.T) {
	s := durableWorkspaceService(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files, err := worktree.NewTurnSnapshots(filepath.Join(t.TempDir(), "evidence"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Changes, err = product.NewTurnChangesService(s.Store.(hub.TurnChangesStore), files); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Changes.Close(context.Background()) })
	if err = os.Symlink("elsewhere", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	c, err := s.Create(t.Context(), "big project", root)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.Store.BeginTurn(t.Context(), c.ID, "please change this file")
	if err != nil {
		t.Fatal(err)
	}
	recording, err := s.Changes.BeginTurnChanges(t.Context(), claim)
	if err != nil || recording != nil {
		t.Fatal("out-of-bounds workspace was not skipped", recording, err)
	}
	for _, event := range []engine.Event{{Kind: engine.SessionStarted, SessionID: "native-skip"}, {Kind: engine.Message, SessionID: "native-skip", ID: "reply", Text: "已完成修改。"}, {Kind: engine.Completed, SessionID: "native-skip", Outcome: engine.Succeeded}} {
		if err = s.Store.Record(t.Context(), claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := workspaceShellTester(p, 1240, 850)
	p.selectSession(c.ID)
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == c.ID && !p.busy && len(p.transcriptRows) > 0 })
	tester.Frame()
	notice := product.TurnChangesSkippedNotice("工作区包含符号链接：link")
	requireTexts(t, tester, notice, "已完成修改。", "重新生成")
	if !p.workspaceTurnChangesVisible() || p.workspaceTurnChangesOffered(claim.Turn.ID) {
		t.Fatal("查看改动 offered for a Turn without a savepoint")
	}
	if _, shown := tester.Find("Review Turn changes " + claim.Turn.ID); shown {
		t.Fatal("reply offers 查看改动 for a skipped Turn")
	}
	saveMCPNoticeScreenshot(t, tester, "g1-09-skipped-notice.png")
	p.openTurnChanges(claim.Turn.ID)
	waitWorkspace(t, p, tester, func() bool { return !p.turnChanges.busy && p.turnChanges.value.Revision > 0 })
	tester.Frame()
	requireTexts(t, tester, "本轮未记录保存点 · 不可查看或撤销", notice)
	if err = tester.Click("Review undo Turn changes"); err == nil {
		tester.Frame()
		if p.turnChanges.confirm {
			t.Fatal("undo offered for a skipped Turn")
		}
	}
	saveMCPNoticeScreenshot(t, tester, "g1-09-skipped-dialog.png")
}
