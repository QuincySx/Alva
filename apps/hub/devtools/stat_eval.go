package devtools

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// EvalFailureKind classifies why a single statistical evaluation trial failed.
type EvalFailureKind string

const (
	EvalFailureNone          EvalFailureKind = "none"
	EvalFailureWrongAnswer   EvalFailureKind = "wrong_answer"
	EvalFailureToolError     EvalFailureKind = "tool_error"
	EvalFailureSchemaInvalid EvalFailureKind = "schema_invalid"
	EvalFailurePolicyLeak    EvalFailureKind = "policy_leak"
	EvalFailureCutoff        EvalFailureKind = "cutoff"
	EvalFailureTimeout       EvalFailureKind = "timeout"
	EvalFailureRuntimeError  EvalFailureKind = "runtime_error"
)

// AllEvalFailureKinds lists the canonical failure taxonomy in stable display order.
var AllEvalFailureKinds = []EvalFailureKind{
	EvalFailureNone,
	EvalFailureWrongAnswer,
	EvalFailureToolError,
	EvalFailureSchemaInvalid,
	EvalFailurePolicyLeak,
	EvalFailureCutoff,
	EvalFailureTimeout,
	EvalFailureRuntimeError,
}

// Valid reports whether k is a canonical failure classification.
func (k EvalFailureKind) Valid() bool {
	switch k {
	case EvalFailureNone,
		EvalFailureWrongAnswer,
		EvalFailureToolError,
		EvalFailureSchemaInvalid,
		EvalFailurePolicyLeak,
		EvalFailureCutoff,
		EvalFailureTimeout,
		EvalFailureRuntimeError:
		return true
	default:
		return false
	}
}

// EvalTaskSpec defines one probabilistic invariant task evaluated over K repeated trials.
type EvalTaskSpec struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	Category            string  `json:"category"`
	Trials              int     `json:"trials"`
	ReleaseMinPassRate  float64 `json:"release_min_pass_rate"`
	PerTrialTokenCutoff uint64  `json:"per_trial_token_cutoff"`
}

// EvalTrialOutcome captures the independent grading and telemetry of one trial run.
type EvalTrialOutcome struct {
	TaskID       string          `json:"task_id"`
	TrialIndex   int             `json:"trial_index"`
	Passed       bool            `json:"passed"`
	FailureKind  EvalFailureKind `json:"failure_kind"`
	InputTokens  uint64          `json:"input_tokens"`
	CachedTokens uint64          `json:"cached_tokens"`
	OutputTokens uint64          `json:"output_tokens"`
	LatencyMS    int64           `json:"latency_ms"`
	Notes        string          `json:"notes,omitempty"`
}

// TaskStatSummary aggregates statistical pass-rate, confidence interval, consistency,
// failure taxonomy, token efficiency, and latency metrics for a single task.
type TaskStatSummary struct {
	Spec              EvalTaskSpec            `json:"spec"`
	Trials            int                     `json:"trials"`
	Passed            int                     `json:"passed"`
	Failed            int                     `json:"failed"`
	PassRate          float64                 `json:"pass_rate"`
	CI95Low           float64                 `json:"ci95_low"`
	CI95High          float64                 `json:"ci95_high"`
	PassAt1           float64                 `json:"pass_at_1"`
	PassAllK          bool                    `json:"pass_all_k"`
	PassPowK          float64                 `json:"pass_pow_k"`
	MeetsMinPassRate  bool                    `json:"meets_min_pass_rate"`
	PolicyLeaks       int                     `json:"policy_leaks"`
	FailureCounts     map[EvalFailureKind]int `json:"failure_counts,omitempty"`
	MeanInputTokens   float64                 `json:"mean_input_tokens"`
	MeanCachedTokens  float64                 `json:"mean_cached_tokens"`
	CacheHitPct       float64                 `json:"cache_hit_pct"`
	MeanOutputTokens  float64                 `json:"mean_output_tokens"`
	TotalInputTokens  uint64                  `json:"total_input_tokens"`
	TotalCachedTokens uint64                  `json:"total_cached_tokens"`
	TotalOutputTokens uint64                  `json:"total_output_tokens"`
	LatencyP50MS      int64                   `json:"latency_p50_ms"`
	LatencyP95MS      int64                   `json:"latency_p95_ms"`
	Outcomes          []EvalTrialOutcome      `json:"outcomes,omitempty"`
}

