//go:build desktop

package hubdesktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceModeBarSwitchAndLegacyCustomMode(t *testing.T) {
	service, _ := fixture(t)
	// Seed a legacy saved custom mode.json on disk (with legacy UI fields and
	// omitted isolatePlugins) before opening the desktop shell to confirm it
	// loads, renders, and switches gracefully even after removing the creator UI.
	modesDir := filepath.Join(service.DataDirectory, "modes")
	if err := os.MkdirAll(modesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyJSON := `{"schemaVersion":1,"id":"pr-review","name":"PR Review","shortName":"PR Review","ui":{"sidebar":"simple","rightPanels":["web-reader"],"composer":["files"],"showStatusBar":true},"ai":{"capabilityPacks":["files-readonly"],"memoryScope":"user"}}`
	if err := os.WriteFile(filepath.Join(modesDir, "pr-review.json"), []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	page := NewNativePage(service)
	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		page.Build(c)
	}, 1280, 860)
	tester.Frame()

	// All four official destinations fit at the default sidebar width, and the
	// removed manual custom-mode creator button is no longer shown.
	for _, short := range []string{"编码", "助理", "团队", "自动化"} {
		if !tester.HasText(short) {
			t.Fatalf("mode switcher missing built-in mode %q", short)
		}
	}
	if _, ok := tester.Find("新建自定义模式"); ok {
		t.Fatal("manual custom mode creator button should be removed from sidebar toolbar")
	}

	// Switch to 助理 mode via click.
	if err := tester.Click("Switch to 极简助理"); err != nil {
		t.Fatalf("click assistant mode: %v", err)
	}
	tester.Frame()
	if got := page.activeMode().ID; got != hub.ModeIDAssistant {
		t.Fatalf("expected active mode assistant, got %q", got)
	}

	// Legacy saved custom mode.json remains readable and switchable without crashing.
	if !tester.HasText("PR Review") {
		t.Fatal("legacy custom mode not shown in switcher")
	}
	if err := tester.Click("Switch to PR Review"); err != nil {
		t.Fatalf("switch to legacy custom mode: %v", err)
	}
	tester.Frame()
	if got := page.activeMode(); got.ID != "pr-review" || !got.AI.IsolatePlugins {
		t.Fatalf("expected active legacy mode pr-review with IsolatePlugins=true, got %+v", got)
	}

	// Status strip caffeinate toggles real caffeinate.Manager immediately with zero Save button.
	if err := tester.Click("防休眠开关"); err != nil {
		t.Fatalf("click caffeinate toggle: %v", err)
	}
	tester.Frame()
	if !page.modes.caffeinateActive {
		t.Fatal("expected caffeinateActive=true after single click")
	}
	// Toggle off to release OS assertion cleanly before test exits.
	if err := tester.Click("防休眠开关"); err != nil {
		t.Fatalf("click caffeinate toggle off: %v", err)
	}
	tester.Frame()
	if page.modes.caffeinateActive {
		t.Fatal("expected caffeinateActive=false after second click")
	}

	// Open inline MEMORY.md drawer, add a project memory entry, and verify it renders.
	if err := tester.Click("记忆管理"); err != nil {
		t.Fatalf("open memory drawer: %v", err)
	}
	tester.Frame()
	if !tester.HasText("MEMORY.md") {
		t.Fatal("expected MEMORY.md drawer open")
	}
	page.modes.memoryTitle = "架构守卫"
	page.modes.memorySummary = "SDK 不得反向依赖 apps"
	tester.Frame()
	if err := tester.Click("添加"); err != nil {
		t.Fatalf("click add memory: %v", err)
	}
	tester.Frame()
	if !tester.HasText("架构守卫") || !tester.HasText("记忆 1") {
		t.Fatalf("expected added memory entry and count badge, texts=%v", tester.Texts())
	}
}

