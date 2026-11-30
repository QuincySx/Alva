// INPUT: Real product service and SQLite, a WorkspaceFeaturesService with fake Git detection, a real TurnChangesService and the headless native window
// OUTPUT: The 数据与存储 "Git 与改动保存点" section: detected Git, confirmation copy, restart notice, missing Command Line Tools, flag-configured and enabled rows, and the live savepoint switch
// POS: [L7 Hub UI test] Proves Git is approved only after the truthful confirmation and that savepoints switch live without claiming Git is live
//go:build desktop

package hubdesktop

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/worktree"
	"github.com/egoist/mygo/ui"
)

var brewGit = hub.GitCandidate{Command: "/opt/homebrew/bin/git", Version: "git version 2.47.0"}

func installWorkspaceFeatures(t *testing.T, s *product.HubService, found hub.GitCandidate, options product.WorkspaceFeaturesOptions) {
	t.Helper()
	store := s.Store.(hub.WorkspaceFeaturesStore)
	saved, err := store.WorkspaceFeatures(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.Changes == nil {
		snapshots, err := worktree.NewTurnSnapshots(filepath.Join(t.TempDir(), "turn-changes"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if s.Changes, err = product.NewTurnChangesService(s.Store.(hub.TurnChangesStore), snapshots); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Changes.Close(context.Background()) })
	}
	changes := s.Changes
	changes.SetRecording(saved.TurnChanges || options.TurnChangesStartup)
	options.DetectGit = func(context.Context) hub.GitCandidate { return found }
	options.SetTurnChanges = func(on bool) { changes.SetRecording(on || options.TurnChangesStartup) }
	if s.WorkspaceFeatures, err = product.NewWorkspaceFeaturesService(store, saved, options); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.WorkspaceFeatures.Close(context.Background()) })
}

func openDataSettings(t *testing.T, p *NativePage) *ui.Tester {
	t.Helper()
	p.openPreferences()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if err := tester.Click("Data and storage"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.features.busy && p.Service.WorkspaceFeatures.Snapshot().Detected })
	tester.Frame()
	return tester
}

func requireTexts(t *testing.T, tester *ui.Tester, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !tester.HasText(text) {
			t.Fatalf("missing %q: %q", text, tester.Texts())
		}
	}
}

func scrollDataSettingsTo(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	for range 12 {
		viewport, ok := tester.Find("Data settings")
		box, found := tester.Find(label)
		if !ok || !found || box.Y+box.H <= viewport.Y+viewport.H && box.Y >= viewport.Y {
			return
		}
		tester.Scroll(viewport.X+viewport.W/2, viewport.Y+20, 0, box.Y+box.H-viewport.Y-viewport.H+16)
	}
}

