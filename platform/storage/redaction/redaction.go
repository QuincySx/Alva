// INPUT: bytes, encoding/base64/json, errors, io, sort, strings, unicode/utf8, kernel/abi, llm/wire.
// OUTPUT: RedactRecord, RedactJSON, field-level Redactor (Text/JSON), RedactStreamFrame and explicit EnvironmentSecrets snapshots.
// POS: [platform / durable storage] Shared memory/durable journal policy removes known credential fields without truncating ordinary payloads.
package redaction

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

var keyNormalizer = strings.NewReplacer("-", "_", ".", "_")

// This policy is intentionally explicit, not a claim to discover arbitrary
// secrets in prose or encrypt raw user-owned uploaded bytes.
func RedactJSON(data json.RawMessage, configuredValues ...string) (json.RawMessage, error) {
	known, err := prepareSecrets(configuredValues)
	if err != nil {
		return nil, err
	}
	return redactJSONPrepared(data, known)
}
func redactJSONPrepared(data json.RawMessage, known []string) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("redaction requires exactly one JSON value")
	}
	value, _ = redactValueChanged(value, "", known...)
	return json.Marshal(value)
}

func RedactRecord(record *abi.SessionRecord) error {
	if record == nil {
		return nil
	}
	var err error
	record.ID = redactText(record.ID, nil)
	record.Namespace = redactText(record.Namespace, nil)
	record.Type = redactText(record.Type, nil)
	if record.Parent != nil {
		record.Parent.SessionID = redactText(record.Parent.SessionID, nil)
		record.Parent.RecordID = redactText(record.Parent.RecordID, nil)
	}
	if len(record.Payload) > 0 {
		if record.Payload, err = redactJSONPrepared(record.Payload, nil); err != nil {
			return err
		}
	}
	if record.Message != nil {
		if err = redactMessage(record.Message); err != nil {
			return err
		}
	}
	if record.ModelIntent != nil {
		record.ModelIntent.RequestID = redactText(record.ModelIntent.RequestID, nil)
	}
	if record.ModelOutcome != nil {
		record.ModelOutcome.RequestID = redactText(record.ModelOutcome.RequestID, nil)
		record.ModelOutcome.Error = redactText(record.ModelOutcome.Error, nil)
	}
	if record.ToolIntent != nil {
		record.ToolIntent.RunID = redactText(record.ToolIntent.RunID, nil)
		if err = redactToolCall(&record.ToolIntent.Call); err != nil {
			return err
		}
		if record.ToolIntent.DeclaredCall != nil {
			if err = redactToolCall(record.ToolIntent.DeclaredCall); err != nil {
				return err
			}
		}
		record.ToolIntent.Effect.Description = redactText(record.ToolIntent.Effect.Description, nil)
		for i := range record.ToolIntent.Effect.Resources {
			record.ToolIntent.Effect.Resources[i].Resource = redactText(record.ToolIntent.Effect.Resources[i].Resource, nil)
		}
		for i := range record.ToolIntent.Scheduling.Resources {
			record.ToolIntent.Scheduling.Resources[i].Resource = redactText(record.ToolIntent.Scheduling.Resources[i].Resource, nil)
		}
	}
	if record.ToolOutcome != nil {
		record.ToolOutcome.RunID = redactText(record.ToolOutcome.RunID, nil)
		record.ToolOutcome.CallID = redactText(record.ToolOutcome.CallID, nil)
		record.ToolOutcome.Error = redactText(record.ToolOutcome.Error, nil)
		if err = redactToolResult(&record.ToolOutcome.Result); err != nil {
			return err
		}
	}
	return nil
}

func redactMessage(msg *wire.Message) error {
	msg.ID = redactText(msg.ID, nil)
	msg.ResponseID = redactText(msg.ResponseID, nil)
	msg.FinishReason = redactText(msg.FinishReason, nil)
	return redactBlocks(msg.Content)
}

