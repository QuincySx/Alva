package hub

import "testing"

func TestDefaultCatalogURLStaysOnTheEndpointOrigin(t *testing.T) {
	for endpoint, want := range map[string]string{
		"https://api.openai.com/v1/responses":                                             "https://api.openai.com/v1/models",
		"https://api.deepseek.com/chat/completions":                                       "https://api.deepseek.com/models",
		"https://api.deepseek.com/v1/chat/completions":                                    "https://api.deepseek.com/v1/models",
		"http://127.0.0.1:11434/v1/completions":                                           "http://127.0.0.1:11434/v1/models",
		"https://api.anthropic.com/v1/messages":                                           "https://api.anthropic.com/v1/models",
		"https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent": "https://generativelanguage.googleapis.com/v1beta/models",
		"https://gateway.example/openai/v1/chat/completions":                              "https://gateway.example/openai/v1/models",
		"https://openrouter.ai/api/v1":                                                    "https://openrouter.ai/api/v1/models",
		"https://ai-gateway.vercel.sh/v1":                                                 "https://ai-gateway.vercel.sh/v1/models",
		"https://opencode.ai/inference/go/v1":                                             "https://opencode.ai/inference/go/v1/models",
		"https://generativelanguage.googleapis.com/v1beta":                                "https://generativelanguage.googleapis.com/v1beta/models",
		"https://api.example/v1/generate":                                                 "",
		"https://api.example/v1/chat/completions?key=1":                                   "",
		"https://user:secret@api.example/v1/chat/completions":                             "",
		"ftp://api.example/v1/chat/completions":                                           "",
		"":                                                                                "",
	} {
		if got := DefaultCatalogURL(endpoint); got != want {
			t.Errorf("DefaultCatalogURL(%q) = %q, want %q", endpoint, got, want)
		}
	}
	// Every derived catalog must satisfy the same-origin rule it exists for.
	connection := ModelConnection{ID: "c", Revision: 1, Name: "c", Protocol: "openai_chat", Auth: "none", Endpoint: "https://api.deepseek.com/chat/completions"}
	connection.CatalogURL = DefaultCatalogURL(connection.Endpoint)
	if err := connection.Validate(); err != nil {
		t.Fatal("derived catalog rejected by the connection policy", err)
	}
}

func TestModelConnectionBaseURLAndPerModelProtocolOverrides(t *testing.T) {
	// 1. Multi-protocol Base URL (OpenRouter / Vercel / OpenCode Go).
	conn := ModelConnection{
		ID:       "conn-or",
		Revision: 1,
		Name:     "OpenRouter",
		Protocol: "openai_chat",
		Endpoint: "https://openrouter.ai/api/v1",
		Auth:     "none",
		Enabled:  true,
		Models: []ConnectionModel{
			{ID: "openai/gpt-5", Enabled: true},
			{ID: "anthropic/claude-sonnet-4", Enabled: true, Protocol: "anthropic"},
			{ID: "openai/o3-pro", Enabled: true, Protocol: "openai_responses"},
			{ID: "custom/routed", Enabled: true, Protocol: "anthropic", Endpoint: "https://opencode.ai/inference/go/v1/messages"},
		},
	}
	if err := conn.Validate(); err != nil {
		t.Fatalf("valid multi-protocol Base URL connection rejected: %v", err)
	}
	wantRoutes := []struct {
		model    ConnectionModel
		protocol string
		endpoint string
	}{
		{conn.Models[0], "openai_chat", "https://openrouter.ai/api/v1/chat/completions"},
		{conn.Models[1], "anthropic", "https://openrouter.ai/api/v1/messages"},
		{conn.Models[2], "openai_responses", "https://openrouter.ai/api/v1/responses"},
		{conn.Models[3], "anthropic", "https://opencode.ai/inference/go/v1/messages"},
	}
	for _, want := range wantRoutes {
		gotProto, gotEP := conn.ResolveModelEndpoint(want.model)
		if gotProto != want.protocol || gotEP != want.endpoint {
			t.Errorf("ResolveModelEndpoint(%q) = (%q, %q), want (%q, %q)", want.model.ID, gotProto, gotEP, want.protocol, want.endpoint)
		}
		target := conn.Target(want.model)
		if target.ProviderID != want.protocol || target.BillingRoute != want.endpoint {
			t.Errorf("Target(%q) = (%q, %q), want (%q, %q)", want.model.ID, target.ProviderID, target.BillingRoute, want.protocol, want.endpoint)
		}
	}

	// 2. Legacy full endpoint stays verbatim for inherited models and still derives cleanly for overrides.
	legacy := ModelConnection{
		ID:       "conn-legacy",
		Revision: 1,
		Name:     "Legacy",
		Protocol: "openai_chat",
		Endpoint: "https://openrouter.ai/api/v1/chat/completions",
		Auth:     "none",
		Enabled:  true,
		Models: []ConnectionModel{
			{ID: "default-chat", Enabled: true},
			{ID: "claude-override", Enabled: true, Protocol: "anthropic"},
		},
	}
	if proto, ep := legacy.ResolveModelEndpoint(legacy.Models[0]); proto != "openai_chat" || ep != "https://openrouter.ai/api/v1/chat/completions" {
		t.Fatalf("legacy inherited route changed: (%q, %q)", proto, ep)
	}
	if proto, ep := legacy.ResolveModelEndpoint(legacy.Models[1]); proto != "anthropic" || ep != "https://openrouter.ai/api/v1/messages" {
		t.Fatalf("legacy override route = (%q, %q), want anthropic /messages", proto, ep)
	}

	// 3. Custom non-standard path stays verbatim for inherited models.
	custom := ModelConnection{
		ID: "conn-custom", Revision: 1, Name: "Custom", Protocol: "openai_chat",
		Endpoint: "http://127.0.0.1:33421/chat", Auth: "none",
		Models: []ConnectionModel{{ID: "m1", Enabled: true}},
	}
	if _, ep := custom.ResolveModelEndpoint(custom.Models[0]); ep != "http://127.0.0.1:33421/chat" {
		t.Fatalf("custom endpoint mutated: %q", ep)
	}

	// 4. Gemini Base URL derives /models/{model}:generateContent.
	gemini := ModelConnection{
		ID: "conn-gemini", Revision: 1, Name: "Gemini", Protocol: "gemini",
		Endpoint: "https://generativelanguage.googleapis.com/v1beta", Auth: "none",
		Models: []ConnectionModel{{ID: "gemini-2.5-pro", Enabled: true}},
	}
	if proto, ep := gemini.ResolveModelEndpoint(gemini.Models[0]); proto != "gemini" || ep != "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-pro:generateContent" {
		t.Fatalf("gemini base URL derivation = (%q, %q)", proto, ep)
	}

	// 5. Invalid per-model protocol / endpoint rejected.
	badProto := conn.Clone()
	badProto.Models = []ConnectionModel{{ID: "m", Protocol: "bogus"}}
	if err := badProto.Validate(); err == nil {
		t.Fatal("expected unsupported per-model protocol to fail validation")
	}
	badPlaceholder := conn.Clone()
	badPlaceholder.Models = []ConnectionModel{{ID: "m", Protocol: "openai_chat", Endpoint: "https://api.example/v1/models/{model}"}}
	if err := badPlaceholder.Validate(); err == nil {
		t.Fatal("expected {model} placeholder on non-gemini model endpoint to fail validation")
	}
}
