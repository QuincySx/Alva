// INPUT: Native developer controls, an actual local provider route and explicit report paths.
// OUTPUT: End-to-end audit setup, live guidance, exact artifact capture, report history and optional review screenshots.
// POS: [L7 Hub UI tests] Drives the normal desktop entry with local inference and compares verified reports offline.
//go:build desktop

package hubdesktop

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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestNativeDeveloperAgentAuditCanGuideSaveAndCompare(t *testing.T) {
	service, _ := fixture(t)
	const preset = "Read the active configuration carefully."
	const guidance = "Check the current blocker before finalizing."
	const draft = "This is an unsent draft."
	const firstArtifact = "{}"
	const finalArtifact = `{"config_source":"config/current.json","services":[{"id":"indexer","version":"2.4.1"},{"id":"console","version":"0.9.3"}],"blockers":[{"service":"console","code":"missing_manifest","source":"logs/check-current.jsonl"}]}`
	var calls atomic.Int32
	secondRequest, release := make(chan struct{}), make(chan struct{})
	allowSecondReply := sync.OnceFunc(func() { close(release) })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n := calls.Add(1)
		if !bytes.Contains(body, []byte(preset)) || bytes.Contains(body, []byte(draft)) || bytes.Contains(body, []byte(guidance)) != (n == 3 || n == 4) {
			t.Errorf("request %d carried different operator messages", n)
		}
		if n == 2 {
			close(secondRequest)
			<-release
		}
		tool := ""
		var args map[string]string
		switch (n-1)%4 + 1 {
		case 1:
			tool, args = "list_directory", map[string]string{"path": "logs"}
		case 2:
			tool, args = "write_file", map[string]string{"path": "out/release.json", "content": firstArtifact}
		case 3:
			content := finalArtifact
			if n > 4 {
				content += "\n"
			}
			tool, args = "write_file", map[string]string{"path": "out/release.json", "content": content}
		}
		delta := map[string]any{"content": "Finished."}
		finish := "stop"
		if tool != "" {
			raw, _ := json.Marshal(args)
			delta["tool_calls"] = []any{map[string]any{"index": 0, "id": fmt.Sprintf("audit-%d", n), "type": "function", "function": map[string]string{"name": tool, "arguments": string(raw)}}}
			finish = "tool_calls"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		event, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", event)
	}))
	defer func() { allowSecondReply(); upstream.Close() }()
	var err error
	service.Developer, err = developer.NewService([]developer.Route{{ID: "fixture", Protocol: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: upstream.URL, Model: "release-model"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { allowSecondReply(); _ = service.Developer.Close(t.Context()) }()
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1380, 1050)
	if err = workspaceTestWorkbenchMenu(tester, "开发者"); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "Agent evaluation")
	developerTesterEdit(t, tester, "Total call budget", "8")
	connectionClick(t, tester, "启用 Agent 评估审计")
	developerTesterEdit(t, tester, "预置补充消息", preset)
	saveChatScreenshot(t, tester, "audit-01-config.png")
	connectionClick(t, tester, "Preview developer plan")
	if p.developer.plan.Audit == nil || len(p.developer.plan.Audit.Guidance) != 1 || p.developer.plan.Audit.Guidance[0] != preset || calls.Load() != 0 || !tester.HasText("初始用户任务") {
		t.Fatal("audit preview did not stay cold or show the initial task", p.developer.plan, p.developer.problem)
	}
	connectionClick(t, tester, "初始环境与评估条件")
	if !tester.HasText("config/current.json · SHA-256") || !tester.HasText(p.developer.plan.Audit.BaselineSHA256) || !tester.HasText(preset) {
		t.Fatal("audit baseline did not expose input identity or preset text")
	}
	saveChatScreenshot(t, tester, "audit-02-preview.png")
	connectionClick(t, tester, "Run agent evaluation")
	select {
	case <-secondRequest:
	case <-time.After(3 * time.Second):
		t.Fatal("audit evaluation did not reach its second request", p.developer.problem)
	}
	p.pollDeveloper()
	tester.Frame()
	connectionClick(t, tester, "补充当前轮次")
	if !tester.HasText("补充消息 · release-model · fixture · T06 · 第 1 轮") {
		t.Fatal("live guidance did not identify the bound trial")
	}
	developerTesterEdit(t, tester, "给当前轮次的补充消息", guidance)
	connectionClick(t, tester, "提交补充消息")
	if !tester.HasText("最新消息 · 等待送达") {
		t.Fatal("queued guidance was not represented as waiting for delivery")
	}
	saveChatScreenshot(t, tester, "audit-03-live.png")
	developerTesterEdit(t, tester, "给当前轮次的补充消息", draft)
	allowSecondReply()
	settleDeveloper(t, p, tester)
	if p.developer.audit.guide.text != draft || !tester.HasText("此轮已结束") {
		t.Fatal("ending a trial silently changed its unsent local draft")
	}
	connectionClick(t, tester, "关闭消息输入")
	audit := p.developer.snapshot.Report.Trials[0].Audit
	wantDigest := fmt.Sprintf("%x", sha256.Sum256([]byte(finalArtifact)))
	if p.developer.snapshot.State != "completed" || audit == nil || audit.Artifact == nil || audit.Artifact.SHA256 != wantDigest || audit.FirstArtifact == nil || string(audit.FirstArtifact.Data) != firstArtifact || !tester.HasText(wantDigest) || !tester.HasText("最新消息 · 已送达第 3 次请求") {
		t.Fatal("result did not display the real artifact and actual guidance delivery", p.developer.snapshot)
	}
	workbench := &p.developer.workbench
	workbenchPath := filepath.Join(t.TempDir(), "T06.html")
	var openedPath string
	workbench.choose = func(mygo.SaveDialogOptions) (string, error) { return workbenchPath, nil }
	workbench.open = func(path string) error { openedPath = path; return nil }
	tester.Frame()
	connectionClick(t, tester, "导出本轮审计到 HTML 工作台…")
	settleDeveloperAuditFile(t, p, tester, func() bool { return workbench.busy })
	html, err := os.ReadFile(workbenchPath)
	if err != nil || workbench.failed || openedPath != workbenchPath || !bytes.Contains(html, []byte(guidance)) ||
		bytes.Contains(html, []byte(upstream.URL)) || bytes.Contains(html, []byte(draft)) || calls.Load() != 4 {
		t.Fatal("current audit did not export into the standalone workbench", workbench.status, openedPath, err)
	}
	connectionClick(t, tester, "最终交付物 · out/release.json")
	connectionClick(t, tester, "复制交付物原文")
	if tester.Clipboard() != finalArtifact {
		t.Fatal("artifact copy did not preserve the exact bytes")
	}
	connectionClick(t, tester, "补充消息 · 2 条")
	if !tester.HasText("预置 · 已送达第 1 次请求") || !tester.HasText("运行中补充 · 已送达第 3 次请求") || !tester.HasText(guidance) {
		t.Fatal("audit evidence did not show actual guidance receipts")
	}
	saveChatScreenshot(t, tester, "audit-04-result.png")
	firstPath := filepath.Join(t.TempDir(), "first.json")
	connectionClick(t, tester, "保存审计报告")
	developerTesterEdit(t, tester, "审计报告保存路径", firstPath)
	connectionClick(t, tester, "保存到此路径")
	settleDeveloperAuditFile(t, p, tester, func() bool { return p.developer.audit.saving })
	if !tester.HasText("已保存到") {
		t.Fatal("save did not report success", p.developer.audit.saveProblem)
	}
	loaded, err := developer.LoadAuditReport(firstPath)
	if err != nil || loaded.Trials[0].Audit.Artifact.SHA256 != wantDigest {
		t.Fatal("saved report did not contain the displayed evidence", err)
	}
	connectionClick(t, tester, "Preview developer plan")
	connectionClick(t, tester, "Run agent evaluation")
	settleDeveloper(t, p, tester)
	if calls.Load() != 8 || p.developer.snapshot.State != "completed" {
		t.Fatal("second run did not complete independently", calls.Load(), p.developer.snapshot.State)
	}
	connectionClick(t, tester, "历史对照")
	loadDeveloperAuditSide(t, p, tester, 0, firstPath)
	connectionClick(t, tester, "将本轮结果用于右侧")
	if !tester.HasText("任务一致") || !tester.HasText("初始环境与执行约束一致") || !tester.HasText("补充消息或送达时点有变化") || !tester.HasText("交付物字节有变化") || !tester.HasText("首次交付物字节一致") {
		t.Fatal("history did not display the actual controlled conditions and evidence differences", p.developer.audit.comparisonProblem)
	}
	if !tester.HasText(guidance) || !tester.HasText("补充消息 · 2 条 · 已送达第 3 次请求") {
		t.Fatal("history did not place the recorded guidance beside its delivery status")
	}
	connectionClick(t, tester, "复制左侧交付物原文")
	if tester.Clipboard() != finalArtifact {
		t.Fatal("left view did not show the loaded original")
	}
	connectionClick(t, tester, "复制右侧交付物原文")
	if tester.Clipboard() != finalArtifact+"\n" {
		t.Fatal("right view did not show the byte-distinct completed original")
	}
	saveChatScreenshot(t, tester, "audit-05-comparison.png")
	connectionClick(t, tester, "返回 Agent 评估")
	connectionClick(t, tester, "历史对照")
	if p.developer.audit.history[0].path != firstPath || !tester.HasText("交付物字节有变化") {
		t.Fatal("opening and closing the history page cleared the user's selected reports")
	}
}

