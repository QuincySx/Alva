// INPUT: Real product service and SQLite, a LocalEnginesService with fake detection/registration and the headless native window
// OUTPUT: The "检测到本机 CLI" rows, the explicit confirmation sheet, enable/disable, restart notice and manual executable check
// POS: [L7 Hub UI test] Proves enabling a local CLI always needs the confirmation and only then reaches model selection
//go:build desktop

package hubdesktop

import (
	"context"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

type uiLocalEngines struct {
	mu       sync.Mutex
	found    []hub.LocalEngineCandidate
	restart  bool
	register int
}

func (f *uiLocalEngines) install(t *testing.T, s *product.HubService) {
	t.Helper()
	var err error
	s.LocalEngines, err = product.NewLocalEnginesService(t.Context(), s.Store.(hub.LocalEnginesStore), product.LocalEnginesOptions{
		Detect: func(context.Context) []hub.LocalEngineCandidate {
			f.mu.Lock()
			defer f.mu.Unlock()
			return append([]hub.LocalEngineCandidate(nil), f.found...)
		},
		Probe: func(_ context.Context, vendor, command string) hub.LocalEngineCandidate {
			return hub.LocalEngineCandidate{Vendor: vendor, Name: hub.LocalEngineName(vendor), Command: command, Version: "codex-cli 0.169.0", Path: "/Users/someone/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"}
		},
		Register: func(_ context.Context, engine hub.LocalEngine) (hub.Target, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.register++
			if f.restart {
				return hub.Target{}, product.ErrLocalEngineRestart
			}
			return hub.Target{EngineID: engine.Vendor, ModelID: "engine-default", ProviderID: "engine-default", AccountSource: "explicit CLI configuration sha256:ui", BillingRoute: "external runtime account"}, nil
		},
		Supported: []string{"codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.LocalEngines.Close(context.Background()) })
}

func settleLocalEngines(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	waitWorkspace(t, p, tester, func() bool {
		return !p.connections.local.busy && p.Service.LocalEngines.Snapshot().Detected
	})
	tester.Frame()
}

func codexTargets(s *product.HubService) int {
	count := 0
	for _, target := range s.AvailableTargets() {
		if target.EngineID == "codex" {
			count++
		}
	}
	return count
}

func TestLocalCLIRowsConfirmBeforeEnablingAndReachModelSelection(t *testing.T) {
	s, _ := connectionsFixture(t)
	fake := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/Users/someone/.local/share/mise/installs/npm-openai-codex/latest/node_modules/.bin/codex", Version: "codex-cli 0.169.0",
			Path: "/Users/someone/.local/share/mise/installs/npm-openai-codex/latest/node_modules/.bin:/Users/someone/.local/share/mise/installs/node/24/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"},
		{Vendor: "claude", Name: "Claude Code", Command: "/opt/homebrew/bin/claude", Version: "2.1.0 (Claude Code)", Path: "/opt/homebrew/bin:/usr/bin:/bin"},
		{Vendor: "pi", Name: "Pi", Problem: "未找到"},
	}}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	settleLocalEngines(t, p, tester)
	for _, text := range []string{"检测到本机 CLI", "Codex", "使用本机账号", "Claude Code", "即将支持"} {
		if !tester.HasText(text) {
			t.Fatalf("missing %q: %q", text, tester.Texts())
		}
	}
	if tester.HasText("Pi") {
		t.Fatal("a CLI that was not found is listed")
	}
	saveMCPNoticeScreenshot(t, tester, "t2-detected.png")
	connectionClick(t, tester, "Use local Codex account")
	tester.Frame()
	for _, text := range []string{"使用本机 Codex 账号？", "Codex（codex-cli 0.169.0）将在你选择的工作区中以你的系统权限读写文件、运行命令。",
		"账号：使用本机 Codex 的登录（/Users/someone/.codex）。该目录只由 Codex 自己读取，Alva 不读取、不保存其中的登录信息。",
		"默认策略：只有工作区可写、网络关闭；需要更多权限时 Codex 会先请你批准。"} {
		if !tester.HasText(text) {
			t.Fatalf("confirmation missing %q: %q", text, tester.Texts())
		}
	}
	saveMCPNoticeScreenshot(t, tester, "t2-confirm.png")
	if fake.register != 0 || codexTargets(s) != 0 {
		t.Fatal("enabled before confirmation")
	}
	connectionClick(t, tester, "Cancel local engine")
	tester.Frame()
	if _, open := tester.Find("Confirm local engine"); open || fake.register != 0 {
		t.Fatal("cancel left the confirmation open or enabled the CLI")
	}
	connectionClick(t, tester, "Use local Codex account")
	tester.Frame()
	connectionClick(t, tester, "Confirm local engine")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && p.connections.local.confirm == "" })
	tester.Frame()
	if !tester.HasText("已启用") || codexTargets(s) != 1 || fake.register != 1 {
		t.Fatalf("confirmed enable did not reach model selection: %q", tester.Texts())
	}
	rows, _ := workspaceModelRows(s.AvailableTargets(), nil, hub.Target{}, s.DefaultTarget)
	listed := false
	for _, row := range rows {
		listed = listed || row.name == "Codex" && row.source == "本机 CLI"
	}
	if !listed {
		t.Fatalf("model selection does not show Codex: %+v", rows)
	}
	saveMCPNoticeScreenshot(t, tester, "t2-enabled.png")
	connectionClick(t, tester, "Disable local Codex")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy })
	tester.Frame()
	if codexTargets(s) != 0 || !tester.HasText("使用本机账号") {
		t.Fatal("disable did not remove the route")
	}
}

