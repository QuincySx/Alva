//go:build desktop

package hubdesktop

import (
	"context"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type uiLocalEngines struct {
	mu         sync.Mutex
	found      []hub.LocalEngineCandidate
	installers []string
	onInstall  func(spec hub.EngineSpec, method string) error
	discover   func(context.Context, hub.LocalEngine) ([]string, error)
	restart    bool
	register   int
}

func (f *uiLocalEngines) install(t *testing.T, s *product.HubService) {
	t.Helper()
	var err error
	s.LocalEngines, err = product.NewLocalEnginesService(t.Context(), s.Store.(hub.LocalEnginesStore), product.LocalEnginesOptions{
		DiscoverModels: f.discover,
		Detect: func(context.Context) []hub.LocalEngineCandidate {
			f.mu.Lock()
			defer f.mu.Unlock()
			return append([]hub.LocalEngineCandidate(nil), f.found...)
		},
		Probe: func(_ context.Context, vendor, command string) hub.LocalEngineCandidate {
			return hub.LocalEngineCandidate{Vendor: vendor, Name: hub.LocalEngineName(vendor), Command: command, Version: "codex-cli 0.169.0", Path: "/Users/someone/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"}
		},
		DetectInstallers: func(context.Context) []string {
			f.mu.Lock()
			defer f.mu.Unlock()
			return append([]string(nil), f.installers...)
		},
		Install: func(_ context.Context, spec hub.EngineSpec, method string) error {
			f.mu.Lock()
			fn := f.onInstall
			f.mu.Unlock()
			if fn != nil {
				return fn(spec, method)
			}
			return nil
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
		Supported: []string{"codex", "codex-acp", "claude", "claude-acp", "pi", "antigravity-cli"},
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
	for _, text := range []string{"本机 AI 工具", "Codex", "接入", "Claude Code", "需在终端登录"} {
		if !tester.HasText(text) {
			t.Fatalf("missing %q: %q", text, tester.Texts())
		}
	}
	// Missing Pi remains visible as a supported agent with a manual path action.
	if _, listed := tester.Find("Local CLI Pi"); !listed || !tester.HasText("未检测到") || tester.HasText("即将支持") {
		t.Fatalf("missing agent was not listed with an accurate state: %q", tester.Texts())
	}
	saveMCPNoticeScreenshot(t, tester, "t2-detected.png")
	connectionClick(t, tester, "Use local Codex account")
	tester.Frame()
	for _, text := range []string{"允许 Alva 使用这台电脑上的 Codex？", "Codex（codex-cli 0.169.0）将在你选择的工作区中以你的系统权限读写文件、运行命令。",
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
		listed = listed || row.name == "Codex 默认" && row.source == "Codex 订阅"
	}
	if !listed {
		t.Fatalf("model selection does not show Codex: %+v", rows)
	}
	saveMCPNoticeScreenshot(t, tester, "t2-enabled.png")
	connectionClick(t, tester, "Disable local Codex")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy })
	tester.Frame()
	if _, offered := tester.Find("Use local Codex account"); codexTargets(s) != 0 || !offered {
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
	if _, offered := tester.Find("Use local Codex account"); !tester.HasText("未检测到") || offered {
		t.Fatalf("missing CLI state: %q", tester.Texts())
	}
	connectionClick(t, tester, "Choose Codex executable")
	tester.Frame()
	connectionType(t, tester, "Codex executable path", "/Users/someone/bin/codex")
	tester.Frame()
	saveMCPNoticeScreenshot(t, tester, "t2-manual.png")
	connectionClick(t, tester, "Check Codex executable")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && p.connections.local.manualVendor == "" })
	tester.Frame()
	if _, offered := tester.Find("Use local Codex account"); !offered {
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

func TestLocalCLIManualPathOpensForEachMissingAgent(t *testing.T) {
	s, _ := connectionsFixture(t)
	(&uiLocalEngines{}).install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	settleLocalEngines(t, p, tester)
	for _, name := range []string{"Codex", "Claude Code", "Pi"} {
		if _, ok := tester.Find("Choose " + name + " executable"); !ok {
			t.Fatalf("missing agent %s cannot choose its own executable", name)
		}
	}
	connectionClick(t, tester, "Choose Codex executable")
	connectionType(t, tester, "Codex executable path", "/fixture/codex")
	connectionClick(t, tester, "Choose Claude Code executable")
	_, codexInput := tester.Find("Codex executable path")
	if codexInput || p.connections.local.manualVendor != "claude" || p.connections.local.manualPath != "" {
		t.Fatal("switching agents carried the Codex input or path to Claude Code")
	}
	const command = "/fixture/claude"
	connectionType(t, tester, "Claude Code executable path", command)
	connectionClick(t, tester, "Check Claude Code executable")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy })
	for _, row := range s.LocalEngines.Snapshot().Rows {
		if row.Vendor == "claude" && row.Candidate.Command != command || row.Vendor == "codex" && row.Candidate.Command != "" {
			t.Fatalf("manual path was applied to the wrong agent: %s %q", row.Vendor, row.Candidate.Command)
		}
	}
}

func TestLocalCLIRedetectionKeepsManualPathOnItsAgent(t *testing.T) {
	s, _ := connectionsFixture(t)
	fake := &uiLocalEngines{}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	settleLocalEngines(t, p, tester)
	connectionClick(t, tester, "Choose Codex executable")
	const command = "/fixture/manual-codex"
	connectionType(t, tester, "Codex executable path", command)
	fake.mu.Lock()
	fake.found = []hub.LocalEngineCandidate{{Vendor: "codex", Name: "Codex", Command: "/fixture/detected-codex", Version: "codex-cli 0.169.0"}}
	fake.mu.Unlock()
	connectionClick(t, tester, "Detect local CLIs")
	settleLocalEngines(t, p, tester)
	_, codexInput := tester.Find("Codex executable path")
	_, claudeInput := tester.Find("Claude Code executable path")
	if !codexInput || claudeInput || p.connections.local.manualVendor != "codex" || p.connections.local.manualPath != command {
		t.Fatal("detecting Codex moved the active path editor to the next missing agent")
	}
	connectionClick(t, tester, "Check Codex executable")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy })
	for _, row := range s.LocalEngines.Snapshot().Rows {
		if row.Vendor == "codex" && row.Candidate.Command != command || row.Vendor == "claude" && row.Candidate.Command != "" {
			t.Fatalf("manual path lost its owner after detection: %s %q", row.Vendor, row.Candidate.Command)
		}
	}
}

