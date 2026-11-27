// INPUT: Shared native recipe, a local streaming HTTP fixture that delegates to two real Alva children (one streams a reply then thinks, one asks to write a file), explicit HITL decisions and the product SubagentTranscripts/TurnService
// OUTPUT: Each child's own conversation as Message Stream blocks: its task, streamed draft, typed tool block with the waiting request inline, records followed while the parent runs, the stopped child's end and the link found again after the Turn
// POS: [L7 Hub product test] Full SDK-backed F9b slice: the child view projects real native child records through the shared projection, without paid models, external CLIs or user credentials
package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

// conversationFixture delegates two tasks: child A streams the start of a
// reply and keeps thinking until stopped, child B writes a file after consent
// and answers; the root answers after both.
func conversationFixture(held chan<- struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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
		send := func(delta map[string]any, finish any) {
			data, _ := json.Marshal(map[string]any{"id": "conversation-fixture", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch {
		case last.Role == "tool" && last.ToolCallID == "child-b-write":
			send(map[string]any{"content": "CHILD-B-DONE 已写好说明"}, "stop")
		case last.Role == "tool":
			send(map[string]any{"content": "ROOT-DONE"}, "stop")
		case strings.Contains(string(last.Content), "CHILD-A"):
			send(map[string]any{"content": "CHILD-A 正在分析失败的测试"}, nil)
			w.(http.Flusher).Flush()
			select {
			case held <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		case strings.Contains(string(last.Content), "CHILD-B"):
			send(map[string]any{"tool_calls": []any{tool(0, "child-b-write", "write_file", `{"path":"child-b.txt","content":"from child b"}`)}}, "tool_calls")
		default:
			send(map[string]any{"tool_calls": []any{
				tool(0, "spawn-a", "agent", `{"task":"CHILD-A investigate","timeout_ms":60000,"max_iterations":4}`),
				tool(1, "spawn-b", "agent", `{"task":"CHILD-B write","tools":["write_file"],"timeout_ms":60000,"max_iterations":4}`)}}, "tool_calls")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}
}

func TestSubagentConversationFromARealTwoChildRun(t *testing.T) {
	held := make(chan struct{}, 1)
	upstream := httptest.NewServer(conversationFixture(held))
	defer upstream.Close()
	ctx := context.Background()
	a, err := Open(ctx, Config{OpenStores: testStores, OpenMemory: LocalMemory, OpenBindings: LocalBindings, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	s, err := createLive(a.Service, ctx, "sub-agent conversation", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Store.SetSubagentsEnabled(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Service.Submit(ctx, s.ID, "ROOT-DELEGATE", nil); err != nil {
		t.Fatal(err)
	}
	approveRootSpawns(t, a, s.ID)
	select {
	case <-held:
	case <-time.After(10 * time.Second):
		t.Fatal("child A never started")
	}
	var live product.LiveSubagents
	var panel product.SubagentPanel
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if live, err = a.Service.Turns.Subagents(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		panel = subagentPanel(t, a, s.ID, live)
		if len(panel.Runs) == 2 && panel.Runs[1].State == product.SubagentWaiting && panel.Runs[0].Reply != "" {
			break
		}
	}
	if len(panel.Runs) != 2 {
		t.Fatalf("panel: %+v", panel)
	}
	rowA, rowB := panel.Runs[0], panel.Runs[1]
	detail, err := a.Store.Detail(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	parent := product.TraceTarget{SessionID: s.ID, BranchID: detail.Session.ActiveBranchID}
	svc := a.Service.SubagentTranscripts
	open := func(row product.Subagent, near uint64) (product.TraceTarget, *product.TranscriptWindow) {
		t.Helper()
		target, err := svc.Locate(ctx, parent, row, near)
		if err != nil {
			t.Fatal(err)
		}
		chunk, err := svc.Tail(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		window := product.NewTranscriptWindow(0)
		window.Reset(chunk)
		return target, window
	}
	pending := func() []product.Interaction {
		items, err := a.Service.PendingInteractions(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}

	// A: its task and the reply it streams, not yet committed.
	_, windowA := open(rowA, 0)
	blocksA, _ := product.ProjectSubagentConversation(windowA.Blocks(), rowA, pending())
	if len(blocksA) != 2 || blocksA[0].Kind != product.BlockKindUser || blocksA[0].Text != "CHILD-A investigate" ||
		blocksA[1].Kind != product.BlockKindReply || blocksA[1].Status != product.BlockStatusRunning || blocksA[1].Text != "CHILD-A 正在分析失败的测试" {
		t.Fatalf("child A conversation: %+v", blocksA)
	}

	// B: its task and the write it asks for, the request inline after it.
	targetB, windowB := open(rowB, 0)
	blocksB, actions := product.ProjectSubagentConversation(windowB.Blocks(), rowB, pending())
	if len(blocksB) != 3 || blocksB[0].Text != "CHILD-B write" || blocksB[1].Kind != product.BlockKindTool || blocksB[1].Tool == nil ||
		blocksB[1].Tool.Kind != engine.ToolEdit || blocksB[1].Tool.Path != "child-b.txt" || blocksB[1].Status != product.BlockStatusWaiting ||
		blocksB[2].Kind != product.BlockKindInteraction || blocksB[2].Interaction.State != product.InteractionWaiting {
		t.Fatalf("child B conversation: %+v", blocksB)
	}
	item, ok := actions[blocksB[2].ID]
	if !ok || item.NativeSessionID != rowB.ChildSessionID {
		t.Fatalf("inline request is not actionable: %+v", actions)
	}
	if err = a.Service.RespondInteraction(ctx, s.ID, item, product.InteractionResponse{Allow: true}); err != nil {
		t.Fatal(err)
	}
	// While the parent still runs (A thinks), B's new records stream in.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		newer, err := svc.Newer(ctx, targetB, windowB.Last())
		if err != nil {
			t.Fatal(err)
		}
		windowB.ApplyNewer(newer)
		if blocks := windowB.Blocks(); len(blocks) == 3 && blocks[2].Kind == product.BlockKindReply {
			break
		}
	}
	blocks := windowB.Blocks()
	if len(blocks) != 3 || blocks[1].Status != product.BlockStatusCompleted || blocks[2].Text != "CHILD-B-DONE 已写好说明" {
		t.Fatalf("child B after consent: %+v", blocks)
	}
	if detail, err = a.Store.Detail(ctx, s.ID); err != nil || detail.Session.Status != hub.Running {
		t.Fatal("parent stopped before B's records were followed", detail.Session.Status, err)
	}

	// A stopped child shows no draft any more.
	if err = a.Service.Turns.StopSubagent(ctx, s.ID, live.ExecutionID, rowA.ChildSessionID); err != nil {
		t.Fatal(err)
	}
	if live, err = a.Service.Turns.Subagents(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	stopped, _ := subagentPanel(t, a, s.ID, live).Find(rowA.Key)
	if stopped.State != product.SubagentStopped || stopped.Reply != "" {
		t.Fatalf("stopped row: %+v", stopped)
	}
	if blocksA, _ = product.ProjectSubagentConversation(windowA.Blocks(), stopped, nil); len(blocksA) != 1 {
		t.Fatalf("stopped child kept its draft: %+v", blocksA)
	}
	if detail := awaitTerminal(t, a, s.ID); detail.Session.Status != engine.Succeeded {
		t.Fatal("parent did not finish", detail.Session)
	}

	// After the Turn, a row from the committed blocks alone finds the same
	// child through the agent call's record.
	chunk, err := a.Service.Transcripts.Tail(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	window := product.NewTranscriptWindow(0)
	window.Reset(chunk)
	ended := product.ProjectSubagents(window.Blocks(), product.LiveSubagents{SessionID: s.ID}, nil)
	if len(ended.Runs) != 2 || ended.Runs[1].ChildLink != 0 || ended.Runs[1].ChildSessionID != rowB.ChildSessionID {
		t.Fatalf("block-only rows: %+v", ended.Runs)
	}
	var near uint64
	for _, b := range window.Blocks() {
		if b.ID == ended.Runs[1].BlockID && b.Ref != nil {
			near = b.Ref.Sequence
		}
	}
	again, err := svc.Locate(ctx, parent, ended.Runs[1], near)
	if err != nil || len(again.Path) != 1 || again.Path[0] != targetB.Path[0] {
		t.Fatalf("block-only row found %+v (want %+v): %v", again, targetB, err)
	}
	if blocks, _ := product.ProjectSubagentConversation(windowB.Blocks(), ended.Runs[1], nil); len(blocks) != 3 || blocks[1].Status != product.BlockStatusCompleted {
		t.Fatalf("ended child B: %+v", blocks)
	}
}
