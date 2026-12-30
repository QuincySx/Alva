package product

import (
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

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
