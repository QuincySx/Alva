package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/llm/codec"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestGeminiRawTransportSelectsActualOperation(t *testing.T) {
	for _, configured := range []string{":generateContent", ":streamGenerateContent"} {
		t.Run(configured, func(t *testing.T) {
			var calls []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Goog-Api-Key") != "explicit-private" || r.Header.Get("Authorization") != "" {
					t.Error("wrong native authentication")
				}
				calls = append(calls, r.URL.RequestURI())
				if strings.HasSuffix(r.URL.Path, ":streamGenerateContent") {
					if r.URL.RawQuery != "alt=sse" || r.Header.Get("Accept") != "text/event-stream" {
						t.Error("wrong stream mode")
					}
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, "data: {\"candidates\":[{\"index\":0,\"finishReason\":\"STOP\"}]}\n\n")
				} else {
					if r.URL.RawQuery != "" || r.Header.Get("Accept") != "application/json" {
						t.Error("wrong complete mode")
					}
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"candidates":[{"index":0,"finishReason":"STOP"}]}`)
				}
			}))
			defer server.Close()
			transport, err := BuildTransport(GeminiKind, Config{Endpoint: server.URL + "/v1beta/models/actual" + configured, Model: "actual", APIKey: "explicit-private"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = transport.CompleteRaw(context.Background(), json.RawMessage(`{"contents":[]}`)); err != nil {
				t.Fatal(err)
			}
			if err = transport.StreamRaw(context.Background(), json.RawMessage(`{"contents":[]}`), func(codec.Event) (bool, error) { return true, nil }); err != nil {
				t.Fatal(err)
			}
			if len(calls) != 2 || calls[0] != "/v1beta/models/actual:generateContent" || calls[1] != "/v1beta/models/actual:streamGenerateContent?alt=sse" {
				t.Fatalf("operations changed authority/model: %#v", calls)
			}
		})
	}
}
func TestGeminiOperationPreservesEscapedModelSegment(t *testing.T) {
	for _, segment := range []string{"vendor%2Fmodel", "vendor%2fmodel", "model%25variant", "model%20variant"} {
		t.Run(segment, func(t *testing.T) {
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.RequestURI())
				if r.URL.Query().Get("alt") == "sse" {
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, "data: {\"candidates\":[{\"index\":0,\"finishReason\":\"STOP\"}]}\n\n")
				} else {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"candidates":[{"index":0,"finishReason":"STOP"}]}`)
				}
			}))
			defer server.Close()
			transport, err := BuildTransport(GeminiKind, Config{Endpoint: server.URL + "/v1beta/models/" + segment + ":generateContent", Model: "explicit-model", APIKey: "synthetic-only"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = transport.CompleteRaw(t.Context(), json.RawMessage(`{"contents":[]}`)); err != nil {
				t.Fatal(err)
			}
			if err = transport.StreamRaw(t.Context(), json.RawMessage(`{"contents":[]}`), func(codec.Event) (bool, error) { return true, nil }); err != nil {
				t.Fatal(err)
			}
			if len(paths) != 2 || paths[0] != "/v1beta/models/"+segment+":generateContent" || paths[1] != "/v1beta/models/"+segment+":streamGenerateContent?alt=sse" {
				t.Fatal("operation rewrote exact model path", paths)
			}
		})
	}
}

