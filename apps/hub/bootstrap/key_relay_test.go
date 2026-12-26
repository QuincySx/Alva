package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/llm/provider"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const relayStream = "data: {\"id\":\"r\",\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"first\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"r\",\"choices\":[{\"delta\":{\"content\":\" second\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"r\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"

// relayServer answers each key with the configured HTTP status (200 streams text)
// and records the keys in arrival order.
type relayServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string
}

func newRelayServer(t *testing.T, statuses map[string]int) *relayServer {
	t.Helper()
	s := &relayServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		s.mu.Lock()
		s.seen = append(s.seen, key)
		s.mu.Unlock()
		if status := statuses[key]; status != 0 && status != 200 {
			http.Error(w, "synthetic rejection", status)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(relayStream))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *relayServer) keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

func relayModel(t *testing.T, s *relayServer, keys ...string) abi.LanguageModel {
	t.Helper()
	model, err := buildKeyRelay(provider.OpenAIChatKind, provider.Config{Endpoint: s.URL + "/v1/chat/completions", Model: "relay-model", APIKey: keys[0]}, keys[1:])
	if err != nil {
		t.Fatal(err)
	}
	return model
}

func relayRun(ctx context.Context, model abi.LanguageModel) (text string, err error) {
	err = model.Stream(ctx, abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "hi")}}, func(chunk wire.StreamChunk) error {
		text += chunk.Text
		return nil
	})
	return text, err
}

func joined(keys []string) string { return strings.Join(keys, ",") }

func TestKeyRelaySwitchesOnlyForRateLimitCredentialAndPayment(t *testing.T) {
	t.Parallel()
	for _, status := range []int{429, 401, 403, 402} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			s := newRelayServer(t, map[string]int{"k1": status})
			text, err := relayRun(t.Context(), relayModel(t, s, "k1", "k2", "k3"))
			if err != nil || text != "first second" {
				t.Fatalf("relay did not reach the second key: %q %v", text, err)
			}
			if joined(s.keys()) != "k1,k2" {
				t.Fatalf("request order %v", s.keys())
			}
		})
	}
	for _, status := range []int{500, 400, 404, 503} {
		t.Run(http.StatusText(status)+" stays", func(t *testing.T) {
			s := newRelayServer(t, map[string]int{"k1": status})
			if _, err := relayRun(t.Context(), relayModel(t, s, "k1", "k2")); err == nil {
				t.Fatal("rejection was swallowed")
			}
			if joined(s.keys()) != "k1" {
				t.Fatalf("a non-relayable rejection switched keys: %v", s.keys())
			}
		})
	}
}

func TestKeyRelayRelaysThroughSeveralKeysAndStartsEveryCallAtTheFirst(t *testing.T) {
	t.Parallel()
	s := newRelayServer(t, map[string]int{"k1": 429, "k2": 401})
	model := relayModel(t, s, "k1", "k2", "k3")
	for call := 0; call < 2; call++ {
		if text, err := relayRun(t.Context(), model); err != nil || text != "first second" {
			t.Fatalf("call %d: %q %v", call, text, err)
		}
	}
	if joined(s.keys()) != "k1,k2,k3,k1,k2,k3" {
		t.Fatalf("every call must start from the first key with no memory: %v", s.keys())
	}
}

func TestKeyRelayReturnsTheLastErrorWhenEveryKeyFails(t *testing.T) {
	t.Parallel()
	s := newRelayServer(t, map[string]int{"k1": 429, "k2": 401, "k3": 402})
	_, err := relayRun(t.Context(), relayModel(t, s, "k1", "k2", "k3"))
	var failure *agentabi.ProviderError
	if !errors.As(err, &failure) || failure.StatusCode == nil || *failure.StatusCode != 402 {
		t.Fatalf("want the last key's error (402), got %v", err)
	}
	if joined(s.keys()) != "k1,k2,k3" {
		t.Fatal(s.keys())
	}
}

func TestKeyRelayStopsPromptlyOnCancellation(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var seen []string
	started, release := make(chan struct{}, 1), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	model, err := buildKeyRelay(provider.OpenAIChatKind, provider.Config{Endpoint: server.URL + "/v1/chat/completions", Model: "m", APIKey: "k1"}, []string{"k2"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := relayRun(ctx, model); done <- err }()
	<-started
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled call succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation did not return promptly")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("cancellation still reached another key: %v", seen)
	}
}

