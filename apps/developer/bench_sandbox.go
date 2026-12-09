package developer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/platform/system/strictjson"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const (
	benchShellMaxCommandBytes   = 8 << 10
	benchShellDefaultTimeoutSec = 30
	benchShellMaxTimeoutSec     = 120
	benchShellCaptureMaxBytes   = 1 << 20
	benchShellInlineMaxBytes    = 3400 // stays under harness 4 KiB resultInlineLimit
	benchShellInlineMaxLines    = 100
)

type benchShellExecResult struct {
	ExitCode        int
	Output          string
	CaptureTruncate bool
	TimedOut        bool
	DurationMS      int64
}

type benchShellRunner interface {
	Exec(ctx context.Context, command string, timeout time.Duration) (benchShellExecResult, error)
	Close() error
}

// benchDockerSandbox manages one network-disabled, unprivileged container
// mounted to a single task's temporary workspace for the duration of that task.
type benchDockerSandbox struct {
	containerName string
	workDir       string
	closeOnce     sync.Once
}

func sandboxImageForTask(spec BenchTaskSpec) (image string, workDir string, ok bool) {
	switch spec.GraderKind {
	case "docker-python":
		return benchPytestImage, "/work", true
	case "docker-browser":
		return benchBrowserImage, "/work", true
	case "docker-node-test":
		return benchNodeImage, "/work", true
	case "docker-pytest":
		return benchPytestImage, "/app", true
	default:
		return "", "", false
	}
}

func startBenchDockerSandbox(ctx context.Context, image, workspaceRoot, workDir string) (*benchDockerSandbox, error) {
	name := "alva-bench-sbx-" + shortRandHex(6)
	args := []string{
		"run", "-d", "--rm",
		"--name", name,
		"--network", "none",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges",
		"--pids-limit=128",
		"--memory=1g",
		"--cpus=2",
		"--tmpfs", "/tmp:rw,nosuid,size=128m",
		"-e", "HOME=/tmp",
		"-e", "PYTHONDONTWRITEBYTECODE=1",
		"-w", workDir,
		"-v", workspaceRoot + ":" + workDir,
		image,
		"sleep", "3600",
	}
	startCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(startCtx, "docker", args...)
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("start docker sandbox (%s): %w: %s", image, err, truncateUTF8(strings.TrimSpace(out.String()), 256))
	}
	return &benchDockerSandbox{containerName: name, workDir: workDir}, nil
}

func (s *benchDockerSandbox) Exec(ctx context.Context, command string, timeout time.Duration) (benchShellExecResult, error) {
	if s == nil || s.containerName == "" {
		return benchShellExecResult{}, errors.New("docker sandbox is not running")
	}
	if timeout <= 0 || timeout > benchShellMaxTimeoutSec*time.Second {
		timeout = benchShellDefaultTimeoutSec * time.Second
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(execCtx, "docker", "exec", "-w", s.workDir, s.containerName, "sh", "-c", command)
	buf := &boundedBuffer{limit: benchShellCaptureMaxBytes}
	cmd.Stdout = buf
	cmd.Stderr = buf

	started := time.Now()
	err := cmd.Run()
	dur := time.Since(started).Milliseconds()

	res := benchShellExecResult{
		Output:          string(buf.bytes()),
		CaptureTruncate: buf.truncated,
		DurationMS:      dur,
	}
	if err == nil {
		res.ExitCode = 0
		return res, nil
	}
	if errors.Is(execCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		res.ExitCode = -1
		res.TimedOut = true
		return res, nil
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res, nil
	}
	return res, err
}

func (s *benchDockerSandbox) Close() error {
	if s == nil || s.containerName == "" {
		return nil
	}
	var closeErr error
	s.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		closeErr = exec.CommandContext(ctx, "docker", "rm", "-f", s.containerName).Run()
	})
	return closeErr
}

type boundedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if b.limit <= 0 {
		return n, nil
	}
	rem := b.limit - b.buf.Len()
	if rem <= 0 {
		b.truncated = true
		return n, nil
	}
	if len(p) > rem {
		b.buf.Write(p[:rem])
		b.truncated = true
		return n, nil
	}
	b.buf.Write(p)
	return n, nil
}

func (b *boundedBuffer) bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

// benchSandboxShellTool exposes execute_shell bound to one task's isolated
// network-disabled container and session reference store.
type benchSandboxShellTool struct {
	runner    benchShellRunner
	backend   agentcontext.ReferenceBackend
	sessionID string
	workspace string
}

type benchShellArgs struct {
	Command        string `json:"command"`
	TimeoutSeconds *int   `json:"timeout_seconds"`
}

func newBenchSandboxShellTool(runner benchShellRunner, backend agentcontext.ReferenceBackend, sessionID, workspaceRoot string) abi.Tool {
	return &benchSandboxShellTool{
		runner:    runner,
		backend:   backend,
		sessionID: sessionID,
		workspace: workspaceRoot,
	}
}

func (*benchSandboxShellTool) Name() string { return "execute_shell" }

func (*benchSandboxShellTool) Description() string {
	return "Run a shell command inside this task's network-disabled container (e.g. pytest, node --test, python). Output is tail-truncated to the last 100 lines / ~3.4 KiB inline; full output is retained as a same-session reference readable via context_read."
}

func (*benchSandboxShellTool) ParametersSchema() json.RawMessage {
	return json.RawMessage(fmt.Sprintf(
		`{"type":"object","properties":{"command":{"type":"string","minLength":1,"maxLength":%d},"timeout_seconds":{"type":"integer","minimum":1,"maximum":%d}},"required":["command"],"additionalProperties":false}`,
		benchShellMaxCommandBytes, benchShellMaxTimeoutSec,
	))
}

