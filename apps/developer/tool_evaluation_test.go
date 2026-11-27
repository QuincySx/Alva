// INPUT: Scripted complete model responses and the built-in synthetic workspace dataset.
// OUTPUT: Cold plan, concrete tool execution, paired baseline and rejected argument regressions.
// POS: [application developer tools] Exercises the same workflow as the CLI and Hub without live inference.
package developer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/llm/eval"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type workflowModel struct{ invalidPath, extraSearch bool }

func (m workflowModel) Stream(_ context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	prompt := request.Messages[1].Text()
	answer, name, args := "UNAVAILABLE", "", ""
	for _, task := range toolTasks {
		if prompt == task.prompt {
			if len(request.Tools) == 0 && len(task.steps) > 0 {
				break
			}
			answer = task.answer
			ordinal := (len(request.Messages) - 2) / 2
			if ordinal < len(task.steps) {
				step := task.steps[ordinal]
				name = step.name
				params := step.args
				if name == "context_read" {
					params = map[string]string{"uri": request.Messages[len(request.Messages)-1].Content[0].ToolResult.Content[0].Reference.URI}
				}
				if name == "write_file" && m.invalidPath {
					params = map[string]string{"path": "../report.txt", "content": "RELEASE-READY"}
				}
				raw, _ := json.Marshal(params)
				args = string(raw)
			}
			break
		}
	}
	if name != "" {
		if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{ID: "call-" + name, Name: name, Arguments: json.RawMessage(args)}}); err != nil {
			return err
		}
		if name == "search_files" && m.extraSearch {
			extra := wire.ToolCall{ID: "extra", Name: "untrusted_name", Arguments: json.RawMessage(`{}`)}
			if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &extra}); err != nil {
				return err
			}
		}
		return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "tool_calls"})
	}
	if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: answer}); err != nil {
		return err
	}
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "stop"})
}

func TestToolEvaluationRunsRealToolsAndPairedBaselines(t *testing.T) {
	target := eval.Target{ID: "fixture", Protocol: "openai_chat", Model: "fixture"}
	options := eval.Options{Repeats: 1, MaxCalls: 18, Timeout: time.Second}
	cases := toolCases(2048)
	plan, err := planDeveloperCases(EvaluateTools, target, cases, options)
	if err != nil || plan.PlannedCalls != 18 {
		t.Fatal("cold plan must reserve every follow-up", plan.PlannedCalls, err)
	}
	short := options
	short.MaxCalls--
	if _, err = planDeveloperCases(EvaluateTools, target, cases, short); err == nil {
		t.Fatal("workflow accepted a budget too small for continuations")
	}
	traces := newTraceTracker(plannedTrials(EvaluateTools, nil, []eval.Report{plan}), nil)
	report, scores, err := runDeveloperCases(t.Context(), EvaluateTools, workflowModel{}, target, cases, options, traces)
	if err != nil || report.AttemptedCalls != plan.PlannedCalls || report.Passed != 7 || report.Failed != 5 || report.Errors != 0 || len(scores) != 7 {
		t.Fatalf("unexpected workflow counts: attempted=%d, passed=%d, failed=%d, errors=%d, scores=%+v, err=%v", report.AttemptedCalls, report.Passed, report.Failed, report.Errors, scores, err)
	}
	for _, score := range scores {
		if score.Tool == "direct_answer" {
			if score.WithToolsPassed != 1 || score.WithoutToolsPassed != 1 || score.Opportunities != 0 {
				t.Fatal("direct answer was not independently graded", score)
			}
		} else if score.Opportunities != 1 || score.Selected != 1 || score.ValidArguments != 1 || score.Executed != 1 || score.WithToolsPassed != 1 || score.WithoutToolsPassed != 0 {
			t.Fatal("tool score missed actual execution or baseline", score)
		}
	}
	read := traces.trials[0]
	if read.Status != "passed" || len(read.Steps) != 12 || read.Steps[4].Kind != "tool_execution" || read.Steps[8].ExpectedTool != "context_read" || read.Steps[9].Kind != "model_followup" || read.Steps[11].Status != "passed" {
		t.Fatal("read/retrieve continuation was not recorded in order", read)
	}
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), "GLACIER-742") || strings.Contains(string(raw), "notes/plan.txt") {
		t.Fatal("report exposed raw fixture/argument content")
	}

	traces = newTraceTracker(plannedTrials(EvaluateTools, nil, []eval.Report{plan}), nil)
	report, scores, err = runDeveloperCases(t.Context(), EvaluateTools, workflowModel{invalidPath: true, extraSearch: true}, target, cases, options, traces)
	if err != nil || report.AttemptedCalls != 16 || report.Passed != 5 {
		t.Fatal("invalid and extra calls should skip follow-up", report.AttemptedCalls, report.Passed, err)
	}
	for _, score := range scores {
		if score.Tool == "write_file" && (score.Selected != 1 || score.ValidArguments != 0 || score.Executed != 0 || score.WithToolsPassed != 0) {
			t.Fatal("unexpected path reached execution", score)
		}
		if score.Tool == "search_files" && (score.Selected != 0 || score.ObservedCalls["search_files"] != 1 || score.ObservedCalls["unknown"] != 1 || len(score.ObservedCalls) != 2 || score.Executed != 0) {
			t.Fatal("extra call was executed or its untrusted name escaped the report boundary", score)
		}
	}
	search, write := traces.trials[2], traces.trials[6]
	if search.Steps[2].Finding != "multiple_tool_calls" || search.Steps[2].ToolNames["unknown"] != 1 || search.Steps[3].Status != "skipped" ||
		write.Steps[3].Finding != "invalid_tool_arguments" || write.Steps[4].Status != "skipped" || traces.trials[7].Steps[2].Finding != "effect_unverified" {
		t.Fatal("trace lost the failed stage, dependent steps or no-tool baseline", search, write)
	}
	raw, _ = json.Marshal(traces.trials)
	if strings.Contains(string(raw), "untrusted_name") || strings.Contains(string(raw), "../report.txt") || strings.Contains(string(raw), "GLACIER-742") {
		t.Fatal("trace exposed an undeclared tool name, raw arguments or fixture answer")
	}
}
