package bootstrap

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
)

// A report can end before ever asking a question. Its supervisor shouldn't
// spend an inference or a whole timeout on that missing report, and other
// members still need a decision on their own checks.
func TestBotSupervisorMissingReportDoesNotStrandOtherReports(t *testing.T) {
	ctx := t.Context()
	var leadCalls, managerCalls, goodCalls atomic.Int32
	ids := regexp.MustCompile(`check-[a-f0-9]{32}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages json.RawMessage }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		b := string(req.Messages)
		switch {
		case strings.Contains(b, "MISS-BEFORE-SAMPLE"):
			// The required checkpoint rejects completion without a check.
			waitReply(w, "", "", "premature delivery")
		case strings.Contains(b, "CONTINUE-SIBLING"):
			if goodCalls.Add(1) == 1 {
				waitReply(w, "hub_team", `{"action":"check_in","body":"ONLY-VALID-SAMPLE"}`, "")
				return
			}
			if !strings.Contains(b, "VALID-CORRECTION") {
				t.Error("sibling released without guidance")
			}
			waitReply(w, "", "", "delivered")
		case strings.Contains(b, "BATCH-SUPERVISOR"):
			id := ids.FindString(b)
			if managerCalls.Add(1) != 1 || id == "" || !strings.Contains(b, "ONLY-VALID-SAMPLE") || strings.Contains(b, "MISS-BEFORE-SAMPLE") {
				t.Error("manager requested an absent sample or saw another task")
				waitReply(w, "", "", "unexpected")
				return
			}
			waitReply(w, "hub_team", fmt.Sprintf(`{"action":"guide","check_id":"%s","decision":"revise","body":"VALID-CORRECTION"}`, id), "")
		default:
			leadCalls.Add(1)
			waitReply(w, "", "", "unexpected")
		}
	}))
	t.Cleanup(server.Close)
	s, p, lead, team, broken := botReviewFixture(t, server.URL, false, 1)
	slots := sharedBotConnection{product.NewAdmissionScheduler(product.SchedulerConfig{PerConnectionLimit: 1})}
	s.Runtime.SetAdmissionScheduler(slots)
	add := func(name string) hub.Worker {
		w, err := s.AddWorker(ctx, lead, team, name, p.Target, true)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.EnableDurableWaits(ctx, w.SessionID, false); err != nil {
			t.Fatal(err)
		}
		if err = s.SetPermissionPolicy(ctx, w.SessionID, hub.PermissionAsk, false); err != nil {
			t.Fatal(err)
		}
		return w
	}
	boss, good := add("主管"), add("复核")
	queue := func(w hub.Worker, a hub.WorkerAssignment) hub.WorkerTask {
		job, err := s.EnqueueWorkerAssignment(ctx, lead, team, w.ID, a)
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	sup := queue(boss, hub.WorkerAssignment{Scope: "BATCH-SUPERVISOR", Supervise: true, ReviewCount: 2})
	for _, item := range []struct {
		member hub.Worker
		role   string
	}{{broken, "MISS-BEFORE-SAMPLE"}, {good, "CONTINUE-SIBLING"}} {
		w, name := item.member, item.role
		queue(w, hub.WorkerAssignment{Scope: name, SupervisorTaskID: sup.ID, Checkpoint: "one sample"})
	}
	start := func(w hub.Worker) {
		if err := s.Teams.Resume(ctx, lead, team, w.ID); err != nil {
			t.Fatal(err)
		}
	}
	start(boss)
	start(broken)
	deadline := time.Now().Add(8 * time.Second)
	for s.Teams.Status(broken.ID).Active {
		if time.Now().After(deadline) {
			t.Fatal("failed report stuck")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !s.Teams.Status(boss.ID).Active || managerCalls.Load() != 0 {
		t.Fatal("terminated a live sibling's supervisor")
	}
	start(good)
	for s.Teams.Status(boss.ID).Active || s.Teams.Status(good.ID).Active {
		if time.Now().After(deadline) {
			t.Fatalf("still waiting on failed report: manager=%+v sibling=%+v calls=%d/%d", s.Teams.Status(boss.ID), s.Teams.Status(good.ID), managerCalls.Load(), goodCalls.Load())
		}
		for _, sid := range []string{boss.SessionID, good.SessionID} {
			list, err := s.PendingApprovals(ctx, sid)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range list {
				if a.ToolName != "hub_team" {
					t.Fatal(a.ToolName)
				}
				if err = s.RespondApproval(ctx, sid, a.ID, true); err != nil {
					t.Fatal(err)
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, v := range []struct {
		who  hub.Worker
		want engine.Outcome
	}{{boss, engine.Failed}, {broken, engine.Failed}, {good, engine.Succeeded}} {
		page, e := s.Teams.WorkerTasks(ctx, lead, team, v.who.ID, 0, 2)
		if e != nil || len(page.Tasks) != 1 || page.Tasks[0].Status != v.want {
			t.Fatal(v.who.Name, page, e)
		}
	}
	if v := slots.Snapshot(); v.ActiveGlobal != 0 || v.Queued != 0 || leadCalls.Load() != 0 || managerCalls.Load() != 1 || goodCalls.Load() != 2 {
		t.Fatal(v, leadCalls.Load(), managerCalls.Load(), goodCalls.Load())
	}
}
