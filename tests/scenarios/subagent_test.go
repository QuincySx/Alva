package scenarios

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestDelegatedReadWriteBatchReopensFromChildHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	model := newFakeModel(t, provider.OpenAIChatKind,
		call("delegate", "agent", `{"task":"update the two files","tools":["read","write"],"timeout_ms":30000,"max_iterations":4}`),
		call("view", "read", `{"path":"a.txt"}`),
		call("save", "write", `{"files":[{"path":"a.txt","edits":[{"old":"before","new":"after"}]},{"path":"b.txt","content":"created"}]}`),
		text("updated both files"), text("review the child changes"),
	)
	h := openHub(t, liveConfig(t, model))
	s := h.create("delegate write", dir)
	if err := h.app.Store.SetSubagentsEnabled(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := h.service().SetPermissionPolicy(ctx, s.ID, hub.PermissionFull, true); err != nil {
		t.Fatal(err)
	}
	h.send(s.ID, "delegate a file update")
	h.expect(s.ID, engine.Succeeded)
	if model.calls() != 5 {
		t.Fatalf("parent and child made %d model requests", model.calls())
	}
	for i := 1; i <= 5; i++ {
		names := checkFileContract(t, model.request(i))
		if i >= 2 && i <= 4 && (slices.Contains(names, "list_directory") || slices.Contains(names, "search_files") || slices.Contains(names, "execute_shell")) {
			t.Fatalf("child acquired ungranted workspace tools: %v", names)
		}
	}
	for name, want := range map[string]string{"a.txt": "after", "b.txt": "created"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v", name, got, err)
		}
	}
	h.reopen()
	activity, err := h.service().SessionActivity(ctx, s.ID)
	if err != nil || len(activity.Agents) != 1 {
		t.Fatalf("missing child after restart: %+v, %v", activity, err)
	}
	target, ok := activity.Agents[0].ActivityTarget()
	if !ok || len(target.Path) != 1 {
		t.Fatal("missing child link")
	}
	chunk, err := h.service().SubagentTranscripts.Tail(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	window := product.NewTranscriptWindow(0)
	window.Reset(chunk)
	b := toolBlock(t, window.Blocks(), "save")
	tab := hub.WorkspaceTab{ID: "changes", Kind: "tool-diff", BranchID: target.BranchID, URI: b.ID, Cursor: b.History}
	tab.ChildPath[0] = target.Path[0].LinkSequence
	page, err := h.service().WorkspaceResource(ctx, s.ID, tab)
	if err != nil || page.ToolDiff == nil || len(page.ToolDiff.Changes) != 2 {
		t.Fatalf("missing child review %+v, %v", page.ToolDiff, err)
	}
	for i, change := range page.ToolDiff.Changes {
		if change.Status != engine.ChangeApplied || len(change.Fragments) != 1 || change.Fragments[0].Whole != (i == 1) {
			t.Fatalf("unexpected child write %+v", change)
		}
	}
	if model.calls() != 5 {
		t.Fatal("review replayed the child")
	}
}

func TestDelegatedChildResultReturnsToTheParentAndTheTraceLinksIt(t *testing.T) {
	t.Parallel()
	model := newFakeModel(t, provider.OpenAIChatKind)
	model.next = func(r modelRequest) reply {
		switch {
		case r.answersTool():
			return text("parent saw the child")
		case r.typed("CHILD-TASK: count the files"):
			return text("CHILD-RESULT-42")
		default:
			return call("c-spawn", "agent", `{"task":"CHILD-TASK: count the files","tools":["list_directory"],"timeout_ms":30000,"max_iterations":4}`)
		}
	}
	h := openHub(t, liveConfig(t, model))
	s := h.create("delegate", "")
	ctx := context.Background()
	if err := h.app.Store.SetSubagentsEnabled(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := h.service().SetPermissionPolicy(ctx, s.ID, hub.PermissionFull, true); err != nil {
		t.Fatal(err)
	}
	h.send(s.ID, "delegate the counting")
	h.expect(s.ID, engine.Succeeded)
	if model.calls() != 3 {
		t.Fatalf("model requests %d, want root, child, root", model.calls())
	}
	// The parent model receives the child's outcome and its selected final answer inline plus a reference, readable in the parent session.
	raw := model.request(3).toolResults()["c-spawn"]
	var content string
	var result struct {
		Outcome  string `json:"outcome"`
		Selected struct {
			URI string `json:"uri"`
		} `json:"selected_output"`
		Committed bool   `json:"selected_output_committed"`
		Text      string `json:"selected_text"`
	}
	if json.Unmarshal([]byte(raw), &content) != nil {
		t.Fatalf("child result returned to the parent model: %s", raw)
	}
	if json.Unmarshal([]byte(content), &result) != nil || result.Outcome != "completed" || !result.Committed || result.Selected.URI == "" {
		t.Fatalf("child result returned to the parent model: %s", raw)
	}
	// The child's small answer is inside the receipt: the parent model does not
	// have to read it back by reference.
	if result.Text != "CHILD-RESULT-42" {
		t.Fatalf("small child answer not delivered directly: %q", content)
	}
	parentRefs, err := h.app.Repository.BoundReferences(ctx, s.ID, h.branch(s.ID).NativeSessionID)
	if err != nil {
		t.Fatal(err)
	}
	page, err := parentRefs.ReadText(ctx, result.Selected.URI, 0, 1024)
	if err != nil || page.Text != "CHILD-RESULT-42" {
		t.Fatalf("selected child answer %q %v", page.Text, err)
	}
	b := toolBlock(t, h.blocks(s.ID), "c-spawn")
	if b.Tool == nil || b.Tool.Kind != engine.ToolSubagent || b.Tool.ChildSessionID == "" || b.Tool.Jump != product.ToolJumpChild || b.Status != product.BlockStatusCompleted {
		t.Fatalf("sub-Agent block %+v / %+v", b, b.Tool)
	}
	var child *product.TraceStep
	for _, step := range h.trace(s.ID) {
		if step.Kind == product.TraceStepChild {
			step := step
			child = &step
		}
	}
	if child == nil || child.ChildLink == 0 {
		t.Fatal("trace has no enterable child step")
	}
	target, err := product.TraceTarget{SessionID: s.ID, BranchID: h.branch(s.ID).ID}.Child(*child)
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := h.service().Traces.Tail(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	w := product.NewTraceWindow(0)
	w.Reset(chunk)
	if w.NativeID() != b.Tool.ChildSessionID || len(w.Steps()) == 0 {
		t.Fatalf("child trace %q with %d steps, want child %q", w.NativeID(), len(w.Steps()), b.Tool.ChildSessionID)
	}
	// The child's own messages never flatten into the parent Message Stream.
	for _, block := range h.blocks(s.ID) {
		if block.Kind == product.BlockKindReply && contains(block.Text, "CHILD-RESULT-42") {
			t.Fatal("child reply flattened into the parent stream")
		}
	}
}
