// INPUT: encoding/json, strings, testing and the shared redaction policy
// OUTPUT: Field-level Redactor parity with RedactRecord and marker/key/literal cases
// POS: [platform / durable storage] Keeps event-field redaction identical to durable record redaction
package redaction

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestRedactorMatchesRecordRedaction(t *testing.T) {
	values := []string{
		`curl -H "Authorization: Bearer fake-token-123" https://example.test`,
		`{"matches":[{"path":".env","text":"API_KEY=fake-key-456"},{"path":"a.go","text":"ordinary"}]}`,
		"plain ordinary text",
		`{"api_key":"fake-key-789","name":"kept"}`,
	}
	r, err := NewRedactor()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range values {
		record := abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "r", CallID: "c", Status: abi.OutcomeSucceeded, Result: wire.ToolResult{CallID: "c", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: value}}}}}
		if err := RedactRecord(&record); err != nil {
			t.Fatal(err)
		}
		if got, want := r.Text(value), record.ToolOutcome.Result.Content[0].Text; got != want {
			t.Fatalf("field redaction %q differs from record redaction %q", got, want)
		}
	}
	if strings.Contains(r.Text(values[0]), "fake-token-123") || strings.Contains(r.Text(values[1]), "fake-key-456") || !strings.Contains(r.Text(values[1]), "ordinary") {
		t.Fatal("marker redaction lost or over-redacted", r.Text(values[0]), r.Text(values[1]))
	}
	arguments := json.RawMessage(`{"command":"echo ok","password":"fake-pass"}`)
	clean, err := r.JSON(arguments)
	if err != nil || strings.Contains(string(clean), "fake-pass") || !strings.Contains(string(clean), "echo ok") {
		t.Fatal("JSON key redaction", string(clean), err)
	}
	configured, err := NewRedactor("1", "fake-env-secret")
	if err != nil {
		t.Fatal(err)
	}
	if got := configured.Text("exit 1 with fake-env-secret"); strings.Contains(got, "fake-env-secret") || strings.Contains(got, "1") {
		t.Fatal("configured literals not replaced", got)
	}
	if got := configured.Text("1"); !strings.Contains(got, "[REDACTED]") {
		t.Fatal("numeric configured literal not replaced", got)
	}
	var none *Redactor
	if none.Text("Authorization: Bearer fake-token") != "[REDACTED]" {
		t.Fatal("nil redactor skipped the record markers")
	}
}

func TestSecretKeyExtendedKeysAndExtraStreamFrameMetadata(t *testing.T) {
	for _, key := range []string{"secret_key", "private_key", "auth_token", "id_token", "bot_token", "my.secret-key", "github_auth_token"} {
		payload := json.RawMessage(`{"` + key + `":"sensitive-val","safe":"ok","valid_token":"kept"}`)
		clean, err := RedactJSON(payload)
		if err != nil {
			t.Fatal(key, err)
		}
		if strings.Contains(string(clean), "sensitive-val") || !strings.Contains(string(clean), `"valid_token":"kept"`) {
			t.Fatalf("key %q redaction failed: %s", key, clean)
		}
		frame := json.RawMessage(`{"text":"` + key + `=plain-secret"}`)
		frameClean, err := RedactStreamFrame(frame)
		if err != nil || strings.Contains(string(frameClean), "plain-secret") {
			t.Fatalf("plaintext marker %q= leaked: %s %v", key, frameClean, err)
		}
	}

	// Configured literals in extra frame metadata fields are redacted without
	// corrupting complete:true or double-redacting [REDACTED] in text.
	raw := json.RawMessage(`{"text":"REDACTED literal-secret","complete":true,"extra":"my-literal-secret"}`)
	clean, err := RedactStreamFrame(raw, "literal-secret", "my-literal-secret", "REDACTED", "true")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Text       string `json:"text"`
		Complete   bool   `json:"complete"`
		Extra      string `json:"extra"`
		Processing string `json:"processing"`
	}
	if err := json.Unmarshal(clean, &out); err != nil {
		t.Fatal(err)
	}
	if out.Text != "[REDACTED] [REDACTED]" || !out.Complete || out.Extra != "[REDACTED]" || strings.Contains(out.Text, "[[REDACTED]]") {
		t.Fatalf("stream frame redaction mismatch: %+v (%s)", out, clean)
	}
}

