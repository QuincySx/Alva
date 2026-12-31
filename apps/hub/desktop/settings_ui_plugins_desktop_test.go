//go:build desktop

package hubdesktop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func buildRichMiniappBundleForSettingsTest(t *testing.T, id, title string) string {
	t.Helper()
	dir := t.TempDir()
	html := []byte("<!doctype html><html><body><h1>" + title + "</h1></body></html>")
	if err := os.MkdirAll(filepath.Join(dir, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app", "index.html"), html, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(html)
	manifest := hub.PluginManifest{
		SchemaVersion:  hub.PluginManifestSchemaVersion,
		ID:             id,
		Name:           title,
		Version:        "1.2.0",
		MinAlvaVersion: "0.1.0",
		Capabilities:   []string{"stage:miniapp", "workspace:read"},
		Files: map[string]string{
			"app/index.html": hex.EncodeToString(sum[:]),
		},
		Miniapp: &hub.PluginMiniappSpec{
			Entry:         "app/index.html",
			Title:         title,
			Icon:          "sparkles",
			StateDirs:     []string{".alva/apps/" + id},
			MediaDirs:     []string{".alva/apps/" + id + "/media"},
			CompanionChat: "open",
		},
		Requires: &hub.PluginRequiresSpec{
			MCP:        []string{"figma"},
			Connectors: []string{"slack"},
			Tools:      []string{"render_video"},
		},
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alva-plugin.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPluginsSettingsInspectRendersMiniappAndRequiresMetadata(t *testing.T) {
	p, _, _, _ := setupMiniappDesktopFixture(t)
	bundleDir := buildRichMiniappBundleForSettingsTest(t, "rich-studio", "富媒体工作室")

	p.setPane("ui-plugins")
	view, _ := preferenceTester(p)
	settleTester(t, view, func() bool { return view.HasText("安装本地插件…") })

	connectionClick(t, view, "安装本地插件…")
	settleTester(t, view, func() bool { return view.HasText("检查") })
	connectionType(t, view, "插件包路径", bundleDir)
	connectionClick(t, view, "检查")

	settleTester(t, view, func() bool {
		return view.HasText("确认安装") &&
			view.HasText("入口") &&
			view.HasText("app/index.html") &&
			view.HasText("状态目录") &&
			view.HasText(".alva/apps/rich-studio") &&
			view.HasText("媒体目录") &&
			view.HasText(".alva/apps/rich-studio/media") &&
			view.HasText("MCP") &&
			view.HasText("figma") &&
			view.HasText("连接器") &&
			view.HasText("slack") &&
			view.HasText("工具") &&
			view.HasText("render_video")
	})
}

func TestPluginsSettingsOpenMiniappAndCleanExitOnDisableAndUninstall(t *testing.T) {
	p, session, pluginsSvc, budget := setupMiniappDesktopFixture(t)
	appA := installMiniappForTest(t, pluginsSvc, "launch-app", "可启动应用", "open", true, true, session.Workspace)
	appB := installMiniappForTest(t, pluginsSvc, "remove-app", "待卸载应用", "open", true, true, session.Workspace)
	_ = installMiniappForTest(t, pluginsSvc, "disabled-app", "已停用应用", "open", false, true, session.Workspace)

	p.setPane("ui-plugins")
	view, _ := preferenceTester(p)
	settleTester(t, view, func() bool {
		return view.HasText("可启动应用") && view.HasText("待卸载应用") && view.HasText("已停用应用") && view.HasText("打开应用")
	})

	// Each kit.Button emits both its button label and inner text in view.Texts(),
	// so compare "打开应用" occurrences against "授权" (1 per installed package):
	// 2 enabled miniapps out of 3 installed packages => 2:3 ratio.
	openCount, authCount := 0, 0
	for _, txt := range view.Texts() {
		switch txt {
		case "打开应用":
			openCount++
		case "授权":
			authCount++
		}
	}
	if authCount == 0 || openCount*3 != authCount*2 {
		t.Fatalf("expected 打开应用 on only the 2 enabled miniapps (not disabled-app); openCount=%d authCount=%d texts=%v", openCount, authCount, view.Texts())
	}

	// Clicking "打开应用" on the first enabled miniapp opens the miniapp stage.
	connectionClick(t, view, "打开应用")
	settleTester(t, view, func() bool {
		return p.pane == miniappStagePane && p.miniapp.state == miniappLive && p.miniapp.activePluginID == appA.ID
	})
	if budget.alive != 1 {
		t.Fatalf("expected 1 live miniapp webview after 打开应用, got alive=%d", budget.alive)
	}

	// Disabling the active miniapp via setInstalledPluginEnabled(item, false) must cleanly exitMiniapp().
	p.setInstalledPluginEnabled(appA, false)
	settleTester(t, view, func() bool {
		budget.mu.Lock()
		alive := budget.alive
		budget.mu.Unlock()
		return p.pane != miniappStagePane && p.miniapp.activePluginID == "" && alive == 0 && !p.uiPluginSettings.packagesBusy
	})

	// Open second miniapp, then uninstall it while active -> must cleanly exitMiniapp() and remove it.
	p.openMiniapp(appB.ID)
	settleTester(t, view, func() bool {
		return p.pane == miniappStagePane && p.miniapp.state == miniappLive && p.miniapp.activePluginID == appB.ID
	})

	p.uninstallInstalledPlugin(appB)
	settleTester(t, view, func() bool {
		budget.mu.Lock()
		alive := budget.alive
		budget.mu.Unlock()
		return p.pane != miniappStagePane && p.miniapp.activePluginID == "" && alive == 0 && !p.uiPluginSettings.packagesBusy
	})

	// Verify appB is gone and appA is disabled.
	items, err := pluginsSvc.List(t.Context())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, it := range items {
		if it.ID == appB.ID {
			t.Fatalf("expected %s to be uninstalled, still present", appB.ID)
		}
		if it.ID == appA.ID && it.Enabled {
			t.Fatalf("expected %s to be disabled", appA.ID)
		}
	}

	// Returning to ui-plugins must no longer show "打开应用" because no enabled miniapp remains.
	p.setPane("ui-plugins")
	settleTester(t, view, func() bool {
		return view.HasText("可启动应用") && view.HasText("已卸载 待卸载应用") && !view.HasText("打开应用")
	})
}
