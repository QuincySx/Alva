// INPUT: Bounded developer plans and redacted single-response or workflow receipts.
// OUTPUT: Per-target case and trial timelines with expected steps, outcomes, timing and known tool names.
// POS: [application developer tools] Shares step evidence between the CLI and desktop without retaining model payloads.
package developer

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/integration/llm/eval"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// TrialTrace identifies one execution (or planned execution) of a case.
type TrialTrace struct {
	TargetID string           `json:"target_id"`
	CaseID   string           `json:"case_id"`
	Trial    int              `json:"trial"`
	Status   string           `json:"status"`
	Finding  string           `json:"finding,omitempty"`
	Steps    []TrialStep      `json:"steps"`
	Checks   []TrialStep      `json:"checks,omitempty"`
	Audit    *AgentAuditTrial `json:"audit,omitempty"`
}

// TrialStep is an ordered check. ToolNames includes catalog names and the
// "unknown" bucket. It never includes arguments, receipts or model output.
type TrialStep struct {
	Kind          string         `json:"kind"`
	Status        string         `json:"status"`
	ExpectedTool  string         `json:"expected_tool,omitempty"`
	Finding       string         `json:"finding,omitempty"`
	DurationMS    *int64         `json:"duration_ms,omitempty"`
	ToolNames     map[string]int `json:"tool_names,omitempty"`
	Usage         *wire.Usage    `json:"usage,omitempty"`
	RequestSHA256 string         `json:"request_sha256,omitempty"`
	RequestIndex  int            `json:"request_index,omitempty"`
}

func pendingStep(kind, tool string) TrialStep {
	return TrialStep{Kind: kind, Status: "pending", ExpectedTool: tool}
}

func plannedTrials(mode Mode, dataset *Dataset, reports []eval.Report) []TrialTrace {
	jsonTasks := map[string]bool{}
	if mode == Evaluate {
		if dataset == nil {
			value := DefaultDataset()
			dataset = &value
		}
		for _, task := range dataset.Tasks {
			jsonTasks[task.ID] = len(task.ExpectedJSON) > 0
		}
	}
	var trials []TrialTrace
	for _, report := range reports {
		for _, result := range report.Results {
			trial := TrialTrace{TargetID: report.Target.ID, CaseID: result.CaseID, Trial: result.Trial, Status: "pending"}
			if mode == EvaluateAgent {
				trial.Steps = []TrialStep{}
				trial.Checks = releaseChecks()
			} else {
				trial.Steps = plannedTrialSteps(mode, result.CaseID, jsonTasks[result.CaseID])
			}
			trials = append(trials, trial)
		}
	}
	return trials
}

func plannedTrialSteps(mode Mode, caseID string, jsonTask bool) []TrialStep {
	scenario, variant, _ := strings.Cut(caseID, "/")
	request := pendingStep("model_request", "")
	noTool := pendingStep("no_tool", "")
	answer := pendingStep("answer", "")
	switch mode {
	case Test:
		switch scenario {
		case "no-tool":
			return []TrialStep{request, noTool, answer}
		case "other-tool":
			variant = "get_weather"
			return []TrialStep{request, pendingStep("tool_selection", variant), pendingStep("tool_arguments", variant)}
		default:
			return []TrialStep{request, pendingStep("tool_selection", variant), pendingStep("tool_arguments", variant), pendingStep(scenario, "")}
		}
	case EvaluateTools:
		for _, task := range toolTasks {
			if task.id != scenario {
				continue
			}
			if variant != "with-tools" || len(task.steps) == 0 {
				if task.writePath != "" {
					answer = pendingStep("file_effect", "")
				}
				return []TrialStep{request, noTool, answer}
			}
			steps := []TrialStep{pendingStep("workspace_setup", "")}
			for i, step := range task.steps {
				if i > 0 {
					request = pendingStep("model_followup", "")
				}
				steps = append(steps, request, pendingStep("tool_selection", step.name), pendingStep("tool_arguments", step.name), pendingStep("tool_execution", step.name))
				if task.writePath != "" {
					steps = append(steps, pendingStep("file_effect", ""))
				}
			}
			return append(steps, pendingStep("model_followup", ""), noTool, answer)
		}
	case Evaluate:
		if jsonTask {
			answer = pendingStep("json_answer", "")
		}
	}
	return []TrialStep{request, noTool, answer}
}

type traceKey struct {
	target, caseID string
	trial          int
}

type traceTracker struct {
	trials  []TrialTrace
	indices map[traceKey]int
	notify  func(int, TrialTrace)
	audit   *releaseAuditRun
}

func newTraceTracker(trials []TrialTrace, notify func(int, TrialTrace)) *traceTracker {
	result := &traceTracker{trials: slices.Clone(trials), indices: make(map[traceKey]int, len(trials)), notify: notify}
	for i, trial := range trials {
		result.indices[traceKey{trial.TargetID, trial.CaseID, trial.Trial}] = i
	}
	return result
}

