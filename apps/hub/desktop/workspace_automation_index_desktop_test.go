//go:build desktop

package hubdesktop

import (
	"context"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

type workspaceAutomationIndexReadStore struct {
	product.ServiceStore
	port hub.AutomationBrowseStore
	gate *workspaceNavigationReadGate
}

func (s *workspaceAutomationIndexReadStore) ListAutomationIndex(ctx context.Context) ([]hub.Automation, error) {
	if err := s.gate.read(ctx); err != nil {
		return nil, err
	}
	return s.port.ListAutomationIndex(ctx)
}

func TestWorkspaceAutomationEmptyStateWaitsForResults(t *testing.T) {
	s, _ := fixture(t)
	gate := newWorkspaceNavigationReadGate(t)
	s.Store = &workspaceAutomationIndexReadStore{ServiceStore: s.Store, port: s.Store.(hub.AutomationBrowseStore), gate: gate}
	p := NewNativePage(s)
	p.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	gate.block.Store(true)
	connectionClick(t, tester, "Switch to 自动化值守")
	awaitWorkspaceRead(t, gate)
	tester.Frame()
	if tester.HasText("暂无定时任务") || tester.HasText("还没有自动化") {
		t.Error("loading displayed an empty task list")
	}
	gate.unblock()
	awaitWorkspaceBoundary(t, tester, func() bool { return !p.workspaceAutomationIndex.loading })
	if !tester.HasText("暂无定时任务") || !tester.HasText("还没有自动化") {
		t.Fatal("confirmed empty task list was not shown", tester.Texts())
	}
	gate.fail.Store(true)
	connectionClick(t, tester, "Refresh automation index")
	awaitWorkspaceBoundary(t, tester, func() bool { return !p.workspaceAutomationIndex.loading })
	if tester.HasText("暂无定时任务") || tester.HasText("还没有自动化") || !tester.HasText("fixture navigation read failed") {
		t.Error("failed read was presented as an empty list")
	}
}

func TestWorkspaceAutomationIndexSettlesWhileSettingsAreVisible(t *testing.T) {
	s, _ := fixture(t)
	gate := newWorkspaceNavigationReadGate(t)
	s.Store = &workspaceAutomationIndexReadStore{ServiceStore: s.Store, port: s.Store.(hub.AutomationBrowseStore), gate: gate}
	p := NewNativePage(s)
	p.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	gate.block.Store(true)
	p.openWorkspaceAutomations()
	awaitWorkspaceRead(t, gate)
	p.openWorkspaceSettingsCategory("general")
	gate.unblock()
	awaitWorkspaceBoundary(t, tester, func() bool { return !p.workspaceAutomationIndex.loading })
	if p.pane != "preferences" || p.workspaceAutomationIndex.problem != "" {
		t.Fatal("hidden index changed navigation or failed to settle", p.pane, p.workspaceAutomationIndex.problem)
	}
	p.setPane("")
	tester.Frame()
	if p.pane != "automation-index" || !tester.HasText("还没有自动化") {
		t.Fatal("return did not show the settled real index", p.pane, tester.Texts())
	}
}

func TestWorkspaceAutomationIndexUsesRealPausedPlansFromHome(t *testing.T) {
	s, requests := fixture(t)
	owner, err := s.Create(t.Context(), "自动化所属任务", "")
	if err != nil {
		t.Fatal(err)
	}
	store := s.Store.(hub.AutomationStore)
	plan, err := store.CreateAutomation(t.Context(), owner.ID, hub.AutomationDraft{Title: "真实暂停计划", Prompt: "must remain paused", IntervalMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	if err := tester.Click("Switch to 自动化值守"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for p.workspaceAutomationIndex.loading && time.Now().Before(deadline) {
		tester.Frame()
		time.Sleep(time.Millisecond)
	}
	tester.Frame()
	if p.pane != "automation-index" || len(p.workspaceAutomationIndex.items) != 1 || !tester.HasText(plan.Title) || !tester.HasText("已暂停") {
		t.Fatal("home did not show the real all-owner index", p.workspaceAutomationIndex.problem, tester.Texts())
	}
	if err := tester.Click("Manage automation " + plan.ID); err != nil {
		t.Fatal(err)
	}
	settleWorkspaceNavigation(t, p, tester)
	if p.pane != "workspace-scope" || p.settingsScope.destination != "automation" || p.settingsScope.candidate.ID != owner.ID || p.selected != "" {
		t.Fatal("index did not cold verify its exact owner for explicit selection", p.settingsScope)
	}
	connectionClick(t, tester, "Select scope session "+owner.ID)
	settleWorkspaceNavigation(t, p, tester)
	connectionClick(t, tester, "Open selected scope")
	settlePage(t, tester, p)
	connectionClick(t, tester, "返回任务选择")
	tester.Frame()
	if p.pane != "workspace-scope" || !p.workspaceScopeReady() || !tester.Focused("Open selected scope") {
		t.Fatal("return did not restore the task chooser and its selected owner", p.pane, p.settingsScope)
	}

	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("browsing automation started an engine")
	}
	stored, err := store.Automation(t.Context(), owner.ID, plan.ID)
	if err != nil || stored.Enabled || stored.RunningTurnID != "" || stored.Revision != plan.Revision {
		t.Fatal("index changed execution facts", stored, err)
	}
}

func automationIndexOwners(t *testing.T) (*NativePage, *ui.Tester, hub.Automation, hub.Automation) {
	t.Helper()
	s, requests := fixture(t)
	planFor := func(title string) hub.Automation {
		t.Helper()
		owner, err := s.Create(t.Context(), title, "")
		if err != nil {
			t.Fatal(err)
		}
		plan, err := s.Automations.Store.CreateAutomation(t.Context(), owner.ID, hub.AutomationDraft{Title: title + " 计划", Prompt: title + " 执行指令", IntervalMinutes: 15})
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	a, b := planFor("甲"), planFor("乙")
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Switch to 自动化值守")
	awaitWorkspaceBoundary(t, tester, func() bool { return !p.workspaceAutomationIndex.loading })
	t.Cleanup(func() {
		if s.Runtime.HasActive() || len(requests) != 0 {
			t.Error("editing a schedule executed a model")
		}
	})
	return p, tester, a, b
}

func chooseAutomationOwner(t *testing.T, p *NativePage, tester *ui.Tester, action string, plan hub.Automation) {
	t.Helper()
	if p.pane == "automations" {
		connectionClick(t, tester, "返回任务选择")
		connectionClick(t, tester, "Cancel scope selection")
		awaitWorkspaceBoundary(t, tester, func() bool { return !p.workspaceAutomationIndex.loading })
	}
	connectionClick(t, tester, action)
	settleWorkspaceNavigation(t, p, tester)
	if p.pane != "workspace-scope" || p.workspaceScopeReady() {
		t.Fatal("automation entry bypassed the explicit task selection")
	}
	connectionClick(t, tester, "Select scope session "+plan.SessionID)
	settleWorkspaceNavigation(t, p, tester)
	connectionClick(t, tester, "Open selected scope")
	settlePage(t, tester, p)
	if p.pane != "automations" || p.selected != plan.SessionID || len(p.automation.Entries) != 1 || p.automation.Entries[0].ID != plan.ID {
		t.Fatal("wrong schedule owner or stale entries", p.pane, p.selected, p.automation.Entries)
	}
}

func TestWorkspaceAutomationIndexCreateOwnerSwitch(t *testing.T) {
	p, tester, a, b := automationIndexOwners(t)
	const create = "Choose task for new automation"
	chooseAutomationOwner(t, p, tester, create, a)
	if _, ok := tester.Find("Automation title"); !ok || !p.automation.creating || p.automation.EditID != "" {
		t.Fatal("new automation opened the list for a task that already had a schedule")
	}
	companionType(t, tester, "Automation title", "新建甲")
	companionType(t, tester, "Automation prompt", "甲的私有草稿")
	companionReplace(t, tester, "Automation interval minutes", "30")
	chooseAutomationOwner(t, p, tester, "Manage automation "+b.ID, b)
	if _, ok := tester.Find("Save schedule paused"); ok || p.automation.creating || p.automation.Prompt != "" || p.automation.Title != "" || p.automation.DeleteID != "" || !tester.HasText(b.Title) {
		t.Fatal("managing B exposed the new draft from A", tester.Texts())
	}
	chooseAutomationOwner(t, p, tester, create, b)
	if p.automation.Title != "" || p.automation.Prompt != "" || p.automation.Interval != "60" || p.automation.Revision != 0 {
		t.Fatal("new B draft inherited A's settings")
	}
	chooseAutomationOwner(t, p, tester, create, a)
	companionType(t, tester, "Automation title", "新建甲")
	companionType(t, tester, "Automation prompt", "甲的新计划")
	connectionClick(t, tester, "Refresh saved schedules")
	settlePage(t, tester, p)
	if p.automation.Title != "新建甲" || p.automation.Prompt != "甲的新计划" || !p.automation.creating {
		t.Fatal("refresh dropped the current new draft")
	}
	connectionClick(t, tester, "Save schedule paused")
	settlePage(t, tester, p)
	if p.automation.creating || len(p.automation.Entries) != 2 || p.problem != "" {
		t.Fatal("save did not return to A's list", p.problem)
	}
	stored, err := p.Service.Automations.Store.ListAutomations(t.Context(), b.SessionID)
	if err != nil || len(stored) != 1 || stored[0].ID != b.ID || stored[0].Revision != b.Revision {
		t.Fatal("saving A changed B", stored, err)
	}
}

func TestWorkspaceAutomationIndexEditOwnerSwitch(t *testing.T) {
	p, tester, a, b := automationIndexOwners(t)
	chooseAutomationOwner(t, p, tester, "Manage automation "+a.ID, a)
	connectionClick(t, tester, "Edit saved schedule")
	companionReplace(t, tester, "Automation prompt", "甲的未保存修改")
	chooseAutomationOwner(t, p, tester, "Choose task for new automation", a)
	if !p.automation.creating || p.automation.EditID != "" || p.automation.Revision != 0 || p.automation.Title != "" || p.automation.Prompt != "" || p.automation.Interval != "60" {
		t.Fatal("creating on the same task reused a prior edit")
	}
	companionType(t, tester, "Automation prompt", "甲的新建草稿")
	chooseAutomationOwner(t, p, tester, "Manage automation "+a.ID, a)
	if p.automation.creating || p.automation.Prompt != "" || !tester.HasText(a.Title) {
		t.Fatal("managing the same task kept the new-plan editor open")
	}
	connectionClick(t, tester, "Edit saved schedule")
	companionReplace(t, tester, "Automation prompt", "甲的未保存修改")
	chooseAutomationOwner(t, p, tester, "Manage automation "+b.ID, b)
	if p.automation.EditID != "" || p.automation.Revision != 0 || p.automation.Title != "" || p.automation.Prompt != "" || !tester.HasText(b.Title) {
		t.Fatal("B inherited A's edit identity or text", tester.Texts())
	}
	connectionClick(t, tester, "Edit saved schedule")
	if p.automation.EditID != b.ID || p.automation.Prompt != b.Prompt {
		t.Fatal("editing B used the wrong plan")
	}
	companionReplace(t, tester, "Automation prompt", "乙的已保存修改")
	connectionClick(t, tester, "Save schedule paused")
	settlePage(t, tester, p)
	chooseAutomationOwner(t, p, tester, "Manage automation "+a.ID, a)
	connectionClick(t, tester, "Edit saved schedule")
	if p.automation.EditID != a.ID || p.automation.Prompt != a.Prompt || p.automation.Revision != a.Revision {
		t.Fatal("reopening A did not load its own committed plan")
	}
	stored, err := p.Service.Automations.Store.Automation(t.Context(), a.SessionID, a.ID)
	if err != nil || stored.Prompt != a.Prompt || stored.Revision != a.Revision {
		t.Fatal("saving B changed A", stored, err)
	}
}
