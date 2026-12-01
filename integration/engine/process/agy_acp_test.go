// INPUT: Owned fake `agy acp` subprocess speaking ACP v1 JSON-RPC, locked temporary native HOME and real Adapter execution
// OUTPUT: End-to-end regressions for Antigravity launch args, env sanitization, native profile check, version gate, streaming, tool normalization, one-shot approvals, interaction_* questions, session/resume, pseudo-success notice failures and cancellation
// POS: [integration / native external-engine adapter tests] Proves Antigravity ACP integration without touching the user's real agy binary, credentials or Google account
package process

import (
	"bufio"
	"context"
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

func TestAgyACPFixtureProcess(t *testing.T) {
	if os.Getenv("ALVA_AGY_ACP_FIXTURE") != "1" {
		return
	}
	mode := os.Getenv("ALVA_AGY_ACP_MODE")
	if path := os.Getenv("ALVA_AGY_ARGV_FILE"); path != "" {
		data, _ := json.Marshal(os.Args[1:])
		_ = os.WriteFile(path, data, 0o600)
	}
	if path := os.Getenv("ALVA_AGY_ENV_FILE"); path != "" {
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
	sessionID := "agy-session-1"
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
			var initReq acp.InitializeRequest
			_ = json.Unmarshal(frame.Params, &initReq)
			if path := os.Getenv("ALVA_AGY_CLIENT_INFO_FILE"); path != "" && initReq.ClientInfo != nil {
				data, _ := json.Marshal(initReq.ClientInfo)
				_ = os.WriteFile(path, data, 0o600)
			}
			serverName := agyServerName
			version := "1.5.20"
			if mode == "wrong-server" {
				serverName = "Some Other Server"
			} else if mode == "old-version" {
				version = "1.5.4"
			}
			caps := map[string]any{
				"loadSession":         true,
				"sessionCapabilities": map[string]any{"resume": map[string]any{}, "list": map[string]any{}},
			}
			reply(frame.ID, map[string]any{
				"protocolVersion":   acp.Version,
				"agentCapabilities": caps,
				"agentInfo":         map[string]any{"name": serverName, "version": version},
			})
		case "session/new":
			if mode == "auth-error" {
				replyErr(frame.ID, -32000, "Authentication required")
				continue
			}
			reply(frame.ID, map[string]any{"sessionId": sessionID})
		case "session/resume":
			var req acp.ResumeSessionRequest
			_ = json.Unmarshal(frame.Params, &req)
			sessionID = req.SessionID
			if path := os.Getenv("ALVA_AGY_METHOD_FILE"); path != "" {
				_ = os.WriteFile(path, []byte("session/resume:"+sessionID), 0o600)
			}
			reply(frame.ID, map[string]any{})
		case "session/load":
			if path := os.Getenv("ALVA_AGY_METHOD_FILE"); path != "" {
				_ = os.WriteFile(path, []byte("session/load"), 0o600)
			}
			os.Exit(9)
		case "session/prompt":
			promptID = frame.ID
			switch mode {
			case "ok":
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []any{map[string]any{"name": "logout", "description": "Sign out"}}})
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "thinking..."}})
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "\u26a0 Model produced invalid output."}})
				sendUpdate(sessionID, map[string]any{
					"sessionUpdate": "tool_call",
					"toolCallId":    "call-1",
					"kind":          "execute",
					"title":         "echo agy-secret-xyz",
					"status":        "in_progress",
					"rawInput":      map[string]any{"CommandLine": "echo agy-secret-xyz", "WorkingDirectory": "/work"},
				})
				sendUpdate(sessionID, map[string]any{
					"sessionUpdate": "tool_call_update",
					"toolCallId":    "call-1",
					"kind":          "execute",
					"status":        "completed",
					"rawOutput":     map[string]any{"combined_output": "done", "exit_code": 0},
				})
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "hello "}})
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "world"}})
				reply(promptID, map[string]any{"stopReason": "end_turn"})
			case "permission":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      "perm-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": sessionID,
						"toolCall": map[string]any{
							"toolCallId": "tool-exec-1",
							"kind":       "execute",
							"title":      "rm -rf build",
							"rawInput":   map[string]any{"command_line": "rm -rf build"},
						},
						"options": []any{
							map[string]any{
								"optionId": "always",
								"name":     "Allow Always",
								"kind":     "allow_always",
								"_meta":    map[string]any{"agy.security.warning": map[string]any{"message": "Broad shell grant warning"}},
							},
							map[string]any{"optionId": "once", "name": "Allow Once", "kind": "allow_once"},
							map[string]any{"optionId": "deny", "name": "Reject", "kind": "reject_once"},
						},
					},
				})
			case "question":
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      "q-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": sessionID,
						"toolCall": map[string]any{
							"toolCallId": "interaction_42",
							"title":      "Pick deployment target?",
						},
						"options": []any{
							map[string]any{"optionId": "opt-staging", "name": "Staging", "kind": "allow_once"},
							map[string]any{"optionId": "opt-prod", "name": "Production", "kind": "allow_once"},
						},
					},
				})
			case "notice-401":
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "\u26a0 UNAUTHENTICATED (code 401): OAuth token expired"}})
				reply(promptID, map[string]any{"stopReason": "end_turn"})
			case "notice-quota":
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "\u26a0 You have exhausted your capacity on this model. Quota exceeded."}})
				reply(promptID, map[string]any{"stopReason": "end_turn"})
			case "notice-rebuild":
				sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Agent connection was lost and could not be re-established: Failed to rebuild agent: crashed"}})
				reply(promptID, map[string]any{"stopReason": "end_turn"})
			case "cancel":
				// Wait for session/cancel.
			}
		case "session/cancel":
			if promptID != nil {
				reply(promptID, map[string]any{"stopReason": "cancelled"})
			}
		case "":
			var resp acp.PermissionResponse
			_ = json.Unmarshal(frame.Result, &resp)
			if path := os.Getenv("ALVA_AGY_OUTCOME_FILE"); path != "" {
				data, _ := json.Marshal(resp.Outcome)
				_ = os.WriteFile(path, data, 0o600)
			}
			sendUpdate(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "choice=" + resp.Outcome.OptionID}})
			reply(promptID, map[string]any{"stopReason": "end_turn"})
		}
	}
	os.Exit(0)
}