func TestEmptyConnectionManagerShowsLocalAgentsAndKeepsAPIEntry(t *testing.T) {
	s := defaultModelFixture(t)
	fake := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/opt/homebrew/bin/codex", Version: "codex-cli 0.169.0", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"},
	}}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	settleLocalEngines(t, p, tester)
	body, bodyOK := tester.Find("Settings body")
	list, listOK := tester.Find("Connection list")
	local, localOK := tester.Find("Local CLIs")
	localEntry, localEntryOK := tester.AccessByRole(ui.RoleButton, "Local agent settings")
	if !bodyOK || !listOK || !localOK || !localEntryOK || localEntry.Current != ui.CurrentPage || list.W != 212 || list.Y+list.H > body.Y+body.H ||
		local.X < list.X+list.W || local.Y != list.Y || localEntry.Bounds.X < list.X || localEntry.Bounds.X+localEntry.Bounds.W > list.X+list.W {
		t.Fatalf("local management should lead the detail pane: body=%+v list=%+v local=%+v entry=%+v", body, list, local, localEntry)
	}
	first, firstOK := tester.Find("添加连接")
	if !firstOK || first.X < list.X || first.X+first.W > list.X+list.W || tester.HasText("还没有模型连接") {
		t.Fatalf("API creation should stay in the list beside local management: %q", tester.Texts())
	}
	connectionClick(t, tester, "Use local Codex account")
	connectionClick(t, tester, "Confirm local engine")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && p.connections.local.confirm == "" })
	if codexTargets(s) != 1 || !tester.HasText("已启用") {
		t.Fatal("confirmed agent did not return to local management with an enabled state")
	}
	tester.Move(1, 1)
	saveConnectionsScreenshotPair(t, tester, "local-agents-no-api-960")
	connectionClick(t, tester, "添加连接")
	tester.Frame()
	if p.connections.mode != "sources" || !tester.HasText("添加连接") {
		t.Fatal("the empty state's add action did not open the source chooser")
	}
}

