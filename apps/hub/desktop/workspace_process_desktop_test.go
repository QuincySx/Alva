//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func processTool(id string) product.Block {
	return product.Block{ID: id, TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindTool, Name: "fixture", Text: "Original output " + id, Status: product.BlockStatusCompleted, AttemptStatus: product.BlockStatusCompleted, Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolOther}, Name: "fixture", Body: product.ToolBodyText, Jump: product.ToolJumpTrace}}
}
func projectProcessFixture(p *NativePage, blocks []product.Block) []view.Message {
	p.transcriptBlocks = map[string]product.Block{}
	p.transcriptTools = map[string]transcriptTool{}
	rows := make([]view.Message, 0, len(blocks))
	for i, b := range blocks {
		b.SessionID = p.selected
		b.History = uint64(i + 1)
		p.transcriptBlocks[b.ID] = b
		rows = append(rows, transcriptRow(b))
		if b.Kind == product.BlockKindTool {
			p.transcriptTools[b.ID] = transcriptToolOf(b)
		}
	}
	rows = p.projectWorkspaceProcessRows(rows)
	p.transcriptRows = rows
	p.model.Messages = rows
	return rows
}
func TestWorkspaceProcessPreservesRequiredMessageBoundaries(t *testing.T) {
	for _, middle := range []product.Block{
		{ID: "question", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindInteraction, Status: product.BlockStatusWaiting},
		{ID: "partial", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessagePartialAnswer, Text: "Visible partial"},
		{ID: "unknown", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Text: "Visible unknown phase"},
	} {
		p, _, _ := transcriptPageFixture(t, false, false)
		rows := projectProcessFixture(p, []product.Block{processTool("a"), middle, processTool("b")})
		if len(rows) != 3 || rows[0].Role != "Work trace" || rows[1].ID != middle.ID || rows[2].Role != "Work trace" || rows[0].ID == rows[2].ID {
			t.Fatal("required content reordered", rows)
		}
		if got := p.process.groups[rows[0].ID].entries; len(got) != 1 || got[0] != "a" {
			t.Fatal(got)
		}
		if got := p.process.groups[rows[2].ID].entries; len(got) != 1 || got[0] != "b" {
			t.Fatal(got)
		}
	}
}
func TestWorkspaceProcessRetainsDetailAndPublicNotes(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	failed := processTool("failed")
	failed.Status = product.BlockStatusFailed
	note := product.Block{ID: "note", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageCommentary, Text: "Public progress note", Truncated: true, AttemptStatus: product.BlockStatusCompleted}
	final := product.Block{ID: "answer", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageFinalAnswer, Text: "Always visible final answer", AttemptStatus: product.BlockStatusCompleted}
	projectProcessFixture(p, []product.Block{note, failed, processTool("second"), final})
	processID := p.transcriptRows[1].ID
	tester := ui.NewTester(func(c *ui.Context) {
		p.applyPreferences(c)
		ui.Column(c).Fill().Children(func() {
			for _, row := range p.model.Messages {
				p.chat.RenderMessage(c.Key(row.ID), row)
			}
		})
	}, 900, 900)
	if !tester.HasText(final.Text) || !tester.HasText(note.Text) {
		t.Fatal("default disclosure hides final or public progress", tester.Texts())
	}
	saveChatScreenshot(t, tester, "process-1-collapsed.png")
	if _, ok := tester.Find("Tool activity failed"); ok {
		t.Fatal("tool visible before parent disclosure")
	}
	connectionClick(t, tester, "Toggle execution process "+processID)
	if !tester.HasText(note.Text) || !tester.HasText("1 次失败") {
		t.Fatal("public note or successful owner status lost", tester.Texts())
	}
	if _, ok := tester.Find("Message truncated note"); !ok {
		t.Fatal("commentary lost truncation warning")
	}
	if _, ok := tester.Find("Message content actions note"); ok {
		t.Fatal("commentary inside process must not show message action bar")
	}
	if !tester.HasText("本页 2 次调用 · 1 次失败") {
		t.Fatal("tool group does not count its calls and failures", tester.Texts())
	}
	saveChatScreenshot(t, tester, "process-2-expanded.png")
	if _, ok := tester.Find("Tool activity failed"); !ok {
		t.Fatal("tools did not expand")
	}
	if tester.HasText("Original output failed") {
		t.Fatal("opening group expanded individual result")
	}
	connectionClick(t, tester, "Tool activity failed")
	if !tester.HasText("Original output failed") {
		t.Fatal("individual result did not open", tester.Texts())
	}
	saveChatScreenshot(t, tester, "process-3-result.png")
	connectionClick(t, tester, "Toggle execution process "+processID)
	if tester.HasText("Original output failed") {
		t.Fatal("closed parent leaked detail")
	}
	connectionClick(t, tester, "Toggle execution process "+processID)
	if !tester.HasText("Original output failed") {
		t.Fatal("parent close discarded child selection")
	}
	if inspector.pages.Load() != 0 || inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
		t.Fatal("view disclosure read/executed outside explicit result path")
	}
}
func TestWorkspaceProcessHistoryPrependKeepsRecordAnchorAndScope(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	var blocks []product.Block
	for i := 0; i < 96; i++ {
		blocks = append(blocks, processTool(fmt.Sprintf("call-%03d", i)))
	}
	rows := projectProcessFixture(p, blocks)
	id := rows[0].ID
	state := p.syncWorkspaceProcess()
	state.remember(id)
	state.expanded[id] = true
	state.anchors[id] = "call-032"
	child := "call-032"
	p.syncToolBlocks().expanded[child] = true
	var older []product.Block
	for i := 32; i > 0; i-- {
		older = append(older, processTool(fmt.Sprintf("earlier-%03d", i)))
	}
	rows = projectProcessFixture(p, append(older, blocks...))
	if rows[0].ID != id || p.process.anchors[id] != "call-032" || workspaceProcessStart(p.process.groups[id].entries, p.process.anchors[id]) != 64 || !p.syncToolBlocks().expanded[child] {
		t.Fatal("prepending displaced page or child", p.process)
	}
	p.generation++
	projectProcessFixture(p, append(append(older, blocks...), processTool("new-call")))
	if p.process.anchors[id] != "call-032" || !p.syncToolBlocks().expanded[child] {
		t.Fatal("stream/generation reset reading state")
	}
	p.detail.Session.ActiveBranchID = "other-branch"
	p.syncWorkspaceProcess()
	if len(p.process.expanded) != 0 || len(p.syncToolBlocks().expanded) != 0 || len(p.process.anchors) != 0 {
		t.Fatal("branch leaked disclosure state")
	}
}
func TestWorkspaceProcessBoundsDisclosureFlags(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	s := p.syncWorkspaceProcess()
	for i := 0; i < 1000; i++ {
		s.remember("root")
		s.expanded["root"] = true
		key := fmt.Sprintf("root/tools/%d", i)
		s.remember(key)
		s.expanded[key] = true
	}
	if len(s.remembered) > 256 || len(s.expanded) > 256 || !s.expanded["root"] {
		t.Fatal("unbounded disclosure keys", len(s.remembered), len(s.expanded))
	}
}
func TestWorkspaceProcessNeverPublishesPrivateReasoning(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	secret := strings.Repeat("Private reasoning ", 3)
	rows := projectProcessFixture(p, []product.Block{{ID: "private", Kind: product.BlockKindReasoning, Text: secret}, processTool("tool"), {ID: "final", Kind: product.BlockKindReply, Text: "Public answer"}})
	for _, row := range rows {
		if row.ID == "private" || strings.Contains(row.Text, secret) {
			t.Fatal("private content in public process", rows)
		}
	}
	if p.transcriptBlocks["private"].Text != secret {
		t.Fatal("presentation deleted underlying fact")
	}
}

