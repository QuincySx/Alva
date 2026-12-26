package process

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/bindings"
)

func writeExecutableScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script fixture")
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func readCapturedLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimRight(string(raw), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func parseCapturedEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, line := range readCapturedLines(t, path) {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
		}
	}
	return out
}

func readAllJournals(t *testing.T, stateDir string) string {
	t.Helper()
	dir := filepath.Join(stateDir, "journals")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one journal file")
	}
	var all strings.Builder
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		all.Write(raw)
	}
	return all.String()
}

func openOverlayAdapter(t *testing.T, cfg Config) (*Adapter, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	store, err := bindings.Open(t.Context(), filepath.Join(t.TempDir(), "bindings"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	cfg.Bindings = store
	cfg.StateDirectory = dir
	cfg.ApprovedHostAccess = true
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.Close(ctx)
	})
	return a, dir
}

func TestClaudeConnectionOverlayNativeProfileAndIsolatedConfig(t *testing.T) {
	const secret = "sk-ant-overlay-secret-90123"
	const baseURL = "https://anthropic-proxy.example.com"
	const customModel = "claude-sonnet-4-5-custom"

	claudeScript := `#!/bin/sh
set -eu
: "${ALVA_TEST_ARGV_FILE:?}"
: "${ALVA_TEST_ENV_FILE:?}"
printf '%s\n' "$@" > "$ALVA_TEST_ARGV_FILE"
env > "$ALVA_TEST_ENV_FILE"
printf 'claude stderr leak %s\n' "${ANTHROPIC_API_KEY:-}" >&2
if [ "${ALVA_TEST_FAIL:-}" = "1" ]; then
  printf 'fatal auth error for %s\n' "${ANTHROPIC_API_KEY:-}" >&2
  exit 1
fi
IFS= read -r _prompt || true
printf '{"type":"system","subtype":"init","session_id":"claude-overlay-1"}\n'
printf '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu-1","name":"Bash","input":{"command":"curl -H %s"}}],"role":"assistant"}}\n' "${ANTHROPIC_API_KEY:-}"
printf '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu-1","content":"ok"}]}}\n'
printf '{"type":"assistant","message":{"content":[{"type":"text","text":"custom claude ok"}]}}\n'
printf '{"type":"result","subtype":"success","session_id":"claude-overlay-1","usage":{"input_tokens":5,"output_tokens":3}}\n'
if [ "${ALVA_TEST_STREAM_WAIT:-}" = "1" ]; then
  IFS= read -r _eof || true
fi
`

	t.Run("stream-json with NativeProfile injects overlay without touching ~/.claude and redacts secret", func(t *testing.T) {
		home, profile := lockedHome(t)
		t.Setenv("HOME", home)
		for _, key := range []string{"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"} {
			t.Setenv(key, "1")
		}
		t.Setenv("CLAUDE_CONFIG_DIR", "/ambient/should-be-scrubbed")
		t.Setenv("CLAUDE_SECURESTORAGE_CONFIG_DIR", "/ambient/keychain-should-be-scrubbed")

		scriptDir := t.TempDir()
		script := writeExecutableScript(t, scriptDir, "fake-claude", claudeScript)
		argvFile := filepath.Join(scriptDir, "argv.txt")
		envFile := filepath.Join(scriptDir, "env.txt")

		a, stateDir := openOverlayAdapter(t, Config{
			Vendor:             "claude",
			Command:            script,
			Transport:          "stream-json",
			CLIConfigDirectory: profile,
			NativeProfile:      true,
			Env: map[string]string{
				"ALVA_TEST_ARGV_FILE":   argvFile,
				"ALVA_TEST_ENV_FILE":    envFile,
				"ALVA_TEST_STREAM_WAIT": "1",
			},
			ResolveConnection: func(ctx context.Context, req engine.Request) (map[string]string, []string, error) {
				if req.AccountSource != "connection:conn-claude-1" || req.Model != customModel {
					return nil, nil, errors.New("unexpected request in ResolveConnection")
				}
				return map[string]string{
					"ANTHROPIC_BASE_URL":   baseURL,
					"ANTHROPIC_API_KEY":    secret,
					"ANTHROPIC_AUTH_TOKEN": "", "CLAUDE_CODE_USE_BEDROCK": "", "CLAUDE_CODE_USE_VERTEX": "",
				}, []string{secret}, nil
			},
		})

		var events []engine.Event
		err := a.Execute(t.Context(), engine.Request{
			OwnerID:       "owner-claude-native",
			Workspace:     t.TempDir(),
			Model:         customModel,
			Provider:      "anthropic",
			AccountSource: "connection:conn-claude-1",
			BillingRoute:  "connection:conn-claude-1",
			Prompt:        "hello custom claude",
		}, func(ev engine.Event) error {
			events = append(events, ev)
			return nil
		})
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}

		argv := readCapturedLines(t, argvFile)
		idx := slices.Index(argv, "--model")
		if idx < 0 || idx+1 >= len(argv) || argv[idx+1] != customModel {
			t.Fatalf("argv %v missing --model %q", argv, customModel)
		}

		env := parseCapturedEnv(t, envFile)
		if env["ANTHROPIC_BASE_URL"] != baseURL || env["ANTHROPIC_API_KEY"] != secret {
			t.Fatalf("injected env mismatch: BASE_URL=%q API_KEY=%q", env["ANTHROPIC_BASE_URL"], env["ANTHROPIC_API_KEY"])
		}
		for _, key := range []string{"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"} {
			if _, ok := env[key]; ok {
				t.Errorf("retained %s", key)
			}
		}
		if _, exists := env["CLAUDE_CONFIG_DIR"]; exists {
			t.Fatalf("NativeProfile must keep CLAUDE_CONFIG_DIR unset, got %q", env["CLAUDE_CONFIG_DIR"])
		}
		if env["HOME"] != home {
			t.Fatalf("HOME = %q, want %q", env["HOME"], home)
		}

		// Journal and emitted tool/error events must never leak the connection secret.
		journalData := readAllJournals(t, stateDir)
		if strings.Contains(journalData, secret) {
			t.Fatalf("connection secret leaked into Claude journal")
		}
		rawEvents, _ := json.Marshal(events)
		if strings.Contains(string(rawEvents), secret) {
			t.Fatalf("connection secret leaked into emitted Claude events: %s", string(rawEvents))
		}
	})

	t.Run("exec with isolated CLIConfigDirectory preserves config dir and redacts on failure", func(t *testing.T) {
		scriptDir := t.TempDir()
		script := writeExecutableScript(t, scriptDir, "fake-claude-exec", claudeScript)
		argvFile := filepath.Join(scriptDir, "argv.txt")
		envFile := filepath.Join(scriptDir, "env.txt")
		configDir := filepath.Join(t.TempDir(), "isolated-claude-cfg")
		if err := os.MkdirAll(configDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if resolved, err := filepath.EvalSymlinks(configDir); err == nil {
			configDir = resolved
		}
		sentinelPath := filepath.Join(configDir, "settings.json")
		const sentinelBody = `{"unchanged":true}`
		if err := os.WriteFile(sentinelPath, []byte(sentinelBody), 0o600); err != nil {
			t.Fatal(err)
		}

		a, stateDir := openOverlayAdapter(t, Config{
			Vendor:             "claude",
			Command:            script,
			Transport:          "exec",
			CLIConfigDirectory: configDir,
			Env: map[string]string{
				"ALVA_TEST_ARGV_FILE": argvFile,
				"ALVA_TEST_ENV_FILE":  envFile,
				"ALVA_TEST_FAIL":      "1",
			},
			ResolveConnection: func(context.Context, engine.Request) (map[string]string, []string, error) {
				return map[string]string{
					"ANTHROPIC_BASE_URL": baseURL,
					"ANTHROPIC_API_KEY":  secret,
				}, []string{secret}, nil
			},
		})

		var events []engine.Event
		err := a.Execute(t.Context(), engine.Request{
			OwnerID:       "owner-claude-exec",
			Workspace:     t.TempDir(),
			Model:         customModel,
			Provider:      "anthropic",
			AccountSource: "connection:conn-claude-2",
			BillingRoute:  "connection:conn-claude-2",
			Prompt:        "trigger failure",
		}, func(ev engine.Event) error {
			events = append(events, ev)
			return nil
		})
		if err != nil {
			t.Fatalf("Execute returned transport error %v, expected failed outcome event", err)
		}

		argv := readCapturedLines(t, argvFile)
		idx := slices.Index(argv, "--model")
		if idx < 0 || idx+1 >= len(argv) || argv[idx+1] != customModel {
			t.Fatalf("argv %v missing --model %q", argv, customModel)
		}
		env := parseCapturedEnv(t, envFile)
		if env["CLAUDE_CONFIG_DIR"] != configDir {
			t.Fatalf("CLAUDE_CONFIG_DIR = %q, want %q", env["CLAUDE_CONFIG_DIR"], configDir)
		}
		if env["ANTHROPIC_BASE_URL"] != baseURL || env["ANTHROPIC_API_KEY"] != secret {
			t.Fatalf("injected env mismatch: BASE_URL=%q API_KEY=%q", env["ANTHROPIC_BASE_URL"], env["ANTHROPIC_API_KEY"])
		}
		afterCfg, err := os.ReadFile(sentinelPath)
		if err != nil || string(afterCfg) != sentinelBody {
			t.Fatalf("CLIConfigDirectory file mutated: %q err=%v", string(afterCfg), err)
		}
		journalData := readAllJournals(t, stateDir)
		if strings.Contains(journalData, secret) {
			t.Fatalf("connection secret leaked into failed Claude journal")
		}
		rawEvents, _ := json.Marshal(events)
		if strings.Contains(string(rawEvents), secret) {
			t.Fatalf("connection secret leaked into Claude failure events: %s", string(rawEvents))
		}
	})
}

