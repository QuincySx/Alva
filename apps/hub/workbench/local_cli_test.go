package workbench

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLocalCodexNativePTY(t *testing.T) {
	if !LocalSupported {
		t.Skip("local terminal unavailable")
	}
	dir := t.TempDir()
	home, profile := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "other-profile"))
	t.Setenv("OPENAI_API_KEY", "not-for-this-program")
	t.Setenv("CODEX_API_KEY", "not-for-this-program")
	t.Setenv("CODEX_THREAD_ID", "not-for-this-program")
	t.Setenv("ALVA_PRIVATE_TEST", "not-for-this-program")
	bin := filepath.Join(home, "my tools")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	command := filepath.Join(bin, "codex")
	script := `#!/bin/sh
set -eu
test -t 0 && test -t 1 && test -t 2 || exit 21
test -z "${OPENAI_API_KEY-}${CODEX_API_KEY-}${CODEX_THREAD_ID-}${ALVA_PRIVATE_TEST-}" || exit 22
test "$TERM" = xterm-256color
printf '%s\n' "$HOME" "$CODEX_HOME" "$PATH" "$@" > received
echo ready
`
	if err := os.WriteFile(command, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := CLILaunch{Vendor: "codex",
		Command: command, Path: bin + ":/usr/bin:/bin", ConfigDirectory: profile,
		Sandbox: "readOnly", Approval: "unlessTrusted",
	}
	terminal, err := testLocalCLI(dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	before := terminal.Terminal()
	if before.Title != "Codex" {
		t.Fatalf("wrong program: %+v", before)
	}
	if _, err := terminal.List(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "received")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("constructor or list started a process", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var last Screen
	if err := terminal.Watch(ctx, before, func(s Screen) { last = s }); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(last.Lines, "ready") {
		t.Fatalf("CLI output missing: %+v", last.Lines)
	}
	data, err := os.ReadFile(filepath.Join(dir, "received"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{home, profile, cfg.Path, "--sandbox", "read-only", "--ask-for-approval", "untrusted"}
	if got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"); !slices.Equal(got, want) {
		t.Fatalf("unexpected launch metadata: %q", got)
	}
}

func TestLocalCodexLookupAndValidation(t *testing.T) {
	if !LocalSupported {
		t.Skip("local terminal unavailable")
	}
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", home)
	t.Setenv("PATH", ".:./bin::")
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(bin, "codex")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := CLILaunch{Vendor: "codex", Sandbox: "workspaceWrite", Approval: "onRequest"}
	cmd, err := cfg.command()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cmd.Args, []string{"codex", "--sandbox", "workspace-write", "--ask-for-approval", "on-request"}) ||
		!slices.Contains(cmd.Env, "CODEX_HOME="+home) {
		t.Fatalf("unexpected native command: %v", cmd.Args)
	}
	var path string
	for _, v := range cmd.Env {
		if strings.HasPrefix(v, "PATH=") {
			path = strings.TrimPrefix(v, "PATH=")
		}
	}
	if !slices.Contains(filepath.SplitList(path), bin) {
		t.Fatal("missing CLI search directory", path)
	}
	args, err := (CLILaunch{Vendor: "codex", Approval: "never"}).arguments()
	if err != nil || !slices.Equal(args, []string{"--ask-for-approval", "never"}) {
		t.Fatal(args, err)
	}
	for _, bad := range []CLILaunch{
		{Command: "codex"}, {Command: "/bin/x\ttest"}, {Command: "/bin/x\x1btest"},
		{Path: ".:" + bin}, {Path: bin + ":"}, {ConfigDirectory: "./secrets"},
		{Sandbox: "--help"}, {Approval: "x\ry"}, {Sandbox: "unknown"}, {Approval: "unknown"},
	} {
		bad.Vendor = "codex"
		if _, err := testLocalCLI(dir, bad); err == nil {
			t.Fatalf("accepted invalid metadata or used fallback: %+v", bad)
		}
	}
}

// Exercise the argument and environment contract independently of herdr.
func testLocalCLI(dir string, cfg CLILaunch) (*Local, error) {
	if !LocalSupported {
		return nil, errors.New("当前版本不支持本机终端")
	}
	cmd, err := cfg.command()
	if err != nil {
		return nil, err
	}
	return NewLocalProgram(dir, cfg.Title(), localProcess(func() *exec.Cmd {
		c := exec.Command(cmd.Args[0], cmd.Args[1:]...)
		c.Dir = dir
		c.Env = cmd.Env
		return c
	}))
}

func TestInteractiveCLIPreservesSelectedPathAndArguments(t *testing.T) {
	if !LocalSupported {
		t.Skip("no local shell")
	}
	// The shell must report a missing explicit binary, not launch codex from PATH.
	home := t.TempDir()
	selected := filepath.Join(home, "tool's $(echo wrong); name", "codex")
	cmd, err := (CLILaunch{Vendor: "codex", Command: selected, Resume: true}).command()
	if err != nil {
		t.Fatal(err)
	}
	line, err := cmd.line()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("/bin/sh", "-c", `printf '%s\n' `+line).Output()
	if err != nil || string(out) != selected+"\nresume\n" {
		t.Fatalf("command changed: %q %v", out, err)
	}
}
