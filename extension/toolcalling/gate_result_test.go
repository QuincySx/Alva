package toolcalling

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func execGate(t *testing.T, tool *GateTool, callID, argsJSON string) (wire.ToolResult, error) {
	t.Helper()
	return tool.Execute(context.Background(), abi.ToolExecutionContext{
		CallID:     callID,
		ActualTool: tool,
	}, wire.ToolCall{
		ID:        callID,
		Name:      tool.Name(),
		Arguments: json.RawMessage(argsJSON),
	})
}

func TestGateToolPassAndRouteValidation(t *testing.T) {
	tool := NewGateTool(GateConfig{
		AllowedRoutes: []string{"tests_green", "needs_docs", "tests_green", " "},
		RejectTarget:  "implementer",
	})

	if tool.Name() != GateToolName {
		t.Fatalf("unexpected tool name %q", tool.Name())
	}
	if tool.IsReadOnly(wire.ToolCall{}) {
		t.Fatal("GateTool must not report read-only")
	}
	if got := tool.Config(); !reflect.DeepEqual(got.AllowedRoutes, []string{"tests_green", "needs_docs"}) || got.RejectTarget != "implementer" {
		t.Fatalf("unexpected normalized config: %+v", got)
	}
	if _, ok := tool.LastSubmission(); ok {
		t.Fatal("expected no initial submission")
	}

	// Valid pass with allowed route.
	res, err := execGate(t, tool, "c1", `{"decision":"PASS","route":["tests_green"],"reason":"all unit tests passed"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected accepted pass, got tool error: %+v", res.Content)
	}

	sub, ok := tool.LastSubmission()
	if !ok {
		t.Fatal("expected recorded submission")
	}
	if sub.Decision != GateDecisionPass || !reflect.DeepEqual(sub.Route, []string{"tests_green"}) || sub.Reason != "all unit tests passed" {
		t.Fatalf("unexpected submission: %+v", sub)
	}

	// Mutating returned slice must not affect stored submission.
	sub.Route[0] = "tampered"
	again, ok := tool.LastSubmission()
	if !ok || !reflect.DeepEqual(again.Route, []string{"tests_green"}) {
		t.Fatalf("stored submission mutated through caller slice: %+v", again)
	}

	// Disallowed route on pass is rejected and preserves last valid submission.
	res, err = execGate(t, tool, "c2", `{"decision":"pass","route":["tests_green","unknown_branch"],"reason":"bad route"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].Text, "unknown_branch") {
		t.Fatalf("expected disallowed route error, got: %+v", res)
	}
	preserved, ok := tool.LastSubmission()
	if !ok || !reflect.DeepEqual(preserved.Route, []string{"tests_green"}) {
		t.Fatalf("failed validation overwrote previous submission: %+v", preserved)
	}

	// Empty route element is rejected.
	res, err = execGate(t, tool, "c3", `{"decision":"pass","route":["   "]}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].Text, "non-empty") {
		t.Fatalf("expected empty route entry error, got: %+v", res)
	}
}

func TestGateToolReworkDegradationAndRejectTarget(t *testing.T) {
	// Without RejectTarget, rework must degrade safely to fail with explicit reason.
	noTarget := NewGateTool(GateConfig{})
	res, err := execGate(t, noTarget, "c1", `{"decision":"rework","reason":"lint failed"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("degraded rework should be recorded cleanly, got error: %+v", res.Content)
	}
	sub, ok := noTarget.LastSubmission()
	if !ok {
		t.Fatal("expected recorded degraded submission")
	}
	if sub.Decision != GateDecisionFail {
		t.Fatalf("expected rework to degrade to fail, got %q", sub.Decision)
	}
	if !strings.Contains(sub.Reason, "no reject target") || !strings.Contains(sub.Reason, "lint failed") {
		t.Fatalf("expected explicit degradation reason preserving original reason, got %q", sub.Reason)
	}
	if !strings.Contains(res.Content[0].Text, `"degraded_from":"rework"`) {
		t.Fatalf("expected degraded_from metadata in tool output, got %s", res.Content[0].Text)
	}

	// Empty reason still gets an explicit degradation reason.
	res, err = execGate(t, noTarget, "c2", `{"decision":"rework"}`)
	if err != nil || res.IsError {
		t.Fatalf("unexpected failure: err=%v res=%+v", err, res)
	}
	sub, ok = noTarget.LastSubmission()
	if !ok || sub.Decision != GateDecisionFail || !strings.Contains(sub.Reason, "no reject target") {
		t.Fatalf("unexpected empty-reason degradation: %+v", sub)
	}

	// With RejectTarget configured, rework stays rework and returns reject_target.
	withTarget := NewGateTool(GateConfig{RejectTarget: "coder_node"})
	res, err = execGate(t, withTarget, "c3", `{"decision":"rework","reason":"fix edge case"}`)
	if err != nil || res.IsError {
		t.Fatalf("unexpected error with reject target: err=%v res=%+v", err, res)
	}
	sub, ok = withTarget.LastSubmission()
	if !ok || sub.Decision != GateDecisionRework || sub.Reason != "fix edge case" {
		t.Fatalf("expected rework submission preserved, got %+v", sub)
	}
	if !strings.Contains(res.Content[0].Text, `"reject_target":"coder_node"`) {
		t.Fatalf("expected reject_target in tool output, got %s", res.Content[0].Text)
	}
}

func TestGateToolHumanValidation(t *testing.T) {
	tool := NewGateTool(GateConfig{
		AllowedRoutes: []string{"security_review", "release_ops"},
	})

	// human without action_required fails.
	res, err := execGate(t, tool, "h1", `{"decision":"human","reason":"needs approval"}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].Text, "action_required") {
		t.Fatalf("expected action_required validation error, got %+v", res)
	}
	if _, ok := tool.LastSubmission(); ok {
		t.Fatal("invalid human submission must not be recorded")
	}

	// human with invalid route fails.
	res, err = execGate(t, tool, "h2", `{"decision":"human","action_required":"approve migration","route":["invalid_route"]}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].Text, "invalid_route") {
		t.Fatalf("expected route validation error on human decision, got %+v", res)
	}

	// human with non-empty action_required and allowed route succeeds.
	res, err = execGate(t, tool, "h3", `{"decision":"human","action_required":"approve prod rollout","route":["release_ops"],"reason":"high risk diff"}`)
	if err != nil || res.IsError {
		t.Fatalf("expected valid human submission, err=%v res=%+v", err, res)
	}
	sub, ok := tool.LastSubmission()
	if !ok || sub.Decision != GateDecisionHuman || sub.ActionRequired != "approve prod rollout" || !reflect.DeepEqual(sub.Route, []string{"release_ops"}) {
		t.Fatalf("unexpected recorded human submission: %+v", sub)
	}

	tool.Reset()
	if _, ok := tool.LastSubmission(); ok {
		t.Fatal("expected Reset to clear last submission")
	}
}

