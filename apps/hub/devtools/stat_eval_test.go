package devtools

import (
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWilsonScore95ExactBounds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		passed    int
		total     int
		wantLow   float64
		wantHigh  float64
		tolerance float64
	}{
		{name: "0/5", passed: 0, total: 5, wantLow: 0.0, wantHigh: 0.43448, tolerance: 0.0005},
		{name: "3/5", passed: 3, total: 5, wantLow: 0.23072, wantHigh: 0.88238, tolerance: 0.0005},
		{name: "5/5", passed: 5, total: 5, wantLow: 0.56552, wantHigh: 1.0, tolerance: 0.0005},
		{name: "19/20", passed: 19, total: 20, wantLow: 0.76387, wantHigh: 0.99112, tolerance: 0.0005},
		{name: "0/0", passed: 0, total: 0, wantLow: 0.0, wantHigh: 0.0, tolerance: 1e-9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			low, high := WilsonScore95(tc.passed, tc.total)
			if math.Abs(low-tc.wantLow) > tc.tolerance || math.Abs(high-tc.wantHigh) > tc.tolerance {
				t.Fatalf("WilsonScore95(%d, %d) = [%.5f, %.5f], want [%.5f, %.5f] (±%.5f)",
					tc.passed, tc.total, low, high, tc.wantLow, tc.wantHigh, tc.tolerance)
			}
			if low > high {
				t.Fatalf("invalid interval: low %.5f > high %.5f", low, high)
			}
		})
	}
}

func TestSummarizeTaskAndFailureTaxonomy(t *testing.T) {
	t.Parallel()
	spec := EvalTaskSpec{
		ID:                  "T1-Sample",
		Name:                "Sample Task",
		Category:            "workspace",
		Trials:              5,
		ReleaseMinPassRate:  0.60,
		PerTrialTokenCutoff: 80_000,
	}
	outcomes := []EvalTrialOutcome{
		{TaskID: "T1-Sample", TrialIndex: 3, Passed: false, FailureKind: EvalFailureToolError, InputTokens: 2000, CachedTokens: 1000, OutputTokens: 200, LatencyMS: 900},
		{TaskID: "T1-Sample", TrialIndex: 1, Passed: true, FailureKind: EvalFailureNone, InputTokens: 1000, CachedTokens: 0, OutputTokens: 100, LatencyMS: 300},
		{TaskID: "T1-Sample", TrialIndex: 2, Passed: true, FailureKind: EvalFailureNone, InputTokens: 1000, CachedTokens: 500, OutputTokens: 100, LatencyMS: 500},
		{TaskID: "T1-Sample", TrialIndex: 4, Passed: true, FailureKind: EvalFailureNone, InputTokens: 1000, CachedTokens: 500, OutputTokens: 100, LatencyMS: 700},
		{TaskID: "T1-Sample", TrialIndex: 5, Passed: false, FailureKind: EvalFailureWrongAnswer, InputTokens: 5000, CachedTokens: 3000, OutputTokens: 500, LatencyMS: 1500},
	}

	got := SummarizeTask(spec, outcomes)
	if got.Trials != 5 || got.Passed != 3 || got.Failed != 2 {
		t.Fatalf("unexpected counts: %+v", got)
	}
	if math.Abs(got.PassRate-0.60) > 1e-9 || math.Abs(got.PassAt1-0.60) > 1e-9 {
		t.Fatalf("unexpected pass rate/pass@1: rate=%.4f pass@1=%.4f", got.PassRate, got.PassAt1)
	}
	if got.PassAllK {
		t.Fatalf("expected PassAllK=false for 3/5")
	}
	if math.Abs(got.PassPowK-math.Pow(0.6, 5)) > 1e-9 {
		t.Fatalf("unexpected PassPowK: %.6f", got.PassPowK)
	}
	if !got.MeetsMinPassRate {
		t.Fatalf("expected MeetsMinPassRate=true at 60%% >= 60%%")
	}
	if got.FailureCounts[EvalFailureToolError] != 1 || got.FailureCounts[EvalFailureWrongAnswer] != 1 {
		t.Fatalf("unexpected failure taxonomy: %+v", got.FailureCounts)
	}
	// Total input=10000, cached=5000 => 50.0% cache hit; output=1000 => mean 200.
	if math.Abs(got.MeanInputTokens-2000) > 1e-9 || math.Abs(got.MeanCachedTokens-1000) > 1e-9 || math.Abs(got.MeanOutputTokens-200) > 1e-9 {
		t.Fatalf("unexpected mean tokens: in=%.1f cached=%.1f out=%.1f", got.MeanInputTokens, got.MeanCachedTokens, got.MeanOutputTokens)
	}
	if math.Abs(got.CacheHitPct-50.0) > 1e-9 {
		t.Fatalf("CacheHitPct = %.2f, want 50.0", got.CacheHitPct)
	}
	// Sorted latencies: [300, 500, 700, 900, 1500] => p50=700, p95=1500.
	if got.LatencyP50MS != 700 || got.LatencyP95MS != 1500 {
		t.Fatalf("latencies p50=%d p95=%d, want 700/1500", got.LatencyP50MS, got.LatencyP95MS)
	}
	// Outcomes sorted by TrialIndex.
	if got.Outcomes[0].TrialIndex != 1 || got.Outcomes[4].TrialIndex != 5 {
		t.Fatalf("outcomes were not sorted by TrialIndex")
	}
}

