package telemetry

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type auditModel struct{ provider, model string }

func (m auditModel) ProviderID() string { return m.provider }
func (m auditModel) ModelID() string    { return m.model }
func (auditModel) Stream(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error {
	return nil
}

func TestPreparedRequestProfileCountsFieldsWithoutCopyingBodies(t *testing.T) {
	const secret = "private-内容"
	argument := json.RawMessage(`{"x":"private-内容"}`)
	req := abi.ModelRequest{Messages: []wire.Message{
		wire.TextMessage(wire.RoleSystem, secret), wire.TextMessage(wire.RoleUser, secret),
		{Role: wire.RoleAssistant, Content: []wire.ContentBlock{
			{Kind: wire.ContentText, Text: secret},
			{Kind: wire.ContentReasoning, Reasoning: &wire.Reasoning{Text: secret, Signature: secret}},
			{Kind: wire.ContentToolCall, ToolCall: &wire.ToolCall{Name: "write", Arguments: argument}},
		}},
		{Role: wire.RoleTool, Content: []wire.ContentBlock{{Kind: wire.ContentToolResult, ToolResult: &wire.ToolResult{Content: []wire.ContentBlock{
			{Kind: wire.ContentText, Text: secret}, {Kind: wire.ContentReference, Reference: &wire.Reference{URI: secret, Bytes: 9999}},
		}}}}},
	}}
	for _, name := range []string{"read", "write", "unsafe\nname", strings.Repeat("a", 97)} {
		req.Tools = append(req.Tools, wire.ToolDefinition{Name: name, Description: secret, Parameters: argument})
	}
	var expected int
	for _, tool := range req.Tools {
		data, _ := json.Marshal(tool)
		expected += len(data)
	}
	record, err := modelStartAudit("run", "req", secret, auditModel{}, req)
	if err != nil || strings.Contains(string(record.Payload), "private-") || strings.Contains(string(record.Payload), "unsafe") {
		t.Fatal("request body or unusual name reached telemetry", err)
	}
	var audit struct {
		Profile RequestProfile `json:"request_profile"`
	}
	if err := json.Unmarshal(record.Payload, &audit); err != nil {
		t.Fatal(err)
	}
	p := audit.Profile
	if !slices.Equal(p.Names, []string{"read", "write"}) || p.SchemaBytes != expected || p.UserBytes != len(secret) || p.SystemBytes != len(secret) || p.AssistantBytes != len(secret) || p.ReasoningBytes != len(secret) || p.ArgumentBytes != len(argument) || p.ResultBytes != len(secret) || p.References != 1 {
		t.Fatalf("incorrect byte accounting: %+v", p)
	}
	for range 100 {
		p.definition("extra", 1)
	}
	if len(p.Names) != 64 || p.SchemaBytes != expected+100 {
		t.Fatalf("audit list not bounded %+v", p)
	}
}
func TestCacheAuditFingerprintScopeAndActualIdentity(t *testing.T) {
	request := abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleSystem, "stable + volatile one"), wire.TextMessage(wire.RoleUser, "private history")}, Tools: []wire.ToolDefinition{{Name: "tool", Description: "fixture schema", Parameters: json.RawMessage(`{"type":"object"}`)}}}
	read := func(stable string, m abi.LanguageModel, q abi.ModelRequest) map[string]any {
		var out map[string]any
		record, err := modelStartAudit("run", "request", stable, m, q)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(record.Payload, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	base := read("stable", auditModel{"provider", "model"}, request)
	if base["model_identity_known"] != true {
		t.Fatal("actual complete identity not marked known")
	}
	for _, m := range []auditModel{{}, {provider: "provider"}, {model: "model"}} {
		if read("stable", m, request)["model_identity_known"] != false {
			t.Fatal("empty identity falsely reported as known")
		}
	}
	request.Messages[0] = wire.TextMessage(wire.RoleSystem, "stable + volatile two")
	request.Messages[1] = wire.TextMessage(wire.RoleUser, "different history")
	next := read("stable", auditModel{"provider", "model"}, request)
	if base["cache_base_fingerprint"] != next["cache_base_fingerprint"] || base["prepared_system_fingerprint"] == next["prepared_system_fingerprint"] {
		t.Fatal("dynamic system/history mixed into stable cache base")
	}
	for _, changed := range []map[string]any{read("changed stable", auditModel{"provider", "model"}, request), read("stable", auditModel{"other provider", "model"}, request), read("stable", auditModel{"provider", "other model"}, request), read("stable", auditModel{"provider", "model"}, abi.ModelRequest{Messages: request.Messages})} {
		if changed["cache_base_fingerprint"] == base["cache_base_fingerprint"] {
			t.Fatal("stable/model/effective tool change did not alter fingerprint")
		}
	}
}
func TestFingerprintRejectsMalformedPostMiddlewareData(t *testing.T) {
	for _, request := range []abi.ModelRequest{
		{Tools: []wire.ToolDefinition{{Name: "invalid", Parameters: json.RawMessage(`{"type":`)}}},
		{Messages: []wire.Message{{Role: wire.RoleSystem, Content: []wire.ContentBlock{{Kind: wire.ContentToolCall, ToolCall: &wire.ToolCall{ID: "bad", Name: "invalid", Arguments: json.RawMessage(`{"private malformed data":`)}}}}}},
	} {
		if record, err := modelStartAudit("run", "request", "stable", auditModel{}, request); err == nil || len(record.Payload) != 0 {
			t.Fatal("malformed request fingerprinted as an empty/valid value", err)
		}
	}
}
func TestCacheAuditDistinguishesAbsentAndExplicitZero(t *testing.T) {
	zero, read, write := uint64(0), uint64(3), uint64(4)
	for _, tc := range []struct {
		usage *wire.Usage
		want  string
	}{{nil, "unreported"}, {&wire.Usage{}, "unreported"}, {&wire.Usage{CachedInputTokens: &zero}, "miss"}, {&wire.Usage{CacheWriteInputTokens: &zero}, "miss"}, {&wire.Usage{CachedInputTokens: &read}, "hit"}, {&wire.Usage{CacheWriteInputTokens: &write}, "write"}, {&wire.Usage{CachedInputTokens: &read, CacheWriteInputTokens: &write}, "hit_and_write"}} {
		if got := cacheOutcome(tc.usage); got != tc.want {
			t.Fatal(got, tc.want)
		}
	}
}
