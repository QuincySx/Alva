//go:build desktop

package hubdesktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/gateway"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/interaction"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/egoist/mygo/ui"
)

func saveADEAuditShot(t *testing.T, dir string, tester *ui.Tester, name string) {
	t.Helper()
	tester.Frame()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

// TestADEVisualAuditScreenshots captures real rendered frames across every
// primary workbench surface, popover, modal, and Settings page when
// ALVA_ADE_AUDIT_DIR is set. During ordinary `go test` it returns immediately.
func TestADEVisualAuditScreenshots(t *testing.T) {
	dir := os.Getenv("ALVA_ADE_AUDIT_DIR")
	if dir == "" {
		return
	}
	s := defaultModelFixture(t)
	project := t.TempDir()
	_ = os.MkdirAll(filepath.Join(project, "src", "api"), 0700)
	_ = os.MkdirAll(filepath.Join(project, "docs"), 0700)
	_ = os.WriteFile(filepath.Join(project, "README.md"), []byte("# Alva ADE\n"), 0600)
	_ = os.WriteFile(filepath.Join(project, "src", "api", "router.go"), []byte("package api\n"), 0600)
	_ = os.WriteFile(filepath.Join(project, "src", "main.go"), []byte("package main\n"), 0600)
	_ = os.WriteFile(filepath.Join(project, "docs", "README.md"), []byte("# Docs\n"), 0600)

	if err := s.Runtime.RegisterDescriptor("alva", engine.Descriptor{
		Runtime: &settingsRunningEngine{},
		Config:  engine.ConfigSurface{ProviderProtocol: "native", SupportsGeneration: true, SupportsSystemPrompt: true, SupportsMaxTurns: true},
	}); err != nil {
		t.Fatal(err)
	}
	allowFallbacks := true
	orConn, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{
		Name: "OpenRouter", Protocol: "openai_chat",
		Endpoint:   "https://openrouter.ai/api/v1/chat/completions",
		CatalogURL: "https://openrouter.ai/api/v1/models",
		Auth:       "none", Enabled: true,
		ProviderOptions: hub.ProviderOptions{
			OpenRouter: &hub.OpenRouterOptions{
				ZeroDataRetention: true,
				AllowFallbacks:    &allowFallbacks,
				Sort:              "price",
				Order:             []string{"Anthropic", "Amazon Bedrock"},
			},
		},
		Models: []hub.ConnectionModel{
			{ID: "anthropic/claude-sonnet-4", Name: "Claude Sonnet 4", Enabled: true, ImageCapable: true, CatalogContextWindow: 200000, PromptPricePer1M: 3, CompletionPricePer1M: 15},
			{ID: "anthropic/claude-opus-4-6", Name: "Claude Opus 4.6", Enabled: true, ImageCapable: true, CatalogContextWindow: 200000, PromptPricePer1M: 15, CompletionPricePer1M: 75},
			{ID: "openai/gpt-5.4", Name: "GPT-5.4", Enabled: true, ImageCapable: true, CatalogContextWindow: 400000, PromptPricePer1M: 2.5, CompletionPricePer1M: 10},
			{ID: "google/gemini-2.5-pro", Name: "Gemini 2.5 Pro", Enabled: true, ImageCapable: true, CatalogContextWindow: 1000000, PromptPricePer1M: 1.25, CompletionPricePer1M: 10},
			{ID: "deepseek/deepseek-r1", Name: "DeepSeek R1", Enabled: false, CatalogContextWindow: 128000, PromptPricePer1M: 0.55, CompletionPricePer1M: 2.19},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	codexCfg := filepath.Join(t.TempDir(), ".codex")
	claudeCfg := filepath.Join(t.TempDir(), ".claude")
	piCfg := filepath.Join(t.TempDir(), ".pi", "agent")
	_ = os.MkdirAll(codexCfg, 0700)
	_ = os.MkdirAll(claudeCfg, 0700)
	_ = os.MkdirAll(piCfg, 0700)
	fakeLocal := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/opt/homebrew/bin/codex", Version: "0.42.0", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: codexCfg},
		{Vendor: "codex-acp", Name: "Codex ACP", Command: "/opt/homebrew/bin/codex-acp", Version: "0.4.0", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: codexCfg},
		{Vendor: "claude", Name: "Claude Code", Command: "/opt/homebrew/bin/claude", Version: "2.1.325", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: claudeCfg},
		{Vendor: "pi", Name: "Pi", Command: "/opt/homebrew/bin/pi", Version: "1.5.2", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: piCfg},
	}}
	fakeLocal.install(t, s)
	_ = s.LocalEngines.Detect(t.Context())
	for _, vendor := range []string{"codex", "claude", "pi"} {
		if err := s.LocalEngines.Enable(t.Context(), s.LocalEngines.Snapshot().Revision, vendor); err != nil {
			t.Fatalf("enable %s: %v", vendor, err)
		}
	}
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), orConn.Target(orConn.Models[0])); err != nil {
		t.Fatal(err)
	}
	// Create a couple of saved sessions so ⌘K search and sidebar have realistic rows.
	if _, err := s.Create(t.Context(), "重构模型选择器与悬停面板", project); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(t.Context(), "排查 OpenRouter ZDR 路由配置", project); err != nil {
		t.Fatal(err)
	}

	p := NewNativePage(s)
	p.ctx = t.Context()
	p.workspace = project
	tester := ui.NewTester(workspaceStaticView(p), 1280, 820)
	p.refreshWorkspaceNavigation()
	waitWorkspace(t, p, tester, func() bool { return !p.sessionLoading && !p.navigation.loading })

	// 1. Welcome screen (light + dark)
	saveADEAuditShot(t, dir, tester, "01-welcome-light.png")
	tester.SetDark(true)
	saveADEAuditShot(t, dir, tester, "01-welcome-dark.png")
	tester.SetDark(false)

	// 2. Model Picker + Hover Floating Options (light + dark)
	connectionClick(t, tester, "Agent and model")
	tester.Frame()
	if optBtn, ok := tester.Find("Model options: anthropic/claude-sonnet-4"); ok {
		tester.ClickAt(optBtn.X+optBtn.W/2, optBtn.Y+optBtn.H/2)
		tester.Frame()
	}
	saveADEAuditShot(t, dir, tester, "02-model-picker-hover-light.png")
	tester.SetDark(true)
	saveADEAuditShot(t, dir, tester, "02-model-picker-hover-dark.png")
	tester.SetDark(false)

	// 3. Model Advanced Settings Dialog
	if _, ok := tester.Find("Edit model defaults: anthropic/claude-sonnet-4"); ok {
		connectionClick(t, tester, "Edit model defaults: anthropic/claude-sonnet-4")
		tester.Frame()
		saveADEAuditShot(t, dir, tester, "03-model-advanced-dialog-light.png")
		tester.Key(0, ui.KeyEscape)
		tester.Frame()
	}
	p.composer.closePopovers()
	tester.Frame()

	// 4. @ File Reference Picker
	p.openWorkspacePicker("references")
	waitWorkspace(t, p, tester, func() bool { return !p.picker.loading })
	saveADEAuditShot(t, dir, tester, "04-at-file-picker-light.png")
	p.closeWorkspacePicker()
	tester.Frame()

	// 5. / Command & Skill Picker
	p.openWorkspacePicker("commands")
	waitWorkspace(t, p, tester, func() bool { return !p.picker.loading })
	saveADEAuditShot(t, dir, tester, "05-slash-command-picker-light.png")
	p.closeWorkspacePicker()
	tester.Frame()

	// 6. Composer Permission Menu & + Attachment Menu
	connectionClick(t, tester, "Permission policy")
	saveADEAuditShot(t, dir, tester, "06-permission-menu-light.png")
	connectionClick(t, tester, "Add attachments")
	saveADEAuditShot(t, dir, tester, "07-add-menu-light.png")
	p.composer.closePopovers()
	tester.Frame()

	// 7. ⌘K Global Search with keyboard highlight
	p.openWorkspaceSearch()
	waitWorkspace(t, p, tester, func() bool { return !p.search.loading && p.search.hasPage })
	p.search.active = 0
	saveADEAuditShot(t, dir, tester, "08-search-cmdk-light.png")
	p.closeWorkspaceSearch()
	tester.Frame()

	// 8. Settings -> Models & Connections Manager
	p.openConnections()
	settleConnections(t, p, tester)
	settleLocalEngines(t, p, tester)
	saveADEAuditShot(t, dir, tester, "09-settings-models-manager-light.png")

	// 9. Settings -> Add Connection Source Modal
	connectionClick(t, tester, "添加连接")
	saveADEAuditShot(t, dir, tester, "10-settings-add-source-modal-light.png")

	// 10. Settings -> OpenRouter Connection Form Modal
	connectionClick(t, tester, "Add OpenRouter connection")
	saveADEAuditShot(t, dir, tester, "11-settings-openrouter-form-light.png")
	connectionClick(t, tester, "Cancel connection draft")
	tester.Frame()

	// 11. Settings -> Local AI Tools Pane
	connectionClick(t, tester, "Local agent settings")
	saveADEAuditShot(t, dir, tester, "12-settings-local-ai-tools-light.png")

	// 12. Settings -> Model Settings Dialog (from Manager)
	connectionClick(t, tester, "Connection OpenRouter")
	connectionClick(t, tester, "Model settings anthropic/claude-sonnet-4")
	saveADEAuditShot(t, dir, tester, "13-settings-model-dialog-light.png")
	connectionClick(t, tester, "Cancel model dialog")
	tester.Frame()

	// 13. Other Settings Pages: General, Plugins, Rules, Security, Data, Gateway, Developer
	p.openPreferences()
	waitWorkspace(t, p, tester, func() bool { return !p.preferences.loading })
	saveADEAuditShot(t, dir, tester, "14-settings-general-light.png")

	for _, cat := range []struct{ key, shot string }{
		{"plugins", "15-settings-plugins-light.png"},
		{"rules", "16-settings-rules-light.png"},
		{"security", "17-settings-security-light.png"},
		{"data", "18-settings-data-light.png"},
		{"gateway", "19-settings-gateway-light.png"},
		{"developer", "20-settings-developer-light.png"},
	} {
		p.openWorkspaceSettingsCategory(cat.key)
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		saveADEAuditShot(t, dir, tester, cat.shot)
	}

	// === LOOPER ROUND 3: DARK MODE SWEEP ===
	tester.SetDark(true)
	p.setPane("")
	tester.Frame()

	p.openWorkspacePicker("references")
	waitWorkspace(t, p, tester, func() bool { return !p.picker.loading })
	saveADEAuditShot(t, dir, tester, "r3-dark-at-picker.png")
	p.closeWorkspacePicker()

	p.openWorkspacePicker("commands")
	waitWorkspace(t, p, tester, func() bool { return !p.picker.loading })
	saveADEAuditShot(t, dir, tester, "r3-dark-slash-picker.png")
	p.closeWorkspacePicker()

	p.openWorkspaceSearch()
	waitWorkspace(t, p, tester, func() bool { return !p.search.loading && p.search.hasPage })
	p.search.active = 0
	saveADEAuditShot(t, dir, tester, "r3-dark-search-cmdk.png")
	p.closeWorkspaceSearch()

	p.openConnections()
	settleConnections(t, p, tester)
	connectionClick(t, tester, "添加连接")
	connectionClick(t, tester, "Add OpenRouter connection")
	saveADEAuditShot(t, dir, tester, "r3-dark-openrouter-form.png")
	connectionClick(t, tester, "Cancel connection draft")
	connectionClick(t, tester, "Local agent settings")
	saveADEAuditShot(t, dir, tester, "r3-dark-local-tools.png")

	p.openWorkspaceSettingsCategory("security")
	tester.Frame()
	saveADEAuditShot(t, dir, tester, "r3-dark-security.png")

	// === LOOPER ROUND 3: NARROW WINDOW (880x640) SWEEP ===
	tester.SetDark(false)
	tester.SetSize(880, 640)
	p.setPane("")
	tester.Frame()
	saveADEAuditShot(t, dir, tester, "r3-narrow-welcome.png")

	connectionClick(t, tester, "Agent and model")
	tester.Frame()
	if optBtn, ok := tester.Find("Model options: anthropic/claude-sonnet-4"); ok {
		tester.ClickAt(optBtn.X+optBtn.W/2, optBtn.Y+optBtn.H/2)
		tester.Frame()
	}
	saveADEAuditShot(t, dir, tester, "r3-narrow-model-picker-hover.png")
	p.composer.closePopovers()
	tester.Frame()

	p.openConnections()
	settleConnections(t, p, tester)
	connectionClick(t, tester, "Connection OpenRouter")
	saveADEAuditShot(t, dir, tester, "r3-narrow-models-manager.png")
	connectionClick(t, tester, "添加连接")
	connectionClick(t, tester, "Add OpenRouter connection")
	saveADEAuditShot(t, dir, tester, "r3-narrow-openrouter-form.png")
	connectionClick(t, tester, "Cancel connection draft")

	// === LOOPER ROUND 4: DEEP SETTINGS SUB-PAGES (1280x820) ===
	tester.SetSize(1280, 820)
	tester.SetDark(false)
	p.openWorkspaceSettingsCategory("plugins")
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	for _, sub := range []struct {
		open func()
		shot string
	}{
		{p.openMCPSettings, "r4-sub-mcp-light.png"},
		{func() { p.setPane("ui-plugins") }, "r4-sub-ui-plugins-light.png"},
		{p.openAEP, "r4-sub-aep-light.png"},
		{p.openTools, "r4-sub-tools-light.png"},
		{p.openCommands, "r4-sub-hooks-light.png"},
		{p.openBrowserSettings, "r4-sub-browser-light.png"},
		{p.openMediaSettings, "r4-sub-media-light.png"},
	} {
		sub.open()
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		saveADEAuditShot(t, dir, tester, sub.shot)
	}
	// Rules -> Add Skill form open
	p.openWorkspaceSettingsCategory("rules")
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.Find("Add skill"); ok {
		connectionClick(t, tester, "Add skill")
		saveADEAuditShot(t, dir, tester, "r4-sub-skill-editor-light.png")
	}

	// Editors for MCP, Hooks, AEP + Project Memory
	p.openMCPSettings()
	waitWorkspace(t, p, tester, func() bool { return p.settingsForm.loaded && p.settingsForm.pane == "settings" })
	if _, ok := tester.Find("Add MCP server"); ok {
		connectionClick(t, tester, "Add MCP server")
		saveADEAuditShot(t, dir, tester, "r4-sub-mcp-editor-light.png")
		connectionClick(t, tester, "Cancel MCP edit")
	}
	p.openCommands()
	waitWorkspace(t, p, tester, func() bool { return p.settingsForm.loaded && p.settingsForm.pane == "commands" })
	if _, ok := tester.Find("Add hook"); ok {
		connectionClick(t, tester, "Add hook")
		saveADEAuditShot(t, dir, tester, "r4-sub-hooks-editor-light.png")
		connectionClick(t, tester, "Cancel command edit")
	}
	p.openAEP()
	waitWorkspace(t, p, tester, func() bool { return p.settingsForm.loaded && p.settingsForm.pane == "plugins" })
	if _, ok := tester.Find("Add AEP plugin"); ok {
		connectionClick(t, tester, "Add AEP plugin")
		saveADEAuditShot(t, dir, tester, "r4-sub-aep-editor-light.png")
		connectionClick(t, tester, "Cancel AEP edit")
	}
	if p.Service.Memory != nil {
		p.openProjectMemory()
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		saveADEAuditShot(t, dir, tester, "r4-sub-memory-light.png")
	}

	// === LOOPER ROUND 6: NARROW (880x640) & DARK SETTINGS PAGES ===
	tester.SetSize(880, 640)
	tester.SetDark(false)
	for _, cat := range []struct{ key, shot string }{
		{"general", "r6-narrow-settings-general.png"},
		{"plugins", "r6-narrow-settings-plugins.png"},
		{"security", "r6-narrow-settings-security.png"},
		{"data", "r6-narrow-settings-data.png"},
		{"developer", "r6-narrow-settings-developer.png"},
	} {
		p.openWorkspaceSettingsCategory(cat.key)
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		saveADEAuditShot(t, dir, tester, cat.shot)
	}
	tester.SetSize(1280, 820)
	tester.SetDark(true)
	for _, cat := range []struct{ key, shot string }{
		{"general", "r6-dark-settings-general.png"},
		{"data", "r6-dark-settings-data.png"},
		{"developer", "r6-dark-settings-developer.png"},
	} {
		p.openWorkspaceSettingsCategory(cat.key)
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		saveADEAuditShot(t, dir, tester, cat.shot)
	}
}