func TestLocalCLISourceSelectionSurvivesReopeningAndConnectionChanges(t *testing.T) {
	s := defaultModelFixture(t)
	(&uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/opt/homebrew/bin/codex", Version: "codex-cli 0.169.0", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"},
	}}).install(t, s)
	first := saveDefaultModelConnection(t, s, "First API", "first-model")
	second := saveDefaultModelConnection(t, s, "Second API", "second-model")
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	settleLocalEngines(t, p, tester)
	current, covered := tester.AccessByRole(ui.RoleButton, "Connection First API")
	_, localVisible := tester.Find("Local CLIs")
	if !covered || current.Current != ui.CurrentPage || localVisible || !tester.HasText("first-model") {
		t.Fatal("first API should open by default without the local inventory")
	}
	connectionClick(t, tester, "Local agent settings")
	_, apiVisible := tester.Find("Connection model first-model")
	if _, live := tester.Find("Local CLIs"); !live || apiVisible {
		t.Fatal("selecting local agents did not switch the detail pane")
	}
	connectionClick(t, tester, "Use local Codex account")
	connectionClick(t, tester, "Confirm local engine")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && p.connections.local.confirm == "" })
	if !tester.HasText("已启用") || codexTargets(s) < 1 {
		t.Fatal("enabled agent did not appear in local details")
	}
	tester.Move(1, 1)
	saveConnectionsScreenshotPair(t, tester, "local-agents-with-api-960")
	connectionClick(t, tester, "Back to workspace")
	p.openConnections()
	settleConnections(t, p, tester)
	startOpenAIConnection(t, tester)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if _, live := tester.Find("Local CLIs"); !live || !tester.HasText("OpenAI") {
		t.Fatal("entering again or adding an API connection stole the selected local source")
	}
	connectionClick(t, tester, "Connection Second API")
	firstID, _ := hub.ConnectionAccount(first)
	secondID, _ := hub.ConnectionAccount(second)
	entry, _ := s.Connections.Connection(firstID)
	if err := s.Connections.Delete(t.Context(), firstID, entry.Revision); err != nil {
		t.Fatal(err)
	}
	p.observeConnections()
	tester.Frame()
	if p.connections.localSelected || p.connections.selected != secondID || !tester.HasText("second-model") {
		t.Fatal("a background delete of an unrelated connection stole the selected API source")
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
	confirm("claude", "Claude Code", "f5-claude-confirm.png", []string{"允许 Alva 使用这台电脑上的 Claude Code？",
		"Claude Code（2.1.325 (Claude Code)）将在你选择的工作区中以你的系统权限读写文件、运行命令。",
		"账号：Claude Code 以你的用户目录运行，使用与终端里相同的登录和设置（含 /Users/someone/.claude），会话记录也由它保存在那里。这些只由 Claude Code 自己读写，Alva 不读取、不保存其中的登录信息。",
		"审批：你在 Claude Code 设置里的允许/拒绝规则先生效，其余需要确认的操作会在 Alva 弹出审批卡。",
		"以安全模式启动：不加载你的 CLAUDE.md、Skills、已安装的插件、hooks、MCP 服务器和自定义命令；组织管理的策略仍然生效。"}, []string{codexPolicy})
	confirm("pi", "Pi", "f5-pi-confirm.png", []string{"允许 Alva 使用这台电脑上的 Pi？",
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
		if row.local {
			found[row.name] = len(row.routes) == 1
		}
	}
	filters := map[string]string{}
	for _, source := range sources {
		filters[source.name] = source.icon
	}
	if !found["Claude 默认"] || !found["Pi 默认"] || filters["Claude 订阅"] != "brand:claude" || filters["Pi 本地"] != "brand:pi" {
		t.Fatalf("model selection labels: rows %+v filters %+v", found, filters)
	}
	picker := NewNativePage(s)
	pickerTester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		picker.Build(c)
	}, 1240, 850)
	connectionClick(t, pickerTester, "Agent and model")
	pickerTester.Frame()
	for _, label := range []string{"Use claude · engine-default · Claude 订阅", "Use pi · engine-default · Pi 本地", "Filter models: Claude 订阅", "Filter models: Pi 本地"} {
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

func TestConnectionSourcesLocalAgentAccountReusesTheConfirmation(t *testing.T) {
	// Without a local-engines service the source is not offered at all.
	bare, _ := connectionsFixture(t)
	bareTester := openConnectionTestPage(t, NewNativePage(bare), 1240, 850)
	connectionClick(t, bareTester, "添加连接")
	if bareTester.HasText("本机 AI 工具") {
		t.Fatal("local AI tools offered without a local-engines service")
	}

	s, _ := connectionsFixture(t)
	fake := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/opt/homebrew/bin/codex", Version: "codex-cli 0.169.0", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"},
		{Vendor: "claude", Name: "Claude Code", Command: "/opt/homebrew/bin/claude", Version: "2.1.0 (Claude Code)", Path: "/opt/homebrew/bin:/usr/bin:/bin"},
		{Vendor: "pi", Name: "Pi", Problem: "未找到"},
	}}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	settleLocalEngines(t, p, tester)
	connectionClick(t, tester, "添加连接")
	if _, ok := tester.Find("Local account Codex"); ok {
		t.Fatal("CLI offered on API tab")
	}
	saveConnectionsScreenshotPair(t, tester, "add-api")
	connectionType(t, tester, "Search connection sources", "DeepSeek")
	connectionClick(t, tester, "本机 CLI")
	if _, ok := tester.Find("Add OpenAI connection"); ok {
		t.Fatal("API offered on CLI tab")
	}
	for _, text := range []string{"本机 AI 工具", "Codex", "codex-cli 0.169.0 · /opt/homebrew/bin/codex", "Claude Code", "Pi", "未检测到"} {
		if !tester.HasText(text) {
			t.Fatalf("source chooser lacks %q: %q", text, tester.Texts())
		}
	}
	saveConnectionsScreenshotPair(t, tester, "fx1-24-sources")
	connectionType(t, tester, "Search connection sources", "does not match")
	if _, localShown := tester.Find("Local agent accounts"); !tester.HasText("没有匹配的服务") || tester.HasText("API 模型连接") || localShown {
		t.Fatalf("empty search should include feedback without empty groups: %q", tester.Texts())
	}
	connectionType(t, tester, "Search connection sources", "goo")
	if _, ok := tester.Find("Local account Codex"); ok {
		t.Fatal("search kept unrelated local account source")
	}
	connectionType(t, tester, "Search connection sources", "")
	tester.Frame()
	if _, ok := tester.Find("Use local Claude Code account"); ok {
		t.Fatal("a CLI without its login directory was offered")
	}
	showAccountRows := func() {
		t.Helper()
		view, ok := tester.Find("Connection sources viewport")
		if !ok {
			t.Fatal("expanded accounts lost the dialog viewport")
		}
		tester.Scroll(view.X+view.W/2, view.Y+view.H/2, 0, 10000)
	}
	showAccountRows()
	claude, found := tester.Find("Local account Claude Code")
	hasLoginState := false
	for _, node := range tester.AccessAll() {
		if node.Name == "需在终端登录" && !node.Offscreen && claude.Contains(node.Bounds.X, node.Bounds.Y) {
			hasLoginState = true
			break
		}
	}
	if !found || !hasLoginState {
		t.Fatal("Claude Code account row did not display its missing-login status", claude, tester.Texts())
	}
	saveConnectionsScreenshotPair(t, tester, "fx1-24-local-accounts")
	connectionClick(t, tester, "Use local Codex account")
	tester.Frame()
	if !tester.HasText("允许 Alva 使用这台电脑上的 Codex？") || p.connections.mode != "sources" || fake.register != 0 || codexTargets(s) != 0 {
		t.Fatalf("接入 skipped the confirmation: %q", tester.Texts())
	}
	saveConnectionsScreenshot(t, tester, "fx1-24-confirm-light.png")
	tester.Key(0, ui.KeyEscape)
	if p.connections.mode != "sources" || fake.register != 0 || !tester.HasText("本机 AI 工具") {
		t.Fatal("cancelling the confirmation left the source chooser or enabled the CLI")
	}
	showAccountRows()
	connectionClick(t, tester, "Use local Codex account")
	tester.Frame()
	connectionClick(t, tester, "Confirm local engine")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && p.connections.local.confirm == "" })
	tester.Frame()
	if p.connections.mode != "" || fake.register != 1 || codexTargets(s) != 1 || !tester.HasText("已启用") {
		t.Fatalf("confirmed account did not reach model selection and the manager: mode=%q %q", p.connections.mode, tester.Texts())
	}
	// The source now reports it as enabled instead of offering it again.
	connectionClick(t, tester, "添加连接")
	connectionClick(t, tester, "本机 CLI")
	tester.Frame()
	if _, ok := tester.Find("Use local Codex account"); ok || !tester.HasText("已启用") {
		t.Fatal("enabled CLI offered again in the account source")
	}
}

