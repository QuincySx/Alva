package process

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/protocol/acp"
	"github.com/QuincySx/Alva/platform/storage/bindings"
)

func TestExternalDriversAdvertiseReasoningEffortWithoutSampling(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, tc := range []struct {
		vendor, transport string
		effort            string
		wantFlags         []string
	}{
		{vendor: "codex", transport: "exec", effort: "high", wantFlags: []string{"-m", "o3", "-c", "model_reasoning_effort=high"}},
		{vendor: "claude", transport: "stream-json", effort: "high", wantFlags: []string{"--model", "sonnet", "--effort", "high"}},
		{vendor: "pi", transport: "exec", effort: "none", wantFlags: []string{"--model", "openai/gpt-4o", "--thinking", "off"}},
		{vendor: "antigravity-cli", transport: "exec", effort: "minimal", wantFlags: []string{"--model", "gemini-2.5-pro", "--effort", "low"}},
	} {
		t.Run(tc.vendor, func(t *testing.T) {
			store, err := bindings.Open(t.Context(), filepath.Join(dir, tc.vendor+"-bindings"))
			if err != nil {
				t.Fatal(err)
			}
			a, err := New(Config{
				Bindings:           store,
				Vendor:             tc.vendor,
				Command:            "/bin/true",
				Transport:          tc.transport,
				StateDirectory:     filepath.Join(dir, tc.vendor+"-state"),
				ApprovedHostAccess: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = a.Close(context.Background()) }()
			cfg := a.Descriptor().Config
			if cfg.SupportsGeneration || !cfg.SupportsReasoningEffort || !cfg.ReasoningEffortSupported() {
				t.Fatalf("unexpected config surface for %s: %+v", tc.vendor, cfg)
			}
			req := engine.Request{
				OwnerID:    "owner",
				Workspace:  t.TempDir(),
				Model:      tc.wantFlags[1],
				Prompt:     "check",
				Generation: engine.GenerationOptions{ReasoningEffort: tc.effort},
			}
			argv, err := a.args(req, "run-1")
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < len(tc.wantFlags); i += 2 {
				idx := slices.Index(argv, tc.wantFlags[i])
				if idx < 0 || idx+1 >= len(argv) || argv[idx+1] != tc.wantFlags[i+1] {
					t.Fatalf("%s argv %v missing %q %q", tc.vendor, argv, tc.wantFlags[i], tc.wantFlags[i+1])
				}
			}
			temp := 0.5
			req.Generation.Temperature = &temp
			if _, err := a.args(req, "run-2"); !errors.Is(err, engine.ErrUnsupported) {
				t.Fatalf("%s accepted temperature override: %v", tc.vendor, err)
			}
		})
	}
}

func TestAgyACPSetModelAndEffortFixture(t *testing.T) {
	if os.Getenv("ALVA_AGY_MODEL_FIXTURE") != "1" {
		return
	}
	callsFile := os.Getenv("ALVA_AGY_CALLS_FILE")
	enc := json.NewEncoder(os.Stdout)
	reply := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	var calls []map[string]any
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &frame) != nil {
			os.Exit(2)
		}
		switch frame.Method {
		case "initialize":
			reply(frame.ID, map[string]any{
				"protocolVersion":   acp.Version,
				"agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}}},
				"agentInfo":         map[string]any{"name": agyServerName, "version": "1.5.20"},
			})
		case "session/new":
			reply(frame.ID, map[string]any{"sessionId": "agy-model-1"})
		case "session/resume":
			var params struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(frame.Params, &params)
			calls = append(calls, map[string]any{"method": frame.Method, "params": map[string]any{"sessionId": params.SessionID}})
			reply(frame.ID, map[string]any{"sessionId": params.SessionID})
		case "session/set_model", "session/set_config_option":
			var params map[string]any
			_ = json.Unmarshal(frame.Params, &params)
			calls = append(calls, map[string]any{"method": frame.Method, "params": params})
			reply(frame.ID, map[string]any{})
		case "session/prompt":
			if callsFile != "" {
				data, _ := json.Marshal(calls)
				_ = os.WriteFile(callsFile, data, 0o600)
			}
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "agy-model-1", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "ok"}}}})
			reply(frame.ID, map[string]any{"stopReason": "end_turn"})
		}
	}
	os.Exit(0)
}

