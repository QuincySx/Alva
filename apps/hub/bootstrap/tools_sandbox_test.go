package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func bindOptionalShellTool(t *testing.T, a *Application, owner, native, cwd string, shellSettings hub.ShellSettings) (abi.Tool, func()) {
	t.Helper()
	ctx := t.Context()
	if _, err := a.Repository.Create(ctx, owner, native, ""); err != nil {
		t.Fatal(err)
	}
	ws, err := workspacefs.OpenWorkspace(cwd)
	if err != nil {
		t.Fatal(err)
	}
	guard, err := security.NewGuard(cwd, nil, ws, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(context.Context, security.ApprovalRequest) (security.ApprovalDecision, error) {
		return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
	})))
	if err != nil {
		ws.Close()
		t.Fatal(err)
	}
	locks, err := core.NewToolLockRegistry(16)
	if err != nil {
		ws.Close()
		t.Fatal(err)
	}
	var (
		plugins           []core.Plugin
		trusted           []abi.Tool
		jsonApprovalTools []abi.Tool
		resources         []attemptResource
	)
	retain := func() (func(), error) { return func() {}, nil }
	report := func(context.Context, string, string, string) error { return nil }
	if err := a.optionalTools(ctx, owner, native, cwd, hub.ToolSettings{Shell: shellSettings}, ws, guard, locks, nil, report, retain, &plugins, &trusted, &jsonApprovalTools, &resources); err != nil {
		ws.Close()
		t.Fatalf("optionalTools: %v", err)
	}
	var execTool abi.Tool
	for _, tool := range trusted {
		if tool.Name() == "execute_shell" {
			execTool = tool
			break
		}
	}
	if execTool == nil {
		ws.Close()
		t.Fatal("execute_shell was not registered by optionalTools")
	}
	cleanup := func() {
		for _, res := range resources {
			_ = res.Close(context.Background())
		}
		ws.Close()
	}
	return execTool, cleanup
}

