package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/integration/llm/codec"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type outputLimitAdmission struct{ calls int }

func (*outputLimitAdmission) Name() string { return "count-admissions" }
func (a *outputLimitAdmission) AdmitModel(context.Context, abi.RuntimeContext, abi.ModelRequest) error {
	a.calls++
	return nil
}

func TestChatOutputLimitRecoversOnceThroughAdmission(t *testing.T) {
	for _, failure := range []string{"length", "gateway"} {
		t.Run(failure, func(t *testing.T) {
			var calls atomic.Int32
			var firstTools json.RawMessage
			const question = "Find the value."
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Messages []struct{ Role, Content string }
					Max      int `json:"max_tokens"`
					Tools    json.RawMessage
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					return
				}
				if request.Max != 1024 || len(request.Tools) == 0 {
					t.Error("request cap or tools lost", request.Max)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				event := func(raw string) { fmt.Fprintf(w, "data: %s\n\n", raw) }
				switch calls.Add(1) {
				case 1:
					firstTools = request.Tools
					if request.Messages[len(request.Messages)-1].Content != question {
						t.Error("missing user question")
					}
					for range 3 {
						event(`{"choices":[{"delta":{"reasoning_content":"` + strings.Repeat("private", 1300) + `"}}]}`)
					}
					if failure == "gateway" {
						event(`{"error":{"message":"OpenCode Go: an empty reply (the model answered nothing; try again) — cut at its length, the whole output spent on reasoning (the request's limit was 1024 tokens: raise max_tokens in the agent, or ask for less reasoning). PRIVATE"}}`)
						return
					}
					event(`{"choices":[{"finish_reason":"length"}]}`)
					event(`{"choices":[],"usage":{"completion_tokens":1024,"completion_tokens_details":{"reasoning_tokens":1024}}}`)
					event("[DONE]")
				case 2:
					last := request.Messages[len(request.Messages)-1]
					if last.Role != "user" || !reflect.DeepEqual(firstTools, request.Tools) {
						t.Error("recovery did not preserve tools or append a user message")
					}
					if !strings.Contains(last.Content, "next complete step") || !strings.Contains(last.Content, "final answer") {
						t.Error("recovery must allow continuing the task or answering directly", last.Content)
					}
					event(`{"choices":[{"delta":{"reasoning_content":"brief"}}]}`)
					event(`{"choices":[{"delta":{"content":"answer"},"finish_reason":"stop"}]}`)
					event(`{"usage":{"completion_tokens":4}}`)
					event("[DONE]")
				default:
					t.Error("unexpected extra model call")
				}
			}))
			defer server.Close()
			model, err := provider.NewOpenAIChat(provider.Config{Endpoint: server.URL, Model: "chat", MaxOutputTokens: 8192})
			if err != nil {
				t.Fatal(err)
			}
			log := core.NewMemorySession("test")
			cap := uint32(1024)
			admission := &outputLimitAdmission{}
			agent, err := NewBuilder(model, log).Workspace(t.TempDir()).ModelConfig(wire.ModelConfig{MaxTokens: &cap}).Middleware(admission).Build(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var reasoning, answer strings.Builder
			var usage []uint64
			err = agent.Run(t.Context(), []wire.Message{wire.TextMessage(wire.RoleUser, question)}, func(e abi.Event) error {
				switch e.Kind {
				case abi.EventReasoningDelta:
					reasoning.WriteString(e.Text)
				case abi.EventTextDelta:
					answer.WriteString(e.Text)
				case abi.EventUsage:
					usage = append(usage, e.Usage.OutputTokens)
				}
				return nil
			})
			if err != nil || calls.Load() != 2 || admission.calls != 2 || reasoning.String() != "brief" || answer.String() != "answer" {
				t.Fatalf("err=%v calls=%d admissions=%d reasoning bytes=%d answer=%q", err, calls.Load(), admission.calls, reasoning.Len(), answer.String())
			}
			wantUsage := []uint64{4}
			if failure == "length" {
				wantUsage = []uint64{1024, 4}
			}
			if !reflect.DeepEqual(usage, wantUsage) {
				t.Error("reported usage", usage)
			}
			msgs, err := log.Messages(t.Context())
			if err != nil || len(msgs) != 2 || msgs[0].Text() != question || msgs[1].Text() != "answer" {
				t.Fatal("recovery changed committed history", err)
			}
		})
	}
}

