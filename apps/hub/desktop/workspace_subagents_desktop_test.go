// INPUT: Shared bootstrap with a local streaming HTTP fixture that delegates to two real Alva children, the headless native window and explicit test consent
// OUTPUT: Sub-agent bar collapsed/expanded, row entry into the child's conversation (default 对话 with its task and streaming reply, 轨迹 on demand, read-only note, inline request card) and back to the same conversation position, per-child stop, waiting-request jump and env-gated light/dark screenshots
// POS: [L7 Hub UI test] Proves the panel observes real children, viewing never stops anything and 停止 ends only that child while the parent continues
//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/egoist/mygo/ui"
)

func saveSubagentScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_F9_SCREENSHOT_DIR")
	if dir == "" {
		dir = os.Getenv("ALVA_F9B_SCREENSHOT_DIR")
	}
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

// subagentUpstream delegates two tasks: child A thinks until it is stopped,
// child B asks to write a file; the root answers after both.
func subagentUpstream(t *testing.T, held chan<- struct{}) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages []struct {
				Role       string          `json:"role"`
				Content    json.RawMessage `json:"content"`
				ToolCallID string          `json:"tool_call_id"`
			} `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Messages) == 0 {
			http.Error(w, "bad fixture request", 400)
			return
		}
		last := input.Messages[len(input.Messages)-1]
		tool := func(index int, id, name, args string) map[string]any {
			return map[string]any{"index": index, "id": id, "type": "function", "function": map[string]any{"name": name, "arguments": args}}
		}
		finish, delta := "stop", map[string]any{}
		switch {
		case last.Role == "tool" && last.ToolCallID == "child-b-write":
			delta = map[string]any{"content": "CHILD-B-DONE"}
		case last.Role == "tool":
			delta = map[string]any{"content": "两个子智能体都已结束。"}
		case strings.Contains(string(last.Content), "CHILD-A"):
			// A streams the start of its reply, then keeps thinking.
			data, _ := json.Marshal(map[string]any{"id": "subagent-ui-fixture", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "CHILD-A 正在分析失败的测试：先读 main_test.go"}, "finish_reason": nil}}})
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
			select {
			case held <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		case strings.Contains(string(last.Content), "CHILD-B"):
			finish, delta = "tool_calls", map[string]any{"tool_calls": []any{tool(0, "child-b-write", "write_file", `{"path":"notes.txt","content":"from child b"}`)}}
		default:
			finish, delta = "tool_calls", map[string]any{"tool_calls": []any{
				tool(0, "spawn-a", "agent", `{"task":"CHILD-A 调查失败的测试","timeout_ms":60000,"max_iterations":4}`),
				tool(1, "spawn-b", "agent", `{"task":"CHILD-B 补充说明文档","tools":["write_file"],"timeout_ms":60000,"max_iterations":4}`)}}
		}
		data, _ := json.Marshal(map[string]any{"id": "subagent-ui-fixture", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestWorkspaceSubagentPanelObservesEntersAndStopsOneChild(t *testing.T) {
	held := make(chan struct{}, 1)
	upstream := subagentUpstream(t, held)
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{OpenStores: bootstrap.LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := app.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	ctx := t.Context()
	s, err := app.Service.Create(ctx, "子智能体面板", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Service.EnableDurableWaits(ctx, s.ID, false); err != nil {
		t.Fatal(err)
	}
	if err = app.Store.SetSubagentsEnabled(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(app.Service)
	p.ctx = ctx
	p.selectSession(s.ID)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	waitWorkspace(t, p, tester, func() bool { return !p.polling && p.detail.Session.ID == s.ID })
	if _, shown := tester.Find("Sub-agents"); shown {
		t.Fatal("bar shown for a Turn without sub-agents")
	}
	// Leave a file on screen while the two child runs start and report progress.
	writeResourceFiles(t, s.Workspace, map[string]string{"notes.md": "# 继续阅读的文件"})
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, tester, "Open resource workspace")
	connectionClick(t, tester, "Open resource tab")
	if err := tester.ChooseMenuItem("项目文件"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool {
		_, found := tester.Find("Open resource notes.md")
		return found
	})
	connectionClick(t, tester, "Open resource notes.md")
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == "notes.md" })
	readingTab := p.workspaceActiveResource().ID
	if _, err = app.Service.Submit(ctx, s.ID, "请并行调查失败测试并补充文档", nil); err != nil {
		t.Fatal(err)
	}
	// Explicit test consent to the two root agent calls only.
	approved := 0
	for deadline := time.Now().Add(10 * time.Second); approved < 2 && time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		pending, err := app.Service.PendingApprovals(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range pending {
			if request.ToolName == "agent" {
				if err = app.Service.RespondApproval(ctx, s.ID, request.ID, true); err != nil {
					t.Fatal(err)
				}
				approved++
			}
		}
	}
	select {
	case <-held:
	case <-time.After(10 * time.Second):
		t.Fatal("child A never started")
	}
	const working = "2 个智能体 · 工作中"
	waitWorkspace(t, p, tester, func() bool {
		panel := p.subagentPanel()
		return tester.HasText(working) && len(panel.Runs) == 2 && panel.Runs[0].BlockID != "" && panel.Runs[1].State == product.SubagentWaiting && panel.Runs[0].CanStop
	})
	const taskA, taskB = "CHILD-A 调查失败的测试", "CHILD-B 补充说明文档"
	if tab := p.workspaceActiveResource(); tab == nil || tab.ID != readingTab || p.resources.page.Body.Title != "notes.md" ||
		!p.workspaceResourcesVisible() || len(p.workspaceResourceSession().view.Tabs) != 1 || p.subagentViewing() || p.pane != "" {
		t.Fatal("child progress or its approval changed the selected file or conversation")
	}
	connectionClick(t, tester, "Open resource tab")
	if err := tester.ChooseMenuItem("后台 Agent"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool {
		return tester.HasText("2 个子 Agent 正在运行") && tester.HasText("子智能体面板")
	})
	connectionClick(t, tester, taskB)
	if p.subagentViewing() || p.pane != "" || !tester.HasText("待处理请求 1 项") {
		t.Fatal("right-side Agent details changed the main conversation or lost the waiting state", tester.Texts())
	}
	connectionClick(t, tester, "Collapse resource workspace")
	if _, shown := tester.Find("Sub-agent " + taskA); shown {
		t.Fatal("collapsed bar shows rows")
	}
	saveSubagentScreenshot(t, tester, "subagents-collapsed-light.png")
	if err = tester.Click(working); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	for _, label := range []string{"Sub-agent " + taskA, "Sub-agent " + taskB, "Stop sub-agent " + taskA, "Answer sub-agent request " + taskB} {
		if _, shown := tester.Find(label); !shown {
			t.Fatal("expanded bar is missing", label, tester.Texts())
		}
	}
	if !tester.HasText("工作中 · 思考中") || !tester.HasText("等待批准") {
		t.Fatal("rows do not show live status", tester.Texts())
	}
	saveSubagentScreenshot(t, tester, "subagents-expanded-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveSubagentScreenshot(t, tester, "subagents-expanded-dark.png")
	tester.SetDark(false)
	tester.Frame()

	// Enter child A from a scrolled-up conversation; the position survives.
	p.chat.ScrollToRow(0)
	tester.Frame()
	tester.Frame()
	beforeFirst, _ := p.chat.VisibleRows()
	rowA := p.subagentPanel().Runs[0]
	if err = tester.Click("Sub-agent " + taskA); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	// The child's conversation is the default: its task and streaming reply.
	if !p.subagentViewing() || p.subagents.trace || p.trace.active {
		t.Fatalf("row did not open the child's conversation: viewing=%v trace=%v", p.subagentViewing(), p.subagents.trace)
	}
	const draftA = "CHILD-A 正在分析失败的测试：先读 main_test.go"
	waitWorkspace(t, p, tester, func() bool {
		conversation := p.subagentConversation(rowA.Key)
		if conversation == nil || conversation.window == nil {
			return false
		}
		for _, block := range conversation.blocks {
			if block.Kind == product.BlockKindReply && block.Status == product.BlockStatusRunning && block.Text == draftA {
				return tester.HasText(taskA) && tester.HasText("返回主会话")
			}
		}
		return false
	})
	// The streamed text comes in at the reading pace.
	tester.Advance(2 * time.Second)
	tester.Frame()
	if !tester.HasText(draftA) {
		t.Fatal("the streaming reply is not shown", tester.Texts())
	}
	conversationA := p.subagentConversation(rowA.Key)
	if len(conversationA.target.Path) != 1 || conversationA.target.Path[0].LinkSequence != rowA.ChildLink {
		t.Fatalf("conversation read another child: %+v", conversationA.target)
	}
	for _, text := range []string{"子智能体由主会话驱动，不能直接发送消息", "任务", "对话", "轨迹", "工作中 · "} {
		if !tester.HasText(text) {
			t.Fatal("child view is missing", text, tester.Texts())
		}
	}
	if _, shown := tester.Find("Workspace composer region"); shown {
		t.Fatal("a child's conversation offers a composer")
	}
	saveSubagentScreenshot(t, tester, "subagent-conversation-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveSubagentScreenshot(t, tester, "subagent-conversation-dark.png")
	tester.SetDark(false)
	tester.Frame()
	// 轨迹 shows the same child's trace; 对话 comes back as it was.
	if err = tester.Click("Show sub-agent trace"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool {
		return p.subagents.trace && p.trace.active && p.trace.window != nil && !p.trace.loading && len(p.trace.steps) > 0
	})
	if p.trace.window.NativeID() != rowA.ChildSessionID || len(p.trace.target.Path) != 1 || p.trace.target.Path[0].LinkSequence != rowA.ChildLink {
		t.Fatal("child trace shows another session", p.trace.window.NativeID(), p.trace.target)
	}
	if !tester.HasText("子智能体执行记录") || tester.HasText("子智能体由主会话驱动，不能直接发送消息") {
		t.Fatal("trace mode", tester.Texts())
	}
	saveSubagentScreenshot(t, tester, "subagent-trace-light.png")
	if err = tester.Click("Show sub-agent conversation"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Advance(2 * time.Second)
	tester.Frame()
	if p.subagents.trace || p.trace.active || !tester.HasText(draftA) {
		t.Fatal("对话 did not come back", tester.Texts())
	}
	// Viewing stopped nothing.
	if live, err := app.Service.Turns.Subagents(ctx, s.ID); err != nil || len(live.Runs) != 2 || live.Runs[0].State != engine.ChildRunning || live.Runs[1].State != engine.ChildRunning {
		t.Fatal("viewing changed a child", live.Runs, err)
	}

	// 停止 in the view bar ends only child A and joins it.
	if err = tester.Click("Stop sub-agent " + taskA); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool {
		row, ok := p.subagentPanel().Find(rowA.Key)
		return ok && row.State == product.SubagentStopped && len(p.subagents.stopping) == 0
	})
	if detail, err := app.Store.Detail(ctx, s.ID); err != nil || detail.Session.Status != hub.Running {
		t.Fatal("stopping a child stopped the parent", detail.Session.Status, err)
	}
	if row := p.subagentPanel().Runs[1]; row.State != product.SubagentWaiting {
		t.Fatalf("sibling changed: %+v", row)
	}
	if !tester.HasText("已停止") || p.subagents.problem != "" {
		t.Fatal("stopped child not shown", p.subagents.problem, tester.Texts())
	}

	// Back restores the conversation where it was.
	if err = tester.Click("返回主会话"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Frame()
	if p.subagentViewing() || p.trace.active {
		t.Fatal("return did not restore the conversation")
	}
	if first, _ := p.chat.VisibleRows(); first != beforeFirst {
		t.Fatalf("conversation position moved from row %d to %d", beforeFirst, first)
	}

	// Child B's conversation shows the write it asks for with the request card
	// right after it, the same card the conversation shows.
	rowB := p.subagentPanel().Runs[1]
	if err = tester.Click("Sub-agent " + taskB); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool {
		conversation := p.subagentConversation(rowB.Key)
		return conversation != nil && conversation.window != nil && tester.HasText("需要你的允许") && tester.HasText("修改 notes.txt · +1") && tester.HasText("等待中")
	})
	if _, shown := tester.Find("Interaction card " + "pending/" + rowB.Pending[0].Key()); !shown {
		t.Fatal("inline request card is not actionable", tester.Texts())
	}
	saveSubagentScreenshot(t, tester, "subagent-approval-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveSubagentScreenshot(t, tester, "subagent-approval-dark.png")
	tester.SetDark(false)
	tester.Frame()
	if err = tester.Click("返回主会话"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Frame()
	if first, _ := p.chat.VisibleRows(); first != beforeFirst || p.subagentViewing() {
		t.Fatalf("conversation position moved from row %d to %d", beforeFirst, first)
	}

	// The waiting request's jump lands on its card. The label names the
	// wrapper around the row's 去批准 button, inside a row that is itself
	// clickable, so MyGo's Tester will not resolve the label to the button:
	// press the wrapper's center, where the button is.
	answer, shown := tester.Find("Answer sub-agent request " + taskB)
	if !shown || answer.W == 0 || answer.H == 0 {
		t.Fatal("the waiting request's jump is not shown", tester.Texts())
	}
	tester.ClickAt(answer.X+answer.W/2, answer.Y+answer.H/2)
	tester.Frame()
	tester.Frame()
	card := p.waitingCardRow()
	first, last := p.chat.VisibleRows()
	if card < 0 || card < first || card > last {
		t.Fatalf("request card row %d not in view [%d,%d]", card, first, last)
	}
	request, ok := p.subagentPanel().Runs[1].Pending[0].Approval()
	if !ok {
		t.Fatal("child B's request is not an approval")
	}
	if err = app.Service.RespondApproval(ctx, s.ID, request, true); err != nil {
		t.Fatal(err)
	}
	const finished = "2 个智能体 · 已完成"
	waitWorkspace(t, p, tester, func() bool {
		return tester.HasText(finished) && p.detail.Session.Status != hub.Running && !app.Runtime.HasActive()
	})
	if p.detail.Session.Status != engine.Succeeded {
		t.Fatal("parent did not finish", p.detail.Session.Status)
	}
	if _, shown := tester.Find("Stop sub-agent " + taskB); shown {
		t.Fatal("ended Turn still offers a stop")
	}
	if row := p.subagentPanel().Runs[0]; !row.Usage || row.StartedAt.IsZero() {
		t.Fatalf("ended rows lost the last observation: %+v", row)
	}
	tester.Frame()
	saveSubagentScreenshot(t, tester, "subagents-finished-light.png")
}
