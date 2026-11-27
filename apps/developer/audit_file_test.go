// INPUT: Actual CLI audit output, explicitly selected files and independent comparison fixtures.
// OUTPUT: Regression coverage for artifact integrity, atomic publication and offline trial matching.
// POS: [application developer testing] Verifies the saved report contract used by CLI and desktop.
package developer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func fileTestCLIReport(t *testing.T, id, guidance, artifact string) []byte {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			fixtureResponse(w, provider.OpenAIChatKind, "write_file", map[string]string{"path": releaseReportPath, "content": artifact}, "")
		case 2:
			fixtureResponse(w, provider.OpenAIChatKind, "", nil, "final model text should not be preserved")
		default:
			t.Error("unplanned provider call")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	config := fixtureConfig(provider.OpenAIChatKind, server.URL)
	config.ToolNames, config.Repeats = nil, 1
	config.Routes[0].ID, config.Routes[0].Model = id, id+"-model"
	var out bytes.Buffer
	err := RunCLI(t.Context(), []string{"agent", "--config", configFile(t, config), "--run", "--audit",
		"--guidance", guidance, "--max-calls", "4"}, strings.NewReader(""), &out, io.Discard)
	if err != nil || calls.Load() != 2 || strings.Contains(out.String(), server.URL) ||
		strings.Contains(out.String(), "final model text should not be preserved") {
		t.Fatalf("CLI did not return an isolated audit report: %v, %d calls", err, calls.Load())
	}
	return out.Bytes()
}

