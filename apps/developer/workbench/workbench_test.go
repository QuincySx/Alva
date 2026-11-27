// INPUT: Embedded page, explicit local paths and representative T06 audit evidence.
// OUTPUT: Verified cache bytes, conflict handling and inert report export without unrelated fields.
// POS: [application developer tools tests] Exercises the exact asset and report projection consumed by desktop.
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
