// INPUT: Shared native recipe, a local streaming HTTP fixture that delegates to two real children, explicit HITL decisions and the product TurnService/Transcripts
// OUTPUT: Live sub-agent listing, waiting child request on its row, per-child stop that joins cleanup while the parent and sibling continue, and the parent's stopped receipt
// POS: [L7 Hub product test] Full SDK-backed sub-agent panel slice: real Alva children, no paid models, external CLI or user credentials
package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

// subagentFixture is an OpenAI-compatible stream: the root delegates two
// tasks at once; child A thinks until it is stopped (its request is held
// open), child B asks to write a file, and the root answers after both.
type subagentFixture struct {
	mu         sync.Mutex
	rootFinals []string // request bodies of the root's answer after the children
	held       chan struct{}
}

func (f *subagentFixture) serve(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Messages []struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
		} `json:"messages"`
	}
	body := new(strings.Builder)
	if err := json.NewDecoder(teeReader{r, body}).Decode(&input); err != nil || len(input.Messages) == 0 {
		http.Error(w, "bad fixture request", 400)
		return
	}
	last := input.Messages[len(input.Messages)-1]
	content := string(last.Content)
	finish, delta := "stop", map[string]any{}
	call := func(calls ...map[string]any) {
		finish, delta = "tool_calls", map[string]any{"tool_calls": calls}
	}
	tool := func(index int, id, name, args string) map[string]any {
		return map[string]any{"index": index, "id": id, "type": "function", "function": map[string]any{"name": name, "arguments": args}}
	}
	switch {
	case last.Role == "tool" && last.ToolCallID == "child-b-write":
		delta = map[string]any{"content": "CHILD-B-DONE"}
	case last.Role == "tool":
		f.mu.Lock()
		f.rootFinals = append(f.rootFinals, body.String())
		f.mu.Unlock()
		delta = map[string]any{"content": "ROOT-DONE"}
	case strings.Contains(content, "CHILD-A"):
		select {
		case f.held <- struct{}{}:
		default:
		}
		<-r.Context().Done() // thinks until its own context is cancelled
		return
	case strings.Contains(content, "CHILD-B"):
		call(tool(0, "child-b-write", "write_file", `{"path":"child-b.txt","content":"from child b"}`))
	default:
		call(tool(0, "spawn-a", "agent", `{"task":"CHILD-A investigate","timeout_ms":60000,"max_iterations":4}`),
			tool(1, "spawn-b", "agent", `{"task":"CHILD-B write","tools":["write_file"],"timeout_ms":60000,"max_iterations":4}`))
	}
	data, _ := json.Marshal(map[string]any{"id": "subagent-panel-fixture", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
}

type teeReader struct {
	r *http.Request
	b *strings.Builder
}

func (t teeReader) Read(p []byte) (int, error) {
	n, err := t.r.Body.Read(p)
	t.b.Write(p[:n])
	return n, err
}

// approveRootSpawns gives the explicit consent the two root agent calls ask
// for; child requests are left pending.
func approveRootSpawns(t *testing.T, a *Application, id string) {
	t.Helper()
	approved := 0
	deadline := time.Now().Add(10 * time.Second)
	for approved < 2 && time.Now().Before(deadline) {
		pending, err := a.Service.PendingApprovals(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range pending {
			if request.ToolName == "agent" {
				if err = a.Service.RespondApproval(context.Background(), id, request.ID, true); err != nil {
					t.Fatal(err)
				}
				approved++
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	if approved != 2 {
		t.Fatal("root spawns never asked for consent", approved)
	}
}

func subagentPanel(t *testing.T, a *Application, id string, live product.LiveSubagents) product.SubagentPanel {
	t.Helper()
	chunk, err := a.Service.Transcripts.Tail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	window := product.NewTranscriptWindow(0)
	window.Reset(chunk)
	pending, err := a.Service.PendingInteractions(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return product.ProjectSubagents(window.Blocks(), live, pending)
}

func TestSubagentPanelListsRealChildrenAndStopsOnlyOne(t *testing.T) {
	fixture := &subagentFixture{held: make(chan struct{}, 1)}
	upstream := httptest.NewServer(http.HandlerFunc(fixture.serve))
	defer upstream.Close()
	ctx := context.Background()
	a, err := Open(ctx, Config{OpenStores: testStores, OpenMemory: LocalMemory, OpenBindings: LocalBindings, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	s, err := createLive(a.Service, ctx, "sub-agent panel", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Store.SetSubagentsEnabled(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	if live, err := a.Service.Turns.Subagents(ctx, s.ID); err != nil || live.ExecutionID != "" || len(live.Runs) != 0 {
		t.Fatal("idle session reported sub-agents", live, err)
	}
	if _, err = a.Service.Submit(ctx, s.ID, "ROOT-DELEGATE", nil); err != nil {
		t.Fatal(err)
	}
	approveRootSpawns(t, a, s.ID)
	select {
	case <-fixture.held:
	case <-time.After(10 * time.Second):
		t.Fatal("child A never started thinking")
	}
	// Both children run: A thinks, B waits for consent to write.
	var live product.LiveSubagents
	var panel product.SubagentPanel
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if live, err = a.Service.Turns.Subagents(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		panel = subagentPanel(t, a, s.ID, live)
		if len(panel.Runs) == 2 && panel.Runs[0].BlockID != "" && panel.Runs[1].BlockID != "" && panel.Runs[1].State == product.SubagentWaiting {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !live.Controllable || live.ExecutionID == "" || len(panel.Runs) != 2 {
		t.Fatalf("live panel: %+v %+v", live, panel)
	}
	childA, childB := panel.Runs[0], panel.Runs[1]
	if childA.Task != "CHILD-A investigate" || childA.State != product.SubagentRunning || !childA.CanStop || childA.ChildSessionID == "" || childA.ChildLink == 0 || childA.StartedAt.IsZero() || childA.Activity != "" {
		t.Fatalf("thinking child row: %+v", childA)
	}
	if childB.Task != "CHILD-B write" || childB.State != product.SubagentWaiting || len(childB.Pending) != 1 || childB.Pending[0].View.Kind != product.InteractionKindPermission {
		t.Fatalf("child B's waiting request is not on its row: %+v", childB)
	}
	if panel.Summary() != product.SubagentRunning || panel.ExecutionID != live.ExecutionID {
		t.Fatal("panel summary", panel.Summary())
	}
	// A stale execution identity stops nothing.
	if err = a.Service.Turns.StopSubagent(ctx, s.ID, "stale", childA.ChildSessionID); !errors.Is(err, product.ErrSubagentNotRunning) {
		t.Fatal("stale identity stopped a child", err)
	}
	if err = a.Service.Turns.StopSubagent(ctx, s.ID, live.ExecutionID, childA.ChildSessionID); err != nil {
		t.Fatal(err)
	}
	// Joined: A has ended and closed its resources before Stop returned.
	page, err := a.Repository.Page(ctx, s.ID, childA.ChildSessionID, 0, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	lifecycles := 0
	for _, entry := range page.Entries {
		if entry.Type == "child_lifecycle" {
			lifecycles++
		}
	}
	if lifecycles < 3 {
		t.Fatalf("stop returned before the child's run end and cleanup were recorded: %d lifecycle records", lifecycles)
	}
	if live, err = a.Service.Turns.Subagents(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	stopped := map[string]engine.ChildRun{}
	for _, run := range live.Runs {
		stopped[run.SessionID] = run
	}
	if run := stopped[childA.ChildSessionID]; run.State != engine.ChildCancelled || !run.Stopped || run.EndedAt.IsZero() {
		t.Fatalf("stopped child: %+v", run)
	}
	if run := stopped[childB.ChildSessionID]; run.State != engine.ChildRunning {
		t.Fatalf("sibling was stopped too: %+v", run)
	}
	if detail, err := a.Store.Detail(ctx, s.ID); err != nil || detail.Session.Status != hub.Running {
		t.Fatal("stopping a child stopped the parent", detail.Session.Status, err)
	}
	if err = a.Service.Turns.StopSubagent(ctx, s.ID, live.ExecutionID, childA.ChildSessionID); !errors.Is(err, product.ErrSubagentNotRunning) {
		t.Fatal("stopping an ended child again", err)
	}
	// B continues once its own request is answered; the root then answers.
	request, ok := childB.Pending[0].Approval()
	if !ok {
		t.Fatal("child B's request is not an approval")
	}
	if err = a.Service.RespondApproval(ctx, s.ID, request, true); err != nil {
		t.Fatal(err)
	}
	if detail := awaitTerminal(t, a, s.ID); detail.Session.Status != engine.Succeeded {
		t.Fatal("parent did not finish", detail.Session)
	}
	fixture.mu.Lock()
	finals := append([]string(nil), fixture.rootFinals...)
	fixture.mu.Unlock()
	if len(finals) != 1 {
		t.Fatalf("root answered %d times", len(finals))
	}
	var final struct {
		Messages []struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err = json.Unmarshal([]byte(finals[0]), &final); err != nil {
		t.Fatal(err)
	}
	receipts := map[string]string{}
	for _, message := range final.Messages {
		if message.Role == "tool" {
			var text string
			if json.Unmarshal(message.Content, &text) != nil {
				text = string(message.Content)
			}
			receipts[message.ToolCallID] = text
		}
	}
	if a := receipts["spawn-a"]; !strings.Contains(a, `"stopped":true`) || !strings.Contains(a, `"outcome":"cancelled"`) {
		t.Fatalf("parent did not receive the stopped child's result: %s", a)
	}
	if b := receipts["spawn-b"]; !strings.Contains(b, `"outcome":"completed"`) || !strings.Contains(b, "CHILD-B-DONE") {
		t.Fatalf("sibling result: %s", b)
	}
	// After the Turn the owner is gone; the kept observation keeps numbers
	// but offers no control, and the committed blocks carry the outcomes.
	after, err := a.Service.Turns.Subagents(ctx, s.ID)
	if err != nil || after.ExecutionID != "" || len(after.Runs) != 0 {
		t.Fatal("ended Turn still reports live children", after, err)
	}
	kept := live.Next(after)
	ended := subagentPanel(t, a, s.ID, kept)
	if len(ended.Runs) != 2 || ended.Runs[0].State != product.SubagentStopped || ended.Runs[1].State != product.SubagentCompleted || ended.Runs[0].CanStop || ended.Summary() != product.SubagentCompleted {
		t.Fatalf("ended panel: %+v", ended)
	}
	if !ended.Runs[0].Usage || ended.Runs[0].StartedAt.IsZero() {
		t.Fatalf("kept observation lost its numbers: %+v", ended.Runs[0])
	}
}