func TestCodexAppServerConnectionOverlayModelEnvAndRedaction(t *testing.T) {
	const secret = "sk-codex-overlay-secret-45678"
	const baseURL = "https://openai-proxy.example.com/v1"
	const customModel = "gpt-5.4-third-party"

	codexScript := `#!/bin/sh
set -eu
: "${ALVA_TEST_ENV_FILE:?}"
: "${ALVA_TEST_RPC_FILE:?}"
env > "$ALVA_TEST_ENV_FILE"
printf 'codex stderr leak %s\n' "${OPENAI_API_KEY:-}" >&2
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$ALVA_TEST_RPC_FILE"
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"fake-codex/1.0"}}\n' "$id"
      ;;
    *'"method":"thread/start"'*)
      printf '{"id":%s,"result":{"thread":{"id":"codex-overlay-1","cwd":"%s"}}}\n' "$id" "$PWD"
      ;;
    *'"method":"turn/start"'*)
      printf '{"id":%s,"result":{"turn":{"id":"turn-1","status":"inProgress"}}}\n' "$id"
      printf '{"method":"item/started","params":{"threadId":"codex-overlay-1","turnId":"turn-1","item":{"type":"agentMessage","id":"msg-1"}}}\n'
      printf '{"method":"item/agentMessage/delta","params":{"threadId":"codex-overlay-1","turnId":"turn-1","itemId":"msg-1","delta":"echo %s done"}}\n' "${OPENAI_API_KEY:-}"
      printf '{"method":"item/completed","params":{"threadId":"codex-overlay-1","turnId":"turn-1","item":{"type":"agentMessage","id":"msg-1","text":"echo %s done"}}}\n' "${OPENAI_API_KEY:-}"
      printf '{"method":"thread/tokenUsage/updated","params":{"threadId":"codex-overlay-1","turnId":"turn-1","tokenUsage":{"last":{"inputTokens":7,"outputTokens":4}}}}\n'
      printf '{"method":"turn/completed","params":{"threadId":"codex-overlay-1","turnId":"turn-1","turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
  esac
done
`
	scriptDir := t.TempDir()
	script := writeExecutableScript(t, scriptDir, "fake-codex", codexScript)
	envFile := filepath.Join(scriptDir, "env.txt")
	rpcFile := filepath.Join(scriptDir, "rpc.jsonl")

	a, stateDir := openOverlayAdapter(t, Config{
		Vendor:              "codex",
		Command:             script,
		Transport:           "app-server",
		CodexSandbox:        "readOnly",
		CodexApprovalPolicy: "onRequest",
		Env: map[string]string{
			"ALVA_TEST_ENV_FILE": envFile,
			"ALVA_TEST_RPC_FILE": rpcFile,
		},
		ResolveConnection: func(ctx context.Context, req engine.Request) (map[string]string, []string, error) {
			if req.AccountSource != "connection:conn-codex-1" || req.Model != customModel {
				return nil, nil, errors.New("unexpected request in Codex ResolveConnection")
			}
			return map[string]string{
				"OPENAI_BASE_URL": baseURL,
				"OPENAI_API_KEY":  secret,
			}, []string{secret}, nil
		},
	})

	var events []engine.Event
	err := a.Execute(t.Context(), engine.Request{
		OwnerID:       "owner-codex-overlay",
		Workspace:     t.TempDir(),
		Model:         customModel,
		Provider:      "openai_responses",
		AccountSource: "connection:conn-codex-1",
		BillingRoute:  "connection:conn-codex-1",
		Prompt:        "hello codex custom model",
	}, func(ev engine.Event) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatalf("Codex Execute failed: %v", err)
	}

	env := parseCapturedEnv(t, envFile)
	if env["OPENAI_BASE_URL"] != baseURL || env["OPENAI_API_KEY"] != secret {
		t.Fatalf("Codex env mismatch: BASE_URL=%q API_KEY=%q", env["OPENAI_BASE_URL"], env["OPENAI_API_KEY"])
	}

	var gotModel string
	for _, line := range readCapturedLines(t, rpcFile) {
		var frame struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal([]byte(line), &frame) == nil && frame.Method == "thread/start" {
			gotModel, _ = frame.Params["model"].(string)
		}
	}
	if gotModel != customModel {
		t.Fatalf("Codex thread/start params.model = %q, want %q", gotModel, customModel)
	}

	journalData := readAllJournals(t, stateDir)
	if strings.Contains(journalData, secret) {
		t.Fatalf("connection secret leaked into Codex journal")
	}
	rawEvents, _ := json.Marshal(events)
	if strings.Contains(string(rawEvents), secret) {
		t.Fatalf("connection secret leaked into Codex emitted events: %s", string(rawEvents))
	}
	var sawSucceeded bool
	for _, ev := range events {
		if ev.Kind == engine.Completed && ev.Outcome == engine.Succeeded {
			sawSucceeded = true
		}
	}
	if !sawSucceeded {
		t.Fatalf("expected Succeeded completion event, got %+v", events)
	}
}

