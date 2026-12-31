//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceModeHomesPreserveProjectDraftsAndSessions(t *testing.T) {
	s, _ := fixture(t)
	p := NewNativePage(s)
	u := workspaceShellTester(p, 1240, 850)
	u.Frame()
	if p.activeMode().ID != hub.ModeIDAssistant {
		t.Fatal("empty workspace should open on assistant")
	}
	companionType(t, u, "Message", "写一封邀请函")
	assistantHome := p.workspaceComposerDraftScope()
	project := t.TempDir()
	p.startWorkspaceTaskInProject(project)
	u.Frame()
	if p.activeMode().ID != hub.ModeIDCoding || p.workspace != project || p.model.Draft != "" || p.workspaceComposerDraftScope() == assistantHome {
		t.Fatal("opening a project did not create a separate coding workspace", p.activeMode().ID, p.model.Draft, p.workspace)
	}
	companionType(t, u, "Message", "检查改动")
	companionClick(t, u, "Switch to 极简助理")
	if p.workspace != "" || p.model.Draft != "写一封邀请函" {
		t.Fatal("lost assistant draft", p.model.Draft, p.workspace)
	}
	companionClick(t, u, "Switch to 编码工作台")
	if p.workspace != project || p.model.Draft != "检查改动" {
		t.Fatal("lost coding draft or project", p.model.Draft, p.workspace)
	}
	session, err := s.Create(t.Context(), "项目问题", project)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ensureModes().service.BindSession(session.ID, hub.ModeIDCoding); err != nil {
		t.Fatal(err)
	}
	p.selectSession(session.ID)
	waitWorkspace(t, p, u, func() bool { return !p.polling && p.detail.Session.ID == session.ID })
	p.model.Draft = "给测试补个用例"
	companionClick(t, u, "Switch to 极简助理")
	if p.selected != "" || p.model.Draft != "写一封邀请函" {
		t.Fatal("a coding session followed into assistant")
	}
	companionClick(t, u, "Switch to 编码工作台")
	if p.selected != session.ID || p.model.Draft != "给测试补个用例" {
		t.Fatal("last coding session was not restored")
	}
	waitWorkspace(t, p, u, func() bool { return !p.polling })
}

