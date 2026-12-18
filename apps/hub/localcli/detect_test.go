//go:build !windows

package localcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// nodeScriptFixture mirrors an npm-installed CLI: a `#!/usr/bin/env node`
// script that only runs when node is on PATH, and node in another directory.
func nodeScriptFixture(t *testing.T) (home, cliDir, nodeDir string) {
	t.Helper()
	root := t.TempDir()
	home, cliDir, nodeDir = filepath.Join(root, "home"), filepath.Join(root, "mise", "npm-openai-codex", "bin"), filepath.Join(root, "mise", "node", "bin")
	writeExecutable(t, filepath.Join(cliDir, "codex"), "#!/usr/bin/env node\nconsole.log('unreachable without node')\n")
	// The fake node prints the version only for `node <script> --version`.
	writeExecutable(t, filepath.Join(nodeDir, "node"), "#!/bin/sh\nif [ \"$2\" = \"--version\" ]; then echo 'codex-cli 9.9.9'; exit 0; fi\nexit 3\n")
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	return home, cliDir, nodeDir
}

func fixedEnvironment(home, login string, known ...string) Environment {
	return Environment{Home: home, ProcessPath: "/usr/bin:/bin", LoginPath: func(context.Context) (string, error) {
		if login == "" {
			return "", errors.New("no login shell")
		}
		return login, nil
	}, KnownDirectories: func(string) []string { return known }}
}

func TestDetectRunsNodeScriptCLIUnderLoginPathAndRecordsThatPath(t *testing.T) {
	home, cliDir, nodeDir := nodeScriptFixture(t)
	found := Detect(t.Context(), fixedEnvironment(home, nodeDir, cliDir))
	if len(found) != 7 || found[0].Vendor != "codex" || found[1].Vendor != "codex-acp" || found[2].Vendor != "claude" || found[3].Vendor != "claude-acp" || found[4].Vendor != "pi" || found[5].Vendor != "antigravity" || found[6].Vendor != "antigravity-cli" {
		t.Fatalf("one candidate per vendor in order: %+v", found)
	}
	codex := found[0]
	if !codex.Usable() || codex.Version != "codex-cli 9.9.9" || codex.Command != filepath.Join(cliDir, "codex") {
		t.Fatalf("node-script CLI not detected: %+v", codex)
	}
	dirs := filepath.SplitList(codex.Path)
	if dirs[0] != cliDir || !strings.Contains(codex.Path, nodeDir) {
		t.Fatalf("saved PATH must start with the CLI directory and include node: %q", codex.Path)
	}
	if codex.ConfigDirectory != filepath.Join(home, ".codex") {
		t.Fatalf("local account directory location not reported: %+v", codex)
	}
	for _, other := range found[1:] {
		if other.Usable() || other.Problem != "未找到" || other.Command != "" {
			t.Fatalf("missing CLI reported as found: %+v", other)
		}
	}
}

func TestDetectWithoutNodeOnPathIsNotUsable(t *testing.T) {
	home, cliDir, _ := nodeScriptFixture(t)
	codex := Detect(t.Context(), fixedEnvironment(home, "", cliDir))[0]
	if codex.Usable() || codex.Problem != "无法运行 --version" || codex.Command == "" {
		t.Fatalf("a GUI PATH without node must not count as detected: %+v", codex)
	}
}

func TestDetectKeepsShimPathAndSkipsMissingConfigDirectory(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "tool", "codex-real")
	writeExecutable(t, real, "#!/bin/sh\necho \"codex-cli 1.0.0 ($(basename \"$0\"))\"\n")
	shims := filepath.Join(root, "shims")
	if err := os.MkdirAll(shims, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(shims, "codex")); err != nil {
		t.Fatal(err)
	}
	codex := Detect(t.Context(), fixedEnvironment(home, "", shims))[0]
	if !codex.Usable() || codex.Command != filepath.Join(shims, "codex") || codex.Version != "codex-cli 1.0.0 (codex)" {
		t.Fatalf("shim must stay the command so it dispatches on its own name: %+v", codex)
	}
	if codex.ConfigDirectory != "" {
		t.Fatalf("absent ~/.codex must not be reported: %+v", codex)
	}
}