func TestAuditReportCLIAndNativeFileRoundTrip(t *testing.T) {
	want, err := json.MarshalIndent(expectedReleaseReport, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	leftData := fileTestCLIReport(t, "left", "Check the newest files.\n保留准确路径。", string(want))
	bad := "<script>untrusted delivery content</script>\n"
	rightData := fileTestCLIReport(t, "right", "Check only the current files.", bad)
	dir := t.TempDir()
	leftPath, rightPath := filepath.Join(dir, "left.json"), filepath.Join(dir, "right.json")
	if err := os.WriteFile(leftPath, leftData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rightPath, rightData, 0600); err != nil {
		t.Fatal(err)
	}
	left, err := LoadAuditReport(leftPath)
	if err != nil {
		t.Fatal(err)
	}
	right, err := LoadAuditReport(rightPath)
	if err != nil {
		t.Fatal(err)
	}
	artifact := left.Trials[0].Audit.Artifact
	if artifact.Status != "present" || !bytes.Equal(artifact.Data, want) || artifact.Bytes != len(want) ||
		artifact.SHA256 != releaseAuditDigest(want) || !reflect.DeepEqual(artifact, left.Trials[0].Audit.FirstArtifact) {
		t.Fatalf("artifact originals changed across CLI persistence: %+v", artifact)
	}
	artifact = right.Trials[0].Audit.Artifact
	if artifact.Status != "invalid" || string(artifact.Data) != bad || artifact.Bytes != len(bad) {
		t.Fatalf("invalid delivery bytes were lost: %+v", artifact)
	}

	saved := filepath.Join(dir, "saved.json")
	if err := SaveAuditReport(saved, left); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadAuditReport(saved)
	if err != nil || !reflect.DeepEqual(left, reloaded) {
		t.Fatalf("shared save/load lost audit evidence: %v", err)
	}
	if stat, err := os.Stat(saved); err != nil || runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0 {
		t.Fatalf("audit report was not written privately: %v, %v", stat, err)
	}
	if err := SaveAuditReport(saved, right); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing report was not protected: %v", err)
	}
	if reloaded, err = LoadAuditReport(saved); err != nil || !reflect.DeepEqual(left, reloaded) {
		t.Fatalf("failed save changed original report: %v", err)
	}

	// Both loopback model servers are now closed. Compare needs only the files.
	var out bytes.Buffer
	if err := RunCLI(t.Context(), []string{"agent-compare", saved, rightPath}, nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var offline AuditComparison
	if err := json.Unmarshal(out.Bytes(), &offline); err != nil {
		t.Fatal(err)
	}
	shared, err := CompareAuditReports(left, right)
	if err != nil || !reflect.DeepEqual(offline, shared) || !shared.SameTask || !shared.SameBaseline || len(shared.Trials) != 1 {
		t.Fatalf("CLI and native comparison disagreed: %v, %+v", err, shared)
	}
	pair := shared.Trials[0]
	if pair.Left == nil || pair.Right == nil || pair.Left.TargetID != "left" || pair.Right.TargetID != "right" ||
		pair.Left.Model != "left-model" || pair.Right.Model != "right-model" || pair.Left.Status != "passed" || pair.Right.Status != "failed" ||
		pair.Left.ModelRequests != 2 || pair.Right.ModelRequests != 2 ||
		pair.SameGuidance == nil || *pair.SameGuidance || pair.SameFirstArtifact == nil || *pair.SameFirstArtifact ||
		pair.SameArtifact == nil || *pair.SameArtifact || pair.Right.Artifact.SHA256 != artifact.SHA256 ||
		len(pair.Left.Checks) != len(releaseChecks()) || len(pair.Left.Writes) != 1 {
		t.Fatalf("missing cross-model guidance and delivery evidence: %+v", pair)
	}
	if strings.Contains(out.String(), "untrusted delivery content") || strings.Contains(out.String(), `"data":`) {
		t.Fatal("comparison unexpectedly embedded the original file bytes")
	}
}

func TestAuditReportRejectsTamperingAndNonRegularPaths(t *testing.T) {
	data := fileTestCLIReport(t, "file", "Check that the write settles.", "not JSON")
	dir := t.TempDir()
	path := filepath.Join(dir, "untrusted.json")
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, mutate := range map[string]func(*Report){
		"version":               func(r *Report) { r.Version++ },
		"baseline":              func(r *Report) { r.Audit.TaskPrompt += "changed" },
		"fixture_bytes":         func(r *Report) { r.Audit.Files[0].Text += "changed" },
		"artifact_sha":          func(r *Report) { r.Trials[0].Audit.Artifact.SHA256 = strings.Repeat("a", 64) },
		"artifact_bytes":        func(r *Report) { r.Trials[0].Audit.Artifact.Bytes++ },
		"first_artifact":        func(r *Report) { r.Trials[0].Audit.FirstArtifact.Data[0] = '#' },
		"write_step_index":      func(r *Report) { r.Trials[0].Audit.Writes[0].StepIndex = 1 },
		"embedded_write_data":   func(r *Report) { r.Trials[0].Audit.Writes[0].After.Data = []byte("extra") },
		"guidance_request":      func(r *Report) { r.Trials[0].Audit.Guidance[0].RequestIndex = 3 },
		"write_without_receipt": func(r *Report) { r.Trials[0].Audit.Writes = nil },
		"write_receipt_for_read": func(r *Report) {
			r.Trials[0].Steps[1].ToolNames = map[string]int{"list_directory": 1}
		},
		"missing_final_capture": func(r *Report) { r.Trials[0].Audit.Artifact = nil },
		"missing_first_capture": func(r *Report) { r.Trials[0].Audit.FirstArtifact = nil },
		"changed_final_with_new_digest": func(r *Report) {
			changeFileTestArtifact(r.Trials[0].Audit.Artifact, "different captured bytes")
		},
		"changed_first_with_new_digest": func(r *Report) {
			changeFileTestArtifact(r.Trials[0].Audit.FirstArtifact, "different captured bytes")
		},
		"incorrect_call_total":        func(r *Report) { r.Reports[0].AttemptedCalls-- },
		"incorrect_verdict_total":     func(r *Report) { r.Reports[0].Failed-- },
		"inconsistent_trial_findings": func(r *Report) { r.Reports[0].Results[0].Findings = nil },
		"inconsistent_artifact_grading": func(r *Report) {
			r.Trials[0].Status = "passed"
			for i := range r.Trials[0].Checks {
				r.Trials[0].Checks[i].Status, r.Trials[0].Checks[i].Finding = "passed", ""
			}
			r.Reports[0].Results[0].Status, r.Reports[0].Results[0].Findings = "passed", nil
			r.Reports[0].Failed, r.Reports[0].Passed = 0, 1
		},
	} {
		t.Run(name, func(t *testing.T) {
			var report Report
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			mutate(&report)
			encoded, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			write(encoded)
			if _, err := LoadAuditReport(path); err == nil {
				t.Fatal("tampered report was accepted")
			}
			if err := SaveAuditReport(filepath.Join(dir, "never-created.json"), report); err == nil {
				t.Fatal("tampered report was published")
			}
		})
	}
	for _, bad := range [][]byte{
		append([]byte(`{"version":1,`), data[1:]...),
		append([]byte(`{"unexpected":null,`), data[1:]...),
		append(bytes.Clone(data), []byte(`{}`)...),
		[]byte(`{"trials":[` + strings.Repeat(`{},`, 1<<19) + `{}]}`),
	} {
		write(bad)
		if _, err := LoadAuditReport(path); err == nil {
			t.Fatal("ambiguous, malformed or complex JSON accepted")
		}
	}
	write(data)
	link := filepath.Join(dir, "alias.json")
	if err := os.Symlink(path, link); err == nil {
		if _, err := LoadAuditReport(link); err == nil {
			t.Fatal("report loader followed a symbolic link")
		}
		var report Report
		if err := json.Unmarshal(data, &report); err != nil {
			t.Fatal(err)
		}
		if err := SaveAuditReport(link, report); !errors.Is(err, os.ErrExist) {
			t.Fatalf("report save did not protect a symbolic link: %v", err)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	if err := os.Truncate(path, maxAuditReportBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, badPath := range []string{"", dir, dir + string(os.PathSeparator), path} {
		if _, err := LoadAuditReport(badPath); err == nil {
			t.Fatalf("invalid report file path accepted: %q", badPath)
		}
	}
}

func changeFileTestArtifact(a *AgentArtifact, text string) {
	a.Data = []byte(text)
	a.Bytes, a.SHA256 = len(a.Data), releaseAuditDigest(a.Data)
}

func fileTestScriptedService(t *testing.T, model releaseModelFunc, maxCalls int) *Service {
	t.Helper()
	service, err := NewService([]Route{{ID: "fixture", Protocol: provider.OpenAIChatKind,
		Provider: provider.Config{Endpoint: "http://127.0.0.1:1", Model: "fixture"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	service.targets[0].model = model
	if err := service.Start(Request{Mode: EvaluateAgent, Targets: []string{"fixture"}, MaxCalls: maxCalls,
		Audit: &AgentAuditOptions{Guidance: []string{"Retain the delivery evidence."}}}); err != nil {
		t.Fatal(err)
	}
	return service
}

func fileTestSavedScript(t *testing.T, calls []wire.ToolCall) Report {
	t.Helper()
	request := 0
	service := fileTestScriptedService(t, func(_ context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		request++
		if request == 1 {
			return emitReleaseTestResponse(emit, calls...)
		}
		return emitReleaseTestResponse(emit)
	}, 2)
	return awaitJob(t, service).Report
}

func fileTestPersist(t *testing.T, report Report) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "audit.json")
	if err := SaveAuditReport(path, report); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadAuditReport(path)
	if err != nil || !reflect.DeepEqual(reloaded, report) {
		t.Fatalf("real audit report did not round trip: %v", err)
	}
}

func TestAuditReportVerifiesConsecutiveWritesAndSupportsCappedReceipts(t *testing.T) {
	newWrite := func(id, path, text string) wire.ToolCall {
		return releaseTestCall(id, "write_file", map[string]string{"path": path, "content": text})
	}
	draft := "draft"
	final := "final invalid report"
	report := fileTestSavedScript(t, []wire.ToolCall{
		releaseTestCall("list", "list_directory", map[string]string{"path": "out"}),
		newWrite("first", releaseReportPath, draft), newWrite("second", releaseReportPath, final),
	})
	fileTestPersist(t, report)
	evidence := report.Trials[0].Audit
	if len(evidence.Writes) != 2 || string(evidence.FirstArtifact.Data) != draft || string(evidence.Artifact.Data) != final {
		t.Fatalf("script did not exercise consecutive writes: %+v", evidence)
	}
	evidence.Writes[0].StepIndex = 2
	if err := validateAuditReport(report); err == nil {
		t.Fatal("write receipt was accepted for an actual list_directory step")
	}
	evidence.Writes[0].StepIndex = 3
	evidence.Writes[1].Before.SHA256 = strings.Repeat("a", 64)
	if err := validateAuditReport(report); err == nil {
		t.Fatal("unbroken digest history was claimed despite a mismatched write input")
	}

	var calls []wire.ToolCall
	for i := range releaseAuditWrites {
		calls = append(calls, newWrite(fmt.Sprintf("blocked-%d", i), releaseConfigSource, "blocked by the fixture policy"))
	}
	calls = append(calls, newWrite("first-after-cap", releaseReportPath, draft), newWrite("last-after-cap", releaseReportPath, final))
	capped := fileTestSavedScript(t, calls)
	evidence = capped.Trials[0].Audit
	if len(evidence.Writes) != releaseAuditWrites || evidence.OmittedWrites != 2 ||
		evidence.FirstArtifact == nil || evidence.Artifact == nil ||
		string(evidence.FirstArtifact.Data) != draft || string(evidence.Artifact.Data) != final {
		t.Fatalf("real report did not exercise bounded omission: %+v", evidence)
	}
	fileTestPersist(t, capped)
	evidence.OmittedWrites--
	if err := validateAuditReport(capped); err == nil {
		t.Fatal("capped trace accepted an incorrect omitted write count")
	}
}

func TestAuditReportPersistsRealCancellationAndBudgetSettlement(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		name, maxCalls := "budget", 1
		if cancel {
			name, maxCalls = "cancel", 3
		}
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			request := 0
			service := fileTestScriptedService(t, func(ctx context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				request++
				if request == 1 {
					return emitReleaseTestResponse(emit, releaseTestCall("draft", "write_file",
						map[string]string{"path": releaseReportPath, "content": "draft"}))
				}
				close(started)
				<-ctx.Done()
				return ctx.Err()
			}, maxCalls)
			if cancel {
				select {
				case <-started:
				case <-time.After(3 * time.Second):
					t.Fatal("model never entered cancelable follow-up")
				}
				if err := service.Cancel(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			report := awaitJob(t, service).Report
			fileTestPersist(t, report)
			if report.Reports[0].Errors != 1 || string(report.Trials[0].Audit.Artifact.Data) != "draft" {
				t.Fatal("script did not exercise artifact preservation through interruption")
			}
		})
	}
}

func fileTestColdPlan(t *testing.T, ids []string, repeats int) Report {
	t.Helper()
	var routes []Route
	for _, id := range ids {
		routes = append(routes, Route{ID: id, Protocol: provider.OpenAIChatKind,
			Provider: provider.Config{Endpoint: "http://127.0.0.1:1", Model: id + "-model"}})
	}
	service, err := NewService(routes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(t.Context()) })
	report, err := service.Plan(Request{Mode: EvaluateAgent, Targets: ids, Repeats: repeats, MaxCalls: len(ids) * repeats * 4,
		Audit: &AgentAuditOptions{Guidance: []string{"Keep the draft and final evidence."}}})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestAuditComparisonMultiRouteMissingTrialsAndEnvironment(t *testing.T) {
	left := fileTestColdPlan(t, []string{"beta", "shared"}, 2)
	right := fileTestColdPlan(t, []string{"alpha", "shared"}, 1)
	if _, err := CompareAuditReports(left, right); err == nil {
		t.Fatal("comparison claimed evidence from two unexecuted plans")
	}
	// A run interrupted before its first request preserves these planned rows.
	left.Mode, right.Mode = "explicit-run", "explicit-run"
	clean := AgentAuditEnvironment{GoVersion: "go1.27.3", OS: "darwin", Arch: "arm64", BuildVersion: "test", Revision: "test-revision", Modified: "false"}
	left.Audit.Environment, right.Audit.Environment = clean, clean
	comparison, err := CompareAuditReports(left, right)
	if err != nil || !comparison.SameEnvironment || !comparison.SameBaseline || comparison.RuntimeStatus != "same_recorded" || len(comparison.Trials) != 5 {
		t.Fatalf("unexpected multi-route comparison: %v, %+v", err, comparison)
	}
	for _, row := range comparison.Trials {
		if row.SameArtifact != nil || row.SameGuidance != nil {
			t.Fatal("an unexecuted trial was considered a measured outcome", row)
		}
		paired := row.Left != nil && row.Right != nil
		if paired != (row.TargetID == "shared" && row.Trial == 1) {
			t.Fatal("routes or repetitions were paired ambiguously", row)
		}
	}
	for _, test := range []struct{ os, revision, modified, want string }{
		{"linux", clean.Revision, clean.Modified, "different"},
		{clean.OS, "unknown", clean.Modified, "unknown"},
		{clean.OS, clean.Revision, "true", "different"},
	} {
		right.Audit.Environment.OS, right.Audit.Environment.Revision, right.Audit.Environment.Modified = test.os, test.revision, test.modified
		result, err := CompareAuditReports(left, right)
		if err != nil || result.SameEnvironment || !result.SameBaseline || result.RuntimeStatus != test.want {
			t.Fatalf("environment metadata misreported: %v, %+v", err, result)
		}
	}
	left.Audit.Environment.Modified = "true"
	result, err := CompareAuditReports(left, right)
	if err != nil || result.SameEnvironment || result.RuntimeStatus != "unknown" {
		t.Fatalf("dirty build metadata was reported as identical: %v, %+v", err, result)
	}
}

func TestAuditReportConcurrentSaveHasOneWinner(t *testing.T) {
	report := fileTestColdPlan(t, []string{"one"}, 1)
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.json")
	var successes atomic.Int32
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if err := SaveAuditReport(path, report); err == nil {
				successes.Add(1)
			} else if !errors.Is(err, os.ErrExist) {
				t.Errorf("unexpected publication failure: %v", err)
			}
		})
	}
	group.Wait()
	entries, err := os.ReadDir(dir)
	if err != nil || successes.Load() != 1 || len(entries) != 1 || entries[0].Name() != "plan.json" {
		t.Fatalf("publication did not leave exactly one completed report: %v, %d, %v", err, successes.Load(), entries)
	}
	loaded, err := LoadAuditReport(path)
	if err != nil || !reflect.DeepEqual(report, loaded) {
		t.Fatalf("published report was incomplete: %v", err)
	}
}