type trialRecorder struct {
	row    TrialTrace
	next   int
	update func(TrialTrace)
}

func (t *traceTracker) open(target, caseID string, trial int) *trialRecorder {
	if t == nil {
		return nil
	}
	index, ok := t.indices[traceKey{target, caseID, trial}]
	if !ok {
		return nil
	}
	row := t.trials[index]
	row.Steps = slices.Clone(row.Steps)
	row.Checks = slices.Clone(row.Checks)
	return &trialRecorder{row: row, update: func(row TrialTrace) {
		row.Steps = slices.Clone(row.Steps)
		row.Checks = slices.Clone(row.Checks)
		t.trials[index] = row
		if t.notify != nil {
			t.notify(index, row)
		}
	}}
}

func (r *trialRecorder) observeAgentStep(step TrialStep) {
	if r == nil {
		return
	}
	step.ToolNames = maps.Clone(step.ToolNames)
	if step.DurationMS != nil {
		duration := *step.DurationMS
		step.DurationMS = &duration
	}
	if step.Usage != nil {
		usage := wire.CloneUsage(*step.Usage)
		step.Usage = &usage
	}
	last := len(r.row.Steps) - 1
	if last >= 0 && r.row.Steps[last].Kind == step.Kind && r.row.Steps[last].Status == "running" && step.Status != "running" {
		r.row.Steps[last] = step
	} else {
		r.row.Steps = append(r.row.Steps, step)
	}
	r.update(r.row)
}

func (r *trialRecorder) begin() {
	if r == nil {
		return
	}
	r.row.Status = "running"
	r.row.Steps[r.next].Status = "running"
	r.update(r.row)
}

func (r *trialRecorder) record(status, finding string, duration *int64, toolNames map[string]int) {
	if r == nil {
		return
	}
	step := &r.row.Steps[r.next]
	step.Status, step.Finding, step.DurationMS, step.ToolNames = status, finding, duration, toolNames
	r.next++
	if status != "passed" {
		for i := r.next; i < len(r.row.Steps); i++ {
			r.row.Steps[i].Status = "skipped"
		}
		r.row.Status = status
	} else if r.next == len(r.row.Steps) {
		r.row.Status = "passed"
	}
	r.update(r.row)
}

func firstFinding(result eval.Result) string {
	if len(result.Findings) > 0 {
		return result.Findings[0]
	}
	return ""
}

func runSingleResponseCases(ctx context.Context, model abi.LanguageModel, target eval.Target, cases []eval.Case, options eval.Options, traces *traceTracker) (eval.Report, error) {
	if traces == nil {
		return eval.Run(ctx, model, target, cases, options)
	}
	items := slices.Clone(cases)
	var observed map[string]int
	for i, item := range items {
		items[i].Grade = func(message wire.Message) []string {
			observed = observeToolNames(nil, item.Request.Tools, message)
			return item.Grade(message)
		}
	}
	var active *trialRecorder
	return eval.RunObserved(ctx, model, target, items, options, func(result eval.Result) {
		if result.Status == "running" {
			active = traces.open(target.ID, result.CaseID, result.Trial)
			active.begin()
			observed = nil
			return
		}
		active.finishSingleResponse(result, observed)
	})
}

func (r *trialRecorder) finishSingleResponse(result eval.Result, observed map[string]int) {
	if r == nil {
		return
	}
	finding := firstFinding(result)
	if result.Status == "error" {
		r.record("error", finding, &result.DurationMS, nil)
		return
	}
	r.record("passed", "", &result.DurationMS, nil)
	for r.next < len(r.row.Steps) {
		step := r.row.Steps[r.next]
		var calls map[string]int
		if step.Kind == "tool_selection" || step.Kind == "no_tool" {
			calls = observed
		}
		// The contract and dataset graders stop at their first failing check.
		if result.Status == "failed" && (step.Kind == findingStep(finding) || r.next == len(r.row.Steps)-1) {
			r.record("failed", finding, nil, calls)
			return
		}
		r.record("passed", "", nil, calls)
	}
}

func findingStep(finding string) string {
	switch finding {
	case "wrong_tool_selection", "wrong_tool_name", "expected_one_question_call":
		return "tool_selection"
	case "invalid_weather_arguments", "invalid_question_arguments":
		return "tool_arguments"
	case "unnecessary_tool_call", "unexpected_tool_call":
		return "no_tool"
	case "json_answer_mismatch":
		return "json_answer"
	case "unexpected_direct_answer", "answer_mismatch":
		return "answer"
	default:
		// Mode and option assertions belong to the final question check.
		return ""
	}
}
