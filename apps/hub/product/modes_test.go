package product

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestModeServiceLifecycleAndPersistence(t *testing.T) {
	dir := t.TempDir()
	svc, err := NewModeService(dir)
	if err != nil {
		t.Fatalf("NewModeService: %v", err)
	}

	builtins := svc.List(false)
	if len(builtins) != 4 {
		t.Fatalf("expected 4 built-in modes, got %d", len(builtins))
	}
	if svc.ActiveMode().ID != hub.ModeIDCoding {
		t.Fatalf("expected default active mode coding, got %q", svc.ActiveMode().ID)
	}

	// Clone a custom read-only review mode in 1 step.
	custom, err := svc.CloneFromTemplate(hub.ModeIDCoding, "code-review", "只读审阅")
	if err != nil {
		t.Fatalf("CloneFromTemplate: %v", err)
	}
	custom.AI.CapabilityPacks = []string{hub.CapabilityPackFilesReadOnly, hub.CapabilityPackGitReadOnly}
	if _, err := svc.Save(custom); err != nil {
		t.Fatalf("Save custom mode: %v", err)
	}
	if _, err := svc.SetActiveMode("code-review"); err != nil {
		t.Fatalf("SetActiveMode: %v", err)
	}

	// Built-in modes can be hidden but not deleted; at least 1 must remain visible.
	if err := svc.Delete(hub.ModeIDAssistant); err == nil {
		t.Fatal("expected error deleting built-in mode")
	}
	if err := svc.SetHidden(hub.ModeIDAutomation, true); err != nil {
		t.Fatalf("SetHidden: %v", err)
	}

	// Reload from disk and verify full persistence.
	reloaded, err := NewModeService(dir)
	if err != nil {
		t.Fatalf("reload NewModeService: %v", err)
	}
	if reloaded.ActiveMode().ID != "code-review" {
		t.Fatalf("expected reloaded active mode code-review, got %q", reloaded.ActiveMode().ID)
	}
	if _, ok := reloaded.Get("code-review"); !ok {
		t.Fatal("custom mode missing after reload")
	}
	if auto, ok := reloaded.Get(hub.ModeIDAutomation); !ok || !auto.Hidden {
		t.Fatalf("expected automation mode hidden after reload, got %+v", auto)
	}
	if _, err := os.Stat(filepath.Join(dir, "code-review.json")); err != nil {
		t.Fatalf("expected declarative mode.json on disk: %v", err)
	}

	// Resetting built-in restores hidden=false.
	if reset, err := reloaded.ResetBuiltin(hub.ModeIDAutomation); err != nil || reset.Hidden {
		t.Fatalf("ResetBuiltin failed: %+v err=%v", reset, err)
	}
	// Custom mode can be cleanly deleted.
	if err := reloaded.Delete("code-review"); err != nil {
		t.Fatalf("Delete custom mode: %v", err)
	}
}

func TestModeServiceSessionLockFilterAndHandoff(t *testing.T) {
	svc, err := NewModeService("")
	if err != nil {
		t.Fatalf("NewModeService: %v", err)
	}
	if err := svc.BindSession("s-code", hub.ModeIDCoding); err != nil {
		t.Fatalf("BindSession coding: %v", err)
	}
	if err := svc.BindSession("s-chat", hub.ModeIDAssistant); err != nil {
		t.Fatalf("BindSession assistant: %v", err)
	}
	// Switching desktop active mode must NOT mutate an existing session's birth mode.
	if _, err := svc.SetActiveMode(hub.ModeIDAssistant); err != nil {
		t.Fatalf("SetActiveMode: %v", err)
	}
	if err := svc.BindSession("s-code", hub.ModeIDAssistant); err != nil {
		t.Fatalf("re-bind attempt failed: %v", err)
	}
	if got := svc.EffectiveModeForSession("s-code").ID; got != hub.ModeIDCoding {
		t.Fatalf("expected s-code locked to coding for cache stability, got %q", got)
	}

	all := []hub.Session{
		{ID: "s-code", Title: "Refactor relay", Workspace: "/repo"},
		{ID: "s-chat", Title: "Daily notes"},
		{ID: "s-legacy-ws", Title: "Old repo task", Workspace: "/legacy"},
	}
	inAssistant := svc.FilterSessionsForMode(all, hub.ModeIDAssistant, false)
	if len(inAssistant) != 1 || inAssistant[0].ID != "s-chat" {
		t.Fatalf("unexpected assistant sessions: %+v", inAssistant)
	}
	inCoding := svc.FilterSessionsForMode(all, hub.ModeIDCoding, false)
	if len(inCoding) != 2 {
		t.Fatalf("expected bound coding + legacy workspace session, got %+v", inCoding)
	}
	if gotAll := svc.FilterSessionsForMode(all, hub.ModeIDAssistant, true); len(gotAll) != 3 {
		t.Fatalf("expected showAll=true to return all 3 sessions, got %d", len(gotAll))
	}

	brief, err := svc.BuildHandoffBrief("s-chat", hub.ModeIDCoding, "/repo", "", "Implement the agreed relay flow", []string{"docs/plan.md"})
	if err != nil {
		t.Fatalf("BuildHandoffBrief: %v", err)
	}
	if brief.SourceModeID != hub.ModeIDAssistant || brief.TargetModeID != hub.ModeIDCoding {
		t.Fatalf("unexpected handoff modes: %+v", brief)
	}
}