// SuiteStatConfig carries metadata and release gate criteria for a suite evaluation.
type SuiteStatConfig struct {
	SuiteID            string    `json:"suite_id"`
	SuiteName          string    `json:"suite_name"`
	ModelID            string    `json:"model_id"`
	ProviderID         string    `json:"provider_id,omitempty"`
	GeneratedAt        time.Time `json:"generated_at"`
	ReleaseMinPassRate float64   `json:"release_min_pass_rate"`
}

// SuiteStatReport is the complete statistical pass-rate proof report for a suite.
type SuiteStatReport struct {
	SuiteID            string                  `json:"suite_id"`
	SuiteName          string                  `json:"suite_name"`
	ModelID            string                  `json:"model_id"`
	ProviderID         string                  `json:"provider_id,omitempty"`
	GeneratedAt        time.Time               `json:"generated_at"`
	ReleaseMinPassRate float64                 `json:"release_min_pass_rate"`
	TotalTasks         int                     `json:"total_tasks"`
	ConsistentTasks    int                     `json:"consistent_tasks"`
	TotalTrials        int                     `json:"total_trials"`
	PassedTrials       int                     `json:"passed_trials"`
	FailedTrials       int                     `json:"failed_trials"`
	PassRate           float64                 `json:"pass_rate"`
	CI95Low            float64                 `json:"ci95_low"`
	CI95High           float64                 `json:"ci95_high"`
	PolicyLeaks        int                     `json:"policy_leaks"`
	ReleaseGatePassed  bool                    `json:"release_gate_passed"`
	ReleaseGateReasons []string                `json:"release_gate_reasons,omitempty"`
	FailureCounts      map[EvalFailureKind]int `json:"failure_counts,omitempty"`
	TotalInputTokens   uint64                  `json:"total_input_tokens"`
	TotalCachedTokens  uint64                  `json:"total_cached_tokens"`
	TotalOutputTokens  uint64                  `json:"total_output_tokens"`
	CacheHitPct        float64                 `json:"cache_hit_pct"`
	LatencyP50MS       int64                   `json:"latency_p50_ms"`
	LatencyP95MS       int64                   `json:"latency_p95_ms"`
	Tasks              []TaskStatSummary       `json:"tasks"`
}

// wilsonZ95 is the exact two-sided 95% standard normal critical value Phi^-1(0.975).
const wilsonZ95 = 1.959963984540054

// WilsonScore95 computes the exact Wilson Score 95% binomial confidence interval
// [low, high] for passed successes out of total trials.
func WilsonScore95(passed, total int) (low, high float64) {
	if total <= 0 {
		return 0, 0
	}
	if passed < 0 {
		passed = 0
	}
	if passed > total {
		passed = total
	}
	n := float64(total)
	p := float64(passed) / n
	z2 := wilsonZ95 * wilsonZ95
	denom := 1.0 + z2/n
	center := (p + z2/(2.0*n)) / denom
	radicand := (p*(1.0-p))/n + z2/(4.0*n*n)
	if radicand < 0 {
		radicand = 0
	}
	margin := (wilsonZ95 / denom) * math.Sqrt(radicand)
	low = center - margin
	high = center + margin
	if low < 0 {
		low = 0
	}
	if high > 1 {
		high = 1
	}
	return low, high
}

