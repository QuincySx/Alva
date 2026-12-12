package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/extension/toolvalidation"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func fileFixture(t *testing.T) (*workspacefs.Workspace, *security.Guard, agentcontext.ReferenceBackend, map[string]abi.Tool) {
	t.Helper()
	workspace, err := workspacefs.OpenWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { workspace.Close() })
	guard, err := security.NewGuard(workspace.Directory(), nil, workspace, security.NewPermissionManager(security.AcceptEdits, nil))
	if err != nil {
		t.Fatal(err)
	}
	backend, err := agentcontext.NewMemoryReferences("native", 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	tools := make(map[string]abi.Tool)
	for _, tool := range append(SingleFileTools(workspace, guard, backend, "native"), FileTools(workspace, guard, backend, "native")...) {
		tools[tool.Name()] = tool
	}
	return workspace, guard, backend, tools
}
func executeFile(t *testing.T, w *workspacefs.Workspace, tools map[string]abi.Tool, name, args string) (wire.ToolResult, error) {
	t.Helper()
	return tools[name].Execute(context.Background(), abi.ToolExecutionContext{SessionID: "native", RunID: "run", CallID: "call", Workspace: w.Directory()}, wire.ToolCall{ID: "call", Name: name, Arguments: json.RawMessage(args)})
}
func TestFileReadsUseReferencesAndEditsRetainBackup(t *testing.T) {
	w, _, backend, tools := fileFixture(t)
	original := strings.Repeat("中文 old\n", 1000)
	if err := os.WriteFile(filepath.Join(w.Directory(), "log.txt"), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := executeFile(t, w, tools, "read_file", `{"path":"log.txt"}`)
	if err != nil || result.IsError || !IsInlineFileResult("read_file", &result) || !strings.HasSuffix(result.Content[1].Text, original) {
		t.Fatalf("read: %+v %v", result, err)
	}
	ref := result.Content[0].Reference
	page, err := backend.ReadText(context.Background(), ref.URI, 0, 128)
	if err != nil || !strings.HasPrefix(page.Text, "中文 old") {
		t.Fatalf("reference: %+v %v", page, err)
	}
	result, err = executeFile(t, w, tools, "edit_file", `{"path":"log.txt","old":"old","new":"new"}`)
	if err != nil || !result.IsError {
		t.Fatal("ambiguous edit did not stay business failure")
	}
	unchanged, _ := os.ReadFile(filepath.Join(w.Directory(), "log.txt"))
	if string(unchanged) != original {
		t.Fatal("ambiguous edit mutated file")
	}
	result, err = executeFile(t, w, tools, "edit_file", `{"path":"log.txt","old":"old","new":"new","all":true}`)
	if err != nil || result.IsError {
		t.Fatalf("edit: %+v %v", result, err)
	}
	var value struct {
		Backup        *wire.Reference `json:"backup"`
		FirstEditByte *int            `json:"first_edit_byte"`
	}
	if err = json.Unmarshal([]byte(result.Content[0].Text), &value); err != nil || value.Backup == nil {
		t.Fatal("missing backup")
	}
	backup, err := backend.ReadText(context.Background(), value.Backup.URI, 0, 128)
	if err != nil || !strings.HasPrefix(backup.Text, "中文 old") {
		t.Fatal("backup did not retain prior bytes")
	}
	changed, _ := os.ReadFile(filepath.Join(w.Directory(), "log.txt"))
	if !strings.HasPrefix(string(changed), "中文 new") {
		t.Fatal("edit not applied")
	}
	if value.FirstEditByte == nil || *value.FirstEditByte != len("中文 ") {
		t.Fatalf("wrong first edit offset: %v", value.FirstEditByte)
	}
	result, err = executeFile(t, w, tools, "read_file", fmt.Sprintf(`{"path":"log.txt","offset":%d,"limit":3}`, *value.FirstEditByte))
	if err != nil || result.IsError || !strings.HasSuffix(result.Content[1].Text, "\nnew") {
		t.Fatalf("targeted read missed the edit: %+v %v", result, err)
	}
}
func TestFileSafetyAndActualSessionBinding(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("outside secret"), 0600)
	os.Symlink(outside, filepath.Join(w.Directory(), "alias"))
	os.WriteFile(filepath.Join(w.Directory(), ".env"), []byte("private"), 0600)
	for _, path := range []string{"../escape", ".env", "alias", outside} {
		data, _ := json.Marshal(map[string]string{"path": path})
		result, err := executeFile(t, w, tools, "read_file", string(data))
		if err != nil || !result.IsError || len(result.Content) != 1 || result.Content[0].Reference != nil || strings.Contains(result.Content[0].Text, "secret") {
			t.Errorf("unsafe read must be a model-visible denial without content: %q %+v %v", path, result, err)
		}
	}
	_, err := tools["write_file"].Execute(context.Background(), abi.ToolExecutionContext{SessionID: "foreign", Workspace: w.Directory()}, wire.ToolCall{ID: "call", Name: "write_file", Arguments: json.RawMessage(`{"path":"x","content":"bad"}`)})
	if err == nil {
		t.Fatal("foreign session borrowed file tool")
	}
	for _, args := range []string{`{"path":"x"}`, `{"path":"x","content":"x","old":"not allowed"}`} {
		result, err := executeFile(t, w, tools, "write_file", args)
		if err != nil || !result.IsError {
			t.Fatal("invalid file args must be explicit business failure")
		}
	}
	os.WriteFile(filepath.Join(w.Directory(), "binary"), []byte{255, 0}, 0600)
	result, err := executeFile(t, w, tools, "write_file", `{"path":"binary","content":"replace"}`)
	if err != nil || !result.IsError {
		t.Fatal("binary overwrite accepted without backup")
	}
}
func TestBoundedLiteralSearchDoesNotReadSensitiveText(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	os.WriteFile(filepath.Join(w.Directory(), "a.txt"), []byte("needle 中文 text"), 0600)
	os.WriteFile(filepath.Join(w.Directory(), ".env"), []byte("needle private"), 0600)
	result, err := executeFile(t, w, tools, "search_files", `{"path":".","query":"needle"}`)
	if err != nil || result.IsError {
		t.Fatal(err)
	}
	if strings.Contains(result.Content[0].Text, "private") || !strings.Contains(result.Content[0].Text, "a.txt") {
		t.Fatalf("bad search: %s", result.Content[0].Text)
	}
}

