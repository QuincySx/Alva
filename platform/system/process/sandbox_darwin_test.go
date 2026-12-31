//go:build darwin

package process

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSandboxHelperChild(t *testing.T) {
	mode := os.Getenv("ALVA_SANDBOX_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "tcp-connect":
		addr := os.Getenv("ALVA_SANDBOX_ADDR")
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(13)
		}
		_ = conn.Close()
		fmt.Print("connected")
		os.Exit(0)
	case "fds-and-env":
		stdinData, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(21)
		}
		readFD := os.NewFile(3, "read-fd")
		readData, err := io.ReadAll(readFD)
		if err != nil {
			os.Exit(22)
		}
		dirFD := os.NewFile(4, "dir-fd")
		if err := dirFD.Chdir(); err != nil {
			os.Exit(23)
		}
		dirData, err := os.ReadFile("pinned.txt")
		if err != nil {
			os.Exit(24)
		}
		fmt.Printf("stdin=%s|fd3=%s|dir=%s|env=%s|ambient=%s",
			string(stdinData),
			string(readData),
			string(dirData),
			os.Getenv("EXPLICIT_KEY"),
			os.Getenv("ALVA_SANDBOX_AMBIENT_SECRET"),
		)
		os.Exit(0)
	}
	os.Exit(0)
}

type sandboxTestLayout struct {
	base          string
	workspace     string
	extraWritable string
	outside       string
	secretDir     string
	secretSibling string
	secretFile    string
	sandboxTmp    string
}