func processTester(p *NativePage) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		p.applyPreferences(c)
		ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
			for _, row := range p.model.Messages {
				p.chat.RenderMessage(c.Key(row.ID), row)
			}
		})
	}, 720, 640)
}

// processCall is a typed call of the fixture attempt with its committed span.
func processCall(id string, display engine.ToolDisplay, status product.BlockStatus, text string, span product.TimeSpan) product.Block {
	b := processTool(id)
	b.Status, b.Text, b.Span = status, text, span
	b.Tool = &product.ToolView{ToolDisplay: *engine.BoundToolDisplay(display), Name: "fixture", Body: product.ToolBodyText, Jump: product.ToolJumpTrace}
	return b
}

func TestWorkspaceProcessLoneCallIsItsOwnDisclosure(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	final := product.Block{ID: "answer", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageFinalAnswer, Text: "Answer", AttemptStatus: product.BlockStatusCompleted}
	projectProcessFixture(p, []product.Block{processTool("only"), final})
	processID := p.transcriptRows[0].ID
	tester := processTester(p)
	connectionClick(t, tester, "Toggle execution process "+processID)
	if _, ok := tester.Find("Toggle process tools " + processID + " only"); ok {
		t.Fatal("a lone call got a 「1 次调用」 group", tester.Texts())
	}
	if _, ok := tester.Find("Tool activity only"); !ok {
		t.Fatal("a lone call is not shown directly under the process", tester.Texts())
	}
	saveChatScreenshot(t, tester, "process-lone-call-light.png")
	connectionClick(t, tester, "Tool activity only")
	if !tester.HasText("Original output only") {
		t.Fatal("lone call output did not open", tester.Texts())
	}
	// A second call joins the run while the first is open: the group shows
	// open, so the opened output stays where the reader left it.
	projectProcessFixture(p, []product.Block{processTool("only"), processTool("next"), final})
	tester.Frame()
	if _, ok := tester.Find("Tool activity next"); !ok || !tester.HasText("Original output only") || !tester.HasText("2 次调用") {
		t.Fatal("a joining call hid the opened output", tester.Texts())
	}
	if inspector.pages.Load() != 0 || inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
		t.Fatal("disclosure read evidence or executed")
	}
}

