package codec

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/QuincySx/Alva/integration/llm/codec/llmerror"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// ErrEmptyOutputLimit identifies an exhausted Chat completion with no answer,
// refusal or tool-call delta. Error text from the endpoint never escapes.
var ErrEmptyOutputLimit = errors.New("model reached its output limit before answering; request a shorter reasoning step or increase the output budget")

// ErrPartialOutputLimit is a confirmed length stop with text or pending calls.
// None of the calls in this response have been released to the executor.
var ErrPartialOutputLimit = errors.New("model reached its output limit with an incomplete answer or tool call")

// ErrRateLimited identifies a temporary Chat stream rejection before any output.
var ErrRateLimited = errors.New("model stream was rate limited before producing output")

// ErrTransientStream identifies a temporary upstream 5xx/overload Chat stream
// failure before any output or usage was produced.
var ErrTransientStream = errors.New("model stream failed transiently before producing output")

// Magpie may forward an undifferentiated api_error after its queue keepalive
// has already committed HTTP 200. Match the complete upstream rejection and
// its gateway decorations so unrelated prose cannot authorize another request.
var magpieRateLimit = regexp.MustCompile(`(?i)^(?:OpenCode Go: )*Rate limit exceeded\. Please try again later\.` +
	`(?: \(HTTP 429(?:, (?:rate_limit_error|rate_limit_exceeded|rate_limited))?(?:, request id [a-z0-9._:-]{1,256})?\))?` +
	`(?: \(rate limited: not asked again before [0-9]{2}:[0-9]{2} UTC(?:[+-][0-9]{1,2})?\))?(?: \(429: you can retry your request\))?$`)

var gatewayTransientHTTP = regexp.MustCompile(`(?i)\(HTTP (?:500|502|503|504|529)(?:,|\))`)

func temporaryChatRateLimit(raw json.RawMessage) bool {
	var d llmerror.Detail
	if json.Unmarshal(raw, &d) != nil || d.BlocksRetry() {
		return false
	}
	// An unrelated structured code/type takes precedence over message text.
	specific := false
	for _, field := range []string{d.CodeValue(), d.Type} {
		switch field {
		case "rate_limit_exceeded", "rate_limit_error", "rate_limited":
			specific = true
		case "", "429", "api_error", "requests", "tokens":
		default:
			return false
		}
	}
	return specific || magpieRateLimit.MatchString(strings.TrimSpace(d.Message))
}

func temporaryChatServerError(raw json.RawMessage) bool {
	var d llmerror.Detail
	if json.Unmarshal(raw, &d) != nil || d.BlocksRetry() {
		return false
	}
	specific := false
	for _, field := range []string{strings.ToLower(strings.TrimSpace(d.CodeValue())), strings.ToLower(strings.TrimSpace(d.Type))} {
		switch field {
		case "server_error", "overloaded_error", "overloaded", "service_unavailable",
			"upstream_error", "bad_gateway", "gateway_timeout", "internal_error",
			"500", "502", "503", "504", "529":
			specific = true
		case "", "api_error":
		default:
			return false
		}
	}
	return specific || gatewayTransientHTTP.MatchString(d.Message)
}

var safeStreamErrorLabels = map[string]bool{
	"authentication_error": true, "invalid_request_error": true, "permission_error": true,
	"not_found_error": true, "request_too_large": true, "context_length_exceeded": true,
	"insufficient_quota": true, "rate_limit_error": true, "rate_limit_exceeded": true,
	"rate_limited": true, "overloaded_error": true, "overloaded": true,
	"server_error": true, "service_unavailable": true, "upstream_error": true,
	"bad_gateway": true, "gateway_timeout": true, "internal_error": true, "api_error": true,
	"400": true, "401": true, "403": true, "404": true, "429": true,
	"500": true, "502": true, "503": true, "504": true, "529": true,
}

// formatSafeStreamError annotates stream errors using only allowlisted static
// error type/code labels. It never echoes raw provider message text.
func formatSafeStreamError(raw json.RawMessage) error {
	var d llmerror.Detail
	if json.Unmarshal(raw, &d) != nil {
		return errors.New("model stream reported an error")
	}
	var parts []string
	if t := strings.ToLower(strings.TrimSpace(d.Type)); safeStreamErrorLabels[t] {
		parts = append(parts, "type="+t)
	}
	if c := strings.ToLower(strings.TrimSpace(d.CodeValue())); safeStreamErrorLabels[c] {
		parts = append(parts, "code="+c)
	}
	if len(parts) == 0 {
		return errors.New("model stream reported an error")
	}
	return errors.New("model stream reported an error (" + strings.Join(parts, ", ") + ")")
}

