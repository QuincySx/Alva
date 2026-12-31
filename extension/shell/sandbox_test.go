//go:build darwin

package shell

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/QuincySx/Alva/platform/system/process"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func newFixtureWithConfig(t *testing.T, mutate func(*Config)) *fixture {
	t.Helper()
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("explicit local shell unavailable")
	}
	ctx := context.Background()
	repo, err := session.Open(ctx, filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	log, err := repo.Create(ctx, "owner", "native", "")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{repo: repo, log: log, cwd: t.TempDir()}
	workspace, err := workspacefs.OpenWorkspace(f.cwd)
	if err != nil {
		t.Fatal(err)
	}
	guard, err := security.NewGuard(f.cwd, nil, workspace, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(context.Context, security.ApprovalRequest) (security.ApprovalDecision, error) {
		return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	locks, _ := core.NewToolLockRegistry(16)
	cfg := Config{
		Repository:         repo,
		Owner:              "owner",
		SessionID:          "native",
		Cwd:                f.cwd,
		Executable:         "/bin/sh",
		Guard:              guard,
		Locks:              locks,
		ApprovedHostAccess: true,
		Report:             func(context.Context, Activity) error { return nil },
	}
	if mutate != nil {
		mutate(&cfg)
		if cfg.Cwd != f.cwd {
			f.cwd = cfg.Cwd
		}
	}
	f.p, err = New(ctx, cfg)
	if err != nil {
		workspace.Close()
		_ = repo.Close()
		t.Fatal(err)
	}
	m := modelFunc(func(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error { return nil })
	state, err := abi.NewAgentState(m, log, f.p.Tools())
	if err != nil {
		t.Fatal(err)
	}
	f.runtime = abi.RuntimeContext{RunID: "run", State: state, Workspace: f.cwd}
	if err = f.p.OnRunStart(ctx, f.runtime); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		err := f.p.Close(cleanup)
		if err != nil && !abi.OnlyCancellation(err) {
			t.Error(err)
		}
		if !f.p.CleanupComplete() {
			t.Error("owned process leaked")
		}
		workspace.Close()
		if err = repo.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}

func readJobArtifacts(t *testing.T, f *fixture, id string) string {
	t.Helper()
	f.p.mu.Lock()
	j := f.p.jobs[id]
	f.p.mu.Unlock()
	if j == nil {
		t.Fatalf("missing job %s", id)
	}
	j.mu.Lock()
	frames := append([]Frame(nil), j.frames...)
	j.mu.Unlock()
	var b strings.Builder
	for _, frame := range frames {
		_, data, err := f.repo.ReadArtifactFull(context.Background(), "owner", "native", frame.Reference.URI, 2<<20)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
	}
	return b.String()
}

func TestShellDescribeEffectReflectsSandboxConfig(t *testing.T) {
	unsandboxed := newFixture(t)
	desc := unsandboxed.p.tools[0].DescribeEffect(wire.ToolCall{}).Description
	if !strings.Contains(desc, "no OS sandbox") {
		t.Fatalf("unsandboxed DescribeEffect lost 'no OS sandbox': %q", desc)
	}

	strict := newFixtureWithConfig(t, func(cfg *Config) {
		cfg.Sandbox = &process.SandboxPolicy{
			WorkspaceDir: cfg.Cwd,
			AllowNetwork: false,
		}
	})
	strictDesc := strict.p.tools[0].DescribeEffect(wire.ToolCall{}).Description
	if strings.Contains(strictDesc, "no OS sandbox") || !strings.Contains(strictDesc, "OS sandbox") || !strings.Contains(strictDesc, "network blocked") {
		t.Fatalf("sandboxed DescribeEffect inaccurate: %q", strictDesc)
	}

	withNet := newFixtureWithConfig(t, func(cfg *Config) {
		cfg.SandboxForCwd = func(cwd string) *process.SandboxPolicy {
			return &process.SandboxPolicy{
				WorkspaceDir: cwd,
				AllowNetwork: true,
			}
		}
	})
	netDesc := withNet.p.tools[0].DescribeEffect(wire.ToolCall{}).Description
	if strings.Contains(netDesc, "no OS sandbox") || !strings.Contains(netDesc, "OS sandbox") || !strings.Contains(netDesc, "network enabled") {
		t.Fatalf("SandboxForCwd DescribeEffect inaccurate: %q", netDesc)
	}
}

func TestShellSandboxFallbackHonestyWhenBackendUnavailable(t *testing.T) {
	orig := sandboxEffective
	sandboxEffective = func(*process.SandboxPolicy) bool { return false }
	t.Cleanup(func() { sandboxEffective = orig })

	f := newFixtureWithConfig(t, func(cfg *Config) {
		cfg.Sandbox = &process.SandboxPolicy{
			WorkspaceDir:          cfg.Cwd,
			FallbackIfUnavailable: true,
		}
	})
	desc := f.p.tools[0].DescribeEffect(wire.ToolCall{}).Description
	if !strings.Contains(desc, "no OS sandbox") {
		t.Fatalf("unavailable backend with fallback falsely claimed OS sandbox in DescribeEffect: %q", desc)
	}
	if got := jobNotice(f.p.config.Sandbox); got != notice || !strings.Contains(got, "not an OS sandbox") {
		t.Fatalf("unavailable backend with fallback falsely claimed OS sandbox in jobNotice: %q", got)
	}
	var capturedPrompt string
	m := modelFunc(func(_ context.Context, req abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		for _, msg := range req.Messages {
			if msg.Role == wire.RoleSystem {
				for _, block := range msg.Content {
					capturedPrompt += block.Text
				}
			}
		}
		return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "stop"})
	})
	agent, err := core.NewBuilder(m, f.log).Workspace(f.cwd).Plugin(f.p).Plugin(lockPlugin{f.p.config.Locks}).Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.p.OnRunEnd(context.Background(), f.runtime, nil); err != nil {
		t.Fatal(err)
	}
	if err := agent.Run(t.Context(), []wire.Message{wire.TextMessage(wire.RoleUser, "ping")}, func(abi.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(capturedPrompt, "NOT an OS sandbox") {
		t.Fatalf("unavailable backend with fallback falsely claimed OS sandbox in SystemPrompt: %q", capturedPrompt)
	}
}

func TestShellInvalidSandboxConfigFailsClosed(t *testing.T) {
	f := newFixture(t)
	cfg := f.p.config
	cfg.Sandbox = &process.SandboxPolicy{
		WorkspaceDir: cfg.Cwd + "\n(allow default)",
	}
	if _, err := New(t.Context(), cfg); !errors.Is(err, process.ErrInvalidSandboxPolicy) {
		t.Fatalf("expected ErrInvalidSandboxPolicy, got: %v", err)
	}
}

func TestShellSessionsRecipeDetectsSandboxPolicyChange(t *testing.T) {
	f, s, lease := sessionFixture(t)
	result, err := callInRun(t, f, "run", "execute_shell", map[string]any{"command": "cat", "run_in_background": true, "timeout_ms": 60000})
	if err != nil {
		t.Fatal(err)
	}
	id := jobID(t, result)
	if err := lease.OnRunEnd(context.Background(), f.runtime, nil); err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	changed := f.p.config
	changed.Sandbox = &process.SandboxPolicy{WorkspaceDir: f.cwd}
	if _, err := s.Bind(t.Context(), changed); err == nil {
		t.Fatal("Sessions.Bind allowed changing Sandbox policy while a background job was live")
	}
	if err := s.Stop(t.Context(), "owner", "native", id); err != nil {
		t.Fatal(err)
	}
}

func TestShellSandboxEndToEndDarwin(t *testing.T) {
	base := t.TempDir()
	workspaceDir := filepath.Join(base, "workspace")
	outsideDir := filepath.Join(base, "outside")
	secretDir := filepath.Join(base, "secret")
	sandboxTmp := filepath.Join(base, "tmp")
	for _, dir := range []string{workspaceDir, outsideDir, secretDir, sandboxTmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(workspaceDir, "readme.txt"), []byte("hello-workspace"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secretDir, "token.txt"), []byte("SHELL-SANDBOX-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", sandboxTmp)

	ctx := context.Background()
	repo, err := session.Open(ctx, filepath.Join(base, "private"))
	if err != nil {
		t.Fatal(err)
	}
	log, err := repo.Create(ctx, "owner", "native", "")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := workspacefs.OpenWorkspace(workspaceDir)
	if err != nil {
		t.Fatal(err)
	}
	guard, err := security.NewGuard(workspaceDir, nil, ws, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(context.Context, security.ApprovalRequest) (security.ApprovalDecision, error) {
		return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	locks, _ := core.NewToolLockRegistry(16)
	p, err := New(ctx, Config{
		Repository:         repo,
		Owner:              "owner",
		SessionID:          "native",
		Cwd:                workspaceDir,
		Executable:         "/bin/sh",
		Guard:              guard,
		Locks:              locks,
		ApprovedHostAccess: true,
		Report:             func(context.Context, Activity) error { return nil },
		SandboxForCwd: func(cwd string) *process.SandboxPolicy {
			return &process.SandboxPolicy{
				WorkspaceDir: cwd,
				DenyReadDirs: []string{secretDir},
				AllowNetwork: false,
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	m := modelFunc(func(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error { return nil })
	state, err := abi.NewAgentState(m, log, p.Tools())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		repo:    repo,
		log:     log,
		cwd:     workspaceDir,
		p:       p,
		runtime: abi.RuntimeContext{RunID: "run", State: state, Workspace: workspaceDir},
	}
	if err := p.OnRunStart(ctx, f.runtime); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if err := p.Close(cleanup); err != nil && !abi.OnlyCancellation(err) {
			t.Error(err)
		}
		if !p.CleanupComplete() {
			t.Error("owned sandboxed shell leaked")
		}
		ws.Close()
		if err := repo.Close(); err != nil {
			t.Error(err)
		}
	})

	// 1. Reading normal workspace files and writing inside WorkspaceDir succeed.
	res, err := f.call(t, "execute_shell", map[string]any{
		"command": fmt.Sprintf(`cat %q && printf 'written-in-ws' > %q && cat %q`,
			filepath.Join(workspaceDir, "readme.txt"),
			filepath.Join(workspaceDir, "created.txt"),
			filepath.Join(workspaceDir, "created.txt"),
		),
	})
	if err != nil || res.IsError {
		t.Fatalf("sandboxed workspace read/write failed: err=%v result=%+v", err, res)
	}
	id := jobID(t, res)
	if out := readJobArtifacts(t, f, id); !strings.Contains(out, "hello-workspace") || !strings.Contains(out, "written-in-ws") {
		t.Fatalf("missing expected workspace output: %s", out)
	}

	// 2. Writing outside WorkspaceDir fails (permission denied, non-zero exit).
	outsideFile := filepath.Join(outsideDir, "escape.txt")
	res, err = f.call(t, "execute_shell", map[string]any{
		"command": fmt.Sprintf(`printf 'nope' > %q`, outsideFile),
	})
	if err != nil {
		t.Fatalf("unexpected host error for sandboxed write denial: %v", err)
	}
	if !res.IsError {
		t.Fatalf("writing outside workspace succeeded: %+v", res)
	}
	if _, statErr := os.Stat(outsideFile); !os.IsNotExist(statErr) {
		t.Fatalf("outside file created despite sandbox: %v", statErr)
	}

	// 3. Reading inside DenyReadDirs fails (permission denied).
	res, err = f.call(t, "execute_shell", map[string]any{
		"command": fmt.Sprintf(`cat %q`, filepath.Join(secretDir, "token.txt")),
	})
	if err != nil {
		t.Fatalf("unexpected host error for sandboxed read denial: %v", err)
	}
	if !res.IsError {
		t.Fatalf("reading denied directory succeeded: %+v", res)
	}
	if out := readJobArtifacts(t, f, jobID(t, res)); strings.Contains(out, "SHELL-SANDBOX-SECRET") {
		t.Fatalf("secret leaked into artifacts: %s", out)
	}

	// 4. Network connect fails when AllowNetwork is false.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().(*net.TCPAddr)
	accepted := make(chan struct{}, 2)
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
	// Use /usr/bin/nc (standard macOS binary in SafePath) to attempt TCP connect.
	res, err = f.call(t, "execute_shell", map[string]any{
		"command": fmt.Sprintf(`/usr/bin/nc -z -w 1 127.0.0.1 %d`, addr.Port),
	})
	if err != nil {
		t.Fatalf("unexpected host error for sandboxed network check: %v", err)
	}
	if !res.IsError {
		t.Fatalf("local TCP connect succeeded despite AllowNetwork=false: %+v", res)
	}
	select {
	case <-accepted:
		t.Fatal("listener accepted TCP connection despite AllowNetwork=false")
	default:
	}

	// 5. Killing a long-running sandboxed background job terminates & reaps full process group.
	pidFile := filepath.Join(workspaceDir, "grandchild.pid")
	res, err = f.call(t, "execute_shell", map[string]any{
		"command":           fmt.Sprintf(`sleep 30 & echo $! > %q; wait`, pidFile),
		"run_in_background": true,
	})
	if err != nil || res.IsError {
		t.Fatalf("background sandboxed job failed to start: err=%v res=%+v", err, res)
	}
	bgID := jobID(t, res)
	deadline := time.Now().Add(3 * time.Second)
	var grandchildPID int
	for {
		if raw, err := os.ReadFile(pidFile); err == nil {
			if parsed, convErr := strconv.Atoi(strings.TrimSpace(string(raw))); convErr == nil && parsed > 0 {
				grandchildPID = parsed
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for sandboxed grandchild pid file")
		}
		time.Sleep(15 * time.Millisecond)
	}

	if _, err := f.call(t, "kill_shell", map[string]any{"job_id": bgID}); err != nil {
		t.Fatalf("kill_shell on sandboxed job failed: %v", err)
	}
	if !p.CleanupComplete() {
		t.Fatal("plugin CleanupComplete false after killing sandboxed job")
	}
	reapDeadline := time.Now().Add(2 * time.Second)
	for {
		err := syscall.Kill(grandchildPID, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(reapDeadline) {
			t.Fatalf("sandboxed grandchild %d still alive after kill_shell: %v", grandchildPID, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	release, err := locks.Acquire(context.Background(), abi.Scheduling{ExecutionMode: abi.SerialGlobal}, workspaceDir)
	if err != nil {
		t.Fatalf("global lock still held after killing sandboxed job: %v", err)
	}
	release()
}
