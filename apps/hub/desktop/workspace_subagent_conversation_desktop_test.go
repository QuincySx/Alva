//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/egoist/mygo/ui"
)

func openSubagentApp(t *testing.T) *bootstrap.Application {
	t.Helper()
	// No Turn is submitted: the endpoint is never called.
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{OpenStores: bootstrap.LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: "http://127.0.0.1:9/never", Model: "fixture"}})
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
	return app
}

// recordAgentCall commits one finished product Turn whose only tool block is
// an agent call, with the given references and child session.
func recordAgentCall(t *testing.T, app *bootstrap.Application, sessionID, call, task, child string, start, end *engine.Reference) {
	t.Helper()
	ctx := t.Context()
	claim, err := app.Store.BeginTurn(ctx, sessionID, "请把这件事交给子智能体")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{
		{Kind: engine.ToolStart, ID: call, Name: "agent", Reference: start, Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, Task: task}},
		{Kind: engine.ToolEnd, ID: call, Name: "agent", Reference: end, Text: "子智能体已完成。", Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, Task: task, ChildSessionID: child, Status: "completed"}},
		{Kind: engine.Message, ID: "assistant-1", Text: "子智能体已经完成了。"},
		{Kind: engine.Completed, Outcome: engine.Succeeded},
	} {
		if err = app.Store.Record(ctx, claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = app.Store.FinishTurn(ctx, claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
}

func appendNative(t *testing.T, log interface {
	AppendRecords(context.Context, []abi.SessionRecord) ([]abi.SessionRecord, error)
}, records ...abi.SessionRecord) []abi.SessionRecord {
	t.Helper()
	for i := range records {
		records[i] = abi.BuiltinRecord(records[i])
	}
	committed, err := log.AppendRecords(t.Context(), records)
	if err != nil {
		t.Fatal(err)
	}
	return committed
}

func nativeMessage(role wire.Role, text string) *wire.Message {
	message := wire.TextMessage(role, text)
	return &message
}

func TestWorkspaceActivityOpensNestedConversationAndTraceWithoutLosingDraft(t *testing.T) {
	app := openSubagentApp(t)
	ctx := t.Context()
	s, err := app.Service.Create(ctx, "项目检查", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := app.Repository.Create(ctx, s.ID, "root", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Store.BindNative(ctx, s.ID, s.ActiveBranchID, parent.ID()); err != nil {
		t.Fatal(err)
	}
	// Neither call is in the visible Hub turn. Both parents reuse the call ID.
	for _, job := range []struct{ name, task, text string }{
		{"child-a", "检查文件接口", "先确认默认工具。"},
		{"child-b", "检查批量写入", "第二个文件匹配失败，第三个文件未执行。"},
	} {
		args, _ := json.Marshal(map[string]string{"task": job.task})
		appendNative(t, parent, abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run", Call: wire.ToolCall{ID: "check", Name: "agent", Arguments: args}}})
		child, err := app.Repository.CreateChild(ctx, s.ID, parent.ID(), job.name, "run", "check", job.name+"-scope")
		if err != nil {
			t.Fatal(err)
		}
		appendNative(t, child.Session,
			abi.SessionRecord{Kind: abi.RecordConversation, Message: nativeMessage(wire.RoleUser, job.task)},
			abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "check"}},
			abi.SessionRecord{Kind: abi.RecordConversation, Message: nativeMessage(wire.RoleAssistant, job.text)},
			abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: "check", Status: abi.OutcomeSucceeded}})
		appendNative(t, parent, abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run", CallID: "check", Status: abi.OutcomeSucceeded, Result: wire.ToolResult{CallID: "check"}}})
		parent = child.Session
	}
	p := NewNativePage(app.Service)
	p.ctx = ctx
	p.selectSession(s.ID)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == s.ID && !p.busy && !p.polling })
	p.model.Draft = "只确认失败的文件"
	p.openToolResource(hub.WorkspaceTab{Kind: "agents", Title: "后台 Agent", BranchID: s.ActiveBranchID})
	waitWorkspace(t, p, tester, func() bool { return len(p.resources.activity.snapshot.Agents) == 2 })
	connectionClick(t, tester, "检查批量写入")
	connectionClick(t, tester, "查看子任务对话")
	waitWorkspace(t, p, tester, func() bool {
		child := p.subagentConversation(p.subagents.view)
		return child != nil && child.window != nil && len(child.chat.Model.Messages) == 2
	})
	child := p.subagentConversation(p.subagents.view)
	if len(child.target.Path) != 2 || child.row.ChildSessionID != "child-b" || child.chat.Model.Messages[1].Text != "第二个文件匹配失败，第三个文件未执行。" {
		t.Fatalf("wrong child %+v %+v", child.target, child.chat.Model.Messages)
	}
	saveChatScreenshot(t, tester, "ade-nested-agent.png")
	connectionClick(t, tester, "查看子任务轨迹")
	waitWorkspace(t, p, tester, func() bool { return p.trace.active && !p.trace.loading && p.trace.window != nil })
	if !sameTraceTarget(p.trace.target, child.target) {
		t.Fatal("trace changed children")
	}
	if step := chooseMessageTrace(t, p, tester, "Message actions "+child.chat.Model.Messages[1].ID); step.RequestID != "check" || p.trace.window.NativeID() != "child-b" {
		t.Fatal("wrong nested reply", step)
	}
	if step := chooseMessageTrace(t, p, tester, "User message actions "+child.chat.Model.Messages[0].ID); step.Kind != product.TraceStepInput || p.trace.window.NativeID() != "child-b" {
		t.Fatal("wrong nested task", step)
	}
	connectionClick(t, tester, "返回主会话")
	if p.subagentViewing() || p.model.Draft != "只确认失败的文件" || !p.trace.active {
		t.Fatal("inspection changed the parent draft or view", p.model.Draft)
	}
	p.inspectActivityAgent(child.row, p.resources.epoch+1, false)
	if p.subagentViewing() {
		t.Fatal("expired activity opened a child")
	}
}