func TestRedactRecordMatchesJSONRoundTripAcrossRecordKinds(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	records := []abi.SessionRecord{
		{
			Sequence: 1, ID: "s:1", Time: now, Namespace: "alva.kernel", Type: "conversation", SchemaVersion: 1,
			Kind: abi.RecordConversation,
			Message: &wire.Message{
				ID: "m1", Role: wire.RoleAssistant,
				Content: []wire.ContentBlock{
					{Kind: wire.ContentText, Text: "Authorization: Bearer secret-1"},
					{Kind: wire.ContentToolCall, ToolCall: &wire.ToolCall{
						ID: "c1", Name: "http", Arguments: json.RawMessage(`{"api_key":"secret-2","count":18446744073709551615}`),
						ProviderState: []wire.ProviderState{{Provider: "p", Data: json.RawMessage(`{"private_key":"secret-3","ok":true}`)}},
					}},
					{Kind: wire.ContentToolResult, ToolResult: &wire.ToolResult{
						CallID: "c1", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: `{"bot_token":"secret-4","safe":"keep"}`}},
					}},
					{Kind: wire.ContentReasoning, Reasoning: &wire.Reasoning{Text: "password=secret-5", Signature: "sig"}},
					{Kind: wire.ContentRefusal, Refusal: &wire.Refusal{Text: "refused api_key=secret-6"}},
					{Kind: wire.ContentImage, Image: &wire.Image{Payload: wire.MediaPayload{
						MediaType: "image/png", Data: []byte{1, 2, 3},
						Provenance: &wire.MediaProvenance{
							Original:    wire.Reference{URI: "alva-artifact://0123456789abcdef0123456789abcdef"},
							Description: "resized",
							Operations:  []wire.MediaOperation{{Kind: "scale", Description: "d", Parameters: json.RawMessage(`{"auth_token":"secret-7","w":10}`)}},
						},
					}}},
				},
			},
		},
		{
			Sequence: 2, ID: "s:2", Time: now, Namespace: "alva.kernel", Type: "tool_intent", SchemaVersion: 1,
			Kind: abi.RecordToolIntent,
			ToolIntent: &abi.ToolIntent{
				RunID:        "r1",
				Call:         wire.ToolCall{ID: "c2", Name: "run", Arguments: json.RawMessage(`{"id_token":"secret-8"}`)},
				DeclaredCall: &wire.ToolCall{ID: "c2", Name: "run", Arguments: json.RawMessage(`{"secret_key":"secret-9"}`)},
				Effect:       abi.Effect{Kind: abi.EffectExecute, Description: "api_key=secret-10", Resources: []abi.ResourceClaim{{Resource: "https://example.com/?api_key=secret-13", Access: abi.AccessRead}}},
				Scheduling:   abi.Scheduling{Resources: []abi.ResourceClaim{{Resource: "https://example.com/?access_token=secret-14", Access: abi.AccessRead}}},
			},
		},
		{
			Sequence: 3, ID: "s:3", Time: now, Namespace: "alva.kernel", Type: "tool_outcome", SchemaVersion: 1,
			Kind: abi.RecordToolOutcome,
			ToolOutcome: &abi.ToolOutcome{
				RunID: "r1", CallID: "c2", Status: abi.OutcomeFailed, Error: "Authorization: Bearer secret-11",
				Result: wire.ToolResult{CallID: "c2", IsError: true, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "ok"}}},
			},
		},
		{
			Sequence: 4, ID: "s:4", Time: now, Namespace: "ext", Type: "custom", SchemaVersion: 1,
			Kind: abi.RecordExtension, Payload: json.RawMessage(`{"client_secret":"secret-12","n":42}`),
		},
	}
	for i, rec := range records {
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(i, err)
		}
		wantJSON, err := RedactJSON(raw)
		if err != nil {
			t.Fatal(i, err)
		}
		var wantRec abi.SessionRecord
		if err := json.Unmarshal(wantJSON, &wantRec); err != nil {
			t.Fatal(i, err)
		}
		wantCanonical, _ := json.Marshal(wantRec)

		gotRec := rec
		if err := RedactRecord(&gotRec); err != nil {
			t.Fatal(i, err)
		}
		gotCanonical, _ := json.Marshal(gotRec)
		if !bytes.Equal(gotCanonical, wantCanonical) {
			t.Fatalf("record %d mismatch:\n got: %s\nwant: %s", i, gotCanonical, wantCanonical)
		}
	}
}
