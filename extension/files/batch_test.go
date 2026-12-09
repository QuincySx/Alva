package files

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/extension/toolvalidation"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestDefaultMutationCatalogAndBatchReceipts(t *testing.T) {
	w, guard, refs, tools := fileFixture(t)
	var mutations []string
	for _, tool := range FileTools(w, guard, refs, "native") {
		if !tool.IsReadOnly(wire.ToolCall{}) {
			mutations = append(mutations, tool.Name())
		}
	}
	if !slices.Equal(mutations, []string{writeFiles, editFiles}) {
		t.Fatalf("default mutations %v", mutations)
	}
	for _, tc := range []struct {
		tool, raw string
		want      []string
	}{
		{writeFiles, `{"files":[{"path":"a","content":"one two"},{"path":"b","content":""}]}`, []string{"one two", ""}},
		{writeFiles, `{"files":[{"path":"b","content":"three"}]}`, []string{"three"}},
		{editFiles, `{"files":[{"path":"a","edits":[{"old":"one","new":"1"},{"old":"two","new":""}]},{"path":"b","edits":[{"old":"three","new":"3"}]}]}`, []string{"1 ", "3"}},
		{editFiles, `{"files":[{"path":"b","edits":[{"old":"3","new":"4"}]}]}`, []string{"4"}},
	} {
		tool := tools[tc.tool]
		call := wire.ToolCall{ID: "call", Name: tc.tool, Arguments: json.RawMessage(tc.raw)}
		prep, err := toolvalidation.New().PrepareTool(t.Context(), abi.ToolPreparationContext{ActualTool: tool}, call)
		if err != nil || prep.Result != nil {
			t.Fatalf("valid schema: %+v %v", prep, err)
		}
		effect := tool.DescribeEffect(call)
		if effect.Kind != abi.EffectWrite || len(effect.Resources) != len(tc.want) || tool.Scheduling(call).Resources[0].Access != abi.AccessWrite {
			t.Fatal(effect)
		}
		result, err := executeFile(t, w, tools, tc.tool, tc.raw)
		var receipt struct{ Files []changeResult }
		if err != nil || result.IsError || json.Unmarshal([]byte(result.Content[0].Text), &receipt) != nil || len(receipt.Files) != len(tc.want) {
			t.Fatalf("%+v %v", result, err)
		}
		for i, entry := range receipt.Files {
			data, err := os.ReadFile(filepath.Join(w.Directory(), entry.Path))
			if entry.Status != "applied" || effect.Resources[i].Resource != entry.Path || err != nil || string(data) != tc.want[i] {
				t.Fatalf("%+v %q %v", entry, data, err)
			}
		}
		if tc.tool == editFiles && len(tc.want) == 2 {
			var detail struct {
				Backup       wire.Reference
				Replacements int
			}
			if err := json.Unmarshal(receipt.Files[0].Receipt, &detail); err != nil || detail.Replacements != 2 {
				t.Fatal(detail, err)
			}
			backup, err := refs.ReadText(t.Context(), detail.Backup.URI, 0, 64)
			if err != nil || backup.Text != "one two" {
				t.Fatal(backup, err)
			}
		}
	}
	for _, tc := range []struct{ tool, raw string }{
		{editFiles, `{"files":[{"path":"a","content":"oops"}]}`},
		{writeFiles, `{"files":[{"path":"a","edits":[{"old":"1","new":"!"}]}]}`},
	} {
		call := wire.ToolCall{ID: "bad", Name: tc.tool, Arguments: json.RawMessage(tc.raw)}
		prep, err := toolvalidation.New().PrepareTool(t.Context(), abi.ToolPreparationContext{ActualTool: tools[tc.tool]}, call)
		if err != nil || prep.Result == nil {
			t.Fatal("schema accepted cross-operation", tc.tool, err)
		}
		result, err := executeFile(t, w, tools, tc.tool, tc.raw)
		if err != nil || !result.IsError {
			t.Fatal("execution accepted cross-operation", tc.tool, err)
		}
	}
}

func TestWriteFilesValidatesWholeSubmission(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	for _, invalid := range []string{
		`{"path":"a","edits":[{"old":"x"}]}`, `{"path":"a","edits":[{"old":"x","new":null}]}`,
		`{"path":"a","edits":[],"content":"ambiguous"}`, `{"path":"a","content":"x","content":"y"}`,
		`{"path":"./first","content":"again"}`, `{"path":"a","content":null}`,
	} {
		raw := `{"files":[{"path":"first","content":"x"},` + invalid + `]}`
		result, err := executeFile(t, w, tools, writeFiles, raw)
		if err != nil || !result.IsError {
			t.Fatalf("accepted %s: %+v, %v", invalid, result, err)
		}
		if _, err := os.Stat(filepath.Join(w.Directory(), "first")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalid submission wrote first entry: %v", err)
		}
	}
}