func TestChatOutputRecoveryStopsAtPublicationBoundOrOtherError(t *testing.T) {
	model, err := provider.NewOpenAIChat(provider.Config{Endpoint: "http://example.invalid", Model: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		kind     wire.ChunkKind
		text     string
		err      error
		attempts int
	}{
		{"over bound", wire.ChunkReasoning, "12345", codec.ErrEmptyOutputLimit, 1},
		{"visible output", wire.ChunkText, "x", codec.ErrEmptyOutputLimit, 1},
		{"mixed failure", wire.ChunkReasoning, "x", errors.Join(codec.ErrEmptyOutputLimit, errors.New("read failed")), 1},
		{"repeated limits exhaust attempt budget", wire.ChunkReasoning, "x", codec.ErrEmptyOutputLimit, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts, delivered := 0, 0
			err := (outputLimitRecovery{maxResponseBytes: 4}).WrapModel(t.Context(), abi.RuntimeContext{InvocationModel: model}, abi.ModelRequest{}, func(wire.StreamChunk) error { delivered++; return nil }, func(_ context.Context, _ abi.RuntimeContext, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				attempts++
				if err := emit(wire.StreamChunk{Kind: tc.kind, Text: tc.text}); err != nil {
					return err
				}
				return tc.err
			})
			if !errors.Is(err, codec.ErrEmptyOutputLimit) || attempts != tc.attempts || delivered != 1 {
				t.Fatal(err, attempts, delivered)
			}
		})
	}
}

