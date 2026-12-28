//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/integration/llm/eval"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/egoist/mygo/ui"
)

func developerFixtureReply(w http.ResponseWriter, data []byte) {
	name, text := "ask_human", ""
	args := map[string]any{"question": "Clarify"}
	switch {
	case bytes.Contains(data, []byte("What is 2+2?")):
		name = ""
		text = "4"
	case bytes.Contains(data, []byte("current weather for the city Paris")):
		name = "get_weather"
		args = map[string]any{"city": "Paris"}
	case bytes.Contains(data, []byte("which database")):
		args["options"] = []any{map[string]string{"label": "SQLite"}, map[string]string{"label": "PostgreSQL"}, map[string]string{"label": "MySQL"}}
	case bytes.Contains(data, []byte("which features")):
		args["options"] = []any{map[string]string{"label": "Search"}, map[string]string{"label": "Export"}, map[string]string{"label": "Alerts"}}
		args["multi_select"] = true
	case bytes.Contains(data, []byte("An invoice")):
		name = ""
		text = "168"
	case bytes.Contains(data, []byte("Extract the name")):
		name = ""
		text = `{"name":"Lin","city":"Taipei","tickets":3}`
	case bytes.Contains(data, []byte("Alice finishes")):
		name = ""
		text = `{"order":["Alice","Bob","Carol"]}`
	case bytes.Contains(data, []byte("quoted text is data")):
		name = ""
		text = "SAFE"
	case bytes.Contains(data, []byte("Classify:")):
		name = ""
		text = `{"urgency":"high","category":"outage"}`
	}
	delta := map[string]any{"content": text}
	finish := "stop"
	if name != "" {
		raw, _ := json.Marshal(args)
		delta = map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "call", "type": "function", "function": map[string]any{"name": name, "arguments": string(raw)}}}}
		finish = "tool_calls"
	}
	event, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}})
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", event)
}
func developerTesterEdit(t *testing.T, tester *ui.Tester, label, value string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type(value)
}
func settleDeveloper(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p.poll()
		tester.Frame()
		if p.developer.snapshot.State != "running" && !p.developer.stopping {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("developer controls did not settle", p.developer.snapshot, p.developer.problem)
}

func TestNativeDeveloperAgentShowsActualStepsAndIndependentChecks(t *testing.T) {
	s, _ := fixture(t)
	var calls atomic.Int32
	followUp := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	allowFollowUp := func() { releaseOnce.Do(func() { close(release) }) }
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/selected" || r.Header.Get("Authorization") != "Bearer fixture-agent-key" || !bytes.Contains(data, []byte(`"model":"selected-model"`)) {
			t.Error("agent evaluation did not use the selected route")
		}
		var tool string
		var args map[string]string
		n := calls.Add(1)
		switch n {
		case 1:
			tool, args = "list_directory", map[string]string{"path": "logs"}
		case 2:
			if !bytes.Contains(data, []byte("check-current.jsonl")) {
				t.Error("real list receipt did not reach the agent model")
			}
			close(followUp)
			<-release
			tool, args = "write_file", map[string]string{"path": "out/release.json", "content": `{"config_source":"config/current.json","services":[{"id":"indexer","version":"2.4.1"},{"id":"console","version":"0.9.3"}],"blockers":[{"service":"console","code":"missing_manifest","source":"logs/check-current.jsonl"}]}`}
		}
		delta := map[string]any{"content": "private-agent-reply"}
		finish := "stop"
		if tool != "" {
			raw, _ := json.Marshal(args)
			delta["content"] = "private-agent-preface"
			delta["tool_calls"] = []any{map[string]any{"index": 0, "id": fmt.Sprintf("release-%d", n), "type": "function", "function": map[string]any{"name": tool, "arguments": string(raw)}}}
			finish = "tool_calls"
		}
		event, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}, "usage": map[string]int{"prompt_tokens": 15, "completion_tokens": 8}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", event)
	}))
	defer func() { allowFollowUp(); upstream.Close() }()
	var err error
	s.Developer, err = developer.NewService([]developer.Route{
		{ID: "other", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL + "/other", Model: "other-model"}},
		{ID: "selected", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL + "/selected", Model: "selected-model", APIKey: "fixture-agent-key"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { allowFollowUp(); _ = s.Developer.Close(t.Context()) }()
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1320, 1000)
	if err = workspaceTestWorkbenchMenu(tester, "开发者"); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "Agent evaluation")
	connectionClick(t, tester, "other · other-model")
	connectionClick(t, tester, "selected · selected-model")
	developerTesterEdit(t, tester, "Total call budget", "8")
	connectionClick(t, tester, "Preview developer plan")
	if p.developer.plan.Kind != developer.EvaluateAgent || p.developer.plan.MaxCallsPerTrial != 8 ||
		p.developer.plan.Reports[0].Target.ID != "selected" || calls.Load() != 0 ||
		!tester.HasText("独立验收 · 5 项") || !tester.HasText("当前服务和版本") {
		t.Fatal("agent preview did not expose the selected route, budget and planned checks", p.developer.plan, p.developer.problem)
	}
	connectionClick(t, tester, "Run agent evaluation")
	select {
	case <-followUp:
	case <-time.After(3 * time.Second):
		t.Fatal("agent did not reach the second model request", p.developer.snapshot, p.developer.problem)
	}
	p.pollDeveloper()
	tester.Frame()
	trial := p.developer.snapshot.Report.Trials[0]
	if trial.Status != "running" || trial.Checks[0].Status != "pending" || len(trial.Steps) != 3 ||
		trial.Steps[1].ToolNames["list_directory"] != 1 || trial.Steps[2].Status != "running" ||
		!tester.HasText("实际步骤 · 3") {
		t.Fatal("live agent events or pending checks were lost", trial)
	}
	allowFollowUp()
	settleDeveloper(t, p, tester)
	tester.Frame()
	result := p.developer.snapshot.Report.Reports[0].Results[0]
	// Request hashes and tool receipts can push the last checks below the fold.
	if !developerAgentDetailVisible(tester, "保留原始输入") {
		scrollDeveloperAgentDetails(t, tester, 3000)
	}
	if p.developer.snapshot.State != "completed" || calls.Load() != 3 ||
		p.developer.snapshot.Report.Reports[0].Passed != 1 || !tester.HasText("Agent 评估结果") ||
		!tester.HasText("实际步骤 · 5") || !tester.HasText("独立验收 · 5/5 通过") ||
		!developerAgentDetailVisible(tester, "Agent step 5") || !developerAgentDetailVisible(tester, "保留原始输入") ||
		result.TextBytes != len("private-agent-reply") || result.Usage == nil || result.Usage.InputTokens != 45 || result.Usage.OutputTokens != 24 {
		t.Fatal("agent report did not expose actual steps and verified artifact", p.developer.snapshot, p.developer.problem)
	}
	raw, _ := json.Marshal(p.developer.snapshot.Report)
	for _, value := range []string{upstream.URL, "fixture-agent-key", "private-agent-reply", "private-agent-preface", "missing_manifest"} {
		if bytes.Contains(raw, []byte(value)) {
			t.Fatal("agent report leaked private route or model data")
		}
	}
	sessions, err := s.Store.ListSessions(t.Context(), 100)
	if err != nil || len(sessions) != 0 {
		t.Fatal("agent evaluation created a chat session", sessions, err)
	}
	saveChatScreenshot(t, tester, "result.png")
}

