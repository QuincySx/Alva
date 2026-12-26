package bootstrap

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestDynamicConnectionUsesRealProviderAcrossReopenAndRejectsOldRoute(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer synthetic-dynamic-key" || r.Header.Get("X-Explicit-Fixture") != "synthetic-header-value" {
			http.Error(w, "fixture route/auth mismatch", 400)
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "exact-dynamic-model" {
			http.Error(w, "fixture model mismatch", 400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"fixture\",\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"real dynamic answer\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer server.Close()
	config := Config{OpenStores: LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), Demo: true}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()
	saved, err := a.Service.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "Local explicit fixture", Protocol: "openai_chat", Endpoint: server.URL + "/v1/chat/completions", Auth: "api_key", APIKey: "synthetic-dynamic-key", Headers: map[string]string{"X-Explicit-Fixture": "synthetic-header-value"}, ReplaceHeaders: true, Enabled: true, Models: []hub.ConnectionModel{{ID: "exact-dynamic-model", Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 {
		t.Fatal("saving connection executed a model request")
	}
	targets := a.Service.AvailableTargets()
	if len(targets) != 2 {
		t.Fatal("enabled model did not enter route list")
	}
	target := targets[1]
	session, err := a.Service.Create(t.Context(), "dynamic model", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Store.Switch(t.Context(), session.ID, target, "explicit fixture model selection"); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Service.Submit(t.Context(), session.ID, "actual dynamic request", nil); err != nil {
		t.Fatal(err)
	}
	detail := awaitTerminal(t, a, session.ID)
	branch, err := product.ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	history, err := a.Store.History(t.Context(), session.ID, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(history)
	if strings.Contains(string(encoded), "synthetic-dynamic-key") || strings.Contains(string(encoded), "synthetic-header-value") {
		t.Fatal("credential entered product history")
	}
	closeApp(t, a)
	a, err = Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatal("reopen replayed a model request")
	}
	if _, err = a.Service.Submit(t.Context(), session.ID, "resume exact route", nil); err != nil {
		t.Fatal(err)
	}
	detail = awaitTerminal(t, a, session.ID)
	resumed, err := product.ActiveBranch(detail)
	if err != nil || resumed.NativeSessionID != branch.NativeSessionID || requests.Load() != 2 {
		t.Fatal("durable connection did not resume exact native route", err)
	}
	disabled, err := a.Service.Connections.SetEnabled(t.Context(), saved.ID, saved.Revision, false)
	if err != nil || disabled.Enabled {
		t.Fatal("disable", err)
	}
	if len(a.Service.AvailableTargets()) != 1 {
		t.Fatal("disabled route remained selectable")
	}
	if _, err = a.Service.Submit(t.Context(), session.ID, "must not call changed route", nil); !errors.Is(err, product.ErrRouteUnavailable) || a.Runtime.HasActive() || requests.Load() != 2 {
		t.Fatal("product admitted a disabled connection route", err)
	}
	// Direct core admission still reaches the actual recipe's immutable
	// connection binding and must refuse a stale revision without HTTP.
	_, done, err := a.Runtime.Start(t.Context(), session.ID, "must not call changed route")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err == nil {
			t.Fatal("stale connection recipe succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale connection owner did not finish")
	}
	detail, err = a.Store.Detail(t.Context(), session.ID)
	if err != nil || detail.Session.Status != engine.Failed || requests.Load() != 2 {
		t.Fatal("stale route silently reused a provider", detail.Session.Status, err)
	}
	if err = a.Service.Connections.Delete(t.Context(), saved.ID, disabled.Revision); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeSessionHeaderAppliedOnlyForOpenCodeEndpoints(t *testing.T) {
	t.Parallel()
	oc := provider.Config{Endpoint: "https://opencode.ai/inference/go/openai/v1/chat/completions", Model: "deepseek-v4.1-flash"}
	applyProviderSessionHeaders(&oc, "conv-12345")
	if got := oc.Headers["X-Opencode-Session"]; got != "ses_conv-12345" {
		t.Fatalf("OpenCode session header = %q, want ses_conv-12345", got)
	}

	// Explicit user header is preserved untouched.
	custom := provider.Config{
		Endpoint: "https://opencode.ai/inference/go/v1/chat/completions",
		Model:    "deepseek-v4.1-flash",
		Headers:  map[string]string{"x-opencode-session": "ses_explicit"},
	}
	applyProviderSessionHeaders(&custom, "conv-999")
	if got := custom.Headers["x-opencode-session"]; got != "ses_explicit" || len(custom.Headers) != 1 {
		t.Fatalf("explicit x-opencode-session overwritten: %+v", custom.Headers)
	}

	// Non-OpenCode endpoints are never modified.
	other := provider.Config{Endpoint: "https://openrouter.ai/api/v1/chat/completions", Model: "openai/gpt-5"}
	applyProviderSessionHeaders(&other, "conv-12345")
	if len(other.Headers) != 0 {
		t.Fatalf("non-OpenCode endpoint got unexpected headers: %+v", other.Headers)
	}
}

func TestResolveExternalConnectionEnv(t *testing.T) {
	t.Parallel()
	config := Config{OpenStores: LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), Demo: true}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()

	save := func(u hub.ConnectionUpdate) hub.ModelConnection {
		t.Helper()
		saved, err := a.Service.Connections.Save(t.Context(), u)
		if err != nil {
			t.Fatalf("Save(%s): %v", u.Name, err)
		}
		return saved
	}

	openAIResp := save(hub.ConnectionUpdate{
		Name:     "OpenAI Responses Proxy",
		Protocol: "openai_responses",
		Endpoint: "https://proxy.example.com/v1/responses",
		Auth:     "api_key",
		APIKey:   "sk-resp-secret-111",
		Enabled:  true,
		Models:   []hub.ConnectionModel{{ID: "gpt-5-custom", Enabled: true}},
	})
	openAIChat := save(hub.ConnectionUpdate{
		Name:     "OpenAI Chat Proxy",
		Protocol: "openai_chat",
		Endpoint: "https://router.example.com/api/v1/chat/completions",
		Auth:     "api_key",
		APIKey:   "sk-chat-secret-222",
		Enabled:  true,
		Models:   []hub.ConnectionModel{{ID: "openai/gpt-4.1", Enabled: true}},
	})
	anthropicV1 := save(hub.ConnectionUpdate{
		Name:     "Anthropic V1 Proxy",
		Protocol: "anthropic",
		Endpoint: "https://anthropic.example.com/v1/messages",
		Auth:     "api_key",
		APIKey:   "sk-ant-v1-secret-333",
		Enabled:  true,
		Models:   []hub.ConnectionModel{{ID: "claude-sonnet-4-5", Enabled: true}},
	})
	anthropicMessages := save(hub.ConnectionUpdate{
		Name:     "Anthropic Custom Path Proxy",
		Protocol: "anthropic",
		Endpoint: "https://anthropic.example.com/custom/messages",
		Auth:     "api_key",
		APIKey:   "sk-ant-msg-secret-444",
		Enabled:  true,
		Models:   []hub.ConnectionModel{{ID: "claude-opus-4-6", Enabled: true}},
	})
	geminiConn := save(hub.ConnectionUpdate{
		Name:     "Gemini Key Connection",
		Protocol: "gemini",
		Endpoint: "https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent",
		Auth:     "api_key",
		APIKey:   "gem-secret-555",
		Enabled:  true,
		Models:   []hub.ConnectionModel{{ID: "gemini-2.5-pro", Enabled: true}},
	})
	noAuthConn := save(hub.ConnectionUpdate{
		Name:     "Local Ollama No Auth",
		Protocol: "openai_chat",
		Endpoint: "http://127.0.0.1:11434/v1/chat/completions",
		Auth:     "none",
		Enabled:  true,
		Models:   []hub.ConnectionModel{{ID: "qwen3:32b", Enabled: true}},
	})

	for proto, key := range map[string]string{"anthropic": "ANTHROPIC_API_KEY", "gemini": "GEMINI_API_KEY", "openai_responses": "OPENAI_API_KEY"} {
		ep := "http://127.0.0.1:11434/v1"
		if proto == "gemini" {
			ep = "https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent"
		}
		c := save(hub.ConnectionUpdate{Name: "No auth " + proto, Protocol: proto, Endpoint: ep, Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: "local", Enabled: true}}})
		target := c.Target(c.Models[0])
		env, secrets, err := resolveExternalConnectionEnv(t.Context(), a.Service.Connections, "pi", engine.Request{Model: target.ModelID, Provider: target.ProviderID, AccountSource: target.AccountSource, BillingRoute: target.BillingRoute})
		if value, ok := env[key]; err != nil || !ok || value != "" || len(secrets) != 0 {
			t.Fatalf("%s missing deletion: %v", proto, err)
		}
	}
	cases := []struct {
		name        string
		vendor      string
		conn        hub.ModelConnection
		model       string
		wantEnv     map[string]string
		wantSecrets []string
	}{
		{
			name:   "openai_responses strips /responses",
			vendor: "codex",
			conn:   openAIResp,
			model:  "gpt-5-custom",
			wantEnv: map[string]string{
				"OPENAI_BASE_URL": "https://proxy.example.com/v1",
				"OPENAI_API_KEY":  "sk-resp-secret-111",
			},
			wantSecrets: []string{"sk-resp-secret-111"},
		},
		{
			name:   "openai_chat strips /chat/completions",
			vendor: "pi",
			conn:   openAIChat,
			model:  "openai/gpt-4.1",
			wantEnv: map[string]string{
				"OPENAI_BASE_URL": "https://router.example.com/api/v1",
				"OPENAI_API_KEY":  "sk-chat-secret-222",
			},
			wantSecrets: []string{"sk-chat-secret-222"},
		},
		{
			name:   "anthropic strips /v1/messages",
			vendor: "claude",
			conn:   anthropicV1,
			model:  "claude-sonnet-4-5",
			wantEnv: map[string]string{
				"ANTHROPIC_BASE_URL": "https://anthropic.example.com",
				"ANTHROPIC_API_KEY":  "sk-ant-v1-secret-333",
			},
			wantSecrets: []string{"sk-ant-v1-secret-333"},
		},
		{
			name:   "anthropic strips /messages",
			vendor: "claude",
			conn:   anthropicMessages,
			model:  "claude-opus-4-6",
			wantEnv: map[string]string{
				"ANTHROPIC_BASE_URL": "https://anthropic.example.com/custom",
				"ANTHROPIC_API_KEY":  "sk-ant-msg-secret-444",
			},
			wantSecrets: []string{"sk-ant-msg-secret-444"},
		},
		{
			name:   "gemini sets GEMINI_API_KEY only (current no-base-url contract)",
			vendor: "pi",
			conn:   geminiConn,
			model:  "gemini-2.5-pro",
			wantEnv: map[string]string{
				"GEMINI_API_KEY": "gem-secret-555",
			},
			wantSecrets: []string{"gem-secret-555"},
		},
		{
			name:   "auth none injects base url without API key or secret",
			vendor: "pi",
			conn:   noAuthConn,
			model:  "qwen3:32b",
			wantEnv: map[string]string{
				"OPENAI_BASE_URL": "http://127.0.0.1:11434/v1",
			},
			wantSecrets: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.conn.Target(tc.conn.Models[0])
			req := engine.Request{
				Model:         target.ModelID,
				Provider:      target.ProviderID,
				AccountSource: target.AccountSource,
				BillingRoute:  target.BillingRoute,
			}
			env, secrets, err := resolveExternalConnectionEnv(t.Context(), a.Service.Connections, tc.vendor, req)
			if err != nil {
				t.Fatalf("resolveExternalConnectionEnv error = %v", err)
			}
			switch target.ProviderID {
			case "anthropic":
				for _, k := range []string{"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX"} {
					tc.wantEnv[k] = ""
				}
			case "gemini":
				tc.wantEnv["GOOGLE_GENAI_USE_VERTEXAI"] = ""
				tc.wantEnv["GOOGLE_API_KEY"] = ""
			case "openai_chat":
				if tc.conn.Auth == "none" {
					tc.wantEnv["OPENAI_API_KEY"] = ""
				}
			}
			if len(env) != len(tc.wantEnv) {
				t.Fatalf("env = %+v, want %+v", env, tc.wantEnv)
			}
			for k, want := range tc.wantEnv {
				if got, ok := env[k]; !ok || got != want {
					t.Fatalf("env[%q] = %q, want %q", k, got, want)
				}
			}
			if len(secrets) != len(tc.wantSecrets) {
				t.Fatalf("secrets = %v, want %v", secrets, tc.wantSecrets)
			}
			for i, want := range tc.wantSecrets {
				if secrets[i] != want {
					t.Fatalf("secrets[%d] = %q, want %q", i, secrets[i], want)
				}
			}
		})
	}

	t.Run("nil connections service returns error", func(t *testing.T) {
		target := openAIResp.Target(openAIResp.Models[0])
		_, _, err := resolveExternalConnectionEnv(t.Context(), nil, "codex", engine.Request{
			Model:         target.ModelID,
			Provider:      target.ProviderID,
			AccountSource: target.AccountSource,
			BillingRoute:  target.BillingRoute,
		})
		if err == nil || !strings.Contains(err.Error(), "model connection service is unavailable") {
			t.Fatalf("nil connections err = %v, want unavailable error", err)
		}
	})

	t.Run("unsupported or mismatched protocol returns explicit error", func(t *testing.T) {
		target := anthropicV1.Target(anthropicV1.Models[0])
		_, _, err := resolveExternalConnectionEnv(t.Context(), a.Service.Connections, "claude", engine.Request{
			Model:         target.ModelID,
			Provider:      "unsupported_protocol",
			AccountSource: target.AccountSource,
			BillingRoute:  target.BillingRoute,
		})
		if err == nil {
			t.Fatal("expected error for unsupported/mismatched protocol, got nil")
		}
		// Incompatible engine/protocol pairing (e.g. codex with anthropic or gemini) must fail cleanly.
		if _, _, err := resolveExternalConnectionEnv(t.Context(), a.Service.Connections, "codex", engine.Request{
			Model:         target.ModelID,
			Provider:      target.ProviderID,
			AccountSource: target.AccountSource,
			BillingRoute:  target.BillingRoute,
		}); err == nil {
			t.Fatal("expected error when pairing codex with anthropic connection")
		}
		gemTarget := geminiConn.Target(geminiConn.Models[0])
		if _, _, err := resolveExternalConnectionEnv(t.Context(), a.Service.Connections, "claude", engine.Request{
			Model:         gemTarget.ModelID,
			Provider:      gemTarget.ProviderID,
			AccountSource: gemTarget.AccountSource,
			BillingRoute:  gemTarget.BillingRoute,
		}); err == nil {
			t.Fatal("expected error when pairing claude with gemini connection")
		}
	})

	t.Run("fail closed on custom gemini endpoint, custom headers, extra body, and query endpoints", func(t *testing.T) {
		customGemini := save(hub.ConnectionUpdate{
			Name:     "Custom Gemini Proxy",
			Protocol: "gemini",
			Endpoint: "https://gemini-proxy.example.com/v1beta/models/{model}:generateContent",
			Auth:     "api_key",
			APIKey:   "gem-custom-secret",
			Enabled:  true,
			Models:   []hub.ConnectionModel{{ID: "gemini-2.5-pro", Enabled: true}},
		})
		gt := customGemini.Target(customGemini.Models[0])
		if _, _, err := resolveExternalConnectionEnv(t.Context(), a.Service.Connections, "pi", engine.Request{
			Model:         gt.ModelID,
			Provider:      gt.ProviderID,
			AccountSource: gt.AccountSource,
			BillingRoute:  gt.BillingRoute,
		}); err == nil || !strings.Contains(err.Error(), "custom Gemini endpoint") {
			t.Fatalf("pi + custom Gemini endpoint was not rejected: %v", err)
		}

		headerConn := save(hub.ConnectionUpdate{
			Name:           "Header OpenAI Proxy",
			Protocol:       "openai_responses",
			Endpoint:       "https://proxy.example.com/v1/responses",
			Auth:           "api_key",
			APIKey:         "sk-hdr-secret",
			Headers:        map[string]string{"X-Tenant": "tenant-1"},
			ReplaceHeaders: true,
			Enabled:        true,
			Models:         []hub.ConnectionModel{{ID: "gpt-5-hdr", Enabled: true}},
		})
		ht := headerConn.Target(headerConn.Models[0])
		for _, vendor := range []string{"codex", "pi"} {
			if _, _, err := resolveExternalConnectionEnv(t.Context(), a.Service.Connections, vendor, engine.Request{
				Model:         ht.ModelID,
				Provider:      ht.ProviderID,
				AccountSource: ht.AccountSource,
				BillingRoute:  ht.BillingRoute,
			}); err == nil || !strings.Contains(err.Error(), "custom connection headers") {
				t.Fatalf("%s + custom headers was not rejected: %v", vendor, err)
			}
		}

		extraBodyConn := save(hub.ConnectionUpdate{
			Name:     "OpenRouter ZDR Proxy",
			Protocol: "openai_chat",
			Endpoint: "https://openrouter.ai/api/v1/chat/completions",
			Auth:     "api_key",
			APIKey:   "sk-or-zdr",
			Enabled:  true,
			ProviderOptions: hub.ProviderOptions{
				OpenRouter: &hub.OpenRouterOptions{ZeroDataRetention: true},
			},
			Models: []hub.ConnectionModel{{ID: "openai/gpt-5", Enabled: true}},
		})
		et := extraBodyConn.Target(extraBodyConn.Models[0])
		if _, _, err := resolveExternalConnectionEnv(t.Context(), a.Service.Connections, "pi", engine.Request{
			Model:         et.ModelID,
			Provider:      et.ProviderID,
			AccountSource: et.AccountSource,
			BillingRoute:  et.BillingRoute,
		}); err == nil || !strings.Contains(err.Error(), "custom provider routing options") {
			t.Fatalf("pi + OpenRouter ExtraBody was not rejected: %v", err)
		}

		// Verify official Gemini endpoint guard rejects non-official hosts, non-HTTPS, custom ports, and queries.
		for _, badEP := range []string{
			"http://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:generateContent",
			"https://generativelanguage.googleapis.com:8443/v1beta/models/gemini-2.5-pro:generateContent",
			"https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:generateContent?key=abc",
			"https://evil.example.com/v1beta/models/gemini-2.5-pro:generateContent",
		} {
			if isOfficialGeminiEndpoint(badEP) {
				t.Fatalf("isOfficialGeminiEndpoint(%q) = true, want false", badEP)
			}
		}
		for _, goodEP := range []string{
			"https://generativelanguage.googleapis.com/v1beta",
			"https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:generateContent",
			"https://generativelanguage.googleapis.com/v1/models/gemini-2.5-pro:generateContent",
		} {
			if !isOfficialGeminiEndpoint(goodEP) {
				t.Fatalf("isOfficialGeminiEndpoint(%q) = false, want true", goodEP)
			}
		}
	})
}