type failingBackup struct {
	agentcontext.ReferenceBackend
	err error
}

func (backend failingBackup) StoreText(context.Context, string) (wire.Reference, error) {
	return wire.Reference{}, backend.err
}

func TestBackupFailurePreventsActualWriteAndRemainsExecutionError(t *testing.T) {
	w, guard, references, _ := fileFixture(t)
	path := filepath.Join(w.Directory(), "original.txt")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("reference store unavailable")
	tools := map[string]abi.Tool{}
	for _, tool := range SingleFileTools(w, guard, failingBackup{references, failure}, "native") {
		tools[tool.Name()] = tool
	}
	result, err := executeFile(t, w, tools, "write_file", `{"path":"original.txt","content":"replacement"}`)
	actual, readErr := os.ReadFile(path)
	if !errors.Is(err, failure) || result.IsError || readErr != nil || string(actual) != "original" {
		t.Fatal("backup failure was downgraded or changed the actual file", result, err, string(actual), readErr)
	}
}

// Ordinary file problems are results the model can correct, not run failures.
func TestOrdinaryFileFailuresAreModelVisibleResults(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	if err := os.Mkdir(filepath.Join(w.Directory(), "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string][2]string{
		"missing":       {"read_file", `{"path":"nope.txt"}`},
		"directory":     {"read_file", `{"path":"dir"}`},
		"missing dir":   {"list_directory", `{"path":"nodir"}`},
		"edit missing":  {"edit_file", `{"path":"nope.txt","old":"a","new":"b"}`},
		"write to dir":  {"write_file", `{"path":"dir","content":"x"}`},
		"empty path":    {"read_file", `{"path":""}`},
		"oversize body": {"write_file", `{"path":"big","content":"` + strings.Repeat("a", 1<<20+1) + `"}`},
	} {
		result, err := executeFile(t, w, tools, call[0], call[1])
		if err != nil || !result.IsError || len(result.Content) != 1 || result.Content[0].Text == "" {
			t.Errorf("%s: want error result, got %+v err=%v", name, result, err)
		}
	}
}

func TestEmptyPathRejectedBySchemaValidationBeforeApproval(t *testing.T) {
	_, _, _, tools := fileFixture(t)
	validator := toolvalidation.New()
	for _, name := range []string{"read_file", "list_directory", "write_file", "edit_file", "search_files"} {
		args := `{"path":""}`
		switch name {
		case "write_file":
			args = `{"path":"","content":"x"}`
		case "edit_file":
			args = `{"path":"","old":"a","new":"b"}`
		case "search_files":
			args = `{"path":"","query":"q"}`
		}
		prep, err := validator.PrepareTool(context.Background(), abi.ToolPreparationContext{ActualTool: tools[name]}, wire.ToolCall{
			ID:        "c1",
			Name:      name,
			Arguments: json.RawMessage(args),
		})
		if err != nil || prep.Result == nil || !prep.Result.IsError {
			t.Fatalf("%s empty path escaped schema validation: prep=%+v err=%v", name, prep, err)
		}
	}
}

func TestReadFilePageCursors(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	smallFile := strings.Repeat("x", 13031)
	for _, tc := range []struct {
		name, text, args, want string
		invalid                bool
	}{
		{"empty", "", "", "[bytes 0..0 of 0; EOF]\n", false},
		{"whole small file", smallFile, "", "[bytes 0..13031 of 13031; EOF]\n" + smallFile, false},
		{"small file excerpt", smallFile, `,"limit":4000`, "[bytes 0..4000 of 13031; next_offset=4000]\n" + smallFile[:4000], false},
		{"small file remainder", smallFile, `,"offset":4000`, "[bytes 4000..13031 of 13031; EOF]\n" + smallFile[4000:], false},
		{"selected", "ab\n你好", `,"offset":3,"limit":3`, "[bytes 3..6 of 9; next_offset=6]\n你", false},
		{"continued", "ab\n你好", `,"offset":6`, "[bytes 6..9 of 9; EOF]\n好", false},
		{"line ceiling", strings.Repeat("x\n", 5000) + "tail", "", "[bytes 0..10000 of 10004; next_offset=10000]\n" + strings.Repeat("x\n", 5000), false},
		{"line continuation", strings.Repeat("x\n", 5000) + "tail", `,"offset":10000`, "[bytes 10000..10004 of 10004; EOF]\ntail", false},
		{"explicit max", "x", `,"limit":102400`, "[bytes 0..1 of 1; EOF]\nx", false},
		{"above max", "x", `,"limit":102401`, "", true},
		{"byte ceiling", strings.Repeat("x", maxReadBytes-1) + "甲z", "", fmt.Sprintf("[bytes 0..%d of %d; next_offset=%d]\n", maxReadBytes-1, maxReadBytes+3, maxReadBytes-1) + strings.Repeat("x", maxReadBytes-1), false},
		{"mid rune", "你好", `,"offset":2`, "", true},
		{"beyond EOF", "a", `,"offset":2`, "", true},
		{"too small", "你", `,"limit":1`, "", true},
		{"NUL binary", "private\x00data", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(w.Directory(), "note"), []byte(tc.text), 0600); err != nil {
				t.Fatal(err)
			}
			r, err := executeFile(t, w, tools, "read_file", `{"path":"note"`+tc.args+"}")
			if err != nil || r.IsError != tc.invalid {
				t.Fatalf("unexpected result: error=%v tool error=%t", err, r.IsError)
			}
			if !tc.invalid && (!IsInlineFileResult("read_file", &r) || r.Content[1].Text != tc.want) {
				t.Fatal("incorrect inline page or continuation cursor")
			}
		})
	}
}

