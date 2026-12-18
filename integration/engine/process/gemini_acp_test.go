package process

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/protocol/acp"
	"github.com/QuincySx/Alva/platform/storage/bindings"
)

func TestGeminiACPFixtureProcess(t *testing.T) {
	if os.Getenv("ALVA_GEMINI_ACP_FIXTURE") != "1" {
		return
	}
	mode := os.Getenv("ALVA_GEMINI_ACP_MODE")
	if path := os.Getenv("ALVA_GEMINI_ARGV_FILE"); path != "" {
		data, _ := json.Marshal(os.Args[1:])
		_ = os.WriteFile(path, data, 0o600)
	}
	if path := os.Getenv("ALVA_GEMINI_ENV_FILE"); path != "" {
		data, _ := json.Marshal(os.Environ())
		_ = os.WriteFile(path, data, 0o600)
	}

	enc := json.NewEncoder(os.Stdout)
	reply := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	replyErr := func(id json.RawMessage, code int, msg string) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": msg}})
	}
	sendUpdate := func(sessionID string, update map[string]any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sessionID, "update": update}})
	}

	var promptID json.RawMessage
	sessionID := "gemini-session-1"
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(scanner.Bytes(), &frame) != nil {
			os.Exit(2)
		}
		switch frame.Method {
		case "initialize":
			reply(frame.ID, map[string]any{
				"protocolVersion": acp.Version,
				"agentCapabilities": map[string]any{
					"loadSession":         true,
					"sessionCapabilities": map[string]any{"resume": map[string]any{}},
				},
				"agentInfo": map[string]any{"name": "gemini-cli", "version": "0.68.0"},
			})
		case "session/new":
			if mode == "auth-401" {
				replyErr(frame.ID, 401, "Unauthorized")
				continue
			}
			reply(frame.ID, map[string]any{"sessionId": sessionID})
		case "session/prompt":
			promptID = frame.ID
			if path := os.Getenv("ALVA_GEMINI_PROMPT_FILE"); path != "" {
				_ = os.WriteFile(path, frame.Params, 0o600)
			}
			switch mode {
			case "ok":
				sendUpdate(sessionID, map[string]any{
					"sessionUpdate": "tool_call",
					"toolCallId":    "read-1",
					"kind":          "read",
					"title":         "Read main.go",
					"status":        "in_progress",
					"locations":     []any{map[string]any{"path": "/work/main.go"}},
				})
				sendUpdate(sessionID, map[string]any{
					"sessionUpdate": "tool_call_update",
					"toolCallId":    "read-1",
					"kind":          "read",
					"status":        "completed",
				})
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "reviewed"}})
				reply(promptID, map[string]any{"stopReason": "end_turn"})
			case "rate-429":
				replyErr(promptID, 429, "Too Many Requests")
			case "permission":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      "perm-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": sessionID,
						"toolCall": map[string]any{
							"toolCallId": "exec-1",
							"kind":       "execute",
							"title":      "go test ./...",
							"rawInput":   map[string]any{"command": "go test ./..."},
						},
						"options": []any{
							map[string]any{"optionId": "always", "name": "Allow Always", "kind": "allow_always"},
							map[string]any{"optionId": "once", "name": "Allow Once", "kind": "allow_once"},
							map[string]any{"optionId": "deny", "name": "Reject", "kind": "reject_once"},
						},
					},
				})
			}
		case "":
			var resp acp.PermissionResponse
			_ = json.Unmarshal(frame.Result, &resp)
			if path := os.Getenv("ALVA_GEMINI_OUTCOME_FILE"); path != "" {
				data, _ := json.Marshal(resp.Outcome)
				_ = os.WriteFile(path, data, 0o600)
			}
			sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "approved=" + resp.Outcome.OptionID}})
			reply(promptID, map[string]any{"stopReason": "end_turn"})
		}
	}
	os.Exit(0)
}

