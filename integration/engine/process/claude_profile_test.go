// INPUT: A temporary native HOME whose .claude profile is unreadable (mode 000), ambient Claude profile variables and an owned stream-json helper child
// OUTPUT: Native Claude profile regressions: native HOME without CLAUDE_CONFIG_DIR, permission-channel argv, distinct account source, redaction and pre-IO refusal
// POS: [integration / native external-engine adapter tests] Proves "use the local Claude account" reaches the child without Alva reading any profile file; no user CLI or account is used
package process

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/bindings"
)

const nativeProfileSecret = "native-profile-secret-24680"

// TestClaudeNativeProfileFixtureProcess records its argv and environment,
// leaks the inherited credential on stderr, then speaks minimal stream-json.
func TestClaudeNativeProfileFixtureProcess(t *testing.T) {
	if os.Getenv("ALVA_CLAUDE_NATIVE") == "" {
		return
	}
	recordFixtureArgv()
	data, _ := json.Marshal(os.Environ())
	_ = os.WriteFile(os.Getenv("ALVA_FIXTURE_ENV_FILE"), data, 0600)
	fmt.Fprintln(os.Stderr, "inherited "+os.Getenv("ANTHROPIC_API_KEY"))
	in := bufio.NewReader(os.Stdin)
	_, _ = in.ReadString('\n')
	fmt.Println(`{"type":"system","subtype":"init","session_id":"native-profile"}`)
	fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"ok"}]}}`)
	fmt.Println(`{"type":"result","subtype":"success","session_id":"native-profile","usage":{"input_tokens":1,"output_tokens":1}}`)
	_, _ = in.ReadString('\n')
	os.Exit(0)
}

// lockedHome is a native HOME with a .claude profile and .claude.json that
// nobody but root can open, so any attempt by Alva to read them would fail.
func lockedHome(t *testing.T) (home, profile string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile = filepath.Join(home, ".claude")
	if err = os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{filepath.Join(profile, "settings.json"), filepath.Join(home, ".claude.json")} {
		if err = os.WriteFile(file, []byte(`{"never":"read"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(file, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Chmod(profile, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(profile, 0o700)
		_ = os.Chmod(filepath.Join(profile, "settings.json"), 0o600)
		_ = os.Chmod(filepath.Join(home, ".claude.json"), 0o600)
	})
	return home, profile
}

func nativeProfileConfig(t *testing.T, profile string, env map[string]string) (Config, string) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "private")
	store, err := bindings.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return Config{Bindings: bindingPorts{store}, Vendor: "claude", Command: binary, PrefixArgs: []string{"-test.run=^TestClaudeNativeProfileFixtureProcess$", "--"},
		Transport: "stream-json", StateDirectory: dir, CLIConfigDirectory: profile, NativeProfile: true, ApprovedHostAccess: true, Env: env}, dir
}