func TestWorkspaceChildReviewsOnlyItsOwnWritesAndCommandOutput(t *testing.T) {
	app := openSubagentApp(t)
	ctx := t.Context()
	s, err := app.Service.Create(ctx, "项目检查", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := app.Repository.Create(ctx, s.ID, "root", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Store.BindNative(ctx, s.ID, s.ActiveBranchID, parent.ID()); err != nil {
		t.Fatal(err)
	}
	const task = "修复配置并自测"
	appendNative(t, parent, abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run", Call: wire.ToolCall{ID: "check", Name: "agent", Arguments: json.RawMessage(`{"task":"修复配置并自测"}`)}}})
	linked, err := app.Repository.CreateChild(ctx, s.ID, parent.ID(), "test-child", "run", "check", "child-scope")
	if err != nil {
		t.Fatal(err)
	}
	appendNative(t, linked.Session, abi.SessionRecord{Kind: abi.RecordConversation, Message: nativeMessage(wire.RoleUser, task)})
	appendNative(t, parent, abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run", CallID: "check", Status: abi.OutcomeSucceeded, Result: wire.ToolResult{CallID: "check"}}})
	// Identical tool IDs, file paths and job IDs deliberately refer to
	// different writes and output under the two native owners.
	for _, log := range []storage.Session{parent, linked.Session} {
		call := func(id, name, arguments, result string) {
			t.Helper()
			appendNative(t, log,
				abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run", Call: wire.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(arguments)}}},
				abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run", CallID: id, Status: abi.OutcomeSucceeded, Result: wire.ToolResult{CallID: id, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: result}}}}})
		}
		call("save", "write", fmt.Sprintf(`{"path":"settings.go","edits":[{"old":"before","new":%q}]}`, log.ID()), `{"files":[{"path":"settings.go","status":"applied"}]}`)
		_, err = app.Repository.PutArtifact(ctx, s.ID, log.ID(), storage.ArtifactInput{Kind: "shell-stdout", Name: "b001", MediaType: "application/json", Processing: "fixture", Text: true, Data: []byte(fmt.Sprintf(`{"text":"ok %s"}`, log.ID()))})
		if err != nil {
			t.Fatal(err)
		}
		call("test", "execute_shell", `{"command":"go test ./..."}`, `{"job_id":"b001","status":{"task":{"id":"b001","kind":"local_bash","tool_use_id":"test","status":"completed"},"exit_code":0,"Reaped":true,"OutputComplete":true}}`)
	}
	p := NewNativePage(app.Service)
	p.ctx = ctx
	p.selectSession(s.ID)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == s.ID && !p.busy && !p.polling })
	p.model.Draft = "对比两次写入"
	p.openToolResource(hub.WorkspaceTab{Kind: "agents", Title: "后台 Agent", BranchID: s.ActiveBranchID})
	waitWorkspace(t, p, tester, func() bool { return len(p.resources.activity.snapshot.Agents) == 1 })
	connectionClick(t, tester, task)
	connectionClick(t, tester, "查看子任务对话")
	waitWorkspace(t, p, tester, func() bool {
		child := p.subagentConversation(p.subagents.view)
		return child != nil && len(child.tools) == 2
	})
	child := p.subagentConversation(p.subagents.view)
	binding := p.subagentBinding(child.key)
	const save, test = "subagent/test-child/save", "subagent/test-child/test"
	check := func(id, kind string) hub.WorkspaceTab {
		t.Helper()
		waitWorkspace(t, p, tester, func() bool {
			if p.resources.problem != "" {
				t.Fatal(p.resources.problem)
			}
			tab := p.workspaceActiveResource()
			return tab != nil && tab.Kind == kind && !p.resources.loading && (p.resources.page.ToolDiff != nil || p.resources.page.Command != nil)
		})
		tab := *p.workspaceActiveResource()
		if tab.URI != id || tab.Cursor != child.tools[id].reference.Sequence || tab.ChildPath[0] == 0 || tab.ChildPath[0] != child.target.Path[0].LinkSequence {
			t.Fatalf("wrong child location %+v", tab)
		}
		wrong := tab
		wrong.ChildPath[0]++
		if _, err := app.Service.WorkspaceResource(ctx, s.ID, wrong); err == nil || p.workspaceResourceSame(tab, wrong) {
			t.Fatal("unrelated link opened the child record")
		}
		return tab
	}
	connectionClick(t, tester, "Tool activity "+save)
	connectionClick(t, tester, "Open tool diff "+save)
	diff := check(save, "tool-diff")
	changes := p.resources.page.ToolDiff.Changes
	if len(changes) != 1 || changes[0].Status != engine.ChangeApplied || len(changes[0].Fragments) != 1 || changes[0].Fragments[0].New != "test-child" {
		t.Fatalf("unexpected child write %+v", changes)
	}
	connectionClick(t, tester, "Tool activity "+save)
	connectionClick(t, tester, "Tool activity "+test)
	connectionClick(t, tester, "Open command output "+test)
	output := check(test, "command-output")
	if text := p.resources.page.Command.Text(); !strings.Contains(text, "ok test-child") || strings.Contains(text, "root") {
		t.Fatal(text)
	}
	connectionClick(t, tester, "返回主会话")
	p.openToolDiff(binding, save, child.tools[save])
	if p.subagentViewing() || p.model.Draft != "对比两次写入" || p.workspaceActiveResource().ID != output.ID {
		t.Fatal("stale child action changed the active resource or parent draft")
	}
	reopened, err := app.Service.WorkspaceResource(ctx, s.ID, diff)
	if err != nil || reopened.ToolDiff == nil || len(reopened.ToolDiff.Changes) != 1 || reopened.ToolDiff.Changes[0].Fragments[0].New != "test-child" {
		t.Fatalf("child write did not reopen %+v %v", reopened, err)
	}
}

func enterOnlySubagent(t *testing.T, p *NativePage, tester *ui.Tester, task string) product.Subagent {
	t.Helper()
	waitWorkspace(t, p, tester, func() bool { return len(p.subagentPanel().Runs) == 1 && !p.polling })
	if err := tester.Click("1 个智能体 · 已完成"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Sub-agent " + task); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	return p.subagentPanel().Runs[0]
}

func TestWorkspaceSubagentConversationPagesOlderAndRestoresItsPlace(t *testing.T) {
	app := openSubagentApp(t)
	ctx := t.Context()
	s, err := app.Service.Create(ctx, "长子会话", "")
	if err != nil {
		t.Fatal(err)
	}
	parent, err := app.Repository.Create(ctx, s.ID, "native-parent", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Store.BindNative(ctx, s.ID, s.ActiveBranchID, "native-parent"); err != nil {
		t.Fatal(err)
	}
	intent := appendNative(t, parent, abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run-1", Call: wire.ToolCall{ID: "spawn-long", Name: "agent", Arguments: json.RawMessage(`{"task":"整理 60 条发现"}`)}}})[0]
	child, err := app.Repository.CreateChild(ctx, s.ID, "native-parent", "native-long", "run-1", "spawn-long", "scope")
	if err != nil {
		t.Fatal(err)
	}
	appendNative(t, child.Session, abi.SessionRecord{Kind: abi.RecordConversation, Message: nativeMessage(wire.RoleUser, "整理 60 条发现")})
	for i := range 60 {
		appendNative(t, child.Session, abi.SessionRecord{Kind: abi.RecordConversation, Message: nativeMessage(wire.RoleAssistant, fmt.Sprintf("发现 %d：这一条需要单独核对。\n\n- 位置：模块 %d\n- 结论：保留", i, i))})
	}
	outcome := appendNative(t, parent, abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run-1", CallID: "spawn-long", Status: abi.OutcomeSucceeded, Result: wire.ToolResult{CallID: "spawn-long", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: `{"child_session_id":"native-long","outcome":"completed"}`}}}}})[0]
	ref := func(record abi.SessionRecord) *engine.Reference {
		return &engine.Reference{SessionID: "native-parent", RecordID: record.ID, Sequence: record.Sequence}
	}
	recordAgentCall(t, app, s.ID, "spawn-long", "整理 60 条发现", "native-long", ref(intent), ref(outcome))

	p := NewNativePage(app.Service)
	p.ctx = ctx
	p.selectSession(s.ID)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	row := enterOnlySubagent(t, p, tester, "整理 60 条发现")
	if _, found := tester.Find("Current conversation actions"); found {
		t.Fatal("child conversation showed its parent's actions")
	}
	if row.ChildLink != 0 || row.Live {
		t.Fatalf("expected a row from the committed card alone: %+v", row)
	}
	// The card alone locates the child; the first screen is a bounded tail.
	waitWorkspace(t, p, tester, func() bool {
		conversation := p.subagentConversation(row.Key)
		return conversation != nil && conversation.window != nil && len(conversation.chat.Model.Messages) > 0
	})
	conversation := p.subagentConversation(row.Key)
	if conversation.target.Path[0].LinkSequence != child.Link.Sequence || len(conversation.chat.Model.Messages) != 40 || !conversation.window.MoreBefore() {
		t.Fatalf("tail: link %+v rows %d more %v", conversation.target.Path, len(conversation.chat.Model.Messages), conversation.window.MoreBefore())
	}
	// Scrolling to the top loads the earlier records, down to the task.
	conversation.chat.ScrollToRow(0)
	waitWorkspace(t, p, tester, func() bool {
		if first, _ := conversation.chat.VisibleRows(); first == 0 {
			conversation.chat.ScrollToRow(0)
		}
		return len(conversation.chat.Model.Messages) == 61 && !conversation.window.MoreBefore() && !conversation.loading
	})
	if first := conversation.blocks[conversation.chat.Model.Messages[0].ID]; first.Kind != product.BlockKindUser || first.Text != "整理 60 条发现" {
		t.Fatalf("paged back to %+v", first)
	}
	conversation.chat.ScrollToRow(25)
	tester.Frame()
	tester.Frame()
	tester.Advance(time.Second)
	tester.Frame()
	place, _ := conversation.chat.VisibleRows()
	if place == 0 || conversation.chat.AtEnd() {
		t.Fatalf("fixture did not leave the child mid-conversation: row %d", place)
	}
	saveSubagentScreenshot(t, tester, "subagent-paged-light.png")

	// Away and back: the child's conversation is where it was left.
	if err = tester.Click("返回主会话"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if p.subagentViewing() {
		t.Fatal("did not return to the conversation")
	}
	if _, found := tester.Find("Current conversation actions"); !found {
		t.Fatal("returning to the parent did not restore its actions")
	}
	if err = tester.Click("Sub-agent 整理 60 条发现"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		tester.Frame()
		p.poll()
	}
	tester.Frame()
	if p.subagentConversation(row.Key) != conversation {
		t.Fatal("returning rebuilt the child's conversation")
	}
	if again, _ := conversation.chat.VisibleRows(); again != place {
		t.Fatalf("child conversation moved from row %d to %d", place, again)
	}
	if err = tester.Click("跳到最新消息"); err != nil {
		t.Fatal(err)
	}
	if !conversation.chat.AtEnd() {
		t.Fatal("the floating action did not return the child conversation to its latest messages")
	}
	if app.Runtime.HasActive() {
		t.Fatal("viewing a sub-agent started execution")
	}
}

type subagentForeignRuntime struct{ engine.Runtime }

func (subagentForeignRuntime) Capabilities() engine.Capabilities { return engine.Capabilities{} }
func (subagentForeignRuntime) Execute(context.Context, engine.Request, func(engine.Event) error) error {
	panic("viewing a sub-agent must not execute")
}

func TestWorkspaceSubagentOfAnEngineWithoutRecordsKeepsTaskAndStatus(t *testing.T) {
	app := openSubagentApp(t)
	ctx := t.Context()
	if err := app.Runtime.RegisterDescriptor("foreign", engine.Descriptor{Runtime: subagentForeignRuntime{}, Config: engine.ConfigSurface{ProviderProtocol: "native"}}); err != nil {
		t.Fatal(err)
	}
	s, err := app.Service.Create(ctx, "外部引擎", "")
	if err != nil {
		t.Fatal(err)
	}
	target := app.Service.DefaultTarget
	target.EngineID = "foreign"
	branch, err := app.Store.Switch(ctx, s.ID, target, "外部引擎分支")
	if err != nil {
		t.Fatal(err)
	}
	if err = app.Store.BindNative(ctx, s.ID, branch.ID, "foreign-native"); err != nil {
		t.Fatal(err)
	}
	recordAgentCall(t, app, s.ID, "ext-1", "外部引擎的子任务", "", nil, nil)
	p := NewNativePage(app.Service)
	p.ctx = ctx
	p.selectSession(s.ID)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	row := enterOnlySubagent(t, p, tester, "外部引擎的子任务")
	waitWorkspace(t, p, tester, func() bool {
		conversation := p.subagentConversation(row.Key)
		return conversation != nil && conversation.unsupported && tester.HasText("该引擎未提供子会话记录")
	})
	for _, text := range []string{"外部引擎的子任务", "已完成", "返回主会话"} {
		if !tester.HasText(text) {
			t.Fatal("view bar is missing", text, tester.Texts())
		}
	}
	if _, shown := tester.Find("Show sub-agent trace"); shown {
		t.Fatal("a child without records offers its trace")
	}
	saveSubagentScreenshot(t, tester, "subagent-external-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveSubagentScreenshot(t, tester, "subagent-external-dark.png")
}
