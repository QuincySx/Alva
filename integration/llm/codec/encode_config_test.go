package codec

import (
	"encoding/json"
	"testing"

	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestChatOutputLimitWithoutPerRequestOverride(t *testing.T) {
	for _, tc := range []struct{ configured, want int }{{0, 16384}, {2048, 2048}} {
		raw, err := encodeChatFixture(Request{Model: "chat", MaxOutputTokens: tc.configured}, Request{})
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.MaxTokens != tc.want {
			t.Errorf("configured %d: sent max_tokens=%d, want %d", tc.configured, payload.MaxTokens, tc.want)
		}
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
