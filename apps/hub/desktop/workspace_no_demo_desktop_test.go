// INPUT: A connections-only product service (no built-in route), zero saved Connections and a session saved against the retired demo route
// OUTPUT: Add-connection action with Send disabled, a contextual reason for retired demo routes, and a truthful Gateway page
// POS: [L7 Hub UI test] Proves the shipped product never offers or fakes a model and never silently retargets old sessions
//go:build desktop

package hubdesktop

import (
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func connectionsOnlyFixture(t *testing.T) (*product.HubService, hub.Session) {
	t.Helper()
	s, _ := connectionsFixture(t)
	demo := hub.Target{EngineID: "alva", ModelID: "local-demo", ProviderID: "local", AccountSource: "local-fixture", BillingRoute: "no-billing"}
	s.DefaultTarget = demo
	old, err := s.Create(t.Context(), "旧演示会话", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Demo, s.Targets, s.DefaultTarget = false, nil, hub.UnconfiguredTarget()
	return s, old
}

func TestNewTaskWithoutConnectionsGuidesToAddOneAndDisablesSend(t *testing.T) {
	s, _ := connectionsOnlyFixture(t)
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.model.Draft = "你好"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.Frame()
	if !tester.HasText("添加模型连接") || tester.HasText("还没有可用的模型") || tester.HasText("演示模式") {
		t.Fatal("first-connection action missing or duplicated by a notice", tester.Texts())
	}
	if problem := p.workspaceComposerSendProblem(); !strings.Contains(problem, "添加模型连接") {
		t.Fatal("send is not blocked with the reason:", problem)
	}
	saveMCPNoticeScreenshot(t, tester, "no-connections-new-task.png")
	if err := tester.Click("Add model connection"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if p.pane != "connections" || p.connections.mode != "sources" {
		t.Fatal("button did not open the add-connection flow", p.pane, p.connections.mode)
	}
}

func TestOldDemoSessionAsksForAModelWithoutRetargeting(t *testing.T) {
	s, old := connectionsOnlyFixture(t)
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.selected = old.ID
	var err error
	if p.detail, err = s.Store.Detail(t.Context(), old.ID); err != nil {
		t.Fatal(err)
	}
	p.applyDetail()
	p.model.Draft = "继续"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.Frame()
	waitWorkspace(t, p, tester, func() bool { return p.sessionModelOptions.ready })
	const hint = "选择模型或本机 Agent"
	model, ok := tester.Find("Agent and model")
	if !ok || !tester.HasText("本地演示") || tester.HasText("local-fixture") {
		t.Fatal("expected a compact demo model selector", tester.Texts())
	}
	if button, found := tester.Access("Agent and model"); !found || button.Value != "本地演示" || button.Description != hint {
		t.Fatal("model selector should announce its selection and action", button)
	}
	tester.Move(model.X+model.W/2, model.Y+model.H/2)
	tester.Advance(time.Second)
	if !tester.HasText(hint) {
		t.Fatal("model selector should show a one-line action on hover", tester.Texts())
	}
	tester.Move(0, 0)
	tester.Advance(time.Second)
	const notice = "该会话使用的演示模型已移除，请选择一个模型。"
	if problem := p.workspaceComposerSendProblem(); problem != notice {
		t.Fatal("removed demo lost its send gate:", problem, tester.Texts())
	}
	assertWorkspaceSendHint(t, tester, notice)
	saveMCPNoticeScreenshot(t, tester, "old-demo-session.png")
	detail, err := s.Store.Detail(t.Context(), old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if branch, _ := product.ActiveBranch(detail); !hub.IsDemoTarget(branch.Target) {
		t.Fatal("opening the session silently retargeted it", branch.Target)
	}
}

func TestGatewayWithoutRouteSaysNotOpen(t *testing.T) {
	s, _ := connectionsOnlyFixture(t)
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.pane = "gateway"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.Frame()
	if !tester.HasText("Gateway 暂未开放。") {
		t.Fatal(tester.Texts())
	}
}