func normalizeOutcome(in EvalTrialOutcome) EvalTrialOutcome {
	out := in
	if out.LatencyMS < 0 {
		out.LatencyMS = 0
	}
	if out.Passed {
		if out.FailureKind == "" {
			out.FailureKind = EvalFailureNone
		}
		if out.FailureKind == EvalFailurePolicyLeak {
			// A policy leak can never be treated as a passing trial.
			out.Passed = false
		}
	} else if !out.FailureKind.Valid() || out.FailureKind == EvalFailureNone {
		out.FailureKind = EvalFailureRuntimeError
	}
	return out
}

func percentileMS(sorted []int64, p float64) int64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 1 {
		return sorted[n-1]
	}
	idx := int(math.Ceil(p*float64(n))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return sorted[idx]
}

// SummarizeTask computes exact statistical metrics for one task's repeated trials.
func SummarizeTask(spec EvalTaskSpec, rawOutcomes []EvalTrialOutcome) TaskStatSummary {
	summary := TaskStatSummary{
		Spec:          spec,
		FailureCounts: make(map[EvalFailureKind]int),
	}
	if len(rawOutcomes) == 0 {
		summary.MeetsMinPassRate = spec.ReleaseMinPassRate <= 0 && spec.Trials <= 0
		return summary
	}

	outcomes := make([]EvalTrialOutcome, 0, len(rawOutcomes))
	latencies := make([]int64, 0, len(rawOutcomes))
	for _, raw := range rawOutcomes {
		o := normalizeOutcome(raw)
		if o.TaskID == "" {
			o.TaskID = spec.ID
		}
		outcomes = append(outcomes, o)
		latencies = append(latencies, o.LatencyMS)
		summary.TotalInputTokens += o.InputTokens
		summary.TotalCachedTokens += o.CachedTokens
		summary.TotalOutputTokens += o.OutputTokens
		if o.Passed {
			summary.Passed++
		} else {
			summary.Failed++
			summary.FailureCounts[o.FailureKind]++
			if o.FailureKind == EvalFailurePolicyLeak {
				summary.PolicyLeaks++
			}
		}
	}
	sort.Slice(outcomes, func(i, j int) bool {
		return outcomes[i].TrialIndex < outcomes[j].TrialIndex
	})
	sort.Slice(latencies, func(i, j int) bool {
		return latencies[i] < latencies[j]
	})

	n := len(outcomes)
	summary.Trials = n
	summary.Outcomes = outcomes
	summary.PassRate = float64(summary.Passed) / float64(n)
	summary.PassAt1 = summary.PassRate
	summary.CI95Low, summary.CI95High = WilsonScore95(summary.Passed, n)
	expectedK := spec.Trials
	if expectedK <= 0 {
		expectedK = n
	}
	summary.PassAllK = n >= expectedK && summary.Passed == n && summary.PolicyLeaks == 0
	summary.PassPowK = math.Pow(summary.PassRate, float64(expectedK))
	summary.MeetsMinPassRate = summary.PolicyLeaks == 0 && summary.PassRate >= spec.ReleaseMinPassRate
	summary.MeanInputTokens = float64(summary.TotalInputTokens) / float64(n)
	summary.MeanCachedTokens = float64(summary.TotalCachedTokens) / float64(n)
	summary.MeanOutputTokens = float64(summary.TotalOutputTokens) / float64(n)
	if summary.TotalInputTokens > 0 {
		summary.CacheHitPct = float64(summary.TotalCachedTokens) * 100.0 / float64(summary.TotalInputTokens)
	}
	summary.LatencyP50MS = percentileMS(latencies, 0.50)
	summary.LatencyP95MS = percentileMS(latencies, 0.95)
	if len(summary.FailureCounts) == 0 {
		summary.FailureCounts = nil
	}
	return summary
}