func TestBootstrapOptionalToolsUnsandboxedLeavesConfigNil(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a, err := Open(ctx, waitConfig(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()

	cwd := t.TempDir()
	execTool, cleanup := bindOptionalShellTool(t, a, "owner-unsandboxed", "native-unsandboxed", cwd, hub.ShellSettings{
		Enabled:            true,
		HostAccessApproved: true,
		Sandbox:            hub.ShellSandboxSettings{Enabled: false},
	})
	defer cleanup()

	desc := execTool.DescribeEffect(wire.ToolCall{}).Description
	if !strings.Contains(desc, "no OS sandbox") {
		t.Fatalf("unsandboxed optionalTools did not leave shell.Config.Sandbox nil: %q", desc)
	}
}

func TestBootstrapOptionalToolsSandboxEnforcedOnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("OS Seatbelt shell sandbox enforcement test requires darwin")
	}

	base := t.TempDir()
	cwd := filepath.Join(base, "workspace")
	outsideDir := filepath.Join(base, "outside")
	sandboxTmp := filepath.Join(base, "tmp")
	for _, dir := range []string{cwd, outsideDir, sandboxTmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Isolate os.TempDir() so outsideDir is genuinely outside writable temp paths.
	t.Setenv("TMPDIR", sandboxTmp)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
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

	insideFile := filepath.Join(cwd, "ok.txt")
	outsideFile := filepath.Join(outsideDir, "escape.txt")
	commands := []string{
		fmt.Sprintf("printf 'inside-ok' > %q", insideFile),
		fmt.Sprintf("printf 'escape-nope' > %q", outsideFile),
		fmt.Sprintf("/usr/bin/nc -z -w 1 127.0.0.1 %d", port),
	}

	type toolOutcome struct {
		isError bool
		content string
	}
	outcomes := make([]toolOutcome, 0, len(commands))
	var step atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		idx := int(step.Add(1)) - 1
		if idx > 0 {
			for i := len(req.Messages) - 1; i >= 0; i-- {
				if req.Messages[i].Role == "tool" {
					content := req.Messages[i].Content
					outcomes = append(outcomes, toolOutcome{
						isError: strings.Contains(content, `"is_error":true`) || strings.Contains(content, "failed") || strings.Contains(content, "exit_code"),
						content: content,
					})
					break
				}
			}
		}
		if idx < len(commands) {
			args, _ := json.Marshal(map[string]any{"command": commands[idx]})
			w.Header().Set("Content-Type", "text/event-stream")
			delta := map[string]any{"tool_calls": []any{map[string]any{
				"index": 0,
				"id":    fmt.Sprintf("sandbox-call-%d", idx),
				"type":  "function",
				"function": map[string]string{
					"name":      "execute_shell",
					"arguments": string(args),
				},
			}}}
			data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": "tool_calls"}}})
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
			return
		}
		waitReply(w, "", "", "sandbox checks complete")
	}))
	defer server.Close()

	ctx := t.Context()
	a, err := Open(ctx, waitConfig(t, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()

	// First verify optionalTools describes sandbox accurately for AllowNetwork=false and AllowNetwork=true.
	strictTool, cleanupStrict := bindOptionalShellTool(t, a, "owner-strict", "native-strict", cwd, hub.ShellSettings{
		Enabled:            true,
		HostAccessApproved: true,
		Sandbox:            hub.ShellSandboxSettings{Enabled: true, AllowNetwork: false},
	})
	strictDesc := strictTool.DescribeEffect(wire.ToolCall{}).Description
	cleanupStrict()
	if strings.Contains(strictDesc, "no OS sandbox") || !strings.Contains(strictDesc, "OS sandbox") || !strings.Contains(strictDesc, "network blocked") {
		t.Fatalf("sandboxed optionalTools DescribeEffect inaccurate: %q", strictDesc)
	}

	netTool, cleanupNet := bindOptionalShellTool(t, a, "owner-net", "native-net", cwd, hub.ShellSettings{
		Enabled:            true,
		HostAccessApproved: true,
		Sandbox:            hub.ShellSandboxSettings{Enabled: true, AllowNetwork: true},
	})
	netDesc := netTool.DescribeEffect(wire.ToolCall{}).Description
	cleanupNet()
	if strings.Contains(netDesc, "no OS sandbox") || !strings.Contains(netDesc, "OS sandbox") || !strings.Contains(netDesc, "network enabled") {
		t.Fatalf("sandboxed AllowNetwork=true DescribeEffect inaccurate: %q", netDesc)
	}

	// Now enable Shell.Sandbox in Hub AppSettings and run a real Hub session Turn.
	scope := product.SettingsScope{App: true}
	view, err := a.Service.Settings.Load(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	desired := view.Capabilities
	desired.Tools.Shell.Sandbox = hub.ShellSandboxSettings{Enabled: true, AllowNetwork: false}
	if _, err := a.Service.Settings.Save(ctx, scope, product.SectionTools, view.Fingerprints[product.SectionTools], desired); err != nil {
		t.Fatalf("save shell sandbox settings: %v", err)
	}

	session, err := createLive(a.Service, ctx, "sandbox-turn", cwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Service.Submit(ctx, session.ID, "run sandboxed shell checks", nil); err != nil {
		t.Fatal(err)
	}
	for i := range commands {
		approval := nextApproval(t, a, session.ID)
		if approval.ToolName != "execute_shell" {
			t.Fatalf("step %d: unexpected approval tool %q", i, approval.ToolName)
		}
		if err := a.Service.RespondApproval(ctx, session.ID, approval.ID, true); err != nil {
			t.Fatalf("step %d: RespondApproval: %v", i, err)
		}
	}
	detail := awaitTerminal(t, a, session.ID)
	if detail.Session.Status != engine.Succeeded {
		t.Fatalf("turn status = %s, want Succeeded", detail.Session.Status)
	}

	// 1. Writing inside cwd succeeded.
	got, err := os.ReadFile(insideFile)
	if err != nil || string(got) != "inside-ok" {
		t.Fatalf("sandboxed execute_shell failed to write inside cwd: data=%q err=%v", string(got), err)
	}
	// 2. Writing outside cwd failed.
	if _, err := os.Stat(outsideFile); !os.IsNotExist(err) {
		t.Fatalf("sandboxed execute_shell wrote outside cwd: err=%v", err)
	}
	// 3. Network connect failed when AllowNetwork == false.
	select {
	case <-accepted:
		t.Fatal("sandboxed execute_shell connected to local TCP listener despite AllowNetwork=false")
	default:
	}

	if len(outcomes) != len(commands) {
		t.Fatalf("captured %d tool outcomes, want %d", len(outcomes), len(commands))
	}
	if strings.Contains(outcomes[0].content, `"status":"failed"`) {
		t.Fatalf("inside-cwd write reported failure: %s", outcomes[0].content)
	}
	if !strings.Contains(outcomes[1].content, `"status":"failed"`) {
		t.Fatalf("outside-cwd write did not fail under sandbox: %s", outcomes[1].content)
	}
	if !strings.Contains(outcomes[2].content, `"status":"failed"`) {
		t.Fatalf("network connect did not fail under sandbox: %s", outcomes[2].content)
	}
}