func TestPiRPCConnectionOverlayModelProviderEnvAndRedaction(t *testing.T) {
	piScript := `#!/bin/sh
set -eu
: "${ALVA_TEST_ARGV_FILE:?}"
: "${ALVA_TEST_ENV_FILE:?}"
printf '%s\n' "$@" > "$ALVA_TEST_ARGV_FILE"
env > "$ALVA_TEST_ENV_FILE"

session_file=""
prev=""
for arg in "$@"; do
  if [ "$prev" = "--session" ]; then
    session_file="$arg"
    break
  fi
  prev="$arg"
done
if [ -n "$session_file" ] && [ ! -s "$session_file" ]; then
  printf '{"type":"session","version":3,"id":"pi-overlay-1","cwd":"%s"}\n' "$PWD" > "$session_file"
fi

leaked="${OPENAI_API_KEY:-}${ANTHROPIC_API_KEY:-}${GEMINI_API_KEY:-}"
printf 'pi stderr leak %s\n' "$leaked" >&2
printf '{"type":"extension_ui_request","id":"ready","method":"notify","message":"{\\"alvaBridge\\":1,\\"nonce\\":\\"%s\\",\\"kind\\":\\"ready\\"}"}\n' "${ALVA_PI_BRIDGE_NONCE:-}"

while IFS= read -r line; do
  id=$(printf '%s\n' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"pi-overlay-1","sessionFile":"%s","isStreaming":false,"isCompacting":false}}\n' "$id" "$session_file"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true,"data":{"disposition":"started"}}\n' "$id"
      printf '{"type":"agent_start"}\n'
      printf '{"type":"message_start","message":{"role":"assistant"}}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"echo %s ok"}}\n' "$leaked"
      printf '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"echo %s ok"}]}}\n' "$leaked"
      printf '{"type":"agent_end","willRetry":false}\n'
      printf '{"type":"agent_settled","aborted":false}\n'
      ;;
  esac
done
`

	cases := []struct {
		name         string
		model        string
		provider     string
		wantProvider string // empty means --provider must NOT be passed
		overlayEnv   map[string]string
		secret       string
	}{
		{
			name:         "model without slash passes --model and mapped --provider",
			model:        "gpt-5-mini-custom",
			provider:     "openai_responses",
			wantProvider: "openai",
			overlayEnv: map[string]string{
				"OPENAI_BASE_URL": "https://openai-proxy.example.com/v1",
				"OPENAI_API_KEY":  "sk-pi-openai-secret-11111",
			},
			secret: "sk-pi-openai-secret-11111",
		},
		{
			name:         "model with slash omits --provider flag",
			model:        "openrouter/anthropic/claude-sonnet-4",
			provider:     "openai_chat",
			wantProvider: "",
			overlayEnv: map[string]string{
				"OPENAI_BASE_URL": "https://openrouter.example.com/api/v1",
				"OPENAI_API_KEY":  "sk-pi-or-secret-22222",
			},
			secret: "sk-pi-or-secret-22222",
		},
		{
			name:         "gemini maps --provider google and injects GEMINI_API_KEY",
			model:        "gemini-2.5-pro",
			provider:     "gemini",
			wantProvider: "google",
			overlayEnv: map[string]string{
				"GEMINI_API_KEY": "gem-pi-secret-33333",
			},
			secret: "gem-pi-secret-33333",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scriptDir := t.TempDir()
			script := writeExecutableScript(t, scriptDir, "fake-pi", piScript)
			argvFile := filepath.Join(scriptDir, "argv.txt")
			envFile := filepath.Join(scriptDir, "env.txt")

			a, stateDir := openOverlayAdapter(t, Config{
				Vendor:    "pi",
				Command:   script,
				Transport: "rpc",
				Env: map[string]string{
					"ALVA_TEST_ARGV_FILE": argvFile,
					"ALVA_TEST_ENV_FILE":  envFile,
				},
				ResolveConnection: func(context.Context, engine.Request) (map[string]string, []string, error) {
					return tc.overlayEnv, []string{tc.secret}, nil
				},
			})

			var events []engine.Event
			err := a.Execute(t.Context(), engine.Request{
				OwnerID:       "owner-pi-" + tc.provider,
				Workspace:     t.TempDir(),
				Model:         tc.model,
				Provider:      tc.provider,
				AccountSource: "connection:conn-pi-1",
				BillingRoute:  "connection:conn-pi-1",
				Prompt:        "hello pi overlay",
			}, func(ev engine.Event) error {
				events = append(events, ev)
				return nil
			})
			if err != nil {
				t.Fatalf("Pi Execute failed: %v", err)
			}

			argv := readCapturedLines(t, argvFile)
			modelIdx := slices.Index(argv, "--model")
			if modelIdx < 0 || modelIdx+1 >= len(argv) || argv[modelIdx+1] != tc.model {
				t.Fatalf("argv %v missing --model %q", argv, tc.model)
			}
			provIdx := slices.Index(argv, "--provider")
			if tc.wantProvider == "" {
				if provIdx >= 0 {
					t.Fatalf("argv %v unexpectedly passed --provider when model %q contains '/'", argv, tc.model)
				}
			} else {
				if provIdx < 0 || provIdx+1 >= len(argv) || argv[provIdx+1] != tc.wantProvider {
					t.Fatalf("argv %v missing --provider %q", argv, tc.wantProvider)
				}
			}

			env := parseCapturedEnv(t, envFile)
			for k, want := range tc.overlayEnv {
				if env[k] != want {
					t.Fatalf("env[%q] = %q, want %q", k, env[k], want)
				}
			}

			journalData := readAllJournals(t, stateDir)
			if strings.Contains(journalData, tc.secret) {
				t.Fatalf("connection secret leaked into Pi journal")
			}
			rawEvents, _ := json.Marshal(events)
			if strings.Contains(string(rawEvents), tc.secret) {
				t.Fatalf("connection secret leaked into Pi emitted events: %s", string(rawEvents))
			}
			var sawSucceeded bool
			for _, ev := range events {
				if ev.Kind == engine.Completed && ev.Outcome == engine.Succeeded {
					sawSucceeded = true
				}
			}
			if !sawSucceeded {
				t.Fatalf("expected Succeeded completion event, got %+v", events)
			}
		})
	}
}

