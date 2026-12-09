package developer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type stubShellRunner struct {
	lastCmd     string
	lastTimeout time.Duration
	res         benchShellExecResult
	err         error
}

func (s *stubShellRunner) Exec(_ context.Context, command string, timeout time.Duration) (benchShellExecResult, error) {
	s.lastCmd = command
	s.lastTimeout = timeout
	return s.res, s.err
}

func (*stubShellRunner) Close() error { return nil }

func TestTailTruncateOutputKeepsBottomTracebacksWithinBudget(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, "line %03d: verbose log output\n", i)
	}
	b.WriteString("FAILED tests/test_queue.py::test_retry - AssertionError\n")

	tail, kept, total, truncated := tailTruncateOutput(b.String(), 100, 1200)
	if !truncated || total != 301 || kept == 0 || len(tail) > 1200 {
		t.Fatalf("unexpected tail truncation: truncated=%v kept=%d total=%d len=%d", truncated, kept, total, len(tail))
	}
	if !strings.Contains(tail, "FAILED tests/test_queue.py::test_retry") {
		t.Fatalf("tail dropped bottom failure line: %q", tail)
	}
	if strings.Contains(tail, "line 001:") {
		t.Fatalf("tail unexpectedly kept top line")
	}
}

func TestBenchSandboxShellToolStoresFullRefAndKeepsInlineTailUnder4KiB(t *testing.T) {
	refs, err := agentcontext.NewMemoryReferences("bench-sbx", 4<<20)
	if err != nil {
		t.Fatal(err)
	}
	longOut := strings.Repeat("ok step\n", 1000) + "FINAL_ASSERTION_SUMMARY\n"
	runner := &stubShellRunner{
		res: benchShellExecResult{
			ExitCode:   1,
			Output:     longOut,
			DurationMS: 320,
		},
	}
	tool := newBenchSandboxShellTool(runner, refs, "bench-sbx", "/tmp/work")
	res, err := tool.Execute(context.Background(), abi.ToolExecutionContext{
		SessionID: "bench-sbx",
		RunID:     "r1",
		CallID:    "c1",
		Workspace: "/tmp/work",
	}, wire.ToolCall{
		ID:        "c1",
		Name:      "execute_shell",
		Arguments: json.RawMessage(`{"command":"pytest -q","timeout_seconds":45}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("nonzero test exit must remain normal tool result, not IsError: %+v", res)
	}
	if runner.lastCmd != "pytest -q" || runner.lastTimeout != 45*time.Second {
		t.Fatalf("unexpected runner invocation: cmd=%q timeout=%v", runner.lastCmd, runner.lastTimeout)
	}
	if len(res.Content) != 2 || res.Content[0].Kind != wire.ContentReference || res.Content[1].Kind != wire.ContentText {
		t.Fatalf("expected [ContentReference, ContentText], got %+v", res.Content)
	}
	inline := res.Content[1].Text
	if len(inline) >= 4096 {
		t.Fatalf("inline shell output %d bytes exceeds 4 KiB harness inline limit", len(inline))
	}
	if !strings.Contains(inline, "exit_code=1") || !strings.Contains(inline, "FINAL_ASSERTION_SUMMARY") || !strings.Contains(inline, "tail=") {
		t.Fatalf("unexpected inline header/tail: %q", inline)
	}
	// Verify full output was retained in ReferenceBackend.
	page, err := refs.ReadText(context.Background(), res.Content[0].Reference.URI, 0, 128)
	if err != nil || !strings.HasPrefix(page.Text, "ok step\n") {
		t.Fatalf("full shell output missing from reference store: %+v %v", page, err)
	}
}