func emptyReasoningError(raw json.RawMessage) bool {
	var body struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return false
	}
	message := strings.ToLower(body.Message)
	return strings.Contains(message, "empty reply") && strings.Contains(message, "cut at its length") && strings.Contains(message, "whole output spent on reasoning")
}

type responseChunk struct {
	ID      string `json:"id"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Content        string          `json:"content"`
			Refusal        string          `json:"refusal"`
			Reasoning      string          `json:"reasoning_content"`
			Audio          json.RawMessage `json:"audio"`
			LegacyFunction json.RawMessage `json:"function_call"`
			ToolCalls      []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
		PromptDetails    struct {
			Cached *uint64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionDetails struct {
			Reasoning int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
	Error     json.RawMessage `json:"error"`
	Retryable *bool           `json:"retryable"`
}

func newChatDecoder(limits Limits) eventConsumer {
	calls := make(map[int]*wire.ToolCall)
	callSlots := map[int]int{}
	nextSlot := 0
	textSlot, refusalSlot, reasoningSlot := -1, -1, -1
	reserve := func(slot *int) int {
		if *slot < 0 {
			*slot = nextSlot
			nextSlot++
		}
		return *slot
	}
	finished := false
	visibleText := false
	usageSeen := false
	finishReason := ""
	responseID := ""
	fallbackResponseID := ""
	var refusal, reasoning strings.Builder
	finish := func(emit func(wire.StreamChunk) error) error {
		if !finished {
			return errors.New("model stream ended without a finish reason")
		}
		if finishReason == "length" {
			if refusalSlot >= 0 {
				return errors.New("model reached its output limit during a refusal")
			}
			if textSlot >= 0 || len(calls) != 0 {
				return ErrPartialOutputLimit
			}
			return ErrEmptyOutputLimit
		}
		// Some Chat endpoints end after reasoning with a normal stop.
		// There is no answer to publish, and stop is not a length-limit
		// or transient failure authorizing an automatic retry.
		if finishReason == "stop" && reasoningSlot >= 0 && !visibleText && refusalSlot < 0 && len(calls) == 0 {
			return errors.New("model finished reasoning without a visible reply")
		}
		if finishReason == "tool_calls" && len(calls) == 0 {
			return errors.New("model finished with tool_calls but supplied no tool call")
		}
		if finishReason == "stop" && len(calls) > 0 {
			return errors.New("model finished with stop despite supplying tool calls")
		}
		for index := 0; index < len(calls); index++ {
			call, ok := calls[index]
			if !ok || call.ID == "" || call.Name == "" || !json.Valid(call.Arguments) {
				return errors.New("model stream contains an incomplete tool call")
			}
			copyCall := *call
			if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &copyCall, ContentIndex: contentIndex(callSlots[index])}); err != nil {
				return err
			}
		}
		if refusal.Len() > 0 {
			block := wire.ContentBlock{Kind: wire.ContentRefusal, Refusal: &wire.Refusal{Text: refusal.String()}}
			if err := emit(wire.StreamChunk{Kind: wire.ChunkContentBlock, ContentBlock: &block, ContentIndex: contentIndex(refusalSlot)}); err != nil {
				return err
			}
		}
		if reasoning.Len() > 0 {
			block := wire.ContentBlock{Kind: wire.ContentReasoning, Reasoning: &wire.Reasoning{Text: reasoning.String()}}
			if err := emit(wire.StreamChunk{Kind: wire.ChunkContentBlock, ContentBlock: &block, ContentIndex: contentIndex(reasoningSlot)}); err != nil {
				return err
			}
		}
		id := responseID
		if id == "" {
			id = fallbackResponseID
		}
		return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: finishReason, ResponseID: id})
	}
	return func(_ context.Context, incoming Event, emit func(wire.StreamChunk) error) (bool, error) {
		data := string(incoming.Data)
		if data == "[DONE]" {
			return true, finish(emit)
		}
		if !wire.ValidJSON([]byte(data)) {
			return false, errors.New("invalid model JSON/Unicode")
		}
		var chunk responseChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return false, errors.New("invalid model SSE JSON")
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			if !finished && len(chunk.Choices) == 0 {
				if nextSlot == 0 && !usageSeen && chunk.Usage == nil && (chunk.Retryable == nil || *chunk.Retryable) {
					if temporaryChatRateLimit(chunk.Error) {
						return false, ErrRateLimited
					}
					if temporaryChatServerError(chunk.Error) {
						return false, ErrTransientStream
					}
				}
				if textSlot < 0 && refusalSlot < 0 && len(calls) == 0 && emptyReasoningError(chunk.Error) {
					return false, ErrEmptyOutputLimit
				}
			}
			return false, formatSafeStreamError(chunk.Error)
		}
		if len(chunk.Choices) > 1 {
			return false, errors.New("multiple model choices are unsupported")
		}
		chunkHasContent := false
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" || choice.Delta.Reasoning != "" || choice.Delta.Refusal != "" ||
				len(choice.Delta.ToolCalls) > 0 || (choice.FinishReason != nil && *choice.FinishReason != "") {
				chunkHasContent = true
				break
			}
		}
		if chunk.ID != "" {
			if chunkHasContent {
				if responseID != "" && responseID != chunk.ID {
					return false, errors.New("model response identity changed mid-stream")
				}
				responseID = chunk.ID
			} else if fallbackResponseID == "" {
				fallbackResponseID = chunk.ID
			}
		}
		for _, choice := range chunk.Choices {
			if choice.Index != 0 {
				return false, errors.New("multiple model choices are unsupported")
			}
			if len(choice.Delta.Audio) > 0 || len(choice.Delta.LegacyFunction) > 0 {
				return false, errors.New("unsupported native Chat output payload; refusing to silently discard it")
			}
			if choice.Delta.Refusal != "" || choice.Delta.Reasoning != "" {
				if finished {
					return false, errors.New("model content followed its finish reason")
				}
				refusal.WriteString(choice.Delta.Refusal)
				reasoning.WriteString(choice.Delta.Reasoning)
				if choice.Delta.Refusal != "" {
					reserve(&refusalSlot)
				}
				if choice.Delta.Reasoning != "" {
					reserve(&reasoningSlot)
					if err := emit(wire.StreamChunk{Kind: wire.ChunkReasoning, Text: choice.Delta.Reasoning}); err != nil {
						return false, err
					}
				}
			}
			if choice.Delta.Content != "" {
				if finished {
					return false, errors.New("model content followed its finish reason")
				}
				visibleText = visibleText || strings.TrimSpace(choice.Delta.Content) != ""
				if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: choice.Delta.Content, ContentIndex: contentIndex(reserve(&textSlot))}); err != nil {
					return false, err
				}
			}
			for _, delta := range choice.Delta.ToolCalls {
				if finished || delta.Index < 0 || delta.Index >= limits.MaxToolCalls {
					return false, errors.New("invalid model tool-call delta")
				}
				call := calls[delta.Index]
				if call == nil {
					call = &wire.ToolCall{}
					calls[delta.Index] = call
					callSlots[delta.Index] = nextSlot
					nextSlot++
				}
				if delta.Type != "" && delta.Type != "function" {
					return false, errors.New("unsupported model tool-call type")
				}
				if delta.ID != "" {
					if len(delta.ID) > 256 {
						return false, errors.New("model tool-call ID limit exceeded")
					}
					if call.ID != "" && call.ID != delta.ID {
						return false, errors.New("conflicting model tool-call IDs")
					}
					call.ID = delta.ID
				}
				if len(call.Name)+len(delta.Function.Name) > 256 || len(call.Arguments)+len(delta.Function.Arguments) > limits.MaxArgumentBytes {
					return false, errors.New("model tool-call size limit exceeded")
				}
				call.Name += delta.Function.Name
				call.Arguments = append(call.Arguments, delta.Function.Arguments...)
			}
			if choice.FinishReason != nil {
				if finished {
					return false, errors.New("model stream supplied multiple finish reasons")
				}
				switch *choice.FinishReason {
				case "length", "stop", "tool_calls":
					finished = true
					finishReason = *choice.FinishReason
				default:
					return false, errors.New("model response did not complete normally")
				}
			}
		}
		if chunk.Usage != nil {
			usageSeen = true
			if chunk.Usage.PromptTokens < 0 || chunk.Usage.CompletionTokens < 0 || chunk.Usage.TotalTokens < 0 || chunk.Usage.CompletionDetails.Reasoning < 0 {
				return false, errors.New("invalid model usage")
			}
			u := chunk.Usage
			usage := wire.Usage{InputTokens: uint64(u.PromptTokens), OutputTokens: uint64(u.CompletionTokens), TotalTokens: uint64(max(0, u.TotalTokens)), CachedInputTokens: u.PromptDetails.Cached, ReasoningTokens: uint64(max(0, u.CompletionDetails.Reasoning))}
			if err := emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &usage}); err != nil {
				return false, err
			}
		}
		return false, nil
	}
}
