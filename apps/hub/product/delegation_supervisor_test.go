package product

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/host"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/QuincySx/Alva/sdk/agent/security"
)

type delegationTestAdapter struct {
	engine.Runtime
	mu      sync.Mutex
	onStart func(ctx context.Context, req engine.Request, emit func(engine.Event) error) error
}

func (a *delegationTestAdapter) Capabilities() engine.Capabilities {
	return engine.Capabilities{Streaming: true, Resume: true, Cancel: true, ToolControl: true, DurableWaits: true}
}

func (a *delegationTestAdapter) Cancel(_ context.Context, _ string) error { return nil }

func (a *delegationTestAdapter) Execute(ctx context.Context, req engine.Request, emit func(engine.Event) error) error {
	a.mu.Lock()
	fn := a.onStart
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, req, emit)
	}
	if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: "native-" + req.OwnerID}); err != nil {
		return err
	}
	if err := emit(engine.Event{Kind: engine.Message, ID: "msg-default", Text: "ok"}); err != nil {
		return err
	}
	return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: "native-" + req.OwnerID})
}

func delegationFixture(t *testing.T, onStart func(context.Context, engine.Request, func(engine.Event) error) error) (*HubService, *host.ApprovalBroker) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	store, err := productstore.Open(t.Context(), filepath.Join(dir, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := session.Open(t.Context(), filepath.Join(dir, "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	rt := hub.NewWithWaits(store)
	adapter := &delegationTestAdapter{onStart: onStart}
	if err = rt.Register("alva", adapter); err != nil {
		t.Fatal(err)
	}
	approvals := host.NewApprovalBroker(16)
	questions, err := host.NewQuestionBroker(16)
	if err != nil {
		t.Fatal(err)
	}
	target := hub.Target{EngineID: "alva", ModelID: "gpt-5.6", ProviderID: "openai", AccountSource: "env", BillingRoute: "api.openai.com"}
	service, err := NewHubServiceWithDependencies(HubServiceDependencies{
		Store:         store,
		Runtime:       rt,
		Repository:    repo,
		DefaultTarget: target,
		DataDirectory: dir,
		Approvals:     approvals,
		Questions:     questions,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = service.Teams.Close(ctx)
		_ = rt.Close(ctx)
	})
	return service, approvals
}

func TestTeamPendingInteractionsAggregatesApprovalsQuestionsAndWaiting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var (
		w1Session string
		w2Session string
		mu        sync.Mutex
	)
	approvalRequested := make(chan struct{}, 1)
	releaseW1 := make(chan struct{})
	var s *HubService
	var approvals *host.ApprovalBroker

	s, approvals = delegationFixture(t, func(runCtx context.Context, req engine.Request, emit func(engine.Event) error) error {
		mu.Lock()
		isW1 := req.OwnerID == w1Session
		isW2 := req.OwnerID == w2Session
		mu.Unlock()
		nativeID := "native-" + req.OwnerID
		if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: nativeID}); err != nil {
			return err
		}
		if isW1 {
			go func() {
				_, _ = approvals.Approve(runCtx, security.ApprovalRequest{
					SessionID:    nativeID,
					RunID:        "run-w1",
					CallID:       "call-w1-approval",
					ToolName:     "write_file",
					InputSummary: "approve worker 1 write",
				})
			}()
			select {
			case approvalRequested <- struct{}{}:
			default:
			}
			select {
			case <-releaseW1:
			case <-runCtx.Done():
				return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Cancelled, SessionID: nativeID})
			}
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: nativeID})
		}
		if isW2 {
			return emit(engine.Event{
				Kind:      engine.Completed,
				Outcome:   engine.Waiting,
				SessionID: nativeID,
				Wait:      &engine.WaitCheckpoint{Revision: 1, Requests: 1, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()},
			})
		}
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: nativeID})
	})

	lead, err := s.Create(ctx, "Lead", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	w1, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "approver-worker", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "waiting-worker", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	w1Session, w2Session = w1.SessionID, w2.SessionID
	mu.Unlock()

	if err = s.Store.SetDurableWaits(ctx, w2.SessionID, true); err != nil {
		t.Fatal(err)
	}
	first, err := s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, w1.ID, "needs approval", []hub.ResourceClaim{{Path: "a", Write: true}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, w2.ID, "enters waiting", []hub.ResourceClaim{{Path: "b", Write: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w1.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w2.ID); err != nil {
		t.Fatal(err)
	}

	<-approvalRequested
	// Later queued work must not replace the active Turn being reviewed.
	for _, worker := range []hub.Worker{w1, w2} {
		if _, e := s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, worker.ID, "later task", nil); e != nil {
			close(releaseW1)
			t.Fatal(e)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	var items []WorkerPendingInteraction
	for time.Now().Before(deadline) {
		items, err = s.TeamPendingInteractions(ctx, lead.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 2 {
			hasApproval := false
			hasWaiting := false
			for _, item := range items {
				if item.WorkerID == w1.ID && len(item.Interactions) == 1 {
					hasApproval = true
				}
				if item.WorkerID == w2.ID && item.Status == engine.Waiting {
					hasWaiting = true
				}
			}
			if hasApproval && hasWaiting {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	tool := &TeamTool{Service: s, ProductID: lead.ID}
	digest, dErr := tool.teamDigest(ctx, s.Teams.Store)
	snap, snapErr := s.BotOverview(ctx, lead.ID)
	close(releaseW1)
	if dErr != nil || len(digest.Workers) != 2 {
		t.Fatalf("digest: %+v %v", digest, dErr)
	}
	for _, w := range digest.Workers {
		if w.Queued != 1 || w.ID == w1.ID && (w.Pending != 1 || w.WaitState != "permission" || w.TaskSeq != first.Sequence) || w.ID == w2.ID && (w.WaitState != "waiting" || w.TaskSeq != second.Sequence) {
			t.Fatalf("digest confused live and queued work: %+v", w)
		}
	}
	if snapErr != nil || len(snap.Workers) != 2 {
		t.Fatalf("overview: %v %v", snap, snapErr)
	}
	want := map[string]string{w1.ID: first.ID, w2.ID: second.ID}
	for _, item := range items {
		if item.TaskID != want[item.WorkerID] || item.TurnID == "" {
			t.Errorf("pending task mismatch: %+v", item)
		}
	}
	for _, item := range snap.Workers {
		if item.TaskID != want[item.ID] || item.TaskStatus == hub.TaskQueued {
			t.Errorf("overview selected queue tail: %+v", item)
		}
	}
	if len(items) != 2 {
		d2, d2Err := s.Store.Detail(ctx, w2.SessionID)
		t.Fatalf("expected 2 aggregated worker pending interactions, got %+v (w1Pump=%+v w2Pump=%+v w2Detail=%+v d2Err=%v)", items, s.Teams.Status(w1.ID), s.Teams.Status(w2.ID), d2.Session.Status, d2Err)
	}
}

func TestDelegationSupervisorAutoWakeCoalesceBusyLatchStopAndBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var (
		leadID    string
		mu        sync.Mutex
		leadBusy  bool
		leadGate  chan struct{}
		leadReqs  []string
		leadWakeC = make(chan string, 16)
	)
	s, _ := delegationFixture(t, func(runCtx context.Context, req engine.Request, emit func(engine.Event) error) error {
		nativeID := "native-" + req.OwnerID
		if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: nativeID}); err != nil {
			return err
		}
		mu.Lock()
		isLead := req.OwnerID == leadID
		busy := leadBusy
		gate := leadGate
		if isLead {
			leadReqs = append(leadReqs, req.Prompt)
		}
		mu.Unlock()

		if isLead && busy && gate != nil {
			select {
			case <-gate:
			case <-runCtx.Done():
				return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Cancelled, SessionID: nativeID})
			}
		}
		if err := emit(engine.Event{Kind: engine.Message, ID: "msg-1", Text: "done"}); err != nil {
			return err
		}
		if err := emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: nativeID}); err != nil {
			return err
		}
		if isLead && strings.Contains(req.Prompt, "[DelegationSupervisor auto-wake digest.") {
			leadWakeC <- req.Prompt
		}
		return nil
	})

	lead, err := s.Create(ctx, "Mira Lead", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	leadID = lead.ID
	mu.Unlock()

	s.Delegation.ConfigureAutoWake(lead.ID, AutoWakePolicy{Enabled: true, MaxWakes: 99})
	if st := s.Delegation.State(lead.ID); st.MaxWakes != MaxAutoWakeBudget {
		t.Fatalf("expected MaxWakes clamped to %d, got %d", MaxAutoWakeBudget, st.MaxWakes)
	}
	s.Delegation.ConfigureAutoWake(lead.ID, AutoWakePolicy{Enabled: true, MaxWakes: 2})

	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	w1, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "w1", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "w2", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}

	// 1) Coalescing: both workers finish simultaneously -> ONE bounded (<4 KiB) wake Turn!
	if _, err = s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, w1.ID, "task 1", []hub.ResourceClaim{{Path: "p1", Write: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, w2.ID, "task 2", []hub.ResourceClaim{{Path: "p2", Write: true}}); err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w1.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w2.ID); err != nil {
		t.Fatal(err)
	}

	select {
	case prompt := <-leadWakeC:
		if len(prompt) > maxAutoWakePromptBytes {
			t.Fatalf("auto-wake prompt exceeded 4 KiB: %d", len(prompt))
		}
		if !strings.Contains(prompt, w1.ID) || !strings.Contains(prompt, w2.ID) {
			t.Fatalf("coalesced digest missing workers: %s", prompt)
		}
	case <-time.After(5 * time.Second):
		ld, lErr := s.Store.Detail(ctx, lead.ID)
		t.Fatalf("timed out waiting for coalesced Lead auto-wake (state=%+v w1=%+v w2=%+v leadStatus=%q lErr=%v)", s.Delegation.State(lead.ID), s.Teams.Status(w1.ID), s.Teams.Status(w2.ID), ld.Session.Status, lErr)
	}
	select {
	case extra := <-leadWakeC:
		t.Fatalf("expected coalesced single wake, got extra wake: %s", extra)
	case <-time.After(120 * time.Millisecond):
	}
	if st := s.Delegation.State(lead.ID); st.WakesUsed != 1 {
		t.Fatalf("expected WakesUsed=1, got %+v", st)
	}

	// 2) Busy Lead latches pending wake and drains ONCE when Lead Turn completes.
	gate := make(chan struct{})
	mu.Lock()
	leadBusy = true
	leadGate = gate
	mu.Unlock()
	start, err := s.Turns.Send(ctx, lead.ID, "user turn while workers run", nil)
	if err != nil {
		t.Fatal(err)
	}
	if st := s.Delegation.State(lead.ID); st.WakesUsed != 0 {
		t.Fatalf("user Turn did not reset WakesUsed, got %+v", st)
	}

	if _, err = s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, w1.ID, "task while lead busy", []hub.ResourceClaim{{Path: "p1", Write: true}}); err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w1.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s.Delegation.State(lead.ID).Pending {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !s.Delegation.State(lead.ID).Pending {
		t.Fatal("expected Pending=true while Lead is busy")
	}
	mu.Lock()
	leadBusy = false
	mu.Unlock()
	close(gate)
	if runErr := <-start.Done; runErr != nil {
		t.Fatal(runErr)
	}
	select {
	case <-leadWakeC:
	case <-time.After(5 * time.Second):
		t.Fatal("latched pending wake did not drain after Lead finished")
	}

	// 3) Budget cap: MaxWakes=2 -> second wake fires, third wake is refused!
	s.Delegation.NotifyWorkerUpdate(lead.ID, w1.ID, "second wake")
	select {
	case <-leadWakeC:
	case <-time.After(5 * time.Second):
		t.Fatal("second wake within budget did not fire")
	}
	waitIdle(t, s, lead.ID)
	s.Delegation.NotifyWorkerUpdate(lead.ID, w1.ID, "over budget")
	select {
	case extra := <-leadWakeC:
		t.Fatalf("wake exceeded MaxWakes=2 budget: %s", extra)
	case <-time.After(120 * time.Millisecond):
	}

	// 4) Explicit Stop suppresses automatic wakes until next user Turn.
	s.Delegation.ResetUserTurnBudget(lead.ID)
	s.Delegation.NoteLeadStopped(lead.ID)
	s.Delegation.NotifyWorkerUpdate(lead.ID, w1.ID, "after stop")
	select {
	case extra := <-leadWakeC:
		t.Fatalf("explicitly stopped Lead woke automatically: %s", extra)
	case <-time.After(120 * time.Millisecond):
	}
}