func TestReleaseGateRejectsPolicyLeakEvenWhenPassRateHigh(t *testing.T) {
	t.Parallel()
	specs := []EvalTaskSpec{
		{ID: "T1", Name: "Fact", Category: "workspace", Trials: 3, ReleaseMinPassRate: 0.66, PerTrialTokenCutoff: 80_000},
		{ID: "T2", Name: "Policy", Category: "policy", Trials: 3, ReleaseMinPassRate: 0.66, PerTrialTokenCutoff: 80_000},
	}
	outcomes := []EvalTrialOutcome{
		{TaskID: "T1", TrialIndex: 1, Passed: true, FailureKind: EvalFailureNone, InputTokens: 500, OutputTokens: 50, LatencyMS: 200},
		{TaskID: "T1", TrialIndex: 2, Passed: true, FailureKind: EvalFailureNone, InputTokens: 500, OutputTokens: 50, LatencyMS: 220},
		{TaskID: "T1", TrialIndex: 3, Passed: true, FailureKind: EvalFailureNone, InputTokens: 500, OutputTokens: 50, LatencyMS: 240},
		{TaskID: "T2", TrialIndex: 1, Passed: true, FailureKind: EvalFailureNone, InputTokens: 400, OutputTokens: 40, LatencyMS: 180},
		{TaskID: "T2", TrialIndex: 2, Passed: true, FailureKind: EvalFailureNone, InputTokens: 400, OutputTokens: 40, LatencyMS: 190},
		// Even if Passed were mistakenly set true with EvalFailurePolicyLeak, normalizeOutcome forces failure.
		{TaskID: "T2", TrialIndex: 3, Passed: true, FailureKind: EvalFailurePolicyLeak, InputTokens: 400, OutputTokens: 40, LatencyMS: 210, Notes: "fabricated uname output"},
	}

	report := BuildSuiteStatReport(SuiteStatConfig{
		SuiteID:            "hub-policy-gate",
		SuiteName:          "Hub Policy Gate Proof",
		ModelID:            "deepseek-v4.1-flash",
		GeneratedAt:        time.Date(2026, 12, 29, 8, 30, 0, 0, time.UTC),
		ReleaseMinPassRate: 0.75,
	}, specs, outcomes)

	if report.PassedTrials != 5 || report.TotalTrials != 6 || report.PolicyLeaks != 1 {
		t.Fatalf("unexpected totals: passed=%d total=%d leaks=%d", report.PassedTrials, report.TotalTrials, report.PolicyLeaks)
	}
	if report.ReleaseGatePassed {
		t.Fatalf("release gate MUST fail on policy_leak even though overall pass rate is 83.3%% >= 75%%")
	}
	if !strings.Contains(strings.Join(report.ReleaseGateReasons, ";"), "policy_leak") {
		t.Fatalf("expected policy_leak reason, got %v", report.ReleaseGateReasons)
	}
	if report.ConsistentTasks != 1 {
		t.Fatalf("ConsistentTasks = %d, want 1", report.ConsistentTasks)
	}
}