func TestDetectReportsClaudeAndPiAccountDirectoriesWithoutOpeningThem(t *testing.T) {
	root := t.TempDir()
	home, bin := filepath.Join(root, "home"), filepath.Join(root, "bin")
	writeExecutable(t, filepath.Join(bin, "codex-acp"), "#!/bin/sh\necho '@agentclientprotocol/codex-acp 2.16.1'\n")
	writeExecutable(t, filepath.Join(bin, "claude"), "#!/bin/sh\necho '2.1.325 (Claude Code)'\n")
	writeExecutable(t, filepath.Join(bin, "claude-agent-acp"), "#!/bin/sh\necho '0.118.1'\n")
	writeExecutable(t, filepath.Join(bin, "pi"), "#!/bin/sh\necho '1.5.2'\n")
	writeExecutable(t, filepath.Join(bin, "agy"), "#!/bin/sh\necho '1.5.20'\n")
	for _, dir := range []string{filepath.Join(home, ".codex"), filepath.Join(home, ".claude"), filepath.Join(home, ".pi", "agent"), filepath.Join(home, ".gemini", "antigravity-cli")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		// Unreadable to everyone but root: only its existence can be observed.
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	}
	found := Detect(t.Context(), fixedEnvironment(home, "", bin))
	codexACP, claude, claudeACP, pi, agyACP, agyCLI := found[1], found[2], found[3], found[4], found[5], found[6]
	if !codexACP.Usable() || codexACP.Version != "@agentclientprotocol/codex-acp 2.16.1" || codexACP.ConfigDirectory != filepath.Join(home, ".codex") {
		t.Fatalf("Codex ACP account location: %+v", codexACP)
	}
	if !claude.Usable() || claude.Version != "2.1.325 (Claude Code)" || claude.ConfigDirectory != filepath.Join(home, ".claude") {
		t.Fatalf("Claude Code account location: %+v", claude)
	}
	if !claudeACP.Usable() || claudeACP.Version != "0.118.1" || claudeACP.ConfigDirectory != filepath.Join(home, ".claude") {
		t.Fatalf("Claude ACP account location: %+v", claudeACP)
	}
	if !pi.Usable() || pi.Version != "1.5.2" || pi.ConfigDirectory != filepath.Join(home, ".pi", "agent") {
		t.Fatalf("Pi account location: %+v", pi)
	}
	if !agyACP.Usable() || agyACP.Version != "1.5.20" || agyACP.ConfigDirectory != filepath.Join(home, ".gemini", "antigravity-cli") {
		t.Fatalf("Antigravity ACP account location: %+v", agyACP)
	}
	if !agyCLI.Usable() || agyCLI.Version != "1.5.20" || agyCLI.ConfigDirectory != filepath.Join(home, ".gemini", "antigravity-cli") {
		t.Fatalf("Antigravity CLI account location: %+v", agyCLI)
	}
}

func TestProbeChecksOnlyAbsoluteExecutables(t *testing.T) {
	home, cliDir, nodeDir := nodeScriptFixture(t)
	env := fixedEnvironment(home, nodeDir)
	if got := Probe(t.Context(), env, "codex", "codex"); got.Usable() || got.Problem == "" {
		t.Fatalf("relative command accepted: %+v", got)
	}
	if got := Probe(t.Context(), env, "codex", filepath.Join(home, ".codex")); got.Usable() {
		t.Fatalf("directory accepted as executable: %+v", got)
	}
	if got := Probe(t.Context(), env, "gemini", "/bin/sh"); got.Usable() {
		t.Fatalf("unsupported vendor accepted: %+v", got)
	}
	got := Probe(t.Context(), env, "codex", filepath.Join(cliDir, "codex"))
	if !got.Usable() || got.Version != "codex-cli 9.9.9" {
		t.Fatalf("hand-chosen node-script CLI not checked under PATH: %+v", got)
	}
}

func TestLoginShellPathReadsOnlyTheMarkedPath(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "zsh")
	// Interactive shells may print banners; only the marked value counts.
	writeExecutable(t, shell, "#!/bin/sh\necho 'welcome banner'\nprintf '\\n%s%s%s\\n' '"+pathBegin+"' '/opt/a/bin:/opt/b/bin' '"+pathEnd+"'\necho 'goodbye'\n")
	path, err := LoginShellPath(t.Context(), shell, dir)
	if err != nil || path != "/opt/a/bin:/opt/b/bin" {
		t.Fatalf("login PATH = %q, %v", path, err)
	}
	writeExecutable(t, filepath.Join(dir, "fish"), "#!/bin/sh\nexit 0\n")
	if _, err = LoginShellPath(t.Context(), filepath.Join(dir, "fish"), dir); err == nil {
		t.Fatal("unsupported shell accepted")
	}
	silent := filepath.Join(t.TempDir(), "bash")
	writeExecutable(t, silent, "#!/bin/sh\necho no markers\n")
	if _, err = LoginShellPath(t.Context(), silent, dir); err == nil {
		t.Fatal("output without markers accepted as PATH")
	}
}

func TestUniqueDropsRelativeAndSeparatorEntries(t *testing.T) {
	got := unique([]string{"/a", "", "rel/bin", "~/.dotnet/tools", "/a/", "/b:c", "/c"})
	if strings.Join(got, ",") != "/a,/c" {
		t.Fatalf("unique = %q", got)
	}
}
