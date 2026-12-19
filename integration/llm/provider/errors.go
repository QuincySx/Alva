package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/integration/llm/codec/llmerror"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
)

func statusError(kind Kind, response *http.Response) *agentabi.ProviderError {
	status := response.StatusCode
	value := &agentabi.ProviderError{Kind: agentabi.ProviderAPICall, Message: fmt.Sprintf("model endpoint returned HTTP %d", status), StatusCode: &status}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		value.Kind = agentabi.ProviderCredential
	case http.StatusBadRequest:
		value.Kind = agentabi.ProviderInvalidArgument
		switch badRequestReason(kind, response.Body) {
		case "context_length_exceeded":
			value.Kind = agentabi.ProviderContextLength
			value.Message = "model endpoint rejected the request as longer than the model context window (HTTP 400)"
		case "MissingSessionID":
			value.Message = "model endpoint rejected the request: missing session identifier header (HTTP 400)"
		}
	case http.StatusRequestEntityTooLarge:
		value.Kind = agentabi.ProviderInvalidPrompt
	case http.StatusTooManyRequests:
		value.Kind = agentabi.ProviderRateLimited
		value.Retryable = retryable429(response.Body)
	case http.StatusRequestTimeout, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, 529:
		value.Retryable = true
	}
	// This is evidence for an explicitly chosen policy, not an automatic delay
	// or replay. Never retain arbitrary headers or provider response bodies.
	if value.Retryable {
		var exceedsLimit bool
		value.RetryAfter, exceedsLimit = retryAfter(response.Header.Get("Retry-After"), time.Now())
		if status == http.StatusTooManyRequests && exceedsLimit {
			value.Retryable = false
		}
	}
	return value
}

// badRequestReason reads at most 64 KiB of an HTTP 400 body and reports
// documented structured error codes/types ("context_length_exceeded" for OpenAI
// protocols, or "MissingSessionID" for session-keyed gateways). Arbitrary
// message text is never echoed or interpreted. The body is discarded.
func badRequestReason(kind Kind, body io.Reader) string {
	if body == nil {
		return ""
	}
	data, ok := boundedErrorBody(body)
	if !ok {
		return ""
	}
	var envelope struct {
		Error *struct {
			Code json.RawMessage `json:"code"`
			Type json.RawMessage `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &envelope) != nil || envelope.Error == nil {
		return ""
	}
	if kind == OpenAIChatKind || kind == OpenAIResponsesKind {
		var code string
		if json.Unmarshal(envelope.Error.Code, &code) == nil && code == "context_length_exceeded" {
			return "context_length_exceeded"
		}
	}
	var errType string
	if json.Unmarshal(envelope.Error.Type, &errType) == nil && errType == "MissingSessionID" {
		return "MissingSessionID"
	}
	return ""
}

func boundedErrorBody(body io.Reader) ([]byte, bool) {
	if body == nil {
		return nil, true
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	return data, err == nil && len(data) <= limit
}

func retryable429(body io.Reader) bool {
	data, ok := boundedErrorBody(body)
	if !ok {
		return false
	}
	data = bytes.TrimSpace(data)
	if !bytes.HasPrefix(data, []byte("{")) {
		return !(llmerror.Detail{Message: string(data)}).BlocksRetry()
	}
	var envelope struct {
		llmerror.Detail
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &envelope) != nil || envelope.Detail.BlocksRetry() {
		return false
	}
	if len(envelope.Error) == 0 || string(envelope.Error) == "null" {
		return true
	}
	var detail llmerror.Detail
	if envelope.Error[0] == '"' {
		return json.Unmarshal(envelope.Error, &detail.Message) == nil && !detail.BlocksRetry()
	}
	return json.Unmarshal(envelope.Error, &detail) == nil && !detail.BlocksRetry()
}

// The boolean distinguishes an excessive, valid cooldown from a missing or
// malformed hint. A caller must not retry early when the duration is omitted.
func retryAfter(raw string, now time.Time) (*time.Duration, bool) {
	raw = strings.TrimSpace(raw)
	if raw != "" && strings.Trim(raw, "0123456789") == "" {
		seconds, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || seconds > 24*60*60 {
			return nil, true
		}
		value := time.Duration(seconds) * time.Second
		return &value, false
	}
	if len(raw) == 0 || len(raw) > 128 {
		return nil, false
	}
	when, err := http.ParseTime(raw)
	if err != nil {
		return nil, false
	}
	duration := when.Sub(now)
	if duration < 0 {
		duration = 0
	}
	if duration > 24*time.Hour {
		return nil, true
	}
	return &duration, false
}
func networkError(err error) *agentabi.ProviderError {
	return &agentabi.ProviderError{Kind: agentabi.ProviderNetwork, Message: "model HTTP transport failed before a response was received", Retryable: true, Err: err}
}