func TestResolveModePolicyEnforcesTruthfulCapabilitiesAndGroupIsolation(t *testing.T) {
	coding, _ := hub.BuiltinModeProfiles()[0], true
	cp := ResolveModePolicy(coding)
	if !cp.EnableCoding || !cp.Tools.Shell.Enabled || cp.EnableMemory {
		t.Fatalf("coding policy mismatch: %+v", cp)
	}
	if !strings.Contains(cp.CapabilitySummary, "本地文件读写与编程终端") {
		t.Fatalf("coding capability summary missing mounted pack: %q", cp.CapabilitySummary)
	}

	// Group mode MUST disable personal memory even if someone adds memory pack.
	team := hub.BuiltinModeProfiles()[2]
	team.AI.CapabilityPacks = append(team.AI.CapabilityPacks, hub.CapabilityPackMemory)
	tp := ResolveModePolicy(team)
	if tp.EnableMemory {
		t.Fatalf("group-isolated mode must never enable personal user memory: %+v", tp)
	}
	if !tp.DraftOnlySend {
		t.Fatal("team mode must enforce draftOnlySend by default")
	}
}

func TestModeServiceConcurrentWindowsPreserveSessionPolicy(t *testing.T) {
	dir := t.TempDir()
	open := func() *ModeService {
		m, err := NewModeService(dir)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	a, b := open(), open()
	if _, err := a.SetActiveMode(hub.ModeIDAssistant); err != nil {
		t.Fatal(err)
	}
	if err := a.BindSession("a", hub.ModeIDAssistant); err != nil {
		t.Fatal(err)
	}
	if err := b.BindSession("b", hub.ModeIDCoding); err != nil {
		t.Fatal(err)
	}
	if err := b.BindSession("a", hub.ModeIDCoding); err != nil {
		t.Fatal(err)
	}
	if mode := open().ActiveMode().ID; mode != hub.ModeIDAssistant {
		t.Fatalf("binding a background session reset the active mode to %q", mode)
	}
	if _, err := a.SetActiveMode(hub.ModeIDTeam); err != nil {
		t.Fatal(err)
	}
	current := open()
	if current.SessionModeID("a") != hub.ModeIDAssistant || current.SessionModeID("b") != hub.ModeIDCoding {
		t.Fatalf("lost session policies after reopening: %v", current.sessionModes)
	}
	for _, name := range []string{"memory", "board-lanes", "_state"} {
		if _, err := a.CloneFromTemplate(hub.ModeIDAssistant, name, "reserved"); err == nil {
			t.Fatalf("allowed overwrite of %s.json", name)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "_state.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.BindSession("c", hub.ModeIDAssistant); err == nil || a.HasExplicitSessionMode("c") {
		t.Fatal("reported a failed binding as committed")
	}
	if _, err := NewModeService(dir); err == nil {
		t.Fatal("silently lost restrictive modes after a malformed write")
	}
}

func TestModeCreateNeverOverwritesExistingProfiles(t *testing.T) {
	dir := t.TempDir()
	a, err := NewModeService(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewModeService(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CloneFromTemplate(hub.ModeIDAssistant, hub.ModeIDCoding, "覆盖"); err == nil {
		t.Fatal("creation overwrote a built-in")
	}
	results := make(chan error, 2)
	for _, window := range []*ModeService{a, b} {
		go func() { _, err := window.CloneFromTemplate(hub.ModeIDAssistant, "only-one", "只读"); results <- err }()
	}
	if left, right := <-results, <-results; (left == nil) == (right == nil) {
		t.Fatal("exactly one window should succeed", left, right)
	}
	reopened, err := NewModeService(dir)
	if err != nil {
		t.Fatal(err)
	}
	if coding, ok := reopened.Get(hub.ModeIDCoding); !ok || !ResolveModePolicy(coding).EnableCoding {
		t.Fatal("built-in changed")
	}
	if item, ok := reopened.Get("only-one"); !ok || item.Builtin {
		t.Fatal("new mode missing")
	}
}

func TestBuiltinIsolatePluginsAndLegacyModeJSONNormalization(t *testing.T) {
	builtins := map[string]hub.ModeProfile{}
	for _, m := range hub.BuiltinModeProfiles() {
		builtins[m.ID] = m
	}
	if builtins[hub.ModeIDCoding].AI.IsolatePlugins {
		t.Fatal("built-in coding mode must default IsolatePlugins to false")
	}
	for _, id := range []string{hub.ModeIDAssistant, hub.ModeIDTeam, hub.ModeIDAutomation} {
		if !builtins[id].AI.IsolatePlugins {
			t.Fatalf("built-in non-coding mode %q must explicitly set IsolatePlugins=true", id)
		}
	}

	// Legacy saved non-coding mode.json containing removed rightPanels/composer
	// fields and omitting isolatePlugins must decode cleanly and normalize
	// IsolatePlugins=true.
	legacyNonCoding := []byte(`{
		"schemaVersion": 1,
		"id": "legacy-review",
		"name": "历史审阅",
		"ui": {
			"sidebar": "simple",
			"rightPanels": ["web-reader"],
			"composer": ["files", "permission"],
			"showStatusBar": true
		},
		"ai": {
			"capabilityPacks": ["files-readonly", "web"],
			"memoryScope": "user"
		}
	}`)
	decoded, err := hub.DecodeModeProfileJSON(legacyNonCoding)
	if err != nil {
		t.Fatalf("DecodeModeProfileJSON legacy non-coding: %v", err)
	}
	if !decoded.AI.IsolatePlugins {
		t.Fatalf("legacy non-coding mode.json without isolatePlugins should normalize to true: %+v", decoded.AI)
	}

	// Explicit isolatePlugins=false on a non-coding mode is respected.
	explicitOptOut := []byte(`{
		"schemaVersion": 1,
		"id": "legacy-open",
		"name": "开放助理",
		"ui": {"sidebar": "simple", "showStatusBar": true},
		"ai": {"capabilityPacks": ["files-readonly"], "isolatePlugins": false, "memoryScope": "user"}
	}`)
	decodedOptOut, err := hub.DecodeModeProfileJSON(explicitOptOut)
	if err != nil {
		t.Fatalf("DecodeModeProfileJSON explicit opt-out: %v", err)
	}
	if decodedOptOut.AI.IsolatePlugins {
		t.Fatalf("explicit isolatePlugins=false should be respected: %+v", decodedOptOut.AI)
	}

	// Legacy coding mode.json without isolatePlugins stays false.
	legacyCoding := []byte(`{
		"schemaVersion": 1,
		"id": "legacy-coding",
		"name": "历史编码",
		"ui": {"sidebar": "worktree", "showStatusBar": true},
		"ai": {"capabilityPacks": ["coding"], "memoryScope": "project"}
	}`)
	decodedCoding, err := hub.DecodeModeProfileJSON(legacyCoding)
	if err != nil {
		t.Fatalf("DecodeModeProfileJSON legacy coding: %v", err)
	}
	if decodedCoding.AI.IsolatePlugins {
		t.Fatalf("legacy coding mode.json without isolatePlugins should remain false: %+v", decodedCoding.AI)
	}

	// ApplyModePolicyToSettings converges on policy.IsolatePlugins and preserves
	// host-configured developer opt-ins for built-in coding mode.
	hostSettings := hub.Settings{
		Tools: hub.ToolSettings{
			Shell:    hub.ShellSettings{Enabled: true},
			Web:      hub.WebSettings{Enabled: true},
			Planning: true,
			Notebook: true,
		},
		Browser:          hub.BrowserSettings{Enabled: true},
		SubagentsEnabled: true,
		PersistentMemory: true,
		MCP:              []hub.MCPServer{{ID: "github", Enabled: true}, {ID: "cf", Enabled: true}},
		AEP:              []hub.AEPBundle{{ID: "aep-1", Enabled: true}},
	}
	codingProfile := builtins[hub.ModeIDCoding].Clone()
	codingProfile.AI.IsolatePlugins = true
	codingProfile.AI.AllowedMCP = []string{"github"}
	codingApplied := ApplyModePolicyToSettings(hostSettings, ResolveModePolicy(codingProfile))
	if len(codingApplied.MCP) != 1 || codingApplied.MCP[0].ID != "github" || len(codingApplied.AEP) != 0 {
		t.Fatalf("coding mode plugin isolation mismatch: mcp=%+v aep=%+v", codingApplied.MCP, codingApplied.AEP)
	}
	if !codingApplied.Tools.Web.Enabled || !codingApplied.Tools.Notebook || !codingApplied.Browser.Enabled || !codingApplied.SubagentsEnabled || !codingApplied.PersistentMemory {
		t.Fatalf("built-in coding mode should preserve host developer opt-ins: %+v", codingApplied)
	}

	// Non-coding mode with explicit IsolatePlugins=false keeps global MCP/AEP
	// (single if policy.IsolatePlugins path) while still pruning disallowed tools.
	openApplied := ApplyModePolicyToSettings(hostSettings, ResolveModePolicy(decodedOptOut))
	if len(openApplied.MCP) != 2 || len(openApplied.AEP) != 1 {
		t.Fatalf("non-isolated mode should preserve global plugins: mcp=%+v aep=%+v", openApplied.MCP, openApplied.AEP)
	}
	if openApplied.Tools.Shell.Enabled || openApplied.Browser.Enabled {
		t.Fatalf("non-coding mode failed to prune disallowed tools: %+v", openApplied)
	}

	// Saving a non-coding mode with explicit IsolatePlugins=false must persist
	// `"isolatePlugins": false` on disk and survive a fresh ModeService reload
	// without flipping back to true, while legacy files omitting the key still
	// normalize to true on reload.
	dir := t.TempDir()
	svc, err := NewModeService(dir)
	if err != nil {
		t.Fatalf("NewModeService: %v", err)
	}
	if _, err := svc.Save(decodedOptOut); err != nil {
		t.Fatalf("Save explicit opt-out mode: %v", err)
	}
	rawSaved, err := os.ReadFile(filepath.Join(dir, decodedOptOut.ID+".json"))
	if err != nil {
		t.Fatalf("ReadFile saved mode: %v", err)
	}
	if !strings.Contains(string(rawSaved), `"isolatePlugins": false`) {
		t.Fatalf("expected explicit isolatePlugins=false persisted on disk, got:\n%s", string(rawSaved))
	}
	if err := os.WriteFile(filepath.Join(dir, "legacy-review.json"), legacyNonCoding, 0o600); err != nil {
		t.Fatalf("write legacy mode.json: %v", err)
	}
	reloaded, err := NewModeService(dir)
	if err != nil {
		t.Fatalf("reload NewModeService: %v", err)
	}
	gotOptOut, ok := reloaded.Get(decodedOptOut.ID)
	if !ok || gotOptOut.AI.IsolatePlugins {
		t.Fatalf("explicit IsolatePlugins=false flipped after disk reload: ok=%v profile=%+v", ok, gotOptOut)
	}
	gotLegacy, ok := reloaded.Get("legacy-review")
	if !ok || !gotLegacy.AI.IsolatePlugins {
		t.Fatalf("legacy non-coding mode missing isolatePlugins failed to normalize on reload: ok=%v profile=%+v", ok, gotLegacy)
	}
}
