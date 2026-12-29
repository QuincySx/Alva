//go:build desktop

package hubdesktop

import (
	"context"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/extension/translate"
	"github.com/egoist/mygo/ui"
)

type stubTranslateBackend struct {
	fn func(translate.Request) (string, error)
}

func (s stubTranslateBackend) Translate(_ context.Context, req translate.Request) (string, error) {
	return s.fn(req)
}

func TestTranslateSettingsPersistenceAndRender(t *testing.T) {
	dir := t.TempDir()
	cfg, hasKey := loadTranslateConfig(dir)
	if cfg.Mode != "connection" || hasKey {
		t.Fatalf("unexpected default translate config: %+v hasKey=%v", cfg, hasKey)
	}
	want := translateConfig{
		Mode:           "custom",
		CustomEndpoint: "https://api.example.com/v1/chat/completions",
		CustomModel:    "gpt-4o-mini",
		CustomProxyURL: "http://127.0.0.1:7890",
		Glossary:       "Alva, MyGo",
	}
	hasKey, err := saveTranslateConfig(dir, want, "sk-translate-secret", false)
	if err != nil || !hasKey {
		t.Fatalf("saveTranslateConfig: hasKey=%v err=%v", hasKey, err)
	}
	got, gotHasKey := loadTranslateConfig(dir)
	if got != want || !gotHasKey {
		t.Fatalf("loaded %+v hasKey=%v, want %+v", got, gotHasKey, want)
	}
	if readTranslateCustomKey(dir) != "sk-translate-secret" {
		t.Fatal("custom key not persisted cleanly")
	}

	app := openDemoApp(t)
	p := NewNativePage(app.Service)
	p.setPane("addon-translate")
	tester := ui.NewTester(p.Build, 1280, 820)
	tester.SetDark(true)
	tester.Frame()
	for _, wantText := range []string{"自动翻译（中⇄英）", "翻译引擎", "保护术语", "保存配置"} {
		if !tester.HasText(wantText) {
			t.Fatalf("translate settings page missing %q; texts=%v", wantText, tester.Texts())
		}
	}
	saveSessionScreenshot(t, tester, "settings-addon-translate.png")
}

func TestTranslateManualComposerToggleAndBidirectionalFlow(t *testing.T) {
	service, requests := fixture(t)
	if err := service.Runtime.Register("alva", workspaceVoiceSendEngine{requests: requests}); err != nil {
		t.Fatal(err)
	}
	session, err := service.Create(t.Context(), "翻译测试会话", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.translate.backendOverride = stubTranslateBackend{
		fn: func(req translate.Request) (string, error) {
			if req.Direction == translate.DirZHToEN {
				return strings.ReplaceAll(req.Text, "请修复", "Please fix"), nil
			}
			return strings.ReplaceAll(req.Text, "I fixed the timeout bug cleanly.", "我已干净地修复了超时问题。"), nil
		},
	}

	// Default MUST be OFF (manual toggle only).
	if p.translateEnabledForSession(session.ID) {
		t.Fatal("translation must default OFF")
	}

	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.selectSession(session.ID)
	waitWorkspace(t, p, tester, func() bool { return p.selected == session.ID && p.detail.Session.ID == session.ID && !p.polling && !p.chat.Busy })

	// Click manual composer toggle "Toggle auto ZH-EN translation".
	if err := tester.Click("Toggle auto ZH-EN translation"); err != nil {
		t.Fatalf("click translate toggle: %v", err)
	}
	if !p.translateEnabledForSession(session.ID) {
		t.Fatal("clicking composer toggle did not enable session translation")
	}

	// Send Chinese input with protected inline code: engine must receive English,
	// while the user's visible Hub transcript preserves the original Chinese!
	p.model.Draft = "请修复 `app_desktop.go`"
	tester.Frame()
	p.send()
	var gotPrompt string
	waitWorkspace(t, p, tester, func() bool {
		select {
		case req := <-requests:
			gotPrompt = req.Prompt
			return true
		default:
			if p.problem != "" {
				t.Fatalf("unexpected send problem: %s", p.problem)
			}
			return false
		}
	})
	if gotPrompt != "Please fix `app_desktop.go`" {
		t.Fatalf("engine received prompt %q, want translated English with code intact", gotPrompt)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.busy && !p.polling && !service.Runtime.HasActive() })
	tester.Frame()

	// Verify user bubble shows original Chinese and offers English toggle.
	if !tester.HasText("请修复 `app_desktop.go`") {
		t.Fatalf("user bubble should preserve original Chinese; texts=%v", tester.Texts())
	}

	// Simulate an English assistant reply and verify automatic EN->ZH display + toggle.
	rowID := "reply-en-1"
	p.transcriptRows = []view.Message{
		{ID: "user-1", Role: "你", Text: "请修复 `app_desktop.go`", Status: view.Idle},
		{ID: rowID, Role: "Alva", Text: "I fixed the timeout bug cleanly. Check `app_desktop.go`.", Status: view.Idle},
	}
	p.model.Messages = p.transcriptRows
	p.transcriptBlocks = map[string]product.Block{
		rowID: {ID: rowID, Kind: product.BlockKindReply, Text: "I fixed the timeout bug cleanly. Check `app_desktop.go`."},
	}
	tester.SetDark(true)
	tester.Frame()
	waitWorkspace(t, p, tester, func() bool {
		return strings.Contains(strings.Join(tester.Texts(), " "), "我已干净地修复了超时问题。")
	})
	saveSessionScreenshot(t, tester, "translate-bidirectional-active.png")

	// Flip back to English original via the per-row toggle button!
	if err := tester.Click("Toggle translation " + rowID); err != nil {
		t.Fatalf("click row translation toggle: %v", err)
	}
	tester.Frame()
	if !strings.Contains(strings.Join(tester.Texts(), " "), "I fixed the timeout bug cleanly.") {
		t.Fatalf("toggling back to English original failed; texts=%v", tester.Texts())
	}
}
