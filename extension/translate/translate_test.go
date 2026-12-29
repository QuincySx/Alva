package translate

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestProtectAndRestorePreservesCodePathsURLsAndRefs(t *testing.T) {
	input := "请修改 @apps/hub/desktop/app_desktop.go 里的 `NativePage`，参考 https://example.com/docs/v1：\n\n```go\nfunc main() { fmt.Println(\"中文注释不动\") }\n```\n\n以及 alva-ui：\n\n```alva-ui\nv1|review|审查\nfact|结果|通过\n```\n\n不要动 apps/relay/server/viewer.js。"
	masked, tokens := Protect(input)
	if len(tokens) < 6 {
		t.Fatalf("expected >=6 protected tokens, got %d; masked=%q", len(tokens), masked)
	}
	for _, mustHide := range []string{
		"func main()",
		"v1|review|审查",
		"`NativePage`",
		"https://example.com/docs/v1",
		"@apps/hub/desktop/app_desktop.go",
		"apps/relay/server/viewer.js",
	} {
		if strings.Contains(masked, mustHide) {
			t.Fatalf("expected %q to be masked in %q", mustHide, masked)
		}
	}
	restored, ok := Restore(masked, tokens)
	if !ok {
		t.Fatal("Restore failed on intact placeholders")
	}
	if restored != input {
		t.Fatalf("Restore mismatch:\ngot:  %q\nwant: %q", restored, input)
	}

	// Dropped placeholder must fail closed.
	corrupted := strings.Replace(masked, tokens[0].Placeholder, "", 1)
	if _, ok := Restore(corrupted, tokens); ok {
		t.Fatal("expected Restore to reject dropped placeholder")
	}
}

func TestNeedsTranslationHeuristics(t *testing.T) {
	if !NeedsTranslation("请帮我重构 `app_desktop.go`", DirZHToEN) {
		t.Fatal("Chinese prompt should need ZH->EN")
	}
	if NeedsTranslation("Please refactor `app_desktop.go` and run `go test ./...`", DirZHToEN) {
		t.Fatal("Pure English prompt should NOT trigger ZH->EN")
	}
	if NeedsTranslation("```go\n// 仅代码块里有中文\n```", DirZHToEN) {
		t.Fatal("Chinese only inside fenced code should NOT trigger ZH->EN")
	}
	if !NeedsTranslation("I updated `apps/hub/connections.go` to validate optional HTTP and SOCKS5 proxy URLs cleanly.", DirENToZH) {
		t.Fatal("English reply should trigger EN->ZH")
	}
	if NeedsTranslation("已完成 `apps/hub/connections.go` 的代理校验与测试。", DirENToZH) {
		t.Fatal("Chinese reply should NOT trigger EN->ZH")
	}
}

type stubModel struct {
	calls  atomic.Int32
	answer func(abi.ModelRequest) string
}

func (m *stubModel) Stream(_ context.Context, req abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	m.calls.Add(1)
	return emit(wire.StreamChunk{Text: m.answer(req)})
}

func TestTranslatorCachesDeterministicallyAndPersists(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "desktop-core", "translate-cache.json")
	model := &stubModel{
		answer: func(req abi.ModelRequest) string {
			// Replace Chinese phrase while keeping placeholder verbatim.
			return strings.ReplaceAll(req.Messages[len(req.Messages)-1].Text(), "请修复", "Please fix")
		},
	}
	tr := &Translator{
		Backend:  ModelBackend{Model: model},
		Cache:    NewCache(cachePath, 32),
		Glossary: []string{"Alva", "MyGo"},
	}

	got1, changed, err := tr.Translate(t.Context(), DirZHToEN, "请修复 `app_desktop.go`")
	if err != nil || !changed {
		t.Fatalf("Translate 1: (%q, %v, %v)", got1, changed, err)
	}
	if got1 != "Please fix `app_desktop.go`" {
		t.Fatalf("got %q", got1)
	}
	if model.calls.Load() != 1 {
		t.Fatalf("expected 1 model call, got %d", model.calls.Load())
	}

	// Second call hits in-memory cache (0 extra calls).
	got2, changed, err := tr.Translate(t.Context(), DirZHToEN, "请修复 `app_desktop.go`")
	if err != nil || !changed || got2 != got1 || model.calls.Load() != 1 {
		t.Fatalf("second call should hit cache: got=(%q,%v,%v) calls=%d", got2, changed, err, model.calls.Load())
	}

	// Reload from disk cache: still 0 extra calls!
	tr2 := &Translator{
		Backend:  ModelBackend{Model: model},
		Cache:    NewCache(cachePath, 32),
		Glossary: []string{"Alva", "MyGo"},
	}
	got3, changed, err := tr2.Translate(t.Context(), DirZHToEN, "请修复 `app_desktop.go`")
	if err != nil || !changed || got3 != got1 || model.calls.Load() != 1 {
		t.Fatalf("reloaded cache should hit: got=(%q,%v,%v) calls=%d", got3, changed, err, model.calls.Load())
	}
}