func TestClaudeNativeProfileRunsWithNativeHomeAndWithoutConfigDirectory(t *testing.T) {
	home, profile := lockedHome(t)
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "/ambient/profile-must-be-removed")
	t.Setenv("CLAUDE_SECURESTORAGE_CONFIG_DIR", "/ambient/keychain-profile-must-be-removed")
	t.Setenv("ALVA_NATIVE_MARKER", "inherited")
	t.Setenv("ANTHROPIC_API_KEY", nativeProfileSecret)
	scratch := t.TempDir()
	argvFile, envFile := filepath.Join(scratch, "argv"), filepath.Join(scratch, "env")
	saved := "/fixture/saved-cli-bin:/usr/bin:/bin"
	config, dir := nativeProfileConfig(t, profile, map[string]string{"PATH": saved, "ALVA_CLAUDE_NATIVE": "1", "ALVA_FIXTURE_ARGV_FILE": argvFile, "ALVA_FIXTURE_ENV_FILE": envFile})
	a, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(context.Background())
	var outcome engine.Outcome
	err = a.Execute(t.Context(), engine.Request{OwnerID: "owner", Prompt: "native profile", Workspace: t.TempDir(), AccountSource: a.AccountSource()}, func(event engine.Event) error {
		if event.Kind == engine.Completed {
			outcome = event.Outcome
		}
		return nil
	})
	if err != nil || outcome != engine.Succeeded {
		t.Fatal("native profile run did not succeed", outcome, err)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	if err = json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	env := make(map[string]string)
	for _, entry := range entries {
		key, value, _ := strings.Cut(entry, "=")
		env[key] = value
	}
	if env["HOME"] != home || env["PATH"] != saved || env["ALVA_NATIVE_MARKER"] != "inherited" {
		t.Fatalf("child did not get the native HOME, saved PATH and inherited environment: HOME=%q PATH=%q", env["HOME"], env["PATH"])
	}
	for _, key := range []string{"CLAUDE_CONFIG_DIR", "CLAUDE_SECURESTORAGE_CONFIG_DIR"} {
		if _, set := env[key]; set {
			t.Fatalf("%s reached the child; Claude would use another login item and global config", key)
		}
	}
	argv := recordedArgv(t, argvFile)
	for flag, want := range map[string]string{"--input-format": "stream-json", "--permission-mode": "manual", "--permission-prompt-tool": "stdio"} {
		if got, n := flagValue(argv, flag); got != want || n != 1 {
			t.Fatalf("%s = %q (%d), want %q: %q", flag, got, n, want, argv)
		}
	}
	if !slices.Contains(argv, "--safe-mode") {
		t.Fatal("native profile dropped --safe-mode", argv)
	}
	if _, err = os.Stat(filepath.Join(dir, "home")); !os.IsNotExist(err) {
		t.Fatal("native profile still built a private HOME", err)
	}
	journals, _ := filepath.Glob(filepath.Join(dir, "journals", "*.jsonl"))
	for _, journal := range journals {
		content, _ := os.ReadFile(journal)
		if strings.Contains(string(content), nativeProfileSecret) {
			t.Fatal("inherited credential reached the private journal")
		}
	}
	if len(journals) != 1 {
		t.Fatal("expected one journal", journals)
	}
	explicitConfig, _ := nativeProfileConfig(t, profile, nil)
	explicitConfig.NativeProfile = false
	explicit, err := New(explicitConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer explicit.Close(context.Background())
	if source := a.AccountSource(); !strings.HasPrefix(source, "native HOME Claude profile sha256:") || source == explicit.AccountSource() || strings.Contains(source, home) {
		t.Fatalf("native account source must be distinct from CLAUDE_CONFIG_DIR and hide the path: %q vs %q", source, explicit.AccountSource())
	}
}

func TestClaudeNativeProfileValidationAndChangedHomeRefuseBeforeIO(t *testing.T) {
	home, profile := lockedHome(t)
	t.Setenv("HOME", home)
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Config){
		"vendor":    func(c *Config) { c.Vendor, c.Transport = "pi", "rpc" },
		"transport": func(c *Config) { c.Transport = "" },
		"profile":   func(c *Config) { c.CLIConfigDirectory = "" },
		"home":      func(c *Config) { c.CLIConfigDirectory = other },
	} {
		config, _ := nativeProfileConfig(t, profile, nil)
		config.StateDirectory = filepath.Join(t.TempDir(), "not-created")
		mutate(&config)
		if _, err := New(config); err == nil {
			t.Fatalf("%s: invalid native profile accepted", name)
		}
		if _, err := os.Stat(config.StateDirectory); !os.IsNotExist(err) {
			t.Fatalf("%s: invalid native profile created engine state: %v", name, err)
		}
	}
	config, dir := nativeProfileConfig(t, profile, map[string]string{"ALVA_CLAUDE_NATIVE": "1"})
	a, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(context.Background())
	// HOME now resolves a different (missing) .claude: no journal, no process.
	a.nativeEnvironment = func() []string { return []string{"HOME=" + other, "PATH=/usr/bin:/bin"} }
	err = a.Execute(t.Context(), engine.Request{OwnerID: "owner", Prompt: "must not start", Workspace: t.TempDir(), AccountSource: a.AccountSource()}, func(engine.Event) error {
		t.Fatal("unexpected event from a refused native profile")
		return nil
	})
	if err == nil {
		t.Fatal("changed native HOME ran under another Claude profile")
	}
	if _, err = os.Stat(filepath.Join(dir, "journals")); !os.IsNotExist(err) {
		t.Fatal("refused native profile created a journal", err)
	}
}

func TestComposeClaudeNativeEnvironmentRemovesProfileVariables(t *testing.T) {
	env := composeClaudeNativeEnvironment([]string{"HOME=/u", "claude_config_dir=/x", "CLAUDE_CONFIG_DIR=/y", "Path=/old", "KEEP=1"}, map[string]string{"PATH": "/saved"}, true)
	if env["HOME"] != "/u" || env["PATH"] != "/saved" || env["KEEP"] != "1" || len(env) != 3 {
		t.Fatalf("windows composition: %+v", env)
	}
	env = composeClaudeNativeEnvironment([]string{"HOME=/u", "CLAUDE_SECURESTORAGE_CONFIG_DIR=", "PATH=/old"}, map[string]string{"PATH": "/saved"}, false)
	if _, set := env["CLAUDE_SECURESTORAGE_CONFIG_DIR"]; set || env["PATH"] != "/saved" {
		t.Fatalf("unix composition: %+v", env)
	}
}
