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

// One real native run per task on a shared single-slot connection. Only the
// provider is scripted. No prompt, tool grants or responses are injected.
func TestBotSupervisorLocalCorrectionAndEscalation(t *testing.T) {
	for _, mode := range []string{"local", "escalate", "stop-manager", "verify-id", "batch", "redundant-report", "stop-before-check"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			var tools, managerCalls, leadCalls, workerCalls atomic.Int32
			ids := regexp.MustCompile(`check-[a-f0-9]{32}`)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages json.RawMessage `json:"messages"`
					Tools    []struct {
						Function struct {
							Name       string
							Parameters json.RawMessage
						}
					}
				}
				if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); e != nil {
					t.Error(e)
					return
				}
				text := string(req.Messages)
				send := func(args string) {
					reply := httptest.NewRecorder()
					waitReply(reply, "hub_team", args, "")
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte(strings.Replace(reply.Body.String(), "wait-call", fmt.Sprintf("nested-%d", tools.Add(1)), 1)))
				}
				guide := func(body string) {
					id := ids.FindString(text)
					if id == "" {
						t.Error("missing check", text)
						waitReply(w, "", "", "no check")
						return
					}
					if mode == "verify-id" {
						_, afterID, _ := strings.Cut(text, id)
						worker := regexp.MustCompile(`worker-[a-f0-9]{32}`).FindString(afterID)
						if worker == "" {
							t.Error("missing worker ID")
						}
						if managerCalls.Load() == 2 {
							worker = "wrong"
						}
						send(fmt.Sprintf(`{"action":"guide","check_id":"%s","worker_id":"%s","decision":"revise","body":"%s"}`, id, worker, body))
						return
					}
					send(fmt.Sprintf(`{"action":"guide","check_id":"%s","decision":"revise","body":"%s"}`, id, body))
				}
				switch {
				case strings.Contains(text, "[Split Chat:") && !strings.Contains(text, "PRIVATE-CTO"):
					if leadCalls.Add(1) != 1 || mode != "escalate" || !strings.Contains(text, "REQUEST-EXCEPTION") || strings.Contains(text, "RAW-") || strings.Contains(text, "PRIVATE-") {
						t.Error("wrong lead scope", text)
					}
					guide("LIMIT-30")
				case strings.Contains(text, "PRIVATE-CTO"):
					if len(req.Tools) != 1 || req.Tools[0].Function.Name != "hub_team" || strings.Contains(string(req.Tools[0].Function.Parameters), "enqueue") {
						t.Error("manager received project capabilities")
					}
					n := managerCalls.Add(1)
					switch {
					case mode == "batch" || mode == "redundant-report":
						if n != 1 || !strings.Contains(text, "SAMPLE-44") {
							t.Error("unexpected manager invocation", n)
							waitReply(w, "", "", "error")
							return
						}
						guide("LOCAL-20")
					case n == 1:
						send(`{"action":"review","timeout_ms":5000}`)
					case n == 2:
						if !strings.Contains(text, "SAMPLE-44") || strings.Contains(text, "RAW-WORKER") {
							t.Error("wrong manager scope", text)
						}
						if mode == "escalate" {
							send(`{"action":"check_in","body":"REQUEST-EXCEPTION","timeout_ms":5000}`)
						} else {
							guide("LOCAL-20")
						}
					case n == 3 && mode == "verify-id":
						if !strings.Contains(text, "does not match") {
							t.Error("missing corrective guidance")
						}
						guide("LOCAL-20")
					case n == 3 && mode == "escalate":
						if !strings.Contains(text, "LIMIT-30") {
							t.Error("manager missing decision")
						}
						guide("LOCAL-30")
					default:
						if n > 4 || !strings.Contains(text, "answered") {
							t.Error("manager did not finish", n)
						}
						waitReply(w, "", "", "supervised")
					}
				case strings.Contains(text, "RAW-WORKER"):
					if strings.Contains(text, "PRIVATE-CTO") || strings.Contains(text, "LEAD-RULE") || strings.Contains(text, "REQUEST-EXCEPTION") {
						t.Error("report saw supervisor context")
					}
					if n := workerCalls.Add(1); n == 1 {
						send(`{"action":"check_in","body":"SAMPLE-44","timeout_ms":8000}`)
					} else {
						if mode == "redundant-report" && n == 2 {
							if !strings.Contains(text, "checkpoint_complete") {
								t.Error("missing terminal checkpoint receipt")
							}
							send(`{"action":"check_in","body":"FINAL-20"}`)
							return
						}
						if mode == "redundant-report" && !strings.Contains(text, "already completed") {
							t.Error("no local correction for the redundant report")
						}
						want := "LOCAL-20"
						if mode == "escalate" {
							want = "LOCAL-30"
						}
						if !strings.Contains(text, want) || mode == "stop-manager" {
							t.Error("unreviewed or misrouted delivery", text)
						}
						waitReply(w, "", "", "delivered "+want)
					}
				default:
					t.Error("unrecognized role", text)
					waitReply(w, "", "", "unknown")
				}
			}))
			t.Cleanup(server.Close)
			s, p, lead, team, dev := botReviewFixture(t, server.URL, true, 2)
			if e := s.ConfigureBotWakePolicy(ctx, lead, product.AutoWakePolicy{Enabled: true, ChecksOnly: true, MaxWakes: 2}); e != nil {
				t.Fatal(e)
			}
			slots := sharedBotConnection{product.NewAdmissionScheduler(product.SchedulerConfig{PerConnectionLimit: 1})}
			s.Runtime.SetAdmissionScheduler(slots)
			manager, e := s.AddWorker(ctx, lead, team, "CTO", p.Target, true)
			if e != nil {
				t.Fatal(e)
			}
			for _, sid := range []string{dev.SessionID, manager.SessionID} {
				if e = s.SetPermissionPolicy(ctx, sid, hub.PermissionAsk, false); e != nil {
					t.Fatal(e)
				}
			}
			queue := func(w hub.Worker, a hub.WorkerAssignment) hub.WorkerTask {
				job, e := s.EnqueueWorkerAssignment(ctx, lead, team, w.ID, a)
				if e != nil {
					t.Fatal(e)
				}
				return job
			}
			count := 0
			if mode == "batch" || mode == "redundant-report" || mode == "stop-before-check" {
				count = 1
			}
			sup := queue(manager, hub.WorkerAssignment{Scope: "PRIVATE-CTO", Supervise: true, ReviewCount: count})
			child := queue(dev, hub.WorkerAssignment{Scope: "RAW-WORKER", SupervisorTaskID: sup.ID, Checkpoint: "one sample"})
			for _, w := range []hub.Worker{dev, manager} {
				if e = s.Teams.Resume(ctx, lead, team, w.ID); e != nil {
					t.Fatal(e)
				}
			}
			stopped := false
			managerApprovals, workerApprovals := 0, 0
			deadline := time.Now().Add(14 * time.Second)
			for s.Teams.Status(manager.ID).Active || s.Teams.Status(dev.ID).Active || s.Runtime.SessionActive(lead) {
				if time.Now().After(deadline) {
					t.Fatalf("stalled %#v %#v slots=%+v", s.Teams.Status(dev.ID), s.Teams.Status(manager.ID), slots.Snapshot())
				}
				for _, sid := range []string{dev.SessionID, manager.SessionID, lead} {
					pp, e := s.PendingApprovals(ctx, sid)
					if e != nil {
						t.Fatal(e)
					}
					for _, a := range pp {
						if a.ToolName != "hub_team" {
							t.Fatal(a.ToolName)
						}
						if sid == dev.SessionID {
							workerApprovals++
						}
						if sid == manager.SessionID && strings.HasPrefix(a.Effect.Description, "Reply to live") {
							managerApprovals++
							view, err := s.BotOverview(ctx, lead)
							if err != nil {
								t.Fatal(err)
							}
							state := ""
							for _, item := range view.Workers {
								if item.ID == dev.ID {
									state = item.WaitState
								}
							}
							if state != "supervisor_check" {
								t.Fatalf("expected local review, got %q", state)
							}
						}
						if mode == "stop-before-check" && sid == dev.SessionID && !stopped {
							if e = s.Teams.Stop(ctx, lead, team, manager.ID); e != nil {
								t.Fatal(e)
							}
							for s.Teams.Status(manager.ID).Active && time.Now().Before(deadline) {
								time.Sleep(5 * time.Millisecond)
							}
							stopped = true
						}
						if mode == "stop-manager" && sid == manager.SessionID && strings.HasPrefix(a.Effect.Description, "Reply to live") {
							if e = s.Teams.Stop(ctx, lead, team, manager.ID); e != nil {
								t.Fatal(e)
							}
							stopped = true
							continue
						}
						if e = s.RespondApproval(ctx, sid, a.ID, true); e != nil {
							t.Fatal(e)
						}
					}
				}
				time.Sleep(5 * time.Millisecond)
			}
			page, e := s.Teams.WorkerTasks(ctx, lead, team, dev.ID, 0, 2)
			if e != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != child.ID {
				t.Fatal(e, page)
			}
			check := page.Tasks[0]
			expected := 0
			if mode == "escalate" {
				expected = 1
			}
			if state := s.Delegation.State(lead); state.Pending || state.WakesUsed != expected || int(leadCalls.Load()) != expected {
				t.Fatal("unexpected CEO wake", state)
			}
			if mode == "verify-id" {
				if managerApprovals != 1 {
					t.Fatalf("expected only the valid guide to ask, got %d", managerApprovals)
				}
				expected++
			}
			wantWorkerCalls := int32(2)
			if mode == "redundant-report" {
				wantWorkerCalls = 3
				if workerApprovals != 1 || managerApprovals != 1 {
					t.Fatalf("redundant approval: %d/%d", workerApprovals, managerApprovals)
				}
			}
			if mode == "stop-manager" || mode == "stop-before-check" {
				if !stopped || check.Status != engine.Failed || workerCalls.Load() != 1 {
					t.Fatal("manager stop allowed work", stopped, check, workerCalls.Load())
				}
			} else if check.Status != engine.Succeeded || workerCalls.Load() != wantWorkerCalls || int(managerCalls.Load()) != 3+expected-2*count {
				t.Fatalf("status=%v outcome=%+v calls=%d/%d manager=%+v", check.Status, check.Outcome, workerCalls.Load(), managerCalls.Load(), s.Teams.Status(manager.ID))
			}
			if v := slots.Snapshot(); v.ActiveGlobal != 0 || v.Queued != 0 {
				t.Error("leaked participants", v)
			}
		})
	}
}

