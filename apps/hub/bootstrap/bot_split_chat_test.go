package bootstrap

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestBotSplitChatBeforeFinalDelivery(t *testing.T) {
	for _, mode := range []string{"correct", "one-slot", "question", "resubmit", "deny", "stop", "unanswered", "escalate"} {
		t.Run(mode, func(t *testing.T) { testBotCheck(t, mode) })
	}
}

type sharedBotConnection struct{ *product.AdmissionScheduler }

func (s sharedBotConnection) AcquireAdmission(ctx context.Context, req hub.AdmissionRequest) (func(), error) {
	req.ConnectionID = "restricted"
	return s.AdmissionScheduler.AcquireAdmission(ctx, req)
}

func testBotCheck(t *testing.T, mode string) {
	ctx := t.Context()
	var leadCalls, workerCalls, toolCalls atomic.Int32
	sendTool := func(w http.ResponseWriter, args string) {
		reply := httptest.NewRecorder()
		waitReply(reply, "hub_team", args, "")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(strings.Replace(reply.Body.String(), "wait-call", fmt.Sprintf("check-call-%d", toolCalls.Add(1)), 1)))
	}
	checkID := regexp.MustCompile(`check-[a-f0-9]{32}`)
	isQuestion := mode == "question" || mode == "resubmit"
	rounds := 1
	if isQuestion {
		rounds = 2
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Content any } `json:"messages"`
			Tools    []struct {
				Function struct {
					Name       string
					Parameters json.RawMessage
				}
			} `json:"tools"`
		}
		if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); e != nil {
			t.Error(e)
			http.Error(w, "bad", 400)
			return
		}
		body, _ := json.Marshal(req.Messages)
		text := string(body)
		if strings.Contains(text, "[Split Chat:") {
			n := leadCalls.Add(1)
			ids := checkID.FindAllString(text, -1)
			if len(ids) == 0 || !strings.Contains(text, "PREVIEW-9") || strings.Contains(text, "WORKER-RAW-47") || strings.Contains(text, "[Hub handoff:") {
				t.Errorf("missing or overbroad lead briefing, found %d ids", len(ids))
				waitReply(w, "", "", "missing")
				return
			}
			if len(req.Tools) != 1 || req.Tools[0].Function.Name != "hub_team" || strings.Contains(string(req.Tools[0].Function.Parameters), "enqueue") {
				t.Errorf("review received unrelated capabilities: %d", len(req.Tools))
			}
			if int(n) > rounds {
				if mode != "deny" {
					t.Errorf("extra paid request after successful answer, number %d", n)
				}
				waitReply(w, "", "", "denied")
				return
			}
			reply, action := "CHANGE-42", "revise"
			if mode == "escalate" {
				reply, action = "ASK-USER", "escalate"
			}
			if isQuestion && n == 1 {
				reply, action = "NEED-ZONE", "clarify"
				if mode == "resubmit" {
					action = "resubmit"
				}
			}
			if isQuestion && n == 2 && !strings.Contains(text, "ZONE-5") {
				t.Error("second briefing omitted the reply")
			}
			sendTool(w, `{"action":"guide","check_id":"`+ids[len(ids)-1]+`","decision":"`+action+`","body":"`+reply+`"}`)
			return
		}
		n := workerCalls.Add(1)
		if !strings.Contains(text, "WORKER-RAW-47") {
			t.Error("unknown owner")
		}
		if n == 1 {
			if strings.Contains(text, "LEAD-RULE-79") {
				t.Error("worker received lead private context")
			}
			if mode == "unanswered" {
				sendTool(w, `{"action":"check_in","body":"PREVIEW-9","timeout_ms":50}`)
				return
			}
			if mode == "one-slot" {
				sendTool(w, `{"action":"check_in","body":"PREVIEW-9","timeout_ms":2500}`)
				return
			}
			sendTool(w, `{"action":"check_in","body":"PREVIEW-9"}`)
			return
		}
		if isQuestion && n == 2 {
			if !strings.Contains(text, "NEED-ZONE") {
				t.Error("missing clarification request")
			}
			sendTool(w, `{"action":"check_in","body":"ZONE-5"}`)
			return
		}
		if mode == "deny" || mode == "stop" || mode == "unanswered" || mode == "escalate" {
			t.Error("denied or stopped task continued")
			waitReply(w, "", "", "unexpected")
			return
		}
		if !strings.Contains(text, "CHANGE-42") {
			t.Error("continued without guidance")
		}
		waitReply(w, "", "", "corrected in place")
	}))
	t.Cleanup(server.Close)
	s, _, lead, team, w := botReviewFixture(t, server.URL, mode != "unanswered", rounds)
	if mode == "one-slot" {
		slots := sharedBotConnection{product.NewAdmissionScheduler(product.SchedulerConfig{PerConnectionLimit: 1})}
		s.Runtime.SetAdmissionScheduler(slots)
		defer func() {
			if v := slots.Snapshot(); v.ActiveGlobal != 0 || v.Queued != 0 {
				t.Error("leaked permits", v)
			}
		}()
	}
	task, err := s.Teams.EnqueueWorker(ctx, lead, team, w.ID, "WORKER-RAW-47", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead, team, w.ID); err != nil {
		t.Fatal(err)
	}
	var firstTurn string
	asks, guides := 0, 0
	until := time.Now().Add(12 * time.Second)
	for {
		for _, sid := range []string{w.SessionID, lead} {
			pp, e := s.PendingApprovals(ctx, sid)
			if e != nil {
				t.Fatal(e)
			}
			for _, request := range pp {
				if request.ToolName != "hub_team" {
					t.Fatal(request.ToolName)
				}
				if sid == lead {
					guides++
					page, e := s.Teams.WorkerTasks(ctx, lead, team, w.ID, 0, 3)
					if e != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != task.ID || page.Tasks[0].Status != hub.Running || page.Tasks[0].Outcome != nil {
						t.Fatal("late guidance", e)
					}
					if firstTurn == "" {
						firstTurn = page.Tasks[0].TurnID
					}
					if mode == "stop" {
						if err = s.Teams.Stop(ctx, lead, team, w.ID); err != nil {
							t.Fatal(err)
						}
					}
				} else {
					asks++
				}
				if asks > rounds || guides > rounds {
					t.Fatal("duplicate decision")
				}
				if err = s.RespondApproval(ctx, sid, request.ID, mode != "deny" || sid != lead); err != nil {
					t.Fatal(err)
				}
				if sid == lead && mode == "deny" {
					if err = s.Teams.Stop(ctx, lead, team, w.ID); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		if !s.Teams.Status(w.ID).Active && !s.Runtime.SessionActive(lead) {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("stalled asks=%d guides=%d calls=%d/%d wake=%+v", asks, guides, leadCalls.Load(), workerCalls.Load(), s.Delegation.State(lead))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if mode == "unanswered" || mode == "escalate" {
		page, e := s.Teams.WorkerTasks(ctx, lead, team, w.ID, 0, 3)
		if e != nil || len(page.Tasks) != 1 || page.Tasks[0].Status != engine.Failed || workerCalls.Load() != 1 || asks != 1 || mode == "unanswered" && guides != 0 || mode == "escalate" && guides != 1 {
			t.Fatalf("unresolved check must stop before dependent work, err=%v asks=%d replies=%d calls=%d", e, asks, guides, workerCalls.Load())
		}
		return
	}
	if asks != rounds || guides != rounds {
		t.Fatalf("missing check, asks=%d guides=%d wake=%+v pump=%+v", asks, guides, s.Delegation.State(lead), s.Teams.Status(w.ID))
	}
	page, e := s.Teams.WorkerTasks(ctx, lead, team, w.ID, 0, 3)
	if e != nil || len(page.Tasks) != 1 || page.Tasks[0].TurnID == "" || page.Tasks[0].TurnID != firstTurn {
		t.Fatal("replaced or duplicated task", page, e)
	}
	if mode == "deny" || mode == "stop" {
		if page.Tasks[0].Status != engine.Cancelled || workerCalls.Load() != 1 {
			t.Fatal("stopped owner received a late answer", page.Tasks[0].Status)
		}
		return
	}
	if page.Tasks[0].Status != engine.Succeeded || int(leadCalls.Load()) != rounds || int(workerCalls.Load()) != rounds+1 {
		t.Fatalf("task=%s lead=%d worker=%d", page.Tasks[0].Status, leadCalls.Load(), workerCalls.Load())
	}
	latest, e := s.Store.LatestTurn(ctx, lead)
	if e != nil || latest.Status != engine.Succeeded || latest.Origin != hub.TurnOriginBotReview {
		t.Error("lead review failed", e, latest.Status, latest.Origin)
	}
}

func botReviewFixture(t *testing.T, url string, auto bool, rounds int) (*product.HubService, hub.CompanionProfile, string, string, hub.Worker) {
	t.Helper()
	ctx := t.Context()
	app, err := Open(ctx, Config{OpenStores: LocalStores, OpenMemory: LocalMemory, OpenBindings: LocalBindings, DataDirectory: filepath.Join(t.TempDir(), "private"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: url + "/chat", Model: "gpt-5.6"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeApp(t, app) })
	s := app.Service
	account := hub.LocalCompanionOwner
	ws := t.TempDir()
	save := func(name, role string) hub.CompanionProfile {
		p, e := s.SaveCompanionProfile(ctx, hub.CompanionProfile{OwnerID: account, Name: name, Role: role, Target: app.Targets[0], Workspace: ws, Enabled: true, PermissionPolicy: hub.PermissionAsk}, 0)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	p, q := save("总助", "LEAD-RULE-79"), save("制单", "出库校验")
	l, err := s.OpenCompanion(ctx, account, p.ID, true, p)
	if err != nil {
		t.Fatal(err)
	}
	lead := l.SessionID
	d, err := s.Teams.CreateTeam(ctx, lead)
	if err != nil {
		t.Fatal(err)
	}
	team := d.Team.ID
	w, err := s.AddWorkerWithOptions(ctx, lead, team, "", product.WorkerAddOptions{CompanionID: q.ID, Target: app.Targets[0], AccountAndBillingApproved: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, sid := range []string{lead, w.SessionID} {
		if err = s.EnableDurableWaits(ctx, sid, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.ConfigureBotAutoWake(ctx, lead, auto, rounds); err != nil {
		t.Fatal(err)
	}

	return s, p, lead, team, w
}

// A user-directed lead can intervene on the next boundary even when the
// worker was never asked to report and automatic wakes are disabled.
func TestBotRequestCheckBeforeNextStep(t *testing.T) {
	ctx := t.Context()
	var workerCalls, leadCalls, toolCalls atomic.Int32
	var address atomic.Value
	ready, release := make(chan struct{}), make(chan struct{})
	checkID := regexp.MustCompile(`check-[a-f0-9]{32}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Messages json.RawMessage `json:"messages"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		text := string(input.Messages)
		tool := func(args string) {
			reply := httptest.NewRecorder()
			waitReply(reply, "hub_team", args, "")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Replace(reply.Body.String(), "wait-call", fmt.Sprintf("spot-%d", toolCalls.Add(1)), 1)))
		}
		if strings.Contains(text, "LEAD-MONITOR") {
			if strings.Contains(text, "PRIVATE-LIST") {
				t.Error("copied raw worker context")
			}
			switch leadCalls.Add(1) {
			case 1:
				tool(address.Load().(string))
			case 2:
				id := checkID.FindString(text)
				if id == "" || !strings.Contains(text, "SAMPLE-A") {
					t.Error("lead did not receive brief")
					waitReply(w, "", "", "missing")
					return
				}
				tool(`{"action":"guide","check_id":"` + id + `","body":"new rule B","decision":"revise"}`)
			case 3:
				waitReply(w, "", "", "handled")
			default:
				t.Error("extra lead call")
				waitReply(w, "", "", "stop")
			}
			return
		}
		switch workerCalls.Add(1) {
		case 1:
			close(ready)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			case <-time.After(8 * time.Second):
				t.Error("no question delivered")
				return
			}
			tool(`{"action":"digest"}`)
		case 2:
			if !strings.Contains(text, "[Live Bot check]") || !strings.Contains(text, "CHECK-SOURCE") || strings.Contains(text, "LEAD-RULE-79") {
				t.Error("missing or overbroad live request")
			}
			tool(`{"action":"check_in","body":"SAMPLE-A"}`)
		case 3:
			if !strings.Contains(text, "new rule B") || strings.Contains(text, "[Live Bot check]") {
				t.Error("missed correction or repeated prompt")
			}
			waitReply(w, "", "", "work completed with B")
		default:
			t.Error("extra worker call")
			waitReply(w, "", "", "stop")
		}
	}))
	t.Cleanup(server.Close)
	s, p, lead, team, worker := botReviewFixture(t, server.URL, false, 0)
	task, err := s.Teams.EnqueueWorker(ctx, lead, team, worker.ID, "PRIVATE-LIST", nil)
	if err != nil {
		t.Fatal(err)
	}
	address.Store(fmt.Sprintf(`{"action":"request_check","worker_id":"%s","task_id":"%s","body":"CHECK-SOURCE"}`, worker.ID, task.ID))
	if err = s.Teams.Resume(ctx, lead, team, worker.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("worker didn't start")
	}
	if _, err = s.SubmitCompanion(ctx, hub.LocalCompanionOwner, p.ID, "LEAD-MONITOR", true, p); err != nil {
		t.Fatal(err)
	}
	var released, guided bool
	grants := 0
	deadline := time.Now().Add(12 * time.Second)
	for s.Teams.Status(worker.ID).Active || s.Runtime.SessionActive(lead) {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		snap, e := s.BotOverview(ctx, lead)
		if e != nil || len(snap.Workers) != 1 {
			t.Fatal(snap, e)
		}
		state := snap.Workers[0].WaitState
		if state == "check_requested" && !released {
			released = true
			close(release)
		}
		if state == "check_in" {
			guided = true
		}
		for _, id := range []string{lead, worker.SessionID} {
			pp, e := s.PendingApprovals(ctx, id)
			if e != nil {
				t.Fatal(e)
			}
			for _, a := range pp {
				if a.ToolName != "hub_team" || grants >= 3 {
					t.Fatal("unexpected approval")
				}
				if strings.HasPrefix(a.Effect.Description, "Reply to live worker check ") && !guided {
					continue
				}
				if e = s.RespondApproval(ctx, id, a.ID, true); e != nil {
					t.Fatal(e)
				}
				grants++
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	jobs, e := s.Teams.WorkerTasks(ctx, lead, team, worker.ID, 0, 3)
	if e != nil || len(jobs.Tasks) != 1 || jobs.Tasks[0].ID != task.ID || jobs.Tasks[0].Status != engine.Succeeded {
		t.Fatalf("wrong task or status: %+v, %v", jobs, e)
	}
	if !released || !guided || grants != 3 || workerCalls.Load() != 3 || leadCalls.Load() != 3 || s.Delegation.State(lead).WakesUsed != 0 {
		t.Fatalf("grants=%d requests=%d/%d", grants, workerCalls.Load(), leadCalls.Load())
	}
}