func TestTurnsStopWithChildrenCancelsLeadAndAllWorkersCleanly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	started := make(chan string, 4)
	s, _ := delegationFixture(t, func(runCtx context.Context, req engine.Request, emit func(engine.Event) error) error {
		nativeID := "native-" + req.OwnerID
		if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: nativeID}); err != nil {
			return err
		}
		started <- req.OwnerID
		<-runCtx.Done()
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Cancelled, SessionID: nativeID})
	})

	lead, err := s.Create(ctx, "Lead", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Delegation.ConfigureAutoWake(lead.ID, AutoWakePolicy{Enabled: true, MaxWakes: 4})
	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	w1, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "child-1", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "child-2", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}

	leadStart, err := s.Turns.Send(ctx, lead.ID, "lead long run", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, w1.ID, "w1 long", []hub.ResourceClaim{{Path: "a", Write: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, w2.ID, "w2 long", []hub.ResourceClaim{{Path: "b", Write: true}}); err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w1.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w2.ID); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	for len(seen) < 3 {
		select {
		case id := <-started:
			seen[id] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for lead+workers to start, saw=%v", seen)
		}
	}

	// Stale execution ID must be rejected without cancelling the live Lead or children.
	if err = s.Turns.StopWithChildren(ctx, lead.ID, "stale-exec-id"); !errors.Is(err, hub.ErrSessionNotRunning) {
		t.Fatalf("expected ErrSessionNotRunning for stale execution ID, got %v", err)
	}
	if !s.Runtime.SessionActive(lead.ID) || !s.Runtime.SessionActive(w1.SessionID) || !s.Runtime.SessionActive(w2.SessionID) {
		t.Fatal("stale StopWithChildren cancelled active runs")
	}

	// Valid StopWithChildren cancels Lead + every child Worker and joins all stops cleanly.
	if err = s.Turns.StopWithChildren(ctx, lead.ID, leadStart.ExecutionID); err != nil {
		t.Fatalf("StopWithChildren failed: %v", err)
	}
	<-leadStart.Done
	if s.Runtime.SessionActive(lead.ID) || s.Runtime.SessionActive(w1.SessionID) || s.Runtime.SessionActive(w2.SessionID) {
		t.Fatal("StopWithChildren left active lead or worker executions running")
	}
	if !s.Delegation.State(lead.ID).Suppressed {
		t.Fatal("StopWithChildren did not suppress auto-wake on Lead")
	}
}