func TestWorkspaceProcessShowsCommittedTimesAndReceipts(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	user := product.Block{ID: "turn/input", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindUser, Text: "整理一下登录和模型连接的流程。", Status: product.BlockStatusCompleted}
	note := product.Block{ID: "note", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageCommentary, Text: "先读取项目说明，再检查登录与模型连接的流程。", Status: product.BlockStatusCompleted}
	read := processCall("read", engine.ToolDisplay{Kind: engine.ToolRead, Path: "README.md"}, product.BlockStatusCompleted, "# Alva\n登录：账号密码与会话恢复\n模型连接：OpenAI 兼容端点", product.TimeSpan{Start: 2_000, End: 2_400})
	check := processCall("check", engine.ToolDisplay{Kind: engine.ToolCommand, Command: "npm run check", ExitCode: n(1)}, product.BlockStatusFailed, "login.test.ts: 1 failed", product.TimeSpan{Start: 3_000, End: 4_000})
	log := processCall("log", engine.ToolDisplay{Kind: engine.ToolRead, Path: "build.log"}, product.BlockStatusCompleted, "build ok", product.TimeSpan{Start: 5_000, End: 5_200})
	answer := product.Block{ID: "answer", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageFinalAnswer, Text: "方案已整理，1 项检查未通过。", Status: product.BlockStatusCompleted}
	blocks := []product.Block{user, note, read, check, log, answer}
	for i := range blocks {
		blocks[i].AttemptStatus, blocks[i].AttemptSpan = product.BlockStatusCompleted, product.TimeSpan{Start: 1_000, End: 87_000}
	}
	projectProcessFixture(p, blocks)
	processID := p.transcriptRows[2].ID
	tester := processTester(p)
	shots := func(name string) {
		saveChatScreenshot(t, tester, "process-44-"+name+"-light.png")
		tester.SetDark(true)
		tester.Frame()
		saveChatScreenshot(t, tester, "process-44-"+name+"-dark.png")
		tester.SetDark(false)
		tester.Frame()
	}
	if !tester.HasText("本轮 1m 26s") || !tester.HasText(note.Text) {
		t.Fatal("collapsed process lacks its committed elapsed time", tester.Texts())
	}
	shots("1-collapsed")
	connectionClick(t, tester, "Toggle execution process "+processID)
	if !tester.HasText(note.Text) || !tester.HasText("3 次调用 · 1 次失败") {
		t.Fatal("process note or call count missing", tester.Texts())
	}
	for _, text := range []string{"读取 README.md", "0.4s", "npm run check", "退出 1 · 1.0s", "读取 build.log", "0.2s"} {
		if !tester.HasText(text) {
			t.Fatal("call row or receipt missing", text, tester.Texts())
		}
	}
	shots("2-calls")
	connectionClick(t, tester, "Tool activity read")
	if _, ok := tester.Find("Tool output read"); !ok || !tester.HasText(read.Text) || tester.HasText("输出") {
		t.Fatal("output preview or full-output entry missing", tester.Texts())
	}
	if _, ok := tester.Find("Inspect tool result read"); !ok {
		t.Fatal("full output is not the call's own trace entry")
	}
	shots("3-output")
	connectionClick(t, tester, "复制")
	if _, copied := tester.Find("已复制"); tester.Clipboard() != read.Text || !copied {
		t.Fatal("output copy did not copy the shown preview", tester.Clipboard())
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("viewing the process executed something")
	}
}