func TestChatOutputRecoveryHonorsCancellationAndCallbackErrors(t *testing.T) {
	model, err := provider.NewOpenAIChat(provider.Config{Endpoint: "http://example.invalid", Model: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{"cancel", "usage subscriber", "reasoning subscriber", "opaque override"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			want := errors.New("subscriber failed")
			request := abi.ModelRequest{}
			if tc == "opaque override" {
				request.Config.ExtraBody = json.RawMessage(`{"tools":[]}`)
			}
			err := (outputLimitRecovery{}).WrapModel(ctx, abi.RuntimeContext{InvocationModel: model}, request, func(c wire.StreamChunk) error {
				if tc == "usage subscriber" && c.Kind == wire.ChunkUsage || tc == "reasoning subscriber" && c.Kind == wire.ChunkReasoning {
					return want
				}
				return nil
			}, func(_ context.Context, _ abi.RuntimeContext, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				calls++
				if err := emit(wire.StreamChunk{Kind: wire.ChunkReasoning, Text: "thinking"}); err != nil {
					return err
				}
				switch tc {
				case "cancel":
					cancel()
					return context.Canceled
				case "usage subscriber":
					if calls == 2 {
						return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "stop"})
					}
					if err := emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{InputTokens: 1}}); err != nil {
						return err
					}
				case "reasoning subscriber":
					return emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "answer"})
				}
				return codec.ErrEmptyOutputLimit
			})
			wantCalls := 1
			if tc == "usage subscriber" {
				wantCalls = 2 // The prior receipt is delivered when the continuation publishes.
			}
			if calls != wantCalls {
				t.Fatal("unexpected replay", calls)
			}
			switch tc {
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case "opaque override":
				if !errors.Is(err, codec.ErrEmptyOutputLimit) {
					t.Fatal(err)
				}
			default:
				if !errors.Is(err, want) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestChatPartialLimitKeepsPrefixAndOnlyExecutesConfirmedTools(t *testing.T) {
	var requests atomic.Int32
	var prefix []json.RawMessage
	var tools json.RawMessage
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []json.RawMessage
			Tools    json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		event := func(data string) { fmt.Fprintf(w, "data: %s\n\n", data) }
		switch requests.Add(1) {
		case 1:
			event(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"confirmed","type":"function","function":{"name":"demo_echo","arguments":"{\"text\":\"saved\"}"}}]},"finish_reason":"tool_calls"}]}`)
		case 2:
			event(`{"choices":[{"delta":{"reasoning_content":"r"},"finish_reason":"length"}]}`)
			event(`{"usage":{"completion_tokens":1024}}`)
		case 3:
			prefix, tools = req.Messages, req.Tools
			event(`{"choices":[{"delta":{"content":"First. "}}]}`)
			event(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"discarded","type":"function","function":{"name":"demo_echo","arguments":"{\"text\":"}}]},"finish_reason":"length"}]}`)
			event(`{"usage":{"completion_tokens":1024}}`)
		case 4:
			if len(req.Messages) != len(prefix)+2 || !reflect.DeepEqual(req.Messages[:len(prefix)], prefix) || !reflect.DeepEqual(req.Tools, tools) {
				t.Error("continuation changed prior messages or tools")
			}
			var draft struct{ Role, Content string }
			if err := json.Unmarshal(req.Messages[len(req.Messages)-2], &draft); err != nil || draft.Role != "assistant" || draft.Content != "First. " {
				t.Error("missing assistant draft", draft)
			}
			var followup struct{ Role, Content string }
			if err := json.Unmarshal(req.Messages[len(req.Messages)-1], &followup); err != nil || followup.Role != "user" {
				t.Error("missing continuation message", err)
				return
			}
			if !strings.Contains(followup.Content, "No tool call from the truncated response ran") || !strings.Contains(followup.Content, "one small, complete step") {
				t.Error("missing recovery guidance for the unexecuted call", followup)
			}
			prefix = req.Messages
			event(`{"choices":[{"delta":{"content":"Second. "},"finish_reason":"length"}]}`)
			event(`{"usage":{"completion_tokens":1024}}`)
		case 5:
			if len(req.Messages) != len(prefix)+2 || !reflect.DeepEqual(req.Messages[:len(prefix)], prefix) || !reflect.DeepEqual(req.Tools, tools) {
				t.Error("successive continuation lost the previous prefix")
			}
			event(`{"choices":[{"delta":{"reasoning_content":"r"}}]}`)
			event(`{"choices":[{"delta":{"content":"Done."},"finish_reason":"stop"}]}`)
			event(`{"usage":{"completion_tokens":3}}`)
		default:
			t.Error("unexpected extra request")
		}
		event("[DONE]")
	}))
	defer server.Close()
	model, err := provider.NewOpenAIChat(provider.Config{Endpoint: server.URL, Model: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	log := core.NewMemorySession("partial")
	admission := &outputLimitAdmission{}
	agent, err := NewBuilder(model, log).Workspace(t.TempDir()).Tool(echoTool{}).Middleware(admission).Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var answer strings.Builder
	var completed int
	var usage []uint64
	err = agent.Run(t.Context(), []wire.Message{wire.TextMessage(wire.RoleUser, "Start.")}, func(e abi.Event) error {
		switch e.Kind {
		case abi.EventTextDelta:
			answer.WriteString(e.Text)
		case abi.EventToolCompleted:
			completed++
		case abi.EventUsage:
			usage = append(usage, e.Usage.OutputTokens)
		}
		return nil
	})
	if err != nil || requests.Load() != 5 || admission.calls != 5 || completed != 1 || answer.String() != "First. Second. Done." || !reflect.DeepEqual(usage, []uint64{1024, 1024, 1024, 3}) {
		t.Fatalf("err=%v requests=%d admissions=%d completed=%d answer=%q usage=%v", err, requests.Load(), admission.calls, completed, answer.String(), usage)
	}
	msgs, err := log.Messages(t.Context())
	if err != nil || len(msgs) != 4 || msgs[3].Text() != "First. Second. Done." {
		t.Fatal(msgs, err)
	}
}

func TestToolOnlyCutoffStopsAtAttemptBudget(t *testing.T) {
	model, err := provider.NewOpenAIChat(provider.Config{Endpoint: "https://example.invalid", Model: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	request := abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "Save it.")}}
	err = (outputLimitRecovery{}).WrapModel(t.Context(), abi.RuntimeContext{InvocationModel: model}, request, func(c wire.StreamChunk) error {
		t.Fatalf("unexpected published chunk from unconfirmed call: %v", c.Kind)
		return nil
	}, func(_ context.Context, _ abi.RuntimeContext, r abi.ModelRequest, _ func(wire.StreamChunk) error) error {
		calls++
		if calls == 2 && (len(r.Messages) != 2 || r.Messages[0].Text() != "Save it." || r.Messages[1].Role != wire.RoleUser) {
			t.Fatal("replacement changed prefix or fabricated an assistant turn")
		}
		return codec.ErrPartialOutputLimit
	})
	if !errors.Is(err, codec.ErrPartialOutputLimit) || calls != 4 {
		t.Fatalf("error=%v calls=%d", err, calls)
	}
}
