// INPUT: Real shared SQLite product service with a stub external engine that emits what the native process adapters emit on Stop, the native-request card fixture and synthetic tool history
// OUTPUT: Regressions that a Stop reads as 已停止 (no red failure), the handoff index stays out of the conversation after reopening while still reaching the engine, the composer waits on external approvals/questions, and file refusals read in Chinese
// POS: [L7 Hub UI tests] Real-window E2E findings G2-01..G2-04 reproduced headlessly; no real CLI, account or model
//go:build desktop

package hubdesktop

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/egoist/mygo/ui"
)

// stopFixtureEngine streams part of a reply on its first run and holds it
// until Stop, ending it the way the Codex/Claude/Pi process adapters do; later
// runs answer at once. It records every prompt it was given.
type stopFixtureEngine struct {
	mu      sync.Mutex
	prompts []string
	started chan struct{}
}

func (e *stopFixtureEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{Streaming: true, Resume: true, Cancel: true}
}
func (*stopFixtureEngine) Cancel(context.Context, string) error { return nil }
func (*stopFixtureEngine) RespondPermission(context.Context, string, string, engine.PermissionDecision) error {
	return engine.ErrUnsupported
}
func (e *stopFixtureEngine) Execute(ctx context.Context, request engine.Request, sink func(engine.Event) error) error {
	e.mu.Lock()
	e.prompts = append(e.prompts, request.Prompt)
	first := len(e.prompts) == 1
	e.mu.Unlock()
	native := request.ResumeSession
	if native == "" {
		native = "stop-native"
	}
	if err := sink(engine.Event{Kind: engine.SessionStarted, SessionID: native}); err != nil {
		return err
	}
	if first {
		if err := sink(engine.Event{Kind: engine.MessageDelta, SessionID: native, ID: "essay", Text: "Go 语言诞生于 2007 年。"}); err != nil {
			return err
		}
		close(e.started)
		<-ctx.Done()
		if err := sink(engine.Event{Kind: engine.Error, SessionID: native, Text: "已停止", Failure: engine.FailureCancelled}); err != nil {
			return err
		}
		return sink(engine.Event{Kind: engine.Completed, SessionID: native, Outcome: engine.Cancelled})
	}
	if err := sink(engine.Event{Kind: engine.Message, SessionID: native, ID: "answer", Text: "hello from codex"}); err != nil {
		return err
	}
	return sink(engine.Event{Kind: engine.Completed, SessionID: native, Outcome: engine.Succeeded})
}

func externalStopPage(t *testing.T, service *product.HubService, session string) (*NativePage, *ui.Tester) {
	t.Helper()
	page := NewNativePage(service)
	page.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(page), 1240, 900)
	page.refreshSessions()
	waitWorkspace(t, page, tester, func() bool { return len(page.sessions) == 1 && !page.sessionLoading })
	page.selectSession(session)
	waitWorkspace(t, page, tester, func() bool { return !page.polling && page.detail.Session.ID == session })
	return page, tester
}

