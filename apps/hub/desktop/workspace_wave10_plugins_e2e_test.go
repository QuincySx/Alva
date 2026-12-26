//go:build desktop

package hubdesktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/artideck"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/smallpen"
)

func buildTestLocalPluginBundle(t *testing.T, id, name, version string) string {
	t.Helper()
	dir := t.TempDir()
	platform := runtime.GOOS + "-" + runtime.GOARCH
	binRel := "bin/" + platform + "/" + id
	binPath := filepath.Join(dir, filepath.FromSlash(binRel))
	if err := os.MkdirAll(filepath.Dir(binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	binContent := []byte("#!/bin/sh\necho '{\"schema\":\"alva.panel.v1\",\"title\":\"" + name + "\",\"sections\":[{\"id\":\"s1\",\"kind\":\"markdown\",\"title\":\"" + version + "\"}]}'\n")
	if err := os.WriteFile(binPath, binContent, 0o755); err != nil {
		t.Fatal(err)
	}
	skillContent := []byte("# " + name + " " + version + "\n")
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), skillContent, 0o644); err != nil {
		t.Fatal(err)
	}
	sha := func(b []byte) string {
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	binSHA := sha(binContent)
	skillSHA := sha(skillContent)

	manifest := hub.PluginManifest{
		SchemaVersion:       hub.PluginManifestSchemaVersion,
		ID:                  id,
		Name:                name,
		Version:             version,
		MinAlvaVersion:      "0.1.0",
		Description:         name + " " + version,
		Capabilities:        []string{"workspace:read", "mcp:stdio", "panel:right", "skill"},
		OwnedWorkspacePaths: []string{".custom-deck"},
		Targets: map[string]hub.PluginBinaryTarget{
			platform: {Path: binRel, SHA256: binSHA},
		},
		Files: map[string]string{
			binRel:     binSHA,
			"SKILL.md": skillSHA,
		},
		Skill: &hub.PluginSkillSpec{Path: "SKILL.md"},
		MCP: &hub.PluginMCPSpec{
			Name:            id,
			Transport:       "stdio",
			UsePluginBinary: true,
			Args:            []string{"mcp", "--root", "${WORKSPACE_ROOT}"},
		},
		RightPanel: &hub.PluginRightPanelSpec{
			ID:         "right." + id,
			Kind:       "plugin:" + id,
			Title:      name,
			Icon:       "sparkles",
			Renderer:   "declarative.v1",
			DriverArgs: []string{"panel-view", "--root", "${WORKSPACE_ROOT}", "--json"},
		},
		Effects: hub.PluginEffects{
			WorkspacePaths: []string{".custom-deck"},
			NativeProcess:  true,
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

func TestWave10PluginsSettingsInstallUpgradeUninstallAndPreserveData(t *testing.T) {
	p, session := artideckPageFixture(t)
	pluginStore, ok := p.Service.Store.(hub.PluginStore)
	if !ok {
		t.Fatal("fixture store does not implement hub.PluginStore")
	}
	pluginsSvc, err := product.NewPluginsService(pluginStore, t.TempDir())
	if err != nil {
		t.Fatalf("NewPluginsService: %v", err)
	}
	t.Cleanup(func() { _ = pluginsSvc.Close(context.Background()) })
	p.Service.Plugins = pluginsSvc

	// Seed user workspace .alva-deck/ artifact + feedback; upgrade & uninstall must NEVER delete them.
	if _, err := artideck.InitDemo(session.Workspace); err != nil {
		t.Fatalf("InitDemo: %v", err)
	}
	if _, err := artideck.SaveFeedback(session.Workspace, artideck.Feedback{
		ArtifactID:  "ui-artboard",
		Choices:     map[string]string{"palette": "calm-neutral"},
		SummaryNote: "保留用户历史反馈",
	}); err != nil {
		t.Fatalf("SaveFeedback: %v", err)
	}

	v1Dir := buildTestLocalPluginBundle(t, "custom-deck", "扩展画板", "1.0.0")
	v2Dir := buildTestLocalPluginBundle(t, "custom-deck", "扩展画板", "1.1.0")

	p.setPane("ui-plugins")
	view, _ := preferenceTester(p)
	settlePref := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			view.Frame()
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("settings UI did not settle; texts=%v", view.Texts())
	}

	// 1. Phase-1 inspect & Phase-2 commit install (1.0.0).
	settlePref(func() bool { return view.HasText("已安装扩展包") && view.HasText("安装本地插件…") })
	connectionClick(t, view, "安装本地插件…")
	settlePref(func() bool { return view.HasText("检查") })
	connectionType(t, view, "插件包路径", v1Dir)
	connectionClick(t, view, "检查")
	settlePref(func() bool { return view.HasText("确认安装") && view.HasText("v1.0.0") && view.HasText("原生进程") })

	connectionClick(t, view, "确认安装")
	settlePref(func() bool { return view.HasText("已安装 扩展画板 v1.0.0") && view.HasText("复制 MCP") && view.HasText("升级…") })

	// Verify dynamic third-party right panel registered cleanly without duplicating builtins.
	foundDynamic := false
	for _, desc := range p.RightPanelPlugins() {
		if desc.ID == "right.custom-deck" && desc.Enabled {
			foundDynamic = true
		}
	}
	if !foundDynamic {
		t.Fatalf("dynamic right panel right.custom-deck not registered: %+v", p.RightPanelPlugins())
	}

	// Copy MCP snippet action works.
	connectionClick(t, view, "复制 MCP")
	settlePref(func() bool { return view.HasText("已复制 MCP 配置") })

	// 2. Upgrade 1.0.0 -> 1.1.0 and verify .alva-deck/feedback/ preserved.
	connectionClick(t, view, "升级…")
	settlePref(func() bool { return view.HasText("检查") })
	connectionType(t, view, "升级包路径", v2Dir)
	connectionClick(t, view, "检查")
	settlePref(func() bool { return view.HasText("确认升级") && view.HasText("v1.0.0 → v1.1.0") })

	connectionClick(t, view, "确认升级")
	settlePref(func() bool { return view.HasText("已升级 扩展画板 至 v1.1.0") && view.HasText("v1.1.0") })

	fb, ok, err := artideck.ReadFeedback(session.Workspace, "ui-artboard")
	if err != nil || !ok || fb.SummaryNote != "保留用户历史反馈" {
		t.Fatalf("upgrade corrupted workspace feedback: fb=%+v ok=%v err=%v", fb, ok, err)
	}

	// 3. Uninstall removes dynamic panel and DB entry while preserving .alva-deck/ data.
	connectionClick(t, view, "卸载")
	settlePref(func() bool { return view.HasText("已卸载 扩展画板") && view.HasText("暂无已安装扩展包") })

	for _, desc := range p.RightPanelPlugins() {
		if desc.ID == "right.custom-deck" {
			t.Fatalf("uninstalled dynamic right panel remained registered: %+v", p.RightPanelPlugins())
		}
	}
	fb, ok, err = artideck.ReadFeedback(session.Workspace, "ui-artboard")
	if err != nil || !ok || fb.SummaryNote != "保留用户历史反馈" {
		t.Fatalf("uninstall corrupted workspace feedback: fb=%+v ok=%v err=%v", fb, ok, err)
	}
	if _, err := artideck.Read(session.Workspace, "ui-artboard"); err != nil {
		t.Fatalf("uninstall corrupted workspace artifact: %v", err)
	}
}

func TestWave10PluginsArtideckSubmitAndSendWaiterAndHTMLToggles(t *testing.T) {
	p, session := artideckPageFixture(t)
	fakeHTML := &fakeHTMLPreviews{height: 300}
	p.html.open = fakeHTML.open

	if _, err := artideck.InitDemo(session.Workspace); err != nil {
		t.Fatalf("InitDemo: %v", err)
	}
	if _, err := smallpen.InitStarter(session.Workspace, "demo"); err != nil {
		t.Fatalf("InitStarter: %v", err)
	}

	view := resourceTester(p, 1100, 1080)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })

	// 1. Artideck: active MCP waiter receives 提交并发送 -> routed:"waiter" + 已唤醒等待方.
	connectionClick(t, view, "Open resource workspace")
	connectionClick(t, view, "协作工件")
	settleResource(t, p, view, func() bool { return view.HasText("工作台视觉方案") })
	connectionClick(t, view, "工作台视觉方案")
	settleResource(t, p, view, func() bool { return view.HasText("暖白纸感") && view.HasText("提交并发送") })

	waitCh := make(chan artideck.WaitResult, 1)
	waitErrCh := make(chan error, 1)
	waitCtx, waitCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer waitCancel()
	go func() {
		res, err := artideck.WaitFeedback(waitCtx, artideck.WaitRequest{
			Root:       session.Workspace,
			ArtifactID: "ui-artboard",
			TimeoutMS:  5000,
			AutoAck:    true,
			WaiterID:   "w-e2e",
			By:         "e2e-agent",
		})
		if err != nil {
			waitErrCh <- err
			return
		}
		waitCh <- res
	}()

	// Wait briefly for waiter lease to register in .alva-deck/feedback/ui-artboard.agent.json.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := artideck.ReadAgentState(session.Workspace, "ui-artboard"); err == nil && st.Waiter != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	connectionClick(t, view, "暖白纸感")
	connectionType(t, view, "补充说明", "通过等待方送达")
	connectionClick(t, view, "提交并发送")

	select {
	case err := <-waitErrCh:
		t.Fatalf("WaitFeedback error: %v", err)
	case res := <-waitCh:
		if res.Status != "submitted" || res.Event == nil || res.Event.Choices["palette"] != "warm-paper" || res.Event.SummaryNote != "通过等待方送达" {
			t.Fatalf("unexpected waiter result: %+v", res)
		}
		if res.AckedSeq < res.LatestSeq {
			t.Fatalf("expected waiter AutoAck to ack seq %d, got acked_seq=%d", res.LatestSeq, res.AckedSeq)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("WaitFeedback did not wake after 提交并发送")
	}

	settleResource(t, p, view, func() bool { return view.HasText("已唤醒等待方") })

	// 2. Artideck 原生 / HTML toggle renders isolated preview with host footer outside WebView.
	connectionClick(t, view, "HTML")
	settleResource(t, p, view, func() bool {
		_, ok := view.Find("Plugin HTML live 工作台视觉方案")
		return ok && view.HasText("提交并发送") && view.HasText("写入草稿")
	})
	connectionClick(t, view, "原生")
	settleResource(t, p, view, func() bool { return view.HasText("暖白纸感") })

	// 3. SmallPen 原生 / HTML toggle renders offline page preview with host footer outside WebView.
	p.openWorkspaceResource(hub.WorkspaceTab{
		Kind:     workspaceSmallPenViewKind,
		Title:    workspaceSmallPenPanelName,
		BranchID: p.transcriptBinding().branch,
	})
	settleResource(t, p, view, func() bool { return view.HasText("发回给 Agent") && view.HasText("HTML") })
	connectionClick(t, view, "HTML")
	settleResource(t, p, view, func() bool {
		for _, txt := range view.Texts() {
			if len(txt) > 16 && txt[:16] == "Plugin HTML live" {
				return view.HasText("发回给 Agent")
			}
		}
		return false
	})
	connectionClick(t, view, "原生")
	settleResource(t, p, view, func() bool { return view.HasText("发回给 Agent") })
}

func TestWave10PluginsEmptyWorkspaceInstallsUnapproved(t *testing.T) {
	p, _ := artideckPageFixture(t)
	pluginStore, ok := p.Service.Store.(hub.PluginStore)
	if !ok {
		t.Fatal("fixture store does not implement hub.PluginStore")
	}
	pluginsSvc, err := product.NewPluginsService(pluginStore, t.TempDir())
	if err != nil {
		t.Fatalf("NewPluginsService: %v", err)
	}
	t.Cleanup(func() { _ = pluginsSvc.Close(context.Background()) })
	p.Service.Plugins = pluginsSvc

	// Clear active session so workspacePluginRoot() == "" (no active project workspace).
	p.selected = ""
	v1Dir := buildTestLocalPluginBundle(t, "no-ws-plugin", "无工作区插件", "1.0.0")

	p.setPane("ui-plugins")
	view, _ := preferenceTester(p)
	settlePref := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			view.Frame()
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("settings UI did not settle; texts=%v", view.Texts())
	}

	settlePref(func() bool { return view.HasText("安装本地插件…") })
	connectionClick(t, view, "安装本地插件…")
	settlePref(func() bool { return view.HasText("检查") })
	connectionType(t, view, "插件包路径", v1Dir)
	connectionClick(t, view, "检查")
	settlePref(func() bool { return view.HasText("确认安装") })
	connectionClick(t, view, "确认安装")
	settlePref(func() bool { return view.HasText("已安装 无工作区插件 v1.0.0（未授权工作区）") })

	approvals, err := pluginStore.ListPluginApprovals(t.Context(), "no-ws-plugin")
	if err != nil {
		t.Fatalf("ListPluginApprovals: %v", err)
	}
	if len(approvals) != 0 {
		t.Fatalf("installing with empty workspace must NOT create global wildcard approval, got %+v", approvals)
	}

	// Disabling the installed panel via syncInstalledPlugins must invoke its stop hook.
	stopped := 0
	for i := range p.resourcePanels {
		if p.resourcePanels[i].pkgManaged && p.resourcePanels[i].pkgPluginID == "no-ws-plugin" {
			orig := p.resourcePanels[i].stop
			p.resourcePanels[i].stop = func() {
				stopped++
				if orig != nil {
					orig()
				}
			}
		}
	}
	items, err := pluginsSvc.List(t.Context())
	if err != nil || len(items) != 1 {
		t.Fatalf("List installed = (%+v, %v)", items, err)
	}
	items[0].Enabled = false
	p.syncInstalledPlugins(items)
	if stopped != 1 {
		t.Fatalf("expected syncInstalledPlugins to call stop() on disable, got stopped=%d", stopped)
	}
}