func redactBlocks(blocks []wire.ContentBlock) error {
	for i := range blocks {
		b := &blocks[i]
		b.Text = redactText(b.Text, nil)
		if b.ToolCall != nil {
			if err := redactToolCall(b.ToolCall); err != nil {
				return err
			}
		}
		if b.ToolResult != nil {
			if err := redactToolResult(b.ToolResult); err != nil {
				return err
			}
		}
		if b.Reference != nil {
			redactReference(b.Reference)
		}
		if b.Reasoning != nil {
			b.Reasoning.Text = redactText(b.Reasoning.Text, nil)
			b.Reasoning.Signature = redactText(b.Reasoning.Signature, nil)
			b.Reasoning.RedactedData = redactText(b.Reasoning.RedactedData, nil)
		}
		if b.ProviderState != nil {
			if err := redactProviderState(b.ProviderState); err != nil {
				return err
			}
		}
		if b.Refusal != nil {
			b.Refusal.Text = redactText(b.Refusal.Text, nil)
		}
		if b.Image != nil {
			b.Image.Detail = redactText(b.Image.Detail, nil)
			if err := redactMediaPayload(&b.Image.Payload); err != nil {
				return err
			}
		}
		if b.Audio != nil {
			b.Audio.Transcript = redactText(b.Audio.Transcript, nil)
			if err := redactMediaPayload(&b.Audio.Payload); err != nil {
				return err
			}
		}
		if b.Video != nil {
			if b.Video.Payload != nil {
				if err := redactMediaPayload(b.Video.Payload); err != nil {
					return err
				}
			}
			for j := range b.Video.Frames {
				b.Video.Frames[j].Image.Detail = redactText(b.Video.Frames[j].Image.Detail, nil)
				if err := redactMediaPayload(&b.Video.Frames[j].Image.Payload); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func redactToolCall(call *wire.ToolCall) error {
	call.ID = redactText(call.ID, nil)
	call.Name = redactText(call.Name, nil)
	if len(call.Arguments) > 0 {
		clean, err := redactJSONPrepared(call.Arguments, nil)
		if err != nil {
			return err
		}
		call.Arguments = clean
	}
	for i := range call.ProviderState {
		if err := redactProviderState(&call.ProviderState[i]); err != nil {
			return err
		}
	}
	return nil
}

func redactToolResult(res *wire.ToolResult) error {
	res.CallID = redactText(res.CallID, nil)
	return redactBlocks(res.Content)
}

func redactProviderState(state *wire.ProviderState) error {
	state.Provider = redactText(state.Provider, nil)
	state.ToolCallID = redactText(state.ToolCallID, nil)
	if len(state.Data) > 0 {
		clean, err := redactJSONPrepared(state.Data, nil)
		if err != nil {
			return err
		}
		state.Data = clean
	}
	return nil
}

func redactReference(ref *wire.Reference) {
	ref.URI = redactText(ref.URI, nil)
	ref.MediaType = redactText(ref.MediaType, nil)
	ref.SHA256 = redactText(ref.SHA256, nil)
	ref.Processing = redactText(ref.Processing, nil)
}

func redactMediaPayload(payload *wire.MediaPayload) error {
	payload.MediaType = redactText(payload.MediaType, nil)
	payload.URL = redactText(payload.URL, nil)
	if payload.Provenance != nil {
		redactReference(&payload.Provenance.Original)
		payload.Provenance.Description = redactText(payload.Provenance.Description, nil)
		for i := range payload.Provenance.Operations {
			op := &payload.Provenance.Operations[i]
			op.Kind = redactText(op.Kind, nil)
			op.Description = redactText(op.Description, nil)
			op.InputSHA256 = redactText(op.InputSHA256, nil)
			op.OutputSHA256 = redactText(op.OutputSHA256, nil)
			if len(op.Parameters) > 0 {
				clean, err := redactJSONPrepared(op.Parameters, nil)
				if err != nil {
					return err
				}
				op.Parameters = clean
			}
		}
	}
	return nil
}

// Redactor applies the record policy (credential keys, known plaintext
// markers, configured literals) with one prepared set of configured values,
// so an adapter can redact individual fields the way RedactRecord redacts the
// whole record.
type Redactor struct{ known []string }

// NewRedactor prepares configured literal values. It fails only when they
// exceed the literal-pattern budget; with no values it cannot fail.
func NewRedactor(configuredValues ...string) (*Redactor, error) {
	known, err := prepareSecrets(configuredValues)
	if err != nil {
		return nil, err
	}
	return &Redactor{known: known}, nil
}

// Text redacts one string value exactly as a string field of a record: a
// complete JSON text is redacted structurally, a known credential marker
// replaces the whole value with [REDACTED], configured literals are replaced.
// It never returns an error. A nil Redactor applies no configured literals.
func (r *Redactor) Text(value string) string {
	var known []string
	if r != nil {
		known = r.known
	}
	return redactText(value, known)
}

func redactText(value string, known []string) string {
	if value == "" {
		return ""
	}
	if text, ok := redactValue(value, "", known...).(string); ok {
		return text
	}
	return "[REDACTED]"
}

// JSON redacts one JSON value as RedactJSON does.
func (r *Redactor) JSON(data json.RawMessage) (json.RawMessage, error) {
	var known []string
	if r != nil {
		known = r.known
	}
	return redactJSONPrepared(data, known)
}

// RedactStreamFrame applies only to explicit protocol text/base64 I/O
// envelopes. It never recursively decodes arbitrary artifact/business base64.
// Upstream must frame complete bounded lines (or clearly marked EOF/limit
// partials), not arbitrary Read chunks that split a known credential marker.
func RedactStreamFrame(raw json.RawMessage, configuredValues ...string) (json.RawMessage, error) {
	known, err := prepareSecrets(configuredValues)
	if err != nil {
		return nil, err
	}
	const maxBody = 16 << 20
	if len(raw) > (24<<20)+4096 {
		return nil, errors.New("stream frame exceeds bounded redaction limit")
	}
	var frame map[string]json.RawMessage
	if !utf8.Valid(raw) || json.Unmarshal(raw, &frame) != nil || frame == nil {
		return nil, errors.New("stream frame must be a valid UTF-8 JSON object")
	}
	textValue, textExists := frame["text"]
	base64Value, base64Exists := frame["base64"]
	if textExists == base64Exists {
		return nil, errors.New("stream frame requires exactly one text/base64 body")
	}
	var encoded string
	var body []byte
	encoding := "utf-8"
	if textExists {
		if bytes.Equal(bytes.TrimSpace(textValue), []byte("null")) || json.Unmarshal(textValue, &encoded) != nil {
			return nil, errors.New("stream text must be a string")
		}
		body = []byte(encoded)
	} else {
		encoding = "base64"
		if bytes.Equal(bytes.TrimSpace(base64Value), []byte("null")) || json.Unmarshal(base64Value, &encoded) != nil || len(encoded) > ((maxBody+2)/3)*4+8 {
			return nil, errors.New("stream base64 body is invalid or oversized")
		}
		var err error
		body, err = base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil {
			return nil, errors.New("stream base64 body is malformed")
		}
	}
	if len(body) > maxBody {
		return nil, errors.New("decoded stream body exceeds budget")
	}
	redacted := false
	var prior bool
	if json.Unmarshal(frame["redacted"], &prior) == nil {
		redacted = prior
	}
	processing := "Original captured body bytes preserved; known credential markers checked; no arbitrary-secret detection or media transformation"
	var truncated bool
	var complete bool
	partialConfigured := json.Unmarshal(frame["complete"], &complete) == nil && !complete && len(known) > 0
	if json.Unmarshal(frame["truncated"], &truncated) == nil && truncated || partialConfigured {
		frame["omitted_source_bytes"], _ = json.Marshal(len(body))
		body = []byte("[OMITTED: incomplete/truncated source body cannot be safely credential-redacted]")
		redacted = true
		processing = "Source exceeded its framing limit or ended with an incomplete configured-credential frame; entire captured prefix omitted to avoid retaining a partial configured credential; not complete/original body bytes"
	} else if utf8.Valid(body) && mightBeJSON(body) && json.Valid(body) {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if decoder.Decode(new(any)) != io.EOF {
			return nil, errors.New("redaction requires exactly one JSON value")
		}
		redactedValue, changed := redactValueChanged(value, "", known...)
		if changed {
			clean, err := json.Marshal(redactedValue)
			if err != nil {
				return nil, err
			}
			body = clean
			redacted = true
			processing = "Known credential fields/markers redacted from structured JSON; JSON formatting canonicalized; not original bytes"
		}
	} else if hasKnownStreamMarker(body) {
		body = []byte("[REDACTED]")
		redacted = true
		processing = "Known plaintext credential marker found in raw stream bytes; entire body redacted, including invalid UTF-8/binary; secret bytes not retained"
	} else {
		clean := string(body)
		clean = redactLiterals(clean, known)
		if !bytes.Equal(body, []byte(clean)) {
			body = []byte(clean)
			redacted = true
			processing = "Explicit configured credential values redacted from captured body; not original bytes; no arbitrary-secret detection"
		}
	}
	var value []byte
	if textExists {
		value, _ = json.Marshal(string(body))
		frame["text"] = value
	} else {
		value, _ = json.Marshal(base64.StdEncoding.EncodeToString(body))
		frame["base64"] = value
	}
	frame["encoding"], _ = json.Marshal(encoding)
	frame["redacted"], _ = json.Marshal(redacted)
	frame["processing"], _ = json.Marshal(processing)
	for key, rawVal := range frame {
		switch key {
		case "text", "base64", "encoding", "redacted", "processing", "omitted_source_bytes", "truncated", "complete":
			continue
		}
		if secretKey(key) {
			frame[key] = json.RawMessage(`"[REDACTED]"`)
			continue
		}
		cleanVal, err := redactJSONPrepared(rawVal, known)
		if err != nil {
			return nil, err
		}
		frame[key] = cleanVal
	}
	return json.Marshal(frame)
}

func mightBeJSON(data []byte) bool {
	for _, b := range data {
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		case '{', '[', '"', 't', 'f', 'n', '-':
			return true
		default:
			return b >= '0' && b <= '9'
		}
	}
	return false
}

func containsASCIIFold(haystack []byte, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(haystack) < n {
		return false
	}
	for i := 0; i <= len(haystack)-n; i++ {
		matched := true
		for j := 0; j < n; j++ {
			b := haystack[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func isStreamKeyChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-' || b == '.'
}

// Bytes are ASCII-folded without attempting lossy UTF-8 decoding. Known JSON
// key markers are recognized even in incomplete/invalid-UTF8 JSON fragments,
// with whitespace before ':' and escaped key spelling handled explicitly.
func hasKnownStreamMarker(body []byte) bool {
	if bytes.IndexByte(body, '=') < 0 && bytes.IndexByte(body, ':') < 0 {
		return false
	}
	for _, marker := range []string{
		"authorization: bearer ",
		"authorization=bearer ",
		"apikey=",
		"cookie:",
		"set-cookie:",
	} {
		if containsASCIIFold(body, marker) {
			return true
		}
	}
	for eq := 0; eq < len(body); eq++ {
		if body[eq] != '=' {
			continue
		}
		start := eq
		for start > 0 && isStreamKeyChar(body[start-1]) {
			start--
		}
		if eq-start >= 6 {
			key := string(body[start:eq])
			normalized := keyNormalizer.Replace(strings.ToLower(key))
			if normalized != "authorization" && normalized != "cookie" && normalized != "set_cookie" && secretKeyNormalized(normalized) {
				return true
			}
		}
	}
	for start := 0; start < len(body); start++ {
		if body[start] != '"' {
			continue
		}
		end := start + 1
		for end < len(body) {
			if body[end] == '\\' {
				end += 2
				continue
			}
			if body[end] == '"' {
				break
			}
			end++
		}
		if end >= len(body) {
			break
		}
		after := end + 1
		for after < len(body) && (body[after] == ' ' || body[after] == '\t' || body[after] == '\r' || body[after] == '\n') {
			after++
		}
		if after < len(body) && body[after] == ':' {
			var key string
			if json.Unmarshal(body[start:end+1], &key) == nil && secretKey(key) {
				return true
			}
		}
		start = end
	}
	return false
}
func hasSecretSegment(normalized, token string) bool {
	return normalized == token ||
		strings.HasPrefix(normalized, token+"_") ||
		strings.HasSuffix(normalized, "_"+token) ||
		strings.Contains(normalized, "_"+token+"_")
}
func secretKey(key string) bool {
	if key == "" {
		return false
	}
	return secretKeyNormalized(keyNormalizer.Replace(strings.ToLower(key)))
}

func secretKeyNormalized(normalized string) bool {
	return normalized == "authorization" ||
		normalized == "cookie" ||
		normalized == "set_cookie" ||
		strings.Contains(normalized, "api_key") ||
		normalized == "apikey" ||
		strings.Contains(normalized, "access_token") ||
		strings.Contains(normalized, "refresh_token") ||
		strings.Contains(normalized, "client_secret") ||
		normalized == "password" ||
		strings.HasSuffix(normalized, "_password") ||
		strings.HasSuffix(normalized, "_secret") ||
		hasSecretSegment(normalized, "secret_key") ||
		hasSecretSegment(normalized, "private_key") ||
		hasSecretSegment(normalized, "auth_token") ||
		hasSecretSegment(normalized, "id_token") ||
		hasSecretSegment(normalized, "bot_token")
}
func redactValue(value any, key string, known ...string) any {
	out, _ := redactValueChanged(value, key, known...)
	return out
}
func redactValueChanged(value any, key string, known ...string) (any, bool) {
	if secretKey(key) {
		if text, ok := value.(string); ok && text == "[REDACTED]" {
			return value, false
		}
		return "[REDACTED]", true
	}
	switch typed := value.(type) {
	case map[string]any:
		changed := false
		for key, child := range typed {
			next, childChanged := redactValueChanged(child, key, known...)
			if childChanged {
				typed[key] = next
				changed = true
			}
		}
		return typed, changed
	case []any:
		changed := false
		for index, child := range typed {
			next, childChanged := redactValueChanged(child, "", known...)
			if childChanged {
				typed[index] = next
				changed = true
			}
		}
		return typed, changed
	case string:
		// A journal text field may itself contain a complete JSON body. Keep
		// its ordinary fields and do not re-mask an already sanitized body
		// wholesale merely because a redacted credential key remains present.
		// This unwraps JSON text only, never arbitrary encoded binary/base64.
		data := []byte(typed)
		if mightBeJSON(data) && json.Valid(data) {
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.UseNumber()
			var nested any
			if decoder.Decode(&nested) == nil {
				redactedNested, changed := redactValueChanged(nested, "", known...)
				if changed {
					clean, _ := json.Marshal(redactedNested)
					return string(clean), true
				}
				return typed, false
			}
		}
		if hasKnownStreamMarker(data) {
			if typed == "[REDACTED]" {
				return typed, false
			}
			return "[REDACTED]", true
		}
		if len(known) > 0 {
			clean := redactLiterals(typed, known)
			if clean != typed {
				return clean, true
			}
		}
		return typed, false
	case json.Number:
		text := typed.String()
		for _, secret := range known {
			if strings.Contains(text, secret) {
				return "[REDACTED]", true
			}
		}
	case bool, nil:
		if len(known) > 0 {
			encoded, _ := json.Marshal(typed)
			for _, secret := range known {
				if strings.Contains(string(encoded), secret) {
					return "[REDACTED]", true
				}
			}
		}
	}
	return value, false
}

func redactLiterals(value string, known []string) string {
	if len(known) == 0 {
		return value
	}
	pairs := make([]string, 0, len(known)*2)
	for _, secret := range known {
		pairs = append(pairs, secret, "[REDACTED]")
	}
	// One pass avoids redacting the replacement marker itself when another
	// configured value happens to be a substring of "[REDACTED]".
	return strings.NewReplacer(pairs...).Replace(value)
}

// EnvironmentSecrets accepts only explicitly configured values, never ambient
// os.Environ. Known credential keys include short values; other >=6-byte
// overrides are treated as private too. Output is a new immutable snapshot.
func EnvironmentSecrets(environment map[string]string) []string {
	values := []string{}
	for key, value := range environment {
		if value != "" && (secretKey(key) || len(value) >= 6) {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool {
		if len(values[i]) != len(values[j]) {
			return len(values[i]) > len(values[j])
		}
		return values[i] < values[j]
	})
	return values
}
func prepareSecrets(values []string) ([]string, error) {
	seen := map[string]bool{}
	add := func(value string) {
		if value != "" {
			seen[value] = true
		}
	}
	for _, value := range values {
		add(value)
		encoded, _ := json.Marshal(value)
		if len(encoded) >= 2 {
			add(string(encoded[1 : len(encoded)-1]))
		}
		for _, line := range strings.FieldsFunc(value, func(r rune) bool { return r == '\n' || r == '\r' }) {
			add(line)
		}
		if len(seen) > 512 {
			return nil, errors.New("configured credential redaction exceeds 512 literal patterns")
		}
	}
	out := make([]string, 0, len(seen))
	for value := range seen {
		out = append(out, value)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out, nil
}