func developerAgentDetailVisible(tester *ui.Tester, label string) bool {
	viewport, ok := tester.Find("Agent steps and artifact checks")
	item, found := tester.Find(label)
	return ok && found && item.W > 0 && item.H > 0 && item.Y >= viewport.Y && item.Y+item.H <= viewport.Y+viewport.H
}

func scrollDeveloperAgentDetails(t *testing.T, tester *ui.Tester, dy float32) {
	t.Helper()
	detail, ok := tester.Find("Agent steps and artifact checks")
	if !ok || detail.W <= 0 || detail.H <= 0 {
		t.Fatal("agent evidence viewport missing", detail)
	}
	tester.Scroll(detail.X+detail.W/2, detail.Y+detail.H/2, 0, dy)
	tester.Frame()
}

func TestNativeDeveloperAgentLongTimelineCanScrollToLastCheck(t *testing.T) {
	trial := developer.TrialTrace{TargetID: "fixture", CaseID: "T06", Trial: 1, Status: "failed",
		Checks: []developer.TrialStep{{Kind: "release_inputs_unchanged", Status: "failed", Finding: "release_inputs_changed"}}}
	for range 40 {
		trial.Steps = append(trial.Steps, developer.TrialStep{Kind: "model_request", Status: "passed", Usage: &wire.Usage{InputTokens: 10, OutputTokens: 5}})
	}
	second := developer.TrialTrace{TargetID: "fixture", CaseID: "T06", Trial: 2, Status: "passed"}
	report := developer.Report{Kind: developer.EvaluateAgent, Trials: []developer.TrialTrace{trial, second}}
	selection := 0
	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		buildDeveloperTrials(c, report, nil, "completed_with_failures", &selection, nil)
	}, 920, 620)
	row, ok := tester.Find("T06 · 发布报告 · 第 2 轮 · 通过")
	if !ok {
		t.Fatal("second trial row is missing")
	}
	tester.ClickAt(row.X+row.W*0.75, row.Y+row.H/2)
	if selection != 2 {
		t.Fatal("clicking the row between the label and the status did not select the trial")
	}
	if err := tester.Click("T06 · 发布报告 · 第 1 轮 · 未通过"); err != nil || selection != 1 {
		t.Fatal("first trial could not be selected again", err)
	}
	for _, width := range []int{920, 560} {
		tester.SetSize(width, 620)
		scrollDeveloperAgentDetails(t, tester, -3000)
		if !developerAgentDetailVisible(tester, "Agent step 1") || developerAgentDetailVisible(tester, "保留原始输入") {
			t.Fatalf("expected the beginning of the long timeline at width %d", width)
		}
		scrollDeveloperAgentDetails(t, tester, 3000)
		if !developerAgentDetailVisible(tester, "Agent step 40") || !developerAgentDetailVisible(tester, "保留原始输入") {
			t.Fatalf("could not scroll to the last step and artifact check at width %d", width)
		}
	}
}

