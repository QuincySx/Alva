package files

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/extension/toolvalidation"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestEditFilesMixedBatch(t *testing.T) {
	w, _, refs, tools := fileFixture(t)
	if err := os.WriteFile(filepath.Join(w.Directory(), "a"), []byte("one two"), 0600); err != nil {
		t.Fatal(err)
	}
	arg := `{"files":[{"path":"a","edits":[{"old":"one","new":"1"},{"old":"two","new":""}]},{"path":"b","content":"new file"},{"path":"c","content":""}]}`
	tool := tools[batchToolName]
	call := wire.ToolCall{ID: "call", Name: batchToolName, Arguments: json.RawMessage(arg)}
	prep, err := toolvalidation.New().PrepareTool(t.Context(), abi.ToolPreparationContext{ActualTool: tool}, call)
	if err != nil || prep.Result != nil {
		t.Fatalf("valid batch schema: %+v %v", prep, err)
	}
	effect := tool.DescribeEffect(call)
	if tool.IsReadOnly(call) || effect.Kind != abi.EffectWrite || len(effect.Resources) != 3 || tool.Scheduling(call).Resources[0].Access != abi.AccessWrite {
		t.Fatalf("wrong effect or scheduling: %+v", effect)
	}
	result, err := executeFile(t, w, tools, batchToolName, arg)
	var receipt struct{ Files []changeResult }
	if err != nil || result.IsError || json.Unmarshal([]byte(result.Content[0].Text), &receipt) != nil || len(receipt.Files) != 3 {
		t.Fatalf("batch: %+v %v", result, err)
	}
	for i, want := range []struct{ path, content string }{{"a", "1 "}, {"b", "new file"}, {"c", ""}} {
		entry := receipt.Files[i]
		if entry.Path != want.path || entry.Status != "applied" || effect.Resources[i].Resource != entry.Path || effect.Resources[i].Access != abi.AccessWrite {
			t.Fatalf("entry %d: %+v", i, entry)
		}
		got, err := os.ReadFile(filepath.Join(w.Directory(), entry.Path))
		if err != nil || string(got) != want.content {
			t.Fatalf("file %s: %q, %v", entry.Path, got, err)
		}
	}
	var detail struct {
		Backup       wire.Reference
		Replacements int
	}
	if err := json.Unmarshal(receipt.Files[0].Receipt, &detail); err != nil || detail.Replacements != 2 {
		t.Fatal("missing edit receipt", err)
	}
	backup, err := refs.ReadText(t.Context(), detail.Backup.URI, 0, 64)
	if err != nil || backup.Text != "one two" {
		t.Fatal("missing backup", err)
	}
}

func TestEditFilesValidatesWholeSubmission(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	for _, invalid := range []string{
		`{"path":"a","edits":[{"old":"x"}]}`, `{"path":"a","edits":[{"old":"x","new":null}]}`,
		`{"path":"a","edits":[],"content":"ambiguous"}`, `{"path":"a","content":"x","content":"y"}`,
		`{"path":"./first","content":"again"}`, `{"path":"a","content":null}`,
	} {
		raw := `{"files":[{"path":"first","content":"x"},` + invalid + `]}`
		result, err := executeFile(t, w, tools, batchToolName, raw)
		if err != nil || !result.IsError {
			t.Fatalf("accepted %s: %+v, %v", invalid, result, err)
		}
		if _, err := os.Stat(filepath.Join(w.Directory(), "first")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalid submission wrote first entry: %v", err)
		}
	}
}

func TestEditFilesPartialFailure(t *testing.T) {
	for _, tc := range []struct{ name, second string }{
		{"edit mismatch", `{"path":"keep","edits":[{"old":"missing","new":"oops"}]}`},
		{"sensitive path", `{"path":".env","content":"oops"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _, _, tools := fileFixture(t)
			if err := os.WriteFile(filepath.Join(w.Directory(), "keep"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			raw := `{"files":[{"path":"first","content":"done"},` + tc.second + `,{"path":"last","content":"oops"}]}`
			result, err := executeFile(t, w, tools, batchToolName, raw)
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

func TestEditFilesApprovalCoversEachMemberOnce(t *testing.T) {
	w, _, refs, _ := fileFixture(t)
	for _, tc := range []struct {
		name          string
		mode          security.PermissionMode
		rules         security.PermissionRules
		wantApprovals int
		deny          bool
	}{
		{"one approval for all paths", security.Ask, security.PermissionRules{}, 1, false},
		{"member denial overrides batch allow", security.AcceptEdits, security.PermissionRules{Allow: []string{"edit_files"}, Deny: []string{"write_file(b)"}}, 0, true},
		{"member ask overrides batch allow", security.AcceptEdits, security.PermissionRules{Allow: []string{"edit_files"}, Ask: []string{"edit_file(a)"}}, 1, false},
		{"plan mode", security.Plan, security.PermissionRules{}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			approvals := 0
			handler := security.ApprovalFunc(func(_ context.Context, r security.ApprovalRequest) (security.ApprovalDecision, error) {
				approvals++
				if r.ToolName != batchToolName || r.CallID != "batch" || len(r.Effect.Resources) != 2 || r.ArgumentsSHA256 == "" {
					t.Fatal("approval lost scope", r)
				}
				return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
			})
			guard, err := security.NewGuard(w.Directory(), nil, w, security.NewPermissionManager(tc.mode, handler, tc.rules))
			if err != nil {
				t.Fatal(err)
			}
			tool := &fileTool{batchToolName, w, guard, refs, "native"}
			call := wire.ToolCall{ID: "batch", Name: batchToolName, Arguments: json.RawMessage(`{"files":[{"path":"a","edits":[{"old":"x","new":"y"}]},{"path":"b","content":"new"}]}`)}
			exec := abi.ToolExecutionContext{SessionID: "native", RunID: "run", CallID: call.ID, Workspace: w.Directory(), ActualTool: tool}
			err = guard.Authorize(t.Context(), exec, call, tool.DescribeEffect(call))
			if tc.deny && !errors.Is(err, security.ErrPermissionDenied) || !tc.deny && err != nil || approvals != tc.wantApprovals {
				t.Fatalf("approval count %d, error %v", approvals, err)
			}
		})
	}
}

func TestEditFilesPropagatesHostFailureAndCancellation(t *testing.T) {
	w, guard, refs, _ := fileFixture(t)
	fault := errors.New("unavailable store")
	tool := fileTool{batchToolName, w, guard, failingBackup{refs, fault}, "native"}
	call := wire.ToolCall{ID: "x", Name: batchToolName, Arguments: json.RawMessage(`{"files":[{"path":"a","content":"x"},{"path":"b","content":"y"}]}`)}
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