func agyFixtureAdapter(t *testing.T, mode string, extraEnv map[string]string) (*Adapter, string) {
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
		"ALVA_AGY_ACP_FIXTURE": "1",
		"ALVA_AGY_ACP_MODE":    mode,
	}
	for k, v := range extraEnv {
		env[k] = v
	}
	a, err := New(Config{
		Bindings:           store,
		Vendor:             "antigravity",
		Command:            bin,
		PrefixArgs:         []string{"-test.run=^TestAgyACPFixtureProcess$", "--"},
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

func TestAgyACPLaunchArgsClientInfoStreamingToolsAndResume(t *testing.T) {
	scratch := t.TempDir()
	argvFile := filepath.Join(scratch, "argv.json")
	envFile := filepath.Join(scratch, "env.json")
	clientInfoFile := filepath.Join(scratch, "client.json")
	methodFile := filepath.Join(scratch, "method.txt")
	a, _ := agyFixtureAdapter(t, "ok", map[string]string{
		"ALVA_AGY_ARGV_FILE":        argvFile,
		"ALVA_AGY_ENV_FILE":         envFile,
		"ALVA_AGY_CLIENT_INFO_FILE": clientInfoFile,
		"ALVA_AGY_METHOD_FILE":      methodFile,
		"CUSTOM_SECRET_TOKEN":       "agy-secret-xyz",
	})
	if caps := a.Capabilities(); !caps.Streaming || !caps.Resume || !caps.Cancel || !caps.PermissionCallback || !caps.UserInputCallback || caps.Fork || caps.Interjection {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	if got := a.Descriptor().Install.RequiredBinary; got != "agy" {
		t.Fatalf("RequiredBinary = %q, want agy", got)
	}

	work := t.TempDir()
	var events []engine.Event
	err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "run check", Workspace: work}, func(ev engine.Event) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify exact Cindy launch arguments.
	var argv []string
	data, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &argv); err != nil {
		t.Fatal(err)
	}
	wantTail := []string{"--settings", `{"useG1Credits":false}`, "acp", "--disable-telemetry"}
	if len(argv) < len(wantTail) || !slices.Equal(argv[len(argv)-len(wantTail):], wantTail) {
		t.Fatalf("unexpected agy argv: %v", argv)
	}

	// Verify real clientInfo (never spoofing "zed").
	var clientInfo acp.Implementation
	if data, err = os.ReadFile(clientInfoFile); err != nil || json.Unmarshal(data, &clientInfo) != nil {
		t.Fatalf("missing clientInfo: %v", err)
	}
	if clientInfo.Name != "alva" {
		t.Fatalf("clientInfo.Name = %q, want alva", clientInfo.Name)
	}

	// Verify AGY_CLI_DISABLE_AUTO_UPDATE=true.
	var envList []string
	if data, err = os.ReadFile(envFile); err != nil || json.Unmarshal(data, &envList) != nil {
		t.Fatalf("missing env: %v", err)
	}
	if !slices.Contains(envList, "AGY_CLI_DISABLE_AUTO_UPDATE=true") {
		t.Fatalf("AGY_CLI_DISABLE_AUTO_UPDATE=true missing from env")
	}

	// Verify normalized tool event, redacted command, thought delta, reply text (without retry notice).
	var reply strings.Builder
	var sawThought, sawToolStart, sawToolEnd, sawCompleted bool
	var sessionID string
	for _, ev := range events {
		switch ev.Kind {
		case engine.SessionStarted:
			sessionID = ev.SessionID
		case engine.ReasoningDelta:
			sawThought = true
		case engine.MessageDelta:
			reply.WriteString(ev.Text)
		case engine.ToolStart:
			sawToolStart = true
			if ev.Name != "execute" {
				t.Fatalf("ToolStart name = %q, want execute", ev.Name)
			}
			if ev.Display == nil || ev.Display.Kind != engine.ToolCommand || strings.Contains(ev.Display.Command, "agy-secret-xyz") {
				t.Fatalf("unexpected ToolStart display: %+v", ev.Display)
			}
			if strings.Contains(string(ev.Input), "agy-secret-xyz") {
				t.Fatalf("secret leaked in ToolStart input: %s", string(ev.Input))
			}
		case engine.ToolEnd:
			sawToolEnd = true
			if ev.Display == nil || ev.Display.ExitCode == nil || *ev.Display.ExitCode != 0 {
				t.Fatalf("ToolEnd missing normalized exitCode: %+v", ev.Display)
			}
		case engine.Completed:
			sawCompleted = true
			if ev.Outcome != engine.Succeeded {
				t.Fatalf("Completed outcome = %q", ev.Outcome)
			}
		}
	}
	if !sawThought || !sawToolStart || !sawToolEnd || !sawCompleted || reply.String() != "hello world" {
		t.Fatalf("unexpected stream: thought=%v start=%v end=%v done=%v reply=%q", sawThought, sawToolStart, sawToolEnd, sawCompleted, reply.String())
	}

	// Resume must call session/resume (NOT session/load).
	err = a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "continue", ResumeSession: sessionID, Workspace: work}, func(engine.Event) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	methodBytes, err := os.ReadFile(methodFile)
	if err != nil || string(methodBytes) != "session/resume:"+sessionID {
		t.Fatalf("expected session/resume:%s, got %q (%v)", sessionID, string(methodBytes), err)
	}
}