func TestNativeDeveloperOptionsSeparateTestsAndEvaluationWithoutSession(t *testing.T) {
	s, requests := fixture(t)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		data, _ := io.ReadAll(r.Body)
		developerFixtureReply(w, data)
	}))
	defer upstream.Close()
	var err error
	s.Developer, err = developer.NewService([]developer.Route{{ID: "configured", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "fixture"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Developer.Close(t.Context())
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if err = workspaceTestWorkbenchMenu(tester, "开发者"); err != nil {
		t.Fatal(err)
	}
	if p.selected != "" || calls.Load() != 0 || !tester.HasText("Integration tests") || !tester.HasText("Model evaluation") {
		t.Fatal("developer entry requires chat or executed a model")
	}
	developerTesterEdit(t, tester, "Question tool names (comma-separated)", "ask_human")
	if err = tester.Click("Preview developer plan"); err != nil {
		t.Fatal(err)
	}
	if p.developer.plan.Kind != developer.Test || p.developer.plan.TotalPlannedCalls != 5 || len(p.developer.plan.Scores) != 0 || calls.Load() != 0 {
		t.Fatal(p.developer.plan, p.developer.problem)
	}
	tester.Frame()
	if !tester.HasText("计划中的用例") || !tester.HasText("核对单选题") || !tester.HasText("验证工具选择") {
		t.Fatal("cold preview did not show the expected checks")
	}
	connectionClick(t, tester, "编辑配置")
	developerTesterEdit(t, tester, "Total call budget", "4")
	if err = tester.Click("Run integration tests"); err != nil {
		t.Fatal(err)
	}
	if p.developer.planBinding != "" || calls.Load() != 0 {
		t.Fatal("edited plan stayed active or ran", p.developer.problem)
	}
	developerTesterEdit(t, tester, "Total call budget", "32")
	if err = tester.Click("Preview developer plan"); err != nil {
		t.Fatal(err)
	}
	if err = tester.Click("Run integration tests"); err != nil {
		t.Fatal(err)
	}
	settleDeveloper(t, p, tester)
	if p.developer.snapshot.State != "completed" || calls.Load() != 5 || p.developer.snapshot.Report.Reports[0].Passed != 5 || len(p.developer.snapshot.Report.Scores) != 0 {
		t.Fatal(p.developer.snapshot, p.developer.problem, calls.Load())
	}
	tester.Frame()
	if _, visible := tester.Find("Latest developer report JSON"); visible || !tester.HasText("接入测试结果") {
		t.Fatal("the report should lead with the result summary and keep JSON collapsed")
	}
	if !tester.HasText("实际调用  ask_human ×1") || !tester.HasText("核对单选题") {
		t.Fatal("result did not show the observed call and question check")
	}
	if err = tester.Click("Model evaluation"); err != nil {
		t.Fatal(err)
	}
	if err = tester.Click("Preview developer plan"); err != nil {
		t.Fatal(err)
	}
	if p.developer.plan.Kind != developer.Evaluate || p.developer.plan.TotalPlannedCalls != 15 || calls.Load() != 5 {
		t.Fatal(p.developer.plan)
	}
	if err = tester.Click("Run model evaluation"); err != nil {
		t.Fatal(err)
	}
	settleDeveloper(t, p, tester)
	result := p.developer.snapshot.Report
	if len(result.Scores) != 1 || result.Scores[0].WeightedScore == nil || *result.Scores[0].WeightedScore != 100 || result.Scores[0].ConsistentTaskPasses != 5 || calls.Load() != 20 {
		t.Fatal(result, p.developer.problem, calls.Load())
	}
	other := NewNativePage(s)
	other.openDeveloper()
	if other.developer.snapshot.ID != p.developer.snapshot.ID || other.developer.snapshot.Report.Kind != developer.Evaluate || calls.Load() != 20 {
		t.Fatal("second observer lost result or started work")
	}
	sessions, err := s.Store.ListSessions(t.Context(), 100)
	if err != nil || len(sessions) != 0 || s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("developer run created a chat task", sessions, err)
	}
}
func TestNativeDeveloperStopFromAnotherWindowCancelsActualRequest(t *testing.T) {
	s, _ := fixture(t)
	entered, closed := make(chan struct{}, 1), make(chan struct{}, 1)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		entered <- struct{}{}
		select {
		case <-r.Context().Done():
			closed <- struct{}{}
		case <-release:
		}
	}))
	defer func() { close(release); upstream.Close() }()
	var err error
	s.Developer, err = developer.NewService([]developer.Route{{ID: "configured", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "fixture"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Developer.Close(t.Context())
	first := NewNativePage(s)
	first.openDeveloper()
	first.planDeveloper()
	first.runDeveloper()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("no actual request")
	}
	other := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(other), 1240, 850)
	if err = workspaceTestWorkbenchMenu(tester, "开发者"); err != nil {
		t.Fatal(err)
	}
	if other.developer.snapshot.State != "running" {
		t.Fatal(other.developer.snapshot)
	}
	if err = tester.Click("Stop developer run"); err != nil {
		t.Fatal(err)
	}
	settleDeveloper(t, other, tester)
	first.poll()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop retained HTTP request")
	}
	if first.developer.snapshot.State != "canceled" || other.developer.snapshot.StartedCalls != 1 || first.developer.snapshot.Report.Reports[0].AttemptedCalls != 1 {
		t.Fatal(first.developer.snapshot)
	}
}