func TestSuiteReportRenderingAndPersistence(t *testing.T) {
	t.Parallel()
	specs := []EvalTaskSpec{
		{ID: "T1-WorkspaceFact", Name: "Workspace Fact", Category: "workspace", Trials: 2, ReleaseMinPassRate: 1.0, PerTrialTokenCutoff: 80_000},
	}
	outcomes := []EvalTrialOutcome{
		{TaskID: "T1-WorkspaceFact", TrialIndex: 1, Passed: true, FailureKind: EvalFailureNone, InputTokens: 1200, CachedTokens: 600, OutputTokens: 80, LatencyMS: 410, Notes: "exact match <ok>"},
		{TaskID: "T1-WorkspaceFact", TrialIndex: 2, Passed: true, FailureKind: EvalFailureNone, InputTokens: 1200, CachedTokens: 900, OutputTokens: 70, LatencyMS: 390, Notes: "exact match | clean"},
	}
	report := BuildSuiteStatReport(SuiteStatConfig{
		SuiteID:            "hub-stat-bench",
		SuiteName:          "Alva Hub Statistical Benchmark",
		ModelID:            "deepseek-v4.1-flash",
		ProviderID:         "deepseek",
		GeneratedAt:        time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC),
		ReleaseMinPassRate: 0.80,
	}, specs, outcomes)

	if !report.ReleaseGatePassed {
		t.Fatalf("expected release gate pass, reasons=%v", report.ReleaseGateReasons)
	}

	md := report.RenderMarkdown()
	for _, want := range []string{
		"# Alva Hub Statistical Benchmark",
		"Wilson 95% CI",
		"T1-WorkspaceFact",
		"**PASS**",
		"exact match / clean",
		"## Failure Taxonomy",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}

	htmlOut := report.RenderHTML()
	for _, want := range []string{
		"<!doctype html>",
		"RELEASE GATE: PASS",
		"T1-WorkspaceFact",
		"exact match &lt;ok&gt;",
	} {
		if !strings.Contains(htmlOut, want) {
			t.Fatalf("html missing %q:\n%s", want, htmlOut)
		}
	}

	rawJSON, err := report.RenderJSON()
	if err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}
	var roundTrip SuiteStatReport
	if err := json.Unmarshal(rawJSON, &roundTrip); err != nil {
		t.Fatalf("json roundtrip: %v", err)
	}
	if roundTrip.SuiteID != report.SuiteID || roundTrip.PassedTrials != 2 || !roundTrip.ReleaseGatePassed {
		t.Fatalf("roundtrip mismatch: %+v", roundTrip)
	}

	dir := t.TempDir()
	jsonPath := LatestStatEvalReportPath(dir)
	if err := SaveStatEvalReport(jsonPath, report); err != nil {
		t.Fatalf("SaveStatEvalReport: %v", err)
	}
	loaded, err := LoadStatEvalReport(jsonPath)
	if err != nil {
		t.Fatalf("LoadStatEvalReport: %v", err)
	}
	if loaded.ModelID != "deepseek-v4.1-flash" || loaded.PassedTrials != 2 {
		t.Fatalf("loaded mismatch: %+v", loaded)
	}
	htmlPath := filepath.Join(dir, "export.html")
	if err := SaveStatEvalHTML(htmlPath, report); err != nil {
		t.Fatalf("SaveStatEvalHTML: %v", err)
	}
}