func TestConnectionOverlayRejectionsDoNotSpawnProcess(t *testing.T) {
	spawnScript := `#!/bin/sh
: "${ALVA_SPAWN_MARKER:?}"
printf 'spawned\n' > "$ALVA_SPAWN_MARKER"
exit 99
`
	transports := []struct {
		vendor    string
		transport string
		sandbox   string
		approval  string
	}{
		{vendor: "claude", transport: "stream-json"},
		{vendor: "codex", transport: "app-server", sandbox: "readOnly", approval: "onRequest"},
		{vendor: "pi", transport: "rpc"},
	}

	resolveBoom := errors.New("connection secret unavailable")

	for _, tr := range transports {
		t.Run(tr.vendor+"/"+tr.transport, func(t *testing.T) {
			scriptDir := t.TempDir()
			script := writeExecutableScript(t, scriptDir, "must-not-run", spawnScript)

			t.Run("non-connection mismatched AccountSource rejected without spawn", func(t *testing.T) {
				marker := filepath.Join(scriptDir, "mismatch.marker")
				var resolveCalls atomic.Int32
				a, _ := openOverlayAdapter(t, Config{
					Vendor:              tr.vendor,
					Command:             script,
					Transport:           tr.transport,
					CodexSandbox:        tr.sandbox,
					CodexApprovalPolicy: tr.approval,
					Env:                 map[string]string{"ALVA_SPAWN_MARKER": marker},
					ResolveConnection: func(context.Context, engine.Request) (map[string]string, []string, error) {
						resolveCalls.Add(1)
						return nil, nil, nil
					},
				})
				err := a.Execute(t.Context(), engine.Request{
					OwnerID:       "owner-mismatch",
					Workspace:     t.TempDir(),
					Model:         "custom-model",
					AccountSource: "explicit CLI configuration sha256:different-account",
					Prompt:        "should reject",
				}, func(engine.Event) error { return nil })
				if err == nil {
					t.Fatal("expected owner mismatch error, got nil")
				}
				if resolveCalls.Load() != 0 {
					t.Fatalf("ResolveConnection should not run for non-connection AccountSource, got %d calls", resolveCalls.Load())
				}
				if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("process was spawned despite account mismatch (stat err=%v)", statErr)
				}
			})

			t.Run("connection target with nil ResolveConnection rejected without spawn", func(t *testing.T) {
				marker := filepath.Join(scriptDir, "nil-resolver.marker")
				a, _ := openOverlayAdapter(t, Config{
					Vendor:              tr.vendor,
					Command:             script,
					Transport:           tr.transport,
					CodexSandbox:        tr.sandbox,
					CodexApprovalPolicy: tr.approval,
					Env:                 map[string]string{"ALVA_SPAWN_MARKER": marker},
					ResolveConnection:   nil,
				})
				err := a.Execute(t.Context(), engine.Request{
					OwnerID:       "owner-nil-resolver",
					Workspace:     t.TempDir(),
					Model:         "custom-model",
					AccountSource: "connection:conn-1",
					Prompt:        "should reject",
				}, func(engine.Event) error { return nil })
				if err == nil {
					t.Fatal("expected rejection when ResolveConnection is nil, got nil")
				}
				if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("process was spawned despite nil ResolveConnection (stat err=%v)", statErr)
				}
			})

			t.Run("ResolveConnection error propagates without spawning process", func(t *testing.T) {
				marker := filepath.Join(scriptDir, "resolve-err.marker")
				a, _ := openOverlayAdapter(t, Config{
					Vendor:              tr.vendor,
					Command:             script,
					Transport:           tr.transport,
					CodexSandbox:        tr.sandbox,
					CodexApprovalPolicy: tr.approval,
					Env:                 map[string]string{"ALVA_SPAWN_MARKER": marker},
					ResolveConnection: func(context.Context, engine.Request) (map[string]string, []string, error) {
						return nil, nil, resolveBoom
					},
				})
				err := a.Execute(t.Context(), engine.Request{
					OwnerID:       "owner-resolve-err",
					Workspace:     t.TempDir(),
					Model:         "custom-model",
					AccountSource: "connection:conn-1",
					Prompt:        "should fail before spawn",
				}, func(engine.Event) error { return nil })
				if !errors.Is(err, resolveBoom) {
					t.Fatalf("Execute err = %v, want %v", err, resolveBoom)
				}
				if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("process was spawned despite ResolveConnection error (stat err=%v)", statErr)
				}
			})
		})
	}
}