func TestBatchPartialFailure(t *testing.T) {
	for _, tc := range []struct{ tool, raw string }{
		{writeFiles, `{"files":[{"path":"first","content":"done"},{"path":".env","content":"oops"},{"path":"last","content":"oops"}]}`},
		{editFiles, `{"files":[{"path":"first","edits":[{"old":"original","new":"done"}]},{"path":"keep","edits":[{"old":"missing","new":"oops"}]},{"path":"last","edits":[{"old":"x","new":"oops"}]}]}`},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			w, _, _, tools := fileFixture(t)
			for _, path := range []string{"first", "keep"} {
				if err := os.WriteFile(filepath.Join(w.Directory(), path), []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result, err := executeFile(t, w, tools, tc.tool, tc.raw)
			var receipt struct{ Files []changeResult }
			if err != nil || !result.IsError || json.Unmarshal([]byte(result.Content[0].Text), &receipt) != nil || len(receipt.Files) != 3 {
				t.Fatalf("%+v %v", result, err)
			}
			for i, status := range []string{"applied", "failed", "skipped"} {
				if receipt.Files[i].Status != status {
					t.Fatal(receipt.Files)
				}
			}
			if receipt.Files[1].Error == "" || receipt.Files[2].Receipt != nil {
				t.Fatal(receipt.Files)
			}
			for path, want := range map[string]string{"first": "done", "keep": "original"} {
				got, err := os.ReadFile(filepath.Join(w.Directory(), path))
				if err != nil || string(got) != want {
					t.Fatal(path, string(got), err)
				}
			}
			for _, path := range []string{"last", ".env"} {
				if _, err := os.Stat(filepath.Join(w.Directory(), path)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal(path, err)
				}
			}
		})
	}
}

func TestWriteFilesApprovalCoversEachMemberOnce(t *testing.T) {
	w, _, refs, _ := fileFixture(t)
	for _, tc := range []struct {
		name          string
		mode          security.PermissionMode
		rules         security.PermissionRules
		wantApprovals int
		deny          bool
	}{
		{"one approval for all paths", security.Ask, security.PermissionRules{}, 1, false},
		{"member denial overrides batch allow", security.AcceptEdits, security.PermissionRules{Allow: []string{"write_files"}, Deny: []string{"write_file(b)"}}, 0, true},
		{"member ask overrides batch allow", security.AcceptEdits, security.PermissionRules{Allow: []string{"write_files"}, Ask: []string{"write_file(a)"}}, 1, false},
		{"plural path denial", security.AcceptEdits, security.PermissionRules{Deny: []string{"write_files(b)"}}, 0, true},
		{"plan mode", security.Plan, security.PermissionRules{}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			approvals := 0
			handler := security.ApprovalFunc(func(_ context.Context, r security.ApprovalRequest) (security.ApprovalDecision, error) {
				approvals++
				if r.ToolName != writeFiles || r.CallID != "batch" || len(r.Effect.Resources) != 2 || r.ArgumentsSHA256 == "" {
					t.Fatal("approval lost scope", r)
				}
				return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
			})
			guard, err := security.NewGuard(w.Directory(), nil, w, security.NewPermissionManager(tc.mode, handler, tc.rules))
			if err != nil {
				t.Fatal(err)
			}
			tool := &fileTool{writeFiles, w, guard, refs, "native"}
			call := wire.ToolCall{ID: "batch", Name: writeFiles, Arguments: json.RawMessage(`{"files":[{"path":"a","content":"x"},{"path":"b","content":"new"}]}`)}
			exec := abi.ToolExecutionContext{SessionID: "native", RunID: "run", CallID: call.ID, Workspace: w.Directory(), ActualTool: tool}
			err = guard.Authorize(t.Context(), exec, call, tool.DescribeEffect(call))
			if tc.deny && !errors.Is(err, security.ErrPermissionDenied) || !tc.deny && err != nil || approvals != tc.wantApprovals {
				t.Fatalf("approval count %d, error %v", approvals, err)
			}
		})
	}
}

func TestWriteFilesPropagatesHostFailureAndCancellation(t *testing.T) {
	w, guard, refs, _ := fileFixture(t)
	fault := errors.New("unavailable store")
	tool := fileTool{writeFiles, w, guard, failingBackup{refs, fault}, "native"}
	call := wire.ToolCall{ID: "x", Name: writeFiles, Arguments: json.RawMessage(`{"files":[{"path":"a","content":"x"},{"path":"b","content":"y"}]}`)}
	exec := abi.ToolExecutionContext{SessionID: "native", Workspace: w.Directory(), CallID: "x", RunID: "run"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		want error
	}{{t.Context(), fault}, {ctx, context.Canceled}} {
		_, err := tool.Execute(tc.ctx, exec, call)
		if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), "remaining 1 entries skipped") {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"a", "b"} {
		if _, err := os.Stat(filepath.Join(w.Directory(), path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(path, err)
		}
	}
}
