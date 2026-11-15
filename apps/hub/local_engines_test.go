// INPUT: Pure local-engine values and detection candidates
// OUTPUT: Validation bounds, per-vendor enablement defaults and truthful confirmation disclosure regressions
// POS: [L7 Hub product test] One policy shared by SQLite, product service and bootstrap
package hub

import (
	"strings"
	"testing"
)

func TestDefaultLocalEngineUsesFlagDefaultsAndRejectsUnusableCandidates(t *testing.T) {
	candidate := LocalEngineCandidate{Vendor: "codex", Name: "Codex", Command: "/opt/codex", Version: strings.Repeat("v", 300), Path: "/opt:/usr/bin", ConfigDirectory: "/home/u/.codex"}
	engine, err := DefaultLocalEngine(candidate, 7)
	if err != nil || engine.Transport != "app-server" || engine.CodexSandbox != "workspaceWrite" || engine.CodexApprovalPolicy != "onRequest" || len([]rune(engine.Version)) != 120 || engine.EnabledAt != 7 {
		t.Fatalf("codex defaults: %+v %v", engine, err)
	}
	for vendor, transport := range map[string]string{"claude": "stream-json", "pi": "rpc"} {
		candidate.Vendor = vendor
		if engine, err = DefaultLocalEngine(candidate, 1); err != nil || engine.Transport != transport || engine.CodexSandbox != "" {
			t.Fatalf("%s defaults: %+v %v", vendor, engine, err)
		}
	}
	candidate.Problem = "无法运行 --version"
	if _, err = DefaultLocalEngine(candidate, 1); err == nil {
		t.Fatal("unusable candidate enabled")
	}
}

func TestLocalEngineDisclosureMatchesWhatEachVendorStarts(t *testing.T) {
	candidate := LocalEngineCandidate{Command: "/opt/cli", Version: "1", Path: "/opt:/usr/bin"}
	for vendor, want := range map[string][]string{
		"codex":  {"/home/u/.codex", "默认策略：只有工作区可写、网络关闭"},
		"claude": {"以你的用户目录运行", "/home/u/.claude", "允许/拒绝规则先生效", "审批卡", "安全模式", "hooks"},
		"pi":     {"/home/u/.pi/agent", "API Key 环境变量不会带入", "bash、编辑或写文件", "读取和搜索直接执行"},
	} {
		candidate.Vendor, candidate.Name = vendor, LocalEngineName(vendor)
		candidate.ConfigDirectory = map[string]string{"codex": "/home/u/.codex", "claude": "/home/u/.claude", "pi": "/home/u/.pi/agent"}[vendor]
		text := strings.Join(LocalEngineDisclosure(candidate), "\n")
		for _, fact := range want {
			if !strings.Contains(text, fact) {
				t.Fatalf("%s disclosure lacks %q:\n%s", vendor, fact, text)
			}
		}
		if vendor != "codex" && strings.Contains(text, "默认策略") {
			t.Fatalf("%s disclosure claims the Codex native policy:\n%s", vendor, text)
		}
	}
}

func TestLocalEngineValidationBounds(t *testing.T) {
	valid := LocalEngine{Vendor: "codex", Command: "/opt/codex", Path: "/opt:/usr/bin", Transport: "app-server", CodexSandbox: "readOnly", CodexApprovalPolicy: "never"}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*LocalEngine){
		"vendor":        func(e *LocalEngine) { e.Vendor = "gemini" },
		"relative":      func(e *LocalEngine) { e.Command = "codex" },
		"path":          func(e *LocalEngine) { e.Path = "/opt:bin" },
		"newline":       func(e *LocalEngine) { e.Path = "/opt\n/bin" },
		"config":        func(e *LocalEngine) { e.ConfigDirectory = "~/.codex" },
		"transport":     func(e *LocalEngine) { e.Transport = "rpc" },
		"exec policy":   func(e *LocalEngine) { e.Transport = "exec" },
		"policy values": func(e *LocalEngine) { e.CodexSandbox = "workspace-write" },
	} {
		engine := valid
		mutate(&engine)
		if engine.Validate() == nil {
			t.Fatalf("%s accepted: %+v", name, engine)
		}
	}
	set := LocalEngines{Revision: 1, Engines: []LocalEngine{valid, valid}}
	if set.Validate() == nil {
		t.Fatal("duplicate vendor accepted")
	}
	if (LocalEngines{}).Validate() == nil {
		t.Fatal("zero revision accepted")
	}
}
