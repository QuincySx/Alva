// INPUT: Real product SQLite fixtures, SettingsService, the headless native window and env-gated PNG output
// OUTPUT: Settings › 权限与安全 with and without a task, confirmed Full default, current-task tier change, approval revoke and home/first-Send default propagation
// POS: [L7 Hub UI tests] Proves the page edits real stored values and never changes an existing session from the default
//go:build desktop

package hubdesktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

// saveSecurityScreenshot writes a PNG when ALVA_F2_SCREENSHOT_DIR is set.
func saveSecurityScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_F2_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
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

// clickComposerMenuItem clicks the index-th row of the open composer menu. The
// Settings page shows the same tier titles in its default rows, so a title
// alone would find those first.
func clickComposerMenuItem(t *testing.T, tester *ui.Tester, index int) {
	t.Helper()
	menu, ok := tester.Find("Composer menu contents")
	if !ok {
		t.Fatal("composer menu is not open")
	}
	row := float32(workspaceNavigationRowHeight)
	tester.ClickAt(menu.X+menu.W/2, menu.Y+float32(index)*(row+4)+row/2)
}

func openSecurityPage(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	p.openWorkspaceSettingsCategory("security")
	waitWorkspace(t, p, tester, func() bool {
		return p.pane == "settings-security" && p.settingsForm.loaded && !p.settingsForm.loading && p.security.loaded && !p.security.loading
	})
}

func storedDefaultPermission(t *testing.T, service *product.HubService) hub.PermissionPolicy {
	t.Helper()
	view, err := service.Settings.Load(context.Background(), product.SettingsScope{App: true})
	if err != nil {
		t.Fatal(err)
	}
	return view.DefaultPermission
}

func TestSecuritySettingsWithoutTaskSavesTheNewTaskDefault(t *testing.T) {
	service, requests := fixture(t)
	existing, err := service.Create(t.Context(), "existing task", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openSecurityPage(t, p, tester)
	for _, text := range []string{"新任务的默认权限", "每次询问", "自动审批", "完全访问", "当前任务", "尚未选择任务", "已批准的工作区", "还没有在任何工作区批准过"} {
		if !tester.HasText(text) {
			t.Fatal("security page without a task is missing", text, tester.Texts())
		}
	}
	if _, plan := tester.Find("计划模式"); plan {
		t.Fatal("Plan mode is not a permission tier")
	}
	saveSecurityScreenshot(t, tester, "01-security-no-task.png")
	connectionClick(t, tester, "Save default permission")
	if p.settingsForm.saving || storedDefaultPermission(t, service) != hub.PermissionAsk {
		t.Fatal("Save without a change wrote the default")
	}
	connectionClick(t, tester, "自动审批")
	if storedDefaultPermission(t, service) != hub.PermissionAsk {
		t.Fatal("choosing a row saved before Save")
	}
	connectionClick(t, tester, "Save default permission")
	waitWorkspace(t, p, tester, func() bool { return !p.settingsForm.saving && p.settingsForm.notice != "" })
	if storedDefaultPermission(t, service) != hub.PermissionAuto || !tester.HasText("新任务从「自动审批」开始") {
		t.Fatal("Save did not commit the default or show its receipt", p.settingsForm.problem)
	}
	connectionClick(t, tester, "完全访问")
	connectionClick(t, tester, "Save default permission")
	if p.settingsForm.confirm == nil || !tester.HasText("会计费的操作仍询问") || storedDefaultPermission(t, service) != hub.PermissionAuto {
		t.Fatal("Full default saved without the scope confirmation")
	}
	saveSecurityScreenshot(t, tester, "02-security-full-confirmation.png")
	connectionClick(t, tester, "Cancel confirmation")
	if storedDefaultPermission(t, service) != hub.PermissionAuto {
		t.Fatal("cancel changed the default")
	}
	connectionClick(t, tester, "Save default permission")
	connectionClick(t, tester, "Confirm default-full")
	waitWorkspace(t, p, tester, func() bool { return !p.settingsForm.saving && p.settingsForm.notice != "" })
	if storedDefaultPermission(t, service) != hub.PermissionFull {
		t.Fatal("confirmed Full default not committed", p.settingsForm.problem)
	}
	saveSecurityScreenshot(t, tester, "03-security-saved-receipt.png")
	// The home composer follows the committed default at once; a new session
	// starts from it and the existing session keeps its own tier.
	p.setPane("")
	tester.Frame()
	if p.workspacePermissionPolicy() != hub.PermissionFull {
		t.Fatal("home composer did not follow the saved default", p.workspacePermissionPolicy())
	}
	created, err := service.Create(t.Context(), "new task", "")
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]hub.PermissionPolicy{existing.ID: hub.PermissionAsk, created.ID: hub.PermissionFull} {
		settings, err := service.Store.Settings(t.Context(), id)
		if err != nil || settings.PermissionPolicy.Effective() != want {
			t.Fatal("default reached an existing session or missed a new one", id, settings.PermissionPolicy, err)
		}
	}
	if p.selected != "" || len(requests) != 0 || service.Runtime.HasActive() {
		t.Fatal("the page selected, created or executed work")
	}
}