func TestClaudeConnectionTextAndUnset(t *testing.T) {
	for _, transport := range []string{"stream-json", "exec"} {
		t.Run(transport, func(t *testing.T) {
			dir := t.TempDir()
			script := writeExecutableScript(t, dir, "claude", `#!/bin/sh
IFS= read -r input || true
env > "$CAPTURE"
printf '%s\n' '{"type":"system","subtype":"init","session_id":"session-1"}' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"echo split-"}}}' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"secret-123"}}}'
printf '{"type":"assistant","message":{"content":[{"type":"text","text":"echo %s"}]}}\n' "$ANTHROPIC_API_KEY"
printf '%s\n' '{"type":"result","subtype":"success","session_id":"session-1"}'
`)
			const key = "split-secret-123"
			env := map[string]string{"CAPTURE": filepath.Join(dir, "env")}
			overlay := map[string]string{"ANTHROPIC_API_KEY": key}
			unset := []string{"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_GENAI_USE_VERTEXAI"}
			for _, k := range unset {
				t.Setenv(k, "1")
				env[k] = "1"
				overlay[k] = ""
			}
			a, _ := openOverlayAdapter(t, Config{Vendor: "claude", Transport: transport, Command: script, Env: env, ResolveConnection: func(context.Context, engine.Request) (map[string]string, []string, error) {
				return overlay, []string{key}, nil
			}})
			var delta, message string
			err := a.Execute(t.Context(), engine.Request{Workspace: dir, OwnerID: "owner", Model: "custom", Prompt: "hello", AccountSource: "connection:test", BillingRoute: "connection:test", Provider: "anthropic"}, func(e engine.Event) error {
				switch e.Kind {
				case engine.MessageDelta:
					delta += e.Text
				case engine.Message:
					message += e.Text
				}
				return nil
			})
			if err != nil || !strings.HasPrefix(delta, "echo ") || !strings.HasPrefix(message, "echo ") || strings.Contains(delta+message, key) {
				t.Fatalf("delta=%q message=%q err=%v", delta, message, err)
			}
			got := parseCapturedEnv(t, env["CAPTURE"])
			for _, k := range unset {
				if _, ok := got[k]; ok {
					t.Errorf("retained %s", k)
				}
			}
		})
	}
}

