package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestBuildTransportExplicitProxyRoutingAndValidation(t *testing.T) {
	var proxyHits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-proxy\",\"choices\":[{\"delta\":{\"content\":\"via-proxy\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer proxy.Close()

	// Reject bad proxy URLs cleanly.
	for _, bad := range []string{
		"ftp://127.0.0.1:7890",
		"http://user:pass@127.0.0.1:7890",
		"http://127.0.0.1:7890?a=1",
		"http://127.0.0.1:7890/path",
		"not-a-url",
	} {
		if _, err := BuildTransport(OpenAIChatKind, Config{
			Endpoint: "http://example.invalid/v1/chat/completions",
			Model:    "gpt-test",
			ProxyURL: bad,
		}); err == nil {
			t.Fatalf("expected error for invalid ProxyURL %q", bad)
		}
	}

	// Accept valid socks5/socks5h URLs at validation time.
	for _, valid := range []string{"socks5://127.0.0.1:7891", "socks5h://127.0.0.1:7891", "https://proxy.example:8443"} {
		if _, err := BuildTransport(OpenAIChatKind, Config{
			Endpoint: "https://example.invalid/v1/chat/completions",
			Model:    "gpt-test",
			ProxyURL: valid,
		}); err != nil {
			t.Fatalf("expected valid ProxyURL %q to succeed, got %v", valid, err)
		}
	}

	// Verify requests actually traverse the explicit HTTP proxy.
	model, err := Build(OpenAIChatKind, Config{
		Endpoint: "http://upstream.invalid/v1/chat/completions",
		Model:    "gpt-test",
		ProxyURL: proxy.URL,
	})
	if err != nil {
		t.Fatalf("Build with proxy: %v", err)
	}
	var text strings.Builder
	err = model.Stream(context.Background(), abi.ModelRequest{
		Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "ping")},
	}, func(chunk wire.StreamChunk) error {
		text.WriteString(chunk.Text)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream via proxy: %v", err)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected 1 proxy hit, got %d", proxyHits.Load())
	}
	if text.String() != "via-proxy" {
		t.Fatalf("unexpected response text %q", text.String())
	}
}