func TestSecuritySettingsWithTaskChangesItsTierAndRevokesApprovals(t *testing.T) {
	service, requests := fixture(t)
	owner, err := service.Create(t.Context(), "Selected task", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope := product.SettingsScope{App: true, SessionID: owner.ID}
	view, err := service.Settings.Load(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	desired := view.Capabilities
	desired.MCP = []hub.MCPServer{{ID: "files", Name: "文件", Command: "/bin/echo"}}
	if _, err = service.Settings.Save(t.Context(), scope, product.SectionMCP, view.Fingerprints[product.SectionMCP], desired); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Settings.SetEnabled(t.Context(), scope, hub.CapabilityMCP, "files", true); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.selectSession(owner.ID)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	waitWorkspace(t, p, tester, func() bool {
		return p.detail.Session.ID == owner.ID && p.planLoaded[p.workspacePlanKey()] && !p.chat.Busy
	})
	openSecurityPage(t, p, tester)
	for _, text := range []string{"新任务的默认权限", "当前任务", "Selected task · 每次询问", "从下一轮开始生效", "MCP 服务器 · 文件", filepath.Base(owner.Workspace)} {
		if !tester.HasText(text) {
			t.Fatal("security page with a task is missing", text, tester.Texts())
		}
	}
	saveSecurityScreenshot(t, tester, "04-security-with-task.png")
	connectionClick(t, tester, "Settings permission policy")
	clickComposerMenuItem(t, tester, 1) // 自动审批
	waitWorkspace(t, p, tester, func() bool { return !p.busy })
	settings, err := service.Store.Settings(t.Context(), owner.ID)
	if err != nil || settings.PermissionPolicy != hub.PermissionAuto || storedDefaultPermission(t, service) != hub.PermissionAsk {
		t.Fatal("current-task control did not change only that task", settings.PermissionPolicy, err)
	}
	// The section re-reads the task after the explicit edit, then shows the committed tier.
	waitWorkspace(t, p, tester, func() bool { return tester.HasText("Selected task · 自动审批") })
	effective, err := service.EffectiveSettings(t.Context(), owner.ID)
	if err != nil || len(effective.MCP) != 1 || !effective.MCP[0].Enabled {
		t.Fatal("fixture approval did not apply", err)
	}
	connectionClick(t, tester, "Revoke approval mcp files in "+owner.Workspace)
	waitWorkspace(t, p, tester, func() bool { return p.security.revoking == "" && p.security.loaded && !p.security.loading })
	if effective, err = service.EffectiveSettings(t.Context(), owner.ID); err != nil || len(effective.MCP) != 1 || effective.MCP[0].Enabled {
		t.Fatal("revoked approval still runs", err)
	}
	if len(p.security.approvals) != 0 || !tester.HasText("还没有在任何工作区批准过") {
		t.Fatal("revoked approval still listed", p.security.approvals)
	}
	saveSecurityScreenshot(t, tester, "05-security-revoked.png")
	if len(requests) != 0 || service.Runtime.HasActive() {
		t.Fatal("permission edits executed a model")
	}
}

func TestHomeFirstSendTakesTheDefaultUnlessChosenAndPlanKeepsTheTier(t *testing.T) {
	for _, tc := range []struct {
		name     string
		explicit hub.PermissionPolicy
		plan     bool
		want     hub.PermissionPolicy
	}{
		{"default", "", false, hub.PermissionAuto},
		{"explicit with plan", hub.PermissionAsk, true, hub.PermissionAsk},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, _ := fixture(t)
			if _, err := service.Settings.SaveDefaultPermission(t.Context(), product.SettingsScope{App: true}, hub.PermissionAsk, hub.PermissionAuto, false); err != nil {
				t.Fatal(err)
			}
			// A closed runtime refuses the Turn after the session and its
			// settings are durable, so nothing executes.
			if err := service.Runtime.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			p := NewNativePage(service)
			tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
			waitWorkspace(t, p, tester, func() bool { return p.permissionDefault.loaded })
			if p.workspacePermissionPolicy() != hub.PermissionAuto {
				t.Fatal("home composer did not start from the application default")
			}
			if tc.explicit != "" {
				p.setWorkspacePermission(tc.explicit, false)
			}
			if tc.plan {
				p.setWorkspacePlanMode(true)
			}
			if p.workspacePermissionPolicy() != tc.want || p.workspacePlanEnabled() != tc.plan {
				t.Fatal("home choice not shown", p.workspacePermissionPolicy())
			}
			p.model.Draft = "first task"
			p.sendWorkspaceDraft()
			waitWorkspace(t, p, tester, func() bool { return p.selected != "" && !p.busy && !p.polling && p.problem != "" })
			settings, err := service.Store.Settings(t.Context(), p.selected)
			if err != nil || settings.PermissionPolicy.Effective() != tc.want || settings.PlanMode != tc.plan {
				t.Fatal("first Send did not keep the shown tier and Plan", settings.PermissionPolicy, settings.PlanMode, err)
			}
		})
	}
}