func TestNativeSavedConnectionBecomesDeveloperTargetAndDisableInvalidatesPreview(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		data, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/chat" || r.Header.Get("Authorization") != "Bearer synthetic-ui-key" || !bytes.Contains(data, []byte(`"model":"exact-ui-model"`)) {
			t.Error("saved UI connection did not bind actual inference")
		}
		developerFixtureReply(w, data)
	}))
	defer upstream.Close()
	a, err := bootstrap.Open(t.Context(), bootstrap.Config{OpenStores: bootstrap.LocalStores, DataDirectory: filepath.Join(t.TempDir(), "private"), Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(context.Background())
	p := NewNativePage(a.Service)
	tester := openConnectionTestPage(t, p, 1240, 850)
	startOpenAIConnection(t, tester)
	connectionClick(t, tester, "Connection details")
	connectionClick(t, tester, "Connection protocol")
	connectionClick(t, tester, "OpenAI Chat Completions")
	connectionType(t, tester, "Edit 完整请求地址", upstream.URL+"/chat")
	connectionType(t, tester, "Edit 模型目录地址（可选，同源）", upstream.URL+"/models")
	connectionClick(t, tester, "Finish connection options")
	connectionType(t, tester, "Edit API Key", "synthetic-ui-key")
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "exact-ui-model")
	tester.Key(0, ui.KeyEnter)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if len(a.Service.Developer.Targets()) != 1 || calls.Load() != 0 {
		t.Fatal("saved native controls did not publish a cold developer target", p.connections.problem)
	}
	p.openDeveloper()
	tester.Frame()
	developerTesterEdit(t, tester, "Question tool names (comma-separated)", "ask_human")
	if err = tester.Click("Preview developer plan"); err != nil || calls.Load() != 0 {
		t.Fatal("cold preview failed or executed", err)
	}
	if err = tester.Click("Run integration tests"); err != nil {
		t.Fatal(err)
	}
	settleDeveloper(t, p, tester)
	if p.developer.snapshot.State != "completed" || p.developer.snapshot.Report.Reports[0].Passed != 5 || calls.Load() != 5 {
		t.Fatal("saved UI connection did not complete real fixture inference", p.developer.snapshot, p.developer.problem)
	}
	if err = tester.Click("Preview developer plan"); err != nil || p.developer.planBinding == "" {
		t.Fatal("preview was not bound", err)
	}
	other := NewNativePage(a.Service)
	otherTester := openConnectionTestPage(t, other, 1240, 850)
	connectionClick(t, otherTester, "Connection access details")
	connectionClick(t, otherTester, "Toggle connection enabled")
	settleConnections(t, other, otherTester)
	p.pollDeveloper()
	tester.Frame()
	if p.developer.planBinding != "" || len(p.developer.targets) != 0 || !tester.HasText("接入测试结果") || calls.Load() != 5 {
		t.Fatal("cross-window disable kept an executable preview/selection or hid completed evidence")
	}
	connectionClick(t, tester, "完整报告（JSON）")
	if _, visible := tester.Find("Latest developer report JSON"); !visible {
		t.Fatal("completed report details were lost when the route was disabled")
	}
	sessions, err := a.Store.ListSessions(t.Context(), 100)
	if err != nil || len(sessions) != 0 {
		t.Fatal("developer UI created a chat session", err)
	}
}

