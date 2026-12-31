//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	memorysqlite "github.com/QuincySx/Alva/platform/storage/memory"
	"github.com/QuincySx/Alva/sdk/agent/memory"
	"github.com/egoist/mygo/ui"
)

func TestSettingsMCPManagementOpensEditorAndConfirmationAtCompactSize(t *testing.T) {
	service, _ := fixture(t)
	scope := product.SettingsScope{App: true}
	view, err := service.Settings.Load(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	desired := view.Capabilities
	for i := range 16 {
		id := fmt.Sprintf("server-%02d", i)
		desired.MCP = append(desired.MCP, hub.MCPServer{ID: id, Name: id, Command: "/bin/echo"})
	}
	if _, err = service.Settings.Save(t.Context(), scope, product.SectionMCP, view.Fingerprints[product.SectionMCP], desired); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.openWorkspaceSettingsCategory("plugins")
	tester := ui.NewTester(workspaceStaticView(p), 960, 680)
	awaitSettingsForm(t, tester, p)
	saveMCPNoticeScreenshot(t, tester, "settings-plugins-compact.png")

	row, found := tester.Find("Open MCP 服务器")
	if !found {
		t.Fatal("MCP management row is missing")
	}
	// Hit the label side of the row, away from the chevron.
	tester.ClickAt(row.X+22, row.Y+row.H/2)
	awaitSettingsForm(t, tester, p)
	if p.pane != "settings" {
		t.Fatalf("clicking the management row left pane at %s", p.pane)
	}
	settingsClick(t, tester, p, "Edit MCP server server-00")
	editor, open := tester.Find("MCP server editor")
	input, visible := tester.Find("命令输入")
	if !open || !visible || input.Y < editor.Y || input.Y+input.H > editor.Y+editor.H {
		t.Fatalf("editor did not open in view after editing the first server: editor=%+v input=%+v", editor, input)
	}
	if _, listed := tester.Find("MCP server server-00"); listed {
		t.Fatal("server list competes with active editor")
	}
	saveMCPNoticeScreenshot(t, tester, "settings-mcp-editor-compact.png")
	settingsClick(t, tester, p, "Cancel MCP edit")
	settingsClick(t, tester, p, "Delete MCP server server-00")
	if _, open = tester.Find("Settings confirmation"); !open || !tester.Focused("Cancel confirmation") {
		t.Fatal("confirmation failed to open with keyboard focus on Cancel")
	}
	saveMCPNoticeScreenshot(t, tester, "settings-mcp-confirm-compact.png")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.settingsForm.confirm != nil || len(p.settingsForm.view.Capabilities.MCP) != 16 {
		t.Fatal("Escape did not close the confirmation without deleting")
	}
	list, ok := tester.Find("MCP server settings")
	if !ok {
		t.Fatal("MCP list is missing after cancel")
	}
	tester.Scroll(list.X+list.W/2, list.Y+20, 0, 5000)
	settingsClick(t, tester, p, "Edit MCP server server-15")
	settingsClick(t, tester, p, "Cancel MCP edit")
	end, ok := tester.Find("Edit MCP server server-15")
	if !ok || end.Y < list.Y || end.Y+end.H > list.Y+list.H {
		t.Fatalf("cancel did not restore the last server to view: list=%+v edit=%+v", list, end)
	}
}

func TestWorkspaceProjectMemoryControlsBrowseEditAndConfirmDeletion(t *testing.T) {
	service, page, tester, _ := settingsPageFixture(t, "project memory")
	store, err := memorysqlite.Open(t.Context(), filepath.Join(t.TempDir(), "memory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	backend, err := store.Bind("visible-project")
	if err != nil {
		t.Fatal(err)
	}
	if err = memory.NewService(backend, memory.NoopEmbeddingProvider{}).StoreEntry(t.Context(), "desktop-checks", "旧桌面端测试命令", "project"); err != nil {
		t.Fatal(err)
	}
	workspace := page.detail.Session.Workspace
	service.Memory = product.NewWorkspaceMemoryService(service.Conversations, func(_ context.Context, selectedWorkspace string) (memory.Backend, error) {
		if selectedWorkspace != workspace {
			t.Errorf("wrong workspace reached catalog: %s", selectedWorkspace)
		}
		return backend, nil
	})
	page.openSettings()
	tester.Frame()
	if err = tester.Click("管理项目记忆"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, page, tester, func() bool { return page.projectMemory != nil && !page.projectMemory.loading })
	if err = tester.Click("Open memory desktop-checks"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, page, tester, func() bool { return page.projectMemory.savedText == "旧桌面端测试命令" })
	settingsType(t, tester, "Memory text", "新桌面端测试命令")
	if err = tester.Click("Save memory"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, page, tester, func() bool { return page.projectMemory.savedText == "新桌面端测试命令" })
	if err = tester.Click("Delete memory"); err != nil {
		t.Fatal(err)
	}
	if entries, err := backend.FTSSearch(t.Context(), "测试", 2); err != nil || len(entries) != 1 {
		t.Fatal("opening confirmation removed the entry", entries, err)
	}
	if err = tester.Click("Confirm memory deletion"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, page, tester, func() bool { return !page.projectMemory.loading && len(page.projectMemory.files) == 0 })
}

func settingsPageFixture(t *testing.T, title string) (*product.HubService, *NativePage, *ui.Tester, chan struct{}) {
	t.Helper()
	service, requests := fixture(t)
	session, err := service.Create(t.Context(), title, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.selected = session.ID
	p.detail, err = service.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1500, 2200)
	if err = workspaceTestSettingsCategory(tester, "Plugins and tools"); err != nil {
		t.Fatal(err)
	}
	awaitSettingsForm(t, tester, p)
	done := make(chan struct{})
	t.Cleanup(func() {
		close(done)
		if service.Runtime.HasActive() || len(requests) != 0 {
			t.Error("settings observation, save or approval started execution")
		}
	})
	return service, p, tester, done
}

func settingsClick(t *testing.T, tester *ui.Tester, p *NativePage, label string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
	awaitSettingsForm(t, tester, p)
}

func settingsType(t *testing.T, tester *ui.Tester, label, text string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type(text)
	tester.Frame()
}

func effective(t *testing.T, service *product.HubService, p *NativePage) hub.Settings {
	t.Helper()
	value, err := service.EffectiveSettings(t.Context(), p.selected)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

// enableWithConfirmation toggles a host switch, which must ask before acting.
func enableWithConfirmation(t *testing.T, tester *ui.Tester, p *NativePage, kind, item string) {
	t.Helper()
	toggle := "Toggle " + kind
	if item != "" {
		toggle += " " + item
	}
	settingsClick(t, tester, p, toggle)
	if p.settingsForm.confirm == nil {
		t.Fatal("host switch enabled without asking")
	}
	if state, _ := p.settingsForm.view.Item(kind, item); state.Enabled {
		t.Fatal("switch changed before confirmation")
	}
	settingsClick(t, tester, p, "Confirm enable-"+kind+"-"+item)
	if p.settingsForm.problem != "" || len(p.settingsForm.errors) != 0 {
		t.Fatal("enable failed", p.settingsForm.problem, p.settingsForm.errors)
	}
}

func TestNativeShellSettingsDefaultOnAndCustomExecutableNeedsApproval(t *testing.T) {
	service, p, tester, _ := settingsPageFixture(t, "project tests")
	settingsClick(t, tester, p, "Open 工具")
	// Built-in OS shell is enabled by default (guarded per command by PermissionAsk).
	if shell := effective(t, service, p).Tools.Shell; shell.Executable != "" || !shell.Enabled || !shell.HostAccessApproved {
		t.Fatal("built-in shell was not enabled by default", shell)
	}
	// Turning the built-in shell off and back on takes effect without custom approval.
	settingsClick(t, tester, p, "Toggle shell")
	if shell := effective(t, service, p).Tools.Shell; shell.Enabled || shell.HostAccessApproved {
		t.Fatal("built-in shell could not be disabled", shell)
	}
	settingsClick(t, tester, p, "Toggle shell")
	if shell := effective(t, service, p).Tools.Shell; !shell.Enabled || !shell.HostAccessApproved {
		t.Fatal("built-in shell could not be re-enabled", shell)
	}

	// Saving a custom executable requires explicit enablement and workspace approval.
	executable := filepath.Join(t.TempDir(), "not-started-shell")
	settingsType(t, tester, "Shell 可执行文件输入", executable)
	settingsClick(t, tester, p, "Save tools")
	if shell := effective(t, service, p).Tools.Shell; shell.Executable != executable || shell.Enabled || shell.HostAccessApproved {
		t.Fatal("custom shell save did not separate configuration from approval", shell)
	}
	enableWithConfirmation(t, tester, p, hub.CapabilityShell, "")
	if shell := effective(t, service, p).Tools.Shell; shell.Executable != executable || !shell.Enabled || !shell.HostAccessApproved {
		t.Fatal("confirmed custom executable was not approved for this workspace", shell)
	}
}

func TestNativeBrowserSettingsNeverLaunchOnSaveOrApproval(t *testing.T) {
	service, p, tester, _ := settingsPageFixture(t, "browser preferences")
	settingsClick(t, tester, p, "Open 浏览器工具")
	browser := filepath.Join(t.TempDir(), "not-started-browser")
	settingsType(t, tester, "浏览器可执行文件输入", browser)
	settingsClick(t, tester, p, "Save browser")
	if value := effective(t, service, p); value.Browser.Executable != browser || value.Browser.Enabled || value.Browser.HostAccessApproved {
		t.Fatal("browser save self-approved", value.Browser, p.settingsForm.problem, p.settingsForm.errors)
	}
	enableWithConfirmation(t, tester, p, hub.CapabilityBrowser, "")
	if value := effective(t, service, p); !value.Browser.Enabled || !value.Browser.HostAccessApproved {
		t.Fatal("browser approval for this workspace not saved")
	}
	settingsType(t, tester, "浏览器可执行文件输入", browser+"-changed")
	settingsClick(t, tester, p, "Save browser")
	if value := effective(t, service, p); value.Browser.Enabled || value.Browser.HostAccessApproved {
		t.Fatal("browser edit retained its approval")
	}
	if state, _ := p.settingsForm.view.Item(hub.CapabilityBrowser, ""); !state.Enabled || !state.NeedsApproval || !tester.HasText("工作区待批准") {
		t.Fatal("changed configuration does not ask for workspace approval", state)
	}
}

func TestNativeCommandsAndMemorySettingsDoNotRunOnSaveOrApprove(t *testing.T) {
	service, p, tester, _ := settingsPageFixture(t, "capability preferences")
	settingsClick(t, tester, p, "Toggle memory")
	if p.settingsForm.confirm != nil || !effective(t, service, p).PersistentMemory {
		t.Fatal("memory opt-in not saved")
	}
	if _, err := os.Stat(filepath.Join(service.DataDirectory, "memory")); !os.IsNotExist(err) {
		t.Fatal("preference created memory authority before execution", err)
	}
	settingsClick(t, tester, p, "Open Hooks 与诊断")
	settingsClick(t, tester, p, "Add hook")
	settingsType(t, tester, "标识输入", "explicit")
	settingsType(t, tester, "命令输入", filepath.Join(t.TempDir(), "not-started-fixture"))
	settingsClick(t, tester, p, "Save command")
	if value := effective(t, service, p); len(value.Commands.Hooks) != 1 || value.Commands.Hooks[0].Enabled || value.Commands.Hooks[0].HostAccessApproved {
		t.Fatal("command form imported approval", value.Commands, p.settingsForm.errors)
	}
	enableWithConfirmation(t, tester, p, hub.CapabilityHook, "explicit")
	if value := effective(t, service, p); !value.Commands.Hooks[0].Enabled || !value.Commands.Hooks[0].HostAccessApproved {
		t.Fatal("command consent not saved")
	}
}

func TestNativeCommandFormReportsChineseFieldErrors(t *testing.T) {
	service, p, tester, _ := settingsPageFixture(t, "command errors")
	settingsClick(t, tester, p, "Open Hooks 与诊断")
	settingsClick(t, tester, p, "Add hook")
	settingsType(t, tester, "标识输入", "bad id")
	settingsType(t, tester, "命令输入", "relative/tool")
	settingsClick(t, tester, p, "Save command")
	if !tester.HasText("请先修正标红的字段") || !tester.HasText("命令须是绝对路径") || !tester.HasText("标识须唯一") {
		t.Fatal("field errors were not shown", p.settingsForm.errors)
	}
	if value := effective(t, service, p); len(value.Commands.Hooks) != 0 {
		t.Fatal("invalid command was saved")
	}
	if p.settingsForm.editor == nil {
		t.Fatal("invalid save discarded the draft")
	}
}

func TestNativeAEPInspectAndApprovalAreExplicitWithoutExecution(t *testing.T) {
	service, p, tester, _ := settingsPageFixture(t, "Native Plugin settings")
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "alva.toml"), []byte("name='native-ui-fixture'\nversion='1'\nruntime='python'\nentry='plugin.py'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "plugin.py"), []byte("# Never executed during inspection\n"), 0600); err != nil {
		t.Fatal(err)
	}
	settingsClick(t, tester, p, "Open 扩展插件")
	settingsClick(t, tester, p, "Add AEP plugin")
	settingsType(t, tester, "源目录输入", source)
	if tester.HasText("解释器（JS/Python）输入") {
		t.Fatal("empty extension form shows interpreter settings before a runtime is chosen")
	}
	settingsClick(t, tester, p, "Show interpreter settings")
	settingsType(t, tester, "解释器（JS/Python）输入", filepath.Join(source, "explicit-not-started-interpreter"))
	settingsClick(t, tester, p, "Inspect and save AEP")
	value := effective(t, service, p)
	if len(value.AEP) != 1 || value.AEP[0].Enabled || len(value.AEP[0].SHA256) != 64 || value.AEP[0].Name != "native-ui-fixture" {
		t.Fatal("inspection bypassed the disabled pin", value.AEP, p.settingsForm.problem, p.settingsForm.errors)
	}
	enableWithConfirmation(t, tester, p, hub.CapabilityAEP, value.AEP[0].ID)
	if value = effective(t, service, p); !value.AEP[0].Enabled || !value.AEP[0].HostAccessApproved {
		t.Fatal("explicit approval not durable")
	}
}

func TestNativeMediaSettingsSaveDisabledAndRequireIndependentDecoderConsent(t *testing.T) {
	service, p, tester, _ := settingsPageFixture(t, "media preferences")
	settingsClick(t, tester, p, "Open 媒体工具")
	if effective(t, service, p).MediaEnabled {
		t.Fatal("media enabled by opening preferences")
	}
	settingsClick(t, tester, p, "Toggle media")
	settingsType(t, tester, "ffmpeg 路径输入", filepath.Join(t.TempDir(), "not-started-ffmpeg"))
	settingsType(t, tester, "ffprobe 路径输入", filepath.Join(t.TempDir(), "not-started-ffprobe"))
	settingsClick(t, tester, p, "Save media")
	if value := effective(t, service, p); !value.MediaEnabled || value.MediaDecoder.FFmpeg == "" || value.MediaDecoder.Enabled || value.MediaDecoder.HostAccessApproved {
		t.Fatal("decoder save self-approved", value.MediaDecoder, p.settingsForm.errors)
	}
	enableWithConfirmation(t, tester, p, hub.CapabilityDecoder, "")
	if value := effective(t, service, p); !value.MediaDecoder.Enabled || !value.MediaDecoder.HostAccessApproved {
		t.Fatal("separate host consent not saved")
	}
	settingsType(t, tester, "ffmpeg 路径输入", filepath.Join(t.TempDir(), "changed-ffmpeg"))
	settingsClick(t, tester, p, "Save media")
	if value := effective(t, service, p); value.MediaDecoder.Enabled || value.MediaDecoder.HostAccessApproved {
		t.Fatal("decoder edits retained prior approval")
	}
}

func TestNativeSettingsResetAsksAndRestoresDefaults(t *testing.T) {
	service, p, tester, _ := settingsPageFixture(t, "reset")
	settingsClick(t, tester, p, "Open 浏览器工具")
	settingsType(t, tester, "浏览器可执行文件输入", "/Applications/Fixture")
	settingsClick(t, tester, p, "Save browser")
	settingsClick(t, tester, p, "Reset browser to defaults")
	if p.settingsForm.confirm == nil || effective(t, service, p).Browser.Executable == "" {
		t.Fatal("reset acted without confirmation")
	}
	settingsClick(t, tester, p, "Confirm reset-browser")
	if effective(t, service, p).Browser.Executable != "" || *p.settingsForm.editor.str("executable") != "" {
		t.Fatal("reset did not restore defaults")
	}
}

func TestSettingsBrowserSecondaryFieldsPreserveDraftAndShowFailures(t *testing.T) {
	_, p, tester, _ := settingsPageFixture(t, "browser options")
	settingsClick(t, tester, p, "Open 浏览器工具")
	if tester.HasText("启动超时（毫秒）输入") || !tester.HasText("浏览器可执行文件输入") {
		t.Fatal("browser setup has the wrong initial fields")
	}
	settingsClick(t, tester, p, "Show browser settings")
	settingsType(t, tester, "浏览器可执行文件输入", filepath.Join(t.TempDir(), "not-started-browser"))
	settingsType(t, tester, "启动超时（毫秒）输入", "invalid")
	settingsClick(t, tester, p, "Show browser settings")
	if tester.HasText("启动超时（毫秒）输入") {
		t.Fatal("secondary browser fields did not collapse")
	}
	settingsClick(t, tester, p, "Save browser")
	if !tester.HasText("启动超时（毫秒）输入") || p.settingsForm.errors.For("browser.startup_timeout") == "" || *p.settingsForm.editor.str("startup") != "invalid" {
		t.Fatal("invalid hidden draft was lost or not revealed", p.settingsForm.errors)
	}
	settingsType(t, tester, "启动超时（毫秒）输入", "1500")
	settingsClick(t, tester, p, "Save browser")
	settingsClick(t, tester, p, "Reload browser")
	if p.settingsForm.view.Capabilities.Browser.StartupTimeoutMS != 1500 || !tester.HasText("启动超时（毫秒）输入") {
		t.Fatal("saved custom timeout was not visible on reload", p.settingsForm.errors, p.settingsForm.problem)
	}
}

func TestSettingsFilterInterfacePluginsDoesNotChangeSwitches(t *testing.T) {
	s := preferenceFixture(t)
	p := NewNativePage(s)
	p.setPane("ui-plugins")
	tester, _ := preferenceTester(p)
	revision := s.Preferences.Snapshot().Revision
	settingsType(t, tester, "Filter interface plugins", "middle.chart")
	if !tester.HasText("启用图表") || tester.HasText("启用表格") {
		t.Fatal("plugin filter did not narrow the list", tester.Texts())
	}
	settingsType(t, tester, "Filter interface plugins", "none-found")
	if !tester.HasText("没有匹配的界面插件") {
		t.Fatal("missing no results state")
	}
	if err := tester.Click("Clear plugin filter"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("启用表格") || !tester.HasText("启用图表") || s.Preferences.Snapshot().Revision != revision || p.uiPluginSettings.saving {
		t.Fatal("filter changed plugin settings or did not restore the list")
	}
}

func TestNativeShellSandboxSettingsToggleSaveReloadAndReset(t *testing.T) {
	origSupported := shellSandboxSupported
	shellSandboxSupported = func() bool { return true }
	t.Cleanup(func() { shellSandboxSupported = origSupported })

	service, p, tester, _ := settingsPageFixture(t, "shell sandbox")
	settingsClick(t, tester, p, "Open 工具")

	// Initially off: allow-network switch is hidden.
	if tester.HasText("允许沙箱联网") {
		t.Fatal("sandbox allow-network switch visible before OS sandbox is enabled")
	}
	if shell := effective(t, service, p).Tools.Shell; shell.Sandbox.Enabled || shell.Sandbox.AllowNetwork {
		t.Fatalf("shell sandbox unexpectedly enabled by default: %+v", shell.Sandbox)
	}

	// Toggle OS sandbox on -> allow-network appears -> toggle allow-network on -> save.
	if err := tester.Click("Toggle tools.shell.sandbox.enabled"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("允许沙箱联网") {
		t.Fatal("sandbox allow-network switch did not appear after enabling OS sandbox")
	}
	if err := tester.Click("Toggle tools.shell.sandbox.allow_network"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	settingsClick(t, tester, p, "Save tools")
	if p.settingsForm.problem != "" || len(p.settingsForm.errors) != 0 {
		t.Fatalf("saving shell sandbox failed: problem=%q errors=%v", p.settingsForm.problem, p.settingsForm.errors)
	}

	// Default shell remains enabled without requiring custom-executable approval.
	if shell := effective(t, service, p).Tools.Shell; !shell.Enabled || !shell.HostAccessApproved || !shell.Sandbox.Enabled || !shell.Sandbox.AllowNetwork {
		t.Fatalf("saved shell sandbox did not take effect on default shell: %+v", shell)
	}
	if state, _ := p.settingsForm.view.Item(hub.CapabilityShell, ""); state.Host || state.NeedsApproval {
		t.Fatalf("enabling OS sandbox falsely required custom workspace approval: %+v", state)
	}

	// Unsaved draft toggle is discarded on reload and persisted values remain.
	if err := tester.Click("Toggle tools.shell.sandbox.enabled"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tester.HasText("允许沙箱联网") {
		t.Fatal("turning off OS sandbox draft did not hide allow-network switch")
	}
	settingsClick(t, tester, p, "Reload tools")
	if !*p.settingsForm.editor.flag("shell.sandbox.enabled") || !*p.settingsForm.editor.flag("shell.sandbox.allow_network") || !tester.HasText("允许沙箱联网") {
		t.Fatal("reload did not restore persisted shell sandbox settings")
	}

	// Reset restores defaults.
	settingsClick(t, tester, p, "Reset tools to defaults")
	if p.settingsForm.confirm == nil {
		t.Fatal("reset tools did not ask for confirmation")
	}
	settingsClick(t, tester, p, "Confirm reset-tools")
	if shell := effective(t, service, p).Tools.Shell; shell.Sandbox.Enabled || shell.Sandbox.AllowNetwork || !shell.Enabled {
		t.Fatalf("reset tools did not restore default shell sandbox state: %+v", shell)
	}
	if *p.settingsForm.editor.flag("shell.sandbox.enabled") || tester.HasText("允许沙箱联网") {
		t.Fatal("reset tools did not clear sandbox editor state")
	}

	// Unsupported OS shows short badge and prevents toggling on.
	shellSandboxSupported = func() bool { return false }
	tester.Frame()
	if !tester.HasText("当前系统暂不支持") {
		t.Fatal("unsupported OS badge missing when sandbox is unavailable")
	}
	_ = tester.Click("Toggle tools.shell.sandbox.enabled")
	tester.Frame()
	if *p.settingsForm.editor.flag("shell.sandbox.enabled") {
		t.Fatal("disabled OS sandbox switch toggled on when unsupported")
	}
}
