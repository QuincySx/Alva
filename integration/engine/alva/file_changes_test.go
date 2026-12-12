package alva

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/redaction"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestFileChangesPairOneCommittedWriteAndNeverCrossOwners(t *testing.T) {
	ctx := t.Context()
	repo, err := session.Open(ctx, filepath.Join(t.TempDir(), "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	log, err := repo.Create(ctx, "owner", "native", "")
	if err != nil {
		t.Fatal(err)
	}
	inspector, err := NewRepositoryInspector(repo)
	if err != nil {
		t.Fatal(err)
	}
	// Longer than a transcript input and an event preview, still a single
	// bounded write. Another run is allowed to reuse the same provider call ID.
	content := strings.Repeat("内容\n", 21000)
	args, err := json.Marshal(map[string]string{"path": "src/one.txt", "content": content})
	if err != nil {
		t.Fatal(err)
	}
	intent := func(run string, args json.RawMessage) abi.SessionRecord {
		return abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: run, Call: wire.ToolCall{ID: "same", Name: "write", Arguments: args}}})
	}
	receipt := wire.ToolResult{CallID: "same", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: `{"files":[{"path":"src/one.txt","status":"applied"}]}`}}}
	outcome := abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "first", CallID: "same", Status: abi.OutcomeSucceeded, Result: receipt}})
	records, err := log.AppendRecords(ctx, []abi.SessionRecord{intent("first", args), intent("second", json.RawMessage(`{"path":"two","content":"different"}`)), outcome})
	if err != nil {
		t.Fatal(err)
	}
	ref := func(index int) engine.Reference {
		return engine.Reference{SessionID: "native", RecordID: records[index].ID, Sequence: records[index].Sequence}
	}
	scope := engine.InspectionScope{OwnerID: "owner", NativeID: "native"}
	for _, index := range []int{0, 2} {
		changes, err := inspector.FileChanges(ctx, scope, ref(index), "same")
		if err != nil || len(changes) != 1 || changes[0].Path != "src/one.txt" || len(changes[0].Fragments) != 1 || changes[0].Fragments[0].New != content {
			t.Fatalf("wrong change at record %d (%d files) %v", index, len(changes), err)
		}
		if index == 0 && changes[0].Status != "" || index == 2 && changes[0].Status != engine.ChangeApplied {
			t.Fatalf("wrong status %s", changes[0].Status)
		}
	}
	mixed := ref(2)
	mixed.RecordID = ref(0).RecordID
	for _, tc := range []struct {
		scope engine.InspectionScope
		ref   engine.Reference
		id    string
	}{
		{engine.InspectionScope{OwnerID: "foreign", NativeID: "native"}, ref(2), "same"},
		{engine.InspectionScope{OwnerID: "owner", NativeID: "other"}, ref(2), "same"},
		{scope, mixed, "same"}, {scope, ref(2), "wrong"}, {scope, engine.Reference{}, "same"},
	} {
		if changes, err := inspector.FileChanges(ctx, tc.scope, tc.ref, tc.id); err == nil || len(changes) != 0 {
			t.Fatal("unbound reference accepted", tc)
		}
	}
}

func TestWriteChangesRedactFragmentsAndOnlyTrustOrderedReceipts(t *testing.T) {
	redactor, _ := redaction.NewRedactor()
	args := json.RawMessage(`{"files":[{"path":"a","edits":[{"old":"Authorization: Bearer fake-token","new":"","all":true}]},{"path":"b","content":""}]}`)
	for _, receipt := range []string{"", `{"files":[]}`,
		`{"files":[{"path":"b","status":"applied"},{"path":"a","status":"applied"}]}`,
		`{"files":[{"path":"a","status":"failed"},{"path":"b","status":"applied"}]}`,
		`{"files":[{"path":"a","status":"skipped"},{"path":"b","status":"skipped"}]}`,
		`{"files":[{"path":"a","status":"applied"},{"path":"b","status":"other"}]}`,
	} {
		changes := writeChanges(args, receipt, redactor)
		if len(changes) != 2 || changes[0].Status != "" || changes[1].Status != "" {
			t.Fatal("unverified results", changes)
		}
		p := changes[0].Fragments[0]
		if !p.All || !p.Partial || p.Old != "[REDACTED]" || p.New != "" || !changes[1].Fragments[0].Whole {
			t.Fatal("wrong display", changes)
		}
	}
	for _, raw := range []string{`{"path":"a","edits":[]}`, `{"path":"a","content":"x","edits":[{"old":"o","new":"n"}]}`, `{"path":"a","edits":[{"old":"o"}]}`, `{"path":"a","files":[{"path":"b","content":"x"}]}`} {
		if got := writeChanges(json.RawMessage(raw), "", redactor); len(got) > 0 {
			t.Fatal("malformed change", raw)
		}
	}
}
