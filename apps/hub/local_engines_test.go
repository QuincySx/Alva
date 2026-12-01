// INPUT: Pure local-engine values and detection candidates
// OUTPUT: Validation bounds and per-vendor enablement defaults regressions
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
	for vendor, transport := range map[string]string{"claude": "stream-json", "pi": "rpc", "antigravity": "acp", "antigravity-cli": "exec"} {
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
