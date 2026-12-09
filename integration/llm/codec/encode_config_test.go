package codec

import (
	"encoding/json"
	"testing"

	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestChatOutputLimitWithoutPerRequestOverride(t *testing.T) {
	raw, err := encodeChatFixture(Request{Model: "chat", MaxOutputTokens: 0}, Request{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["max_tokens"]; ok {
		t.Fatalf("unset chat output limit should omit max_tokens, got %s", raw)
	}
	if _, ok := fields["max_completion_tokens"]; ok {
		t.Fatalf("unset chat output limit should omit max_completion_tokens, got %s", raw)
	}

	raw, err = encodeChatFixture(Request{Model: "chat", MaxOutputTokens: 2048}, Request{})
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		MaxTokens int `json:"max_tokens"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.MaxTokens != 2048 {
		t.Errorf("configured 2048: sent max_tokens=%d, want 2048", payload.MaxTokens)
	}

	anthropicBody, err := encodeNativeFixture(Anthropic, Request{Model: "claude-sonnet-4-5", MaxOutputTokens: 0}, Request{})
	if err != nil {
		t.Fatal(err)
	}
	if anthropicBody["max_tokens"] != 16384 {
		t.Fatalf("anthropic unset output limit should default to 16384, got %#v", anthropicBody["max_tokens"])
	}

	responsesBody, err := encodeNativeFixture(OpenAIResponses, Request{Model: "gpt-5.6", MaxOutputTokens: 0}, Request{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := responsesBody["max_output_tokens"]; ok {
		t.Fatalf("responses unset output limit should omit max_output_tokens, got %#v", responsesBody["max_output_tokens"])
	}

	geminiBody, err := encodeNativeFixture(Gemini, Request{Model: "gemini-2.5-flash", MaxOutputTokens: 0}, Request{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := geminiBody["generationConfig"]; ok {
		t.Fatalf("gemini unset output limit and sampling should omit generationConfig, got %#v", geminiBody["generationConfig"])
	}
}

func TestRequestConfigurationOverridesDefaultsAndFiltersTools(t *testing.T) {
	maxTokens, temperature, topP := uint32(4096), 0.5, 0.75
	effort := wire.ReasoningHigh
	for _, kind := range []Protocol{OpenAIChat, OpenAIResponses, Anthropic, Gemini} {
		t.Run(string(kind), func(t *testing.T) {
			model := "gpt-5.6"
			if kind == Anthropic {
				model = "claude-sonnet-4-5"
			}
			if kind == Gemini {
				model = "gemini-2.5-flash"
			}
			config := Request{Model: model, MaxOutputTokens: 100}
			request := Request{Config: wire.ModelConfig{MaxTokens: &maxTokens, Temperature: &temperature, TopP: &topP, ReasoningEffort: &effort, AllowedTools: []string{}}, Tools: []wire.ToolDefinition{{Name: "hidden", Parameters: json.RawMessage(`{"type":"object"}`)}}}
			var body map[string]any
			if kind == OpenAIChat {
				data, err := encodeChatFixture(config, request)
				if err != nil {
					t.Fatal(err)
				}
				_ = json.Unmarshal(data, &body)
			} else {
				var err error
				body, err = encodeNativeFixture(kind, config, request)
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, ok := body["tools"]; ok {
				t.Fatal("empty allowlist emitted tool schemas")
			}
			encoded, _ := json.Marshal(body)
			var values map[string]json.RawMessage
			_ = json.Unmarshal(encoded, &values)
			key := "max_tokens"
			if kind == OpenAIChat {
				key = "max_completion_tokens"
			}
			if kind == OpenAIResponses {
				key = "max_output_tokens"
			}
			if kind == Gemini {
				var generation map[string]json.RawMessage
				_ = json.Unmarshal(values["generationConfig"], &generation)
				values = generation
				key = "maxOutputTokens"
			}
			if string(values[key]) != "4096" || string(values["temperature"]) != "0.5" {
				t.Fatalf("request config ignored: %s", encoded)
			}
			body = map[string]any{"model": "original", "thinking": map[string]any{"type": "enabled", "budget_tokens": 2000}}
			if err := applyModelConfig(kind, config, wire.ModelConfig{ExtraBody: json.RawMessage(`{"thinking":{"type":"disabled"},"custom":{"enabled":true}}`)}, body); err != nil {
				t.Fatal(err)
			}
			encoded, _ = json.Marshal(body["thinking"])
			if string(encoded) != `{"type":"disabled"}` {
				t.Fatalf("extra_body was deep merged: %s", encoded)
			}
		})
	}
}
func TestUnsupportedResponsesStopSequencesAreNotIgnored(t *testing.T) {
	if _, err := encodeNativeFixture(OpenAIResponses, Request{Model: "fixture"}, Request{Config: wire.ModelConfig{StopSequences: []string{"stop"}}}); err == nil {
		t.Fatal("unsupported stop silently ignored")
	}
}

func TestUnsupportedSamplingAndReasoningAreRejectedExplicitly(t *testing.T) {
	temp, topP := 0.5, 0.8
	high, none := wire.ReasoningHigh, wire.ReasoningNone
	smallTokens := uint32(1024)
	cases := []struct {
		name   string
		kind   Protocol
		model  string
		config wire.ModelConfig
	}{
		{"anthropic_opus47_temperature", Anthropic, "claude-opus-4-7", wire.ModelConfig{Temperature: &temp}},
		{"anthropic_sonnet50_topp", Anthropic, "claude-sonnet-5-0", wire.ModelConfig{TopP: &topP}},
		{"anthropic_fable_temperature", Anthropic, "claude-fable-5-1", wire.ModelConfig{Temperature: &temp}},
		{"anthropic_fable_reasoning_none", Anthropic, "claude-fable-5-1", wire.ModelConfig{ReasoningEffort: &none}},
		{"anthropic_legacy_budget_too_small", Anthropic, "claude-sonnet-4-5", wire.ModelConfig{MaxTokens: &smallTokens, ReasoningEffort: &high}},
		{"openai_chat_gpt4o_reasoning", OpenAIChat, "gpt-4o", wire.ModelConfig{ReasoningEffort: &high}},
		{"openai_responses_o1mini_reasoning", OpenAIResponses, "o1-mini", wire.ModelConfig{ReasoningEffort: &high}},
		{"openai_chat_o3_reasoning_none", OpenAIChat, "o3", wire.ModelConfig{ReasoningEffort: &none}},
		{"gemini_20_reasoning", Gemini, "gemini-2.0-flash", wire.ModelConfig{ReasoningEffort: &high}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			if tc.kind == OpenAIChat {
				_, err = encodeChatFixture(Request{Model: tc.model, MaxOutputTokens: 1024}, Request{Config: tc.config})
			} else {
				_, err = encodeNativeFixture(tc.kind, Request{Model: tc.model, MaxOutputTokens: 1024}, Request{Config: tc.config})
			}
			if err == nil {
				t.Fatalf("unsupported parameter silently discarded for %s/%s", tc.kind, tc.model)
			}
		})
	}
}

func TestPromptCacheKeyAndAnthropicCacheControl(t *testing.T) {
	chatRaw, err := encodeChat(Request{
		Model:    "deepseek-v4.1-flash",
		Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "hi")},
		CacheKey: "sess-123",
		Stream:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var chatBody map[string]any
	if err := json.Unmarshal(chatRaw, &chatBody); err != nil {
		t.Fatal(err)
	}
	if chatBody["prompt_cache_key"] != "sess-123" {
		t.Fatalf("chat missing prompt_cache_key: %s", chatRaw)
	}

	respBody, err := encodeNative(OpenAIResponses, Request{
		Model:    "gpt-5.6",
		Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "hi")},
		CacheKey: "sess-123",
		Stream:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if respBody["prompt_cache_key"] != "sess-123" {
		t.Fatalf("responses missing prompt_cache_key: %#v", respBody["prompt_cache_key"])
	}

	anthBody, err := encodeNative(Anthropic, Request{
		Model: "claude-sonnet-4-5",
		Messages: []wire.Message{
			wire.TextMessage(wire.RoleSystem, "system prompt"),
			wire.TextMessage(wire.RoleUser, "hello"),
		},
		Tools:  []wire.ToolDefinition{{Name: "read_file", Description: "read", Parameters: json.RawMessage(`{"type":"object"}`)}},
		Stream: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(anthBody)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		System []struct {
			CacheControl map[string]string `json:"cache_control"`
		} `json:"system"`
		Tools []struct {
			CacheControl map[string]string `json:"cache_control"`
		} `json:"tools"`
		Messages []struct {
			Content []struct {
				CacheControl map[string]string `json:"cache_control"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(encoded, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.System) != 1 || parsed.System[0].CacheControl["type"] != "ephemeral" {
		t.Fatalf("anthropic system missing cache_control: %s", encoded)
	}
	if len(parsed.Tools) != 1 || parsed.Tools[0].CacheControl["type"] != "ephemeral" {
		t.Fatalf("anthropic tools missing cache_control: %s", encoded)
	}
	if len(parsed.Messages) != 1 || len(parsed.Messages[0].Content) != 1 || parsed.Messages[0].Content[0].CacheControl["type"] != "ephemeral" {
		t.Fatalf("anthropic tail message missing cache_control: %s", encoded)
	}
}
