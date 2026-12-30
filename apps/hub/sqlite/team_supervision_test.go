package sqlite

import (
	"context"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestTeamSupervisorOnlyForTheAssignedLiveTask(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	lead, group, _, _ := teamFixture(t, s)
	team := group.Team.ID
	add := func(name string) hub.Worker {
		w, e := s.AddWorker(ctx, lead.ID, team, name, target("alva"))
		if e != nil {
			t.Fatal(e)
		}
		return w
	}
	cto, dev := add("CTO"), add("DEV")
	queue := func(w hub.Worker, a hub.WorkerAssignment, ok bool) hub.WorkerTask {
		t.Helper()
		task, e := s.EnqueueWorkerAssignment(ctx, lead.ID, team, w.ID, a, "", "")
		if (e == nil) != ok {
			t.Fatalf("assignment=%+v err=%v", a, e)
		}
		return task
	}
	manager := hub.WorkerAssignment{Scope: "correct routing", Supervise: true}
	assignment := hub.WorkerAssignment{Scope: "write files", SupervisorTaskID: "not-a-task", Checkpoint: "send a sample"}
	queue(dev, assignment, false)
	queue(cto, hub.WorkerAssignment{Scope: "no project rights", Supervise: true, Claims: []hub.ResourceClaim{{Path: ".", Write: true}}}, false)
	task := queue(cto, manager, true)
	if !task.Supervise || len(task.Claims) != 0 || task.RequiredBranchID == "" {
		t.Fatal(task)
	}
	assignment.SupervisorTaskID = task.ID
	queue(cto, assignment, false)
	queue(dev, hub.WorkerAssignment{Scope: "nested", Supervise: true, SupervisorTaskID: task.ID}, false)
	queue(dev, hub.WorkerAssignment{Scope: "checkpoint required", SupervisorTaskID: task.ID}, false)
	queue(dev, hub.WorkerAssignment{Scope: "impossible", Checkpoint: "a", SupervisorTaskID: task.ID, DependsOn: []string{task.ID}}, false)
	job := queue(dev, assignment, true)
	assignment.SupervisorTaskID = job.ID
	queue(cto, assignment, false)
	assignment.SupervisorTaskID = task.ID
	orphan := queue(dev, assignment, true)
	first, e := s.ClaimWorkerTask(ctx, lead.ID, team, dev.ID)
	if e != nil || first.Claim != nil || first.BlockedOn != hub.WorkerBlockDependency {
		t.Fatal("worker admitted before supervisor", first, e)
	}
	if e = s.EditQueuedTask(ctx, lead.ID, team, cto.ID, task.ID, "review", nil); e != nil {
		t.Fatal(e)
	}
	claimed, e := s.ClaimWorkerTask(ctx, lead.ID, team, cto.ID)
	if e != nil || claimed.Claim == nil || !claimed.Task.Supervise || len(claimed.Task.Claims) > 0 {
		t.Fatal(claimed, e)
	}
	right, e := s.ActiveWorkerReview(ctx, cto.SessionID)
	if e != nil || !right.Supervise || right.TaskID != task.ID {
		t.Fatal(right, e)
	}
	first, e = s.ClaimWorkerTask(ctx, lead.ID, team, dev.ID)
	if e != nil || first.Claim == nil || first.Task.ID != job.ID || !first.Task.Claims[0].Write {
		t.Fatal("supervisor held worker files", first, e)
	}
	child, e := s.ActiveWorkerReview(ctx, dev.SessionID)
	if e != nil || child.Supervise || child.SupervisorTaskID != task.ID || child.TaskID != job.ID {
		t.Fatal(child, e)
	}
	ch, e := s.TeamChannel(ctx, lead.ID)
	if e != nil {
		t.Fatal(e)
	}
	var observed int
	for _, w := range ch.Members {
		if w.ID == dev.ID && w.SupervisorTaskID == task.ID || w.ID == cto.ID && w.Supervise {
			observed++
		}
	}
	if observed != 2 {
		t.Fatal("missing live assignment")
	}
	complete(t, s, *first.Claim, "native-dev")
	complete(t, s, *claimed.Claim, "native-manager")
	queue(dev, assignment, false)
	queue(cto, manager, true)
	replacement, e := s.ClaimWorkerTask(ctx, lead.ID, team, cto.ID)
	if e != nil || replacement.Claim == nil {
		t.Fatal(replacement, e)
	}
	stale, e := s.ClaimWorkerTask(ctx, lead.ID, team, dev.ID)
	if e != nil || stale.Claim != nil || stale.Task.ID != orphan.ID || stale.BlockedOn != hub.WorkerDependencyFailed {
		t.Fatal("retargeted to new job", stale, e)
	}
	complete(t, s, *replacement.Claim, "native-manager")
}

func TestTeamSupervisorCannotFallBackOutsideAlva(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	lead, group, _, _ := teamFixture(t, s)
	w, err := s.AddWorker(ctx, lead.ID, group.Team.ID, "CTO", target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	ext := target("external")
	ext.AutomaticAuthorized = true
	if err = s.SetFallback(ctx, w.SessionID, []hub.Target{ext}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnqueueWorkerAssignment(ctx, lead.ID, group.Team.ID, w.ID, hub.WorkerAssignment{Scope: "only supervise", Supervise: true}, "", ""); err != nil {
		t.Fatal(err)
	}
	rt := hub.New(s)
	defer rt.Close(ctx)
	if err = rt.Register("alva", runtimeFunc{run: func(_ context.Context, _ engine.Request, emit func(engine.Event) error) error {
		if e := emit(engine.Event{Kind: engine.Error, Failure: engine.FailureRateLimit, Text: "limited"}); e != nil {
			return e
		}
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Failed})
	}}); err != nil {
		t.Fatal(err)
	}
	count := 0
	if err = rt.Register("external", runtimeFunc{run: func(_ context.Context, _ engine.Request, emit func(engine.Event) error) error {
		count++
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded})
	}}); err != nil {
		t.Fatal(err)
	}
	_, end, err := rt.StartWorkerTask(ctx, lead.ID, group.Team.ID, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e := <-end; e == nil || count != 0 {
		t.Fatal("unguarded fallback", count, e)
	}
}

