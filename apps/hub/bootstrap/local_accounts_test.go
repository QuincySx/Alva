// INPUT: A temporary native HOME whose ~/.claude, ~/.claude.json and ~/.pi/agent are unreadable (mode 000), fake claude/pi executables that record argv/env and real localcli detection
// OUTPUT: Claude Code/Pi "使用本机账号" detection → enable → live route → actual child start with the expected profile environment and transport flags, then cold re-registration at Open
// POS: [L7 Hub product test] Proves each local account reaches only its own CLI and that Alva never needs to open the account files; no real CLI or account is used
package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	vendorengine "github.com/QuincySx/Alva/integration/engine/process"
)

// recordingCLI answers `--version`; any other run records its argv (one per
// line) and environment beside itself and exits without reading anything.
func recordingCLI(t *testing.T, dir, name, version string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo '" + version + "'; exit 0; fi\n" +
		"for a in \"$@\"; do printf '%s\\n' \"$a\"; done > \"$0.argv\"\nenv > \"$0.env\"\nexit 1\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// lockedAccountHome holds both CLIs' own account locations, unreadable to
// everyone but root for the whole test.
func lockedAccountHome(t *testing.T, root string) (home, claude, pi string) {
	t.Helper()
	home = filepath.Join(root, "home")
	claude, pi = filepath.Join(home, ".claude"), filepath.Join(home, ".pi", "agent")
	locked := []string{filepath.Join(claude, "settings.json"), filepath.Join(home, ".claude.json"), filepath.Join(pi, "auth.json"), claude, pi}
	for _, dir := range []string{claude, pi} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range locked[:3] {
		if err := os.WriteFile(file, []byte(`{"never":"read by Alva"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range locked {
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for i := len(locked) - 1; i >= 0; i-- {
			_ = os.Chmod(locked[i], 0o700)
		}
	})
	return home, claude, pi
}

func adapterFor(t *testing.T, a *Application, vendor string) *vendorengine.Adapter {
	t.Helper()
	wantBinary := vendor
	if vendor == "antigravity" || vendor == "antigravity-cli" {
		wantBinary = "agy"
	}
	a.externalMu.Lock()
	defer a.externalMu.Unlock()
	for _, adapter := range a.external {
		if adapter.Descriptor().Install.RequiredBinary != wantBinary {
			continue
		}
		if vendor == "antigravity" && !adapter.Capabilities().PermissionCallback {
			continue
		}
		if vendor == "antigravity-cli" && adapter.Capabilities().PermissionCallback {
			continue
		}
		return adapter
	}
	t.Fatalf("no registered %s adapter", vendor)
	return nil
}

func recorded(t *testing.T, command string) ([]string, map[string]string) {
	t.Helper()
	argv, err := os.ReadFile(command + ".argv")
	if err != nil {
		t.Fatal("the registered adapter did not start the CLI", err)
	}
	data, err := os.ReadFile(command + ".env")
	if err != nil {
		t.Fatal(err)
	}
	env := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			env[key] = value
		}
	}
	return strings.Split(strings.TrimSuffix(string(argv), "\n"), "\n"), env
}

func hasFlags(argv []string, flags ...string) bool {
	for i := 0; i+len(flags) <= len(argv); i++ {
		if slices.Equal(argv[i:i+len(flags)], flags) {
			return true
		}
	}
	return false
}

func TestLocalClaudeAndPiUseTheUsersOwnProfileWithoutAlvaReadingIt(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, claudeProfile, piProfile := lockedAccountHome(t, root)
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "/ambient/claude-profile-must-not-reach-the-cli")
	bin := filepath.Join(root, "bin")
	claude := recordingCLI(t, bin, "claude", "2.1.325 (Claude Code)")
	pi := recordingCLI(t, bin, "pi", "1.5.2")
	detection := &localcli.Environment{Home: home, ProcessPath: "/usr/bin:/bin", LoginPath: func(context.Context) (string, error) { return "", errors.New("none") },
		KnownDirectories: func(string) []string { return []string{bin} }}
	data := filepath.Join(root, "data")
	config := Config{OpenStores: testStores, OpenBindings: LocalBindings, DataDirectory: data, LocalEngines: true, DetectLocalEngines: detection}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	engines := a.Service.LocalEngines
	if err = engines.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	for vendor, directory := range map[string]string{"claude": claudeProfile, "pi": piProfile} {
		if row := localRowState(t, a.Service, vendor); row.State != product.LocalEngineAvailable || row.Candidate.ConfigDirectory != directory {
			t.Fatalf("%s detection: %+v", vendor, row)
		}
	}
	if err = engines.Enable(t.Context(), 1, "claude"); err != nil {
		t.Fatal(err)
	}
	if err = engines.Enable(t.Context(), 2, "pi"); err != nil {
		t.Fatal(err)
	}
	digest := func(path string) string { sum := sha256.Sum256([]byte(path)); return hex.EncodeToString(sum[:]) }
	want := map[string]string{"claude": "native HOME Claude profile sha256:" + digest(claudeProfile), "pi": "explicit CLI configuration sha256:" + digest(piProfile)}
	targets := map[string]hub.Target{}
	for vendor, source := range want {
		target, count := localTarget(a.Service, vendor)
		if count != 1 || target.AccountSource != source || target.ModelID != "engine-default" || localRowState(t, a.Service, vendor).State != product.LocalEngineEnabled {
			t.Fatalf("%s live route: %+v (%d)", vendor, target, count)
		}
		if err = a.Service.ValidateTarget(target); err != nil {
			t.Fatal(vendor, "route not selectable", err)
		}
		targets[vendor] = target
	}
	if _, err = os.Stat(claude + ".argv"); !os.IsNotExist(err) {
		t.Fatal("detection or enablement ran more than --version", err)
	}
	// Start each registered adapter once; the fake CLI records and exits.
	for vendor, target := range targets {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		_ = adapterFor(t, a, vendor).Execute(ctx, engine.Request{OwnerID: "owner-" + vendor, Prompt: "hello", Workspace: t.TempDir(), AccountSource: target.AccountSource}, func(engine.Event) error { return nil })
		cancel()
	}
	saved := localRowState(t, a.Service, "claude").Saved.Path
	argv, env := recorded(t, claude)
	if env["HOME"] != home || env["PATH"] != saved {
		t.Fatalf("Claude must run with the native HOME and saved PATH: HOME=%q PATH=%q", env["HOME"], env["PATH"])
	}
	if _, set := env["CLAUDE_CONFIG_DIR"]; set {
		t.Fatal("CLAUDE_CONFIG_DIR reached Claude; it would look up another login item and global config")
	}
	if !hasFlags(argv, "--input-format", "stream-json") || !hasFlags(argv, "--permission-mode", "manual") || !hasFlags(argv, "--permission-prompt-tool", "stdio") || !slices.Contains(argv, "--safe-mode") {
		t.Fatalf("Claude did not get the approval-card transport: %q", argv)
	}
	argv, env = recorded(t, pi)
	if env["PI_CODING_AGENT_DIR"] != piProfile || env["HOME"] == home || !strings.HasPrefix(env["HOME"], data) || env["PATH"] != localRowState(t, a.Service, "pi").Saved.Path {
		t.Fatalf("Pi must use its own agent directory with the private HOME: dir=%q HOME=%q PATH=%q", env["PI_CODING_AGENT_DIR"], env["HOME"], env["PATH"])
	}
	if env["CLAUDE_CONFIG_DIR"] == claudeProfile {
		t.Fatal("Pi received the Claude profile")
	}
	for _, flags := range [][]string{{"--mode", "rpc"}, {"--no-extensions"}, {"--no-mcp"}, {"--no-skills"}, {"--no-context-files"}, {"--no-approve"}, {"--offline"}} {
		if !hasFlags(argv, flags...) {
			t.Fatalf("Pi lacks %q: %q", flags, argv)
		}
	}
	if bridge, n := flagAfter(argv, "--extension"); n != 1 || !strings.HasPrefix(bridge, data) {
		t.Fatalf("Pi must load only the bundled approval extension: %q", argv)
	}
	if err = engines.Disable(t.Context(), 3, "claude"); err != nil {
		t.Fatal(err)
	}
	if a.Service.ValidateTarget(targets["claude"]) == nil {
		t.Fatal("disabled Claude route still accepted for Send")
	}
	if err = engines.Enable(t.Context(), 4, "claude"); err != nil {
		t.Fatal(err)
	}
	closeApp(t, a)
	for _, command := range []string{claude, pi} {
		_ = os.Remove(command + ".argv")
	}
	// Cold start: the saved choices register again without starting either CLI.
	a, err = Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	for vendor, source := range want {
		if target, count := localTarget(a.Service, vendor); count != 1 || target.AccountSource != source || localRowState(t, a.Service, vendor).State != product.LocalEngineEnabled {
			t.Fatalf("%s cold registration: %+v (%d)", vendor, target, count)
		}
	}
	for _, command := range []string{claude, pi} {
		if _, err = os.Stat(command + ".argv"); !os.IsNotExist(err) {
			t.Fatal("Open started a local CLI", err)
		}
	}
}

func TestLocalClaudeRefusesAHomeWhoseProfileMoved(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, claudeProfile, _ := lockedAccountHome(t, root)
	claude := recordingCLI(t, filepath.Join(root, "bin"), "claude", "2.1.325 (Claude Code)")
	data := filepath.Join(root, "data")
	saveLocalEngines(t, data, hub.LocalEngine{Vendor: "claude", Command: claude, Path: filepath.Dir(claude) + ":/usr/bin:/bin", ConfigDirectory: claudeProfile, Transport: "stream-json", EnabledAt: 1})
	// HOME now points elsewhere, so the CLI would resolve another profile.
	t.Setenv("HOME", filepath.Join(root, "elsewhere"))
	a, err := Open(t.Context(), Config{OpenStores: testStores, OpenBindings: LocalBindings, DataDirectory: data, LocalEngines: true})
	if err != nil {
		t.Fatal("a moved profile must not block the application", err)
	}
	defer closeApp(t, a)
	if row := localRowState(t, a.Service, "claude"); row.State != product.LocalEngineFailed || !strings.Contains(row.Problem, "~/.claude") {
		t.Fatalf("moved profile row: %+v", row)
	}
	if _, count := localTarget(a.Service, "claude"); count != 0 {
		t.Fatal("moved profile still offered a route")
	}
	if _, err = os.Stat(claude + ".argv"); !os.IsNotExist(err) {
		t.Fatal("assembly started the CLI", err)
	}
	if _, err = Open(t.Context(), Config{OpenStores: testStores, OpenBindings: LocalBindings, DataDirectory: filepath.Join(root, "flags"),
		External: []ExternalEngine{{Vendor: "pi", Command: claude, ApprovedHostAccess: true, Transport: "rpc", CLIConfigDirectory: claudeProfile, NativeProfile: true}}}); err == nil {
		t.Fatal("native profile accepted for a vendor other than Claude")
	}
	if _, err = os.Stat(filepath.Join(root, "flags")); !os.IsNotExist(err) {
		t.Fatal("invalid native profile created storage", err)
	}
}

func flagAfter(argv []string, flag string) (string, int) {
	value, count := "", 0
	for i, arg := range argv {
		if arg == flag && i+1 < len(argv) {
			value, count = argv[i+1], count+1
		}
	}
	return value, count
}

func TestLocalAntigravityUsesNativeProfileWithSanitizedEnvAndNeverReadsIt(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	agyProfile := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyProfile, 0o700); err != nil {
		t.Fatal(err)
	}
	settingsFile := filepath.Join(agyProfile, "settings.json")
	if err := os.WriteFile(settingsFile, []byte(`{"never":"read"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(settingsFile, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(agyProfile, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(agyProfile, 0o700)
		_ = os.Chmod(settingsFile, 0o600)
	})

	t.Setenv("HOME", home)
	t.Setenv("AGY_ACP_STORAGE", "file")
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/ambient/adc.json")
	t.Setenv("GEMINI_API_KEY", "ambient-key-must-not-reach-agy")
	bin := filepath.Join(root, "bin")
	agy := recordingCLI(t, bin, "agy", "1.5.20")
	detection := &localcli.Environment{
		Home: home, ProcessPath: "/usr/bin:/bin",
		LoginPath:        func(context.Context) (string, error) { return "", errors.New("none") },
		KnownDirectories: func(string) []string { return []string{bin} },
	}
	data := filepath.Join(root, "data")
	config := Config{OpenStores: testStores, OpenBindings: LocalBindings, DataDirectory: data, LocalEngines: true, DetectLocalEngines: detection}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	engines := a.Service.LocalEngines
	if err = engines.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if row := localRowState(t, a.Service, "antigravity"); row.State != product.LocalEngineAvailable || row.Candidate.ConfigDirectory != agyProfile {
		t.Fatalf("antigravity detection: %+v", row)
	}
	if row := localRowState(t, a.Service, "antigravity-cli"); row.State != product.LocalEngineAvailable || row.Candidate.ConfigDirectory != agyProfile {
		t.Fatalf("antigravity-cli detection: %+v", row)
	}
	if err = engines.Enable(t.Context(), 1, "antigravity"); err != nil {
		t.Fatal(err)
	}
	if err = engines.Enable(t.Context(), 2, "antigravity-cli"); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(agyProfile))
	wantACPSource := "native HOME Antigravity profile sha256:" + hex.EncodeToString(sum[:])
	wantCLISource := "native HOME Antigravity CLI profile sha256:" + hex.EncodeToString(sum[:])
	targetACP, countACP := localTarget(a.Service, "antigravity")
	if countACP != 1 || targetACP.AccountSource != wantACPSource || targetACP.ModelID != "engine-default" {
		t.Fatalf("antigravity ACP target: %+v (%d)", targetACP, countACP)
	}
	targetCLI, countCLI := localTarget(a.Service, "antigravity-cli")
	if countCLI != 1 || targetCLI.AccountSource != wantCLISource || targetCLI.ModelID != "engine-default" {
		t.Fatalf("antigravity CLI target: %+v (%d)", targetCLI, countCLI)
	}
	if _, err = os.Stat(agy + ".argv"); !os.IsNotExist(err) {
		t.Fatal("detection or enablement ran more than --version", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	_ = adapterFor(t, a, "antigravity").Execute(ctx, engine.Request{OwnerID: "owner-agy", Prompt: "hello", Workspace: t.TempDir(), AccountSource: targetACP.AccountSource}, func(engine.Event) error { return nil })
	cancel()

	argv, env := recorded(t, agy)
	if env["HOME"] != home || env["AGY_CLI_DISABLE_AUTO_UPDATE"] != "true" {
		t.Fatalf("Antigravity ACP env missing HOME/auto-update disable: HOME=%q auto=%q", env["HOME"], env["AGY_CLI_DISABLE_AUTO_UPDATE"])
	}
	for _, scrubbed := range []string{"AGY_ACP_STORAGE", "GOOGLE_APPLICATION_CREDENTIALS", "GEMINI_API_KEY"} {
		if _, exists := env[scrubbed]; exists {
			t.Fatalf("%s leaked into Antigravity ACP child env", scrubbed)
		}
	}
	if !hasFlags(argv, "--settings", `{"useG1Credits":false}`, "acp", "--disable-telemetry") {
		t.Fatalf("Antigravity ACP did not receive safe ACP argv: %q", argv)
	}
	if lines := product.LocalEngineDisclosure(localRowState(t, a.Service, "antigravity").Candidate); len(lines) < 3 || !strings.Contains(strings.Join(lines, "\n"), "agy acp") {
		t.Fatalf("unexpected Antigravity ACP disclosure: %v", lines)
	}

	// Now start the simultaneously-enabled Antigravity CLI headless adapter.
	_ = os.Remove(agy + ".argv")
	_ = os.Remove(agy + ".env")
	ctx, cancel = context.WithTimeout(t.Context(), 20*time.Second)
	_ = adapterFor(t, a, "antigravity-cli").Execute(ctx, engine.Request{OwnerID: "owner-agy-cli", Prompt: "hello", Workspace: t.TempDir(), AccountSource: targetCLI.AccountSource}, func(engine.Event) error { return nil })
	cancel()

	argv, env = recorded(t, agy)
	if env["HOME"] != home || env["AGY_CLI_DISABLE_AUTO_UPDATE"] != "true" {
		t.Fatalf("Antigravity CLI env missing HOME/auto-update disable: HOME=%q auto=%q", env["HOME"], env["AGY_CLI_DISABLE_AUTO_UPDATE"])
	}
	for _, scrubbed := range []string{"AGY_ACP_STORAGE", "GOOGLE_APPLICATION_CREDENTIALS", "GEMINI_API_KEY"} {
		if _, exists := env[scrubbed]; exists {
			t.Fatalf("%s leaked into Antigravity CLI child env", scrubbed)
		}
	}
	if !hasFlags(argv, "--settings", `{"useG1Credits":false}`, "--input-format", "stream-json", "--output-format", "stream-json", "--sandbox") {
		t.Fatalf("Antigravity CLI did not receive headless argv: %q", argv)
	}
	if lines := product.LocalEngineDisclosure(localRowState(t, a.Service, "antigravity-cli").Candidate); len(lines) < 3 || !strings.Contains(strings.Join(lines, "\n"), "stream-json") {
		t.Fatalf("unexpected Antigravity CLI disclosure: %v", lines)
	}
}