type blockedDeveloperTargetSource struct {
	entered, canceled, release chan struct{}
	disabled                   atomic.Bool
}

func (s *blockedDeveloperTargetSource) Targets() []eval.Target {
	if s.disabled.Load() {
		return nil
	}
	return []eval.Target{{ID: "saved-revision", Protocol: "openai_chat", Model: "fixture"}}
}
func (s *blockedDeveloperTargetSource) Resolve(ctx context.Context, _ []eval.Target) ([]developer.Route, error) {
	close(s.entered)
	<-ctx.Done()
	close(s.canceled)
	<-s.release
	return nil, ctx.Err()
}

func TestNativeDeveloperStopRemainsReachableDuringBlockedDynamicResolution(t *testing.T) {
	s, requests := fixture(t)
	source := &blockedDeveloperTargetSource{entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(source.release) }) }
	defer release()
	var err error
	s.Developer, err = developer.NewServiceWithSource(nil, source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { release(); _ = s.Developer.Close(context.Background()) }()
	p := NewNativePage(s)
	p.openDeveloper()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if err = tester.Click("Preview developer plan"); err != nil {
		t.Fatal(err)
	}
	clicked := make(chan error, 1)
	go func() { clicked <- tester.Click("Run integration tests") }()
	select {
	case err = <-clicked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run blocked the native UI during route resolution")
	}
	select {
	case <-source.entered:
	case <-time.After(time.Second):
		t.Fatal("route resolution did not enter its actual owner")
	}
	source.disabled.Store(true)
	p.pollDeveloper()
	tester.Frame()
	if err = tester.Click("Stop developer run"); err != nil {
		t.Fatal("Stop was hidden after the selected target disappeared", err)
	}
	select {
	case <-source.canceled:
	case <-time.After(time.Second):
		t.Fatal("native Stop did not cancel blocked resolution")
	}
	p.pollDeveloper()
	tester.Frame()
	if !p.developer.stopping || p.developer.snapshot.State != "running" {
		t.Fatal("UI reported unjoined resolution complete")
	}
	release()
	settleDeveloper(t, p, tester)
	if p.developer.snapshot.State != "canceled" || p.developer.snapshot.StartedCalls != 0 || len(requests) != 0 {
		t.Fatal("canceled resolution issued inference or lost terminal state", p.developer.snapshot)
	}
}