func TestGateToolMalformedInputsAndCancellation(t *testing.T) {
	tool := NewGateTool(GateConfig{})

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: "required"},
		{name: "bad json", raw: "{not-json", want: "invalid gate arguments"},
		{name: "unknown field", raw: `{"decision":"pass","extra":1}`, want: "invalid gate arguments"},
		{name: "trailing json", raw: `{"decision":"pass"}{"decision":"fail"}`, want: "trailing"},
		{name: "unknown decision", raw: `{"decision":"shipit"}`, want: "invalid gate decision"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := execGate(t, tool, "bad-"+tc.name, tc.raw)
			if err != nil {
				t.Fatalf("unexpected transport error: %v", err)
			}
			if !res.IsError || !strings.Contains(res.Content[0].Text, tc.want) {
				t.Fatalf("expected error containing %q, got %+v", tc.want, res)
			}
		})
	}

	// Cancelled context returns ctx.Err() directly.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := tool.Execute(ctx, abi.ToolExecutionContext{}, wire.ToolCall{
		ID:        "cancelled",
		Name:      tool.Name(),
		Arguments: json.RawMessage(`{"decision":"pass"}`),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestGateToolSchemaDeterminismAndConcurrency(t *testing.T) {
	tool := NewGateTool(GateConfig{
		AllowedRoutes: []string{"tests_green", "fast_track"},
		RejectTarget:  "fix_loop",
	})

	// Schema must be valid JSON and contain enum constraints for routes.
	var parsed map[string]any
	if err := json.Unmarshal(tool.ParametersSchema(), &parsed); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	if !strings.Contains(string(tool.ParametersSchema()), `"tests_green"`) {
		t.Fatalf("expected allowed routes embedded in schema: %s", string(tool.ParametersSchema()))
	}

	// Concurrent writes, reads, and resets must be completely race-free.
	const workers = 16
	const iters = 50
	var wg sync.WaitGroup
	wg.Add(workers * 2)

	payloads := []string{
		`{"decision":"pass","route":["tests_green"],"reason":"green"}`,
		`{"decision":"rework","reason":"retry"}`,
		`{"decision":"fail","reason":"broken"}`,
		`{"decision":"human","action_required":"review","route":["fast_track"]}`,
	}

	for w := 0; w < workers; w++ {
		w := w
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				p := payloads[(w+i)%len(payloads)]
				res, err := execGate(t, tool, "race", p)
				if err != nil || res.IsError {
					t.Errorf("concurrent execute failed: err=%v res=%+v", err, res)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				if sub, ok := tool.LastSubmission(); ok {
					if !sub.Decision.Valid() {
						t.Errorf("observed invalid decision under race: %+v", sub)
					}
					if len(sub.Route) > 0 {
						sub.Route[0] = "mutated_by_reader"
					}
				}
				if i%17 == 0 {
					tool.Reset()
				}
			}
		}()
	}
	wg.Wait()

	// Final deterministic write after concurrent storm.
	res, err := execGate(t, tool, "final", `{"decision":"pass","route":["fast_track"],"reason":"finalized"}`)
	if err != nil || res.IsError {
		t.Fatalf("final execute failed: err=%v res=%+v", err, res)
	}
	sub, ok := tool.LastSubmission()
	if !ok || sub.Decision != GateDecisionPass || !reflect.DeepEqual(sub.Route, []string{"fast_track"}) {
		t.Fatalf("unexpected final submission: %+v", sub)
	}
}
