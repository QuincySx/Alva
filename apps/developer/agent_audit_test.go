// INPUT: Cold plans, loopback provider fixtures and isolated release workspaces.
// OUTPUT: Tests for delivery boundaries, evidence originals and opt-in privacy.
// POS: [application developer testing] Verifies the shared T06 audit from operator input through actual requests and files.
package developer

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestReleaseAuditColdPlanMatchesCLIAndRequiresOptIn(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fixtureResponse(w, provider.OpenAIChatKind, "", nil, "private-model-response")
	}))
	defer server.Close()
	service, err := NewService([]Route{{ID: "fixture", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: server.URL, Model: "fixture", APIKey: "private-route-key"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close(t.Context())
	request := Request{Mode: EvaluateAgent, Targets: []string{"fixture"}, MaxCalls: 6, MaxOutputTokens: 1024}
	redacted, err := service.Plan(request)
	if err != nil || redacted.Audit != nil || redacted.Trials[0].Audit != nil {
		t.Fatal("optional evidence appeared in a default plan", err)
	}
	request.Audit = &AgentAuditOptions{Guidance: []string{"Check scope.\nKeep the JSON shape.", "再看一遍输入。"}}
	plan, err := service.Plan(request)
	if err != nil || plan.Audit == nil || plan.Audit.TaskPrompt != releaseTaskPrompt || plan.Audit.FixtureSHA256 != releaseFixtureSHA256() ||
		plan.Audit.BaselineSHA256 == "" || plan.Audit.Environment.GoVersion == "" || plan.Audit.MaxCallsPerTrial != 6 ||
		len(plan.Audit.Files) != 4 || len(plan.Audit.Tools) != 5 || len(plan.Trials[0].Audit.Guidance) != 2 {
		t.Fatal("incomplete audit preview", err, plan.Audit)
	}
	for _, file := range plan.Audit.Files {
		if file.Text != releaseInputs[file.Path] || referenceDigest(file.Text) != file.SHA256 {
			t.Fatal("cold input does not match seeded fixture", file.Path)
		}
	}
	config := fixtureConfig(provider.OpenAIChatKind, server.URL)
	config.Repeats, config.ToolNames = 1, nil
	var out bytes.Buffer
	file := configFile(t, config)
	args := []string{"agent", "--config", file, "--max-calls", "6", "--audit", "--guidance", request.Audit.Guidance[0], "--guidance", request.Audit.Guidance[1]}
	var cliPlan Report
	if err := RunCLI(t.Context(), args, strings.NewReader(""), &out, io.Discard); err != nil || json.Unmarshal(out.Bytes(), &cliPlan) != nil || !reflect.DeepEqual(plan, cliPlan) || calls.Load() != 0 {
		t.Fatalf("CLI and Service did not share a cold plan: %v", err)
	}
	plainAudit := request
	plainAudit.Audit = &AgentAuditOptions{}
	base, err := service.Plan(plainAudit)
	if err != nil || base.Audit.BaselineSHA256 != plan.Audit.BaselineSHA256 {
		t.Fatal("guidance changed the common recipe hash", err)
	}
	plainAudit.TimeoutMS = 5
	changed, err := service.Plan(plainAudit)
	if err != nil || changed.Audit.BaselineSHA256 == base.Audit.BaselineSHA256 {
		t.Fatal("request limit change did not change the recipe hash", err)
	}
	for _, bad := range [][]string{{" \n"}, {"\xff"}, {"bad\x00"}, {strings.Repeat("x", releaseGuidanceBytes+1)},
		{"1", "2", "3", "4", "5", "6", "7", "8", "9"},
		{strings.Repeat("x", 2048), strings.Repeat("x", 2048), strings.Repeat("x", 2048), strings.Repeat("x", 2048), "x"}} {
		request.Audit = &AgentAuditOptions{Guidance: bad}
		if _, err := service.Plan(request); err == nil {
			t.Fatalf("out-of-bounds guidance accepted: %q", bad[0][:min(16, len(bad[0]))])
		}
	}
	request.Mode = Test
	request.Audit = &AgentAuditOptions{}
	if _, err := service.Plan(request); err == nil {
		t.Fatal("audit admitted for non-T06 mode")
	}
	if err := RunCLI(t.Context(), []string{"agent", "--config", file, "--guidance", "must opt in"}, strings.NewReader(""), io.Discard, io.Discard); err == nil {
		t.Fatal("CLI admitted unaudited preset guidance")
	}
	if err := service.Start(Request{Mode: EvaluateAgent, Targets: []string{"fixture"}, MaxCalls: 1}); err != nil {
		t.Fatal(err)
	}
	finished := awaitJob(t, service)
	data, _ := json.Marshal(finished)
	for _, marker := range []string{"out/release.json", "Prepare a release report", "private-model-response", "private-route-key", server.URL} {
		if bytes.Contains(data, []byte(marker)) {
			t.Fatalf("unaudited result exposed %q", marker)
		}
	}
}

func referenceDigest(text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}

func TestReleaseAuditGuidanceDeliveredWithStableHistoryAndArtifactOriginals(t *testing.T) {
	const preset = "Preset direction.\nRetain its line break."
	const live = "请对服务排序。把 blockers 放在第一项。"
	const waiting = "This arrived while the last response was being produced."
	first := "{\n\"config_source\": \"config/current.json\", \"services\": [], \"blockers\": []\n}\n"
	final := "{\n  \"blockers\": [{\"service\":\"console\",\"code\":\"missing_manifest\",\"source\":\"logs/check-current.jsonl\"}],\n  \"services\": [{\"id\":\"console\",\"version\":\"0.9.3\"},{\"id\":\"indexer\",\"version\":\"2.4.1\"}],\n  \"config_source\":\"config/current.json\"\n}\n"
	type message struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	var calls atomic.Int32
	emitWrite := func(w http.ResponseWriter, id, content string) {
		w.Header().Set("Content-Type", "text/event-stream")
		args, _ := json.Marshal(map[string]string{"path": releaseReportPath, "content": content})
		call := map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]string{"name": "write_file", "arguments": string(args)}}
		choice := map[string]any{"index": 0, "finish_reason": "tool_calls", "delta": map[string]any{"tool_calls": []any{call}}}
		event(w, map[string]any{"choices": []any{choice}})
		fmt.Fprint(w, "data: [DONE]\n\n")
	}
	requests := make(chan []message, 4)
	releaseFirst, releaseLast := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Messages []message }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		requests <- request.Messages
		switch calls.Add(1) {
		case 1:
			select {
			case <-r.Context().Done():
				return
			case <-releaseFirst:
			}
			emitWrite(w, "first-write", first)
		case 2:
			emitWrite(w, "second-write", final)
		case 3:
			select {
			case <-r.Context().Done():
				return
			case <-releaseLast:
			}
			fixtureResponse(w, provider.OpenAIChatKind, "", nil, "private final response")
		default:
			fixtureResponse(w, provider.OpenAIChatKind, "", nil, "private second trial response")
		}
	}))
	defer server.Close()
	service, err := NewService([]Route{{ID: "fixture", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: server.URL, Model: "fixture"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close(t.Context())
	request := Request{Mode: EvaluateAgent, Targets: []string{"fixture"}, Repeats: 2, MaxCalls: 8, Audit: &AgentAuditOptions{Guidance: []string{preset}}}
	if err := service.Start(request); err != nil {
		t.Fatal(err)
	}
	request.Audit.Guidance[0] = "attempted operator mutation"
	readRequest := func() []message {
		t.Helper()
		select {
		case got := <-requests:
			return got
		case <-time.After(3 * time.Second):
			t.Fatal("expected model request was never made")
			return nil
		}
	}
	userPositions := func(messages []message, value string) []int {
		var matches []int
		for i, message := range messages {
			var body string
			if message.Role == "user" && json.Unmarshal(message.Content, &body) == nil && body == value {
				matches = append(matches, i)
			}
		}
		return matches
	}
	initial := readRequest()
	if !reflect.DeepEqual(userPositions(initial, releaseTaskPrompt), []int{1}) || !reflect.DeepEqual(userPositions(initial, preset), []int{2}) || userPositions(initial, live) != nil {
		t.Fatal("first actual request changed the task or was prematurely guided", initial)
	}
	job := service.Snapshot().ID
	if _, err := service.Guide(job-1, "fixture", 1, "wrong job"); err == nil {
		t.Fatal("stale job accepted")
	}
	if _, err := service.Guide(job, "other", 1, "wrong route"); err == nil {
		t.Fatal("wrong route accepted")
	}
	if _, err := service.Guide(job, "fixture", 2, "wrong trial"); err == nil {
		t.Fatal("future trial accepted")
	}
	accepted, err := service.Guide(job, "fixture", 1, live)
	if err != nil || accepted.Status != "pending" || accepted.RequestIndex != 0 || accepted.SubmittedAt == nil {
		t.Fatal("missing accepted receipt", accepted, err)
	}
	*accepted.SubmittedAt = time.Time{}
	current := service.Snapshot().Report.Trials[0].Audit.Guidance[1]
	if current.Status != "pending" || current.SubmittedAt.IsZero() {
		t.Fatal("pending evidence could not be seen, or was mutated by its recipient", current)
	}
	close(releaseFirst)
	second := readRequest()
	third := readRequest()
	if !reflect.DeepEqual(userPositions(second, live), []int{len(second) - 1}) ||
		!reflect.DeepEqual(userPositions(second, live), userPositions(third, live)) ||
		!reflect.DeepEqual(userPositions(initial, preset), userPositions(third, preset)) {
		t.Fatal("guide was moved, duplicated or missing in actual request history", second, third)
	}
	if _, err := service.Guide(job, "fixture", 1, waiting); err != nil {
		t.Fatal(err)
	}
	close(releaseLast)
	newTrial := readRequest()
	if len(newTrial) != len(initial) || userPositions(newTrial, live) != nil || userPositions(newTrial, waiting) != nil {
		t.Fatal("live guidance leaked to another trial", newTrial)
	}
	finished := awaitJob(t, service)
	if finished.StartedCalls != 4 || finished.Report.Trials[0].Status != "passed" || finished.Report.Trials[1].Status != "failed" {
		t.Fatal("unexpected audited job outcome", finished.State, finished.StartedCalls)
	}
	audit := finished.Report.Trials[0].Audit
	if len(audit.Guidance) != 3 || audit.Guidance[0].Status != "delivered" || audit.Guidance[0].RequestIndex != 1 || audit.Guidance[0].SubmittedAt != nil ||
		audit.Guidance[1].Text != live || audit.Guidance[1].Status != "delivered" || audit.Guidance[1].RequestIndex != 2 || audit.Guidance[1].DeliveredAt == nil ||
		audit.Guidance[2].Text != waiting || audit.Guidance[2].Status != "not_delivered" || audit.Guidance[2].RequestIndex != 0 || audit.Guidance[2].DeliveredAt != nil {
		t.Fatal("bad guidance receipt history", audit.Guidance)
	}
	if len(audit.Writes) != 2 || audit.Writes[0].StepIndex != 2 || audit.Writes[1].StepIndex != 4 || audit.Writes[0].Before.Status != "missing" ||
		audit.Writes[1].Before.SHA256 != referenceDigest(first) || audit.Writes[1].After.SHA256 != referenceDigest(final) || audit.Writes[1].After.Data != nil ||
		audit.FirstArtifact == nil || string(audit.FirstArtifact.Data) != first || audit.FirstArtifact.Bytes != len(first) || audit.FirstArtifact.SHA256 != referenceDigest(first) ||
		audit.Artifact == nil || string(audit.Artifact.Data) != final || audit.Artifact.Bytes != len(final) || audit.Artifact.SHA256 != referenceDigest(final) {
		t.Fatal("write evidence did not preserve the exact first and final report revisions", audit)
	}
	for i, step := range finished.Report.Trials[0].Steps {
		if step.Kind == "model_request" && (step.RequestIndex != i/2+1 || step.RequestSHA256 == "") {
			t.Fatal("model request is not traceable by number and digest", step)
		}
	}
	if secondTrial := finished.Report.Trials[1].Audit; len(secondTrial.Guidance) != 1 || secondTrial.Artifact.Status != "missing" || secondTrial.FirstArtifact != nil {
		t.Fatal("unexpected second trial evidence", secondTrial)
	}
	if _, err := service.Guide(job, "fixture", 1, "late"); err == nil {
		t.Fatal("terminated job accepted guidance")
	}
	audit.Artifact.Data[0] = '#'
	if string(service.Snapshot().Report.Trials[0].Audit.Artifact.Data) != final {
		t.Fatal("observer mutated captured artifact")
	}
}

func TestReleaseAuditConcurrentSubmissionBudget(t *testing.T) {
	service, err := NewService([]Route{{ID: "fixture", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: "http://127.0.0.1:1", Model: "fixture"}}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := service.Plan(Request{Mode: EvaluateAgent, Targets: []string{"fixture"}, Audit: &AgentAuditOptions{Guidance: []string{"preset"}}})
	if err != nil {
		t.Fatal(err)
	}
	run := newReleaseAuditRun(plan)
	run.begin(t.Context(), "fixture", 1)
	var accepted atomic.Int32
	var wait sync.WaitGroup
	for range 16 {
		wait.Go(func() {
			if _, err := run.submit("fixture", 1, "review comment"); err == nil {
				accepted.Add(1)
			}
		})
	}
	wait.Wait()
	if accepted.Load() != releaseGuidanceMessages-1 {
		t.Fatal("concurrent submissions exceeded or lost authorized capacity", accepted.Load())
	}
	run.finishTrial("")
	run.apply(&plan)
	for _, receipt := range plan.Trials[0].Audit.Guidance {
		if receipt.Status != "not_delivered" || receipt.Finding == "" {
			t.Fatal("undelivered accepted receipt disappeared", receipt)
		}
	}
}

func TestReleaseAuditPreservesDraftWhenBudgetExhaustsOrJobCancels(t *testing.T) {
	const draft = "incomplete report draft\n"
	for _, cancel := range []bool{false, true} {
		name, maxCalls, repeats := "budget", 1, 1
		if cancel {
			name, maxCalls, repeats = "cancel", 6, 2
		}
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			inFlight := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 {
					fixtureResponse(w, provider.OpenAIChatKind, "write_file", map[string]string{"path": releaseReportPath, "content": draft}, "")
					return
				}
				_, _ = io.Copy(io.Discard, r.Body)
				close(inFlight)
				<-r.Context().Done()
			}))
			defer server.Close()
			service, err := NewService([]Route{{ID: "fixture", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: server.URL, Model: "fixture"}}})
			if err != nil {
				t.Fatal(err)
			}
			defer service.Close(t.Context())
			if err := service.Start(Request{
				Mode: EvaluateAgent, Targets: []string{"fixture"}, MaxCalls: maxCalls, Repeats: repeats,
				Audit: &AgentAuditOptions{Guidance: []string{"preset"}},
			}); err != nil {
				t.Fatal(err)
			}
			if cancel {
				select {
				case <-inFlight:
				case <-time.After(3 * time.Second):
					t.Fatal("second model request did not start")
				}
				if _, err := service.Guide(service.Snapshot().ID, "fixture", 1, "pending at stop"); err != nil {
					t.Fatal(err)
				}
				if err := service.Cancel(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			finished := awaitJob(t, service)
			trial := finished.Report.Trials[0]
			for _, artifact := range []*AgentArtifact{trial.Audit.FirstArtifact, trial.Audit.Artifact} {
				if artifact == nil || string(artifact.Data) != draft || artifact.Status != "invalid" || artifact.SHA256 != referenceDigest(draft) {
					t.Fatal("last available draft was lost at settlement", artifact)
				}
			}
			if cancel {
				if finished.State != "canceled" || finished.StartedCalls != 2 || len(trial.Audit.Guidance) != 2 || trial.Audit.Guidance[1].Status != "not_delivered" {
					t.Fatal("canceled job lost guidance or issued more requests", finished.State, trial.Audit.Guidance)
				}
				later := finished.Report.Trials[1].Audit
				if later.Artifact != nil || later.Guidance[0].Status != "not_delivered" || later.Guidance[0].Finding != "trial_not_started" {
					t.Fatal("unstarted trial acquired spurious execution evidence", later)
				}
			} else if trial.Status != "budget_exhausted" || finished.StartedCalls != 1 || requests.Load() != 1 {
				t.Fatal("budget exhaustion admitted another request", trial.Status, finished.StartedCalls, requests.Load())
			}
		})
	}
}

func TestReleaseAuditArtifactIsBoundedAndRejectsLinks(t *testing.T) {
	root := t.TempDir()
	if err := seedReleaseTask(root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, releaseReportPath)
	if err := os.WriteFile(path, []byte{0xff}, 0600); err != nil {
		t.Fatal(err)
	}
	invalid := captureReleaseArtifact(root, true)
	if invalid.Status != "invalid" || invalid.Finding != "release_report_invalid_json" || len(invalid.Data) != 1 || invalid.Data[0] != 0xff {
		t.Fatal("invalid JSON original was lost", invalid)
	}
	if err := os.WriteFile(path, make([]byte, releaseMaxFileBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	oversize := captureReleaseArtifact(root, true)
	if oversize.Status != "invalid" || oversize.Finding != "release_report_too_large" || len(oversize.Data) != 0 || oversize.SHA256 != "" {
		t.Fatal("oversized artifact was retained", oversize)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, releaseConfigSource), path); err != nil {
		t.Fatal(err)
	}
	link := captureReleaseArtifact(root, true)
	if link.Status != "invalid" || link.Finding != "release_report_unsafe_file" || len(link.Data) != 0 || link.SHA256 != "" {
		t.Fatal("link target entered audit", link)
	}
}