func geminiFixtureAdapter(t *testing.T, mode string, extraEnv map[string]string) (*Adapter, string) {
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
		"ALVA_GEMINI_ACP_FIXTURE": "1",
		"ALVA_GEMINI_ACP_MODE":    mode,
	}
	for k, v := range extraEnv {
		env[k] = v
	}
	a, err := New(Config{
		Bindings:           store,
		Vendor:             "gemini",
		Command:            bin,
		PrefixArgs:         []string{"-test.run=^TestGeminiACPFixtureProcess$", "--"},
		Transport:          "acp",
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
	return a, dir
}

func TestGeminiACPCapabilitiesArgsEnvFileLinksAndTools(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	argvFile := filepath.Join(scratch, "argv.json")
	envFile := filepath.Join(scratch, "env.json")
	promptFile := filepath.Join(scratch, "prompt.json")

	samplePath := filepath.Join(scratch, "notes.txt")
	sampleBody := []byte("hello gemini resource link\n")
	if err := os.WriteFile(samplePath, sampleBody, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(sampleBody)

	a, _ := geminiFixtureAdapter(t, "ok", map[string]string{
		"ALVA_GEMINI_ARGV_FILE":   argvFile,
		"ALVA_GEMINI_ENV_FILE":    envFile,
		"ALVA_GEMINI_PROMPT_FILE": promptFile,
	})
	caps := a.Capabilities()
	if !caps.Streaming || !caps.Resume || !caps.Cancel || !caps.PermissionCallback || !caps.FileInputs || caps.UserInputCallback {
		t.Fatalf("unexpected gemini ACP capabilities: %+v", caps)
	}
	if got := a.Descriptor().Install.RequiredBinary; got != "gemini" {
		t.Fatalf("RequiredBinary = %q, want gemini", got)
	}

	var events []engine.Event
	err := a.Execute(t.Context(), engine.Request{
		OwnerID:   "owner-gemini",
		Prompt:    "review attached notes",
		Workspace: scratch,
		InputFiles: []engine.InputFile{{
			ID:        "file-1",
			Name:      "notes.txt",
			URI:       "composer://file-1",
			Path:      samplePath,
			MediaType: "text/plain",
			SHA256:    hex.EncodeToString(sum[:]),
			Bytes:     int64(len(sampleBody)),
		}},
	}, func(ev engine.Event) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	rawArgv, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err := json.Unmarshal(rawArgv, &argv); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(argv[len(argv)-3:], []string{"--acp", "--approval-mode", "default"}) {
		t.Fatalf("unexpected gemini argv: %v", argv)
	}

	rawEnv, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawEnv), `"NO_BROWSER=true"`) {
		t.Fatalf("expected NO_BROWSER=true in gemini env: %s", rawEnv)
	}

	rawPrompt, err := os.ReadFile(promptFile)
	if err != nil {
		t.Fatal(err)
	}
	var promptReq acp.PromptRequest
	if err := json.Unmarshal(rawPrompt, &promptReq); err != nil {
		t.Fatal(err)
	}
	if len(promptReq.Prompt) != 2 || promptReq.Prompt[0].Type != "text" || promptReq.Prompt[1].Type != "resource_link" ||
		promptReq.Prompt[1].Name != "notes.txt" || !strings.HasPrefix(promptReq.Prompt[1].URI, "file://") ||
		promptReq.Prompt[1].MimeType != "text/plain" || promptReq.Prompt[1].Size == nil || *promptReq.Prompt[1].Size != int64(len(sampleBody)) {
		t.Fatalf("unexpected ACP prompt blocks: %+v", promptReq.Prompt)
	}

	var sawReadTool, sawSucceeded bool
	var reply strings.Builder
	for _, ev := range events {
		switch ev.Kind {
		case engine.ToolStart:
			if ev.Display != nil && ev.Display.Kind == engine.ToolRead && ev.Display.Path == "/work/main.go" {
				sawReadTool = true
			}
		case engine.MessageDelta:
			reply.WriteString(ev.Text)
		case engine.Completed:
			sawSucceeded = ev.Outcome == engine.Succeeded
		}
	}
	if !sawReadTool || !sawSucceeded || reply.String() != "reviewed" {
		t.Fatalf("sawReadTool=%v sawSucceeded=%v reply=%q", sawReadTool, sawSucceeded, reply.String())
	}
}

func TestGeminiACPClassifies401AuthAnd429RateLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode string
		want engine.FailureKind
	}{
		{mode: "auth-401", want: engine.FailureAuth},
		{mode: "rate-429", want: engine.FailureRateLimit},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			a, _ := geminiFixtureAdapter(t, tc.mode, nil)
			var gotKind engine.FailureKind
			var outcome engine.Outcome
			if err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-" + tc.mode, Prompt: "hi", Workspace: t.TempDir()}, func(ev engine.Event) error {
				if ev.Kind == engine.Error {
					gotKind = ev.Failure
				}
				if ev.Kind == engine.Completed {
					outcome = ev.Outcome
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if gotKind != tc.want || outcome != engine.Failed {
				t.Fatalf("mode=%s failure=%q outcome=%q want %q", tc.mode, gotKind, outcome, tc.want)
			}
		})
	}
}

func TestGeminiACPPermissionOneShotAndNativeProfile(t *testing.T) {
	t.Parallel()
	outcomeFile := filepath.Join(t.TempDir(), "outcome.json")
	a, _ := geminiFixtureAdapter(t, "permission", map[string]string{"ALVA_GEMINI_OUTCOME_FILE": outcomeFile})

	var mu sync.Mutex
	var permID string
	var reply strings.Builder
	err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-perm", Prompt: "run tests", Workspace: t.TempDir()}, func(ev engine.Event) error {
		switch ev.Kind {
		case engine.PermissionRequest:
			mu.Lock()
			permID = ev.ID
			mu.Unlock()
			if !strings.HasPrefix(ev.ID, "gemini:") {
				t.Errorf("expected gemini: interaction id prefix, got %q", ev.ID)
			}
			go func(session, id string) {
				_ = a.RespondPermission(context.Background(), session, id, engine.PermissionDecision{Allow: true})
			}(ev.SessionID, ev.ID)
		case engine.MessageDelta:
			reply.WriteString(ev.Text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if permID == "" || reply.String() != "approved=once" {
		t.Fatalf("permID=%q reply=%q", permID, reply.String())
	}
	raw, err := os.ReadFile(outcomeFile)
	if err != nil {
		t.Fatal(err)
	}
	var outcome acp.PermissionOutcome
	if err := json.Unmarshal(raw, &outcome); err != nil {
		t.Fatal(err)
	}
	if outcome.Outcome != "selected" || outcome.OptionID != "once" {
		t.Fatalf("expected one-shot allow_once selection, got %+v", outcome)
	}
	if err := a.RespondUserInput(t.Context(), "gemini-session-1", "q-1", engine.UserInputResponse{}); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported for Gemini user input, got %v", err)
	}

	home := t.TempDir()
	profile := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(profile)
	if err != nil {
		t.Fatal(err)
	}
	env := composeGeminiNativeEnvironment([]string{"HOME=" + home, "PATH=/usr/bin"}, nil, false)
	if env["NO_BROWSER"] != "true" {
		t.Fatalf("expected NO_BROWSER=true in native env: %+v", env)
	}
	if err := geminiNativeProfile(env, canonical, false); err != nil {
		t.Fatalf("geminiNativeProfile rejected valid profile: %v", err)
	}
	if err := geminiNativeProfile(env, filepath.Join(home, "other"), false); err == nil {
		t.Fatal("geminiNativeProfile accepted mismatched profile")
	}
}
