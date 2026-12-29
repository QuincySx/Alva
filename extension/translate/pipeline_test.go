package translate

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBuildBoundedContextEnforcesTurnAndCharCeilingsAndStripsCode(t *testing.T) {
	turns := []ContextTurn{
		{Role: "user", Text: "很早之前的无关消息1"},
		{Role: "assistant", Text: "很早之前的无关回复1"},
		{Role: "user", Text: "帮我检查 `directSupervisor` 的网卡重连逻辑"},
		{Role: "assistant", Text: "已检查，核心代码：\n```go\n" + strings.Repeat("func veryLongCode() {}\n", 100) + "```\n问题出在 reconcile。"},
		{Role: "user", Text: "把那个超时改短一点"},
	}

	got := BuildBoundedContext(turns, ContextBudget{MaxTurns: 2, MaxChars: 400})
	if strings.Contains(got, "很早之前") {
		t.Fatalf("old turns outside MaxTurns should be excluded: %q", got)
	}
	if strings.Contains(got, "veryLongCode") {
		t.Fatalf("fenced code blocks must be collapsed to [code]: %q", got)
	}
	if !strings.Contains(got, "[code]") || !strings.Contains(got, "把那个超时改短一点") {
		t.Fatalf("expected recent context with collapsed code marker, got %q", got)
	}
	if len([]rune(got)) > 410 {
		t.Fatalf("context exceeded budget: %d runes", len([]rune(got)))
	}

	// Hard ceiling clamp: requesting 100 turns / 999999 chars must clamp to MaxContextTurns / MaxContextChars.
	norm := (ContextBudget{MaxTurns: 100, MaxChars: 999999}).Normalized()
	if norm.MaxTurns != MaxContextTurns || norm.MaxChars != MaxContextChars {
		t.Fatalf("Normalized did not clamp ceilings: %+v", norm)
	}
	// Negative MaxTurns explicitly disables context.
	if out := BuildBoundedContext(turns, ContextBudget{MaxTurns: -1}); out != "" {
		t.Fatalf("disabled context should be empty, got %q", out)
	}
}

type recordingBackend struct {
	calls atomic.Int32
	last  Request
	fn    func(Request) string
}

func (b *recordingBackend) Translate(_ context.Context, req Request) (string, error) {
	b.calls.Add(1)
	b.last = req
	return b.fn(req), nil
}

func TestProcessInputCombinesTranslateAndPromptEnhanceInSingleCallWithBoundedContext(t *testing.T) {
	backend := &recordingBackend{
		fn: func(req Request) string {
			return "Clarified English: " + req.Text
		},
	}
	tr := &Translator{
		Backend: backend,
		Cache:   NewCache("", 32),
	}
	history := []ContextTurn{
		{Role: "user", Text: "正在修改 `route_watch.go`"},
		{Role: "assistant", Text: "已添加 directSupervisor"},
	}

	out, changed, err := tr.ProcessInput(t.Context(), "把它的间隔改成 3 秒，动 `route_watch.go`", AssistOptions{
		Translate:     true,
		PromptEnhance: true,
		Context:       history,
		Budget:        ContextBudget{MaxTurns: 2, MaxChars: 800},
	})
	if err != nil || !changed {
		t.Fatalf("ProcessInput: (%q, %v, %v)", out, changed, err)
	}
	if backend.calls.Load() != 1 {
		t.Fatalf("expected 1 combined backend call, got %d", backend.calls.Load())
	}
	if backend.last.Direction != Direction(ModeTranslateEnhance) {
		t.Fatalf("direction = %q, want %q", backend.last.Direction, ModeTranslateEnhance)
	}
	if !strings.Contains(backend.last.Context, "directSupervisor") {
		t.Fatalf("bounded context missing recent turn: %q", backend.last.Context)
	}
	if !strings.Contains(out, "`route_watch.go`") {
		t.Fatalf("protected inline code lost: %q", out)
	}

	// PromptEnhance-only mode (for Chinese models without translation).
	backend2 := &recordingBackend{
		fn: func(req Request) string {
			return "明确任务：" + req.Text
		},
	}
	tr2 := &Translator{Backend: backend2, Cache: NewCache("", 32)}
	out2, changed2, err := tr2.ProcessInput(t.Context(), "改一下 `route_watch.go`", AssistOptions{
		Translate:     false,
		PromptEnhance: true,
		Context:       history,
		Budget:        ContextBudget{MaxTurns: 2, MaxChars: 800},
	})
	if err != nil || !changed2 || backend2.last.Direction != Direction(ModePromptEnhance) || !strings.Contains(out2, "`route_watch.go`") {
		t.Fatalf("enhance-only failed: out=%q changed=%v dir=%q err=%v", out2, changed2, backend2.last.Direction, err)
	}
}