func TestRawCompletionRejectsArrayWrongTypeAndOversize(t *testing.T) {
	for _, fixture := range []struct{ name, kind, body string }{{"array", "application/json", `[]`}, {"wrong type", "text/plain", `{}`}, {"oversize", "application/json", `{"x":"` + strings.Repeat("x", responseLimit) + `"}`}} {
		t.Run(fixture.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", fixture.kind)
				io.WriteString(w, fixture.body)
			}))
			defer server.Close()
			transport, _ := BuildTransport(OpenAIChatKind, Config{Endpoint: server.URL, Model: "actual"})
			if _, err := transport.CompleteRaw(context.Background(), json.RawMessage(`{}`)); err == nil {
				t.Fatal("invalid native completion accepted")
			}
		})
	}
}
func TestRawStreamDoneDoesNotEraseCallbackOrAlreadyObservedReadFailure(t *testing.T) {
	callbackErr := errors.New("consumer unavailable")
	if err := readSSE(context.Background(), strings.NewReader("data: {}\n\n"), 1024, func(codec.Event) (bool, error) { return true, errors.Join(context.Canceled, callbackErr) }); !errors.Is(err, callbackErr) || !errors.Is(err, context.Canceled) {
		t.Fatal("terminal erased callback error", err)
	}
	readErr := errors.New("underlying read unavailable")
	reader := &lastReadFailure{data: []byte("data: {}\n\n"), err: readErr}
	if err := readSSE(context.Background(), reader, 1024, func(codec.Event) (bool, error) { return true, nil }); !errors.Is(err, readErr) {
		t.Fatal("terminal erased real read failure", err)
	}
}

type lastReadFailure struct {
	data []byte
	err  error
}

func (r *lastReadFailure) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	if len(r.data) == 0 {
		return n, r.err
	}
	return n, nil
}
func TestSSECountsExactRawCRLFBytesAndAcceptsStandaloneCR(t *testing.T) {
	frames := 0
	if err := readSSE(context.Background(), strings.NewReader("data: {}\r\rdata: {}\r\n\r\n"), 1024, func(codec.Event) (bool, error) { frames++; return false, nil }); err != nil || frames != 2 {
		t.Fatalf("CR framing failed: %d %v", frames, err)
	}
	stop := "data: {\"candidates\":[{\"index\":0,\"finishReason\":\"STOP\"}]}\r\n\r\n"
	oversize := stop + strings.Repeat(":\r\n", responseLimit/3+1)
	if err := readSSE(context.Background(), strings.NewReader(oversize), 1024, func(codec.Event) (bool, error) { return false, nil }); err == nil || !strings.Contains(err.Error(), "8 MiB") {
		t.Fatal("CRLF oversized tail accepted", err)
	}
	if err := readSSE(context.Background(), strings.NewReader("data: {}\n"), 1024, func(codec.Event) (bool, error) { t.Fatal("incomplete frame dispatched"); return true, nil }); err == nil {
		t.Fatal("unterminated frame accepted")
	}
}

func TestProviderRejectsCaseAliasedCredentialHeaders(t *testing.T) {
	_, err := BuildTransport(OpenAIChatKind, Config{Endpoint: "https://fixture.invalid/v1/chat/completions", Model: "fixture", Headers: map[string]string{"Authorization": "Bearer first", "authorization": "Bearer second"}})
	if err == nil {
		t.Fatal("ambiguous credential header accepted; map iteration can choose a different credential")
	}
}

