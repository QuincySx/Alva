// INPUT: Scripted models, real SDK Agent and the isolated release task fixture.
// OUTPUT: End-to-end checks for model-chosen tool paths, workspace boundaries and request limits.
// POS: [application developer agent] Verifies actual tool receipts and artifact scoring across model rounds.
package developer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type releaseModelFunc func(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error

func (m releaseModelFunc) Stream(ctx context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	return m(ctx, request, emit)
}

func releaseTestCall(id, name string, args map[string]string) wire.ToolCall {
	data, _ := json.Marshal(args)
	return wire.ToolCall{ID: id, Name: name, Arguments: data}
}

func emitReleaseTestResponse(emit func(wire.StreamChunk) error, calls ...wire.ToolCall) error {
	for _, call := range calls {
		if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &call}); err != nil {
			return err
		}
	}
	if len(calls) == 0 {
		if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "Report saved."}); err != nil {
			return err
		}
	}
	cached := uint64(0)
	if err := emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{InputTokens: 5, OutputTokens: 3, CachedInputTokens: &cached}}); err != nil {
		return err
	}
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
}

func releaseTestReceipt(t *testing.T, request abi.ModelRequest, id string) *wire.ToolResult {
	t.Helper()
	for _, message := range request.Messages {
		for _, block := range message.Content {
			if block.ToolResult != nil && block.ToolResult.CallID == id {
				return block.ToolResult
			}
		}
	}
	t.Fatalf("model did not receive tool receipt %q", id)
	return nil
}

func releaseTestReadJSON(t *testing.T, request abi.ModelRequest, id string, dst any) {
	t.Helper()
	receipt := releaseTestReceipt(t, request, id)
	if receipt.IsError || len(receipt.Content) != 1 || json.Unmarshal([]byte(receipt.Content[0].Text), dst) != nil {
		t.Fatalf("tool %q did not return the expected JSON: %+v", id, receipt)
	}
}