// TestADEVisualAuditActiveAndEdgeStates captures active-session interactions
// (long approval card collapsed/expanded, question card, running-turn queue
// button) and first-run zero-connection Welcome state when ALVA_ADE_AUDIT_DIR is set.
func TestADEVisualAuditActiveAndEdgeStates(t *testing.T) {
	dir := os.Getenv("ALVA_ADE_AUDIT_DIR")
	if dir == "" {
		return
	}
	// 1. Zero-connections first-run Welcome screen
	emptySvc := defaultModelFixture(t)
	emptyPage := NewNativePage(emptySvc)
	emptyPage.ctx = t.Context()
	emptyPage.workspace = t.TempDir()
	emptyTester := ui.NewTester(workspaceStaticView(emptyPage), 1280, 820)
	waitWorkspace(t, emptyPage, emptyTester, func() bool { return !emptyPage.sessionLoading })
	saveADEAuditShot(t, dir, emptyTester, "r6-zero-connections-welcome-light.png")

	// 2. Active conversation: long shell Approval Card (collapsed + expanded) + Question Card + Running Queue button
	s, _ := fixture(t)
	project := t.TempDir()
	session, err := s.Create(t.Context(), "修复 OpenRouter 路由并验证回归", project)
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.selected = session.ID
	if p.detail, err = s.Store.Detail(t.Context(), session.ID); err != nil {
		t.Fatal(err)
	}
	longCmd := "go test -mod=readonly -tags desktop -race -count=1 ./apps/hub/desktop ./apps/hub/product ./integration/llm/provider\n" +
		"&& ALVA_ENV=ci go vet -mod=readonly -tags desktop ./...\n" +
		"&& bash tools/qa/check.sh screenshots\n" +
		"&& git status --short\n" +
		"&& echo 'all verification suites completed cleanly across 4 packages'"
	p.detail.Session.Status = hub.Running
	replaceTranscript(t, p,
		hub.HistoryEntry{Sequence: 1, SessionID: session.ID, TurnID: "t1", Input: "帮我跑一下全量测试并确认 OpenRouter 路由策略"},
		hub.HistoryEntry{Sequence: 2, SessionID: session.ID, TurnID: "t1", AttemptID: "a1", Event: engine.Event{
			Kind: engine.PermissionRequest, ID: "req-long-cmd", Name: "shell",
			Display: &engine.ToolDisplay{Kind: engine.ToolCommand, Command: longCmd},
		}},
		hub.HistoryEntry{Sequence: 3, SessionID: session.ID, TurnID: "t1", AttemptID: "a1", Event: engine.Event{
			Kind: engine.UserInputRequested, ID: "req-question",
			Question: &engine.UserInputRequest{Questions: []engine.UserInputQuestion{{
				ID: "strategy", Question: "OpenRouter 出现限流时希望怎样处理？",
				Options: []engine.UserInputOption{
					{Label: "按价格自动回退", Description: "保留 ZDR 约束并切换到次优供应商"},
					{Label: "仅使用指定供应商", Description: "若首选列表不可用则报错"},
				},
			}}},
		}},
	)
	p.approvals = []security.ApprovalRequest{{
		ID: "req-long-cmd", SessionID: session.ID, RunID: "run-1", CallID: "req-long-cmd", ToolName: "shell",
		InputSummary: longCmd,
	}}
	p.approvalsCurrent = true
	p.questions = []interaction.Question{{
		ID: "req-question", SessionID: session.ID, RunID: "run-1", CallID: "req-question",
		Header: "路由策略", Prompt: "OpenRouter 出现限流时希望怎样处理？",
		Options: []interaction.Choice{
			{Label: "按价格自动回退（保留 ZDR 约束）"},
			{Label: "仅使用指定供应商"},
		},
	}}
	p.questionsCurrent = true
	p.applyDetail()
	p.projectTranscript()
	p.model.Draft = "测完后顺便帮我整理一下变更摘要"
	p.markWorkspaceDraftEdited()
	tester := ui.NewTester(workspaceStaticView(p), 1280, 820)
	tester.Frame()
	saveADEAuditShot(t, dir, tester, "r5-approval-long-collapsed-light.png")

	for _, id := range []string{"req-long-cmd", p.interactionRowIDOrEmpty("permission")} {
		if id != "" {
			if _, ok := tester.Find("Toggle approval detail " + id); ok {
				connectionClick(t, tester, "Toggle approval detail "+id)
				saveADEAuditShot(t, dir, tester, "r5-approval-long-expanded-light.png")
				break
			}
		}
	}
	tester.SetDark(true)
	saveADEAuditShot(t, dir, tester, "r5-approval-dark.png")
}

