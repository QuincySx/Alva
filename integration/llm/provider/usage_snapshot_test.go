package provider

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestCumulativeStreamUsage(t *testing.T) {
	const prompt = `{"choices":[],"usage":{"prompt_tokens":5100,"completion_tokens":0}}`
	const last = `{"choices":[],"usage":{"prompt_tokens":5100,"completion_tokens":115,"total_tokens":5215,"prompt_tokens_details":{"cached_tokens":0},"completion_tokens_details":{"reasoning_tokens":46}}}`
	const reply = `{"choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`
	const partial = `{"choices":[{"index":0,"delta":{"content":"cut"},"finish_reason":"length"}]}`
	rejected := errors.New("consumer stopped")
	for _, tc := range []struct {
		name string
		tail []string
		stop wire.ChunkKind
	}{
		{"completed", []string{reply, last, last, "[DONE]"}, ""},
		{"truncated", []string{reply, last}, ""},
		{"length", []string{partial, last, last, "[DONE]"}, ""},
		{"reject usage", []string{reply, last, "[DONE]"}, wire.ChunkUsage},
		{"reject text", []string{reply, last, "[DONE]"}, wire.ChunkText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				for range 23 {
					fmt.Fprintf(w, "data: %s\n\n", prompt)
				}
				for _, line := range tc.tail {
					fmt.Fprintf(w, "data: %s\n\n", line)
				}
			}))
			defer server.Close()
			model, err := NewOpenAIChat(Config{Endpoint: server.URL, Model: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			req := abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "test")}}
			for range 2 {
				var usage []wire.Usage
				var finished, stopped bool
				err := model.Stream(t.Context(), req, func(c wire.StreamChunk) error {
					if finished || stopped {
						t.Fatal("callback after completion or rejection")
					}
					if c.Usage != nil {
						usage = append(usage, *c.Usage)
					}
					finished = c.Kind == wire.ChunkFinish
					if c.Kind == tc.stop {
						stopped = true
						return rejected
					}
					return nil
				})
				if (err == nil) != (tc.name == "completed") || finished != (err == nil) || tc.stop != "" && !errors.Is(err, rejected) {
					t.Fatalf("finished %t, error %v", finished, err)
				}
				if tc.stop == wire.ChunkText {
					if len(usage) != 0 {
						t.Fatalf("usage sent before final snapshot, got %d", len(usage))
					}
					continue
				}
				if len(usage) != 1 {
					t.Fatalf("got %d usage events for one request", len(usage))
				}
				u := usage[0]
				if u.InputTokens != 5100 || u.OutputTokens != 115 || u.TotalTokens != 5215 || u.ReasoningTokens != 46 || u.CachedInputTokens == nil || *u.CachedInputTokens != 0 {
					t.Fatalf("final usage %+v", u)
				}
			}
		})
	}
}

func TestGeminiModelReportsOneCorrectedUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, cacheFixture(GeminiKind, `"cachedContentTokenCount":1`))
		fmt.Fprint(w, "data: {\"usageMetadata\":{\"cachedContentTokenCount\":0}}\n\n")
	}))
	defer server.Close()
	model, err := newModel(GeminiKind, Config{Endpoint: server.URL + "/v1beta/models/fixture", Model: "fixture", APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	var usages []wire.Usage
	var finished bool
	req := abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "test")}}
	err = model.Stream(t.Context(), req, func(c wire.StreamChunk) error {
		if finished {
			t.Fatal("chunk after finish")
		}
		finished = c.Kind == wire.ChunkFinish
		if c.Usage != nil {
			usages = append(usages, *c.Usage)
		}
		return nil
	})
	if err != nil || !finished || len(usages) != 1 || usages[0].InputTokens != 1 || usages[0].OutputTokens != 1 ||
		usages[0].CachedInputTokens == nil || *usages[0].CachedInputTokens != 0 {
		t.Fatalf("usage=%+v, finish=%v, err=%v", usages, finished, err)
	}
}
