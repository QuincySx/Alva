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
	var catalog []string
	for _, tool := range FileTools(w, guard, refs, "native") {
		catalog = append(catalog, tool.Name())
		if tool.IsReadOnly(wire.ToolCall{}) != (tool.Name() != "write") {
			t.Fatal("incorrect access for", tool.Name())
		}
	}
	if !slices.Equal(catalog, []string{"read", "write", "list_directory", "search_files", "find_files"}) {
		t.Fatalf("default catalog %v", catalog)
	}
	tool := tools["write"]
	for _, tc := range []struct {
		raw          string
		want         []string
		verifyBackup bool
	}{
		{`{"files":[{"path":"a","content":"one two"},{"path":"b","content":""}]}`, []string{"one two", ""}, false},
		{`{"path":"b","content":"three"}`, []string{"three"}, false},
		{`{"files":[{"path":"a","edits":[{"old":"one","new":"1"},{"old":"two","new":""}]},{"path":"b","edits":[{"old":"three","new":"3"}]}]}`, []string{"1 ", "3"}, true},
		{`{"path":"b","edits":[{"old":"3","new":"4"}]}`, []string{"4"}, false},
		{`{"path":"a","edits":[{"old":"1","new":"2"},{"old":" ","new":"x"}]}`, []string{"2x"}, false},
		{`{"files":[{"path":"a","edits":[{"old":"2","new":"x"}]},{"path":"c","content":"new"}]}`, []string{"xx", "new"}, false},
		{`{"files":[{"path":"a","edits":[{"old":"x","new":"y","all":true}]}]}`, []string{"yy"}, false},
	} {
		call := wire.ToolCall{ID: "call", Name: "write", Arguments: json.RawMessage(tc.raw)}
		prep, err := toolvalidation.New().PrepareTool(t.Context(), abi.ToolPreparationContext{ActualTool: tool}, call)
		if err != nil || prep.Result != nil {
			t.Fatalf("valid schema: %+v %v", prep, err)
		}
		effect := tool.DescribeEffect(call)
		if effect.Kind != abi.EffectWrite || len(effect.Resources) != len(tc.want) || tool.Scheduling(call).Resources[0].Access != abi.AccessWrite {
			t.Fatal(effect)
		}
		result, err := executeFile(t, w, tools, "write", tc.raw)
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
		if tc.verifyBackup {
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
	read, err := executeFile(t, w, tools, "read", `{"path":"a"}`)
	if err != nil || read.IsError || !IsInlineFileResult("read", &read) || !strings.HasSuffix(read.Content[1].Text, "yy") {
		t.Fatal(read, err)
	}
}

func TestWriteSchemaAndExecutionRejectAmbiguousArguments(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	for _, raw := range []string{
		`{}`, `{"path":"a"}`, `{"files":[]}`, `{"path":"a","edits":[]}`,
		`{"path":"a","content":"","edits":[{"old":"x","new":"y"}]}`,
		`{"path":"a","files":[{"path":"b","content":"oops"}]}`,
		`{"content":"","files":[{"path":"b","content":"oops"}]}`,
		`{"files":[{"path":"a","edits":[{"old":"x","new":""}],"content":"oops"}]}`,
		`{"files":[{"path":"a","files":[{"path":"b","content":"oops"}]}]}`,
		`{"path":"a","edits":[{"old":"x","new":null}]}`,
		`{"path":"a","edits":[{"old":"x","new":"y","unknown":true}]}`,
		`{"path":"a","content":null}`,
	} {
		call := wire.ToolCall{ID: "bad", Name: "write", Arguments: json.RawMessage(raw)}
		tool := tools["write"]
		prep, err := toolvalidation.New().PrepareTool(t.Context(), abi.ToolPreparationContext{ActualTool: tool}, call)
		if err != nil || prep.Result == nil || tool.DescribeEffect(call).Kind != abi.EffectUnknown {
			t.Fatal("accepted invalid write", raw, err)
		}
		result, err := executeFile(t, w, tools, "write", raw)
		if err != nil || !result.IsError {
			t.Fatal("execution accepted invalid write", raw, err)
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
		result, err := executeFile(t, w, tools, "write", raw)
		if err != nil || !result.IsError {
			t.Fatalf("accepted %s: %+v, %v", invalid, result, err)
		}
		if _, err := os.Stat(filepath.Join(w.Directory(), "first")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalid submission wrote first entry: %v", err)
		}
	}
}

func TestBatchPartialFailure(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"whole", `{"files":[{"path":"first","content":"done"},{"path":".env","content":"oops"},{"path":"last","content":"oops"}]}`},
		{"mixed", `{"files":[{"path":"first","content":"done"},{"path":"keep","edits":[{"old":"missing","new":"oops"}]},{"path":"last","content":"oops"}]}`},
		{"edits", `{"files":[{"path":"first","edits":[{"old":"original","new":"done"}]},{"path":"keep","edits":[{"old":"missing","new":"oops"}]},{"path":"last","edits":[{"old":"x","new":"oops"}]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _, _, tools := fileFixture(t)
			for _, path := range []string{"first", "keep"} {
				if err := os.WriteFile(filepath.Join(w.Directory(), path), []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result, err := executeFile(t, w, tools, "write", tc.raw)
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
		{"member denial overrides batch allow", security.AcceptEdits, security.PermissionRules{Allow: []string{"write"}, Deny: []string{"write_file(b)"}}, 0, true},
		{"member ask overrides batch allow", security.AcceptEdits, security.PermissionRules{Allow: []string{"write"}, Ask: []string{"edit_file(a)"}}, 1, false},
		{"plural path denial", security.AcceptEdits, security.PermissionRules{Deny: []string{"write_files(b)"}}, 0, true},
		{"new path denial", security.AcceptEdits, security.PermissionRules{Deny: []string{"write(b)"}}, 0, true},
		{"edit rule applies to edits", security.AcceptEdits, security.PermissionRules{Allow: []string{"write"}, Deny: []string{"edit_files(a)"}}, 0, true},
		{"edit rule skips whole writes", security.AcceptEdits, security.PermissionRules{Deny: []string{"edit_file(b)"}}, 0, false},
		{"plan mode", security.Plan, security.PermissionRules{}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			approvals := 0
			handler := security.ApprovalFunc(func(_ context.Context, r security.ApprovalRequest) (security.ApprovalDecision, error) {
				approvals++
				if r.ToolName != "write" || r.CallID != "batch" || len(r.Effect.Resources) != 2 || r.ArgumentsSHA256 == "" {
					t.Fatal("approval lost scope", r)
				}
				return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
			})
			guard, err := security.NewGuard(w.Directory(), nil, w, security.NewPermissionManager(tc.mode, handler, tc.rules))
			if err != nil {
				t.Fatal(err)
			}
			tool := &fileTool{"write", w, guard, refs, "native"}
			call := wire.ToolCall{ID: "batch", Name: "write", Arguments: json.RawMessage(`{"files":[{"path":"a","edits":[{"old":"x","new":"y"}]},{"path":"b","content":"new"}]}`)}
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
	tool := fileTool{"write", w, guard, failingBackup{refs, fault}, "native"}
	call := wire.ToolCall{ID: "x", Name: "write", Arguments: json.RawMessage(`{"files":[{"path":"a","content":"x"},{"path":"b","content":"y"}]}`)}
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

func TestNativeReadPreservesReadFileDenial(t *testing.T) {
	w, _, refs, _ := fileFixture(t)
	guard, err := security.NewGuard(w.Directory(), nil, w, security.NewPermissionManager(security.AcceptEdits, nil, security.PermissionRules{Allow: []string{"read"}, Deny: []string{"read_file(restricted)"}}))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.Directory(), "restricted"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	tool := &fileTool{"read", w, guard, refs, "native"}
	call := wire.ToolCall{ID: "r", Name: "read", Arguments: json.RawMessage(`{"path":"restricted"}`)}
	exec := abi.ToolExecutionContext{SessionID: "native", RunID: "run", CallID: call.ID, Workspace: w.Directory(), ActualTool: tool}
	if err := guard.Authorize(t.Context(), exec, call, tool.DescribeEffect(call)); !errors.Is(err, security.ErrPermissionDenied) {
		t.Fatal("read_file restriction lost", err)
	}
}

func TestWriteReportsFailedEditWithoutChangingTheFile(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	const before = "first repeated repeated"
	path := filepath.Join(w.Directory(), "a")
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ edits, reason string }{
		{`[{"old":"absent","new":"x"}]`, "edits[0]: old text not found"},
		{`[{"old":"repeated","new":"x"}]`, "edits[0]: old text matched multiple times"},
		{`[{"old":"first","new":"new"},{"old":"new","new":"again"}]`, "edits[1]: old text not found"},
		{`[{"old":"first","new":"1"},{"old":"first repeated","new":"2"}]`, "overlap"},
	} {
		result, err := executeFile(t, w, tools, "write", `{"path":"a","edits":`+tc.edits+`}`)
		if err != nil || !result.IsError || !strings.Contains(result.Content[0].Text, tc.reason) {
			t.Fatalf("missing %q in %+v (%v)", tc.reason, result, err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != before {
			t.Fatal("failed edit changed the file", string(data), err)
		}
	}
}

func TestSearchFilesRegexGlobAndFindFiles(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	files := map[string]string{
		"pkg/alpha.go":               "package pkg\n\nfunc ComputeTotal(n int) int {\n\treturn n * 2\n}\n",
		"pkg/alpha_test.go":          "package pkg\n\nfunc TestComputeTotal() {}\n",
		"docs/readme.md":             "# Docs\nComputeTotal helper\n",
		".git/config":                "[core]\nComputeTotal=1\n",
		"node_modules/pkg/index.js":  "function ComputeTotal() {}\n",
	}
	for rel, content := range files {
		full := filepath.Join(w.Directory(), filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Regex + glob search finds exact line number and skips .git/node_modules/docs.
	res, err := executeFile(t, w, tools, "search_files", `{"path":".","query":"func\\s+Compute[A-Z]\\w*","regex":true,"glob":"**/*.go"}`)
	if err != nil || res.IsError {
		t.Fatalf("regex search failed: %+v %v", res, err)
	}
	var sr struct {
		Matches []struct {
			Path string `json:"path"`
			Line int    `json:"line"`
			Text string `json:"text"`
		} `json:"matches"`
		Literal bool `json:"literal"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Literal || len(sr.Matches) != 1 || sr.Matches[0].Path != "pkg/alpha.go" || sr.Matches[0].Line != 3 {
		t.Fatalf("unexpected regex search result: %+v", sr)
	}

	// Invalid regex returns a model-facing tool error, not a fatal execution error.
	badRe, err := executeFile(t, w, tools, "search_files", `{"path":".","query":"[unclosed","regex":true}`)
	if err != nil || !badRe.IsError {
		t.Fatalf("expected tool error for invalid regex, got %+v %v", badRe, err)
	}

	// find_files with default path "." and glob pattern returns sorted paths and skips .git/node_modules.
	found, err := executeFile(t, w, tools, "find_files", `{"pattern":"**/*_test.go"}`)
	if err != nil || found.IsError || !IsInlineFileResult("find_files", &found) {
		t.Fatalf("find_files failed: %+v %v", found, err)
	}
	var fr struct {
		Paths     []string `json:"paths"`
		Truncated bool     `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(found.Content[0].Text), &fr); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fr.Paths, []string{"pkg/alpha_test.go"}) {
		t.Fatalf("unexpected find_files paths: %+v", fr)
	}

	// find_files without pattern lists all non-ignored workspace files, obeying limit.
	limited, err := executeFile(t, w, tools, "find_files", `{"limit":2}`)
	if err != nil || limited.IsError {
		t.Fatalf("find_files limited failed: %+v %v", limited, err)
	}
	var lfr struct {
		Paths     []string `json:"paths"`
		Truncated bool     `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(limited.Content[0].Text), &lfr); err != nil {
		t.Fatal(err)
	}
	if len(lfr.Paths) != 2 || !lfr.Truncated {
		t.Fatalf("expected 2 paths with truncated=true, got %+v", lfr)
	}

	// Multiline ^ anchor matches functions on non-first lines and never re-anchors mid-line.
	anchored, err := executeFile(t, w, tools, "search_files", `{"path":"pkg","query":"^func ComputeTotal","regex":true,"glob":"alpha*.go"}`)
	if err != nil || anchored.IsError {
		t.Fatalf("anchored regex search failed: %+v %v", anchored, err)
	}
	var asr struct {
		Matches []struct {
			Path string `json:"path"`
			Line int    `json:"line"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(anchored.Content[0].Text), &asr); err != nil {
		t.Fatal(err)
	}
	if len(asr.Matches) != 1 || asr.Matches[0].Path != "pkg/alpha.go" || asr.Matches[0].Line != 3 {
		t.Fatalf("unexpected multiline/subdir regex search result: %+v", asr)
	}

	// Subdirectory path + relative pattern works in find_files too.
	subFind, err := executeFile(t, w, tools, "find_files", `{"path":"pkg","pattern":"alpha_test.go"}`)
	if err != nil || subFind.IsError {
		t.Fatalf("subdir find_files failed: %+v %v", subFind, err)
	}
	var sfr struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal([]byte(subFind.Content[0].Text), &sfr); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sfr.Paths, []string{"pkg/alpha_test.go"}) {
		t.Fatalf("unexpected subdir find_files result: %+v", sfr)
	}
}