func newSandboxTestLayout(t *testing.T) sandboxTestLayout {
	t.Helper()
	base := t.TempDir()
	l := sandboxTestLayout{
		base:          base,
		workspace:     filepath.Join(base, "workspace"),
		extraWritable: filepath.Join(base, "writable"),
		outside:       filepath.Join(base, "outside"),
		secretDir:     filepath.Join(base, "secret-dir"),
		secretSibling: filepath.Join(base, "secret-dir2"),
		secretFile:    filepath.Join(base, "secret.netrc"),
		sandboxTmp:    filepath.Join(base, "tmp"),
	}
	for _, dir := range []string{l.workspace, l.extraWritable, l.outside, l.secretDir, l.secretSibling, l.sandboxTmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(l.workspace, "hello.txt"), []byte("workspace-ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.secretDir, "id_rsa"), []byte("TOP-SECRET-KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.secretSibling, "ok.txt"), []byte("sibling-ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.secretFile, []byte("machine example password supersecret"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Scope os.TempDir() to sandboxTmp so l.outside is genuinely outside
	// WorkspaceDir, WritableDirs, /tmp, /private/tmp, and os.TempDir().
	t.Setenv("TMPDIR", l.sandboxTmp)
	return l
}

func runShell(t *testing.T, cwd string, policy *SandboxPolicy, script string) (int, string, string) {
	t.Helper()
	p, err := Start(Config{
		Command: "/bin/sh",
		Args:    []string{"-c", script},
		Cwd:     cwd,
		Sandbox: policy,
	})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	_ = p.Stdin.Close()
	outCh := make(chan []byte, 1)
	errCh := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(p.Stdout)
		outCh <- b
	}()
	go func() {
		b, _ := io.ReadAll(p.Stderr)
		errCh <- b
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := p.Wait(ctx); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if !p.CleanupComplete() {
		t.Fatal("CleanupComplete is false after Wait")
	}
	code, ok := p.ExitCode()
	if !ok {
		t.Fatal("ExitCode unavailable after Wait")
	}
	return code, string(<-outCh), string(<-errCh)
}

func TestDarwinSandboxWorkspaceReadWriteAndOutsideDenied(t *testing.T) {
	l := newSandboxTestLayout(t)
	policy := &SandboxPolicy{
		WorkspaceDir: l.workspace,
		WritableDirs: []string{l.extraWritable},
		DenyReadDirs: []string{l.secretDir, l.secretFile},
		AllowNetwork: false,
	}

	// 1. Reading workspace files and writing inside workspace, WritableDirs,
	// os.TempDir(), and /dev/null all succeed.
	script := fmt.Sprintf(
		`cat %q && printf 'created' > %q && cat %q && printf 'extra' > %q && printf 'tmp' > %q && printf 'discard' >/dev/null`,
		filepath.Join(l.workspace, "hello.txt"),
		filepath.Join(l.workspace, "out.txt"),
		filepath.Join(l.workspace, "out.txt"),
		filepath.Join(l.extraWritable, "extra.txt"),
		filepath.Join(l.sandboxTmp, "scratch.txt"),
	)
	code, stdout, stderr := runShell(t, l.workspace, policy, script)
	if code != 0 || stdout != "workspace-okcreated" {
		t.Fatalf("workspace read/write failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if data, err := os.ReadFile(filepath.Join(l.workspace, "out.txt")); err != nil || string(data) != "created" {
		t.Fatalf("workspace file not written: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(l.extraWritable, "extra.txt")); err != nil || string(data) != "extra" {
		t.Fatalf("extra writable file not written: %q %v", data, err)
	}

	// 2. Writing outside WorkspaceDir fails (permission denied, non-zero exit).
	outsideTarget := filepath.Join(l.outside, "blocked.txt")
	code, stdout, stderr = runShell(t, l.workspace, policy, fmt.Sprintf(`printf 'escape' > %q`, outsideTarget))
	if code == 0 {
		t.Fatalf("write outside workspace unexpectedly succeeded: stdout=%q stderr=%q", stdout, stderr)
	}
	if !strings.Contains(strings.ToLower(stderr), "not permitted") && !strings.Contains(strings.ToLower(stderr), "permission denied") {
		t.Fatalf("expected permission denial in stderr, got: %q", stderr)
	}
	if _, err := os.Stat(outsideTarget); !os.IsNotExist(err) {
		t.Fatalf("outside target was created despite sandbox: %v", err)
	}
}

func TestDarwinSandboxDenyReadDirsBlocked(t *testing.T) {
	l := newSandboxTestLayout(t)
	// Also test a symlink pointing to the denied directory to confirm realpath coverage.
	secretLink := filepath.Join(l.base, "secret-link")
	if err := os.Symlink(l.secretDir, secretLink); err != nil {
		t.Fatal(err)
	}

	policy := &SandboxPolicy{
		WorkspaceDir: l.workspace,
		DenyReadDirs: []string{secretLink, l.secretFile},
		AllowNetwork: false,
	}

	// Reading via the realpath of the denied directory must fail.
	code, stdout, stderr := runShell(t, l.workspace, policy, fmt.Sprintf(`cat %q`, filepath.Join(l.secretDir, "id_rsa")))
	if code == 0 || strings.Contains(stdout, "TOP-SECRET-KEY") {
		t.Fatalf("reading denied directory succeeded: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(strings.ToLower(stderr), "not permitted") && !strings.Contains(strings.ToLower(stderr), "permission denied") {
		t.Fatalf("expected permission denial for secret dir, got: %q", stderr)
	}

	// Reading via the symlink must also fail.
	code, stdout, stderr = runShell(t, l.workspace, policy, fmt.Sprintf(`cat %q`, filepath.Join(secretLink, "id_rsa")))
	if code == 0 || strings.Contains(stdout, "TOP-SECRET-KEY") {
		t.Fatalf("reading denied symlink succeeded: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// Reading denied regular file must fail.
	code, stdout, stderr = runShell(t, l.workspace, policy, fmt.Sprintf(`cat %q`, l.secretFile))
	if code == 0 || strings.Contains(stdout, "supersecret") {
		t.Fatalf("reading denied file succeeded: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// Sibling directory with shared prefix remains readable.
	code, stdout, stderr = runShell(t, l.workspace, policy, fmt.Sprintf(`cat %q`, filepath.Join(l.secretSibling, "ok.txt")))
	if code != 0 || stdout != "sibling-ok" {
		t.Fatalf("sibling directory unexpectedly blocked: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestDarwinSandboxNetworkBlockedAndAllowed(t *testing.T) {
	l := newSandboxTestLayout(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
			accepted <- struct{}{}
		}
	}()

	runClient := func(allowNet bool) (int, string, string) {
		p, err := Start(Config{
			Command: os.Args[0],
			Args:    []string{"-test.run=^TestSandboxHelperChild$"},
			Cwd:     l.workspace,
			Env: map[string]string{
				"ALVA_SANDBOX_HELPER": "tcp-connect",
				"ALVA_SANDBOX_ADDR":   ln.Addr().String(),
				"GORACE":              "atexit_sleep_ms=0",
			},
			Sandbox: &SandboxPolicy{
				WorkspaceDir: l.workspace,
				AllowNetwork: allowNet,
			},
		})
		if err != nil {
			t.Fatalf("Start(allowNet=%v) failed: %v", allowNet, err)
		}
		_ = p.Stdin.Close()
		outCh := make(chan []byte, 1)
		errCh := make(chan []byte, 1)
		go func() { b, _ := io.ReadAll(p.Stdout); outCh <- b }()
		go func() { b, _ := io.ReadAll(p.Stderr); errCh <- b }()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := p.Wait(ctx); err != nil {
			t.Fatalf("Wait(allowNet=%v) failed: %v", allowNet, err)
		}
		code, ok := p.ExitCode()
		if !ok {
			t.Fatal("missing exit code")
		}
		return code, string(<-outCh), string(<-errCh)
	}

	code, stdout, stderr := runClient(false)
	if code == 0 || stdout == "connected" {
		t.Fatalf("network connect succeeded under AllowNetwork=false: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	select {
	case <-accepted:
		t.Fatal("local listener accepted a connection despite AllowNetwork=false")
	default:
	}

	code, stdout, stderr = runClient(true)
	if code != 0 || stdout != "connected" {
		t.Fatalf("network connect failed under AllowNetwork=true: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestDarwinSandboxCancelReapsFullProcessGroup(t *testing.T) {
	l := newSandboxTestLayout(t)
	policy := &SandboxPolicy{
		WorkspaceDir: l.workspace,
		AllowNetwork: false,
	}
	p, err := Start(Config{
		Command: "/bin/sh",
		Args:    []string{"-c", "sleep 30 & echo $!; wait"},
		Cwd:     l.workspace,
		Sandbox: policy,
	})
	if err != nil {
		t.Fatal(err)
	}
	line := make(chan string, 1)
	go func() {
		var buf [64]byte
		n, _ := p.Stdout.Read(buf[:])
		line <- strings.TrimSpace(string(buf[:n]))
	}()
	var childPID int
	select {
	case raw := <-line:
		childPID, err = strconv.Atoi(raw)
		if err != nil || childPID <= 0 {
			t.Fatalf("expected grandchild pid, got %q (%v)", raw, err)
		}
	case <-time.After(3 * time.Second):
		_ = p.Close(context.Background())
		t.Fatal("timed out waiting for sandboxed grandchild pid")
	}

	// Cancel Wait via context and confirm full process group termination + reap.
	waitCtx, cancelWait := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancelWait()
	if err := p.Wait(waitCtx); err == nil {
		t.Fatal("expected Wait cancellation error")
	}
	if !p.CleanupComplete() {
		t.Fatal("sandboxed process cleanup incomplete after cancellation")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := syscall.Kill(childPID, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sandboxed grandchild %d still alive after group reap: %v", childPID, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDarwinSandboxPreservesStdinReadAndDirectoryDescriptors(t *testing.T) {
	l := newSandboxTestLayout(t)
	t.Setenv("ALVA_SANDBOX_AMBIENT_SECRET", "must-stay-hidden")

	stdinPath := filepath.Join(l.base, "stdin.txt")
	readPath := filepath.Join(l.base, "granted.txt")
	dirPath := filepath.Join(l.base, "pinned-dir")
	if err := os.WriteFile(stdinPath, []byte("stdin-ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(readPath, []byte("fd3-ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirPath, "pinned.txt"), []byte("dirfd-ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	stdinFile, err := os.Open(stdinPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stdinFile.Close()
	readFile, err := os.Open(readPath)
	if err != nil {
		t.Fatal(err)
	}
	defer readFile.Close()
	dirFile, err := os.Open(dirPath)
	if err != nil {
		t.Fatal(err)
	}
	defer dirFile.Close()

	p, err := Start(Config{
		Command:        os.Args[0],
		Args:           []string{"-test.run=^TestSandboxHelperChild$"},
		Cwd:            l.workspace,
		Env:            map[string]string{"ALVA_SANDBOX_HELPER": "fds-and-env", "EXPLICIT_KEY": "explicit-ok", "GORACE": "atexit_sleep_ms=0"},
		StdinFile:      stdinFile,
		ReadFiles:      []*os.File{readFile},
		DirectoryFiles: []*os.File{dirFile},
		Sandbox: &SandboxPolicy{
			WorkspaceDir: l.workspace,
			AllowNetwork: false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(p.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := p.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	code, ok := p.ExitCode()
	want := "stdin=stdin-ok|fd3=fd3-ok|dir=dirfd-ok|env=explicit-ok|ambient="
	if !ok || code != 0 || string(out) != want {
		t.Fatalf("sandbox descriptor/env preservation failed: code=%d ok=%v got=%q want=%q", code, ok, string(out), want)
	}
}

func TestDarwinSandboxFailClosedInvalidPolicyAndSpecialPathEscaping(t *testing.T) {
	l := newSandboxTestLayout(t)

	invalidPolicies := map[string]*SandboxPolicy{
		"empty workspace":         {WorkspaceDir: ""},
		"relative workspace":      {WorkspaceDir: "relative/path"},
		"nul in workspace":        {WorkspaceDir: l.workspace + "\x00evil"},
		"newline in workspace":    {WorkspaceDir: l.workspace + "\n(allow file-write*)"},
		"cr in writable":          {WorkspaceDir: l.workspace, WritableDirs: []string{l.extraWritable + "\r"}},
		"control char in deny":    {WorkspaceDir: l.workspace, DenyReadDirs: []string{l.secretDir + "\x1b"}},
		"relative deny dir":       {WorkspaceDir: l.workspace, DenyReadDirs: []string{"~/.ssh"}},
		"invalid ignores fallback": {WorkspaceDir: l.workspace + "\n(allow default)", FallbackIfUnavailable: true},
	}
	for name, policy := range invalidPolicies {
		t.Run(name, func(t *testing.T) {
			p, err := Start(Config{
				Command: "/bin/sh",
				Args:    []string{"-c", "echo should-not-run"},
				Cwd:     l.workspace,
				Sandbox: policy,
			})
			if err == nil {
				_ = p.Close(context.Background())
				t.Fatalf("expected error for %s, got nil", name)
			}
			if !errors.Is(err, ErrInvalidSandboxPolicy) {
				t.Fatalf("expected ErrInvalidSandboxPolicy for %s, got: %v", name, err)
			}
		})
	}

	// Real directory containing SBPL metacharacters (", \, parentheses, spaces)
	// must be safely escaped without allowing rule injection.
	trickyWS := filepath.Join(l.base, `ws "quoted" \ (allow file-write*)`)
	if err := os.MkdirAll(trickyWS, 0o700); err != nil {
		t.Fatal(err)
	}
	policy := &SandboxPolicy{
		WorkspaceDir: trickyWS,
		AllowNetwork: false,
	}
	code, stdout, stderr := runShell(t, trickyWS, policy, fmt.Sprintf(`printf 'safe' > %q && cat %q`, filepath.Join(trickyWS, "ok.txt"), filepath.Join(trickyWS, "ok.txt")))
	if code != 0 || stdout != "safe" {
		t.Fatalf("tricky workspace write failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	outsideFile := filepath.Join(l.outside, "injected.txt")
	code, _, _ = runShell(t, trickyWS, policy, fmt.Sprintf(`printf 'pwn' > %q`, outsideFile))
	if code == 0 {
		t.Fatal("SBPL metacharacters in workspace path allowed write outside workspace")
	}
	if _, err := os.Stat(outsideFile); !os.IsNotExist(err) {
		t.Fatalf("outside file created via SBPL injection: %v", err)
	}
}

func TestDarwinSandboxUnavailableBinaryFailClosedAndFallback(t *testing.T) {
	l := newSandboxTestLayout(t)
	orig := sandboxExecPath
	sandboxExecPath = filepath.Join(l.base, "missing-sandbox-exec")
	t.Cleanup(func() { sandboxExecPath = orig })

	marker := filepath.Join(l.workspace, "ran.txt")
	_, err := Start(Config{
		Command: "/bin/sh",
		Args:    []string{"-c", fmt.Sprintf("printf ran > %q", marker)},
		Cwd:     l.workspace,
		Sandbox: &SandboxPolicy{
			WorkspaceDir:          l.workspace,
			FallbackIfUnavailable: false,
		},
	})
	if !errors.Is(err, ErrSandboxUnsupported) {
		t.Fatalf("expected ErrSandboxUnsupported when sandbox-exec missing, got: %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("command ran despite fail-closed sandbox unavailable: %v", statErr)
	}

	code, stdout, stderr := runShell(t, l.workspace, &SandboxPolicy{
		WorkspaceDir:          l.workspace,
		FallbackIfUnavailable: true,
	}, "printf fallback-ok")
	if code != 0 || stdout != "fallback-ok" {
		t.Fatalf("fallback execution failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestDefaultSensitiveReadDeniesAndPolicyHelpers(t *testing.T) {
	denies := DefaultSensitiveReadDenies("/Users/alice")
	want := []string{
		"/Users/alice/.ssh",
		"/Users/alice/.aws",
		"/Users/alice/.gnupg",
		"/Users/alice/.kube",
		"/Users/alice/.config/gh",
		"/Users/alice/.netrc",
		"/Users/alice/.npmrc",
		"/Users/alice/.pypirc",
		"/Users/alice/Library/Keychains",
		"/Users/alice/.kiri/run/docker.sock",
		"/Users/alice/.orbstack/run/docker.sock",
		"/var/run/docker.sock",
	}
	if len(denies) != len(want) {
		t.Fatalf("got %d denies, want %d: %v", len(denies), len(want), denies)
	}
	for i := range want {
		if denies[i] != want[i] {
			t.Errorf("denies[%d] = %q, want %q", i, denies[i], want[i])
		}
	}
	if emptyDenies := DefaultSensitiveReadDenies(""); len(emptyDenies) != 1 || emptyDenies[0] != "/var/run/docker.sock" {
		t.Fatalf("empty homeDir denies = %v, want [/var/run/docker.sock]", emptyDenies)
	}

	a := &SandboxPolicy{
		WorkspaceDir: "/tmp/ws",
		WritableDirs: []string{"/tmp/extra"},
		DenyReadDirs: []string{"/Users/alice/.ssh"},
	}
	b := a.Clone()
	if !a.Equal(b) {
		t.Fatal("Clone not equal to original")
	}
	b.WritableDirs[0] = "/tmp/mutated"
	if a.Equal(b) || a.WritableDirs[0] != "/tmp/extra" {
		t.Fatal("Clone shared backing slice")
	}
	var nilPolicy *SandboxPolicy
	if !nilPolicy.Equal(nil) || nilPolicy.Equal(a) || a.Equal(nil) {
		t.Fatal("nil Equal semantics broken")
	}
}