func TestWorkspaceExternalStopAndHandoffStayOutOfTheConversation(t *testing.T) {
	service, _ := fixture(t)
	session, err := service.Create(t.Context(), "Codex 任务", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := service.DefaultTarget
	target.EngineID = "stop-fixture"
	service.Targets = append(service.Targets, target)
	if _, err = service.Store.Switch(t.Context(), session.ID, target, "external engine fixture"); err != nil {
		t.Fatal(err)
	}
	stub := &stopFixtureEngine{started: make(chan struct{})}
	if err = service.Runtime.Register(target.EngineID, stub); err != nil {
		t.Fatal(err)
	}
	page, tester := externalStopPage(t, service, session.ID)
	if _, err = service.Turns.Send(t.Context(), session.ID, "写一篇约 3000 字的文章", nil); err != nil {
		t.Fatal(err)
	}
	<-stub.started
	waitWorkspace(t, page, tester, func() bool { return !page.polling && page.workspaceComposerRunning() })
	page.stop()
	waitWorkspace(t, page, tester, func() bool {
		return !page.polling && !service.Runtime.HasActive() && page.detail.Session.Status == engine.Cancelled && page.workspaceStoppedReply()
	})
	tester.Frame()
	kept := false
	for _, row := range page.model.Messages {
		if row.Status == view.Failed || strings.Contains(row.Text, "已停止") && row.Role != "You" {
			t.Fatal("a Stop was shown as a failure or error row", row)
		}
		kept = kept || row.Role == "Alva" && row.Text == "Go 语言诞生于 2007 年。" && row.Status == view.Cancelled
	}
	_, notice := tester.Find("Stopped reply notice")
	if !kept || !notice || page.workspaceComposerStatus() != "已停止，已保留部分输出" {
		t.Fatal("stopped state lost its kept content, notice or status", tester.Texts())
	}
	if _, shown := tester.Find("Continue stopped reply"); !shown {
		t.Fatal("a stopped external reply did not offer Continue")
	}
	saveChatScreenshot(t, tester, "fx3-1-external-stopped.png")

	if _, err = service.Turns.Send(t.Context(), session.ID, "只回答一个词：我上一条成功运行后输出的是什么文字？", nil); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, page, tester, func() bool {
		return !page.polling && !service.Runtime.HasActive() && page.detail.Session.Status == engine.Succeeded
	})
	// The handoff index is a real record and still reaches the engine.
	history, err := service.Conversations.History(t.Context(), session.ID, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	handoffs := 0
	for _, entry := range history {
		if entry.Timeline != nil && entry.Timeline.Kind == "handoff" {
			handoffs++
		}
	}
	stub.mu.Lock()
	second := stub.prompts[len(stub.prompts)-1]
	stub.mu.Unlock()
	if handoffs == 0 || !strings.Contains(second, "Bounded selection of product history") {
		t.Fatal("fixture no longer sends selected history", handoffs, second)
	}

	// Close and reopen: a fresh page reads the same durable history.
	reopened, tester := externalStopPage(t, service, session.ID)
	tester.Frame()
	if !tester.HasText("hello from codex") {
		t.Fatal("reopened conversation lost the reply", tester.Texts())
	}
	for _, text := range tester.Texts() {
		for _, leak := range []string{"Bounded product", "hidden reasoning", "branch-", "Product · "} {
			if strings.Contains(text, leak) {
				t.Fatalf("internal handoff text %q is visible: %q", leak, text)
			}
		}
	}
	for _, row := range reopened.model.Messages {
		if block := reopened.transcriptBlocks[row.ID]; block.Kind == product.BlockKindTimeline {
			t.Fatal("a timeline record became a conversation row", block)
		}
	}
	saveChatScreenshot(t, tester, "fx3-2-reopened-continued.png")
	// The composer does not clutter the input with a permanent handoff button;
	// saved handoffs remain reachable through the conversation menu.
	if _, shown := tester.Find("View context handoff"); shown {
		t.Fatal("permanent handoff button returned above the composer")
	}
	if err = workspaceTestMenu(tester, "交接记录"); err != nil {
		t.Fatal(err)
	}
	var handoffID string
	for _, block := range reopened.transcript.Blocks() {
		if block.HandoffID != "" {
			if _, ok := tester.Find("Read handoff " + block.HandoffID); ok {
				handoffID = block.HandoffID
				break
			}
		}
	}
	if handoffID == "" {
		t.Fatal("hidden handoff disappeared from its own pane", tester.Texts())
	}
	if err = tester.Click("Read handoff " + handoffID); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, reopened, tester, func() bool { return reopened.handoffs != nil && reopened.handoffs.value != nil })
	if !tester.HasText("已选入的历史") {
		t.Fatal("handoff details did not show the selected history")
	}
}

func TestWorkspaceConversationNoticesForInternalRecords(t *testing.T) {
	for _, c := range []struct {
		block product.Block
		text  string
		shown bool
	}{
		{product.Block{Kind: product.BlockKindTimeline, Name: "handoff", Text: "Bounded product Turn/Team index only."}, "", false},
		{product.Block{Kind: product.BlockKindTimeline, Name: "branch_switch", Text: "manual"}, "", false},
		{product.Block{Kind: product.BlockKindTimeline, Name: "automatic_fallback", Text: "Startup/rate-limit fallback"}, "", false},
		{product.Block{Kind: product.BlockKindTimeline, Name: "something_new", Text: "internal"}, "", false},
		{product.Block{Kind: product.BlockKindTimeline, Name: "execution_owner_failure", Text: "Execution owner did not confirm"}, "这一轮没有确认正常结束，不会自动重做。", true},
		{product.Block{Kind: product.BlockKindTimeline, Name: hub.TimelineWaitResumed, Text: "Explicit same-Turn continuation"}, "已从等待点继续。", true},
		{product.Block{Kind: product.BlockKindStatus, Name: "settlement", Status: product.BlockStatusCancelled, Text: "Attempt observation"}, "", false},
		{product.Block{Kind: product.BlockKindStatus, Name: "settlement", Status: product.BlockStatusInterrupted, Text: "Application exited without a committed terminal outcome"}, "这一轮被中断了，结果未知，不会自动重做。", true},
		{product.Block{Kind: product.BlockKindStatus, Name: "error", Status: product.BlockStatusFailed, Text: "Codex 异常退出（退出码 9）"}, "Codex 异常退出（退出码 9）", true},
		{product.Block{Kind: product.BlockKindReply, Text: "answer"}, "answer", true},
	} {
		text, shown := workspaceConversationText(c.block)
		if text != c.text || shown != c.shown {
			t.Fatalf("%s/%s: got %q %v, want %q %v", c.block.Kind, c.block.Name, text, shown, c.text, c.shown)
		}
	}
}

