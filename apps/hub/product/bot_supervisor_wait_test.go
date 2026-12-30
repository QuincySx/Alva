package product

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestBotSupervisorProgressIsBoundedByActivityAndExplicitTimeout(t *testing.T) {
	for _, mode := range []string{"cross-team", "other", "idle", "explicit", "ceiling", "repeat", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var h botSplitChat
				defer h.close()
				key := reviewTeam{lead: "lead", team: "team", supervisor: "mgr", execution: "mgr-a"}
				owner := reviewOwner{key, "dev", "d", "task", "turn", "worker-run"}
				w := &workerReview{split: &h, session: key.supervisor, execution: key.execution}
				limit := time.Minute
				if mode == "explicit" {
					limit = 20 * time.Second
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				result := make(chan workerGuidance, 1)
				done := make(chan error, 1)
				go func() {
					a, e := h.checkWithin(ctx, owner, "dev", "sample", 20*time.Second, limit, nil)
					result <- a
					done <- e
				}()
				synctest.Wait()
				q, e := h.review(ctx, key, 0)
				if e != nil || len(q.Checks) != 1 {
					t.Fatal(q, e)
				}
				id := q.Checks[0].CheckID
				w.batch = &supervisorBatch{room: key, open: map[string]bool{id: true}}
				time.Sleep(12 * time.Second)
				switch mode {
				case "other":
					h.progress(key.supervisor, "wrong")
				case "idle":
				case "cancel":
					cancel()
				default:
					w.progress(1)
				}
				time.Sleep(10 * time.Second)
				synctest.Wait()
				switch mode {
				case "cross-team":
					if err := h.guide(ctx, owner, id, "proceed", "ok"); err != nil {
						t.Fatal(err)
					}
					if v := <-result; v.Status != "answered" {
						t.Fatal(v)
					}
					if e := <-done; e != nil {
						t.Fatal(e)
					}
					return
				case "repeat":
					w.progress(1)
					time.Sleep(11 * time.Second)
				case "ceiling":
					for i := 0; i < 4; i++ {
						w.progress(0)
						time.Sleep(10 * time.Second)
					}
				case "cancel":
					if e := <-done; !errors.Is(e, context.Canceled) {
						t.Fatal(e)
					}
					return
				}
				synctest.Wait()
				select {
				case v := <-result:
					if v.Status != "unanswered" {
						t.Fatal(v)
					}
				default:
					t.Fatal("wait extended without live progress")
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				w.progress(0)
				if err := h.guide(ctx, owner, id, "proceed", "late"); !errors.Is(err, errStaleReview) {
					t.Fatal(err)
				}
				if err := w.includeReports(ctx, &abi.ModelRequest{}); !errors.Is(err, errStaleReview) {
					t.Fatal("waited for expired sample", err)
				}
			})
		})
	}
}

func TestBotSupervisorExitSignalRespectsTeamAndDistinctAssignments(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var h botSplitChat
		defer h.close()
		key := reviewTeam{lead: "ceo", team: "team", supervisor: "cto", execution: "cto-started"}
		h.watchReports(key, "cto-task")
		result := make(chan error, 1)
		go func() {
			_, err := h.awaitReview(context.Background(), key, time.Minute, 3, map[string]bool{"reviewed": true})
			result <- err
		}()
		synctest.Wait()
		h.reportFailed("other", "cto-task", "other-team")
		h.reportFailed("team", "cfo-task", "other-manager")
		h.reportFailed("team", "cto-task", "reviewed")
		h.reportFailed("team", "cto-task", "unfinished")
		h.reportFailed("team", "cto-task", "unfinished")
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatal("premature release", err)
		default:
		}
		h.reportFailed("team", "cto-task", "last")
		synctest.Wait()
		select {
		case err := <-result:
			if !errors.Is(err, errMissingReport) {
				t.Fatal(err)
			}
		default:
			t.Fatal("waiter stranded")
		}
		h.workerExited(key.execution)
		h.reportFailed("team", "cto-task", "late")
		if len(h.rooms) != 0 {
			t.Fatal("retained terminated batch")
		}
	})
}

type supervisorRead struct {
	abi.Tool
	name string
}

func (s supervisorRead) Name() string                  { return s.name }
func (s supervisorRead) IsReadOnly(wire.ToolCall) bool { return s.name != "write" }

