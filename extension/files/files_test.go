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
	for _, tool := range FileTools(workspace, guard, backend, "native") {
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
	for _, tool := range FileTools(w, guard, failingBackup{references, failure}, "native") {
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