func TestWorkspaceComposerWaitsOnExternalEngineRequests(t *testing.T) {
	p, _, tester := nativeCardPage(t)
	if !p.workspaceComposerRunning() {
		t.Fatal("fixture Turn is not running")
	}
	tester.Frame()
	if p.workspaceComposerStatus() != "等待你的确认" || !tester.HasText("等待你的确认") || tester.HasText("正在工作…") {
		t.Fatal("a pending external approval did not show as waiting for the person", p.workspaceComposerStatus())
	}
	saveChatScreenshot(t, tester, "fx3-3-external-waiting-approval.png")
	v := p.prepareEngineInteractionScope()
	var questions []product.EngineInteraction
	for _, item := range v.items {
		if item.Event.Kind == engine.UserInputRequested {
			questions = append(questions, item)
		}
	}
	v.items = questions
	if p.workspaceComposerStatus() != "等待你的回应" {
		t.Fatal("a pending external question did not show as waiting", p.workspaceComposerStatus())
	}
	if permissions, asked := p.pendingInteractionCounts(); permissions != 0 || asked != 1 {
		t.Fatal("pending counts do not include the external engine's requests", permissions, asked)
	}
	v.items = nil
	if p.workspaceComposerStatus() != "正在工作…" {
		t.Fatal("no pending request should read as working", p.workspaceComposerStatus())
	}
}

func TestWorkspaceToolBlocksLocalizeFileRefusals(t *testing.T) {
	f := newToolBlocksFixture(t)
	var history []hub.HistoryEntry
	history = append(history, f.entries("t1", "missing", "read", show(engine.ToolDisplay{Kind: engine.ToolRead, Path: "README.md"}), nil, security.ReasonPathMissing, true, nil, nil)...)
	history = append(history, f.entries("t1", "access", "read", show(engine.ToolDisplay{Kind: engine.ToolRead, Path: "secret.txt"}), nil, security.ReasonPathAccess, true, nil, nil)...)
	history = append(history, f.entries("t1", "outside", "write", show(engine.ToolDisplay{Kind: engine.ToolEdit, Path: "/etc/hosts"}), nil, security.ReasonPathDenied, true, nil, nil)...)
	history = append(history, f.entries("t1", "ok", "read", show(engine.ToolDisplay{Kind: engine.ToolRead, Path: "src/main.go"}), nil, "package main", false, nil, nil)...)
	replaceTranscript(t, f.p, history...)
	f.p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(f.p), 1240, 1100)
	openFixtureToolProcesses(t, tester, f.p)
	for _, id := range []string{"missing", "access", "outside", "ok"} {
		connectionClick(t, tester, "Tool activity attempt-t1/"+id)
	}
	tester.Frame()
	for _, text := range []string{"这个路径不存在。", "没有权限访问这个路径。", "这个路径不在工作区内，或受保护。", "package main"} {
		if !tester.HasText(text) {
			t.Fatal("tool result line missing", text, tester.Texts())
		}
	}
	for _, english := range []string{security.ReasonPathMissing, security.ReasonPathAccess, security.ReasonPathDenied} {
		if tester.HasText(english) {
			t.Fatal("model-facing English reason shown to the person", english)
		}
	}
	saveChatScreenshot(t, tester, "fx3-4-tool-refusals-project.png")
	// The same records in a task without a project folder say so.
	f.p.detail.Session.Workspace = ""
	tester.Frame()
	if !tester.HasText("这个任务没有项目文件夹，找不到这个路径。") || !tester.HasText("这个任务没有项目文件夹，不能访问这个路径。") {
		t.Fatal("a task without a project folder did not say so", tester.Texts())
	}
	saveChatScreenshot(t, tester, "fx3-5-tool-refusals-no-project.png")
	if got := workspaceToolErrorText("exit status 2", false); got != "exit status 2" {
		t.Fatal("unknown tool failures must keep their own text", got)
	}
}