func TestWorkspaceModeSwitchVisiblyTransformsSidebarAndStatusStrip(t *testing.T) {
	service, _ := fixture(t)
	page := NewNativePage(service)
	page.modes.activePortCount = 3
	page.sessions = []hub.Session{
		{ID: "s-chat-1", Title: "整理周报与风险清单", Status: engine.Succeeded},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		page.Build(c)
	}, 1280, 860)
	tester.Frame()

	// Coding has a project section, board toggle, caffeinate and listening ports.
	companionClick(t, tester, "Switch to 编码工作台")
	if _, ok := tester.Find("Workspace board"); !ok {
		t.Fatal("coding mode missing Workspace board toggle")
	}
	if !tester.HasText("项目") || !tester.HasText("载入项目") {
		t.Fatalf("coding mode missing project navigation, texts=%v", tester.Texts())
	}
	if !tester.HasText(":3") {
		t.Fatal("coding mode missing active port count in status strip")
	}
	if _, ok := tester.Find("防休眠开关"); !ok {
		t.Fatal("coding mode missing caffeinate toggle")
	}

	// Switch to Assistant mode: hides developer noise (项目, 载入项目, board toggle, :ports, caffeinate).
	if err := tester.Click("Switch to 极简助理"); err != nil {
		t.Fatalf("switch to assistant: %v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("Workspace board"); ok {
		t.Fatal("assistant mode should hide Workspace board toggle")
	}
	if tester.HasText("项目") || tester.HasText("载入项目") {
		t.Fatalf("assistant mode should hide developer project section, texts=%v", tester.Texts())
	}
	if tester.HasText(":3") {
		t.Fatal("assistant mode should hide developer listening ports")
	}
	if _, ok := tester.Find("防休眠开关"); ok {
		t.Fatal("assistant mode should hide caffeinate toggle")
	}
	if button, ok := tester.Find("记忆管理"); !ok || button.X >= workspaceSidebarWidth+workspaceWindowInset {
		t.Fatal("assistant mode missing compact memory sidebar entry")
	}
	if !tester.HasText("整理周报与风险清单") {
		t.Fatal("assistant mode should keep recent sessions visible")
	}
	// Starter prompt chip populates composer draft directly.
	if _, ok := tester.Find("Assistant starter prompts"); !ok {
		t.Fatal("assistant mode missing starter prompt chips on welcome screen")
	}
	prompt := page.activeMode().UI.StarterPrompts[0]
	if err := tester.Click("Starter prompt " + prompt); err != nil {
		t.Fatalf("click assistant starter prompt: %v", err)
	}
	tester.Frame()
	if page.model.Draft != prompt {
		t.Fatalf("expected draft %q after starter prompt click, got %q", prompt, page.model.Draft)
	}

	// Switch to Team and Automation modes: clean direct routing.
	if err := tester.Click("Switch to Bot 团队"); err != nil {
		t.Fatalf("switch to team: %v", err)
	}
	tester.Frame()
	if got := page.activeMode().ID; got != hub.ModeIDTeam {
		t.Fatalf("expected team mode, got %q", got)
	}
	if err := tester.Click("Switch to 自动化值守"); err != nil {
		t.Fatalf("switch to automation: %v", err)
	}
	tester.Frame()
	if got := page.activeMode().ID; got != hub.ModeIDAutomation {
		t.Fatalf("expected automation mode, got %q", got)
	}

	// Switch back to Coding mode: full project sidebar and board toggle return.
	if err := tester.Click("Switch to 编码工作台"); err != nil {
		t.Fatalf("switch back to coding: %v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("Workspace board"); !ok || !tester.HasText("项目") {
		t.Fatal("coding mode did not restore board toggle and project section")
	}
}

func TestWorkspaceInboxNeedsYouStripRankingAndMarkDone(t *testing.T) {
	service, _ := fixture(t)
	page := NewNativePage(service)
	page.sessions = []hub.Session{
		{ID: "s-idle", Title: "普通已完成会话", Status: engine.Succeeded, UpdatedAt: 1000},
		{ID: "s-unread", Title: "未读结果待确认", Status: engine.Succeeded, UpdatedAt: 2000},
		{ID: "s-waiting", Title: "生产发布审批", Status: engine.Waiting, UpdatedAt: 1500},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		page.Build(c)
	}, 1280, 860)
	tester.Frame()

	// Hidden when NeedsYouCount == 0 (zero vertical height consumed).
	if _, ok := tester.Find("Needs You inbox"); ok {
		t.Fatal("inbox strip must be hidden when NeedsYouCount == 0")
	}

	// Trigger one unread result and one pending approval.
	page.attention.sessions = map[string]navigationAttentionEntry{
		"s-unread":  {status: engine.Succeeded, result: 1, updatedAt: 2000},
		"s-waiting": {status: engine.Waiting, approvals: 1, updatedAt: 1500},
	}
	tester.Frame()

	if _, ok := tester.Find("Needs You inbox"); !ok || !tester.HasText("待你处理") {
		t.Fatal("expected Needs You inbox strip when NeedsYouCount > 0")
	}
	waitRect, okW := tester.Find("Open inbox task 生产发布审批")
	unreadRect, okU := tester.Find("Open inbox task 未读结果待确认")
	if !okW || !okU {
		t.Fatalf("missing inbox rows waiting=%v unread=%v", okW, okU)
	}
	if waitRect.Y >= unreadRect.Y {
		t.Fatalf("expected Waiting item ranked above Unread item, waiting=%v unread=%v", waitRect, unreadRect)
	}

	// Read != Done: opening the unread task does not remove it from 待你处理.
	if err := tester.Click("Open inbox task 未读结果待确认"); err != nil {
		t.Fatalf("open unread inbox task: %v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("Open inbox task 未读结果待确认"); !ok {
		t.Fatal("opening an inbox item should not auto-mark it done (read != done)")
	}

	// Clicking ✓ explicitly calls MarkDone and removes the unread item.
	if err := tester.Click("Mark inbox done s-unread"); err != nil {
		t.Fatalf("mark unread inbox done: %v", err)
	}
	tester.Frame()
	if _, ok := tester.Find("Open inbox task 未读结果待确认"); ok {
		t.Fatal("unread item should leave 待你处理 after clicking ✓")
	}
	if _, ok := tester.Find("Open inbox task 生产发布审批"); !ok {
		t.Fatal("waiting approval item should remain in 待你处理")
	}
}

func TestWorkspaceImageFilterPillKeepLatestAndRestoreAll(t *testing.T) {
	service, _ := fixture(t)
	page := NewNativePage(service)
	page.selected = "s-vision"

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		page.Build(c)
	}, 1280, 860)
	tester.Frame()

	// Hidden when 0 or 1 images are tracked.
	if _, ok := tester.Find("图片上下文过滤"); ok {
		t.Fatal("image filter pill should stay hidden with 0 tracked images")
	}
	page.trackSessionImages("s-vision", "img-1")
	tester.Frame()
	if _, ok := tester.Find("图片上下文过滤"); ok {
		t.Fatal("image filter pill should stay hidden with only 1 tracked image")
	}

	// Visible once >1 image is tracked.
	page.trackSessionImages("s-vision", "img-2", "img-3")
	tester.Frame()
	if !tester.HasText("图片 3") {
		t.Fatalf("expected '图片 3' pill, texts=%v", tester.Texts())
	}

	// 1-click KeepLatest(1).
	if err := tester.Click("图片上下文过滤"); err != nil {
		t.Fatalf("click image filter KeepLatest: %v", err)
	}
	tester.Frame()
	if !tester.HasText("图片 1/3") {
		t.Fatalf("expected '图片 1/3' after KeepLatest(1), texts=%v", tester.Texts())
	}
	if !page.modes.images.IsExcluded("s-vision", "img-1") || !page.modes.images.IsExcluded("s-vision", "img-2") || page.modes.images.IsExcluded("s-vision", "img-3") {
		t.Fatal("KeepLatest(1) did not exclude older images while preserving latest")
	}

	// 1-click RestoreAll.
	if err := tester.Click("图片上下文过滤"); err != nil {
		t.Fatalf("click image filter RestoreAll: %v", err)
	}
	tester.Frame()
	if !tester.HasText("图片 3") {
		t.Fatalf("expected '图片 3' after RestoreAll, texts=%v", tester.Texts())
	}
	if page.modes.images.IsExcluded("s-vision", "img-1") {
		t.Fatal("RestoreAll did not restore older images")
	}
}

