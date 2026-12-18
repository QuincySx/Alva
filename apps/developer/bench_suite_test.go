package developer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestRunBenchSuiteBuiltInT06EndToEndWhiteBox(t *testing.T) {
	specs, err := LoadBenchTasks([]string{"T06"}, "")
	if err != nil {
		t.Fatal(err)
	}
	// Fake model completes T06 in 2 turns: read inputs + write out/release.json, then final text.
	releaseBytes, _ := json.Marshal(expectedReleaseReport)
	writeArgs, _ := json.Marshal(map[string]any{"path": "out/release.json", "content": string(releaseBytes)})

	var seenSessionID string
	report, err := RunBenchSuite(context.Background(), BenchSuiteConfig{
		Tasks:           specs,
		Model:           "stub-model",
		Protocol:        "openai_chat",
		Repeats:         1,
		MaxCallsPerTask: 8,
		PerCallTimeout:  10 * time.Second,
		TaskTimeout:     30 * time.Second,
		ContextWindow:   200_000,
		Execute:         true,
	}, func(sessionID string) (abi.LanguageModel, error) {
		seenSessionID = sessionID
		return &stubBenchModel{
			turns: []func(abi.ModelRequest, func(wire.StreamChunk) error) error{
				func(_ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
					_ = emit(wire.StreamChunk{Kind: wire.ChunkReasoning, Text: "inspect config and write report"})
					_ = emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{
						ID:        "tc_read",
						Name:      "read_file",
						Arguments: json.RawMessage(`{"path":"config/current.json"}`),
					}})
					_ = emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{
						ID:        "tc_write",
						Name:      "write_file",
						Arguments: writeArgs,
					}})
					_ = emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{
						InputTokens:       2000,
						CachedInputTokens: uint64Ptr(0),
						OutputTokens:      200,
						TotalTokens:       2200,
					}})
					_ = emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "tool_calls"})
					return nil
				},
				func(_ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
					_ = emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "Release report written to out/release.json."})
					_ = emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{
						InputTokens:       2800,
						CachedInputTokens: uint64Ptr(2550),
						OutputTokens:      30,
						TotalTokens:       2830,
					}})
					_ = emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "stop"})
					return nil
				},
			},
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seenSessionID == "" {
		t.Fatal("expected non-empty per-task session ID")
	}
	if report.Summary.TotalTasks != 1 || report.Summary.Passed != 1 {
		t.Fatalf("expected 1 passed task, got %+v (task=%+v)", report.Summary, report.Tasks[0])
	}
	task := report.Tasks[0]
	if task.Status != "passed" || task.GraderStatus != "passed" || task.ChecksPassed != len(releaseChecks()) {
		t.Fatalf("unexpected T06 task result: status=%s grader=%s checks=%d/%d (%+v)", task.Status, task.GraderStatus, task.ChecksPassed, task.ChecksTotal, task.Checks)
	}
	if len(task.Requests) != 2 {
		t.Fatalf("expected 2 recorded requests, got %d", len(task.Requests))
	}
	if len(task.Requests[0].ToolCalls) != 2 {
		t.Fatalf("expected 2 tool calls on request 1, got %d", len(task.Requests[0].ToolCalls))
	}
	if task.Requests[0].ToolCalls[1].ResultingSHA256 == "" {
		t.Fatalf("expected write_file receipt sha256 in white-box tool trace: %+v", task.Requests[0].ToolCalls[1])
	}
	if len(task.FileChanges) != 1 || task.FileChanges[0].Path != "out/release.json" || task.FileChanges[0].Status != "added" {
		t.Fatalf("expected out/release.json added in FileChanges, got %+v", task.FileChanges)
	}
	if task.Scorecard.Score <= 0 || task.Scorecard.Window != 200_000 {
		t.Fatalf("expected valid scorecard, got %+v", task.Scorecard)
	}

	// Verify atomic SaveBenchReport + LoadBenchReport roundtrip.
	outPath := filepath.Join(t.TempDir(), "bench.json")
	if err := SaveBenchReport(outPath, report); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadBenchReport(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Tasks[0].TaskID != "T06" || loaded.Summary.Passed != 1 {
		t.Fatalf("roundtrip mismatch: %+v", loaded.Summary)
	}
}

