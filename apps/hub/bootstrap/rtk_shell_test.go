package bootstrap

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestRTKShellRewriterRewritesForegroundCommandsWhenEnabled(t *testing.T) {
	dir := t.TempDir()
	prefsDir := filepath.Join(dir, "desktop-core")
	if err := os.MkdirAll(prefsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefsDir, "addons.json"), []byte(`{"rtk_alva_enabled":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	r := &rtkShellRewriter{
		dataDir:   dir,
		lookupBin: func(context.Context) string { return "/opt/homebrew/bin/rtk" },
		rewriteFn: func(_ context.Context, _ string, cmd string) (string, bool) {
			if cmd == "git status" {
				return "rtk git status", true
			}
			return "", false
		},
	}

	// Supported foreground command gets rewritten with quoted absolute rtk path.
	prep, err := r.PrepareTool(t.Context(), abi.ToolPreparationContext{}, wire.ToolCall{
		ID:        "c1",
		Name:      "execute_shell",
		Arguments: json.RawMessage(`{"command":"git status","timeout_ms":5000}`),
	})
	if err != nil {
		t.Fatalf("PrepareTool: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(prep.Arguments, &got); err != nil {
		t.Fatalf("unmarshal rewritten args: %v", err)
	}
	if got["command"] != "'/opt/homebrew/bin/rtk' git status" {
		t.Fatalf("got command %q, want absolute rtk prefix", got["command"])
	}
	if got["timeout_ms"] != float64(5000) {
		t.Fatalf("timeout_ms not preserved: %v", got["timeout_ms"])
	}

	// Background and stdin commands must pass through untouched.
	for _, raw := range []string{
		`{"command":"git status","run_in_background":true}`,
		`{"command":"git status","stdin":"yes\n"}`,
		`{"command":"echo hi"}`,
		`{"command":"rtk git status"}`,
		`{"command":"git status\necho done"}`,
	} {
		out, err := r.PrepareTool(t.Context(), abi.ToolPreparationContext{}, wire.ToolCall{
			ID:        "skip",
			Name:      "execute_shell",
			Arguments: json.RawMessage(raw),
		})
		if err != nil {
			t.Fatalf("PrepareTool(%s): %v", raw, err)
		}
		if len(out.Arguments) != 0 {
			t.Fatalf("expected passthrough for %s, got %s", raw, string(out.Arguments))
		}
	}

	// Non-shell tool must pass through untouched.
	out, err := r.PrepareTool(t.Context(), abi.ToolPreparationContext{}, wire.ToolCall{
		ID:        "other",
		Name:      "read_file",
		Arguments: json.RawMessage(`{"path":"README.md"}`),
	})
	if err != nil || len(out.Arguments) != 0 {
		t.Fatalf("non-shell tool should pass through, got %v %s", err, string(out.Arguments))
	}

	// Turning off the persisted flag disables rewriting immediately.
	if err := os.WriteFile(filepath.Join(prefsDir, "addons.json"), []byte(`{"rtk_alva_enabled":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = r.PrepareTool(t.Context(), abi.ToolPreparationContext{}, wire.ToolCall{
		ID:        "c2",
		Name:      "execute_shell",
		Arguments: json.RawMessage(`{"command":"git status"}`),
	})
	if err != nil || len(out.Arguments) != 0 {
		t.Fatalf("disabled flag should pass through, got %v %s", err, string(out.Arguments))
	}
}

func TestRTKShellRewriterSubprocessExecutionAndQuoting(t *testing.T) {
	binDir := filepath.Join(t.TempDir(), "my tools")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fakeRTK := filepath.Join(binDir, "rtk")
	script := "#!/bin/sh\nif [ \"$1\" = \"rewrite\" ] && [ \"$2\" = \"go test ./...\" ]; then\n  printf 'rtk go test ./...'\n  exit 0\nfi\nexit 1\n"
	if err := os.WriteFile(fakeRTK, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	r := &rtkShellRewriter{
		enabledFn: func() bool { return true },
		lookupBin: func(context.Context) string { return fakeRTK },
	}
	prep, err := r.PrepareTool(t.Context(), abi.ToolPreparationContext{}, wire.ToolCall{
		ID:        "sub1",
		Name:      "execute_shell",
		Arguments: json.RawMessage(`{"command":"go test ./..."}`),
	})
	if err != nil {
		t.Fatalf("PrepareTool subprocess: %v", err)
	}
	var got map[string]string
	if err := json.Unmarshal(prep.Arguments, &got); err != nil {
		t.Fatal(err)
	}
	want := rtkQuotePosix(fakeRTK) + " go test ./..."
	if got["command"] != want {
		t.Fatalf("got %q, want %q", got["command"], want)
	}
}