func TestDirectoryListingShowsFileBytesBeforeRead(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	for name, body := range map[string]string{"unicode.txt": "汉字", "empty": "", ".env": "hidden"} {
		if err := os.WriteFile(filepath.Join(w.Directory(), name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(w.Directory(), "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("unicode.txt", filepath.Join(w.Directory(), "link")); err != nil {
		t.Fatal(err)
	}
	r, err := executeFile(t, w, tools, "list_directory", `{"path":"."}`)
	if err != nil || !IsInlineFileResult("list_directory", &r) {
		t.Fatal(err, r)
	}
	var listing workspacefs.DirectoryListing
	if err := json.Unmarshal([]byte(r.Content[0].Text), &listing); err != nil {
		t.Fatal(err)
	}
	if listing.ContentsOpened || len(listing.Entries) != 5 {
		t.Fatal(listing)
	}
	for _, item := range listing.Entries {
		switch item.Name {
		case "empty", "unicode.txt":
			want := int64(0)
			if item.Name == "unicode.txt" {
				want = 6
			}
			if item.Bytes == nil || *item.Bytes != want {
				t.Errorf("wrong byte size for %q", item.Name)
			}
		default:
			if item.Bytes != nil {
				t.Errorf("unexpected size for %q", item.Name)
			}
		}
	}
}

func TestEditFileReceiptProvesUnchangedPrefixSuffixAndExcerpt(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	prefix := strings.Repeat("def helper_a():\n    return 1\n", 145) // 4205 bytes
	oldBlock := "            conn.execute(\"ROLLBACK\")\n"
	suffix := strings.Repeat("def helper_b():\n    return 2\n", 320) // 9280 bytes
	original := prefix + oldBlock + suffix
	if err := os.WriteFile(filepath.Join(w.Directory(), "store.py"), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	readRes, err := executeFile(t, w, tools, "read_file", `{"path":"store.py"}`)
	if err != nil || readRes.IsError {
		t.Fatalf("read failed: %+v %v", readRes, err)
	}
	origSHA := readRes.Content[0].Reference.SHA256

	newBlock := "            if conn.in_transaction:\n                conn.execute(\"ROLLBACK\")\n"
	editArgs, _ := json.Marshal(map[string]any{"path": "store.py", "old": oldBlock, "new": newBlock})
	editRes, err := executeFile(t, w, tools, "edit_file", string(editArgs))
	if err != nil || editRes.IsError {
		t.Fatalf("edit failed: %+v %v", editRes, err)
	}
	if len(editRes.Content[0].Text) > maxInlineEditReceiptBytes {
		t.Fatalf("receipt exceeded inline limit: %d", len(editRes.Content[0].Text))
	}
	var receipt struct {
		PreviousSHA256       string `json:"previous_sha256"`
		ResultingSHA256      string `json:"resulting_sha256"`
		WrittenBytes         int    `json:"written_bytes"`
		Replacements         int    `json:"replacements"`
		UnchangedPrefixBytes int    `json:"unchanged_prefix_bytes"`
		UnchangedSuffixBytes int    `json:"unchanged_suffix_bytes"`
		ChangedRange         [2]int `json:"changed_range"`
		VerifiedRange        [2]int `json:"verified_range"`
		VerifiedExcerpt      string `json:"verified_excerpt"`
	}
	if err := json.Unmarshal([]byte(editRes.Content[0].Text), &receipt); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(w.Directory(), "store.py"))
	if receipt.PreviousSHA256 != origSHA || receipt.ResultingSHA256 == "" || receipt.ResultingSHA256 == origSHA {
		t.Fatalf("unexpected hashes: %+v", receipt)
	}
	if receipt.WrittenBytes != len(after) || receipt.Replacements != 1 {
		t.Fatalf("unexpected counts: %+v", receipt)
	}
	wantPrefix, wantSuffix := diffBounds([]byte(original), after)
	if receipt.UnchangedPrefixBytes != wantPrefix || receipt.UnchangedSuffixBytes != wantSuffix {
		t.Fatalf("diff bounds mismatch: got (%d,%d) want (%d,%d)", receipt.UnchangedPrefixBytes, receipt.UnchangedSuffixBytes, wantPrefix, wantSuffix)
	}
	if receipt.ChangedRange != [2]int{wantPrefix, len(after) - wantSuffix} {
		t.Fatalf("changed_range mismatch: %+v", receipt.ChangedRange)
	}
	if !strings.Contains(receipt.VerifiedExcerpt, "if conn.in_transaction:") {
		t.Fatalf("verified_excerpt missing new code: %q", receipt.VerifiedExcerpt)
	}
	if receipt.VerifiedRange[0] > receipt.ChangedRange[0] || receipt.VerifiedRange[1] < receipt.ChangedRange[1] {
		t.Fatalf("verified_range %v does not cover changed_range %v", receipt.VerifiedRange, receipt.ChangedRange)
	}
	if string(after[receipt.VerifiedRange[0]:receipt.VerifiedRange[1]]) != receipt.VerifiedExcerpt {
		t.Fatal("verified_excerpt bytes do not match verified_range")
	}
}

func TestEditFileAllMultipleHunksReportsFullSpanAndDropsOversizedExcerpt(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	middle := strings.Repeat("middle line\n", 400) // 4800 bytes
	original := "MARKER\n" + middle + "MARKER\n"
	if err := os.WriteFile(filepath.Join(w.Directory(), "multi.txt"), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := executeFile(t, w, tools, "edit_file", `{"path":"multi.txt","old":"MARKER","new":"UPDATED","all":true}`)
	if err != nil || res.IsError {
		t.Fatalf("multi edit failed: %+v %v", res, err)
	}
	var receipt map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &receipt); err != nil {
		t.Fatal(err)
	}
	if int(receipt["replacements"].(float64)) != 2 {
		t.Fatalf("want 2 replacements, got %v", receipt["replacements"])
	}
	if _, hasExcerpt := receipt["verified_excerpt"]; hasExcerpt {
		t.Fatal("oversized multi-hunk edit must omit verified_excerpt")
	}
	span := receipt["changed_range"].([]any)
	if int(span[0].(float64)) != 0 || int(span[1].(float64)) < len(middle)+len("UPDATED") {
		t.Fatalf("changed_range did not cover full span across hunks: %v", span)
	}
}

func TestEditFileExternalChangeSurfacesMismatchedPreviousSHA256(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	path := filepath.Join(w.Directory(), "concurrent.py")
	if err := os.WriteFile(path, []byte("value = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	readRes, err := executeFile(t, w, tools, "read_file", `{"path":"concurrent.py"}`)
	if err != nil || readRes.IsError {
		t.Fatalf("read failed: %+v %v", readRes, err)
	}
	origSHA := readRes.Content[0].Reference.SHA256
	if err := os.WriteFile(path, []byte("value = 1\n# external edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := executeFile(t, w, tools, "edit_file", `{"path":"concurrent.py","old":"value = 1","new":"value = 2"}`)
	if err != nil || res.IsError {
		t.Fatalf("unexpected edit failure: res=%+v err=%v", res, err)
	}
	var receipt struct {
		PreviousSHA256 string          `json:"previous_sha256"`
		Backup         *wire.Reference `json:"backup"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.PreviousSHA256 == "" || receipt.PreviousSHA256 == origSHA || receipt.Backup == nil || receipt.Backup.SHA256 != receipt.PreviousSHA256 {
		t.Fatalf("receipt must report actual pre-edit disk sha256 differing from stale read %q, got %+v", origSHA, receipt)
	}
}

func TestIsInlineFileCallBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		want bool
	}{
		{"edit_file", 15 << 10, true},
		{"edit_files", 15 << 10, true},
		{"edit_files", maxReadBytes + 1, false},
		{"write_file", 8 << 10, false},
		{"write_files", 8 << 10, false},
		{"exact_arguments", 5 << 10, false},
	} {
		call := &wire.ToolCall{Name: tc.name, Arguments: make(json.RawMessage, tc.size)}
		if got := IsInlineFileCall(call); got != tc.want {
			t.Errorf("%s arguments of %d bytes: inline = %v, want %v", tc.name, tc.size, got, tc.want)
		}
	}
}

func TestInlineWriteHistoryOnlyKeepsBoundedPatches(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`{"path":"a","edits":[{"old":"a","new":"b"}]}`, true},
		{`{"files":[{"path":"a","edits":[{"old":"a","new":"b"}]}]}`, true},
		{`{"files":[{"path":"a","edits":[{"old":"a","new":"b"}]},{"path":"b","content":""}]}`, false},
		{`{"path":"a","content":"text"}`, false},
		{`{"path":"a","edits":[{"old":"a","new":"` + strings.Repeat("x", maxReadBytes) + `"}]}`, false},
	} {
		if IsInlineFileCall(&wire.ToolCall{Name: "write", Arguments: json.RawMessage(tc.raw)}) != tc.want {
			t.Fatalf("write of %d bytes should be inline: %v", len(tc.raw), tc.want)
		}
	}
}

func TestEditFileBatchedEditsAtomicAndRejectsOverlaps(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	original := "line1 = 1\nline2 = 2\nline3 = 3\nline4 = 4\n"
	path := filepath.Join(w.Directory(), "batch.py")
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}

	// Validate batched schema passes toolvalidation.
	validator := toolvalidation.New()
	batchArgs := `{"path":"batch.py","edits":[{"old":"line4 = 4","new":"line4 = 40"},{"old":"line1 = 1","new":"line1 = 10"}]}`
	prep, err := validator.PrepareTool(context.Background(), abi.ToolPreparationContext{ActualTool: tools["edit_file"]}, wire.ToolCall{
		ID: "b1", Name: "edit_file", Arguments: json.RawMessage(batchArgs),
	})
	if err != nil || prep.Result != nil {
		t.Fatalf("batched edit rejected by schema validator: prep=%+v err=%v", prep, err)
	}

	// Apply out-of-order disjoint hunks atomically.
	res, err := executeFile(t, w, tools, "edit_file", batchArgs)
	if err != nil || res.IsError {
		t.Fatalf("batched edit failed: res=%+v err=%v", res, err)
	}
	after, _ := os.ReadFile(path)
	want := "line1 = 10\nline2 = 2\nline3 = 3\nline4 = 40\n"
	if string(after) != want {
		t.Fatalf("unexpected batched edit content:\ngot:  %q\nwant: %q", string(after), want)
	}
	var receipt struct {
		Replacements int `json:"replacements"`
		EditsApplied int `json:"edits_applied"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.Replacements != 2 || receipt.EditsApplied != 2 {
		t.Fatalf("unexpected batched receipt counts: %+v", receipt)
	}

	// Overlapping edits must fail atomically without mutating file.
	overlapArgs := `{"path":"batch.py","edits":[{"old":"line2 = 2\nline3 = 3","new":"x"},{"old":"line3 = 3\nline4 = 40","new":"y"}]}`
	res, err = executeFile(t, w, tools, "edit_file", overlapArgs)
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "overlap") {
		t.Fatalf("expected overlap rejection, got res=%+v err=%v", res, err)
	}
	unchanged, _ := os.ReadFile(path)
	if string(unchanged) != want {
		t.Fatal("overlapping batch mutated file")
	}

	// Mixing single old/new with edits must fail cleanly.
	mixedArgs := `{"path":"batch.py","old":"line1","new":"x","edits":[{"old":"line2","new":"y"}]}`
	res, err = executeFile(t, w, tools, "edit_file", mixedArgs)
	if err != nil || !res.IsError {
		t.Fatalf("expected mixed args rejection, got res=%+v err=%v", res, err)
	}
}

func TestReadFileLinePagination(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	body := "L1\nL2\nL3\nL4\nL5\n"
	if err := os.WriteFile(filepath.Join(w.Directory(), "lines.txt"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	r1, err := executeFile(t, w, tools, "read_file", `{"path":"lines.txt","start_line":2,"max_lines":2}`)
	if err != nil || r1.IsError || !IsInlineFileResult("read_file", &r1) {
		t.Fatalf("line read 1 failed: %+v %v", r1, err)
	}
	want1 := "[lines 2..3 of 5; bytes 3..9 of 15; next_line=4]\nL2\nL3\n"
	if r1.Content[1].Text != want1 {
		t.Fatalf("unexpected page 1:\ngot:  %q\nwant: %q", r1.Content[1].Text, want1)
	}
	r2, err := executeFile(t, w, tools, "read_file", `{"path":"lines.txt","start_line":4,"max_lines":10}`)
	if err != nil || r2.IsError {
		t.Fatalf("line read 2 failed: %+v %v", r2, err)
	}
	want2 := "[lines 4..5 of 5; bytes 9..15 of 15; EOF]\nL4\nL5\n"
	if r2.Content[1].Text != want2 {
		t.Fatalf("unexpected page 2:\ngot:  %q\nwant: %q", r2.Content[1].Text, want2)
	}
	// Mixing byte and line pagination must be rejected.
	rMix, err := executeFile(t, w, tools, "read_file", `{"path":"lines.txt","offset":0,"start_line":1}`)
	if err != nil || !rMix.IsError {
		t.Fatalf("expected mixed cursor rejection, got %+v %v", rMix, err)
	}
}

func TestReadLongLineResumesByByteWithoutLosingUTF8(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	const prefix = "before\n"
	line := strings.Repeat("x", maxReadBytes-1) + "中文"
	for _, suffix := range []string{"", "\nafter\n"} {
		body := prefix + line + suffix
		if err := os.WriteFile(filepath.Join(w.Directory(), "long.txt"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		first, err := executeFile(t, w, tools, "read", `{"path":"long.txt","start_line":2}`)
		if err != nil || first.IsError || !IsInlineFileResult("read", &first) {
			t.Fatal("failed to read long line", err)
		}
		header, chunk, _ := strings.Cut(first.Content[1].Text, "\n")
		offset := len(prefix) + len(chunk)
		if offset != len(prefix)+maxReadBytes-1 || !strings.Contains(header, fmt.Sprintf("next_offset=%d]", offset)) {
			t.Fatalf("invalid cursor at %d: %s", offset, header)
		}
		last, err := executeFile(t, w, tools, "read", fmt.Sprintf(`{"path":"long.txt","offset":%d}`, offset))
		if err != nil || last.IsError || !IsInlineFileResult("read", &last) {
			t.Fatal("failed to resume long line", err)
		}
		header, tail, _ := strings.Cut(last.Content[1].Text, "\n")
		if !strings.Contains(header, "EOF") || chunk+tail != line+suffix {
			t.Fatal("byte continuation skipped or repeated text", header)
		}
	}
}
