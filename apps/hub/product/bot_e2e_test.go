package product

import (
	"context"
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
)

func TestBotEndToEndDelegationWaitingAutoWakeStopAndScheduler(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "private")
	store, err := productstore.Open(ctx, filepath.Join(dir, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := session.Open(ctx, filepath.Join(dir, "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	scheduler := NewAdmissionScheduler(SchedulerConfig{
		MaxGlobal:          64,
		InteractiveReserve: 2,
		PerConnectionLimit: 4,
		PerEngineLimit:     4,
	})
	rt := hub.NewWithWaits(store)
	rt.SetAdmissionScheduler(scheduler)

	var (
		mu             sync.Mutex
		leadPrompts    []string
		leadWakeCh     = make(chan string, 8)
		workerAWaiting = make(chan struct{}, 1)
		workerBRunning = make(chan struct{}, 1)
		workerBDone    = make(chan struct{}, 1)
		workerCStarted = make(chan struct{}, 1)
		workerCStopCh  = make(chan struct{}, 1)
		leadStopHold   = make(chan struct{}, 1)
		leadStopDone   = make(chan struct{}, 1)
	)
	var workerASess, workerBSess, leadSess string

	adapter := &delegationTestAdapter{
		onStart: func(execCtx context.Context, req engine.Request, emit func(engine.Event) error) error {
			native := "native-" + req.OwnerID
			if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: native}); err != nil {
				return err
			}
			mu.Lock()
			lID, waID, wbID := leadSess, workerASess, workerBSess
			mu.Unlock()

			switch req.OwnerID {
			case lID:
				mu.Lock()
				leadPrompts = append(leadPrompts, req.Prompt)
				mu.Unlock()
				if strings.Contains(req.Prompt, "hold-for-stop") {
					select {
					case leadStopHold <- struct{}{}:
					default:
					}
					<-execCtx.Done()
					select {
					case leadStopDone <- struct{}{}:
					default:
					}
					return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Cancelled, SessionID: native})
				}
				if strings.Contains(req.Prompt, "worker") || strings.Contains(req.Prompt, "Worker") || strings.Contains(req.Prompt, "auto-wake") {
					select {
					case leadWakeCh <- req.Prompt:
					default:
					}
				}
				if err := emit(engine.Event{Kind: engine.Message, ID: "lm", Text: "coord-ok"}); err != nil {
					return err
				}
				return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: native})

			case waID:
				if err := emit(engine.Event{
					Kind:      engine.Completed,
					Outcome:   engine.Waiting,
					SessionID: native,
					Wait:      &engine.WaitCheckpoint{Revision: 1, Requests: 1, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()},
				}); err != nil {
					return err
				}
				select {
				case workerAWaiting <- struct{}{}:
				default:
				}
				return nil

			case wbID:
				if strings.Contains(req.Prompt, "hold-worker-b") {
					select {
					case workerCStarted <- struct{}{}:
					default:
					}
					<-execCtx.Done()
					select {
					case workerCStopCh <- struct{}{}:
					default:
					}
					return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Cancelled, SessionID: native})
				}
				select {
				case workerBRunning <- struct{}{}:
				default:
				}
				<-workerBDone
				if err := emit(engine.Event{Kind: engine.Message, ID: "wm-b", Text: "companion-done"}); err != nil {
					return err
				}
				return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: native})

			default:
				return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: native})
			}
		},
	}
	if err = rt.Register("alva", adapter); err != nil {
		t.Fatal(err)
	}
	approvals := host.NewApprovalBroker(16)
	questions, err := host.NewQuestionBroker(16)
	if err != nil {
		t.Fatal(err)
	}
	companions, err := NewCompanionService(store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = companions.Close(cctx)
	})
	target := hub.Target{EngineID: "alva", ModelID: "gpt-5.6", ProviderID: "openai", AccountSource: "env", BillingRoute: "api.openai.com"}
	s, err := NewHubServiceWithDependencies(HubServiceDependencies{
		Store:         store,
		Runtime:       rt,
		Repository:    repo,
		DefaultTarget: target,
		DataDirectory: dir,
		Approvals:     approvals,
		Questions:     questions,
		Companions:    companions,
	})
	if err != nil {
		t.Fatal(err)
	}
	supervisor := NewDelegationSupervisor(s)
	s.Delegation = supervisor
	// Reproduce the runtime observer arriving after the other member's
	// digest already mentioned this waiting execution.
	delayed := make(chan hub.ExecutionExit, 1)
	rt.SetExitObserver(func(exit hub.ExecutionExit) {
		mu.Lock()
		a := workerASess
		mu.Unlock()
		if exit.SessionID == a {
			select {
			case delayed <- exit:
			default:
			}
			return
		}
		supervisor.HandleSessionExit(exit)
	})
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = supervisor.Close(cctx)
		_ = s.Teams.Close(cctx)
		_ = rt.Close(cctx)
	})

	// 1. Create Lead session in a project workspace & configure opt-in auto_wake_lead.
	leadWS := t.TempDir()
	lead, err := s.Create(ctx, "Alva Bot Lead", leadWS)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	leadSess = lead.ID
	mu.Unlock()
	supervisor.ConfigureAutoWake(lead.ID, AutoWakePolicy{Enabled: true, MaxWakes: 4})

	// Run initial user Turn on Lead to reset/seed budget and leave Lead idle.
	if _, err := s.Turns.Send(ctx, lead.ID, "plan project", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s, lead.ID)

	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Add Worker A in the approved project workspace, and Worker B seeded from an enabled CompanionProfile.
	workerA, err := s.AddWorkerWithOptions(ctx, lead.ID, team.Team.ID, "worker-a", WorkerAddOptions{
		Target:                    target,
		Workspace:                 leadWS,
		AccountAndBillingApproved: true,
	})
	if err != nil {
		t.Fatalf("AddWorkerWithOptions(workspace): %v", err)
	}
	companionWS := t.TempDir()
	profile, err := s.Companions.Save(ctx, hub.CompanionProfile{
		OwnerID:   hub.LocalCompanionOwner,
		Name:      "Reviewer Bot",
		Role:      "Review changes and report concise risks.",
		Workspace: companionWS,
		Target:    target,
		Enabled:   true,
	}, 0)
	if err != nil {
		t.Fatalf("Companions.Save: %v", err)
	}
	workerB, err := s.AddWorkerWithOptions(ctx, lead.ID, team.Team.ID, "", WorkerAddOptions{
		CompanionID:               profile.ID,
		AccountAndBillingApproved: true,
	})
	if err != nil {
		t.Fatalf("AddWorkerWithOptions(companion): %v", err)
	}
	mu.Lock()
	workerASess = workerA.SessionID
	workerBSess = workerB.SessionID
	mu.Unlock()

	// 3. Enqueue & resume both Workers; Worker A enters Waiting -> visible via TeamPendingInteractions.
	if _, err := s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, workerA.ID, "check waiting", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, workerB.ID, "review patch", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Teams.Resume(ctx, lead.ID, team.Team.ID, workerA.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Teams.Resume(ctx, lead.ID, team.Team.ID, workerB.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-workerAWaiting:
	case <-time.After(5 * time.Second):
		t.Fatal("Worker A did not enter Waiting")
	}
	select {
	case <-workerBRunning:
	case <-time.After(5 * time.Second):
		t.Fatal("Worker B did not start")
	}

	// Verify active permit tracked by AdmissionScheduler while Worker B is running.
	if snap := scheduler.Snapshot(); snap.ActiveGlobal < 1 {
		t.Fatalf("expected active scheduler permit while Worker B runs, got %+v", snap)
	}

	// Verify Worker A Waiting appears in TeamPendingInteractions on Lead.
	deadline := time.Now().Add(5 * time.Second)
	foundWait := false
	for time.Now().Before(deadline) {
		pending, pErr := s.TeamPendingInteractions(ctx, lead.ID)
		if pErr == nil {
			for _, item := range pending {
				if item.WorkerID == workerA.ID && item.Status == engine.Waiting {
					foundWait = true
					break
				}
			}
		}
		if foundWait {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !foundWait {
		t.Fatal("Worker A Waiting state was not surfaced in TeamPendingInteractions(lead)")
	}

	// 4. Complete Worker B -> idle Lead receives a coalesced <4 KiB auto-wake Turn within budget.
	close(workerBDone)
	wakeDeadline := time.After(5 * time.Second)
	sawWorkerBDoneWake := false
	for !sawWorkerBDoneWake {
		select {
		case wakePrompt := <-leadWakeCh:
			if len(wakePrompt) > maxAutoWakePromptBytes {
				t.Fatalf("auto-wake prompt exceeded 4 KiB: %d bytes", len(wakePrompt))
			}
			if strings.Contains(wakePrompt, workerB.ID) && strings.Contains(wakePrompt, string(engine.Succeeded)) {
				sawWorkerBDoneWake = true
			}
		case <-wakeDeadline:
			t.Fatal("idle Lead was not auto-woken with Worker B succeeded digest")
		}
	}
	waitIdle(t, s, lead.ID)
	wakeState := supervisor.State(lead.ID)
	if wakeState.WakesUsed != 1 {
		t.Fatalf("unexpected auto-wake state: %+v", wakeState)
	}
	exit := workerReceive(t, delayed)
	supervisor.HandleSessionExit(exit)
	if state := supervisor.State(lead.ID); state.Pending || state.WakesUsed != wakeState.WakesUsed {
		t.Fatalf("late Waiting callback woke Lead again: %+v", state)
	}

	// 5. Start a held Lead Turn + held Worker B task -> StopWithChildren cancels both cleanly with no extra auto-wake.
	if _, err := s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, workerB.ID, "hold-worker-b", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Teams.Resume(ctx, lead.ID, team.Team.ID, workerB.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-workerCStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("held Worker B task did not start")
	}
	leadStart, err := s.Turns.Send(ctx, lead.ID, "hold-for-stop", nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-leadStopHold:
	case <-time.After(5 * time.Second):
		t.Fatal("held Lead Turn did not start")
	}
	if err := s.Turns.StopWithChildren(ctx, lead.ID, leadStart.ExecutionID); err != nil {
		t.Fatalf("StopWithChildren failed: %v", err)
	}
	select {
	case <-leadStopDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Lead did not stop on StopWithChildren")
	}
	select {
	case <-workerCStopCh:
	case <-time.After(3 * time.Second):
		t.Fatal("Worker B did not stop on StopWithChildren")
	}
	waitBotTerminal(t, s, lead.ID, engine.Cancelled)
	waitBotTerminal(t, s, workerB.SessionID, engine.Cancelled)

	// Confirm no extra auto-wake fires after explicit StopWithChildren.
	time.Sleep(100 * time.Millisecond)
	select {
	case extra := <-leadWakeCh:
		t.Fatalf("unexpected auto-wake after StopWithChildren: %q", extra)
	default:
	}

	// 6. Confirm zero leaked permits in AdmissionScheduler.
	snapDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(snapDeadline) {
		snap := scheduler.Snapshot()
		if snap.ActiveGlobal == 0 && snap.ActiveBackground == 0 && snap.Queued == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("AdmissionScheduler leaked permits after exit: %+v", scheduler.Snapshot())
}

func waitBotTerminal(t *testing.T, s *HubService, sessionID string, want engine.Outcome) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		detail, err := s.Store.Detail(context.Background(), sessionID)
		if err != nil {
			t.Fatal(err)
		}
		if detail.Session.Status != hub.Running && !s.Runtime.HasActive() {
			if detail.Session.Status != want {
				t.Fatalf("session %s terminal = %s, want %s", sessionID, detail.Session.Status, want)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("session %s did not reach terminal state %s", sessionID, want)
}
