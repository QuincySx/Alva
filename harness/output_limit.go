package harness

import (
	"context"
	"errors"
	"slices"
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
	limit := 64 << 10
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
		// Only hold leading transient reasoning and usage. Preserve delta order
		// and fall back to live streaming at either bound.
		if !shortened && !published && (chunk.Kind == wire.ChunkReasoning || chunk.Kind == wire.ChunkUsage) &&
			chunk.ToolCall == nil && chunk.ContentBlock == nil && chunk.ContentIndex == nil && chunk.FinishReason == "" && chunk.ResponseID == "" &&
			(chunk.Kind == wire.ChunkReasoning && chunk.Usage == nil || chunk.Kind == wire.ChunkUsage && chunk.Text == "" && chunk.Usage != nil) &&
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
		if shortened || !onlyChatFailure(err, codec.ErrEmptyOutputLimit, nil) {
			return errors.Join(err, flush())
		}
		// Usage snapshots belong to their actual requests. Once one is
		// published, a failure on the shortened request cannot be retried.
		for _, chunk := range pending {
			if chunk.Kind == wire.ChunkUsage {
				published = true
				if err := emit(chunk); err != nil {
					return err
				}
			}
		}
		pending = nil
		shortened = true
		request.Messages = append(slices.Clip(request.Messages), wire.TextMessage(wire.RoleUser,
			"Keep reasoning brief. Make the next necessary tool call now, or give a concise final answer using the results already available."))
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
