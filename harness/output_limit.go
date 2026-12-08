package harness

import (
	"context"
	"errors"
	"slices"

	"github.com/QuincySx/Alva/integration/llm/codec"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type outputLimitRecovery struct{ maxResponseBytes int }

func (outputLimitRecovery) Name() string { return PluginOutputLimitRecovery }
func (m outputLimitRecovery) Register(_ context.Context, r *core.Registrar) error {
	// Each physical attempt must reacquire child model capacity and admission.
	return r.Middleware(m, -1100)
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
	flush := func() error {
		for _, chunk := range pending {
			if err := emit(chunk); err != nil {
				return err
			}
		}
		pending = nil
		return nil
	}
	err := next(ctx, runtime, request, func(chunk wire.StreamChunk) error {
		// Only hold leading transient reasoning and usage. Preserve delta order
		// and fall back to live streaming at either bound.
		if !published && (chunk.Kind == wire.ChunkReasoning || chunk.Kind == wire.ChunkUsage) &&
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
	})
	if published || ctx.Err() != nil {
		return err
	}
	if !onlyEmptyOutputLimit(err) {
		return errors.Join(err, flush())
	}
	// Usage snapshots belong to their actual requests. Publish the first
	// attempt's reported usage after it settles, before invoking the second.
	for _, chunk := range pending {
		if chunk.Kind == wire.ChunkUsage {
			if err := emit(chunk); err != nil {
				return err
			}
		}
	}
	pending = nil
	request.Messages = append(slices.Clip(request.Messages), wire.TextMessage(wire.RoleUser,
		"Keep reasoning brief. Make the next necessary tool call now, or give a concise final answer using the results already available."))
	return next(ctx, runtime, request, emit)
}

// A simultaneous read, validation or cancellation failure is never replayable.
func onlyEmptyOutputLimit(err error) bool {
	if err == codec.ErrEmptyOutputLimit {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		causes := joined.Unwrap()
		return len(causes) > 0 && !slices.ContainsFunc(causes, func(cause error) bool { return !onlyEmptyOutputLimit(cause) })
	}
	if cause := errors.Unwrap(err); cause != nil {
		return onlyEmptyOutputLimit(cause)
	}
	return false
}
