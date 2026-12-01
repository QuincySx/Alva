// INPUT: Owned fake `agy --input-format stream-json --output-format stream-json` subprocess speaking official headless NDJSON
// OUTPUT: End-to-end regressions for Antigravity CLI headless launch flags, stdin user frame, init/step_update/result mapping, tool display/redaction, inclusive usage, non-SUCCESS status failure and exact --conversation resume
// POS: [integration / native external-engine adapter tests] Proves Antigravity CLI headless mode without touching the user's real agy binary or Google account
package process

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/bindings"
)

func TestAgyCLIFixtureProcess(t *testing.T) {
	if os.Getenv("ALVA_AGY_CLI_FIXTURE") != "1" {
		return
	}
	mode := os.Getenv("ALVA_AGY_CLI_MODE")
	if path := os.Getenv("ALVA_AGY_CLI_ARGV_FILE"); path != "" {
		data, _ := json.Marshal(os.Args[1:])
		_ = os.WriteFile(path, data, 0o600)
	}
	in := bufio.NewReader(os.Stdin)
	line, err := in.ReadString('\n')
	if err != nil {
		os.Exit(2)
	}
	if path := os.Getenv("ALVA_AGY_CLI_STDIN_FILE"); path != "" {
		_ = os.WriteFile(path, []byte(line), 0o600)
	}
	var userMsg struct {
		Event   string `json:"event"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal([]byte(line), &userMsg) != nil || userMsg.Event != "user" || userMsg.Message.Content == "" {
		os.Exit(3)
	}

	cid := "agy-cli-conv-1"
	for i, arg := range os.Args {
		if arg == "--conversation" && i+1 < len(os.Args) {
			cid = os.Args[i+1]
		}
	}

	enc := json.NewEncoder(os.Stdout)
	_ = enc.Encode(map[string]any{
		"event":           "init",
		"conversation_id": cid,
		"init":            map[string]any{"cwd": "/work", "tools": []string{"run_command"}, "permission_mode": "request-review"},
	})
	if mode == "error" {
		_ = enc.Encode(map[string]any{
			"event": "result",
			"result": map[string]any{
				"conversation_id": cid,
				"status":          "ERROR",
				"response":        "",
				"error":           "authentication required",
				"usage":           map[string]any{"input_tokens": 0, "output_tokens": 0},
			},
		})
		os.Exit(0)
	}
	_ = enc.Encode(map[string]any{
		"event": "step_update",
		"step_update": map[string]any{
			"conversation_id": cid,
			"step_index":      1,
			"state":           "ACTIVE",
			"step_type":       "tool",
			"tool_name":       "run_command",
			"tool_info":       map[string]any{"name": "run_command", "parameters": map[string]any{"CommandLine": "echo agy-cli-secret-999"}},
		},
	})
	_ = enc.Encode(map[string]any{
		"event": "step_update",
		"step_update": map[string]any{
			"conversation_id": cid,
			"step_index":      1,
			"state":           "DONE",
			"step_type":       "tool",
			"tool_name":       "run_command",
			"tool_info":       map[string]any{"name": "run_command", "parameters": map[string]any{"CommandLine": "echo agy-cli-secret-999"}, "output": "ok\n"},
		},
	})
	_ = enc.Encode(map[string]any{
		"event": "step_update",
		"step_update": map[string]any{
			"conversation_id": cid,
			"step_index":      2,
			"state":           "ACTIVE",
			"step_type":       "agent_response",
			"text_delta":      "headless ",
		},
	})
	_ = enc.Encode(map[string]any{
		"event": "step_update",
		"step_update": map[string]any{
			"conversation_id": cid,
			"step_index":      2,
			"state":           "DONE",
			"step_type":       "agent_response",
			"text_delta":      "reply",
		},
	})
	_ = enc.Encode(map[string]any{
		"event": "result",
		"result": map[string]any{
			"conversation_id": cid,
			"status":          "SUCCESS",
			"response":        "headless reply",
			"num_turns":       1,
			"usage":           map[string]any{"input_tokens": 1000, "output_tokens": 50, "cache_read_tokens": 800},
		},
	})
	os.Exit(0)
}

func agyCLIFixtureAdapter(t *testing.T, mode string, extraEnv map[string]string) *Adapter {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, err := bindings.Open(t.Context(), filepath.Join(dir, "bindings"))
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"ALVA_AGY_CLI_FIXTURE": "1",
		"ALVA_AGY_CLI_MODE":    mode,
	}
	for k, v := range extraEnv {
		env[k] = v
	}
	a, err := New(Config{
		Bindings:           store,
		Vendor:             "antigravity-cli",
		Command:            bin,
		PrefixArgs:         []string{"-test.run=^TestAgyCLIFixtureProcess$", "--"},
		Transport:          "exec",
		StateDirectory:     filepath.Join(dir, "state"),
		ApprovedHostAccess: true,
		Env:                env,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return a
}

func TestAgyCLIHeadlessStreamJSONToolsUsageAndResume(t *testing.T) {
	scratch := t.TempDir()
	argvFile := filepath.Join(scratch, "argv.json")
	stdinFile := filepath.Join(scratch, "stdin.json")
	a := agyCLIFixtureAdapter(t, "ok", map[string]string{
		"ALVA_AGY_CLI_ARGV_FILE":  argvFile,
		"ALVA_AGY_CLI_STDIN_FILE": stdinFile,
		"CUSTOM_CLI_SECRET_TOKEN": "agy-cli-secret-999",
	})
	if caps := a.Capabilities(); !caps.Streaming || !caps.Resume || !caps.Cancel || caps.PermissionCallback || caps.UserInputCallback {
		t.Fatalf("unexpected antigravity-cli capabilities: %+v", caps)
	}
	if got := a.Descriptor().Install.RequiredBinary; got != "agy" {
		t.Fatalf("RequiredBinary = %q, want agy", got)
	}

	work := t.TempDir()
	var events []engine.Event
	if err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "hello headless", Workspace: work}, func(ev engine.Event) error {
		events = append(events, ev)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var argv []string
	data, err := os.ReadFile(argvFile)
	if err != nil || json.Unmarshal(data, &argv) != nil {
		t.Fatalf("read argv: %v", err)
	}
	wantTail := []string{"--settings", `{"useG1Credits":false}`, "--input-format", "stream-json", "--output-format", "stream-json", "--sandbox"}
	if len(argv) < len(wantTail) || !slices.Equal(argv[len(argv)-len(wantTail):], wantTail) {
		t.Fatalf("unexpected antigravity-cli argv: %v", argv)
	}
	if slices.Contains(argv, "--dangerously-skip-permissions") {
		t.Fatal("antigravity-cli must never pass --dangerously-skip-permissions")
	}

	var reply strings.Builder
	var sessionID string
	var sawToolStart, sawToolEnd bool
	var completed engine.Event
	for _, ev := range events {
		switch ev.Kind {
		case engine.SessionStarted:
			sessionID = ev.SessionID
		case engine.MessageDelta:
			reply.WriteString(ev.Text)
		case engine.ToolStart:
			sawToolStart = true
			if ev.Display == nil || ev.Display.Kind != engine.ToolCommand || strings.Contains(ev.Display.Command, "agy-cli-secret-999") {
				t.Fatalf("unexpected ToolStart display: %+v", ev.Display)
			}
			if strings.Contains(string(ev.Input), "agy-cli-secret-999") {
				t.Fatalf("secret leaked in ToolStart input: %s", string(ev.Input))
			}
		case engine.ToolEnd:
			sawToolEnd = true
			if ev.IsError {
				t.Fatal("unexpected ToolEnd error")
			}
		case engine.Completed:
			completed = ev
		}
	}
	if sessionID != "agy-cli-conv-1" || reply.String() != "headless reply" || !sawToolStart || !sawToolEnd || completed.Outcome != engine.Succeeded {
		t.Fatalf("unexpected headless result: session=%q reply=%q start=%v end=%v completed=%+v", sessionID, reply.String(), sawToolStart, sawToolEnd, completed)
	}
	if completed.Usage == nil || completed.Usage.InputTokens != 1000 || completed.Usage.OutputTokens != 50 || completed.Usage.CachedInputTokens == nil || *completed.Usage.CachedInputTokens != 800 {
		t.Fatalf("unexpected usage: %+v", completed.Usage)
	}

	// Resume passes --conversation <id>.
	if err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "second", ResumeSession: sessionID, Workspace: work}, func(engine.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(argvFile)
	if err != nil || json.Unmarshal(data, &argv) != nil {
		t.Fatalf("read resume argv: %v", err)
	}
	if !slices.Contains(argv, "--conversation") || !slices.Contains(argv, sessionID) {
		t.Fatalf("resume missing --conversation %s: %v", sessionID, argv)
	}
}

func TestAgyCLINonSuccessStatusFailsEvenWithZeroExit(t *testing.T) {
	a := agyCLIFixtureAdapter(t, "error", nil)
	var outcome engine.Outcome
	var sawError bool
	if err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "hi", Workspace: t.TempDir()}, func(ev engine.Event) error {
		if ev.Kind == engine.Error {
			sawError = true
		}
		if ev.Kind == engine.Completed {
			outcome = ev.Outcome
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !sawError || outcome != engine.Failed {
		t.Fatalf("expected failed outcome for status=ERROR with exit 0, got error=%v outcome=%q", sawError, outcome)
	}
}