func TestGitAndSavepointSettingsConfirmGitAndSwitchSavepointsLive(t *testing.T) {
	s, _ := fixture(t)
	installWorkspaceFeatures(t, s, brewGit, product.WorkspaceFeaturesOptions{})
	p := NewNativePage(s)
	tester := openDataSettings(t, p)
	requireTexts(t, tester, "Git 与改动保存点", "Git 访问", "git version 2.47.0", "/opt/homebrew/bin/git", "启用 Git 访问…", "改动保存点")
	scrollDataSettingsTo(t, tester, "改动保存点开关的说明")
	requireSettingsHelp(t, tester, "改动保存点开关的说明", product.TurnChangesDisclosure(p.Service.DataDirectory)[0])
	if p.workspaceTurnChangesVisible() {
		t.Fatal("查看改动 offered while savepoints are off")
	}
	limits := product.TurnChangesDisclosure(p.Service.DataDirectory)[1]
	if tester.HasText(limits) {
		t.Fatal("savepoint limits are expanded by default")
	}
	scrollDataSettingsTo(t, tester, "Savepoint storage and limits")
	if err := tester.Click("Savepoint storage and limits"); err != nil {
		t.Fatal(err)
	}
	requireTexts(t, tester, limits)
	if err := tester.Click("Savepoint storage and limits"); err != nil {
		t.Fatal(err)
	}
	viewport, _ := tester.Find("Data settings")
	tester.Scroll(viewport.X+viewport.W/2, viewport.Y+20, 0, -1200)
	saveMCPNoticeScreenshot(t, tester, "f7a-data-available.png")
	if err := tester.Click("Enable Git access"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	requireTexts(t, tester, "启用 Git 访问？", "可执行文件：/opt/homebrew/bin/git（git version 2.47.0）",
		"每一次隔离、采纳和移除都需要你单独操作并确认；启用本身不会对任何仓库执行操作。",
		"Alva 不会自动提交、合并、推送或重置；不运行仓库的 hooks 和 clean/smudge 过滤器，不读取凭据，也不联网。",
		"「项目文件」、文件标签和「Git 改动」通过 Git 只读查看文件状态与差异。查询读取你的全局 Git 配置以应用忽略规则。",
		"保存后需重启 Alva 生效：Git 访问在启动时建立，由工作树、仓库导航、会话 Tab 和 Git 保存点共用，运行中不能替换。")
	saveMCPNoticeScreenshot(t, tester, "f7a-git-confirm.png")
	store := s.Store.(hub.WorkspaceFeaturesStore)
	if saved, _ := store.WorkspaceFeatures(t.Context()); saved.Git.Enabled() {
		t.Fatal("Git approved before confirmation")
	}
	if err := tester.Click("Cancel Git access"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if _, open := tester.Find("Confirm Git access"); open || p.features.confirm {
		t.Fatal("cancel left the confirmation open")
	}
	if saved, _ := store.WorkspaceFeatures(t.Context()); saved.Git.Enabled() {
		t.Fatal("cancel approved Git")
	}
	if err := tester.Click("Enable Git access"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Confirm Git access"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.features.busy && !p.features.confirm })
	tester.Frame()
	requireTexts(t, tester, "重启后生效", "撤销启用")
	if saved, _ := store.WorkspaceFeatures(t.Context()); saved.Git.Executable != "/opt/homebrew/bin/git" || saved.Git.ApprovedAt <= 0 {
		t.Fatalf("confirmed approval not saved: %+v", saved)
	}
	if s.Worktrees != nil {
		t.Fatal("UI claimed Git live")
	}
	saveMCPNoticeScreenshot(t, tester, "f7a-git-restart.png")
	scrollDataSettingsTo(t, tester, "Turn savepoints")
	if err := tester.Click("Turn savepoints"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.features.busy })
	tester.Frame()
	if saved, _ := store.WorkspaceFeatures(t.Context()); !saved.TurnChanges || !s.Changes.Recording() || !p.workspaceTurnChangesVisible() {
		t.Fatalf("savepoint switch did not save and apply live: %+v", saved)
	}
	requireTexts(t, tester, "Git 仓库的保存点不可用")
	saveMCPNoticeScreenshot(t, tester, "f7a-savepoints-on.png")
	if err := tester.Click("Turn savepoints"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.features.busy })
	if saved, _ := store.WorkspaceFeatures(t.Context()); saved.TurnChanges || s.Changes.Recording() || p.workspaceTurnChangesVisible() {
		t.Fatalf("savepoint switch did not turn off live: %+v", saved)
	}
}

func TestGitSettingsShowMissingToolsEnabledAndStartupRows(t *testing.T) {
	s, _ := fixture(t)
	installWorkspaceFeatures(t, s, hub.GitCandidate{Problem: "需要安装 Xcode 命令行工具", NeedsCommandLineTools: true}, product.WorkspaceFeaturesOptions{})
	p := NewNativePage(s)
	tester := openDataSettings(t, p)
	requireTexts(t, tester, "需要安装 Xcode 命令行工具")
	if _, offered := tester.Find("Enable Git access"); offered {
		t.Fatal("offered to enable Git while only the shim exists")
	}
	scrollDataSettingsTo(t, tester, "Git 安装的说明")
	requireSettingsHelp(t, tester, "Git 安装的说明", "macOS 自带的 /usr/bin/git 是安装入口。在终端运行 xcode-select --install（或安装 Homebrew 的 git）后重新检测。")
	saveMCPNoticeScreenshot(t, tester, "f7a-needs-tools.png")

	enabled, _ := fixture(t)
	store := enabled.Store.(hub.WorkspaceFeaturesStore)
	if _, err := store.SaveWorkspaceFeatures(t.Context(), 1, hub.WorkspaceFeatures{Git: hub.GitAccess{Executable: brewGit.Command, Version: brewGit.Version, ApprovedAt: 1}, TurnChanges: true}); err != nil {
		t.Fatal(err)
	}
	installWorkspaceFeatures(t, enabled, brewGit, product.WorkspaceFeaturesOptions{ActiveGit: brewGit.Command})
	p = NewNativePage(enabled)
	tester = openDataSettings(t, p)
	requireTexts(t, tester, "已启用", "停用", "/opt/homebrew/bin/git")
	if tester.HasText("Git 仓库的保存点不可用") || !p.workspaceTurnChangesVisible() {
		t.Fatal("warned that savepoints need Git although Git serves this process, or hid 查看改动")
	}
	saveMCPNoticeScreenshot(t, tester, "f7a-git-enabled.png")

	flags, _ := fixture(t)
	installWorkspaceFeatures(t, flags, brewGit, product.WorkspaceFeaturesOptions{GitStartup: true, TurnChangesStartup: true, ActiveGit: "/usr/local/bin/git"})
	p = NewNativePage(flags)
	tester = openDataSettings(t, p)
	requireTexts(t, tester, "由启动参数配置", "/usr/local/bin/git")
	if _, offered := tester.Find("Enable Git access"); offered {
		t.Fatal("offered to change flag-configured Git")
	}
	scrollDataSettingsTo(t, tester, "Turn savepoints")
	if err := tester.Click("Turn savepoints"); err == nil {
		waitWorkspace(t, p, tester, func() bool { return !p.features.busy })
	}
	if !flags.Changes.Recording() || flags.WorkspaceFeatures.Snapshot().Saved.TurnChanges {
		t.Fatal("flag-configured savepoints changed from settings")
	}
	saveMCPNoticeScreenshot(t, tester, "f7a-startup.png")
}