func TestBotSupervisorFirstBriefWaitUsesDistinctReadProgress(t *testing.T) {
	for _, mode := range []string{"slow", "repeat", "other-team", "other-reviewer", "failed", "write", "poll", "limit", "explicit", "wrong-session", "done", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var h botSplitChat
				defer h.close()
				key := reviewTeam{lead: "ceo", team: "team", supervisor: "cto", execution: "mgr-run"}
				h.watchReports(key, "supervisor")
				w := workerReview{team: key.team, native: "native", session: "member", execution: "member-run", split: &h, checkpoint: true, assignment: hub.WorkerReview{TaskID: "task", SupervisorTaskID: "supervisor"}}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if mode == "other-team" {
					w.team = "elsewhere"
				}
				if mode == "other-reviewer" {
					w.assignment.SupervisorTaskID = "someone-else"
				}
				if mode == "done" {
					w.checkpoint = false
				}
				observe := func(arg string) {
					name := "read"
					if mode == "write" {
						name = "write"
					}
					if mode == "poll" {
						name = "hub_team"
					}
					e := abi.ToolExecutionContext{SessionID: "native", CallID: "call", ActualTool: supervisorRead{name: name}}
					if mode == "wrong-session" {
						e.SessionID = "elsewhere"
					}
					c := wire.ToolCall{ID: "call", Name: name, Arguments: []byte(arg)}
					res := &wire.ToolResult{CallID: "call", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "private material"}}, IsError: mode == "failed"}
					if err := w.AfterTool(ctx, e, c, res); err != nil {
						t.Fatal(err)
					}
				}
				want := 1
				if mode == "explicit" {
					want = 0
				}
				done := make(chan error, 1)
				go func() { _, err := h.awaitReview(ctx, key, 20*time.Second, want, nil); done <- err }()
				synctest.Wait()
				time.Sleep(12 * time.Second)
				observe("one")
				time.Sleep(10 * time.Second)
				synctest.Wait()
				if mode == "slow" || mode == "repeat" || mode == "limit" || mode == "cancel" {
					select {
					case err := <-done:
						t.Fatal("abandoned member still gathering evidence", err)
					default:
					}
					switch mode {
					case "slow":
						owner := reviewOwner{key, "dev", w.session, w.assignment.TaskID, "turn", w.execution}
						go func() { _, _ = h.checkIn(ctx, owner, "dev", "short report", time.Second, nil) }()
						synctest.Wait()
					case "repeat":
						observe("one")
						time.Sleep(11 * time.Second)
					case "limit":
						for _, arg := range []string{"two", "three", "four", "five"} {
							observe(arg)
							time.Sleep(10 * time.Second)
						}
					case "cancel":
						cancel()
					}
					synctest.Wait()
				}
				select {
				case err := <-done:
					if mode == "cancel" && !errors.Is(err, context.Canceled) || mode != "cancel" && err != nil {
						t.Fatal(err)
					}
				default:
					t.Fatal("extended without a distinct successful report read")
				}
				cancel()
				synctest.Wait()
				h.workerExited(key.execution)
				if len(h.rooms) > 0 {
					t.Fatal("leaked wait room")
				}
			})
		})
	}
}

