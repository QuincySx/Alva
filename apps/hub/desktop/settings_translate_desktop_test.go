//go:build desktop

package hubdesktop

import (
	"context"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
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
		Mode:            "custom",
		CustomEndpoint:  "https://api.example.com/v1/chat/completions",
		CustomModel:     "gpt-4o-mini",
		CustomProxyURL:  "http://127.0.0.1:7890",
		Glossary:        "Alva, MyGo",
		ContextMaxTurns: 4,
		ContextMaxChars: 2400,
		Channels: map[string]ChannelAssistPolicy{
			"gui:claude":     {Translate: true, PromptEnhance: true},
			"acp:claude-acp": {Translate: true},
		},
	}
	hasKey, err := saveTranslateConfig(dir, want, "sk-translate-secret", false)
	if err != nil || !hasKey {
		t.Fatalf("saveTranslateConfig: hasKey=%v err=%v", hasKey, err)
	}
	got, gotHasKey := loadTranslateConfig(dir)
	if got.Mode != want.Mode || got.CustomEndpoint != want.CustomEndpoint || got.CustomModel != want.CustomModel ||
		got.CustomProxyURL != want.CustomProxyURL || got.Glossary != want.Glossary || !gotHasKey ||
		got.ContextMaxTurns != 4 || got.ContextMaxChars != 2400 ||
		!got.Channels["gui:claude"].Translate || !got.Channels["gui:claude"].PromptEnhance ||
		!got.Channels["acp:claude-acp"].Translate || got.Channels["cli:claude"].Any() {
		t.Fatalf("loaded %+v hasKey=%v, want %+v", got, gotHasKey, want)
	}
	if readTranslateCustomKey(dir) != "sk-translate-secret" {
		t.Fatal("custom key not persisted cleanly")
	}

	// Verify GUI, ACP, and CLI channels are strictly distinct keys.
	if k := translateChannelKeyForTarget(hub.Target{EngineID: "claude"}); k != "gui:claude" {
		t.Fatalf("claude GUI key = %q", k)
	}
	if k := translateChannelKeyForTarget(hub.Target{EngineID: "claude-acp"}); k != "acp:claude-acp" {
		t.Fatalf("claude ACP key = %q", k)
	}
	if k := translateChannelKeyForTarget(hub.Target{EngineID: "antigravity"}); k != "acp:antigravity" {
		t.Fatalf("antigravity ACP key = %q", k)
	}
	if k := translateChannelKeyForCLI("claude"); k != "cli:claude" {
		t.Fatalf("claude CLI key = %q", k)
	}

	app := openDemoApp(t)
	p := NewNativePage(app.Service)
	p.setPane("addon-translate")
	tester := ui.NewTester(p.Build, 1280, 820)
	tester.SetDark(true)
	tester.Frame()
	for _, wantText := range []string{"通道辅助（翻译与提示词）", "翻译引擎", "上下文预算", "保护术语", "Codex (GUI)", "Agent GUI 独立开关", "Agent ACP 独立开关", "Agent CLI（终端） 独立开关"} {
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

	// Default MUST be OFF for every Agent channel (GUI, ACP, CLI).
	if p.translateEnabledForKey("gui:alva") || p.translateEnabledForKey("acp:claude-acp") || p.translateEnabledForKey("cli:claude") {
		t.Fatal("translation must default OFF for all Agent channels")
	}

	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.selectSession(session.ID)
	waitWorkspace(t, p, tester, func() bool { return p.selected == session.ID && p.detail.Session.ID == session.ID && !p.polling && !p.chat.Busy })

	// Click manual 1-click composer toggle "Toggle auto ZH-EN translation": enables gui:alva permanently.
	if err := tester.Click("Toggle auto ZH-EN translation"); err != nil {
		t.Fatalf("click translate toggle: %v", err)
	}
	tester.Frame()
	if !p.translateEnabledForKey("gui:alva") {
		t.Fatal("clicking composer toggle did not enable gui:alva channel")
	}
	if p.translateEnabledForKey("cli:claude") || p.translateEnabledForKey("acp:claude-acp") {
		t.Fatal("enabling gui:alva must not affect other Agent channels (CLI or ACP)")
	}
	// Verify persistence across reload from disk!
	reloadedCfg, _ := loadTranslateConfig(service.DataDirectory)
	if !reloadedCfg.Channels["gui:alva"].Translate {
		t.Fatalf("expected gui:alva to persist in translate.json, got %+v", reloadedCfg.Channels)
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

func TestTopQuickLauncherSeparatesAgentGUIACPAndCLI(t *testing.T) {
	service, _ := fixture(t)
	service.Targets = append(service.Targets,
		hub.Target{EngineID: "claude", ProviderID: "engine-default", ModelID: "engine-default", AccountSource: "local"},
		hub.Target{EngineID: "claude-acp", ProviderID: "engine-default", ModelID: "engine-default", AccountSource: "local"},
		hub.Target{EngineID: "codex-acp", ProviderID: "engine-default", ModelID: "engine-default", AccountSource: "local"},
	)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.SetDark(true)
	tester.Frame()
	if err := tester.Click("Quick open tab"); err != nil {
		t.Fatalf("open quick launcher: %v", err)
	}
	tester.Frame()
	for _, want := range []string{"Agent GUI", "Agent ACP", "Agent CLI（终端）", "新建 Alva 对话", "Claude Code 对话", "Claude ACP 对话", "Codex ACP 对话"} {
		if !tester.HasText(want) {
			t.Fatalf("quick launcher missing %q; texts=%v", want, tester.Texts())
		}
	}
	saveSessionScreenshot(t, tester, "quick-launcher-gui-acp-cli.png")

	// Expand the right-side quick launch options for Codex (no chat box, direct model list + TUI/GUI toggle).
	if err := tester.Click("Configure Codex launch"); err != nil {
		t.Fatalf("expand Codex launch options: %v", err)
	}
	tester.Frame()
	if !tester.HasText("引擎默认") || !tester.HasText("直接启动 TUI 终端") {
		t.Fatalf("expanded launch panel missing expected controls; texts=%v", tester.Texts())
	}
	saveSessionScreenshot(t, tester, "quick-launcher-with-models.png")
}

func TestComposerSparkleButtonRepairsVoiceDraftInPlaceAndSupportsUndo(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.translate.backendOverride = stubTranslateBackend{
		fn: func(req translate.Request) (string, error) {
			if req.Direction != translate.Direction(translate.ModePromptEnhance) {
				t.Errorf("unexpected direction %q", req.Direction)
			}
			// Simulate repairing a voice-IME homophone while keeping inline code intact.
			return strings.ReplaceAll(req.Text, "rely 链接", "Relay 链路"), nil
		},
	}
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.SetDark(true)
	p.model.Draft = "帮我检查一下 rely 链接和 `direct.go` 的重连逻辑"
	tester.Frame()
	saveSessionScreenshot(t, tester, "composer-sparkle-button.png")

	if err := tester.Click("Optimize and fix prompt"); err != nil {
		t.Fatalf("click sparkle button: %v", err)
	}
	waitWorkspace(t, p, tester, func() bool {
		return !p.translate.promptFixing && p.model.Draft == "帮我检查一下 Relay 链路和 `direct.go` 的重连逻辑"
	})
	if !p.canUndoComposerPromptFix() {
		t.Fatal("expected undo to be available right after sparkle optimization")
	}
	if err := tester.Click("Undo prompt optimization"); err != nil {
		t.Fatalf("click undo prompt optimization: %v", err)
	}
	tester.Frame()
	if p.model.Draft != "帮我检查一下 rely 链接和 `direct.go` 的重连逻辑" {
		t.Fatalf("undo did not restore original draft: %q", p.model.Draft)
	}
}