func TestLocalCLIManualExecutableAndRestartNotice(t *testing.T) {
	s, _ := connectionsFixture(t)
	fake := &uiLocalEngines{found: []hub.LocalEngineCandidate{{Vendor: "codex", Name: "Codex", Problem: "未找到"}, {Vendor: "claude", Name: "Claude Code", Problem: "未找到"}, {Vendor: "pi", Name: "Pi", Problem: "未找到"}}, restart: true}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	settleLocalEngines(t, p, tester)
	if !tester.HasText("未检测到 Codex") || tester.HasText("使用本机账号") {
		t.Fatalf("missing CLI state: %q", tester.Texts())
	}
	connectionClick(t, tester, "Choose Codex executable")
	tester.Frame()
	connectionType(t, tester, "Codex executable path", "/Users/someone/bin/codex")
	tester.Frame()
	saveMCPNoticeScreenshot(t, tester, "t2-manual.png")
	connectionClick(t, tester, "Check Codex executable")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && !p.connections.local.manual })
	tester.Frame()
	if !tester.HasText("使用本机账号") {
		t.Fatalf("checked executable not offered: %q", tester.Texts())
	}
	connectionClick(t, tester, "Use local Codex account")
	tester.Frame()
	connectionClick(t, tester, "Confirm local engine")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && p.connections.local.confirm == "" })
	tester.Frame()
	if !tester.HasText("重启后生效") || codexTargets(s) != 0 {
		t.Fatalf("restart notice missing: %q", tester.Texts())
	}
	saveMCPNoticeScreenshot(t, tester, "t2-restart.png")
}

func TestEmptyConnectionManagerListsTopDownAndOffersFirstConnection(t *testing.T) {
	s, _ := connectionsFixture(t)
	fake := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/opt/homebrew/bin/codex", Version: "codex-cli 0.169.0", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"},
	}}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	settleLocalEngines(t, p, tester)
	list, listOK := tester.Find("Connection list")
	mine, mineOK := tester.Find("My connections")
	local, localOK := tester.Find("Local CLIs")
	add, addOK := tester.Find("添加连接")
	if !listOK || !mineOK || !localOK || !addOK || !tester.HasText("尚未添加连接") {
		t.Fatalf("empty manager is missing a left-column block: %q", tester.Texts())
	}
	// 我的连接 → 检测到本机 CLI directly below → spacer → 添加连接 pinned at the bottom.
	if mine.Y > local.Y || local.Y-(mine.Y+mine.H) > 24 || add.Y-(local.Y+local.H) < 200 || list.Y+list.H-(add.Y+add.H) > 12.5 {
		t.Fatalf("left column order: list=%+v mine=%+v local=%+v add=%+v", list, mine, local, add)
	}
	models, _ := tester.Find("Connection models")
	first, firstOK := tester.Find("Add first connection")
	if !firstOK || first.X < models.X || first.Y < models.Y || first.Y+first.H > models.Y+models.H ||
		!tester.HasText("还没有模型连接") || !tester.HasText("「检测到本机 CLI」直接连接，无需 API Key") {
		t.Fatalf("empty detail pane did not offer the first connection and the local CLI option: %q", tester.Texts())
	}
	saveConnectionsScreenshotPair(t, tester, "g1-06-empty-manager")
	connectionClick(t, tester, "Add first connection")
	tester.Frame()
	if p.connections.mode != "sources" || !tester.HasText("添加供应商") {
		t.Fatal("the empty state's add action did not open the source chooser")
	}
}