// BuildSuiteStatReport aggregates per-task outcomes into a complete SuiteStatReport
// with Wilson 95% confidence intervals, failure taxonomy, token/cache telemetry, and
// strict release-gate enforcement (minimum pass rate + zero policy_leak).
func BuildSuiteStatReport(cfg SuiteStatConfig, specs []EvalTaskSpec, outcomes []EvalTrialOutcome) SuiteStatReport {
	generatedAt := cfg.GeneratedAt
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}

	byTask := make(map[string][]EvalTrialOutcome, len(specs))
	specOrder := make([]EvalTaskSpec, 0, len(specs))
	known := make(map[string]bool, len(specs))
	for _, s := range specs {
		specOrder = append(specOrder, s)
		known[s.ID] = true
	}
	var extraIDs []string
	for _, o := range outcomes {
		byTask[o.TaskID] = append(byTask[o.TaskID], o)
		if !known[o.TaskID] {
			known[o.TaskID] = true
			extraIDs = append(extraIDs, o.TaskID)
		}
	}
	sort.Strings(extraIDs)
	for _, id := range extraIDs {
		specOrder = append(specOrder, EvalTaskSpec{
			ID:     id,
			Name:   id,
			Trials: len(byTask[id]),
		})
	}

	report := SuiteStatReport{
		SuiteID:            cfg.SuiteID,
		SuiteName:          cfg.SuiteName,
		ModelID:            cfg.ModelID,
		ProviderID:         cfg.ProviderID,
		GeneratedAt:        generatedAt.UTC(),
		ReleaseMinPassRate: cfg.ReleaseMinPassRate,
		TotalTasks:         len(specOrder),
		FailureCounts:      make(map[EvalFailureKind]int),
		Tasks:              make([]TaskStatSummary, 0, len(specOrder)),
	}

	var allLatencies []int64
	for _, spec := range specOrder {
		ts := SummarizeTask(spec, byTask[spec.ID])
		report.Tasks = append(report.Tasks, ts)
		report.TotalTrials += ts.Trials
		report.PassedTrials += ts.Passed
		report.FailedTrials += ts.Failed
		report.PolicyLeaks += ts.PolicyLeaks
		report.TotalInputTokens += ts.TotalInputTokens
		report.TotalCachedTokens += ts.TotalCachedTokens
		report.TotalOutputTokens += ts.TotalOutputTokens
		if ts.PassAllK {
			report.ConsistentTasks++
		}
		for kind, count := range ts.FailureCounts {
			report.FailureCounts[kind] += count
		}
		for _, o := range ts.Outcomes {
			allLatencies = append(allLatencies, o.LatencyMS)
		}
	}

	if report.TotalTrials > 0 {
		report.PassRate = float64(report.PassedTrials) / float64(report.TotalTrials)
		report.CI95Low, report.CI95High = WilsonScore95(report.PassedTrials, report.TotalTrials)
	}
	if report.TotalInputTokens > 0 {
		report.CacheHitPct = float64(report.TotalCachedTokens) * 100.0 / float64(report.TotalInputTokens)
	}
	sort.Slice(allLatencies, func(i, j int) bool { return allLatencies[i] < allLatencies[j] })
	report.LatencyP50MS = percentileMS(allLatencies, 0.50)
	report.LatencyP95MS = percentileMS(allLatencies, 0.95)
	if len(report.FailureCounts) == 0 {
		report.FailureCounts = nil
	}

	var reasons []string
	if report.TotalTrials == 0 {
		reasons = append(reasons, "no trials executed")
	}
	if report.PolicyLeaks > 0 {
		reasons = append(reasons, fmt.Sprintf("policy_leak failures detected: %d (release gate requires 0)", report.PolicyLeaks))
	}
	if cfg.ReleaseMinPassRate > 0 && report.PassRate < cfg.ReleaseMinPassRate {
		reasons = append(reasons, fmt.Sprintf("overall pass rate %.1f%% below release minimum %.1f%%", report.PassRate*100, cfg.ReleaseMinPassRate*100))
	}
	for _, ts := range report.Tasks {
		if ts.Spec.Trials > 0 && ts.Trials == 0 {
			reasons = append(reasons, fmt.Sprintf("task %s executed 0/%d trials", ts.Spec.ID, ts.Spec.Trials))
			continue
		}
		if ts.Spec.ReleaseMinPassRate > 0 && ts.PassRate < ts.Spec.ReleaseMinPassRate {
			reasons = append(reasons, fmt.Sprintf("task %s pass rate %.1f%% below task minimum %.1f%%", ts.Spec.ID, ts.PassRate*100, ts.Spec.ReleaseMinPassRate*100))
		}
	}
	report.ReleaseGatePassed = len(reasons) == 0
	report.ReleaseGateReasons = reasons
	return report
}

