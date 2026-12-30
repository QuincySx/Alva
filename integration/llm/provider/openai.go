package provider

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/integration/llm/codec"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type OpenAIChat struct {
	kind      Kind
	config    Config
	transport *RawTransport
	adapter   codec.ProtocolAdapter
}

func (m *OpenAIChat) ProviderID() string               { return string(m.kind) }
func (m *OpenAIChat) ModelID() string                  { return m.config.Model }
func NewOpenAIChat(config Config) (*OpenAIChat, error) { return newModel(OpenAIChatKind, config) }
func newModel(kind Kind, config Config) (*OpenAIChat, error) {
	transport, err := BuildTransport(kind, config)
	if err != nil {
		return nil, err
	}
	adapter, err := codec.NewProtocolAdapter(codec.Protocol(kind))
	if err != nil {
		return nil, err
	}
	return &OpenAIChat{kind: kind, config: transport.config, transport: transport, adapter: adapter}, nil
}
func (m *OpenAIChat) Stream(ctx context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	if emit == nil {
		return errors.New("stream callback required")
	}
	body, err := m.adapter.EncodeRequest(ctx, codec.Request{Model: m.config.Model, Messages: request.Messages, Tools: request.Tools, Config: request.Config, MaxOutputTokens: m.config.MaxOutputTokens, CacheKey: m.config.Headers["X-Session-Id"], Stream: true})
	if err != nil {
		return err
	}
	decoder, err := m.adapter.NewDecoder(codec.Limits{MaxEventBytes: m.config.MaxEventBytes})
	if err != nil {
		return err
	}
	// Native usage chunks are snapshots of this response. The run and child
	// observers add usage events across requests, so forward only the last one.
	var pending *wire.Usage
	flushUsage := func() error {
		if pending == nil || ctx.Err() != nil {
			return nil
		}
		usage := pending
		pending = nil
		return emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: usage})
	}
	forward := func(chunk wire.StreamChunk) error {
		if chunk.Kind == wire.ChunkUsage {
			usage := wire.CloneUsage(*chunk.Usage)
			pending = &usage
			return nil
		}
		// Chat and Messages publish their completed tool calls and blocks
		// after the usage record. Preserve that ordering. Gemini can still
		// correct its totals after the last candidate.
		if m.kind != GeminiKind && (chunk.Kind == wire.ChunkToolCall || chunk.Kind == wire.ChunkContentBlock) {
			if err := flushUsage(); err != nil {
				return err
			}
		}
		err := emit(chunk)
		if err != nil {
			pending = nil // Never call a consumer again after it rejects a chunk.
		}
		return err
	}
	err = m.transport.StreamRaw(ctx, body, func(event codec.Event) (bool, error) {
		err := decoder.Push(ctx, event, forward)
		// Gemini permits a following usage-only event. Its official stream
		// closes normally; do not discard a later explicitly reported zero.
		return decoder.Terminal() && m.kind != GeminiKind, err
	})
	// A truncated or length-limited response may have reported usage too.
	if usageErr := flushUsage(); usageErr != nil {
		return errors.Join(err, usageErr)
	}
	if err != nil {
		return err
	}
	return decoder.Finish(ctx, emit)
}
