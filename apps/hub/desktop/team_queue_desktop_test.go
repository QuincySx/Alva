//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

func selectQueueMember(t *testing.T, p *NativePage, view *ui.Tester, w hub.Worker) {
	t.Helper()
	view.Advance(time.Second)
	view.Frame()
	companionClick(t, view, w.Name+" · "+string(w.Lifecycle))
	waitWorkspace(t, p, view, func() bool { return p.teamWorker == w.ID && !p.paneBusy })
	view.Advance(time.Second)
	view.Frame()
}

func TestTeamQueueRecipientDraftAndClaims(t *testing.T) {
	p, view, lead, _ := splitObserverFixture(t)
	team, a, b := workerThreadFixture(t, p.Service, lead.ID)
	p.openTeam()
	waitWorkspace(t, p, view, func() bool { return p.pane == "team" && !p.paneBusy && len(p.team.Workers) == 2 })
	selectQueueMember(t, p, view, a)
	companionType(t, view, "Worker task / queued edit (16 KiB)", "复核 A 的库存")
	companionType(t, view, "Declared workspace-relative resource (blank = whole workspace)", "inventory/a")
	companionClick(t, view, "Reader claim")
	check := func(body, path string, read bool) {
		t.Helper()
		if p.workerDraft != body || p.workerPath != path || p.workerReadOnly != read || p.editTaskID != "" || len(p.editClaims) != 0 {
			t.Fatalf("wrong form for %s: %q path %q read %v edit %q", p.teamWorker, p.workerDraft, p.workerPath, p.workerReadOnly, p.editTaskID)
		}
	}
	check("复核 A 的库存", "inventory/a", true)
	selectQueueMember(t, p, view, b)
	check("", "", false)
	companionType(t, view, "Worker task / queued edit (16 KiB)", "登记出库")
	selectQueueMember(t, p, view, a)
	check("复核 A 的库存", "inventory/a", true)
	companionClick(t, view, "Queue task only")
	waitWorkspace(t, p, view, func() bool { return !p.paneBusy })
	check("", "", false)
	if len(p.taskPage.Tasks) != 1 || p.taskPage.Tasks[0].WorkerID != a.ID {
		t.Fatal("stale queue after send", p.taskPage)
	}
	task := p.taskPage.Tasks[0]
	if task.Scope != "复核 A 的库存" || len(task.Claims) != 1 || task.Claims[0].Write || task.Claims[0].Path != "inventory/a" {
		t.Fatal(task)
	}
	selectQueueMember(t, p, view, b)
	check("登记出库", "", false)
	if page, err := p.Service.Teams.Store.WorkerTasks(t.Context(), lead.ID, team.ID, b.ID, 0, 2); err != nil || len(page.Tasks) != 0 {
		t.Fatal(page, err)
	}
}

func TestTeamQueueEditStaysBoundToQueuedTask(t *testing.T) {
	p, view, lead, _ := splitObserverFixture(t)
	team, a, b := workerThreadFixture(t, p.Service, lead.ID)
	task, err := p.Service.Teams.EnqueueWorker(t.Context(), lead.ID, team.ID, a.ID, "交接单", []hub.ResourceClaim{{Path: "handoff"}, {Path: "packing", Write: true}})
	if err != nil {
		t.Fatal(err)
	}
	p.openTeam()
	waitWorkspace(t, p, view, func() bool { return p.pane == "team" && !p.paneBusy && len(p.team.Workers) == 2 })
	selectQueueMember(t, p, view, a)
	companionType(t, view, "Worker task / queued edit (16 KiB)", "新草稿")
	companionClick(t, view, "Edit queued")
	if !view.HasText("packing") {
		t.Fatal("additional write claim hidden")
	}
	saveSessionScreenshot(t, view, "queue-edit.png")
	if p.editTaskID != task.ID || len(p.editClaims) != 2 {
		t.Fatal("edit did not open")
	}
	selectQueueMember(t, p, view, b)
	if p.workerDraft != "" || p.editTaskID != "" || p.workerPath != "" || len(p.editClaims) != 0 {
		t.Fatal("other worker received a queued edit")
	}
	selectQueueMember(t, p, view, a)
	if p.editTaskID != task.ID || p.workerDraft != "交接单" || len(p.editClaims) != 2 {
		t.Fatal("edit was silently converted to a new task")
	}
	companionClick(t, view, "Cancel queued edit")
	if p.workerDraft != "新草稿" || p.editTaskID != "" || p.workerPath != "" || len(p.editClaims) != 0 {
		t.Fatal("lost original draft")
	}
	companionClick(t, view, "Edit queued")
	companionClick(t, view, "Cancel queued")
	waitWorkspace(t, p, view, func() bool { return !p.paneBusy })
	if p.workerDraft != "新草稿" || p.editTaskID != "" || len(p.taskPage.Tasks) != 1 || p.taskPage.Tasks[0].Status == hub.TaskQueued {
		t.Fatal("cancelled edit can be submitted again")
	}
}

func TestTeamQueueStaleEditAfterMemberSwitch(t *testing.T) {
	p, view, lead, _ := splitObserverFixture(t)
	team, a, b := workerThreadFixture(t, p.Service, lead.ID)
	task, err := p.Service.Teams.EnqueueWorker(t.Context(), lead.ID, team.ID, a.ID, "原任务", []hub.ResourceClaim{{Path: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	p.openTeam()
	waitWorkspace(t, p, view, func() bool { return p.pane == "team" && !p.paneBusy && len(p.team.Workers) == 2 })
	selectQueueMember(t, p, view, a)
	companionClick(t, view, "Edit queued")
	selectQueueMember(t, p, view, b)
	if err = p.Service.Teams.EditQueuedTask(t.Context(), lead.ID, team.ID, a.ID, task.ID, "外部更新", []hub.ResourceClaim{{Path: "b"}}); err != nil {
		t.Fatal(err)
	}
	selectQueueMember(t, p, view, a)
	saveSessionScreenshot(t, view, "queue-stale.png")
	if p.editTaskID != task.ID || !view.HasText("任务已变更或不在本页，无法保存。") {
		t.Fatal("stale edit not identified")
	}
	p.teamAction("enqueue", "")
	if p.paneBusy || p.problem == "" {
		t.Fatal("would overwrite an external change")
	}
	if tasks, e := p.Service.Teams.Store.WorkerTasks(t.Context(), lead.ID, team.ID, a.ID, 0, 4); e != nil || len(tasks.Tasks) != 1 || tasks.Tasks[0].Scope != "外部更新" || tasks.Tasks[0].Claims[0].Path != "b" {
		t.Fatal(tasks, e)
	}
}