func TestLocalEngineModelsAppearInPickerAndSupportEffort(t *testing.T) {
	s, _ := connectionsFixture(t)
	if err := s.Runtime.RegisterDescriptor("codex", engine.Descriptor{
		Runtime: &settingsRunningEngine{},
		Config:  engine.ConfigSurface{ProviderProtocol: "native", SupportsReasoningEffort: true},
	}); err != nil {
		t.Fatal(err)
	}
	fake := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/opt/homebrew/bin/codex", Version: "codex-cli 0.169.0", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"},
	}}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	settleLocalEngines(t, p, tester)
	connectionClick(t, tester, "Use local Codex account")
	tester.Frame()
	connectionClick(t, tester, "Confirm local engine")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && p.connections.local.confirm == "" })
	tester.Frame()

	connectionClick(t, tester, "Manage Codex models")
	tester.Frame()
	connectionClick(t, tester, "Add custom model for Codex")
	tester.Frame()
	connectionType(t, tester, "Codex models", "gpt-5.4, o3")
	tester.Frame()
	connectionClick(t, tester, "Save Codex models")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.local.busy && len(s.LocalEngines.Targets()) == 3 })

	picker := NewNativePage(s)
	pickerTester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		picker.Build(c)
	}, 1240, 850)
	connectionClick(t, pickerTester, "Agent and model")
	pickerTester.Frame()
	for _, label := range []string{"Use codex · engine-default", "Use codex · gpt-5.4", "Use codex · o3", "Filter models: Codex 订阅"} {
		if _, ok := pickerTester.Find(label); !ok {
			t.Fatalf("model picker missing %q: %q", label, pickerTester.Texts())
		}
	}
	connectionClick(t, pickerTester, "Model options: gpt-5.4")
	pickerTester.Frame()
	connectionClick(t, pickerTester, "Model effort: 高")
	waitWorkspace(t, picker, pickerTester, func() bool { return !picker.composer.modelPicker.saving })
	var gpt54 hub.Target
	for _, target := range s.LocalEngines.Targets() {
		if target.EngineID == "codex" && target.ModelID == "gpt-5.4" {
			gpt54 = target
		}
	}
	if gpt54.ModelID != "gpt-5.4" {
		t.Fatalf("expected codex gpt-5.4 target in local engines: %+v", s.LocalEngines.Targets())
	}
	saved := s.Connections.ModelPreference(gpt54)
	if saved.Options.Generation.ReasoningEffort != "high" {
		t.Fatalf("expected inline click to immediately persist Codex gpt-5.4 reasoning effort high, got %+v", saved)
	}
}