func TestTeamSupervisorReportLimitAndReplacement(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	lead, d, _, _ := teamFixture(t, s)
	add := func(name string) hub.Worker {
		w, err := s.AddWorker(ctx, lead.ID, d.Team.ID, name, target("alva"))
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	manager, worker := add("supervisor"), add("report")
	queue := func(w hub.Worker, a hub.WorkerAssignment, allowed bool) hub.WorkerTask {
		t.Helper()
		j, e := s.EnqueueWorkerAssignment(ctx, lead.ID, d.Team.ID, w.ID, a, "", "")
		if (e == nil) != allowed {
			t.Fatal(j, e)
		}
		return j
	}
	queue(manager, hub.WorkerAssignment{Scope: "x", ReviewCount: 1}, false)
	queue(manager, hub.WorkerAssignment{Scope: "x", Supervise: true, ReviewCount: 17}, false)
	root := queue(manager, hub.WorkerAssignment{Scope: "x", Supervise: true, ReviewCount: 1}, true)
	a := hub.WorkerAssignment{Scope: "y", SupervisorTaskID: root.ID, Checkpoint: "sample"}
	child := queue(worker, a, true)
	queue(worker, a, false)
	if err := s.CancelQueuedTask(ctx, lead.ID, d.Team.ID, worker.ID, child.ID); err != nil {
		t.Fatal(err)
	}
	queue(worker, a, true)
	c, err := s.ClaimWorkerTask(ctx, lead.ID, d.Team.ID, manager.ID)
	if err != nil || c.Claim == nil || c.Task.ReviewCount != 1 {
		t.Fatal(c, err)
	}
	queue(worker, a, false)
	complete(t, s, *c.Claim, "native-supervisor")
}