func TestConnectionNoAuthRemovesConfiguredKeys(t *testing.T) {
	keys := []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"}
	dir := t.TempDir()
	script := writeExecutableScript(t, dir, "claude", `#!/bin/sh
env > "$CAPTURE"
printf '%s\n' '{"type":"system","subtype":"init","session_id":"session-1"}' '{"type":"result","subtype":"success","session_id":"session-1"}'
`)
	env := map[string]string{"CAPTURE": filepath.Join(dir, "captured"), "OPENAI_BASE_URL": "https://ambient.invalid"}
	overlay := map[string]string{"OPENAI_BASE_URL": "http://localhost:11434/v1"}
	for _, key := range keys {
		t.Setenv(key, "ambient-secret")
		env[key] = "configured-secret"
		overlay[key] = ""
	}
	a, _ := openOverlayAdapter(t, Config{Vendor: "claude", Transport: "exec", Command: script, Env: env, ResolveConnection: func(context.Context, engine.Request) (map[string]string, []string, error) { return overlay, nil, nil }})
	if err := a.Execute(t.Context(), engine.Request{Workspace: dir, OwnerID: "owner", Model: "custom", Prompt: "hello", AccountSource: "connection:test", BillingRoute: "connection:test", Provider: "anthropic"}, func(engine.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	got := parseCapturedEnv(t, env["CAPTURE"])
	for _, k := range keys {
		if _, ok := got[k]; ok {
			t.Errorf("retained %s", k)
		}
	}
	if got["OPENAI_BASE_URL"] != overlay["OPENAI_BASE_URL"] {
		t.Fatal("ambient endpoint retained")
	}
}

func TestNativeProfileEnvAllowlistBlocksAmbientSecrets(t *testing.T) {
	t.Parallel()
	inherited := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=/Users/tester",
		"USER=tester",
		"LOGNAME=tester",
		"SHELL=/bin/zsh",
		"TMPDIR=/tmp/tester",
		"LANG=en_US.UTF-8",
		"LC_CTYPE=UTF-8",
		"TERM=xterm-256color",
		"HTTP_PROXY=http://proxy.internal:8080",
		"HTTPS_PROXY=http://proxy.internal:8443",
		"NO_PROXY=corp.internal",
		"SSL_CERT_FILE=/etc/ssl/corp.pem",
		"SSH_AUTH_SOCK=/tmp/ssh.sock",
		"XDG_CONFIG_HOME=/Users/tester/.config",
		"MISE_DATA_DIR=/Users/tester/.local/share/mise",
		// Ambient secrets & arbitrary vars that must NEVER be inherited:
		"OPENAI_API_KEY=sk-ambient-openai",
		"ANTHROPIC_API_KEY=sk-ambient-anthropic",
		"GEMINI_API_KEY=gem-ambient",
		"AWS_SECRET_ACCESS_KEY=aws-secret",
		"GITHUB_TOKEN=ghp-ambient",
		"DATABASE_URL=postgres://secret@db/prod",
		"ARBITRARY_CUSTOM_ENV=ambient-leak",
	}
	overrides := map[string]string{
		"EXPLICIT_OVERRIDE": "allowed-override",
	}
	wantAllowed := []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG", "LC_CTYPE",
		"TERM", "HTTP_PROXY", "HTTPS_PROXY", "SSL_CERT_FILE", "SSH_AUTH_SOCK",
		"XDG_CONFIG_HOME", "MISE_DATA_DIR", "EXPLICIT_OVERRIDE",
	}
	wantBlocked := []string{
		"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY",
		"AWS_SECRET_ACCESS_KEY", "GITHUB_TOKEN", "DATABASE_URL", "ARBITRARY_CUSTOM_ENV",
	}

	codexEnv := composeCodexEnvironment(inherited, overrides, "/managed/codex", false)
	claudeEnv := composeClaudeNativeEnvironment(inherited, overrides, false)

	for name, env := range map[string]map[string]string{"codex": codexEnv, "claude": claudeEnv} {
		for _, key := range wantAllowed {
			if env[key] == "" {
				t.Errorf("%s native env dropped allowlisted key %s", name, key)
			}
		}
		for _, key := range wantBlocked {
			if val, exists := env[key]; exists {
				t.Errorf("%s native env leaked non-allowlisted ambient key %s=%q", name, key, val)
			}
		}
	}
}