// Preserve a successful supervisor enqueue across the model's malformed
// second call. The duplicate field must be rejected before the SDK asks
// for permission, without parsing either value as the selected checkpoint.
func TestBotSupervisorCorrectOnlyInvalidAssignment(t *testing.T) {
	ctx := t.Context()
	var calls atomic.Int32
	var ids atomic.Value
	type roster struct{ team, supervisor, member string }
	taskID := regexp.MustCompile(`task-[a-f0-9]{32}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Messages json.RawMessage }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&in); err != nil {
			t.Error(err)
			return
		}
		n := calls.Add(1)
		messages := string(in.Messages)
		workers := ids.Load().(roster)
		var args string
		switch n {
		case 1:
			args = fmt.Sprintf(`{"action":"enqueue","team_id":"%s","worker_id":"%s","scope":"review","supervise":true,"review_count":1}`, workers.team, workers.supervisor)
		case 2, 3:
			id := taskID.FindString(messages)
			if id == "" {
				t.Error("missing approved task")
				waitReply(w, "", "", "error")
				return
			}
			fields := `"checkpoint":"first","checkpoint":"second"`
			if n == 3 {
				if !strings.Contains(messages, "duplicate JSON key") {
					t.Error("missing strict rejection")
				}
				fields = `"checkpoint":"corrected"`
			}
			args = fmt.Sprintf(`{"action":"enqueue","team_id":"%s","worker_id":"%s","scope":"member","supervisor_task_id":"%s",%s}`, workers.team, workers.member, id, fields)
		default:
			if n != 4 {
				t.Error("extra calls", n)
			}
			waitReply(w, "", "", "queued")
			return
		}
		response := httptest.NewRecorder()
		waitReply(response, "hub_team", args, "")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(strings.Replace(response.Body.String(), "wait-call", fmt.Sprintf("queue-%d", n), 1)))
	}))
	t.Cleanup(server.Close)
	s, p, lead, team, member := botReviewFixture(t, server.URL, false, 1)
	manager, err := s.AddWorker(ctx, lead, team, "CTO", p.Target, true)
	if err != nil {
		t.Fatal(err)
	}
	ids.Store(roster{team, manager.ID, member.ID})
	if _, err = s.SubmitCompanion(ctx, hub.LocalCompanionOwner, p.ID, "dispatch", true, p); err != nil {
		t.Fatal(err)
	}
	approvals := 0
	end := time.Now().Add(10 * time.Second)
	for s.Runtime.SessionActive(lead) {
		if time.Now().After(end) {
			t.Fatal("lead stuck")
		}
		pp, e := s.PendingApprovals(ctx, lead)
		if e != nil {
			t.Fatal(e)
		}
		for _, a := range pp {
			if a.ToolName != "hub_team" || calls.Load() == 2 {
				t.Fatalf("invalid approval on step %d", calls.Load())
			}
			approvals++
			if e = s.RespondApproval(ctx, lead, a.ID, true); e != nil {
				t.Fatal(e)
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	task := func(w hub.Worker) hub.WorkerTask {
		page, e := s.Teams.WorkerTasks(ctx, lead, team, w.ID, 0, 2)
		if e != nil || len(page.Tasks) != 1 || page.Tasks[0].Status != hub.TaskQueued {
			t.Fatal(w.Name, e, page)
		}
		return page.Tasks[0]
	}
	if calls.Load() != 4 || approvals != 2 {
		t.Fatalf("calls=%d approvals=%d", calls.Load(), approvals)
	}
	parent, child := task(manager), task(member)
	if !parent.Supervise || child.SupervisorTaskID != parent.ID || child.Checkpoint != "corrected" {
		t.Fatal(parent, child)
	}
}

// The lead cannot create a half-linked team by omitting a checkpoint. The
// corrected request consumes one approval, never starts work and retains
// the same per-worker isolation as individually approved enqueues.
func TestBotSupervisorEnqueueReviewConsent(t *testing.T) {
	for _, approve := range []bool{false, true} {
		t.Run(fmt.Sprint(approve), func(t *testing.T) {
			ctx := t.Context()
			var count atomic.Int32
			var request atomic.Value
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in struct{ Messages json.RawMessage }
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&in); err != nil {
					t.Error(err)
					return
				}
				n := count.Add(1)
				if n > 2 {
					if approve && (!strings.Contains(string(in.Messages), "supervisor_task_id") || !strings.Contains(string(in.Messages), "Linked.")) {
						t.Error("missing receipt")
					}
					waitReply(w, "", "", "end")
					return
				}
				args := request.Load().(string)
				if n == 1 {
					args = strings.Replace(args, `,"checkpoint":"one"`, "", 1)
				} else if !strings.Contains(string(in.Messages), "reports[0].checkpoint") {
					t.Error("missing correction")
				}
				reply := httptest.NewRecorder()
				waitReply(reply, "hub_team", args, "")
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(strings.Replace(reply.Body.String(), "wait-call", fmt.Sprintf("group-%d", n), 1)))
			}))
			t.Cleanup(srv.Close)
			s, p, lead, team, member := botReviewFixture(t, srv.URL, false, 1)
			manager, err := s.AddWorker(ctx, lead, team, "CTO", p.Target, true)
			if err != nil {
				t.Fatal(err)
			}
			request.Store(fmt.Sprintf(`{"action":"enqueue_review","team_id":"%s","worker_id":"%s","scope":"check","reports":[{"worker_id":"%s","scope":"deliver","checkpoint":"one"}]}`, team, manager.ID, member.ID))
			if _, err = s.SubmitCompanion(ctx, hub.LocalCompanionOwner, p.ID, "dispatch", true, p); err != nil {
				t.Fatal(err)
			}
			approvals := 0
			end := time.Now().Add(10 * time.Second)
			for s.Runtime.SessionActive(lead) {
				if time.Now().After(end) {
					t.Fatal("stuck")
				}
				pending, e := s.PendingApprovals(ctx, lead)
				if e != nil {
					t.Fatal(e)
				}
				for _, a := range pending {
					if a.ToolName != "hub_team" || !a.Effect.Billable || !strings.Contains(a.Effect.Description, "Queue one supervisor") || count.Load() != 2 {
						t.Fatal("unexpected approval", a.ToolName, a.Effect)
					}
					approvals++
					if e = s.RespondApproval(ctx, lead, a.ID, approve); e != nil {
						t.Fatal(e)
					}
				}
				time.Sleep(5 * time.Millisecond)
			}
			if approvals != 1 || count.Load() > 3 || approve && count.Load() != 3 {
				t.Fatal("unexpected approvals or extra inference", approvals, count.Load())
			}
			var parent string
			for _, w := range []hub.Worker{manager, member} {
				q, e := s.Teams.WorkerTasks(ctx, lead, team, w.ID, 0, 2)
				if e != nil || !approve && len(q.Tasks) != 0 || approve && len(q.Tasks) != 1 {
					t.Fatal(q, e)
				}
				if !approve {
					continue
				}
				job := q.Tasks[0]
				if job.Status != hub.TaskQueued || job.TurnID != "" {
					t.Fatal("implicit execution", job)
				}
				if w.ID == manager.ID {
					if !job.Supervise || job.ReviewCount != 1 {
						t.Fatal(job)
					}
					parent = job.ID
				} else if parent == "" || job.SupervisorTaskID != parent || job.Checkpoint != "one" {
					t.Fatal(job)
				}
			}
		})
	}
}
