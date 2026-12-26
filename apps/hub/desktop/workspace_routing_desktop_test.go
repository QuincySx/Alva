//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceAdvancedRoutingRejectsStaleFallbackAndRetainsHistory(t *testing.T) {
	s, _ := connectionsFixture(t)
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "history account", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: "retained-model", Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Create(t.Context(), "retained route", "")
	if err != nil {
		t.Fatal(err)
	}
	target := entry.Target(entry.Models[0])
	branch, err := s.SwitchTarget(t.Context(), session.ID, target, "configured")
	if err != nil {
		t.Fatal(err)
	}
	other := s.DefaultTarget
	other.EngineID = "other-engine" // the retained branch is the connection's engine branch
	if _, err = s.Store.Switch(t.Context(), session.ID, other, "return"); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.selected = session.ID
	p.pane = "routing"
	p.detail, err = s.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if _, err = s.Connections.SetEnabled(t.Context(), entry.ID, entry.Revision, false); err != nil {
		t.Fatal(err)
	}
	// Exercise a click handler captured before the shared connection revision
	// changed; a fresh Build already removes the unavailable route from its list.
	p.setFallback(&target)
	waitWorkspace(t, p, tester, func() bool { return !p.busy })
	detail, err := s.Store.Detail(t.Context(), session.ID)
	if err != nil || len(detail.Fallback) != 0 || p.problem == "" {
		t.Fatal("advanced fallback accepted a stale route", detail.Fallback, p.problem, err)
	}
	if err = tester.Click("Use " + target.EngineID + " · " + target.ModelID); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.busy && p.detail.Session.ActiveBranchID == branch.ID })
	if p.workspaceTargetProblem() == "" || s.Runtime.HasActive() {
		t.Fatal("history selection granted execution on a disabled connection")
	}
}

func TestConversationMenuReturnsToMessagesFromRouting(t *testing.T) {
	for _, origin := range []string{"conversation", "trace"} {
		t.Run(origin, func(t *testing.T) {
			p, _, _ := transcriptPageFixture(t, false, false)
			session := p.selected
			p.model.Draft = "继续这条草稿"
			tester := ui.NewTester(workspaceStaticView(p), 960, 680)
			if origin == "trace" {
				connectionClick(t, tester, "Show execution trace")
				settleTrace(t, tester, p)
			}
			if err := workspaceTestMenu(tester, "路由与故障切换"); err != nil {
				t.Fatal(err)
			}
			if !tester.HasText("执行路由") {
				t.Fatal("routing page did not open")
			}
			if err := workspaceTestMenu(tester, "对话"); err != nil {
				t.Fatal(err)
			}
			if _, ok := tester.Find("Conversation transcript"); !ok || !tester.HasText("User paragraph") {
				t.Fatal("conversation menu did not return to the messages", p.pane, p.trace.active)
			}
			if p.selected != session || p.model.Draft != "继续这条草稿" {
				t.Fatal("return changed the task or its unsent draft")
			}
		})
	}
}