func (p *NativePage) interactionRowIDOrEmpty(kind string) string {
	for id, item := range p.interactionCards.actions {
		if string(item.View.Kind) == kind {
			return id
		}
	}
	return ""
}

// TestADEVisualAuditDeepSurfaces covers Loops 9-14: right-side Project Files &
// Code Preview (light/dark), Git Review dark mode, collapsed sidebar, Git repo
// import modal, multi-key connection edit + Ollama/DeepSeek forms, mixed Local
// AI installed/missing states, Automations, running Gateway, populated Rules &
// Skills, and extreme narrow 760x600 + 16px large font dark mode.
func TestADEVisualAuditDeepSurfaces(t *testing.T) {
	dir := os.Getenv("ALVA_ADE_AUDIT_DIR")
	if dir == "" {
		return
	}

	// --- LOOP 9: Right Panel Project Files + Code Preview + Git Dark Mode ---
	gitFix := newGitDesktopFixture(t, true, "")
	gitFix.write(t, "main.go", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"Alva ADE\")\n}\n")
	gitFix.write(t, "README.md", "# Alva ADE\n\n- Model-first picker\n- Safe Triangle hover options\n")
	gitFix.git(t, "add", "main.go", "README.md")
	gitFix.git(t, "commit", "-m", "initial")
	gitFix.write(t, "main.go", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"Alva ADE v2\")\n\tfmt.Println(\"OpenRouter ZDR\")\n}\n")
	gitFix.write(t, "router.go", "package main\n\nfunc route(model string) string { return model }\n")

	gp := gitFix.p
	gTester := resourceTester(gp, 1280, 820)
	openWorkspaceFilesForTest(t, gp, gTester)
	settleResource(t, gp, gTester, func() bool { return resourceFilesCount(gp) >= 2 })
	if _, ok := gTester.Find("Open resource main.go"); ok {
		connectionClick(t, gTester, "Open resource main.go")
		settleResource(t, gp, gTester, func() bool { return gp.resources.code != nil })
	}
	saveADEAuditShot(t, dir, gTester, "r9-files-code-light.png")
	gTester.SetDark(true)
	saveADEAuditShot(t, dir, gTester, "r9-files-code-dark.png")
	gTester.SetDark(false)

	// Git Review tab in Dark Mode (panel is already open from files test)
	connectionClick(t, gTester, "Open resource tab")
	if err := gTester.ChooseMenuItem("Git 改动"); err != nil {
		t.Fatal(err)
	}
	gTester.Frame()
	settleGit(t, gTester, func() bool { return gp.git.loaded && !gp.git.loading })
	if _, ok := gTester.Find("Open Git change main.go"); ok {
		connectionClick(t, gTester, "Open Git change main.go")
		settleGit(t, gTester, func() bool { return !gp.git.diffLoading && gp.git.diffView != nil })
	}
	gTester.SetDark(true)
	saveADEAuditShot(t, dir, gTester, "r9-git-dark.png")
	gTester.SetDark(false)

	// --- LOOP 11: Collapsed Sidebar ---
	gp.layout.sidebarCollapsed = true
	gTester.Frame()
	saveADEAuditShot(t, dir, gTester, "r11-sidebar-collapsed-light.png")
	gp.layout.sidebarCollapsed = false
	gTester.Frame()

	// --- LOOP 12 & 13: Multi-Key OpenRouter Edit, Mixed Local AI, Ollama/DeepSeek,
	// Automations, Running Gateway, Populated Rules & Skills ---
	s := defaultModelFixture(t)
	project := t.TempDir()
	_ = os.WriteFile(filepath.Join(project, "README.md"), []byte("# Project\n"), 0600)
	// Seed a real project skill so Rules & Skills page renders populated rows.
	skillDir := filepath.Join(project, ".alva", "skills", "code-review")
	_ = os.MkdirAll(skillDir, 0700)
	_ = os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: code-review\ndescription: 检查代码边界、并发安全与架构约束\n---\n\n请逐项核对边界测试与错误处理。\n"), 0600)

	localGW, err := gateway.NewLocal(map[string]gateway.Route{
		"openrouter/claude": {Kind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: "http://127.0.0.1:1/v1/chat/completions", Model: "anthropic/claude-sonnet-4"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = localGW.Close(context.Background()) })
	s.Gateway = localGW

	allowFallbacks := true
	orConn, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{
		Name: "OpenRouter · 生产", Protocol: "openai_chat",
		Endpoint:   "https://openrouter.ai/api/v1/chat/completions",
		CatalogURL: "https://openrouter.ai/api/v1/models",
		Auth:       "api_key", ReplaceKeys: true,
		Keys:    []hub.ConnectionKeyEdit{{Keep: -1, Value: "sk-or-primary-123456"}, {Keep: -1, Value: "sk-or-backup-789012"}},
		Enabled: true,
		ProviderOptions: hub.ProviderOptions{
			OpenRouter: &hub.OpenRouterOptions{
				ZeroDataRetention: true,
				AllowFallbacks:    &allowFallbacks,
				Sort:              "price",
				Order:             []string{"Anthropic", "Amazon Bedrock"},
			},
		},
		Models: []hub.ConnectionModel{
			{ID: "anthropic/claude-sonnet-4", Name: "Claude Sonnet 4", Enabled: true, ImageCapable: true, CatalogContextWindow: 200000, PromptPricePer1M: 3, CompletionPricePer1M: 15},
			{ID: "openai/gpt-5.4", Name: "GPT-5.4", Enabled: true, ImageCapable: true, CatalogContextWindow: 400000, PromptPricePer1M: 2.5, CompletionPricePer1M: 10},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	codexCfg := filepath.Join(t.TempDir(), ".codex")
	_ = os.MkdirAll(codexCfg, 0700)
	// Only codex is installed; codex-acp, claude, claude-acp, pi, antigravity are NOT installed -> tests install UI!
	fakeLocal := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/opt/homebrew/bin/codex", Version: "0.42.0", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: codexCfg},
	}}
	fakeLocal.install(t, s)
	_ = s.LocalEngines.Detect(t.Context())
	_ = s.LocalEngines.Enable(t.Context(), s.LocalEngines.Snapshot().Revision, "codex")
	_, _ = s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), orConn.Target(orConn.Models[0]))
	sess, err := s.Create(t.Context(), "深度走查任务", project)
	if err != nil {
		t.Fatal(err)
	}

	p := NewNativePage(s)
	p.ctx = t.Context()
	p.selected = sess.ID
	p.workspace = project
	p.detail, _ = s.Store.Detail(t.Context(), sess.ID)
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1280, 820)
	tester.Frame()

	// Loop 12a: Edit existing multi-key OpenRouter connection (light + dark)
	p.openConnections()
	settleConnections(t, p, tester)
	settleLocalEngines(t, p, tester)
	connectionClick(t, tester, "Connection OpenRouter · 生产")
	connectionClick(t, tester, "Edit connection")
	saveADEAuditShot(t, dir, tester, "r12-conn-edit-multikey-light.png")
	tester.SetDark(true)
	saveADEAuditShot(t, dir, tester, "r12-conn-edit-multikey-dark.png")
	tester.SetDark(false)
	connectionClick(t, tester, "Cancel connection draft")

	// Loop 12b: Mixed Local AI tools (installed + missing with install actions)
	connectionClick(t, tester, "Local agent settings")
	saveADEAuditShot(t, dir, tester, "r12-local-ai-mixed-light.png")

	// Loop 12c: Ollama & DeepSeek preset forms
	connectionClick(t, tester, "添加连接")
	if _, ok := tester.Find("Add Ollama connection"); ok {
		connectionClick(t, tester, "Add Ollama connection")
		saveADEAuditShot(t, dir, tester, "r12-ollama-form-light.png")
		connectionClick(t, tester, "Cancel connection draft")
	}
	connectionClick(t, tester, "添加连接")
	if _, ok := tester.Find("Add DeepSeek connection"); ok {
		connectionClick(t, tester, "Add DeepSeek connection")
		saveADEAuditShot(t, dir, tester, "r12-deepseek-form-light.png")
		connectionClick(t, tester, "Cancel connection draft")
	}

	// Loop 13a: Gateway Running Card (light + dark)
	p.openWorkspaceSettingsCategory("gateway")
	tester.Frame()
	if _, ok := tester.Find("Approve model account usage and start local API"); ok {
		connectionClick(t, tester, "Approve model account usage and start local API")
		waitWorkspace(t, p, tester, func() bool { return !p.gatewayBusy })
		saveADEAuditShot(t, dir, tester, "r13-gateway-running-light.png")
		tester.SetDark(true)
		saveADEAuditShot(t, dir, tester, "r13-gateway-running-dark.png")
		tester.SetDark(false)
	}

	// Loop 13b: Populated Rules & Skills page
	p.openWorkspaceSettingsCategory("rules")
	waitWorkspace(t, p, tester, func() bool { return p.rules.loaded })
	saveADEAuditShot(t, dir, tester, "r13-rules-populated-light.png")

	// Loop 13c: Automations page
	p.setPane("")
	tester.Frame()
	if p.Service.Automations != nil {
		p.openWorkspaceAutomations()
		tester.Advance(100 * time.Millisecond)
		tester.Frame()
		saveADEAuditShot(t, dir, tester, "r13-automations-light.png")
	}

	// Loop 14: Extreme Narrow 760x600 Welcome + Model Picker + Hover Options
	p.setPane("")
	p.selected = ""
	p.applyDetail()
	tester.SetSize(760, 600)
	tester.SetDark(false)
	tester.Frame()
	saveADEAuditShot(t, dir, tester, "r14-narrow-760x600-welcome.png")
	connectionClick(t, tester, "Agent and model")
	tester.Frame()
	if optBtn, ok := tester.Find("Model options: anthropic/claude-sonnet-4"); ok {
		tester.ClickAt(optBtn.X+optBtn.W/2, optBtn.Y+optBtn.H/2)
		tester.Frame()
	}
	saveADEAuditShot(t, dir, tester, "r14-narrow-760x600-model-picker.png")
	p.composer.closePopovers()
}