func TestWorkspaceProcessRunningShowsStepsWithoutTimes(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	p.detail.Session.Status = hub.Running
	user := product.Block{ID: "turn/input", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindUser, Text: "检查登录流程", Status: product.BlockStatusCompleted}
	done := processCall("done", engine.ToolDisplay{Kind: engine.ToolRead, Path: "README.md"}, product.BlockStatusCompleted, "ok", product.TimeSpan{Start: 2_000, End: 2_300})
	live := processCall("live", engine.ToolDisplay{Kind: engine.ToolCommand, Command: "npm test"}, product.BlockStatusRunning, "", product.TimeSpan{Start: 3_000})
	blocks := []product.Block{user, done, live}
	for i := range blocks {
		blocks[i].AttemptStatus, blocks[i].AttemptSpan = "", product.TimeSpan{Start: 1_000}
	}
	rows := projectProcessFixture(p, blocks)
	shell := workspaceShellTester(p, 1240, 850)
	if _, orphan := shell.Find("Composer activity"); orphan || shell.HasText("正在工作…") {
		t.Fatal("running composer should not show an orphan activity dot above the composer", shell.Texts())
	}
	if _, ok := shell.Find("Process activity"); !ok {
		t.Fatal("expected running breathing dot at the start of the active process row", shell.Texts())
	}
	saveGitReviewScreenshot(t, shell, "activity.png")
	tester := processTester(p)
	connectionClick(t, tester, "Toggle execution process "+rows[1].ID)
	if !tester.HasText("执行过程") || !tester.HasText("进行中") || !tester.HasText("0.3s") || tester.HasText("工作了") {
		t.Fatal("running process or its running call shows a time it does not have", tester.Texts())
	}
	saveChatScreenshot(t, tester, "process-running-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveChatScreenshot(t, tester, "process-running-dark.png")
}

func TestWorkspaceProcessLabelUsesCommittedElapsedOnly(t *testing.T) {
	span := product.TimeSpan{Start: 1_000, End: 13_400}
	for _, c := range []struct {
		group workspaceProcessGroup
		want  string
	}{
		{workspaceProcessGroup{status: product.BlockStatusCompleted, span: span, timed: true}, "工作了 12s"},
		{workspaceProcessGroup{status: product.BlockStatusCompleted, span: span}, "已完成"},
		{workspaceProcessGroup{status: product.BlockStatusCompleted, span: product.TimeSpan{End: 13_400}, timed: true}, "已完成"},
		{workspaceProcessGroup{status: product.BlockStatusFailed, span: span, timed: true}, "执行失败 · 12s"},
		{workspaceProcessGroup{status: product.BlockStatusCancelled, span: span, timed: true}, "已停止 · 12s"},
		{workspaceProcessGroup{status: product.BlockStatusInterrupted}, "执行已中断"},
		{workspaceProcessGroup{status: product.BlockStatusRunning, span: product.TimeSpan{Start: 1_000}, timed: true}, "执行过程"},
		{workspaceProcessGroup{status: product.BlockStatusWaiting, span: span, timed: true}, "等待处理"},
	} {
		if got := workspaceProcessLabel(&c.group); got != c.want {
			t.Fatalf("%+v: got %q want %q", c.group, got, c.want)
		}
	}
	for d, want := range map[time.Duration]string{400 * time.Millisecond: "<1s", 86 * time.Second: "1m 26s", 3*time.Hour + 2*time.Minute: "3h 2m"} {
		if got := workspaceElapsed(d); got != want {
			t.Fatal(d, got)
		}
	}
	for d, want := range map[time.Duration]string{50 * time.Millisecond: "<0.1s", 400 * time.Millisecond: "0.4s", time.Second: "1.0s", 12 * time.Second: "12s"} {
		if got := workspaceCallDuration(d); got != want {
			t.Fatal(d, got)
		}
	}
	if got := workspaceToolGroupLabel(3, 0, true); got != "本页 3 次调用" {
		t.Fatal(got)
	}
}

func TestWorkspaceProcessElapsedSitsOnTheAttemptsLastProcess(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	span := product.TimeSpan{Start: 1_000, End: 31_000}
	middle := product.Block{ID: "between", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Text: "Text of unknown phase stays outside"}
	blocks := []product.Block{processTool("a"), middle, processTool("b")}
	for i := range blocks {
		blocks[i].AttemptStatus, blocks[i].AttemptSpan = product.BlockStatusCompleted, span
	}
	rows := projectProcessFixture(p, blocks)
	first, last := p.process.groups[rows[0].ID], p.process.groups[rows[2].ID]
	if workspaceProcessLabel(first) != "已完成" || workspaceProcessLabel(last) != "工作了 30s" {
		t.Fatal("elapsed time repeated or misplaced", workspaceProcessLabel(first), workspaceProcessLabel(last))
	}
}

func TestWorkspaceToolReceiptShowsOnlyReportedFacts(t *testing.T) {
	span := product.TimeSpan{Start: 1_000, End: 1_200}
	for _, c := range []struct {
		block product.Block
		want  string
		fail  bool
	}{
		{processCall("cmd", engine.ToolDisplay{Kind: engine.ToolCommand, Command: "make", ExitCode: n(2)}, product.BlockStatusFailed, "", span), "退出 2 · 0.2s", true},
		{processCall("cmd0", engine.ToolDisplay{Kind: engine.ToolCommand, Command: "ls", ExitCode: n(0)}, product.BlockStatusCompleted, "", span), "退出 0 · 0.2s", false},
		// An engine that reports no exit code shows none, never a guess.
		{processCall("cmd-unknown", engine.ToolDisplay{Kind: engine.ToolCommand, Command: "ls"}, product.BlockStatusCompleted, "", span), "0.2s", false},
		{processCall("read-failed", engine.ToolDisplay{Kind: engine.ToolRead, Path: "a"}, product.BlockStatusFailed, "", span), "失败 · 0.2s", true},
		{processCall("running", engine.ToolDisplay{Kind: engine.ToolCommand, Command: "sleep"}, product.BlockStatusRunning, "", product.TimeSpan{Start: 1_000}), "进行中", false},
		{processCall("waiting", engine.ToolDisplay{Kind: engine.ToolOther}, product.BlockStatusWaiting, "", span), "等待中", false},
		{processCall("untimed", engine.ToolDisplay{Kind: engine.ToolOther}, product.BlockStatusCompleted, "", product.TimeSpan{}), "", false},
	} {
		got, failed := toolBlockReceipt(c.block, *c.block.Tool)
		if got != c.want || failed != c.fail {
			t.Fatalf("%s: got %q/%v want %q/%v", c.block.ID, got, failed, c.want, c.fail)
		}
	}
}

func TestWorkspaceProcessInlineSummaryAndHiddenCommentaryActions(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	note := product.Block{
		ID:            "note-1",
		TurnID:        "turn",
		AttemptID:     "attempt",
		Kind:          product.BlockKindReply,
		Phase:         engine.MessageCommentary,
		Text:          "先检查配置结构",
		Status:        product.BlockStatusCompleted,
		AttemptStatus: product.BlockStatusCompleted,
	}
	tool := processTool("call-1")
	tool.AttemptStatus = product.BlockStatusCompleted
	reply := product.Block{
		ID:            "reply-1",
		TurnID:        "turn",
		AttemptID:     "attempt",
		Kind:          product.BlockKindReply,
		Phase:         engine.MessageFinalAnswer,
		Text:          "已完成检查。",
		Status:        product.BlockStatusCompleted,
		AttemptStatus: product.BlockStatusCompleted,
	}
	rows := projectProcessFixture(p, []product.Block{note, tool, reply})
	tester := processTester(p)
	if !tester.HasText("本页 1 次调用") || !tester.HasText(note.Text) {
		t.Fatalf("collapsed process should combine summary and step count, texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("Message content actions reply-1"); !ok {
		t.Fatal("final assistant reply lost its action row")
	}
	connectionClick(t, tester, "Toggle execution process "+rows[1].ID)
	if !tester.HasText("先检查配置结构") {
		t.Fatalf("expanded process did not show commentary note, texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("Message content actions note-1"); ok {
		t.Fatal("commentary note inside process must not show message action bar")
	}
}

func TestWorkspaceProcessCompactHeaderAndInlineToolOutputActions(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)

	// Plain reply with 0 tools and 0 commentary emits no empty process row.
	plain := product.Block{
		ID:            "plain-reply",
		TurnID:        "turn-plain",
		AttemptID:     "attempt-plain",
		Kind:          product.BlockKindReply,
		Phase:         engine.MessageFinalAnswer,
		Text:          "直接回复。",
		Status:        product.BlockStatusCompleted,
		AttemptStatus: product.BlockStatusCompleted,
	}
	if rows := projectProcessFixture(p, []product.Block{plain}); len(rows) != 1 || rows[0].Role == "Work trace" {
		t.Fatalf("plain reply should not emit an empty process row: %+v", rows)
	}

	read := product.Block{
		ID:            "read-1",
		TurnID:        "turn",
		AttemptID:     "attempt",
		Kind:          product.BlockKindTool,
		Status:        product.BlockStatusCompleted,
		AttemptStatus: product.BlockStatusCompleted,
		Text:          "package main\nfunc main() {}\n",
		Tool: &product.ToolView{
			ToolDisplay: engine.ToolDisplay{Kind: engine.ToolRead, Path: "main.go"},
			Name:        "read",
			Body:        product.ToolBodyText,
			Jump:        product.ToolJumpFile,
		},
	}
	rows := projectProcessFixture(p, []product.Block{read})
	tester := processTester(p)
	trigger, ok := tester.Find("Toggle execution process " + rows[0].ID)
	if !ok || trigger.H != 26 {
		t.Fatalf("process trigger height = %v (found=%v), want 26", trigger, ok)
	}
	connectionClick(t, tester, "Toggle execution process "+rows[0].ID)
	row, ok := tester.Find("Tool activity read-1")
	if !ok || row.H != 24 {
		t.Fatalf("tool disclosure row height = %v (found=%v), want 24", row, ok)
	}
	connectionClick(t, tester, "Tool activity read-1")
	outBox, okOut := tester.Find("Tool output read-1")
	inspectBtn, okInspect := tester.Find("Inspect tool result read-1")
	openBtn, okOpen := tester.Find("Open tool file read-1")
	copyBtn, okCopy := tester.Find("复制")
	if !okOut || !okInspect || !okOpen || !okCopy {
		t.Fatalf("missing folded output header controls: out=%v inspect=%v open=%v copy=%v", okOut, okInspect, okOpen, okCopy)
	}
	// All actions fit into the title. The output has no extra header.
	for name, rect := range map[string]ui.Rect{"inspect": inspectBtn, "open": openBtn, "copy": copyBtn} {
		if rect.H != 22 || rect.Y < row.Y || rect.Y+rect.H > row.Y+row.H {
			t.Fatalf("%s button not aligned to the title: btn=%v outBox=%v", name, rect, outBox)
		}
	}
}

func TestWorkspaceProcessReadingGapsAndHover(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	done := product.BlockStatusCompleted
	user := product.Block{ID: "input", TurnID: "turn", Kind: product.BlockKindUser, Text: "检查一下同步冲突的处理逻辑。"}
	note := product.Block{ID: "note", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageCommentary, Text: "我先核对写入条件，再跑并发测试。", Status: done}
	read := processCall("read", engine.ToolDisplay{Kind: engine.ToolRead, Path: "internal/sync/store.go"}, done, "func SaveNote(id string) error", product.TimeSpan{Start: 1200, End: 1500})
	cmd := processCall("test", engine.ToolDisplay{Kind: engine.ToolCommand, Command: "go test ./internal/sync -run TestConcurrentEdits"}, done, "ok   internal/sync   1.2s", product.TimeSpan{Start: 1600, End: 2800})
	cmd.AttemptSpan = product.TimeSpan{Start: 1000, End: 18000}
	reply := note
	reply.ID, reply.Phase, reply.Text = "answer", engine.MessageFinalAnswer, "**并发测试通过。** 同一条记录发生冲突时，后一次写入会返回错误。"
	rows := projectProcessFixture(p, []product.Block{user, note, read, cmd, reply})
	id := rows[2].ID
	for _, width := range []int{800, 418} {
		p.setProcessExpansion(false)
		v := ui.NewTester(func(c *ui.Context) {
			p.applyPreferences(c)
			c.DisableAnimations()
			ui.Column(c).Fill().Padding(20, 24).Background(c.Theme().Surface).Children(func() { p.buildWorkspaceTranscript(c) })
		}, width, 520)
		v.SetDark(width == 418)
		v.Frame()
		box := func(label string) ui.Rect {
			t.Helper()
			r, ok := v.Find(label)
			if !ok || r.W <= 0 || r.H <= 0 {
				t.Fatal("missing", label, v.Texts())
			}
			return r
		}
		shot := func(name string) { saveChatScreenshot(t, v, fmt.Sprintf("conversation-%d-%s.png", width, name)) }
		checkGap := func(label string, want float32) {
			t.Helper()
			r := box(label)
			if gap := box("Message turn answer").Y - r.Y - r.H; gap != want {
				t.Fatalf("%s gap %.1f, want %.1f", label, gap, want)
			}
		}
		if !v.HasText(note.Text) || !v.HasText("读取文件 1 次，执行 1 条命令") {
			t.Fatal(v.Texts())
		}
		checkGap("Toggle execution process "+id, 14)
		shot("collapsed")
		connectionClick(t, v, "Toggle execution process "+id)
		connectionClick(t, v, "Tool activity test")
		checkGap("Execution process contents "+id, 22)
		v.Move(0, 0)
		v.Frame()
		output, answer := box("Tool output test"), box("Message turn answer")
		shot("expanded")
		// The reserved action area must be blank at rest and paint on hover.
		action := box("Inspect tool result test")
		ink := func() int {
			frame := v.Image()
			x, y := int(action.X), int(action.Y)
			base := frame.At(x, y)
			pixels := 0
			for j := y; j < y+int(action.H); j++ {
				for i := x; i < x+int(action.W); i++ {
					if frame.At(i, j) != base {
						pixels++
					}
				}
			}
			return pixels
		}
		if ink() != 0 {
			t.Fatal("tool actions visible at rest")
		}
		for _, target := range []string{"Tool output test", "Message turn note", "Message turn answer", "User turn input"} {
			r := box(target)
			v.Move(r.X+r.W/2, r.Y+r.H/2)
			v.Frame()
			if box("Tool output test") != output || box("Message turn answer") != answer {
				t.Fatal("hover shifted transcript", target)
			}
			if (ink() > 0) != (target == "Tool output test") {
				t.Fatal("tool actions leaked or stayed hidden", target)
			}
			shot(strings.ReplaceAll(target, " ", "-"))
		}
		if inspector.reads.Load() != 0 || inspector.pages.Load() != 0 || p.Service.Runtime.HasActive() {
			t.Fatal("local display fetched records or started work")
		}
	}
}