func TestInspectorRecordsOwnThePageUntilDetailsAreRequested(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	tester := ui.NewTester(workspaceStaticView(p), 960, 680)
	p.openInspector()
	settlePage(t, tester, p)
	list, ok := tester.Find("执行记录列表")
	if !ok || list.H <= 180 || len(p.inspectPage.Entries) < 5 {
		t.Fatal("records did not get the main reading area", list, p.problem)
	}
	for _, name := range []string{"记录原文内容", "导出快照全部记录", "原生会话 · " + p.inspectPage.NativeID} {
		if _, ok := tester.Find(name); ok {
			t.Fatalf("unsolicited inspector detail %q", name)
		}
	}
	connectionClick(t, tester, "来源")
	if !tester.HasText("原生会话 · " + p.inspectPage.NativeID) {
		t.Fatal("source did not disclose the current native session")
	}
	connectionClick(t, tester, "导出")
	if tester.HasText("原生会话 · " + p.inspectPage.NativeID) {
		t.Fatal("source stayed open under export")
	}
	connectionClick(t, tester, "导出快照全部记录")
	settlePage(t, tester, p)
	if _, ok := tester.Find("导出回执"); !ok || p.inspectExportPath == "" {
		t.Fatal("the actual export receipt is missing", p.problem)
	}
	connectionClick(t, tester, "导出")
	connectionClick(t, tester, "工具")
	if p.inspectGroup != "Tools" || tester.HasText("model_intent") {
		t.Fatal("tool filter did not take effect")
	}
	connectionClick(t, tester, "全部")
	entry := p.inspectPage.Entries[0]
	connectionClick(t, tester, fmt.Sprintf("记录 %d · %s", entry.Sequence, entry.Summary))
	if _, ok := tester.Find("诊断记录详情"); !ok || p.inspectURI != entry.Value.URI || p.inspectText.Text != "" {
		t.Fatal("selecting metadata should not fetch or display raw JSON")
	}
	connectionClick(t, tester, "查看原始内容")
	settlePage(t, tester, p)
	if _, ok := tester.Find("记录原文内容"); !ok || p.inspectText.Text == "" || !strings.Contains(inspectorDisplayText(p.inspectText.Text, true), "\n  ") {
		t.Fatal("selected record did not open its bounded original", p.problem)
	}
	saveChatScreenshot(t, tester, "diagnostic-record.png")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if _, ok := tester.Find("记录原文内容"); ok || p.pane != "inspector" || p.inspectURI != "" {
		t.Fatal("Escape did not return to the same list", p.pane)
	}
}
func TestInspectorPageCannotRetainAnotherPagesOriginal(t *testing.T) {
	seed := newTraceSeed(t)
	for range 3 {
		seed.turn(t, 2, "", false)
	}
	p, tester := seed.page(t)
	p.openInspector()
	settlePage(t, tester, p)
	connectionClick(t, tester, "下一页")
	settlePage(t, tester, p)
	entry := p.inspectPage.Entries[0]
	p.inspectURI = entry.Value.URI
	p.readInspector(entry.Value.URI, 0)
	settlePage(t, tester, p)
	if p.inspectText.URI != entry.Value.URI {
		t.Fatal("fixture did not read the later page", p.problem)
	}
	// Reopening diagnostics starts at the first page even when a detail was open.
	p.openInspector()
	settlePage(t, tester, p)
	if p.inspectCursor != 0 || p.inspectURI != "" || p.inspectText.Text != "" || tester.HasText(fmt.Sprintf("记录 #%d", entry.Sequence)) {
		t.Fatal("another page's original survived navigation")
	}
	if got := inspectorDisplayText(`{"a":3`, false); got != `{"a":3` {
		t.Fatal("fragment was rewritten", got)
	}
}

func TestWorkspaceTransferChangesBranchWithoutSending(t *testing.T) {
	s, _ := connectionsFixture(t)
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "handoff", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: "handoff-model", Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Create(t.Context(), "handoff", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := s.DefaultTarget
	other.EngineID = "other-engine"
	before, err := s.Store.Switch(t.Context(), session.ID, other, "prior agent")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	target := entry.Target(entry.Models[0])
	tester := workspaceShellTester(p, 1240, 850)
	p.selectSession(session.ID)
	waitWorkspace(t, p, tester, func() bool { return !p.busy && !p.polling && p.workspaceSessionModelOptionsProblem() == "" })
	p.model.Draft = "保留草稿"
	connectionClick(t, tester, "Current conversation actions")
	if err := tester.ChooseMenuItem("交接给智能体"); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "Use "+target.EngineID+" · "+target.ModelID)
	waitWorkspace(t, p, tester, func() bool {
		return !p.busy && !p.polling && hub.RouteKey(p.workspaceComposerTarget()) == hub.RouteKey(target)
	})
	if p.detail.Session.ActiveBranchID == before.ID || p.selected != session.ID || p.model.Draft != "保留草稿" || s.Runtime.HasActive() {
		t.Fatal("handoff changed session, submitted or dropped draft")
	}
}