func settleDeveloperAuditFile(t *testing.T, p *NativePage, tester *ui.Tester, busy func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for busy() {
		select {
		case apply := <-p.updates:
			apply()
			tester.Frame()
		case <-deadline:
			t.Fatal("audit file operation did not finish")
		}
	}
}

func loadDeveloperAuditSide(t *testing.T, p *NativePage, tester *ui.Tester, side int, path string) {
	t.Helper()
	label := []string{"左侧", "右侧"}[side]
	developerTesterEdit(t, tester, label+"报告路径", path)
	connectionClick(t, tester, "加载"+label+"报告")
	slot := &p.developer.audit.history[side]
	settleDeveloperAuditFile(t, p, tester, func() bool { return slot.loading })
	if slot.report == nil {
		t.Fatal("audit report did not load", slot.problem)
	}
}

func TestNativeDeveloperAgentAuditReviewSavedReports(t *testing.T) {
	left, right := os.Getenv("ALVA_AUDIT_REVIEW_LEFT"), os.Getenv("ALVA_AUDIT_REVIEW_RIGHT")
	if left == "" || right == "" {
		t.Skip("requires two explicitly selected reports for screenshot review")
	}
	service, _ := fixture(t)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1380, 1180)
	if err := workspaceTestWorkbenchMenu(tester, "开发者"); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "Agent evaluation")
	connectionClick(t, tester, "历史对照")
	loadDeveloperAuditSide(t, p, tester, 0, left)
	loadDeveloperAuditSide(t, p, tester, 1, right)
	if p.developer.audit.comparison == nil {
		t.Fatal("review reports did not compare", p.developer.audit.comparisonProblem)
	}
	saveChatScreenshot(t, tester, "audit-06-recorded-comparison.png")
	viewport, found := tester.Find("审计报告历史对照")
	deliverables, hasDeliverables := tester.Find("轮次与交付物")
	if !found || !hasDeliverables {
		t.Fatal("history comparison is missing its deliverable section")
	}
	tester.Scroll(viewport.X+viewport.W-theme.Space2, viewport.Y+viewport.H/3, 0, deliverables.Y-viewport.Y-theme.Space3)
	tester.Frame()
	for _, outcome := range []*developer.AuditTrialOutcome{p.developer.audit.comparison.Trials[0].Left, p.developer.audit.comparison.Trials[0].Right} {
		if outcome == nil || len(outcome.Guidance) == 0 {
			continue
		}
		latest := outcome.Guidance[len(outcome.Guidance)-1]
		for _, label := range []string{latest.Text, fmt.Sprintf("补充消息 · %d 条 · %s", len(outcome.Guidance), developerAuditGuidanceStatus(latest))} {
			row, visible := tester.Find(label)
			if !visible || row.Y < viewport.Y || row.Y+row.H > viewport.Y+viewport.H {
				t.Fatalf("report guidance evidence is outside the review viewport: %q", label)
			}
		}
	}
	saveChatScreenshot(t, tester, "audit-07-recorded-artifacts.png")
}
