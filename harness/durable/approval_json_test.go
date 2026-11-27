// INPUT: Tool execution contexts and equivalent, ambiguous or changed JSON arguments.
// OUTPUT: Canonical approval comparison and actual pointer binding regressions.
// POS: [L5 optional harness test] Protects exact authorization semantics when harmless serialization changes across model calls.
package durable

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestCanonicalApprovalArguments(t *testing.T) {
	original := canonicalApprovalHash(json.RawMessage(`{"command":"line ","data":{"b":9007199254740993,"a":[1,2]}}`))
	if original == "" {
		t.Fatal("expected strict object identity")
	}
	for _, tc := range []struct {
		name, args  string
		same        bool
		unsupported bool
	}{
		{name: "key order whitespace and character escaping", args: `{ "data" : { "a" : [ 1 , 2 ], "b":9007199254740993 }, "command":"line\u0020" }`, same: true},
		{name: "changed command", args: `{"command":"line","data":{"b":9007199254740993,"a":[1,2]}}`},
		{name: "changed array order", args: `{"command":"line ","data":{"b":9007199254740993,"a":[2,1]}}`},
		{name: "distinct integer", args: `{"command":"line ","data":{"b":9007199254740992,"a":[1,2]}}`},
		{name: "distinct number representation", args: `{"command":"line ","data":{"b":9007199254740993.0,"a":[1,2]}}`},
		{name: "duplicate key", args: `{"command":"line ","command":"line "}`, unsupported: true},
		{name: "nested duplicate key", args: `{"x":[{"a":2,"\u0061":1}]}`, unsupported: true},
		{name: "folded aliases", args: `{"x":[{"K":2,"\u212a":1}]}`, unsupported: true},
		{name: "invalid Unicode", args: `{"command":"\ud800"}`, unsupported: true},
		{name: "not an object", args: `[1,2]`, unsupported: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hash := canonicalApprovalHash(json.RawMessage(tc.args))
			if tc.same != (hash == original) || tc.unsupported != (hash == "") {
				t.Fatalf("unexpected comparison hash %q", hash)
			}
		})
	}
}

func TestEquivalentApprovalKeepsRawAndEffectBoundaries(t *testing.T) {
	encode := func(binding approvalBinding) json.RawMessage {
		t.Helper()
		data, err := json.Marshal(binding)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	reviewed := approvalBinding{
		SessionID: "session", ToolName: "execute_shell", InputSummary: "test",
		ArgumentsSHA256: "reviewed raw", CanonicalArgumentsSHA256: "test command",
		Effect: abi.Effect{Kind: abi.EffectUnknown},
	}
	actual := reviewed
	actual.ArgumentsSHA256 = "reserialized raw"
	if !equivalentApproval(encode(reviewed), encode(actual)) {
		t.Fatal("eligible grant did not match an equivalent reserialization")
	}
	actual.CanonicalArgumentsSHA256 = "changed command"
	if equivalentApproval(encode(reviewed), encode(actual)) {
		t.Fatal("changed command inherited approval")
	}
	actual = reviewed
	actual.Effect.Billable = true
	if equivalentApproval(encode(reviewed), encode(actual)) {
		t.Fatal("changed billable effect inherited approval")
	}
	actual = reviewed
	actual.CanonicalArgumentsSHA256 = ""
	if equivalentApproval(encode(reviewed), encode(actual)) {
		t.Fatal("unauthorized replacement inherited a canonical grant")
	}
	if !equivalentApproval(encode(actual), encode(reviewed)) {
		t.Fatal("existing grant lost its exact raw match")
	}
	reviewed.ArgumentsSHA256 = "reserialized raw"
	if equivalentApproval(encode(actual), encode(reviewed)) {
		t.Fatal("existing raw grant was broadened")
	}

	// Canonical equality ignores uncanonicalized InputSummary differences.
	reviewed = approvalBinding{
		SessionID: "session", ToolName: "json_tool", InputSummary: `{"a":1,"b":2}`,
		ArgumentsSHA256: "raw-1", CanonicalArgumentsSHA256: "canon-same",
		Effect: abi.Effect{Kind: abi.EffectWrite},
	}
	actual = reviewed
	actual.InputSummary = `{ "b" : 2 , "a" : 1 }`
	actual.ArgumentsSHA256 = "raw-2"
	if !equivalentApproval(encode(reviewed), encode(actual)) {
		t.Fatal("equivalent canonical approval failed because raw InputSummary differed")
	}
}

func TestJSONApprovalMiddlewareBindsOnlySuppliedPointerAndInvocation(t *testing.T) {
	trusted := &guardedTool{}
	replacement := &guardedTool{}
	middleware := JSONApprovalMiddleware([]abi.Tool{trusted}).(abi.ToolWrapper)
	call := wire.ToolCall{ID: "call", Name: trusted.Name(), Arguments: json.RawMessage(`{"command":"safe"}`)}
	request := security.ApprovalRequest{SessionID: "session", RunID: "run", CallID: call.ID, ToolName: call.Name, ArgumentsSHA256: approvalSHA256(call.Arguments)}
	execution := abi.ToolExecutionContext{SessionID: request.SessionID, RunID: request.RunID, CallID: call.ID, ActualTool: trusted}
	_, err := middleware.WrapTool(t.Context(), execution, call, func(ctx context.Context, _ abi.ToolExecutionContext, actual wire.ToolCall) (wire.ToolResult, error) {
		if boundCanonicalApprovalHash(ctx, request) == "" || string(actual.Arguments) != string(call.Arguments) {
			t.Fatal("trusted call lost its argument identity or raw bytes")
		}
		changed := request
		changed.CallID = "other"
		if boundCanonicalApprovalHash(ctx, changed) != "" {
			t.Fatal("bound hash applied to another invocation")
		}
		changed = request
		changed.ArgumentsSHA256 = approvalSHA256([]byte(`{"command":"changed"}`))
		if boundCanonicalApprovalHash(ctx, changed) != "" {
			t.Fatal("bound hash applied to different raw arguments")
		}
		return wire.ToolResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	execution.ActualTool = replacement
	_, err = middleware.WrapTool(t.Context(), execution, call, func(ctx context.Context, _ abi.ToolExecutionContext, _ wire.ToolCall) (wire.ToolResult, error) {
		if boundCanonicalApprovalHash(ctx, request) != "" {
			t.Fatal("another tool pointer inherited trust")
		}
		return wire.ToolResult{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