func (t *benchSandboxShellTool) Scheduling(wire.ToolCall) abi.Scheduling {
	return abi.Scheduling{
		ExecutionMode: abi.SerialGlobal,
		Resources:     []abi.ResourceClaim{{Resource: "native-filesystem:" + t.workspace, Access: abi.AccessWrite}},
	}
}

func (t *benchSandboxShellTool) DescribeEffect(wire.ToolCall) abi.Effect {
	return abi.Effect{
		Kind:        abi.EffectWrite,
		Description: "Run command inside network-disabled task container",
		Resources:   []abi.ResourceClaim{{Resource: t.workspace, Access: abi.AccessWrite}},
	}
}

func (*benchSandboxShellTool) IsReadOnly(wire.ToolCall) bool { return false }

func (t *benchSandboxShellTool) Execute(ctx context.Context, execution abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	if t.runner == nil || t.backend == nil || t.sessionID == "" {
		return wire.ToolResult{}, errors.New("sandbox shell capability is unavailable")
	}
	if execution.SessionID != t.sessionID {
		return wire.ToolResult{}, errors.New("sandbox shell session mismatch")
	}
	args, err := strictjson.DecodeObject[benchShellArgs](call.Arguments, strictjson.DecodeOptions{
		MaxBytes:   16 << 10,
		Allowed:    map[string]bool{"command": true, "timeout_seconds": true},
		Required:   []string{"command"},
		RejectNull: true,
	})
	if err != nil || strings.TrimSpace(args.Command) == "" || len(args.Command) > benchShellMaxCommandBytes ||
		!utf8.ValidString(args.Command) || strings.ContainsRune(args.Command, 0) {
		return wire.ToolResult{
			CallID:  call.ID,
			IsError: true,
			Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "Invalid execute_shell arguments: command must be non-empty UTF-8 text."}},
		}, nil
	}
	timeout := benchShellDefaultTimeoutSec * time.Second
	if args.TimeoutSeconds != nil {
		if *args.TimeoutSeconds < 1 || *args.TimeoutSeconds > benchShellMaxTimeoutSec {
			return wire.ToolResult{
				CallID:  call.ID,
				IsError: true,
				Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: fmt.Sprintf("timeout_seconds must be between 1 and %d.", benchShellMaxTimeoutSec)}},
			}, nil
		}
		timeout = time.Duration(*args.TimeoutSeconds) * time.Second
	}

	res, err := t.runner.Exec(ctx, args.Command, timeout)
	if err != nil {
		return wire.ToolResult{}, err
	}

	safeOutput := strings.ToValidUTF8(res.Output, "")
	var blocks []wire.ContentBlock
	var refURI string
	if len(safeOutput) > 0 {
		ref, storeErr := t.backend.StoreText(ctx, safeOutput)
		if storeErr != nil {
			return wire.ToolResult{}, storeErr
		}
		refURI = ref.URI
		blocks = append(blocks, wire.ContentBlock{Kind: wire.ContentReference, Reference: &ref})
	}

	tail, keptLines, totalLines, tailTruncated := tailTruncateOutput(safeOutput, benchShellInlineMaxLines, benchShellInlineMaxBytes)
	var header strings.Builder
	fmt.Fprintf(&header, "[exit_code=%d duration_ms=%d", res.ExitCode, res.DurationMS)
	if res.TimedOut {
		header.WriteString(" timed_out=true")
	}
	if res.CaptureTruncate {
		header.WriteString(" capture_capped=1MiB")
	}
	if tailTruncated {
		fmt.Fprintf(&header, " tail=%d/%d_lines", keptLines, totalLines)
		if refURI != "" {
			fmt.Fprintf(&header, " full_ref=%s", refURI)
		}
	}
	header.WriteString("]")
	if tail != "" {
		header.WriteByte('\n')
		header.WriteString(tail)
	}
	blocks = append(blocks, wire.ContentBlock{Kind: wire.ContentText, Text: header.String()})
	return wire.ToolResult{CallID: call.ID, Content: blocks}, nil
}

// tailTruncateOutput keeps the final lines (up to maxLines and maxBytes) so
// test summaries and error tracebacks at the end of shell output stay visible.
func tailTruncateOutput(s string, maxLines, maxBytes int) (tail string, keptLines, totalLines int, truncated bool) {
	if s == "" {
		return "", 0, 0, false
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	totalLines = len(lines)
	if totalLines <= maxLines && len(s) <= maxBytes {
		return s, totalLines, totalLines, false
	}

	truncated = true
	start := max(0, totalLines-maxLines)
	// Walk backward from the end accumulating lines within maxBytes.
	usedBytes := 0
	chosenStart := totalLines
	for i := totalLines - 1; i >= start; i-- {
		lineBytes := len(lines[i]) + 1
		if usedBytes+lineBytes > maxBytes {
			break
		}
		usedBytes += lineBytes
		chosenStart = i
	}
	if chosenStart == totalLines {
		// Even the single final line exceeds maxBytes: keep its UTF-8 tail.
		last := lines[totalLines-1]
		cut := max(0, len(last)-maxBytes)
		for cut < len(last) && !utf8.RuneStart(last[cut]) {
			cut++
		}
		return last[cut:], 1, totalLines, true
	}
	joined := strings.Join(lines[chosenStart:], "\n")
	if strings.HasSuffix(s, "\n") {
		joined += "\n"
	}
	return joined, totalLines - chosenStart, totalLines, true
}