func TestLocalEngineInstallWithMiseAndNPMBecomesAvailable(t *testing.T) {
	s, _ := connectionsFixture(t)
	var installedSpec hub.EngineSpec
	var installedMethod string
	fake := &uiLocalEngines{
		found:      []hub.LocalEngineCandidate{{Vendor: "codex-acp", Name: "Codex ACP", Problem: "未找到"}},
		installers: []string{hub.LocalInstallMise, hub.LocalInstallNPM},
	}
	fake.onInstall = func(spec hub.EngineSpec, method string) error {
		fake.mu.Lock()
		installedSpec, installedMethod = spec, method
		fake.found = []hub.LocalEngineCandidate{{
			Vendor:          "codex-acp",
			Name:            "Codex ACP",
			Command:         "/Users/someone/.local/share/mise/shims/codex-acp",
			Version:         "@agentclientprotocol/codex-acp 2.16.1",
			Path:            "/Users/someone/.local/share/mise/shims:/usr/bin:/bin",
			ConfigDirectory: "/Users/someone/.codex",
		}}
		fake.mu.Unlock()
		return nil
	}
	fake.install(t, s)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	settleLocalEngines(t, p, tester)
	connectionClick(t, tester, "Install Codex ACP")
	tester.Frame()
	for _, want := range []string{"用 mise 安装", "mise use -g npm:@agentclientprotocol/codex-acp", "用 npm 安装", "npm install -g @agentclientprotocol/codex-acp"} {
		if !tester.HasText(want) {
			t.Fatalf("install menu missing %q: %q", want, tester.Texts())
		}
	}
	connectionClick(t, tester, "Install Codex ACP with mise")
	waitWorkspace(t, p, tester, func() bool {
		return !p.connections.local.busy && p.Service.LocalEngines.Snapshot().InstallingVendor == ""
	})
	tester.Frame()
	if installedSpec.ID != "codex-acp" || installedMethod != hub.LocalInstallMise {
		t.Fatalf("unexpected install call: spec=%+v method=%q", installedSpec, installedMethod)
	}
	if _, ok := tester.Find("Use local Codex ACP account"); !ok {
		t.Fatalf("expected Codex ACP to become available after install: %q", tester.Texts())
	}
}
