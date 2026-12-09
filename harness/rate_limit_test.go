package harness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuincySx/Alva/extension/modelretry"
	"github.com/QuincySx/Alva/integration/llm/codec"
	"github.com/QuincySx/Alva/integration/llm/provider"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type chatRoundTrip func(*http.Request) (*http.Response, error)

func (rt chatRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestChatRateLimitReplaysOnlyModelRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts []time.Duration
		var afterTool []byte
		start := time.Now()
		transport := chatRoundTrip(func(r *http.Request) (*http.Response, error) {
			defer r.Body.Close()
			request, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			attempts = append(attempts, time.Since(start))
			status := http.StatusOK
			header := http.Header{"Content-Type": {"text/event-stream"}}
			body := ""
			switch len(attempts) {
			case 1:
				body = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c","type":"function","function":{"name":"demo_echo","arguments":"{\"text\":\"result\"}"}}]},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\n"
			case 2:
				afterTool = request
				if !bytes.Contains(request, []byte(`"role":"tool"`)) {
					t.Error("missing completed tool result")
				}
				body = `data: {"error":{"type":"api_error","message":"OpenCode Go: OpenCode Go: Rate limit exceeded. Please try again later. (rate limited: not asked again before 09:49 UTC+8)"}}` + "\n\n"
			case 3:
				status = http.StatusTooManyRequests
				header.Set("Retry-After", "11")
				body = `{"error":{"code":"rate_limit_exceeded"}}`
			case 4:
				status = http.StatusTooManyRequests
				body = `{"error":{"code":"rate_limit_exceeded"}}`
			case 5:
				body = `data: {"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"
			default:
				return nil, errors.New("unexpected request")
			}
			if len(attempts) > 2 && !bytes.Equal(afterTool, request) {
				t.Error("rate-limit retry changed request")
			}
			return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		model, err := provider.NewOpenAIChat(provider.Config{Endpoint: "https://example.invalid", Model: "fixture", HTTPClient: &http.Client{Transport: transport}})
		if err != nil {
			t.Fatal(err)
		}
		admission := &outputLimitAdmission{}
		agent, err := NewBuilder(model, core.NewMemorySession("rate-limit")).Tool(echoTool{}).Middleware(admission).Build(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		completed := 0
		var answer strings.Builder
		err = agent.Run(t.Context(), []wire.Message{wire.TextMessage(wire.RoleUser, "call echo")}, func(e abi.Event) error {
			switch e.Kind {
			case abi.EventToolCompleted:
				completed++
			case abi.EventTextDelta:
				answer.WriteString(e.Text)
			}
			return nil
		})
		want := []time.Duration{0, 0, 2 * time.Second, 13 * time.Second, 21 * time.Second}
		if err != nil || !slices.Equal(attempts, want) || admission.calls != 5 || completed != 1 || answer.String() != "done" {
			t.Fatalf("err=%v attempts=%v admissions=%d completed tools=%d answer=%q", err, attempts, admission.calls, completed, answer.String())
		}
	})
}

func TestChatRateLimitBounds(t *testing.T) {
	model, err := provider.NewOpenAIChat(provider.Config{Endpoint: "https://example.invalid", Model: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	rate := codec.ErrRateLimited
	long := time.Minute + time.Second
	for _, tc := range []struct {
		name     string
		failures []error
		chunk    wire.ChunkKind
		attempts int
		elapsed  time.Duration
	}{
		{"exhausted", []error{rate, rate, rate, rate}, "", 4, 14 * time.Second},
		{"both recovery policies", []error{rate, codec.ErrEmptyOutputLimit, rate, rate}, "", 4, 6 * time.Second},
		{"published length usage", []error{codec.ErrEmptyOutputLimit, rate}, wire.ChunkUsage, 2, 0},
		{"joined causes", []error{errors.Join(rate, io.ErrUnexpectedEOF)}, "", 1, 0},
		{"contradictory causes", []error{errors.Join(rate, codec.ErrEmptyOutputLimit)}, "", 1, 0},
		{"storage", []error{&abi.SessionError{Err: rate}}, "", 1, 0},
		{"typed mixed error", []error{&agentabi.ProviderError{Kind: agentabi.ProviderRateLimited, Retryable: true, Err: io.ErrUnexpectedEOF}}, "", 1, 0},
		{"permanent 429", []error{&agentabi.ProviderError{Kind: agentabi.ProviderRateLimited}}, "", 1, 0},
		{"other retryable provider error", []error{&agentabi.ProviderError{Kind: agentabi.ProviderNetwork, Retryable: true}}, "", 1, 0},
		{"long cooldown", []error{&agentabi.ProviderError{Kind: agentabi.ProviderRateLimited, Retryable: true, RetryAfter: &long}}, "", 1, 0},
		{"published", []error{rate}, wire.ChunkText, 1, 0},
		{"private reasoning", []error{rate}, wire.ChunkReasoning, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				start := time.Now()
				err := (outputLimitRecovery{}).WrapModel(t.Context(), abi.RuntimeContext{InvocationModel: model}, abi.ModelRequest{}, func(wire.StreamChunk) error { return nil }, func(_ context.Context, _ abi.RuntimeContext, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
					if calls >= len(tc.failures) {
						t.Fatal("unexpected attempt")
					}
					if calls == 0 && tc.chunk != "" {
						chunk := wire.StreamChunk{Kind: tc.chunk, Text: "data"}
						if tc.chunk == wire.ChunkUsage {
							chunk = wire.StreamChunk{Kind: tc.chunk, Usage: &wire.Usage{OutputTokens: 1}}
						}
						if err := emit(chunk); err != nil {
							return err
						}
					}
					calls++
					return fmt.Errorf("attempt %d: %w", calls, tc.failures[calls-1])
				})
				if !errors.Is(err, tc.failures[len(tc.failures)-1]) || calls != tc.attempts || time.Since(start) != tc.elapsed {
					t.Fatal(err, calls, time.Since(start))
				}
			})
		})
	}
}

func TestChatRateLimitCancellationInterruptsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model, err := provider.NewOpenAIChat(provider.Config{Endpoint: "https://example.invalid", Model: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		calls := 0
		start := time.Now()
		err = (outputLimitRecovery{}).WrapModel(ctx, abi.RuntimeContext{InvocationModel: model}, abi.ModelRequest{}, func(wire.StreamChunk) error { return nil }, func(context.Context, abi.RuntimeContext, abi.ModelRequest, func(wire.StreamChunk) error) error {
			calls++
			return codec.ErrRateLimited
		})
		if !errors.Is(err, context.DeadlineExceeded) || calls != 1 || time.Since(start) != time.Second {
			t.Fatal(err, calls, time.Since(start))
		}
	})
}

func TestChatRateLimitHonorsExplicitRetryPolicy(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprint(allow), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				transport := chatRoundTrip(func(r *http.Request) (*http.Response, error) {
					r.Body.Close()
					calls++
					return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(""))}, nil
				})
				model, err := provider.NewOpenAIChat(provider.Config{Endpoint: "https://example.invalid", Model: "fixture", HTTPClient: &http.Client{Transport: transport}})
				if err != nil {
					t.Fatal(err)
				}
				retry, err := modelretry.New(modelretry.Config{
					MaxAttempts: 2, MaxBufferedBytes: 1024, MaxBufferedChunks: 16, Timeout: time.Minute,
					Retryable: func(error) bool { return allow },
				})
				if err != nil {
					t.Fatal(err)
				}
				agent, err := NewBuilder(model, core.NewMemorySession("explicit-retry")).Plugin(retry).Build(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				err = agent.Run(t.Context(), []wire.Message{wire.TextMessage(wire.RoleUser, "hello")}, func(abi.Event) error { return nil })
				want := 1
				if allow {
					want = 2
				}
				var failure *agentabi.ProviderError
				if !errors.As(err, &failure) || failure.Kind != agentabi.ProviderRateLimited || calls != want || time.Since(start) != 0 {
					t.Fatal(err, calls, time.Since(start))
				}
			})
		})
	}
}

func TestChatTransientStreamErrorRetriesBeforeOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model, err := provider.NewOpenAIChat(provider.Config{Endpoint: "https://example.invalid", Model: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		start := time.Now()
		var gotText string
		err = (outputLimitRecovery{}).WrapModel(t.Context(), abi.RuntimeContext{InvocationModel: model}, abi.ModelRequest{}, func(c wire.StreamChunk) error {
			gotText += c.Text
			return nil
		}, func(_ context.Context, _ abi.RuntimeContext, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
			calls++
			if calls == 1 {
				return codec.ErrTransientStream
			}
			_ = emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "recovered"})
			return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "stop"})
		})
		if err != nil || calls != 2 || gotText != "recovered" || time.Since(start) != 2*time.Second {
			t.Fatalf("transient stream retry failed: err=%v calls=%d text=%q elapsed=%v", err, calls, gotText, time.Since(start))
		}
	})
}