func TestAgyACPPermissionOneShotAndWarning(t *testing.T) {
	outcomeFile := filepath.Join(t.TempDir(), "outcome.json")
	a, _ := agyFixtureAdapter(t, "permission", map[string]string{"ALVA_AGY_OUTCOME_FILE": outcomeFile})
	var warningSeen bool
	var resolvedAllowed *bool
	err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "clean build", Workspace: t.TempDir()}, func(ev engine.Event) error {
		switch ev.Kind {
		case engine.PermissionRequest:
			if strings.Contains(ev.Text, "Broad shell grant warning") {
				warningSeen = true
			}
			if ev.Effect != engine.EffectExecute || ev.Name != "execute" {
				t.Errorf("unexpected permission event: %+v", ev)
			}
			go func(session, id string) {
				if rErr := a.RespondPermission(context.Background(), session, id, engine.PermissionDecision{Allow: true}); rErr != nil {
					t.Errorf("RespondPermission: %v", rErr)
				}
			}(ev.SessionID, ev.ID)
		case engine.InteractionResolved:
			if ev.Resolution != nil {
				resolvedAllowed = ev.Resolution.Allowed
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !warningSeen {
		t.Fatal("expected agy.security.warning in PermissionRequest text")
	}
	if resolvedAllowed == nil || !*resolvedAllowed {
		t.Fatalf("expected InteractionResolved Allowed=true, got %v", resolvedAllowed)
	}
	var outcome acp.PermissionOutcome
	data, err := os.ReadFile(outcomeFile)
	if err != nil || json.Unmarshal(data, &outcome) != nil {
		t.Fatalf("read outcome: %v", err)
	}
	// Must select allow_once ("once"), NEVER allow_always ("always")!
	if outcome.Outcome != "selected" || outcome.OptionID != "once" {
		t.Fatalf("expected one-shot allow_once ('once'), got %+v", outcome)
	}
}

func TestAgyACPInteractionQuestionNeverAutoApproved(t *testing.T) {
	outcomeFile := filepath.Join(t.TempDir(), "outcome.json")
	a, _ := agyFixtureAdapter(t, "question", map[string]string{"ALVA_AGY_OUTCOME_FILE": outcomeFile})
	var sawQuestion, sawPermission bool
	err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "deploy", Workspace: t.TempDir()}, func(ev engine.Event) error {
		switch ev.Kind {
		case engine.PermissionRequest:
			sawPermission = true
		case engine.UserInputRequested:
			sawQuestion = true
			if ev.Question == nil || len(ev.Question.Questions) != 1 || ev.Question.Questions[0].Question != "Pick deployment target?" {
				t.Errorf("unexpected question payload: %+v", ev.Question)
			}
			go func(session, id string) {
				if rErr := a.RespondUserInput(context.Background(), session, id, engine.UserInputResponse{Answers: map[string][]string{"answer": {"Staging"}}}); rErr != nil {
					t.Errorf("RespondUserInput: %v", rErr)
				}
			}(ev.SessionID, ev.ID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if sawPermission || !sawQuestion {
		t.Fatalf("expected UserInputRequested (not PermissionRequest): sawPermission=%v sawQuestion=%v", sawPermission, sawQuestion)
	}
	var outcome acp.PermissionOutcome
	data, err := os.ReadFile(outcomeFile)
	if err != nil || json.Unmarshal(data, &outcome) != nil {
		t.Fatalf("read outcome: %v", err)
	}
	if outcome.Outcome != "selected" || outcome.OptionID != "opt-staging" {
		t.Fatalf("expected selected opt-staging, got %+v", outcome)
	}
}

func TestAgyACPVersionGateAndPseudoSuccessNotices(t *testing.T) {
	cases := []struct {
		mode string
		want engine.FailureKind
	}{
		{"wrong-server", engine.FailureStartup},
		{"old-version", engine.FailureStartup},
		{"auth-error", engine.FailureAuth},
		{"notice-401", engine.FailureAuth},
		{"notice-quota", engine.FailureRateLimit},
		{"notice-rebuild", engine.FailureExecution},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			a, _ := agyFixtureAdapter(t, tc.mode, nil)
			var gotKind engine.FailureKind
			var outcome engine.Outcome
			if err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "hi", Workspace: t.TempDir()}, func(ev engine.Event) error {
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
			if outcome != engine.Failed || gotKind != tc.want {
				t.Fatalf("mode=%s: outcome=%q failure=%q, want failed/%q", tc.mode, outcome, gotKind, tc.want)
			}
		})
	}
}

func TestAgyACPCancellation(t *testing.T) {
	a, _ := agyFixtureAdapter(t, "cancel", nil)
	var cancelOnce sync.Once
	var errEvent engine.Event
	var outcome engine.Outcome
	err := a.Execute(t.Context(), engine.Request{OwnerID: "owner-1", Prompt: "wait", Workspace: t.TempDir()}, func(ev engine.Event) error {
		if ev.Kind == engine.SessionStarted {
			cancelOnce.Do(func() {
				go func(id string) {
					_ = a.Cancel(context.Background(), id)
				}(ev.SessionID)
			})
		}
		if ev.Kind == engine.Error {
			errEvent = ev
		}
		if ev.Kind == engine.Completed {
			outcome = ev.Outcome
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome != engine.Cancelled || errEvent.Failure != engine.FailureCancelled || errEvent.Text != stoppedText {
		t.Fatalf("unexpected cancel terminal state: outcome=%q err=%+v", outcome, errEvent)
	}
}

func TestAgyNativeProfileSanitizesEnvAndNeverReadsProfileFiles(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(profile, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"never":"read"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(settings, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(profile, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(profile, 0o700)
		_ = os.Chmod(settings, 0o600)
	})

	env := composeAgyNativeEnvironment([]string{
		"HOME=" + home,
		"PATH=/usr/bin",
		"AGY_ACP_STORAGE=file",
		"GOOGLE_APPLICATION_CREDENTIALS=/tmp/adc.json",
		"GCLOUD_PROJECT=bad-proj",
		"CLOUDSDK_CORE_PROJECT=bad-proj2",
		"GEMINI_API_KEY=leak-me",
		"AGY_ADC_AUTH=1",
		"AGY_ACCOUNT=other",
		"AGY_LLM_GATEWAY_URL=http://bad",
		"CHROME_CRASHPAD_PIPE_NAME=pipe",
		"SAFE_VAR=keep",
	}, map[string]string{"PATH": "/custom/bin:/usr/bin"}, false)

	for _, scrubbed := range []string{"AGY_ACP_STORAGE", "GOOGLE_APPLICATION_CREDENTIALS", "GCLOUD_PROJECT", "CLOUDSDK_CORE_PROJECT", "GEMINI_API_KEY", "AGY_ADC_AUTH", "AGY_ACCOUNT", "AGY_LLM_GATEWAY_URL", "CHROME_CRASHPAD_PIPE_NAME"} {
		if _, exists := env[scrubbed]; exists {
			t.Fatalf("expected %s to be scrubbed from agy native env", scrubbed)
		}
	}
	if env["HOME"] != home || env["PATH"] != "/custom/bin:/usr/bin" || env["SAFE_VAR"] != "keep" || env[agyAutoUpdateEnv] != "true" {
		t.Fatalf("unexpected sanitized env: %+v", env)
	}
	if err := agyNativeProfile(env, profile, false); err != nil {
		t.Fatalf("metadata-only profile check failed on mode 000 directory: %v", err)
	}
	otherHome := t.TempDir()
	env["HOME"] = otherHome
	if err := agyNativeProfile(env, profile, false); err == nil {
		t.Fatal("expected profile check to reject moved HOME")
	}

	// Reject non-acp transport for antigravity.
	dir := t.TempDir()
	store, err := bindings.Open(t.Context(), filepath.Join(dir, "bindings"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := New(Config{Bindings: store, Vendor: "antigravity", Command: "/bin/true", StateDirectory: dir, ApprovedHostAccess: true}); err == nil {
		t.Fatal("expected antigravity without transport=acp to be rejected")
	}
	if _, err := New(Config{Bindings: store, Vendor: "codex", Command: "/bin/true", Transport: "acp", StateDirectory: dir, ApprovedHostAccess: true}); err == nil {
		t.Fatal("expected codex with transport=acp to be rejected")
	}
}

func TestAgySemverComparison(t *testing.T) {
	if cmp, ok := compareSemver("1.5.20", "1.5.5"); !ok || cmp <= 0 {
		t.Fatalf("1.5.20 vs 1.5.5 = (%d, %v)", cmp, ok)
	}
	if cmp, ok := compareSemver("1.5.5", "1.5.5"); !ok || cmp != 0 {
		t.Fatalf("1.5.5 vs 1.5.5 = (%d, %v)", cmp, ok)
	}
	if cmp, ok := compareSemver("1.5.4", "1.5.5"); !ok || cmp >= 0 {
		t.Fatalf("1.5.4 vs 1.5.5 = (%d, %v)", cmp, ok)
	}
	if _, ok := compareSemver("dev-build", "1.5.5"); ok {
		t.Fatal("expected non-semver to fail")
	}
	if err := validateAgyServer(acp.InitializeResponse{AgentInfo: &acp.Implementation{Name: agyServerName, Version: "1.5.20"}}); err != nil {
		t.Fatal(err)
	}
	if err := validateAgyServer(acp.InitializeResponse{AgentInfo: &acp.Implementation{Name: agyServerName, Version: "1.5.4"}}); err == nil || !errors.Is(err, err) {
		t.Fatal("expected old version rejection")
	}
}
