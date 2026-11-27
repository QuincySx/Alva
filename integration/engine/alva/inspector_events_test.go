// INPUT: Real isolated SQLite native facts and the RepositoryInspector
// OUTPUT: Events presentation regressions: messages, typed tool displays and results, an outcome whose intent lies pages earlier, oversized bodies as truncated events, failed model outcomes, cursors and rejected search queries
// POS: [L7 Alva product adapter] Proves committed records become the same bounded events Execute emits live, without constructing an Agent
package alva

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestInspectorEventsPresentCommittedRecordsLikeLiveEvents(t *testing.T) {
	ctx := t.Context()
	repo, err := session.Open(ctx, filepath.Join(t.TempDir(), "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	log, err := repo.Create(ctx, "owner", "child", "")
	if err != nil {
		t.Fatal(err)
	}
	add := func(records ...abi.SessionRecord) []abi.SessionRecord {
		t.Helper()
		for i := range records {
			records[i] = abi.BuiltinRecord(records[i])
		}
		committed, err := log.AppendRecords(ctx, records)
		if err != nil {
			t.Fatal(err)
		}
		return committed
	}
	text := func(role wire.Role, value string) *wire.Message {
		m := wire.TextMessage(role, value)
		return &m
	}
	huge := strings.Repeat("长", eventBodyBytes/3+10)
	add(
		abi.SessionRecord{Kind: abi.RecordConversation, Message: text(wire.RoleUser, "调查失败的测试")},
		abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "r1"}},
		abi.SessionRecord{Kind: abi.RecordConversation, Message: text(wire.RoleAssistant, huge)},
		abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: "r1", Status: abi.OutcomeSucceeded}},
		abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run", Call: wire.ToolCall{ID: "sh", Name: "execute_shell", Arguments: json.RawMessage(`{"command":"go test ./..."}`)}}},
	)
	for range 2 {
		filler := make([]abi.SessionRecord, 20)
		for i := range filler {
			filler[i] = abi.SessionRecord{Kind: abi.RecordExtension, Namespace: "fixture", Type: "tick", SchemaVersion: 1, Payload: json.RawMessage(`{}`)}
		}
		add(filler...)
	}
	add(
		abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run", CallID: "sh", Status: abi.OutcomeFailed, Result: wire.ToolResult{CallID: "sh", IsError: true, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "FAIL"}}}}},
		abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "r2"}},
		abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: "r2", Status: abi.OutcomeFailed, Error: "provider unavailable"}},
	)
	inspector, err := NewRepositoryInspector(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !inspector.InspectionCapabilities().Events {
		t.Fatal("events not declared")
	}
	scope := engine.InspectionScope{OwnerID: "owner", NativeID: "child"}
	tail, err := inspector.Events(ctx, scope, engine.InspectionQuery{Before: engine.InspectionEnd, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	// The outcome's intent is 41 records earlier, two pages up: found by bounded lookback.
	if len(tail.Events) != 2 || tail.First != 29 || tail.Last != 48 || !tail.HasEarlier {
		t.Fatalf("tail page: %+v", tail)
	}
	end, failure := tail.Events[0].Event, tail.Events[1].Event
	if end.Kind != engine.ToolEnd || end.ID != "sh" || end.Name != "execute_shell" || !end.IsError || end.Text != "FAIL" || end.Display == nil || end.Display.Kind != engine.ToolCommand || end.Reference == nil || end.Reference.Sequence != 46 {
		t.Fatalf("outcome event: %+v %+v", end, end.Display)
	}
	if failure.Kind != engine.Error || failure.Text != "provider unavailable" {
		t.Fatalf("model failure: %+v", failure)
	}
	head, err := inspector.Events(ctx, scope, engine.InspectionQuery{After: 0, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(head.Events) != 3 || head.First != 1 || head.Last != 20 || !head.HasMore {
		t.Fatalf("head page: %+v", head)
	}
	input, reply, start := head.Events[0], head.Events[1].Event, head.Events[2].Event
	if input.Input != "调查失败的测试" || input.Sequence != 1 {
		t.Fatalf("task: %+v", input)
	}
	// A body over the bound is presented from metadata, marked truncated.
	if reply.Kind != engine.Message || !reply.Truncated || reply.Text == "" || len(reply.Text) > 256 || reply.Reference == nil || reply.Reference.Sequence != 3 {
		t.Fatalf("oversized reply: kind=%s truncated=%v bytes=%d", reply.Kind, reply.Truncated, len(reply.Text))
	}
	if start.Kind != engine.ToolStart || start.Display == nil || start.Display.Kind != engine.ToolCommand || start.Display.Command != "go test ./..." || string(start.Input) != `{"command":"go test ./..."}` {
		t.Fatalf("intent event: %+v %+v", start, start.Display)
	}
	// Beyond the lookback the outcome adds no display, so it cannot replace
	// the kind its start gives the call in a window that holds both.
	add(abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run", Call: wire.ToolCall{ID: "far", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}}})
	for range 4 {
		filler := make([]abi.SessionRecord, 20)
		for i := range filler {
			filler[i] = abi.SessionRecord{Kind: abi.RecordExtension, Namespace: "fixture", Type: "tick", SchemaVersion: 1, Payload: json.RawMessage(`{}`)}
		}
		add(filler...)
	}
	add(abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run", CallID: "far", Status: abi.OutcomeSucceeded, Result: wire.ToolResult{CallID: "far", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "package a"}}}}})
	far, err := inspector.Events(ctx, scope, engine.InspectionQuery{Before: engine.InspectionEnd, Limit: 20})
	if err != nil || len(far.Events) != 1 || far.Events[0].Event.ID != "far" || far.Events[0].Event.Display != nil || far.Events[0].Event.Text != "package a" {
		t.Fatalf("outcome beyond the lookback: %+v %v", far, err)
	}
	if _, err = inspector.Events(ctx, scope, engine.InspectionQuery{Limit: 20, Literal: "FAIL"}); err == nil {
		t.Fatal("events accepted a search query")
	}
	if _, err = inspector.Events(ctx, engine.InspectionScope{OwnerID: "foreign", NativeID: "child"}, engine.InspectionQuery{Limit: 20}); err == nil {
		t.Fatal("foreign owner read events")
	}
}
