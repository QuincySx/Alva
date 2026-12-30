package product

import (
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestBotWorkerCheckInRejectsAddressBeforeApproval(t *testing.T) {
	w := &workerReview{checkpoint: true}
	tool := &TeamTool{workerTeam: "team", step: w}
	for _, raw := range []string{
		`{"action":"check_in","body":"sample","to_worker_id":"x"}`,
		`{"action":"check_in","body":"sample","task_id":"task-x"}`,
	} {
		call := wire.ToolCall{ID: "sample", Name: "hub_team", Arguments: []byte(raw)}
		res, err := w.PrepareTool(t.Context(), abi.ToolPreparationContext{ActualTool: tool}, call)
		if err != nil || res.Result == nil || !res.Result.IsError || res.Result.Content[0].Text != invalidReviewRoute {
			t.Fatalf("invalid recipient reached approval: %+v %v", res, err)
		}
		if w.BeforeTool(t.Context(), abi.ToolExecutionContext{ActualTool: tool}, call) == nil {
			t.Fatal("allowed transformed routing fields")
		}
	}
	call := wire.ToolCall{ID: "sample2", Name: "hub_team", Arguments: []byte(`{"action":"check_in","body":"sample"}`)}
	res, err := w.PrepareTool(t.Context(), abi.ToolPreparationContext{ActualTool: tool}, call)
	if err != nil || res.Result != nil || !w.checkpoint || w.blocked != nil {
		t.Fatalf("correction blocked or bypassed review: %+v %v", res, err)
	}
}

func TestBotWorkerReviewAtomicDecision(t *testing.T) {
	ctx := t.Context()
	rt := abi.RuntimeContext{InvocationSessionID: "session"}
	w := workerReview{native: "session"}
	check := wire.ContentBlock{Kind: wire.ContentToolCall, ToolCall: &wire.ToolCall{Name: "hub_team", Arguments: []byte(`{"action":"check_in","body":"first sample"}`)}}
	write := wire.ContentBlock{Kind: wire.ContentToolCall, ToolCall: &wire.ToolCall{Name: "write"}}
	for _, batch := range [][]wire.ContentBlock{{write, check}, {check, write}, {check, check}} {
		if w.AfterModel(ctx, rt, &wire.Message{Content: batch}) == nil {
			t.Fatal("allowed simultaneous work and supervision")
		}
	}
	w.resolved(workerGuidance{Status: "answered", Decision: "clarify"})
	if w.AfterModel(ctx, rt, &wire.Message{Content: []wire.ContentBlock{write}}) == nil || w.AfterModel(ctx, rt, &wire.Message{}) == nil {
		t.Fatal("clarification pending")
	}
	if err := w.AfterModel(ctx, rt, &wire.Message{Content: []wire.ContentBlock{check}}); err != nil {
		t.Fatal(err)
	}
	w.resolved(workerGuidance{Status: "answered", Decision: "revise"})
	if err := w.AfterModel(ctx, rt, &wire.Message{Content: []wire.ContentBlock{write}}); err != nil {
		t.Fatal(err)
	}
}

// A question about a scheduled checkpoint may require a missing fact.
// The worker can collect it with an otherwise allowed read, but cannot
// publish, skip the follow-up, or use clarification to batch a write.
func TestBotWorkerReviewClarificationNeedsEvidence(t *testing.T) {
	ctx := t.Context()
	call := func(name, args string) wire.ToolCall {
		return wire.ToolCall{Name: name, Arguments: []byte(args), ID: "read-before-reply"}
	}
	message := func(c wire.ToolCall) *wire.Message {
		return &wire.Message{Content: []wire.ContentBlock{{Kind: wire.ContentToolCall, ToolCall: &c}}}
	}
	read := call("read", `{"path":"manifest"}`)
	check := call("hub_team", `{"action":"check_in","body":"new fact"}`)
	write := call("write", `{}`)
	for _, mode := range []string{"clarify", "resubmit"} {
		w := &workerReview{checkpoint: true, requireCheck: true}
		w.resolved(workerGuidance{Status: "answered", Decision: mode})
		if err := w.AfterModel(ctx, abi.RuntimeContext{}, message(read)); (err == nil) != (mode == "clarify") {
			t.Errorf("%s: read before replying: %v", mode, err)
		}
		if err := w.AfterModel(ctx, abi.RuntimeContext{}, &wire.Message{}); err == nil {
			t.Error("delivered before answering")
		}
		both := message(read)
		both.Content = append(both.Content, message(check).Content...)
		if err := w.AfterModel(ctx, abi.RuntimeContext{}, both); err == nil {
			t.Error("mixed approval and evidence")
		}
		if mode == "clarify" {
			r := supervisorRead{name: "read"}
			result, err := w.PrepareTool(ctx, abi.ToolPreparationContext{ActualTool: r}, read)
			if err != nil || result.Result != nil || w.BeforeTool(ctx, abi.ToolExecutionContext{ActualTool: r}, read) != nil {
				t.Error("read rejected despite evidence gate")
			}
			wr := supervisorRead{name: "write"}
			reject, err := w.PrepareTool(ctx, abi.ToolPreparationContext{ActualTool: wr}, write)
			if err != nil || reject.Result == nil || !reject.Result.IsError || w.BeforeTool(ctx, abi.ToolExecutionContext{ActualTool: wr}, write) == nil {
				t.Error("clarification allowed mutation")
			}
		}
		if err := w.AfterModel(ctx, abi.RuntimeContext{}, message(check)); err != nil {
			t.Error(err)
		}
		w.resolved(workerGuidance{Status: "answered", Decision: "proceed"})
		if err := w.AfterModel(ctx, abi.RuntimeContext{}, &wire.Message{}); err != nil {
			t.Error(err)
		}
	}
}
