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
	for _, mode := range []string{"local", "escalate", "stop-manager", "verify-id", "batch"} {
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
					case mode == "batch":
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
					if workerCalls.Add(1) == 1 {
						send(`{"action":"check_in","body":"SAMPLE-44","timeout_ms":8000}`)
					} else {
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
			if mode == "batch" {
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
			managerApprovals := 0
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
			if mode == "stop-manager" {
				if !stopped || check.Status != engine.Failed || workerCalls.Load() != 1 {
					t.Fatal("manager stop allowed work", stopped, check, workerCalls.Load())
				}
			} else if check.Status != engine.Succeeded || workerCalls.Load() != 2 || int(managerCalls.Load()) != 3+expected-2*count {
				t.Fatalf("status=%v outcome=%+v calls=%d/%d manager=%+v", check.Status, check.Outcome, workerCalls.Load(), managerCalls.Load(), s.Teams.Status(manager.ID))
			}
			if v := slots.Snapshot(); v.ActiveGlobal != 0 || v.Queued != 0 {
				t.Error("leaked participants", v)
			}
		})
	}
}