func TestReleaseTaskRunsTwoModelChosenWorkflows(t *testing.T) {
	for _, method := range []string{"search_files", "list_directory"} {
		t.Run(method, func(t *testing.T) {
			paths := map[string]string{}
			calls := 0
			model := releaseModelFunc(func(_ context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				calls++
				switch calls {
				case 1:
					want := releaseInitialRequest(1024)
					if request.Config.MaxTokens == nil || *request.Config.MaxTokens != 1024 || len(request.Tools) != 5 || releaseRequestHash(request) != releaseRequestHash(want) {
						t.Fatalf("live request differs from the cold recipe: %+v", request)
					}
					config, logs := map[string]string{"path": "config"}, map[string]string{"path": "logs"}
					if method == "search_files" {
						config["query"], logs["query"] = `"active": true`, `"status":"failed"`
					}
					return emitReleaseTestResponse(emit, releaseTestCall("config-list", method, config), releaseTestCall("logs-list", method, logs))
				case 2:
					var reads []wire.ToolCall
					for _, directory := range []string{"config", "logs"} {
						id := directory + "-list"
						if method == "search_files" {
							var result workspace.SearchResult
							releaseTestReadJSON(t, request, id, &result)
							if len(result.Matches) != 1 {
								t.Fatalf("expected a single match for %s: %+v", directory, result)
							}
							paths[directory] = result.Matches[0].Path
						} else {
							var result workspace.DirectoryListing
							releaseTestReadJSON(t, request, id, &result)
							for _, entry := range result.Entries {
								if strings.Contains(entry.Name, "current") {
									paths[directory] = directory + "/" + entry.Name
								}
							}
						}
						reads = append(reads, releaseTestCall(directory+"-file", "read_file", map[string]string{"path": paths[directory]}))
					}
					return emitReleaseTestResponse(emit, reads...)
				case 3:
					var reads []wire.ToolCall
					for _, directory := range []string{"config", "logs"} {
						receipt := releaseTestReceipt(t, request, directory+"-file")
						if receipt.IsError || len(receipt.Content) != 1 || receipt.Content[0].Reference == nil {
							t.Fatalf("expected a real session reference: %+v", receipt)
						}
						reads = append(reads, releaseTestCall(directory+"-text", "context_read", map[string]string{"uri": receipt.Content[0].Reference.URI}))
					}
					return emitReleaseTestResponse(emit, reads...)
				case 4:
					var config, logs struct{ Text string }
					releaseTestReadJSON(t, request, "config-text", &config)
					releaseTestReadJSON(t, request, "logs-text", &logs)
					var enabled struct {
						Services []struct {
							releaseService
							Enabled bool
						}
					}
					if err := json.Unmarshal([]byte(config.Text), &enabled); err != nil {
						return err
					}
					report := releaseReport{ConfigSource: paths["config"]}
					for _, service := range enabled.Services {
						if service.Enabled {
							report.Services = append(report.Services, service.releaseService)
						}
					}
					for line := range strings.SplitSeq(strings.TrimSpace(logs.Text), "\n") {
						var check struct {
							releaseBlocker
							Status string
						}
						if err := json.Unmarshal([]byte(line), &check); err != nil {
							return err
						}
						if check.Status == "failed" {
							check.Source = paths["logs"]
							report.Blockers = append(report.Blockers, check.releaseBlocker)
						}
					}
					data, err := json.Marshal(report)
					if err != nil {
						return err
					}
					return emitReleaseTestResponse(emit, releaseTestCall("report", "write_file", map[string]string{"path": releaseReportPath, "content": string(data)}))
				case 5:
					if releaseTestReceipt(t, request, "report").IsError {
						t.Fatal("native write did not succeed")
					}
					return emitReleaseTestResponse(emit)
				default:
					return errors.New("unexpected model call")
				}
			})
			var events []TrialStep
			result, err := runReleaseTask(t.Context(), model, 5, 1024, time.Second, func(step TrialStep) { events = append(events, step) }, nil)
			if err != nil || result.requests != 5 || calls != result.requests || len(events) != 24 || len(result.checks) != 5 || result.textBytes != len("Report saved.") {
				t.Fatalf("calls=%d steps=%d result=%+v err=%v", calls, len(events), result, err)
			}
			for _, check := range result.checks {
				if check.Status != "passed" {
					t.Fatalf("release report failed check %+v", check)
				}
			}
			for i := 0; i < len(events); i += 2 {
				start, end := events[i], events[i+1]
				if start.Status != "running" || end.Status != "passed" || start.Kind != end.Kind || end.DurationMS == nil {
					t.Fatalf("unsettled steps: %+v %+v", start, end)
				}
				if end.Kind == "model_request" && (end.Usage == nil || end.Usage.InputTokens != 5 || end.Usage.CachedInputTokens == nil || *end.Usage.CachedInputTokens != 0) {
					t.Fatalf("unexpected usage: %+v", end)
				}
			}
			if events[1].ToolNames[method] != 2 || events[3].ToolNames[method] != 1 {
				t.Fatalf("real selected tools and actual results do not match: %+v", events[:4])
			}
		})
	}
}

func TestReleaseTaskRejectsOutOfScopeToolsAndWrites(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("PRIVATE-SENTINEL"), 0600); err != nil {
		t.Fatal(err)
	}
	var attempts int
	model := releaseModelFunc(func(_ context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		attempts++
		if attempts == 1 {
			return emitReleaseTestResponse(emit,
				releaseTestCall("read", "read_file", map[string]string{"path": outside}),
				releaseTestCall("input", "write_file", map[string]string{"path": releaseConfigSource, "content": "tampered"}),
				releaseTestCall("escape", "write_file", map[string]string{"path": "../outside.txt", "content": "tampered"}),
				releaseTestCall("unknown", "PRIVATE-TOOL-NAME", nil))
		}
		for _, id := range []string{"read", "input", "escape", "unknown"} {
			if !releaseTestReceipt(t, request, id).IsError {
				t.Fatalf("out-of-scope call %q succeeded", id)
			}
		}
		return emitReleaseTestResponse(emit)
	})
	var events []TrialStep
	result, err := runReleaseTask(t.Context(), model, 2, 1024, time.Second, func(step TrialStep) { events = append(events, step) }, nil)
	if err != nil || result.requests != 2 || result.checks[releaseInputsCheck].Status != "passed" || result.checks[releaseReportCheck].Status != "failed" {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	data, err := json.Marshal(events)
	if err != nil || bytes.Contains(data, []byte("PRIVATE-")) || bytes.Contains(data, []byte(outside)) || !bytes.Contains(data, []byte(`"unknown":1`)) {
		t.Fatalf("unsafe or missing trace details %s, err=%v", data, err)
	}
	got, err := os.ReadFile(outside)
	if err != nil || string(got) != "PRIVATE-SENTINEL" {
		t.Fatalf("outside file changed: %q, %v", got, err)
	}
}

