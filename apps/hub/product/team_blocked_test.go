package product

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestTeamBlockedPumpIsNotReportedAsExecution(t *testing.T) {
	for _, reason := range []string{"resources", "dependency"} {
		t.Run(reason, func(t *testing.T) {
			f := newChannelFixture(t)
			ctx := t.Context()
			source, err := f.s.Teams.EnqueueWorker(ctx, f.lead.ID, f.team, f.a.ID, "exclusive task", nil)
			if err != nil {
				t.Fatal(err)
			}
			var deps []string
			if reason == "resources" {
				claim, e := f.s.Teams.Store.ClaimWorkerTask(ctx, f.lead.ID, f.team, f.a.ID)
				if e != nil || claim.Claim == nil {
					t.Fatal("failed to reserve", e)
				}
			} else {
				deps = []string{source.ID}
			}
			task, err := f.s.EnqueueWorkerWithDepsAuthPin(ctx, f.lead.ID, f.team, f.b.ID, "cannot start yet", nil, deps)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.s.Teams.Resume(ctx, f.lead.ID, f.team, f.b.ID); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := f.s.Teams.Stop(context.Background(), f.lead.ID, f.team, f.b.ID); err != nil {
					t.Error(err)
				}
			}()
			waitForStatus := func(label string, check func(WorkerPumpStatus) bool) {
				t.Helper()
				until := time.Now().Add(3 * time.Second)
				for {
					state := f.s.Teams.Status(f.b.ID)
					if check(state) {
						return
					}
					if time.Now().After(until) {
						t.Fatalf("%s: state=%+v", label, state)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			block := func(v any) string {
				var d struct {
					Reason string `json:"blocked_on"`
				}
				b, _ := json.Marshal(v)
				if err := json.Unmarshal(b, &d); err != nil {
					t.Fatal(err)
				}
				return d.Reason
			}
			waitForStatus("blocked worker indistinguishable from running", func(p WorkerPumpStatus) bool { return p.Active && block(p) == reason })
			overview, e := f.s.BotOverview(ctx, f.lead.ID)
			if e != nil || len(overview.Workers) != 2 {
				t.Fatal(e)
			}
			for _, w := range overview.Workers {
				if w.ID == f.b.ID && (block(w) != reason || w.TaskStatus != hub.TaskQueued) {
					t.Error("incorrect overview state", w)
				}
			}
			thread, e := f.s.WorkerThread(ctx, f.lead.ID, f.team, f.b.ID, 0, 0)
			if e != nil || block(thread.Pump) != reason || thread.Page.Member.TaskID != task.ID {
				t.Error("thread did not expose the same blocker", e)
			}
			before := f.digest(t)
			for _, w := range before.Workers {
				if w.ID == f.b.ID && (block(w) != reason || w.TaskStatus != hub.TaskQueued) {
					t.Error("digest lost queue status", w)
				}
			}
			if reason == "dependency" {
				if err = f.s.Teams.CancelQueuedTask(ctx, f.lead.ID, f.team, f.a.ID, source.ID); err != nil {
					t.Fatal(err)
				}
				waitForStatus("cancelled prerequisite should stop polling", func(p WorkerPumpStatus) bool { return !p.Active && p.Error != "" })
			} else {
				if err = f.s.Teams.Stop(ctx, f.lead.ID, f.team, f.b.ID); err != nil {
					t.Fatal(err)
				}
			}
			f.wait(t, before.LatestSeq, "changed")
			if f.s.Runtime.SessionActive(f.b.SessionID) || len(f.requests) != 0 || block(f.s.Teams.Status(f.b.ID)) != "" {
				t.Fatal("blocked task started or left stale status")
			}
			page, err := f.s.Teams.Store.WorkerTasks(ctx, f.lead.ID, f.team, f.b.ID, 0, 2)
			if err != nil || len(page.Tasks) != 1 || page.Tasks[0].TurnID != "" || page.Tasks[0].Status != hub.TaskQueued {
				t.Fatal("consumed a blocked task", err)
			}
		})
	}
}