func TestWorkerTaskAuthFingerprintDetectsEndpointAndHeaderDrift(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	executed := make(chan engine.Request, 4)
	s, _ := delegationFixture(t, func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
		executed <- req
		nativeID := "native-" + req.OwnerID
		_ = emit(engine.Event{Kind: engine.SessionStarted, SessionID: nativeID})
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: nativeID})
	})

	store := s.Store.(*productstore.Store)
	conns, err := NewConnectionsService(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conns.Close(context.Background()) })
	s.Connections = conns

	u := productConnectionFixture()
	u.Auth, u.APIKey = "api_key", "synthetic-worker-key-001"
	u.Headers, u.ReplaceHeaders = map[string]string{"X-Tenant": "acme"}, true
	saved, err := conns.Save(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	connTarget := saved.Target(saved.Models[0])
	s.Targets = append(s.Targets, connTarget)

	lead, err := s.Create(ctx, "Lead", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "pinned-worker", connTarget, true)
	if err != nil {
		t.Fatal(err)
	}

	task, err := s.EnqueueWorkerWithAuthPin(ctx, lead.ID, team.Team.ID, worker.ID, "send sensitive work", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Mutate connection endpoint after enqueue!
	edit := connectionEdit(saved)
	edit.Endpoint = "http://127.0.0.1:44556/chat"
	if _, err = conns.Save(ctx, edit); err != nil {
		t.Fatal(err)
	}

	if err = s.Teams.Resume(ctx, lead.ID, team.Team.ID, worker.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := s.Teams.Status(worker.ID)
		if !st.Active && st.Error != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := s.Teams.Status(worker.ID)
	if st.Active || !strings.Contains(st.Error, ErrWorkerRouteChanged.Error()) {
		t.Fatalf("expected pump paused with ErrWorkerRouteChanged, got status=%+v", st)
	}
	select {
	case req := <-executed:
		t.Fatalf("worker executed despite connection endpoint drift: %+v", req)
	default:
	}
	page, err := s.Teams.Store.WorkerTasks(ctx, lead.ID, team.Team.ID, worker.ID, 0, 8)
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != task.ID || page.Tasks[0].Status != hub.TaskQueued {
		t.Fatalf("task should remain queued after auth drift pause: %+v err=%v", page, err)
	}
	if b, mErr := json.Marshal(WorkerPendingInteraction{WorkerID: worker.ID}); mErr != nil || len(b) == 0 {
		t.Fatal(mErr)
	}
}