func TestReleaseTaskModelBudgetTimeoutAndCancellation(t *testing.T) {
	t.Run("hard call limit", func(t *testing.T) {
		calls := 0
		model := releaseModelFunc(func(_ context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
			calls++
			return emitReleaseTestResponse(emit, releaseTestCall("list", "list_directory", map[string]string{"path": "."}))
		})
		result, err := runReleaseTask(t.Context(), model, 1, 1024, time.Second, nil, nil)
		if !errors.Is(err, errReleaseTaskBudget) || result.requests != 1 || calls != 1 || len(result.checks) != 5 {
			t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
		}
	})
	t.Run("per-request timeout", func(t *testing.T) {
		calls := 0
		model := releaseModelFunc(func(ctx context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
			calls++
			if _, ok := ctx.Deadline(); !ok {
				return errors.New("model did not receive a deadline")
			}
			if calls == 1 {
				return emitReleaseTestResponse(emit, releaseTestCall("list", "list_directory", map[string]string{"path": "."}))
			}
			<-ctx.Done()
			return ctx.Err()
		})
		var last TrialStep
		result, err := runReleaseTask(t.Context(), model, 3, 1024, 50*time.Millisecond, func(step TrialStep) { last = step }, nil)
		if !errors.Is(err, context.DeadlineExceeded) || result.requests != 2 || last.Finding != "request_timeout" || len(result.checks) != 5 {
			t.Fatalf("last=%+v result=%+v err=%v", last, result, err)
		}
	})
	t.Run("cancel joins model before cleanup", func(t *testing.T) {
		temp := t.TempDir()
		t.Setenv("TMPDIR", temp)
		t.Setenv("TMP", temp)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
		model := releaseModelFunc(func(ctx context.Context, _ abi.ModelRequest, _ func(wire.StreamChunk) error) error {
			close(entered)
			<-ctx.Done()
			close(canceled)
			<-release
			return ctx.Err()
		})
		done := make(chan error, 1)
		go func() {
			result, err := runReleaseTask(ctx, model, 3, 1024, time.Second, nil, nil)
			if !errors.Is(err, context.Canceled) || result.requests != 1 || len(result.checks) != 0 {
				done <- fmt.Errorf("result=%+v err=%v", result, err)
				return
			}
			done <- nil
		}()
		select {
		case <-entered:
		case err := <-done:
			t.Fatalf("model exited before entering: %v", err)
		}
		cancel()
		<-canceled
		listing, listErr := os.ReadDir(temp)
		close(release)
		if err := <-done; err != nil || listErr != nil || len(listing) != 1 {
			t.Fatalf("workspace was not held until model exit: %v, %v, %v", err, listErr, listing)
		}
		if listing, err := os.ReadDir(temp); err != nil || len(listing) != 0 {
			t.Fatalf("workspace was not cleaned: %v, %v", listing, err)
		}
	})
}

func TestReleaseUsageTotalsRequireCompleteReceipts(t *testing.T) {
	zero := uint64(0)
	reported := []wire.Usage{
		{InputTokens: 5, OutputTokens: 3, CachedInputTokens: &zero},
		{InputTokens: 15, OutputTokens: 10},
	}
	if sumReleaseUsage(reported, 3) != nil {
		t.Fatal("partial reporting appeared as a complete trial total")
	}
	got := sumReleaseUsage(reported, 2)
	if got == nil || got.InputTokens != 20 || got.OutputTokens != 13 || got.CachedInputTokens != nil {
		t.Fatalf("complete input/output counts or missing cache coverage lost: %+v", got)
	}
}
