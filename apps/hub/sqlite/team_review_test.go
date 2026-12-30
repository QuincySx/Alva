package sqlite

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestTeamReviewRollbackAndAdmission(t *testing.T) {
	ctx := t.Context()
	db := newStore(t)
	lead, group, _, _ := teamFixture(t, db)
	team := group.Team.ID
	route := target("alva")
	add := func(name string) string {
		w, err := db.AddWorker(ctx, lead.ID, team, name, route)
		if err != nil {
			t.Fatal(err)
		}
		return w.ID
	}
	mgr, a, b := add("cto"), add("api"), add("web")
	pins := make(map[string]hub.WorkerRoutePin)
	for _, id := range []string{mgr, a, b} {
		pins[id] = hub.WorkerRoutePin{RouteKey: hub.RouteKey(route), AuthFingerprint: "pin-" + id}
	}
	plan := hub.ReviewPlan{SupervisorID: mgr, Scope: "review", Reports: []hub.ReviewReport{
		{WorkerID: a, Scope: "api", Checkpoint: "sample a", BriefPattern: "a", Claims: []hub.ResourceClaim{{Path: "."}}},
		{WorkerID: b, Scope: "web", Checkpoint: "sample b"},
	}}
	// Every failure is after the first two queue inserts.
	for _, bad := range []hub.WorkerRoutePin{{}, {RouteKey: "moved"}, {RouteKey: hub.RouteKey(route), AuthFingerprint: string(make([]byte, 257))}} {
		saved := pins[b]
		pins[b] = bad
		if tasks, err := db.EnqueueReview(ctx, lead.ID, team, plan, pins); err == nil || len(tasks) > 0 {
			t.Fatalf("partial success %v %v", tasks, err)
		}
		pins[b] = saved
		for _, id := range []string{mgr, a, b} {
			q, err := db.WorkerTasks(ctx, lead.ID, team, id, 0, 1)
			if err != nil || len(q.Tasks) > 0 {
				t.Fatal("rollback", q, err)
			}
		}
	}
	tasks, err := db.EnqueueReview(ctx, lead.ID, team, plan, pins)
	if err != nil || len(tasks) != 3 {
		t.Fatal(tasks, err)
	}
	first := tasks[0]
	if !first.Supervise || first.WorkerID != mgr || first.ReviewCount != 2 || len(first.Claims) != 0 {
		t.Fatal("reviewer", first)
	}
	for i, id := range []string{mgr, a, b} {
		task := tasks[i]
		tid, r, fp, e := db.WorkerHeadAuthPin(ctx, lead.ID, team, id)
		if e != nil || tid != task.ID || fp != "pin-"+id || r != pins[id].RouteKey || task.RequiredBranchID == "" || task.Status != hub.TaskQueued {
			t.Fatal("binding", i, tid, r, e)
		}
		if i > 0 && (task.SupervisorTaskID != first.ID || task.WorkerID != id || task.Checkpoint != plan.Reports[i-1].Checkpoint || task.Sequence <= first.Sequence) {
			t.Fatal("report", task)
		}
	}
	if tasks[1].BriefPattern != "a" || len(tasks[1].Claims) != 1 || tasks[1].Claims[0].Write || len(tasks[2].Claims) != 1 || !tasks[2].Claims[0].Write {
		t.Fatal("claims", tasks)
	}
	if _, err = db.EnqueueWorkerAssignment(ctx, lead.ID, team, a, hub.WorkerAssignment{Scope: "extra", Checkpoint: "sample", SupervisorTaskID: first.ID}, "", ""); err == nil {
		t.Fatal("review_count not reserved")
	}
}