func TestClaudeTextRedactionPreservesNonSecretEnvValuesAndRedactsCredentials(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	script := writeExecutableScript(t, dir, "claude", `#!/bin/sh
IFS= read -r _input || true
printf '%s\n' '{"type":"system","subtype":"init","session_id":"session-nonsecret-1"}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"hello from claude with "}}}'
printf '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"%s"}}}\n' "$EXPLICIT_API_KEY"
printf '{"type":"assistant","message":{"content":[{"type":"text","text":"hello from claude with %s"}]}}\n' "$EXPLICIT_API_KEY"
printf '%s\n' '{"type":"result","subtype":"success","session_id":"session-nonsecret-1"}'
`)
	const apiSecret = "sk-claude-real-secret-999"
	a, _ := openOverlayAdapter(t, Config{
		Vendor:    "claude",
		Transport: "exec",
		Command:   script,
		Env: map[string]string{
			"ALVA_SCENARIO_ENGINE_FIXTURE": "claude",
			"EXPLICIT_API_KEY":             apiSecret,
		},
	})
	var delta, message string
	err := a.Execute(t.Context(), engine.Request{
		Workspace:     dir,
		OwnerID:       "owner",
		Prompt:        "hi",
		AccountSource: a.AccountSource(),
	}, func(ev engine.Event) error {
		switch ev.Kind {
		case engine.MessageDelta:
			delta += ev.Text
		case engine.Message:
			message += ev.Text
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !strings.Contains(message, "hello from claude") || !strings.Contains(delta, "hello from claude") {
		t.Fatalf("non-secret env value corrupted Claude prose: delta=%q message=%q", delta, message)
	}
	if strings.Contains(delta+message, apiSecret) || !strings.Contains(message, "[REDACTED]") {
		t.Fatalf("credential-keyed env secret was not redacted from Claude prose: delta=%q message=%q", delta, message)
	}
}