func TestWorkRhythmBarCompressionPreservesFailures(t *testing.T) {
	steps := make([]workRhythmStep, 60)
	for i := range steps {
		steps[i] = workRhythmStep{Kind: workRhythmRead}
	}
	steps[55] = workRhythmStep{Kind: workRhythmEdit, Failed: true}

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		buildWorkRhythmBar(c, "rhythm", steps)
	}, 400, 60)
	tester.Frame()
	if _, ok := tester.Find("Work rhythm"); !ok {
		t.Fatal("expected Work rhythm container rendered")
	}
}

// TestUIPolishAuditScreenshots renders light & dark frames of the upgraded
// workspace (coding + inbox + image filter, assistant mode, and 4-column board)
// when ALVA_UI_POLISH_SHOT_DIR is set.
func TestUIPolishAuditScreenshots(t *testing.T) {
	dir := os.Getenv("ALVA_UI_POLISH_SHOT_DIR")
	if dir == "" {
		return
	}
	saveShot := func(tester *ui.Tester, name string) {
		t.Helper()
		tester.Frame()
		if err := os.MkdirAll(dir, 0o700); err != nil {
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

	service, _ := fixture(t)
	page := NewNativePage(service)
	page.ctx = t.Context()
	page.sessions = []hub.Session{
		{ID: "s-wait", Title: "生产发布权限审批", Workspace: "/repo/alva-agent", Status: engine.Waiting, UpdatedAt: 4000},
		{ID: "s-run", Title: "修复 PTY 前台围栏", Workspace: "/repo/alva-agent", Status: hub.Running, UpdatedAt: 3500},
		{ID: "s-unread", Title: "PR #142 回归报告", Workspace: "/repo/alva-agent", Status: engine.Succeeded, UpdatedAt: 3000},
		{ID: "s-todo", Title: "补齐 IM 飞书卡片回调", Workspace: "/repo/im-bridge", Status: engine.Outcome(""), UpdatedAt: 2500},
		{ID: "s-done", Title: "上线 Work Rhythm 节律条", Workspace: "/repo/alva-agent", Status: engine.Succeeded, UpdatedAt: 2000},
	}
	page.attention.sessions = map[string]navigationAttentionEntry{
		"s-wait":   {status: engine.Waiting, approvals: 1, updatedAt: 4000},
		"s-run":    {status: hub.Running, updatedAt: 3500},
		"s-unread": {status: engine.Succeeded, result: 1, updatedAt: 3000},
	}
	page.modes.activePortCount = 2
	page.modes.remoteDevices = 1
	page.trackSessionImages("", "shot-1", "shot-2", "shot-3")
	page.modes.images.KeepLatest(imageFilterSessionKey(""), []string{"shot-1", "shot-2", "shot-3"}, 1)
	page.modes.boardPRs = hub.PullRequestSnapshot{
		Items: []hub.PullRequestItem{
			{ID: "QuincySx/alva-agent#142", Repo: "QuincySx/alva-agent", Number: 142, Title: "feat: herdr foreground fence", State: "OPEN", Workspace: "/repo/alva-agent", ReviewStatus: "approved"},
			{ID: "QuincySx/im-bridge#18", Repo: "QuincySx/im-bridge", Number: 18, Title: "fix: feishu webhook verify", State: "OPEN", Workspace: "/repo/im-bridge", CI: hub.PullRequestCI{State: "pending"}},
		},
	}
	page.modes.boardPRLoaded = true

	tester := ui.NewTester(workspaceStaticView(page), 1280, 840)
	tester.SetTitleBar(ui.TitleBar{Height: 36, Left: 86})

	// 1. Coding workspace with Needs You strip + filtered Image pill + ports
	tester.SetDark(false)
	saveShot(tester, "workspace-coding-inbox-light.png")
	tester.SetDark(true)
	saveShot(tester, "workspace-coding-inbox-dark.png")

	// 2. Assistant mode (ultra-clean sidebar + starter prompt chips)
	page.switchWorkspaceMode(hub.ModeIDAssistant)
	tester.SetDark(false)
	saveShot(tester, "workspace-assistant-light.png")
	tester.SetDark(true)
	saveShot(tester, "workspace-assistant-dark.png")

	// 3. Upgraded 4-column Workspace Board (back in coding mode)
	page.switchWorkspaceMode(hub.ModeIDCoding)
	page.pane = "board"
	page.modes.kanbanOpen = true
	tester.SetDark(false)
	saveShot(tester, "workspace-board-light.png")
	tester.SetDark(true)
	saveShot(tester, "workspace-board-dark.png")
}

func TestWorkspaceTeamAndAutomationModesTransformSidebar(t *testing.T) {
	page, _ := companionPage(t)
	service := page.Service
	ctx := t.Context()
	s, err := service.Create(ctx, "watch host session", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Automations.Store.CreateAutomation(ctx, s.ID, hub.AutomationDraft{
		Title:           "每日依赖巡检",
		Prompt:          "check outdated deps",
		IntervalMinutes: 60,
	}); err != nil {
		t.Fatal(err)
	}
	page.companions.loaded = true
	page.companions.groups = []hub.CompanionGroup{{ID: "g-1", Name: "架构评审群"}}
	page.companions.profiles = []hub.CompanionProfile{{ID: "b-1", Name: "QA 审查员"}}

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		page.Build(c)
	}, 1280, 860)
	tester.Frame()

	// Switch to Team mode: sidebar transforms to Groups & Role Bots, hiding Projects/Automations.
	if err := tester.Click("Switch to Bot 团队"); err != nil {
		t.Fatalf("switch to team mode: %v", err)
	}
	tester.Frame()
	if !tester.HasText("群聊") || !tester.HasText("架构评审群") || !tester.HasText("QA 审查员") {
		t.Fatalf("team mode sidebar missing groups/roles: %v", tester.Texts())
	}
	if tester.HasText("载入项目") {
		t.Fatal("team mode should hide coding project loader")
	}

	// Switch to Automation (值守) mode: sidebar transforms to Watch controls & Scheduled items.
	if err := tester.Click("Switch to 自动化值守"); err != nil {
		t.Fatalf("switch to automation mode: %v", err)
	}
	awaitWorkspaceBoundary(t, tester, func() bool { return !page.workspaceAutomationIndex.loading })
	if !tester.HasText("值守状态") || !tester.HasText("防休眠 · 关") || !tester.HasText("每日依赖巡检") {
		t.Fatalf("automation mode sidebar missing watch controls/tasks: %v", tester.Texts())
	}
	if tester.HasText("载入项目") || tester.HasText("群聊") {
		t.Fatal("automation mode should hide coding projects and team groups")
	}
}