// Dispatching several departments can take most of the first idle period.
// Let each assigned worker signal once as its actual inference begins.
func TestBotSupervisorLateFirstRequest(t *testing.T) {
	for _, mode := range []string{"started", "repeated", "wrong-team", "wrong-manager", "ended", "cancelled", "disabled", "other-session", "expired"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var chat botSplitChat
				defer chat.close()
				key := reviewTeam{lead: "lead", team: "team", supervisor: "cfo", execution: "manager-run"}
				chat.watchReports(key, "manager")
				w := workerReview{team: key.team, session: "accountant", execution: "member-run", native: "native", split: &chat, checkpoint: true, assignment: hub.WorkerReview{TaskID: "report", SupervisorTaskID: "manager"}}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				rt := abi.RuntimeContext{InvocationSessionID: w.native}
				req := &abi.ModelRequest{}
				switch mode {
				case "wrong-team":
					w.team = "other"
				case "wrong-manager":
					w.assignment.SupervisorTaskID = "other"
				case "ended":
					w.checkpoint = false
				case "cancelled":
					cancel()
				case "disabled":
					req.Config.DisableTools = true
				case "other-session":
					rt.InvocationSessionID = "other"
				}
				done := make(chan struct{})
				go func() { _, _ = chat.awaitReview(t.Context(), key, 20*time.Second, 1, nil); close(done) }()
				synctest.Wait()
				time.Sleep(16 * time.Second)
				if mode == "expired" {
					time.Sleep(5 * time.Second)
				}
				_ = w.BeforeModel(ctx, rt, req)
				time.Sleep(9 * time.Second)
				synctest.Wait()
				if mode == "started" || mode == "repeated" {
					select {
					case <-done:
						t.Fatal("abandoned report within 9s of its first request")
					default:
					}
					if mode == "repeated" {
						_ = w.BeforeModel(ctx, rt, req)
					}
					time.Sleep(12 * time.Second)
					synctest.Wait()
				}
				select {
				case <-done:
				default:
					t.Fatal("extended supervisor without fresh work")
				}
				if len(req.Messages) != 0 {
					t.Fatal("injected progress into the model context")
				}
				chat.workerExited(key.execution)
			})
		})
	}
}

func TestBotSupervisorInFlightFirstRequest(t *testing.T) {
	for _, mode := range []string{"slow", "sibling", "explicit", "cancel", "limit", "retry", "wrong-team", "failed"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var chat botSplitChat
				defer chat.close()
				key := reviewTeam{lead: "ceo", team: "team", supervisor: "cto", execution: "mgr"}
				chat.watchReports(key, "manager")
				w := workerReview{team: "team", session: "dev", execution: "run", native: "native", split: &chat, checkpoint: true, assignment: hub.WorkerReview{TaskID: "task", SupervisorTaskID: "manager"}}
				if mode == "wrong-team" {
					w.team = "elsewhere"
				}
				rt := abi.RuntimeContext{InvocationSessionID: "native"}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				wait := func() {
					expected := 1
					if mode == "explicit" {
						expected = 0
					}
					go func() { _, e := chat.awaitReview(ctx, key, 20*time.Second, expected, nil); done <- e }()
					synctest.Wait()
				}
				if mode != "sibling" {
					wait()
				}
				if err := w.BeforeModel(ctx, rt, &abi.ModelRequest{}); err != nil {
					t.Fatal(err)
				}
				run := func(d time.Duration) error {
					return w.WrapModel(ctx, rt, abi.ModelRequest{}, nil, func(context.Context, abi.RuntimeContext, abi.ModelRequest, func(wire.StreamChunk) error) error {
						select {
						case <-time.After(d):
							return nil
						case <-ctx.Done():
							return ctx.Err()
						}
					})
				}
				if mode == "retry" {
					if err := run(time.Second); err != nil {
						t.Fatal(err)
					}
				}
				finished := make(chan struct{})
				go func() { defer close(finished); _ = run(43 * time.Second) }()
				defer func() { cancel(); <-finished; synctest.Wait() }()
				synctest.Wait()
				if mode == "sibling" {
					wait()
				}
				time.Sleep(23 * time.Second)
				synctest.Wait()
				if mode == "retry" || mode == "explicit" || mode == "wrong-team" {
					select {
					case <-done:
					default:
						t.Fatal("extended unrelated or repeated request")
					}
					return
				}
				select {
				case err := <-done:
					t.Fatal("stopped during first inference", err)
				default:
				}
				switch mode {
				case "cancel":
					cancel()
				case "failed":
					chat.reportFailed("team", "manager", "task")
				case "limit":
					time.Sleep(38 * time.Second)
				default:
					time.Sleep(21 * time.Second)
					synctest.Wait()
					select {
					case <-done:
						t.Fatal("no time for the first brief")
					default:
					}
					owner := reviewOwner{key, "dev", w.session, "task", "turn", "run"}
					go func() { _, _ = chat.checkIn(ctx, owner, "dev", "brief", time.Second, nil) }()
				}
				synctest.Wait()
				select {
				case e := <-done:
					if mode == "cancel" && !errors.Is(e, context.Canceled) || mode == "failed" && !errors.Is(e, errMissingReport) || mode != "cancel" && mode != "failed" && e != nil {
						t.Fatal(e)
					}
				default:
					t.Fatal("supervisor still waiting")
				}
			})
		})
	}
}