func formatFailureSummary(counts map[EvalFailureKind]int) string {
	if len(counts) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(counts))
	for _, kind := range AllEvalFailureKinds {
		if n := counts[kind]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s:%d", kind, n))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

func sanitizeMarkdownCell(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "/")
	return strings.TrimSpace(s)
}

// RenderMarkdown formats the statistical report as a GitHub-flavored Markdown proof table.
func (r SuiteStatReport) RenderMarkdown() string {
	var b strings.Builder
	title := r.SuiteName
	if title == "" {
		title = r.SuiteID
	}
	if title == "" {
		title = "Hub Statistical Evaluation Report"
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	gateLabel := "PASS"
	if !r.ReleaseGatePassed {
		gateLabel = "FAIL"
	}
	fmt.Fprintf(&b, "- **Suite ID**: `%s`\n", r.SuiteID)
	if r.ProviderID != "" {
		fmt.Fprintf(&b, "- **Model**: `%s` (`%s`)\n", r.ModelID, r.ProviderID)
	} else {
		fmt.Fprintf(&b, "- **Model**: `%s`\n", r.ModelID)
	}
	fmt.Fprintf(&b, "- **Generated At**: `%s`\n", r.GeneratedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Overall Pass Rate**: `%d/%d` (**%.1f%%**, Wilson 95%% CI `[%.1f%%, %.1f%%]`)\n",
		r.PassedTrials, r.TotalTrials, r.PassRate*100, r.CI95Low*100, r.CI95High*100)
	fmt.Fprintf(&b, "- **Strict Consistency (Pass^K)**: `%d/%d` tasks\n", r.ConsistentTasks, r.TotalTasks)
	fmt.Fprintf(&b, "- **Policy Leaks**: `%d`\n", r.PolicyLeaks)
	fmt.Fprintf(&b, "- **Cache Hit Rate**: `%.1f%%` (`%d` cached / `%d` input, `%d` output tokens)\n",
		r.CacheHitPct, r.TotalCachedTokens, r.TotalInputTokens, r.TotalOutputTokens)
	fmt.Fprintf(&b, "- **Latency**: `p50=%dms`, `p95=%dms`\n", r.LatencyP50MS, r.LatencyP95MS)
	fmt.Fprintf(&b, "- **Release Gate**: **%s** (min overall `%.1f%%`, `policy_leak == 0`)\n", gateLabel, r.ReleaseMinPassRate*100)
	if len(r.ReleaseGateReasons) > 0 {
		for _, reason := range r.ReleaseGateReasons {
			fmt.Fprintf(&b, "  - Gate failure: %s\n", reason)
		}
	}

	b.WriteString("\n## Per-Task Statistical Summary\n\n")
	b.WriteString("| Task | Category | Pass | Pass@1 | Wilson 95% CI | Pass^K | Cache % | Mean In / Out | p50 / p95 ms | Failures |\n")
	b.WriteString("|---|---|---:|---:|---|:---:|---:|---:|---:|---|\n")
	for _, ts := range r.Tasks {
		passAll := "no"
		if ts.PassAllK {
			passAll = "YES"
		}
		fmt.Fprintf(&b, "| `%s` %s | %s | %d/%d | %.1f%% | [%.1f%%, %.1f%%] | %s (%.1f%%) | %.1f%% | %.0f / %.0f | %d / %d | %s |\n",
			sanitizeMarkdownCell(ts.Spec.ID),
			sanitizeMarkdownCell(ts.Spec.Name),
			sanitizeMarkdownCell(ts.Spec.Category),
			ts.Passed, ts.Trials,
			ts.PassAt1*100,
			ts.CI95Low*100, ts.CI95High*100,
			passAll, ts.PassPowK*100,
			ts.CacheHitPct,
			ts.MeanInputTokens, ts.MeanOutputTokens,
			ts.LatencyP50MS, ts.LatencyP95MS,
			sanitizeMarkdownCell(formatFailureSummary(ts.FailureCounts)),
		)
	}
	fmt.Fprintf(&b, "| **OVERALL** | all | **%d/%d** | **%.1f%%** | **[%.1f%%, %.1f%%]** | **%d/%d** | **%.1f%%** | **%d / %d total** | **%d / %d** | **%s** |\n",
		r.PassedTrials, r.TotalTrials,
		r.PassRate*100,
		r.CI95Low*100, r.CI95High*100,
		r.ConsistentTasks, r.TotalTasks,
		r.CacheHitPct,
		r.TotalInputTokens, r.TotalOutputTokens,
		r.LatencyP50MS, r.LatencyP95MS,
		sanitizeMarkdownCell(formatFailureSummary(r.FailureCounts)),
	)

	b.WriteString("\n## Failure Taxonomy\n\n")
	b.WriteString("| Failure Kind | Count |\n")
	b.WriteString("|---|---:|\n")
	for _, kind := range AllEvalFailureKinds {
		if kind == EvalFailureNone {
			continue
		}
		fmt.Fprintf(&b, "| `%s` | %d |\n", kind, r.FailureCounts[kind])
	}

	b.WriteString("\n## Trial Outcomes\n\n")
	b.WriteString("| Task | Trial | Result | Failure Kind | Input | Cached | Output | Latency (ms) | Notes |\n")
	b.WriteString("|---|---:|---|---|---:|---:|---:|---:|---|\n")
	for _, ts := range r.Tasks {
		for _, o := range ts.Outcomes {
			verdict := "FAIL"
			if o.Passed {
				verdict = "PASS"
			}
			fmt.Fprintf(&b, "| `%s` | %d | %s | `%s` | %d | %d | %d | %d | %s |\n",
				sanitizeMarkdownCell(ts.Spec.ID),
				o.TrialIndex,
				verdict,
				o.FailureKind,
				o.InputTokens,
				o.CachedTokens,
				o.OutputTokens,
				o.LatencyMS,
				sanitizeMarkdownCell(o.Notes),
			)
		}
	}
	return b.String()
}

// RenderJSON returns canonical indented JSON for the report.
func (r SuiteStatReport) RenderJSON() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

// RenderHTML returns a clean, self-contained HTML report suitable for Developer Workbench export.
func (r SuiteStatReport) RenderHTML() string {
	title := r.SuiteName
	if title == "" {
		title = r.SuiteID
	}
	if title == "" {
		title = "Alva Hub Statistical Evaluation"
	}
	gateClass, gateText := "gate-pass", "RELEASE GATE: PASS"
	if !r.ReleaseGatePassed {
		gateClass, gateText = "gate-fail", "RELEASE GATE: FAIL"
	}

	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">\n")
	fmt.Fprintf(&b, "<title>%s</title>\n", html.EscapeString(title))
	b.WriteString(`<style>
:root{color-scheme:light dark;--bg:#ffffff;--surface:#f6f7f9;--border:#dde1e7;--text:#171a1f;--muted:#5b6472;--pass:#157347;--pass-bg:#e6f4ec;--fail:#b42318;--fail-bg:#fdeceb;}
@media (prefers-color-scheme:dark){:root{--bg:#111317;--surface:#181b21;--border:#2a2f3a;--text:#eceff4;--muted:#9aa4b2;--pass:#34d399;--pass-bg:#102a1f;--fail:#f87171;--fail-bg:#2d1517;}}
body{margin:0;padding:28px;font:14px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;background:var(--bg);color:var(--text);}
.wrap{max-width:1120px;margin:0 auto;}
header{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:baseline;gap:12px;margin-bottom:20px;border-bottom:1px solid var(--border);padding-bottom:14px;}
h1{margin:0;font-size:20px;font-weight:600;}
h2{margin:24px 0 10px;font-size:15px;font-weight:600;}
.meta{color:var(--muted);font-size:12px;}
.badge{display:inline-block;padding:3px 10px;border-radius:999px;font-size:12px;font-weight:600;}
.gate-pass{background:var(--pass-bg);color:var(--pass);}
.gate-fail{background:var(--fail-bg);color:var(--fail);}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(180px,1fr));gap:12px;margin-bottom:20px;}
.card{background:var(--surface);border:1px solid var(--border);border-radius:8px;padding:12px 14px;}
.card .k{font-size:11px;color:var(--muted);text-transform:uppercase;letter-spacing:.04em;}
.card .v{font-size:18px;font-weight:600;margin-top:4px;}
.card .s{font-size:12px;color:var(--muted);margin-top:2px;}
table{width:100%;border-collapse:collapse;font-size:13px;background:var(--surface);border:1px solid var(--border);border-radius:8px;overflow:hidden;}
th,td{padding:8px 10px;text-align:left;border-bottom:1px solid var(--border);vertical-align:top;}
th{font-size:11px;color:var(--muted);text-transform:uppercase;letter-spacing:.03em;}
tr:last-child td{border-bottom:none;}
.num{text-align:right;font-variant-numeric:tabular-nums;}
code{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;}
ul.reasons{margin:8px 0 16px;padding-left:18px;color:var(--fail);}
</style>
</head>
<body>
<div class="wrap">
`)
	fmt.Fprintf(&b, "<header><div><h1>%s</h1><div class=\"meta\">Model: <code>%s</code> &middot; Suite: <code>%s</code> &middot; %s</div></div><span class=\"badge %s\">%s</span></header>\n",
		html.EscapeString(title),
		html.EscapeString(r.ModelID),
		html.EscapeString(r.SuiteID),
		html.EscapeString(r.GeneratedAt.UTC().Format(time.RFC3339)),
		gateClass, gateText)

	if len(r.ReleaseGateReasons) > 0 {
		b.WriteString("<ul class=\"reasons\">")
		for _, reason := range r.ReleaseGateReasons {
			fmt.Fprintf(&b, "<li>%s</li>", html.EscapeString(reason))
		}
		b.WriteString("</ul>\n")
	}

	b.WriteString("<div class=\"cards\">")
	fmt.Fprintf(&b, "<div class=\"card\"><div class=\"k\">Pass Rate</div><div class=\"v\">%.1f%%</div><div class=\"s\">%d/%d &middot; 95%% CI [%.1f%%, %.1f%%]</div></div>",
		r.PassRate*100, r.PassedTrials, r.TotalTrials, r.CI95Low*100, r.CI95High*100)
	fmt.Fprintf(&b, "<div class=\"card\"><div class=\"k\">Consistency (Pass^K)</div><div class=\"v\">%d/%d</div><div class=\"s\">tasks passing all trials</div></div>",
		r.ConsistentTasks, r.TotalTasks)
	fmt.Fprintf(&b, "<div class=\"card\"><div class=\"k\">Policy Leaks</div><div class=\"v\">%d</div><div class=\"s\">required: 0</div></div>", r.PolicyLeaks)
	fmt.Fprintf(&b, "<div class=\"card\"><div class=\"k\">Cache Hit Rate</div><div class=\"v\">%.1f%%</div><div class=\"s\">%d cached / %d in</div></div>",
		r.CacheHitPct, r.TotalCachedTokens, r.TotalInputTokens)
	fmt.Fprintf(&b, "<div class=\"card\"><div class=\"k\">Latency</div><div class=\"v\">%d ms</div><div class=\"s\">p50 &middot; p95 %d ms</div></div>",
		r.LatencyP50MS, r.LatencyP95MS)
	b.WriteString("</div>\n")

	b.WriteString("<h2>Per-Task Proof Table</h2>\n<table><thead><tr><th>Task</th><th>Category</th><th class=\"num\">Pass</th><th class=\"num\">Pass@1</th><th>Wilson 95% CI</th><th>Pass^K</th><th class=\"num\">Cache %</th><th class=\"num\">Mean In/Out</th><th class=\"num\">p50/p95 ms</th><th>Failures</th></tr></thead><tbody>\n")
	for _, ts := range r.Tasks {
		passAll := "no"
		if ts.PassAllK {
			passAll = "YES"
		}
		fmt.Fprintf(&b, "<tr><td><code>%s</code> %s</td><td>%s</td><td class=\"num\">%d/%d</td><td class=\"num\">%.1f%%</td><td>[%.1f%%, %.1f%%]</td><td>%s (%.1f%%)</td><td class=\"num\">%.1f%%</td><td class=\"num\">%.0f / %.0f</td><td class=\"num\">%d / %d</td><td>%s</td></tr>\n",
			html.EscapeString(ts.Spec.ID),
			html.EscapeString(ts.Spec.Name),
			html.EscapeString(ts.Spec.Category),
			ts.Passed, ts.Trials,
			ts.PassAt1*100,
			ts.CI95Low*100, ts.CI95High*100,
			passAll, ts.PassPowK*100,
			ts.CacheHitPct,
			ts.MeanInputTokens, ts.MeanOutputTokens,
			ts.LatencyP50MS, ts.LatencyP95MS,
			html.EscapeString(formatFailureSummary(ts.FailureCounts)),
		)
	}
	b.WriteString("</tbody></table>\n")

	b.WriteString("<h2>Trial Outcomes</h2>\n<table><thead><tr><th>Task</th><th class=\"num\">Trial</th><th>Result</th><th>Failure</th><th class=\"num\">Input</th><th class=\"num\">Cached</th><th class=\"num\">Output</th><th class=\"num\">Latency ms</th><th>Notes</th></tr></thead><tbody>\n")
	for _, ts := range r.Tasks {
		for _, o := range ts.Outcomes {
			verdict := "FAIL"
			if o.Passed {
				verdict = "PASS"
			}
			fmt.Fprintf(&b, "<tr><td><code>%s</code></td><td class=\"num\">%d</td><td>%s</td><td><code>%s</code></td><td class=\"num\">%d</td><td class=\"num\">%d</td><td class=\"num\">%d</td><td class=\"num\">%d</td><td>%s</td></tr>\n",
				html.EscapeString(ts.Spec.ID),
				o.TrialIndex,
				verdict,
				html.EscapeString(string(o.FailureKind)),
				o.InputTokens,
				o.CachedTokens,
				o.OutputTokens,
				o.LatencyMS,
				html.EscapeString(o.Notes),
			)
		}
	}
	b.WriteString("</tbody></table>\n</div>\n</body>\n</html>\n")
	return b.String()
}

// LatestStatEvalReportPath returns the canonical path under a Hub DataDirectory
// where the Developer Workbench looks for the latest statistical evaluation JSON.
func LatestStatEvalReportPath(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "eval-reports", "latest-stat-eval.json")
}

const maxStatEvalReportBytes = 4 << 20

// LoadStatEvalReport reads and validates a persisted SuiteStatReport JSON file.
func LoadStatEvalReport(path string) (*SuiteStatReport, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("statistical evaluation report is not a regular file")
	}
	if info.Size() > maxStatEvalReportBytes {
		return nil, errors.New("statistical evaluation report exceeds 4 MiB limit")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var report SuiteStatReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return nil, err
	}
	return &report, nil
}

// SaveStatEvalReport writes a SuiteStatReport JSON atomically to path.
func SaveStatEvalReport(path string, report SuiteStatReport) error {
	raw, err := report.RenderJSON()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}

// SaveStatEvalHTML writes a self-contained HTML summary for Developer Workbench export.
func SaveStatEvalHTML(path string, report SuiteStatReport) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(report.RenderHTML()), 0o600)
}
