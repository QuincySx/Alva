// INPUT: Frozen developer model routes, selected repetitions and the T06 release report contract.
// OUTPUT: Cold per-trial call reservations and live Agent evidence with independent verdicts.
// POS: [application developer tools] Connects the bounded release task to the shared CLI and developer job owner.
package developer

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/QuincySx/Alva/integration/llm/eval"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const (
	releaseDatasetID = "agent-workspace"
	releaseCaseID    = "T06"
	releaseVersion   = "1"
)

func releaseCase(maxTokens uint32) eval.Case {
	return eval.Case{ID: releaseCaseID, Version: releaseVersion,
		Request: releaseInitialRequest(maxTokens), Grade: func(wire.Message) []string { return nil }}
}

// The complete matrix reserves the same limit for every trial. Early finishes
// cannot give later trials a larger allowance.
func allocateReleaseBudget(report *Report, options *eval.Options, targets int, maxTokens uint32) error {
	if report.Kind != EvaluateAgent {
		return nil
	}
	if options.Repeats < 1 || options.Repeats > 20 || options.MaxCalls < 1 || options.MaxCalls > 256 {
		return errors.New("agent evaluation requires 1..20 repeats and a 1..256 total call budget")
	}
	perTrial := options.MaxCalls / (targets * options.Repeats)
	if perTrial == 0 {
		return errors.New("agent call budget must reserve at least one request per selected route and trial")
	}
	options.MaxCalls = perTrial
	report.MaxCallsPerTrial, report.MaxTokensPerCall = perTrial, maxTokens
	return nil
}

func planReleaseCases(target eval.Target, cases []eval.Case, options eval.Options) (eval.Report, error) {
	options.MaxCalls *= options.Repeats
	report, err := eval.Plan(target, cases, options)
	if err == nil {
		report.Scope = "agent_task"
		report.PlannedCalls = options.MaxCalls
	}
	return report, err
}

func runReleaseCases(ctx context.Context, model abi.LanguageModel, target eval.Target, cases []eval.Case, options eval.Options, traces *traceTracker) (eval.Report, error) {
	report, err := planReleaseCases(target, cases, options)
	if err != nil {
		return report, err
	}
	var audit *releaseAuditRun
	if traces != nil {
		audit = traces.audit
	}
	for i := range report.Results {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		result := &report.Results[i]
		audit.begin(ctx, target.ID, result.Trial)
		trace := traces.open(target.ID, result.CaseID, result.Trial)
		if trace != nil {
			trace.row.Status = "running"
			trace.update(trace.row)
		}
		start := time.Now()
		firstRequest := false
		var reportedUsage []wire.Usage
		task, runErr := runReleaseTask(ctx, model, options.MaxCalls, *cases[0].Request.Config.MaxTokens, options.Timeout, func(step TrialStep) {
			trace.observeAgentStep(step)
			if step.Kind == "model_request" && step.RequestSHA256 != "" && !firstRequest {
				result.RequestSHA256 = step.RequestSHA256
				firstRequest = true
			}
			if step.Kind == "model_request" && step.Status != "running" {
				if step.Usage != nil {
					reportedUsage = append(reportedUsage, *step.Usage)
				}
				for _, count := range step.ToolNames {
					result.ToolCalls += count
				}
			}
		}, audit)
		report.AttemptedCalls += task.requests
		result.DurationMS = time.Since(start).Milliseconds()
		result.TextBytes = task.textBytes
		result.Usage = sumReleaseUsage(reportedUsage, task.requests)
		result.Status, result.Findings = releaseVerdict(task.checks, runErr)
		switch result.Status {
		case "passed":
			report.Passed++
		case "failed":
			report.Failed++
		case "error":
			report.Errors++
		}
		if trace != nil {
			trace.row.Status = result.Status
			if runErr != nil {
				trace.row.Finding = firstFinding(*result)
			}
			if errors.Is(runErr, errReleaseTaskBudget) {
				trace.row.Status = "budget_exhausted"
			}
			if len(task.checks) == 0 {
				for i := range trace.row.Checks {
					trace.row.Checks[i].Status = "skipped"
				}
			} else {
				trace.row.Checks = task.checks
			}
			trace.update(trace.row)
		}
	}
	return report, ctx.Err()
}

// A trial total requires every model request to report usage. Individual
// receipts remain visible when a provider reports only some requests.
func sumReleaseUsage(reported []wire.Usage, requests int) *wire.Usage {
	if len(reported) == 0 || len(reported) != requests {
		return nil
	}
	total := wire.CloneUsage(reported[0])
	for _, usage := range reported[1:] {
		if usage.InputTokens > math.MaxUint64-total.InputTokens || usage.OutputTokens > math.MaxUint64-total.OutputTokens ||
			usage.ReasoningTokens > math.MaxUint64-total.ReasoningTokens {
			return nil // Individual receipts remain available.
		}
		total.InputTokens += usage.InputTokens
		total.OutputTokens += usage.OutputTokens
		total.ReasoningTokens += usage.ReasoningTokens
		if usage.TotalTokens == 0 || usage.TotalTokens > math.MaxUint64-total.TotalTokens || total.TotalTokens == 0 {
			total.TotalTokens = 0
		} else {
			total.TotalTokens += usage.TotalTokens
		}
		for _, cache := range []struct{ total, part **uint64 }{
			{&total.CachedInputTokens, &usage.CachedInputTokens}, {&total.CacheWriteInputTokens, &usage.CacheWriteInputTokens},
		} {
			if *cache.total == nil || *cache.part == nil || **cache.part > math.MaxUint64-**cache.total {
				*cache.total = nil
			} else {
				**cache.total += **cache.part
			}
		}
	}
	return &total
}

func releaseVerdict(checks []TrialStep, err error) (string, []string) {
	var findings []string
	status := "passed"
	if err != nil {
		status = "error"
		finding := "agent_execution_failed"
		switch {
		case errors.Is(err, errReleaseTaskBudget):
			finding = "agent_budget_exhausted"
		case errors.Is(err, context.DeadlineExceeded):
			finding = "request_timeout"
		case errors.Is(err, context.Canceled):
			finding = "request_canceled"
		case errors.Is(err, errReleaseTaskWorkspace):
			finding = "agent_workspace_failed"
		}
		findings = append(findings, finding)
	}
	for _, check := range checks {
		switch check.Status {
		case "error":
			status = "error"
		case "failed", "skipped":
			if status == "passed" {
				status = "failed"
			}
		}
		if check.Finding != "" {
			findings = append(findings, check.Finding)
		}
	}
	if status == "passed" && len(checks) != len(releaseChecks()) {
		return "error", []string{"agent_checks_incomplete"}
	}
	return status, findings
}