func TestWorkspaceModeFirstSendBindsBeforeExecution(t *testing.T) {
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{Demo: true, OpenStores: bootstrap.LocalStores, DataDirectory: filepath.Join(t.TempDir(), "data")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	p := NewNativePage(app.Service)
	u := workspaceShellTester(p, 1280, 860)
	waitWorkspace(t, p, u, func() bool { return !p.busy && !p.sessionLoading })
	send := func(label, mode, text string) string {
		t.Helper()
		companionClick(t, u, label)
		companionType(t, u, "Message", text)
		waitWorkspace(t, p, u, func() bool { return p.workspaceComposerSendProblem() == "" })
		u.Key(0, ui.KeyEnter)
		waitWorkspace(t, p, u, func() bool {
			return p.selected != "" && !p.busy && !p.polling && !p.Service.Runtime.HasActive() && p.model.Draft == ""
		})
		modes, err := product.NewModeService(filepath.Join(p.Service.DataDirectory, "modes"))
		if err != nil {
			t.Fatal(err)
		}
		if got := modes.SessionModeID(p.selected); got != mode {
			t.Fatalf("first message should use %s, got %q", mode, got)
		}
		return p.selected
	}
	a := send("Switch to 极简助理", hub.ModeIDAssistant, "给我列三个标题")
	b := send("Switch to 编码工作台", hub.ModeIDCoding, "解释这个项目")
	if a == b {
		t.Fatal("mode switch reused an unrelated session")
	}
	p.selectSession(a)
	if p.activeMode().ID != hub.ModeIDAssistant {
		t.Fatal("opening saved session did not restore its mode")
	}
	waitWorkspace(t, p, u, func() bool { return !p.polling })
}

func TestWorkspaceModeEnterWithoutModelOpensConnectionWithDraft(t *testing.T) {
	p := NewNativePage(defaultModelFixture(t))
	u := workspaceShellTester(p, 1280, 860)
	waitWorkspace(t, p, u, func() bool { return !p.busy && !p.sessionLoading })
	companionType(t, u, "Message", "起草一份通知")
	u.Key(0, ui.KeyEnter)
	u.Frame()
	if p.pane != "connections" || p.model.Draft != "起草一份通知" || p.selected != "" {
		t.Fatal("first Enter should open connection setup with original draft", p.pane, p.model.Draft)
	}
	settleConnections(t, p, u)
}

func TestWorkspaceModeVisualAudit(t *testing.T) {
	dir := os.Getenv("ALVA_MODE_AUDIT_DIR")
	if dir == "" {
		t.Skip("set ALVA_MODE_AUDIT_DIR to save native UI renders")
	}
	p, u := companionPage(t)
	p.switchWorkspaceMode(hub.ModeIDAssistant)
	u.SetTitleBar(ui.TitleBar{Height: 36, Left: 86})
	shot := func(name string) {
		t.Helper()
		for _, option := range []struct {
			width, height int
			dark          bool
			name          string
		}{
			{1280, 820, false, "light"}, {1280, 820, true, "dark"}, {846, 650, false, "narrow"}, {846, 650, true, "narrow-dark"},
		} {
			u.SetSize(option.width, option.height)
			u.SetDark(option.dark)
			u.Frame()
			u.Frame()
			saveBotTestPNG(t, u, dir, name+"-"+option.name+".png")
		}
		u.SetSize(1280, 820)
		u.SetDark(false)
		u.Frame()
	}
	shot("assistant")
	companionClick(t, u, "Switch to 编码工作台")
	shot("coding")
	companionClick(t, u, "Switch to Bot 团队")
	waitWorkspace(t, p, u, func() bool { return p.companions.loaded && !p.companions.busy })
	shot("team")
	companionClick(t, u, "Create primary Bot")
	waitWorkspace(t, p, u, func() bool { return !p.companions.busy && p.companions.profile.ID != "" })
	shot("primary")
	createCompanionUI(t, p, u, "文案")
	createCompanionUI(t, p, u, "设计")
	companionClick(t, u, "New companion group")
	companionType(t, u, "Companion group name", "春季发布会")
	companionClick(t, u, "Group member 文案")
	companionClick(t, u, "Group member 设计")
	shot("new-group")
	companionClick(t, u, "Save companion group")
	waitWorkspace(t, p, u, func() bool { return !p.companions.busy && p.companions.editor == "" })
	companionClick(t, u, "Choose group recipients")
	shot("picker")
	companionClick(t, u, "Mention companion 文案")
	companionClick(t, u, "Choose group recipients")
	companionClick(t, u, "Mention companion 设计")
	companionType(t, u, "Companion group message", "为春季发布会准备一张宣传海报")
	shot("group")
	companionClick(t, u, "Approve group accounts and billing routes")
	companionClick(t, u, "Send companion group round")
	waitWorkspace(t, p, u, func() bool { return !p.companions.busy && !p.companions.running })
	shot("replies")
	companionClick(t, u, "Switch to 自动化值守")
	waitWorkspace(t, p, u, func() bool { return !p.workspaceAutomationIndex.loading })
	shot("automation")
}

func TestWorkspaceModeBackRestoresHomesInsteadOfBotPrivateSession(t *testing.T) {
	p, u := companionPage(t)
	p.switchWorkspaceMode(hub.ModeIDAssistant)
	u.Frame()
	companionType(t, u, "Message", "写邀请")
	companionClick(t, u, "Switch to 编码工作台")
	companionType(t, u, "Message", "检查项目")
	p.navigateBackRoute(nil)
	u.Frame()
	if p.activeMode().ID != hub.ModeIDAssistant || p.model.Draft != "写邀请" {
		t.Fatal("Back did not distinguish empty mode homes", p.activeMode().ID, p.model.Draft)
	}
	p.navigateForward(nil)
	u.Frame()
	if p.activeMode().ID != hub.ModeIDCoding || p.model.Draft != "检查项目" {
		t.Fatal("Forward did not remount coding", p.activeMode().ID, p.model.Draft)
	}
	companionClick(t, u, "Switch to Bot 团队")
	createCompanionUI(t, p, u, "编辑")
	companionClick(t, u, "Approve companion account and billing route")
	companionClick(t, u, "Open companion private conversation")
	waitWorkspace(t, p, u, func() bool { return !p.companions.busy && !p.polling && p.companions.conversation.SessionID != "" })
	private := p.companions.conversation.SessionID
	companionType(t, u, "Companion message", "只给编辑看")
	checkCoding := func() {
		t.Helper()
		u.Frame()
		if p.pane != "" || p.activeMode().ID != hub.ModeIDCoding || p.selected != "" || p.model.Draft != "检查项目" {
			t.Fatal("revealed a private session or lost the coding draft", p.pane, p.activeMode().ID, p.selected, p.model.Draft)
		}
	}
	p.navigateBackRoute(nil)
	checkCoding()
	p.navigateForward(nil)
	waitWorkspace(t, p, u, func() bool { return !p.companions.busy && !p.polling })
	if p.pane != "companions" || p.activeMode().ID != hub.ModeIDTeam || p.selected != private || p.companions.prompt != "只给编辑看" {
		t.Fatal("private session or bot draft lost", p.pane, p.selected, p.companions.prompt)
	}
	p.setPane("")
	checkCoding()
	companionClick(t, u, "Switch to 自动化值守")
	waitWorkspace(t, p, u, func() bool { return !p.workspaceAutomationIndex.loading })
	p.navigateBackRoute(nil)
	checkCoding()
	if p.Service.Runtime.HasActive() {
		t.Fatal("navigation started an execution")
	}
}

func TestWorkspaceModeLegacyCustomModesReadSwitchAndDelete(t *testing.T) {
	s := preferenceFixture(t)
	modesDir := filepath.Join(s.DataDirectory, "modes")
	if err := os.MkdirAll(modesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyTravel := `{"schemaVersion":1,"id":"custom-travel","name":"旅行助理","shortName":"旅行助理","ui":{"sidebar":"simple","rightPanels":["web-reader"],"composer":["files"],"showStatusBar":true},"ai":{"capabilityPacks":["web","files-readonly"],"memoryScope":"none"}}`
	if err := os.WriteFile(filepath.Join(modesDir, "custom-travel.json"), []byte(legacyTravel), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	u := workspaceShellTester(p, 1280, 820)
	u.Frame()
	if _, ok := u.Find("新建自定义模式"); ok {
		t.Fatal("manual custom mode creator button should not exist")
	}
	companionClick(t, u, "Switch to 旅行助理")
	a := p.activeMode()
	if a.ID != "custom-travel" || a.Name != "旅行助理" || a.UI.Sidebar != hub.ModeSidebarSimple || product.ResolveModePolicy(a).EnableCoding || !a.AI.IsolatePlugins || a.AI.MemoryScope != hub.ModeMemoryScopeNone {
		t.Fatal("legacy custom mode did not load and normalize cleanly", a)
	}
	// Deleting a legacy custom mode falls back cleanly to an official mode without crashing.
	if err := p.ensureModes().service.Delete("custom-travel"); err != nil {
		t.Fatalf("delete legacy custom mode: %v", err)
	}
	u.Frame()
	if p.activeMode().ID != hub.ModeIDCoding {
		t.Fatalf("expected fallback to coding after deleting active legacy mode, got %q", p.activeMode().ID)
	}
	if _, ok := u.Find("Switch to 旅行助理"); ok {
		t.Fatal("deleted legacy custom mode still rendered")
	}
}

func TestWorkspaceModeFirstConnectionFindsCredentialIssuerByPlanOrModel(t *testing.T) {
	p := NewNativePage(defaultModelFixture(t))
	u := workspaceShellTester(p, 1050, 700)
	p.openFirstConnection()
	settleConnections(t, p, u)
	for _, term := range []string{"深度求索", "DeepSeek", "DeepSeek Token Plan", "token-plan", "OpenCodeGo", "套餐"} {
		connectionType(t, u, "Search connection sources", term)
		u.Frame()
		if _, ok := u.Find("Add OpenCodeGo connection"); !ok {
			t.Fatal("missing plan", term)
		}
		both := term == "深度求索" || term == "DeepSeek"
		if _, ok := u.Find("Add DeepSeek connection"); ok != both {
			t.Fatal("confused direct and reseller credentials", term)
		}
	}
	connectionClick(t, u, "Add OpenCodeGo connection")
	if !u.HasText("OpenCode Go API Key") || p.connections.source != "OpenCodeGo" {
		t.Fatal("lost selected credential issuer", u.Texts())
	}
}

func TestWorkspaceModeUnpagedProjectSelectRestoresOrigin(t *testing.T) {
	s, _ := fixture(t)
	p := NewNativePage(s)
	u := workspaceShellTester(p, 1040, 780)
	u.Frame()
	companionType(t, u, "Message", "助理草稿")
	session, err := s.Create(t.Context(), "未分页项目", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.sessions = nil
	p.selectSession(session.ID)
	waitWorkspace(t, p, u, func() bool { return !p.polling && p.detail.Session.ID == session.ID })
	if p.activeMode().ID != hub.ModeIDCoding || p.modes.chatID != hub.ModeIDCoding {
		t.Fatal("project detail did not select coding", p.activeMode().ID, p.problem)
	}
	if cur, ok := p.router.history.Current(); !ok || cur != p.currentRoute() {
		t.Fatal("stale navigation history after classification", cur)
	}
	p.switchWorkspaceMode(hub.ModeIDAssistant)
	u.Frame()
	if p.selected != "" || p.model.Draft != "助理草稿" {
		t.Fatal("lost original assistant home", p.selected, p.model.Draft)
	}
}

func TestWorkspaceModeShortcutsFollowSidebarReadingOrder(t *testing.T) {
	p, u := companionPage(t)
	p.switchWorkspaceMode(hub.ModeIDAssistant)
	u.Frame()
	for _, row := range []struct {
		key ui.Key
		id  string
	}{{ui.Key2, hub.ModeIDCoding}, {ui.Key3, hub.ModeIDTeam}, {ui.Key4, hub.ModeIDAutomation}, {ui.Key1, hub.ModeIDAssistant}} {
		u.Key(ui.Cmd, row.key)
		u.Frame()
		if p.activeMode().ID != row.id {
			t.Fatal("shortcut did not match sidebar", row.key, p.activeMode().ID, p.problem)
		}
		waitWorkspace(t, p, u, func() bool {
			return !p.busy && !p.paneBusy && !p.companions.busy && !p.workspaceAutomationIndex.loading
		})
	}
}
