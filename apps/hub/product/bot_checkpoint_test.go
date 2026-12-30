package product

import (
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestBotCheckpointAssignmentRequiresConsentAndSurvivesQueueEdits(t *testing.T) {
	f := newChannelFixture(t)
	lead := f.actor(t, hub.Worker{})
	args := map[string]any{"action": "enqueue", "team_id": f.team, "worker_id": f.a.ID, "scope": "generate 72 labels", "checkpoint": "submit one masked sample", "brief_pattern": "[A-Z]{2}[0-9]"}
	lead.deny = true
	lead.call(t, args, false)
	lead.deny = false
	reply := lead.call(t, args, true)
	if !strings.Contains(reply, "task_id") || lead.approvals != 2 {
		t.Fatal(reply, lead.approvals)
	}
	args["checkpoint"] = ""
	lead.call(t, args, false)
	args["checkpoint"] = "one sample"
	args["brief_pattern"] = "[bad"
	lead.call(t, args, false)
	delete(args, "brief_pattern")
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
	if !strings.Contains(result, "submit one masked sample") || !strings.Contains(result, "[A-Z]{2}[0-9]") {
		t.Fatal("review silently lost", result)
	}
}

func TestBotCheckpointBriefIsolationAndRetryLimit(t *testing.T) {
	for _, pattern := range []string{"ok)|.*|(?:safe", "[bad", "n\n", strings.Repeat("b", 257)} {
		if _, err := hub.ParseWorkerCheckpoint("sample", pattern); err == nil {
			t.Fatal("accepted malformed pattern", pattern)
		}
	}
	c, err := hub.ParseWorkerCheckpoint("sample", "东仓[|][*]{4}[|][A-Z]{2}[0-9][|]Q8|unknown")
	if err != nil || !c.Accepts("东仓|****|BX4|Q8") || !c.Accepts("unknown") || c.Accepts("raw unknown") || c.Accepts("东仓|****|BN3|Q8 K1360") {
		t.Fatal("partial match", err)
	}
	w := &workerReview{checkpoint: true, assignment: hub.WorkerReview{WorkerCheckpoint: c}}
	for i := range 3 {
		call := wire.ToolCall{Name: "hub_team", ID: "bad", Arguments: []byte(`{"action":"check_in","body":"K1360 unknown"}`)}
		p, err := w.PrepareTool(t.Context(), abi.ToolPreparationContext{}, call)
		if err != nil || p.Result == nil || !p.Result.IsError || strings.Contains(p.Result.Content[0].Text, "K1360") {
			t.Fatal("echoed or allowed invalid sample", p, err)
		}
		if (w.blocked != nil) != (i == 2) {
			t.Fatal(i, w.blocked)
		}
	}
	if err = w.BeforeModel(t.Context(), abi.RuntimeContext{}, &abi.ModelRequest{}); err == nil || !strings.Contains(err.Error(), "三次") {
		t.Fatal(err)
	}
}
