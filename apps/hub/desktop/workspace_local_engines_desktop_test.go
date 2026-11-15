// INPUT: Real product service and SQLite, a LocalEnginesService with fake detection/registration and the headless native window
// OUTPUT: The "检测到本机 CLI" rows, per-vendor (Codex/Claude Code/Pi) confirmation copy, enable/disable, model picker labels, restart notice and manual executable check
// POS: [L7 Hub UI test] Proves enabling a local CLI always needs the truthful confirmation and only then reaches model selection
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
		Supported: []string{"codex", "claude", "pi"},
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
	for _, text := range []string{"检测到本机 CLI", "Codex", "使用本机账号", "Claude Code", "未找到 Claude Code 的本机登录目录，请先在终端登录 Claude Code。"} {
		if !tester.HasText(text) {
			t.Fatalf("missing %q: %q", text, tester.Texts())
		}
	}
	// Pi was not found: no row, only the hand-chosen executable offer.
	if _, listed := tester.Find("Local CLI Pi"); listed || !tester.HasText("未检测到 Pi") || tester.HasText("即将支持") {
		t.Fatalf("a CLI that was not found is listed, or a supported CLI is shown as coming soon: %q", tester.Texts())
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

func localEngineTargets(s *product.HubService, vendor string) int {
	count := 0
	for _, target := range s.AvailableTargets() {
		if target.EngineID == vendor {
			count++
		}
	}
	return count
}

func TestLocalClaudeAndPiConfirmTheirOwnAccountAndApprovalsBeforeModelSelection(t *testing.T) {
	s, _ := connectionsFixture(t)
	fake := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Problem: "未找到"},
		{Vendor: "claude", Name: "Claude Code", Command: "/Users/someone/.local/share/mise/installs/node/24/bin/claude", Version: "2.1.325 (Claude Code)",
			Path: "/Users/someone/.local/share/mise/installs/node/24/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.claude"},
		{Vendor: "pi", Name: "Pi", Command: "/Users/someone/.local/share/mise/installs/npm-earendil-works-pi-coding-agent/latest/node_modules/.bin/pi", Version: "1.5.2",
			Path: "/Users/someone/.local/share/mise/installs/npm-earendil-works-pi-coding-agent/latest/node_modules/.bin:/Users/someone/.local/share/mise/installs/node/24/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.pi/agent"},
	}}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	settleLocalEngines(t, p, tester)
	for _, label := range []string{"Use local Claude Code account", "Use local Pi account"} {
		if _, ok := tester.Find(label); !ok {
			t.Fatalf("missing %q: %q", label, tester.Texts())
		}
	}
	if tester.HasText("即将支持") {
		t.Fatal("Claude Code or Pi still shown as coming soon")
	}
	saveMCPNoticeScreenshot(t, tester, "f5-detected.png")
	confirm := func(vendor, name, shot string, want, absent []string) {
		t.Helper()
		connectionClick(t, tester, "Use local "+name+" account")
		tester.Frame()
		for _, text := range want {
			if !tester.HasText(text) {
				t.Fatalf("%s confirmation missing %q: %q", name, text, tester.Texts())
			}
		}
		for _, text := range absent {
			if tester.HasText(text) {
				t.Fatalf("%s confirmation claims %q", name, text)
			}
		}
		saveMCPNoticeScreenshot(t, tester, shot)
		if localEngineTargets(s, vendor) != 0 {
			t.Fatalf("%s enabled before confirmation", name)
		}
		connectionClick(t, tester, "Confirm local engine")
		waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && p.connections.local.confirm == "" })
		tester.Frame()
		if localEngineTargets(s, vendor) != 1 {
			t.Fatalf("%s confirmed enable did not reach model selection: %q", name, tester.Texts())
		}
	}
	codexPolicy := "默认策略：只有工作区可写、网络关闭；需要更多权限时 Claude Code 会先请你批准。"
	confirm("claude", "Claude Code", "f5-claude-confirm.png", []string{"使用本机 Claude Code 账号？",
		"Claude Code（2.1.325 (Claude Code)）将在你选择的工作区中以你的系统权限读写文件、运行命令。",
		"账号：Claude Code 以你的用户目录运行，使用与终端里相同的登录和设置（含 /Users/someone/.claude），会话记录也由它保存在那里。这些只由 Claude Code 自己读写，Alva 不读取、不保存其中的登录信息。",
		"审批：你在 Claude Code 设置里的允许/拒绝规则先生效，其余需要确认的操作会在 Alva 弹出审批卡。",
		"以安全模式启动：不加载你的 CLAUDE.md、Skills、已安装的插件、hooks、MCP 服务器和自定义命令；组织管理的策略仍然生效。"}, []string{codexPolicy})
	confirm("pi", "Pi", "f5-pi-confirm.png", []string{"使用本机 Pi 账号？",
		"账号：使用本机 Pi 的登录与模型设置（/Users/someone/.pi/agent）。该目录只由 Pi 自己读取，Alva 不读取、不保存其中的登录信息；终端里设置的 API Key 环境变量不会带入。",
		"审批：Pi 每次运行 bash、编辑或写文件都会在 Alva 弹出审批卡；读取和搜索直接执行。",
		"不加载 Pi 的扩展、MCP、Skills、提示模板和项目上下文文件。"}, []string{"默认策略"})
	if fake.register != 2 {
		t.Fatalf("register calls: %d", fake.register)
	}
	saveMCPNoticeScreenshot(t, tester, "f5-enabled.png")
	// Both fake routes share one account wording; each CLI still keeps its own row and filter.
	rows, sources := workspaceModelRows(s.AvailableTargets(), nil, hub.Target{}, s.DefaultTarget)
	found := map[string]bool{}
	for _, row := range rows {
		if row.source == "本机 CLI" {
			found[row.name] = len(row.routes) == 1
		}
	}
	filters := map[string]bool{}
	for _, source := range sources {
		filters[source.name] = source.icon == "terminal"
	}
	if !found["Claude Code"] || !found["Pi"] || !filters["Claude Code · 本机 CLI"] || !filters["Pi · 本机 CLI"] {
		t.Fatalf("model selection labels: rows %+v filters %+v", found, filters)
	}
	picker := NewNativePage(s)
	pickerTester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		picker.Build(c)
	}, 1240, 850)
	connectionClick(t, pickerTester, "Agent and model")
	pickerTester.Frame()
	for _, label := range []string{"Use claude · engine-default", "Use pi · engine-default", "Filter models: Claude Code · 本机 CLI", "Filter models: Pi · 本机 CLI"} {
		if _, ok := pickerTester.Find(label); !ok {
			t.Fatalf("model picker missing %q: %q", label, pickerTester.Texts())
		}
	}
	saveMCPNoticeScreenshot(t, pickerTester, "f5-model-picker.png")
	for _, name := range []string{"Claude Code", "Pi"} {
		connectionClick(t, tester, "Disable local "+name)
		waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy })
		tester.Frame()
	}
	if localEngineTargets(s, "claude") != 0 || localEngineTargets(s, "pi") != 0 {
		t.Fatal("disable did not remove the routes")
	}
	for _, label := range []string{"Use local Claude Code account", "Use local Pi account"} {
		if _, ok := tester.Find(label); !ok {
			t.Fatalf("disabled CLI not offered again: %q", label)
		}
	}
}
