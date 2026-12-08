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
	var pending []wire.StreamChunk
	size := 0
	published := false
	shortened := false
	flush := func() error {
		for _, chunk := range pending {
			if err := emit(chunk); err != nil {
				return err
			}
		}
		pending = nil
		return nil
	}
	observe := func(chunk wire.StreamChunk) error {
		// Keep a bounded provisional prefix until a tool, completed block, or
		// terminal decision arrives. Once published, an attempt cannot be retried.
		bufferable := chunk.Kind == wire.ChunkReasoning && chunk.ContentIndex == nil && chunk.Usage == nil ||
			chunk.Kind == wire.ChunkUsage && chunk.ContentIndex == nil && chunk.Text == "" && chunk.Usage != nil ||
			chunk.Kind == wire.ChunkText && chunk.ContentIndex != nil && chunk.Usage == nil
		if !shortened && !published && bufferable &&
			chunk.ToolCall == nil && chunk.ContentBlock == nil && chunk.FinishReason == "" && chunk.ResponseID == "" &&
			len(chunk.Text) <= limit-size && len(pending) < 16384 {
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
			return err
		}
		err := next(ctx, runtime, request, observe)
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		if published {
			return err
		}
		if err == nil || attempt == 4 {
			return errors.Join(err, flush())
		}

		var retryAfter time.Duration
		if !m.explicitRetry && len(pending) == 0 && onlyChatFailure(err, codec.ErrRateLimited, &retryAfter) {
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
		if shortened || (!partial && !onlyChatFailure(err, codec.ErrEmptyOutputLimit, nil)) {
			return errors.Join(err, flush())
		}
		var draft strings.Builder
		nextIndex := 0
		for _, chunk := range pending {
			switch chunk.Kind {
			case wire.ChunkText:
				if !partial {
					return errors.Join(err, flush())
				}
				draft.WriteString(chunk.Text)
				nextIndex = max(nextIndex, *chunk.ContentIndex+1)
			case wire.ChunkUsage:
			default:
				continue
			}
			published = true
			if err := emit(chunk); err != nil {
				return err
			}
		}
		pending = nil
		shortened = true
		request.Messages = slices.Clip(request.Messages)
		prompt := "Keep reasoning brief. Make one small, concrete tool call now; split large edits across calls. If the work is complete, give the concise final answer."
		if partial {
			if draft.Len() > 0 {
				request.Messages = append(request.Messages, wire.TextMessage(wire.RoleAssistant, draft.String()))
			}
			prompt = "Continue from the cutoff without repeating the visible text. No tool call from the truncated response ran. Take one small concrete step; split large edits into separate calls."
		}
		request.Messages = append(request.Messages, wire.TextMessage(wire.RoleUser, prompt))
		if nextIndex > 0 {
			// The two physical responses form one logical assistant message.
			// Continue after the already-published text slots.
			return next(ctx, runtime, request, func(chunk wire.StreamChunk) error {
				if chunk.ContentIndex != nil {
					index := *chunk.ContentIndex + nextIndex
					chunk.ContentIndex = &index
				}
				return emit(chunk)
			})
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
