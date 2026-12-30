package product

import (
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestBotCheckpointAssignmentRequiresConsentAndSurvivesQueueEdits(t *testing.T) {
	f := newChannelFixture(t)
	lead := f.actor(t, hub.Worker{})
	args := map[string]any{"action": "enqueue", "team_id": f.team, "worker_id": f.a.ID, "scope": "generate 72 labels", "checkpoint": "submit one masked sample"}
	lead.deny = true
	lead.call(t, args, false)
	lead.deny = false
	reply := lead.call(t, args, true)
	if !strings.Contains(reply, "task_id") || lead.approvals != 2 {
		t.Fatal(reply, lead.approvals)
	}
	args["checkpoint"] = strings.Repeat("样", 171)
	lead.call(t, args, false)
	if lead.approvals != 2 {
		t.Fatal("asked user for invalid checkpoint")
	}
	page, e := f.s.Teams.Store.WorkerTasks(t.Context(), f.lead.ID, f.team, f.a.ID, 0, 2)
	if e != nil || len(page.Tasks) != 1 {
		t.Fatal(page, e)
	}
	job := page.Tasks[0]
	if e = f.s.Teams.Store.EditQueuedTask(t.Context(), f.lead.ID, f.team, f.a.ID, job.ID, "generate 36 labels", job.Claims); e != nil {
		t.Fatal(e)
	}
	page, e = f.s.Teams.Store.WorkerTasks(t.Context(), f.lead.ID, f.team, f.a.ID, 0, 2)
	if e != nil || len(page.Tasks) != 1 || page.Tasks[0].Scope != "generate 36 labels" {
		t.Fatal(page, e)
	}
	result := lead.call(t, map[string]any{"action": "read", "team_id": f.team, "worker_id": f.a.ID, "sequence": job.Sequence}, true)
	if !strings.Contains(result, "submit one masked sample") {
		t.Fatal("review silently lost", result)
	}
}