func TestDefaultProviderDoesNotUseAmbientProxy(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	original := http.DefaultTransport
	fixtureTransport := server.Client().Transport.(*http.Transport).Clone()
	var proxyCalls atomic.Int32
	fixtureTransport.Proxy = func(*http.Request) (*url.URL, error) { proxyCalls.Add(1); return nil, nil }
	fixtureTransport.DialContext = func(ctx context.Context, _ string, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}
	http.DefaultTransport = fixtureTransport
	defer func() { http.DefaultTransport = original; fixtureTransport.CloseIdleConnections() }()
	for _, client := range []*http.Client{nil, {Timeout: time.Minute}} {
		transport, err := BuildTransport(OpenAIChatKind, Config{Endpoint: "https://example.com/v1/chat/completions", Model: "fixture", HTTPClient: client})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := transport.CompleteRaw(t.Context(), json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		if proxyCalls.Load() != 0 {
			t.Fatal("default request consulted an ambient proxy instead of explicit transport", proxyCalls.Load())
		}
		transport.client.CloseIdleConnections()
	}
}

// Plain HTTP is allowed for non-loopback hosts (LAN and self-hosted gateways);
// the remaining endpoint rules still reject queries, fragments and non-HTTP(S).
func TestTransportAcceptsRemoteHTTPButKeepsEndpointRules(t *testing.T) {
	for _, endpoint := range []string{"http://192.168.1.20:8000/v1/chat/completions", "http://gateway.lan/v1/chat/completions"} {
		if _, err := BuildTransport(OpenAIChatKind, Config{Endpoint: endpoint, Model: "actual"}); err != nil {
			t.Fatal("remote HTTP endpoint rejected", endpoint, err)
		}
	}
	for _, endpoint := range []string{"http://gateway.lan/v1/chat/completions?key=1", "http://gateway.lan/v1/chat/completions#part", "ftp://gateway.lan/v1/chat/completions"} {
		if _, err := BuildTransport(OpenAIChatKind, Config{Endpoint: endpoint, Model: "actual"}); err == nil {
			t.Fatal("endpoint rule no longer enforced", endpoint)
		}
	}
}

type chunkedReader struct {
	chunks []string
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	if n < len(r.chunks[0]) {
		r.chunks[0] = r.chunks[0][n:]
	} else {
		r.chunks = r.chunks[1:]
	}
	return n, nil
}

func TestSSEReadSliceSplitCRLFLongLinesAndExactLimit(t *testing.T) {
	// Split CRLF across reads and lines exceeding bufio's 4096 buffer.
	longText := strings.Repeat("a", 5000)
	reader := &chunkedReader{chunks: []string{
		"data: " + longText + "\r",
		"\n\r",
		"\ndata: tail\r",
		"data: more\r\r",
	}}
	var events []string
	if err := readSSE(context.Background(), reader, 8192, func(e codec.Event) (bool, error) {
		events = append(events, string(e.Data))
		return false, nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0] != longText || events[1] != "tail\nmore" {
		t.Fatalf("split CRLF/long SSE framing mismatch: %#v", events)
	}
	exact := strings.Repeat("x", 16)
	if err := readSSE(context.Background(), strings.NewReader("data: "+exact[6:]+"\n\n"), 16, func(codec.Event) (bool, error) { return false, nil }); err != nil {
		t.Fatalf("exact limit line rejected: %v", err)
	}
	if err := readSSE(context.Background(), strings.NewReader(strings.Repeat("x", 17)+"\n\n"), 16, func(codec.Event) (bool, error) { return false, nil }); err == nil {
		t.Fatal("over-limit line accepted")
	}
}

func TestTransportDefaultUserAgentAndSessionCacheKey(t *testing.T) {
	var gotUA, gotSession string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotSession = r.Header.Get("X-Session-Id")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	model, err := NewOpenAIChat(Config{
		Endpoint: server.URL,
		Model:    "deepseek-v4.1-flash",
		Headers:  map[string]string{"X-Session-ID": "sess-xyz"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.Stream(t.Context(), abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "hi")}}, func(wire.StreamChunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if gotUA != "Alva" {
		t.Fatalf("default User-Agent = %q, want Alva", gotUA)
	}
	if gotSession != "sess-xyz" {
		t.Fatalf("X-Session-ID = %q, want sess-xyz", gotSession)
	}
	if gotBody["prompt_cache_key"] != "sess-xyz" {
		t.Fatalf("prompt_cache_key = %#v, want sess-xyz", gotBody["prompt_cache_key"])
	}
	if _, hasMax := gotBody["max_tokens"]; hasMax {
		t.Fatalf("unset chat max_tokens should be omitted, got %#v", gotBody["max_tokens"])
	}
}

func TestTransportExtraBodyMergesWithoutClobberingCoreFields(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	model, err := NewOpenAIChat(Config{
		Endpoint: server.URL,
		Model:    "anthropic/claude-sonnet-4",
		ExtraBody: map[string]any{
			"model":    "must-not-override",
			"provider": map[string]any{"zdr": true, "sort": "price", "order": []string{"Anthropic"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := model.Stream(t.Context(), abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "hi")}}, func(wire.StreamChunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if gotBody["model"] != "anthropic/claude-sonnet-4" {
		t.Fatalf("ExtraBody clobbered model: %#v", gotBody["model"])
	}
	prov, ok := gotBody["provider"].(map[string]any)
	if !ok || prov["zdr"] != true || prov["sort"] != "price" {
		t.Fatalf("provider routing missing from request body: %#v", gotBody["provider"])
	}
}