func TestCancelAsyncGraderStagesPrivateFixture(t *testing.T) {
	workspace, fixtures, bin := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(path, data string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(workspace, "run.py"), "submission", 0644)
	write(filepath.Join(workspace, "test.py"), "agent file", 0644)
	write(filepath.Join(fixtures, "test.py"), "grader helper", 0644)
	write(filepath.Join(bin, "docker"), `#!/bin/sh
for arg do
  case "$arg" in
    *:/app:ro)
      dir=${arg%:/app:ro}
      test "$(cat "$dir/run.py")" = submission && test "$(cat "$dir/test.py")" = 'grader helper'
      exit $?
      ;;
  esac
done
exit 2
`, 0755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	spec := BenchTaskSpec{ID: "cancel-async-tasks", FixtureDir: fixtures, GraderKind: "docker-pytest", GraderPath: filepath.Join(fixtures, "test_outputs.py")}
	cfg := BenchSuiteConfig{GraderDocker: true, GraderTimeout: 5 * time.Second}
	var result BenchTaskResult
	gradeBenchTask(t.Context(), cfg, spec, workspace, &result)
	body, err := os.ReadFile(filepath.Join(workspace, "test.py"))
	if result.GraderStatus != "passed" || err != nil || string(body) != "agent file" {
		t.Fatalf("grader=%s error=%s workspace=%q read=%v", result.GraderStatus, result.Error, body, err)
	}
	if err := os.Remove(filepath.Join(fixtures, "test.py")); err != nil {
		t.Fatal(err)
	}
	result = BenchTaskResult{}
	gradeBenchTask(t.Context(), cfg, spec, workspace, &result)
	if result.GraderStatus != "error" || !strings.Contains(result.Error, "test.py") {
		t.Fatalf("missing fixture reported as %+v", result)
	}
}

func TestQueueGraderIncludesFailuresFromFooter(t *testing.T) {
	log := "PASS enqueue\n1/3 checks passed\nFAIL\n- recovery: AssertionError: stale state\n    PASS nested output\n- retry: ValueError: attempt\n"
	checks, passed, total := parseGraderLogChecks(log)
	if passed != 1 || total != 3 || len(checks) != 3 || checks[1].Name != "recovery" || checks[1].Finding != "AssertionError: stale state" || checks[1].Status != "failed" || checks[2].Name != "retry" {
		t.Fatalf("score=%d/%d checks=%+v", passed, total, checks)
	}
	for _, tc := range []struct {
		log                  string
		passed, total, named int
	}{
		{"0/10 checks passed\nFAIL\n", 0, 10, 0},
		{"PASS enqueue\n1/1 checks passed\nPASS: queue contract satisfied\n", 1, 1, 1},
		{"Score: 2/5\n", 2, 5, 0},
	} {
		checks, passed, total := parseGraderLogChecks(tc.log)
		if passed != tc.passed || total != tc.total || len(checks) != tc.named {
			t.Errorf("%q: score=%d/%d checks=%+v", tc.log, passed, total, checks)
		}
	}
}

func TestLoadBenchTasksAndImportPiBenchDir(t *testing.T) {
	// Create synthetic pi_bench fixture + run directory.
	tmp := t.TempDir()
	fixTask := filepath.Join(tmp, "fixtures", "tasks", "durable-job-queue")
	if err := os.MkdirAll(filepath.Join(fixTask, "repo"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixTask, "prompt.md"), []byte("Build durable job queue"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixTask, "checker.py"), []byte("print('[PASS] basic')"), 0644); err != nil {
		t.Fatal(err)
	}

	specs, err := LoadBenchTasks([]string{"T06", "durable-job-queue"}, filepath.Join(tmp, "fixtures"))
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 2 || specs[1].GraderKind != "docker-python" {
		t.Fatalf("unexpected loaded specs: %+v", specs)
	}

	runDir := filepath.Join(tmp, "run", "durable-job-queue", "1", "alva")
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(tmp, "run", "manifest.json"), []byte(`{"suite":"coding-medium","model":"deepseek-v4.1-flash"}`), 0644)
	_ = os.WriteFile(filepath.Join(runDir, "grader.log"), []byte("[PASS] enqueue\n[PASS] retry\nScore: 2/2\n"), 0644)
	_ = os.WriteFile(filepath.Join(runDir, "result.json"), []byte(`{
		"task": "durable-job-queue",
		"trial": 1,
		"arm": "alva",
		"status": "pass",
		"seconds": 12.5,
		"calls": [
			{"status": 200, "tool_count": 7, "usage": {"prompt_tokens": 2500, "completion_tokens": 100, "total_tokens": 2600, "prompt_tokens_details": {"cached_tokens": 0}}},
			{"status": 200, "tool_count": 7, "usage": {"prompt_tokens": 4000, "completion_tokens": 150, "total_tokens": 4150, "prompt_tokens_details": {"cached_tokens": 3600}}}
		]
	}`), 0644)

	imported, err := ImportPiBenchDir(filepath.Join(tmp, "run"), filepath.Join(tmp, "fixtures"), 200_000)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Summary.TotalTasks != 1 || imported.Summary.Passed != 1 {
		t.Fatalf("unexpected imported summary: %+v", imported.Summary)
	}
	task := imported.Tasks[0]
	if task.ChecksPassed != 2 || task.ChecksTotal != 2 || task.Prompt != "Build durable job queue" {
		t.Fatalf("unexpected imported task checks/prompt: %+v", task)
	}
	if len(task.Requests) != 2 || task.Requests[1].CachedInputTokens != 3600 {
		t.Fatalf("unexpected imported requests: %+v", task.Requests)
	}
}
