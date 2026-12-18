package harness

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/QuincySx/Alva/integration/llm/codec"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type outputLimitRecovery struct {
	maxResponseBytes int
	explicitRetry    bool
}

func (outputLimitRecovery) Name() string { return PluginOutputLimitRecovery }
func (m *outputLimitRecovery) Register(_ context.Context, r *core.Registrar) error {
	// Each physical attempt must reacquire child model capacity and admission.
	return r.Middleware(m, -1100)
}

func (m *outputLimitRecovery) Finalize(_ context.Context, late core.LateContext) ([]abi.Tool, error) {
	// Honor an explicitly assembled model-retry classifier and attempt limit.
	m.explicitRetry = slices.Contains(late.Assembly.Middleware, "model-retry")
	return nil, nil
}

func (m outputLimitRecovery) WrapModel(ctx context.Context, runtime abi.RuntimeContext, request abi.ModelRequest, emit func(wire.StreamChunk) error, next abi.ModelFunc) error {
	identity, ok := runtime.InvocationModel.(abi.ModelIdentity)
	// Opaque overrides can replace messages or enable provider-executed tools.
	if !ok || identity.ProviderID() != string(codec.OpenAIChat) || len(request.Config.ExtraBody) != 0 {
		return next(ctx, runtime, request, emit)
	}
	limit := 128 << 10
	if m.maxResponseBytes > 0 {
		limit = min(limit, m.maxResponseBytes)
	}
	// Publishing even usage commits the logical stream in the kernel. Keep
	// earlier drafts and receipts private until we can finish or must publish.
	var retained, pending []wire.StreamChunk
	size := 0
	published := false
	// Only retained draft text reserves content slots across attempts.
	indexOffset := 0
	cutoffs := 0
	flush := func() error {
		for _, part := range [][]wire.StreamChunk{retained, pending} {
			for _, chunk := range part {
				if err := emit(chunk); err != nil {
					return err
				}
			}
		}
		retained, pending = nil, nil
		return nil
	}
	observe := func(chunk wire.StreamChunk) error {
		if indexOffset != 0 && chunk.ContentIndex != nil {
			index := *chunk.ContentIndex + indexOffset
			chunk.ContentIndex = &index
		}
		// Keep a bounded provisional prefix until a tool, completed block, or
		// terminal decision arrives. Once published, an attempt cannot be retried.
		bufferable := chunk.Kind == wire.ChunkReasoning && chunk.ContentIndex == nil && chunk.Usage == nil ||
			chunk.Kind == wire.ChunkUsage && chunk.ContentIndex == nil && chunk.Text == "" && chunk.Usage != nil ||
			chunk.Kind == wire.ChunkText && chunk.ContentIndex != nil && chunk.Usage == nil
		if !published && bufferable &&
			chunk.ToolCall == nil && chunk.ContentBlock == nil && chunk.FinishReason == "" && chunk.ResponseID == "" &&
			len(chunk.Text) <= limit-size && len(retained)+len(pending) < 16384 {
			pending = append(pending, wire.CloneStreamChunk(chunk))
			size += len(chunk.Text)
			return nil
		}
		published = true
		if err := flush(); err != nil {
			return err
		}
		return emit(chunk)
	}
	backoff := 2 * time.Second
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return errors.Join(err, flush())
		}
		err := next(ctx, runtime, request, observe)
		if published {
			return errors.Join(err, ctx.Err())
		}
		if ctx.Err() != nil {
			pending = nil
			return errors.Join(err, ctx.Err(), flush())
		}
		if err == nil || attempt == 4 {
			return errors.Join(err, flush())
		}

		var retryAfter time.Duration
		if !m.explicitRetry && len(retained) == 0 && len(pending) == 0 && (onlyChatFailure(err, codec.ErrRateLimited, &retryAfter) || onlyChatFailure(err, codec.ErrTransientStream, nil)) {
			// A longer cooldown is left to the caller. Never retry ahead of it.
			if retryAfter > time.Minute {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(max(backoff, retryAfter)):
			}
			backoff *= 2
			continue
		}
		partial := onlyChatFailure(err, codec.ErrPartialOutputLimit, nil)
		if !partial && !onlyChatFailure(err, codec.ErrEmptyOutputLimit, nil) {
			return errors.Join(err, flush())
		}
		if !partial && slices.ContainsFunc(pending, func(c wire.StreamChunk) bool { return c.Kind == wire.ChunkText }) {
			return errors.Join(err, flush())
		}
		var draft strings.Builder
		for _, chunk := range pending {
			switch chunk.Kind {
			case wire.ChunkText:
				draft.WriteString(chunk.Text)
				indexOffset = max(indexOffset, *chunk.ContentIndex+1)
			case wire.ChunkUsage:
			default:
				size -= len(chunk.Text)
				continue
			}
			retained = append(retained, chunk)
		}
		pending = nil
		if cutoffs == 0 {
			request.Messages = slices.Clip(request.Messages)
		}
		cutoffs++
		prompt := "Keep reasoning brief. If ready, give the final answer. Otherwise take the next complete step, using tools as needed."
		if cutoffs > 1 {
			prompt = "The output limit was reached again. If more work is needed, narrow this response to one small, complete step. Split large edits across calls. Otherwise give the final answer."
		}
		if partial {
			if draft.Len() > 0 {
				request.Messages = append(request.Messages, wire.TextMessage(wire.RoleAssistant, draft.String()))
			}
			prompt = "Continue from the cutoff without repeating prior text. No tool call from the truncated response ran. " + prompt
		}
		if cutoffs <= 2 || draft.Len() > 0 || request.Messages[len(request.Messages)-1].Text() != prompt {
			request.Messages = append(request.Messages, wire.TextMessage(wire.RoleUser, prompt))
		}
	}
}

// Every cause must agree. A simultaneous transport, storage, validation or
// cancellation failure still owns the outcome, even if the error is wrapped.
func onlyChatFailure(err, target error, retryAfter *time.Duration) bool {
	switch cause := err.(type) {
	case *abi.SessionError, *abi.ToolBlockedError, *abi.ToolFailedError:
		return false
	case *agentabi.ProviderError:
		if target != codec.ErrRateLimited || cause == nil || cause.Kind != agentabi.ProviderRateLimited || !cause.Retryable || cause.Err != nil {
			return false
		}
		if cause.RetryAfter != nil {
			*retryAfter = max(*retryAfter, *cause.RetryAfter)
		}
		return true
	case interface{ Unwrap() []error }:
		causes := cause.Unwrap()
		for _, child := range causes {
			if !onlyChatFailure(child, target, retryAfter) {
				return false
			}
		}
		return len(causes) > 0
	default:
		if child := errors.Unwrap(err); child != nil {
			return onlyChatFailure(child, target, retryAfter)
		}
		return err == target
	}
}