func TestKeyRelayWithoutFallbackKeysIsThePlainProvider(t *testing.T) {
	t.Parallel()
	model, err := provider.Build(provider.OpenAIChatKind, provider.Config{Endpoint: "http://127.0.0.1:1/v1/chat/completions", Model: "m", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	relayed, err := buildKeyRelay(provider.OpenAIChatKind, provider.Config{Endpoint: "http://127.0.0.1:1/v1/chat/completions", Model: "m", APIKey: "k"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, wrapped := relayed.(*keyRelayModel); wrapped || relayed == nil || model == nil {
		t.Fatal("a single key must not be wrapped")
	}
}

// scriptedModel emits chunks then returns err; calls counts invocations.
type scriptedModel struct {
	chunks int
	err    error
	calls  *int
}

func (m scriptedModel) Stream(ctx context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	*m.calls++
	for i := 0; i < m.chunks; i++ {
		if err := emit(wire.StreamChunk{Text: "x"}); err != nil {
			return err
		}
	}
	return m.err
}

func rateLimited() error {
	return &agentabi.ProviderError{Kind: agentabi.ProviderRateLimited, Message: "limited", Retryable: true}
}

func TestKeyRelayNeverSwitchesAfterOutputWasDelivered(t *testing.T) {
	t.Parallel()
	var first, second int
	model := &keyRelayModel{models: []abi.LanguageModel{
		scriptedModel{chunks: 1, err: rateLimited(), calls: &first},
		scriptedModel{chunks: 1, calls: &second},
	}}
	var delivered int
	err := model.Stream(t.Context(), abi.ModelRequest{}, func(wire.StreamChunk) error { delivered++; return nil })
	if err == nil || first != 1 || second != 0 || delivered != 1 {
		t.Fatalf("a relayable error after delivered output switched keys: err=%v first=%d second=%d delivered=%d", err, first, second, delivered)
	}
	// The same error before any output does switch.
	first, second, delivered = 0, 0, 0
	model.models[0] = scriptedModel{chunks: 0, err: rateLimited(), calls: &first}
	err = model.Stream(t.Context(), abi.ModelRequest{}, func(wire.StreamChunk) error { delivered++; return nil })
	if err != nil || first != 1 || second != 1 || delivered != 1 {
		t.Fatalf("an undelivered relayable error did not switch: err=%v first=%d second=%d", err, first, second)
	}
}

func TestKeyRelayWithCooldownRotatesAroundRateLimitedAndOverloadedKeys(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	statuses := map[string]int{"k1": http.StatusTooManyRequests}
	retryAfters := map[string]string{"k1": "30"}
	var seen []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		seen = append(seen, key)
		status := statuses[key]
		ra := retryAfters[key]
		mu.Unlock()
		if status != 0 && status != http.StatusOK {
			if ra != "" {
				w.Header().Set("Retry-After", ra)
			}
			http.Error(w, "synthetic throttle", status)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(relayStream))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	tracker := product.NewCooldownTrackerWithClock(func() time.Time { return now })
	model, err := buildKeyRelayWithCooldown(
		provider.OpenAIChatKind,
		provider.Config{Endpoint: srv.URL + "/v1/chat/completions", Model: "relay-model", APIKey: "k1"},
		[]string{"k2", "k3"},
		"conn-cooldown-1",
		tracker,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Call 1: k1 returns 429 Retry-After: 30 -> relays to k2 (200) and records cooldown on key 0.
	if text, err := relayRun(t.Context(), model); err != nil || text != "first second" {
		t.Fatalf("call 1 failed: %q %v", text, err)
	}
	if !tracker.IsCoolingDown("conn-cooldown-1", 0) || tracker.IsCoolingDown("conn-cooldown-1", 1) {
		t.Fatalf("expected only key 0 cooling down: %+v", tracker.CoolingKeys())
	}

	// Call 2: skips cooling k1 and goes directly to k2 without hammering k1.
	if text, err := relayRun(t.Context(), model); err != nil || text != "first second" {
		t.Fatalf("call 2 failed: %q %v", text, err)
	}

	// Call 3: k2 returns HTTP 529 (Overloaded) -> relays to k3 (200) and cools key 1.
	mu.Lock()
	statuses["k2"] = statusOverloaded
	retryAfters["k2"] = "20"
	mu.Unlock()
	if text, err := relayRun(t.Context(), model); err != nil || text != "first second" {
		t.Fatalf("call 3 failed: %q %v", text, err)
	}

	// Call 4: goes directly to k3 without hitting cooling k1 or k2.
	if text, err := relayRun(t.Context(), model); err != nil || text != "first second" {
		t.Fatalf("call 4 failed: %q %v", text, err)
	}

	mu.Lock()
	gotSeen := strings.Join(seen, ",")
	mu.Unlock()
	if gotSeen != "k1,k2,k2,k2,k3,k3" {
		t.Fatalf("key request order hammered cooling keys: got %q, want %q", gotSeen, "k1,k2,k2,k2,k3,k3")
	}

	// CooldownTracker state must never store or leak raw API keys.
	for _, entry := range tracker.CoolingKeys() {
		if strings.Contains(entry.ConnectionID, "k1") || strings.Contains(entry.ConnectionID, "k2") || strings.Contains(entry.ConnectionID, "k3") {
			t.Fatalf("cooldown entry leaked key material: %+v", entry)
		}
	}

	// Call 5: k3 also returns 429 (Retry-After: 5s, shortest) -> all 3 cooling.
	mu.Lock()
	statuses["k3"] = http.StatusTooManyRequests
	retryAfters["k3"] = "5"
	seen = nil
	mu.Unlock()
	if _, err := relayRun(t.Context(), model); err == nil {
		t.Fatal("expected error when all keys rate-limited")
	}
	// Next call while all 3 keys are cooling tries only soonest-expiring k3 once.
	mu.Lock()
	seen = nil
	mu.Unlock()
	if _, err := relayRun(t.Context(), model); err == nil {
		t.Fatal("expected error while all keys cooling")
	}
	mu.Lock()
	gotAllCooling := strings.Join(seen, ",")
	mu.Unlock()
	if gotAllCooling != "k3" {
		t.Fatalf("all-cooling call tried %q, want soonest-expiring key k3 only", gotAllCooling)
	}
}