func TestAgyACPSetsModelAndThoughtLevelBeforePrompt(t *testing.T) {
	t.Parallel()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	callsFile := filepath.Join(dir, "calls.json")
	store, err := bindings.Open(t.Context(), filepath.Join(dir, "bindings"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{
		Bindings:           store,
		Vendor:             "antigravity",
		Command:            bin,
		PrefixArgs:         []string{"-test.run=^TestAgyACPSetModelAndEffortFixture$", "--"},
		Transport:          "acp",
		StateDirectory:     filepath.Join(dir, "state"),
		ApprovedHostAccess: true,
		Env: map[string]string{
			"ALVA_AGY_MODEL_FIXTURE": "1",
			"ALVA_AGY_CALLS_FILE":    callsFile,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.Close(ctx)
	}()
	if !a.Descriptor().Config.SupportsReasoningEffort || a.Descriptor().Config.SupportsGeneration {
		t.Fatalf("unexpected ACP config surface: %+v", a.Descriptor().Config)
	}
	err = a.Execute(t.Context(), engine.Request{
		OwnerID:    "owner-agy-model",
		Workspace:  dir,
		Model:      "gemini-3-pro",
		Prompt:     "hello",
		Generation: engine.GenerationOptions{ReasoningEffort: "high"},
	}, func(engine.Event) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(callsFile)
	if err != nil {
		t.Fatal(err)
	}
	var calls []struct {
		Method string            `json:"method"`
		Params map[string]string `json:"params"`
	}
	if err := json.Unmarshal(raw, &calls); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].Method != "session/set_model" || calls[0].Params["modelId"] != "gemini-3-pro" ||
		calls[1].Method != "session/set_config_option" || calls[1].Params["configId"] != "thought_level" || calls[1].Params["value"] != "high" {
		t.Fatalf("unexpected ACP model/effort calls: %+v", calls)
	}
}

func TestCodexAndClaudeACPSetsConfigOptionsBeforePrompt(t *testing.T) {
	t.Parallel()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		vendor        string
		model         string
		effort        string
		wantEffortID  string
		wantEffortVal string
	}{
		{vendor: "codex-acp", model: "gpt-5.4", effort: "xhigh", wantEffortID: "reasoning_effort", wantEffortVal: "xhigh"},
		{vendor: "claude-acp", model: "claude-opus-4-6", effort: "xhigh", wantEffortID: "effort", wantEffortVal: "max"},
	} {
		t.Run(tc.vendor, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			callsFile := filepath.Join(dir, "calls.json")
			store, err := bindings.Open(t.Context(), filepath.Join(dir, "bindings"))
			if err != nil {
				t.Fatal(err)
			}
			a, err := New(Config{
				Bindings:           store,
				Vendor:             tc.vendor,
				Command:            bin,
				PrefixArgs:         []string{"-test.run=^TestAgyACPSetModelAndEffortFixture$"},
				Transport:          "acp",
				StateDirectory:     filepath.Join(dir, "state"),
				ApprovedHostAccess: true,
				Env: map[string]string{
					"ALVA_AGY_MODEL_FIXTURE": "1",
					"ALVA_AGY_CALLS_FILE":    callsFile,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = a.Close(ctx)
			}()
			if !a.Descriptor().Config.SupportsReasoningEffort || a.Descriptor().Config.SupportsGeneration {
				t.Fatalf("unexpected %s config surface: %+v", tc.vendor, a.Descriptor().Config)
			}
			if tc.vendor == "claude-acp" {
				err = a.Execute(t.Context(), engine.Request{
					OwnerID:    "owner-" + tc.vendor,
					Workspace:  dir,
					Prompt:     "hello",
					Generation: engine.GenerationOptions{ReasoningEffort: "none"},
				}, func(engine.Event) error { return nil })
				if !errors.Is(err, engine.ErrUnsupported) {
					t.Fatalf("expected claude-acp to reject reasoning effort none, got %v", err)
				}
			}
			err = a.Execute(t.Context(), engine.Request{
				OwnerID:    "owner-" + tc.vendor,
				Workspace:  dir,
				Model:      tc.model,
				Prompt:     "hello",
				Generation: engine.GenerationOptions{ReasoningEffort: tc.effort},
			}, func(engine.Event) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(callsFile)
			if err != nil {
				t.Fatal(err)
			}
			var calls []struct {
				Method string            `json:"method"`
				Params map[string]string `json:"params"`
			}
			if err := json.Unmarshal(raw, &calls); err != nil {
				t.Fatal(err)
			}
			if len(calls) != 2 ||
				calls[0].Method != "session/set_config_option" || calls[0].Params["configId"] != "model" || calls[0].Params["value"] != tc.model ||
				calls[1].Method != "session/set_config_option" || calls[1].Params["configId"] != tc.wantEffortID || calls[1].Params["value"] != tc.wantEffortVal {
				t.Fatalf("%s unexpected ACP calls: %+v", tc.vendor, calls)
			}
			// Verify session/resume works cleanly too.
			err = a.Execute(t.Context(), engine.Request{
				OwnerID:       "owner-" + tc.vendor,
				Workspace:     dir,
				ResumeSession: "agy-model-1",
				Prompt:        "follow-up",
			}, func(engine.Event) error { return nil })
			if err != nil {
				t.Fatalf("%s resume failed: %v", tc.vendor, err)
			}
			raw, err = os.ReadFile(callsFile)
			if err != nil {
				t.Fatal(err)
			}
			calls = nil
			if err := json.Unmarshal(raw, &calls); err != nil {
				t.Fatal(err)
			}
			if len(calls) != 1 || calls[0].Method != "session/resume" || calls[0].Params["sessionId"] != "agy-model-1" {
				t.Fatalf("%s unexpected resume calls: %+v", tc.vendor, calls)
			}
		})
	}
}
