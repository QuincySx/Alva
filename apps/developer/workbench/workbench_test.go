package workbench

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/integration/llm/eval"
)

func TestBundledReusesOnlyExactStaticPage(t *testing.T) {
	directory := t.TempDir()
	path, err := Bundled(directory)
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != page || !strings.Contains(string(content), auditMarker+`</script>`) {
		t.Fatal("bundled page differs from the standalone asset or contains embedded audit data", err)
	}
	if reused, err := Bundled(directory); err != nil || reused != path {
		t.Fatal("exact static page was not reused", reused, err)
	}
	content[0] ^= 1
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	if reused, err := Bundled(directory); err == nil || reused != "" {
		t.Fatal("different content at the cache path was accepted", reused, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(content) {
		t.Fatal("cache collision changed existing data", err)
	}
}

func TestSaveKeepsAuditProjectionInertAndNeverOverwrites(t *testing.T) {
	const privatePrompt = "UNRELATED_SYSTEM_PROMPT"
	const operatorText = `</script><script>unexpected()</script>`
	report := developer.Report{
		Version: 1, Kind: developer.EvaluateAgent, Mode: "explicit-run", DatasetID: "agent-workspace", DatasetVersion: "1", MaxCallsPerTrial: 16,
		Audit: &developer.AgentAuditPlan{TaskPrompt: "Deliver the release report", SystemPrompt: privatePrompt, ArtifactPath: "out/release.json"},
		Trials: []developer.TrialTrace{{TargetID: "local", CaseID: "T06", Trial: 1, Status: "passed", Audit: &developer.AgentAuditTrial{
			Guidance: []developer.AgentGuidance{{Text: operatorText, Source: "live", Status: "delivered", RequestIndex: 1}},
		}}},
		Reports: []eval.Report{{Target: eval.Target{ID: "local", Model: "test-model"}, Results: []eval.Result{{CaseID: "T06", Trial: 1}}}},
	}
	path := filepath.Join(t.TempDir(), "workbench.html")
	if err := Save(path, &report); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, raw, found := strings.Cut(string(before), auditMarker)
	encoded, _, ended := strings.Cut(raw, `</script>`)
	var embedded developer.Report
	if !found || !ended || strings.Contains(string(before), operatorText) || strings.Contains(string(before), privatePrompt) ||
		json.Unmarshal([]byte(encoded), &embedded) != nil || embedded.MaxCallsPerTrial != 16 || len(embedded.Trials) != 1 || embedded.Trials[0].Audit == nil ||
		len(embedded.Trials[0].Audit.Guidance) != 1 || embedded.Trials[0].Audit.Guidance[0].Text != operatorText ||
		len(embedded.Reports) != 1 || embedded.Reports[0].Target.Model != "test-model" {
		t.Fatal("HTML does not contain the escaped workbench evidence projection")
	}
	if err := Save(path, &report); !errors.Is(err, os.ErrExist) {
		t.Fatal("second export did not reject an occupied path", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatal("second export changed the existing workbench", err)
	}
}

func TestSaveBenchEmbedsEscapedReportAndNeverOverwrites(t *testing.T) {
	const hostilePrompt = `</script><script>alert(1)</script>`
	report := developer.BenchReport{
		Version:       1,
		Kind:          "agent-bench",
		Mode:          "explicit-run",
		Model:         "test-model",
		ContextWindow: 200_000,
		Tasks: []developer.BenchTaskResult{{
			TaskID: "durable-job-queue",
			Suite:  "coding-medium",
			Arm:    "alva",
			Trial:  1,
			Status: "passed",
			Prompt: hostilePrompt,
			Requests: []developer.BenchRequestTrace{{
				Index:             1,
				Status:            "passed",
				InputTokens:       3000,
				CachedInputTokens: 2700,
				CacheCounted:      true,
				CacheHitRate:      0.9,
				OutputTokens:      200,
				TotalTokens:       3200,
			}},
		}},
	}
	developer.FinalizeBenchReport(&report)

	path := filepath.Join(t.TempDir(), "bench.html")
	if err := SaveBench(path, &report); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), hostilePrompt) {
		t.Fatal("unescaped closing script tag leaked into exported bench HTML")
	}
	_, raw, found := strings.Cut(string(data), benchMarker)
	encoded, _, ended := strings.Cut(raw, `</script>`)
	var decoded developer.BenchReport
	if !found || !ended || json.Unmarshal([]byte(encoded), &decoded) != nil {
		t.Fatal("embedded bench JSON missing or invalid")
	}
	if len(decoded.Tasks) != 1 || decoded.Tasks[0].Prompt != hostilePrompt || decoded.Tasks[0].Scorecard.Score != 100 {
		t.Fatalf("unexpected decoded bench report: %+v", decoded.Tasks[0])
	}
	if err := SaveBench(path, &report); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected os.ErrExist on overwrite attempt, got %v", err)
	}
}

func TestSaveBenchCompareEmbedsBothReportsSafely(t *testing.T) {
	makeReport := func(prompt string, tokens int) developer.BenchReport {
		r := developer.BenchReport{
			Version: 1, Kind: "agent-bench", Mode: "explicit-run", Model: "deepseek-v4.1-flash", ContextWindow: 200_000,
			Tasks: []developer.BenchTaskResult{{
				TaskID: "durable-job-queue", Suite: "coding-medium", Arm: "alva", Trial: 1, Status: "passed", Prompt: prompt,
				Requests: []developer.BenchRequestTrace{{Index: 1, Status: "passed", InputTokens: tokens, CachedInputTokens: tokens * 9 / 10, CacheCounted: true, CacheHitRate: 0.9, OutputTokens: 100, TotalTokens: tokens + 100}},
			}},
		}
		developer.FinalizeBenchReport(&r)
		return r
	}
	left := makeReport(`</script>left`, 5000)
	right := makeReport(`right`, 3000)
	path := filepath.Join(t.TempDir(), "compare.html")
	if err := SaveBenchCompare(path, "v1", &left, "v2", &right); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `</script>left`) {
		t.Fatal("unescaped closing script tag leaked into bench compare HTML")
	}
	_, raw, found := strings.Cut(string(data), benchCompareMarker)
	encoded, _, ended := strings.Cut(raw, `</script>`)
	var decoded struct {
		Left  struct{ Name string; Report developer.BenchReport } `json:"left"`
		Right struct{ Name string; Report developer.BenchReport } `json:"right"`
	}
	if !found || !ended || json.Unmarshal([]byte(encoded), &decoded) != nil {
		t.Fatal("embedded bench compare JSON missing or invalid")
	}
	if decoded.Left.Name != "v1" || decoded.Right.Name != "v2" || decoded.Left.Report.Tasks[0].Prompt != `</script>left` || decoded.Right.Report.Tasks[0].Diagnostics.InputTokens != 3000 {
		t.Fatalf("unexpected decoded compare payload: %+v", decoded)
	}
}
