package product

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/harness/durable/journal"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/storage/session"
)

func waitServiceFixture(t *testing.T, defaultTarget hub.Target, alvaEng *fallbackWaitingAlvaEngine) *HubService {
	t.Helper()
	ctx := context.Background()
	directory := filepath.Join(t.TempDir(), "private")
	store, err := productstore.Open(ctx, filepath.Join(directory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := session.Open(ctx, filepath.Join(directory, "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	alvaEng.repo = repo
	runtime := hub.NewWithWaits(store)
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = runtime.Close(cctx)
	})
	if err := runtime.Register("alva", alvaEng); err != nil {
		t.Fatal(err)
	}
	service, err := NewHubService(store, runtime, repo, defaultTarget, directory, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if service.Teams != nil {
			_ = service.Teams.Close(cctx)
		}
		if service.Automations != nil {
			_ = service.Automations.Close(cctx)
		}
		if service.Search != nil {
			_ = service.Search.Close(cctx)
		}
	})
	return service
}

type failingStartupEngine struct {
	engine.Runtime
}

func (failingStartupEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{Streaming: true, Resume: true, Cancel: true}
}

func (failingStartupEngine) Execute(_ context.Context, _ engine.Request, emit func(engine.Event) error) error {
	if err := emit(engine.Event{Kind: engine.Error, Text: "primary startup failure", Failure: engine.FailureStartup}); err != nil {
		return err
	}
	return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Failed, Failure: engine.FailureStartup})
}

func (failingStartupEngine) Cancel(context.Context, string) error { return nil }

type fallbackWaitingAlvaEngine struct {
	engine.Runtime
	repo       storage.Repository
	failModel  string
	mu         sync.Mutex
	resumedReq []engine.Request
}

func (e *fallbackWaitingAlvaEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{Streaming: true, Resume: true, Cancel: true, DurableWaits: true}
}

func (e *fallbackWaitingAlvaEngine) Cancel(context.Context, string) error { return nil }

func (e *fallbackWaitingAlvaEngine) Execute(ctx context.Context, req engine.Request, emit func(engine.Event) error) error {
	if e.failModel != "" && req.Model == e.failModel {
		if err := emit(engine.Event{Kind: engine.Error, Text: "primary model startup failure", Failure: engine.FailureStartup}); err != nil {
			return err
		}
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Failed, Failure: engine.FailureStartup})
	}
	nativeID := req.ResumeSession
	if nativeID == "" {
		nativeID = "alva-fallback-native-1"
	}
	if req.WaitRevision != 0 {
		e.mu.Lock()
		e.resumedReq = append(e.resumedReq, req)
		e.mu.Unlock()
		backend, err := journal.Open(ctx, e.repo, req.OwnerID, nativeID)
		if err != nil {
			return err
		}
		if _, err := backend.Commit(ctx, req.WaitRevision, durable.State{Version: 1, Status: durable.Idle}, nil); err != nil {
			return err
		}
		if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: nativeID}); err != nil {
			return err
		}
		if err := emit(engine.Event{Kind: engine.Message, ID: "reply", Text: "fallback wait resumed"}); err != nil {
			return err
		}
		return emit(engine.Event{Kind: engine.Completed, SessionID: nativeID, Outcome: engine.Succeeded})
	}

	if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: nativeID}); err != nil {
		return err
	}
	if _, err := e.repo.Create(ctx, req.OwnerID, nativeID, ""); err != nil {
		return err
	}
	backend, err := journal.Open(ctx, e.repo, req.OwnerID, nativeID)
	if err != nil {
		return err
	}
	expiresAt := time.Now().Add(time.Hour).UTC()
	payload := json.RawMessage(`{"action":"write"}`)
	bindingSum := sha256.Sum256(append([]byte("external\x00"), payload...))
	binding := hex.EncodeToString(bindingSum[:])
	snap, err := backend.Commit(ctx, 0, durable.State{
		Version: 1,
		Status:  durable.Waiting,
		Requests: []durable.Request{{
			ID:        "req-1",
			Kind:      "external",
			RunID:     "run-fallback-wait",
			CallID:    "call-fallback-wait",
			Binding:   binding,
			Payload:   payload,
			ExpiresAt: expiresAt,
		}},
	}, nil)
	if err != nil {
		return err
	}
	receipt := &engine.WaitCheckpoint{
		Revision:  snap.Revision,
		Requests:  len(snap.State.Requests),
		ExpiresAt: expiresAt.UnixMilli(),
	}
	return emit(engine.Event{Kind: engine.Completed, SessionID: nativeID, Outcome: engine.Waiting, Wait: receipt})
}

func waitForSessionStatus(t *testing.T, s *HubService, sessionID string, want engine.Outcome) hub.Detail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d, err := s.Store.Detail(t.Context(), sessionID)
		if err != nil {
			t.Fatal(err)
		}
		if d.Session.Status == want && !s.Runtime.SessionActive(sessionID) {
			return d
		}
		time.Sleep(15 * time.Millisecond)
	}
	d, _ := s.Store.Detail(t.Context(), sessionID)
	hist, _ := s.Store.History(t.Context(), sessionID, 0, 32)
	t.Fatalf("timed out waiting for status %q; got %q (active=%v) history=%+v", want, d.Session.Status, s.Runtime.SessionActive(sessionID), hist)
	return d
}

func TestCrossEngineFallbackWaitingResolveResumeAndAbandon(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"resume", "abandon"} {
		t.Run(action, func(t *testing.T) {
			codexTarget := hub.Target{
				EngineID:      "codex",
				ModelID:       "gpt-5-codex",
				ProviderID:    "engine-default",
				AccountSource: "local-codex",
				BillingRoute:  "local-codex",
			}
			alvaTarget := hub.Target{
				EngineID:            "alva",
				ModelID:             "alva-fallback-model",
				ProviderID:          "openai_chat",
				AccountSource:       "connection:fallback-conn",
				BillingRoute:        "https://fallback.example/v1/chat/completions",
				AutomaticAuthorized: true,
			}
			alvaEng := &fallbackWaitingAlvaEngine{}
			s := waitServiceFixture(t, codexTarget, alvaEng)
			if err := s.Runtime.Register("codex", failingStartupEngine{}); err != nil {
				t.Fatal(err)
			}

			var validatedMu sync.Mutex
			var validatedBranches []hub.Branch
			s.ValidateWaitRecipe = func(_ context.Context, branch hub.Branch, _ hub.Settings) error {
				validatedMu.Lock()
				validatedBranches = append(validatedBranches, branch)
				validatedMu.Unlock()
				if branch.Target.EngineID != "alva" || branch.Target.ModelID != "alva-fallback-model" {
					return errors.New("recipe validation received wrong target: " + branch.Target.EngineID + "/" + branch.Target.ModelID)
				}
				return nil
			}
			s.Targets = []hub.Target{codexTarget, alvaTarget}

			session, err := s.Create(t.Context(), "cli fallback wait "+action, "")
			if err != nil {
				t.Fatal(err)
			}
			if err = s.Store.SetDurableWaits(t.Context(), session.ID, true); err != nil {
				t.Fatal(err)
			}
			if err = s.Store.SetFallback(t.Context(), session.ID, []hub.Target{alvaTarget}); err != nil {
				t.Fatal(err)
			}

			turnID, err := s.Submit(t.Context(), session.ID, "run with fallback wait", nil)
			if err != nil {
				t.Fatal(err)
			}
			detail := waitForSessionStatus(t, s, session.ID, engine.Waiting)
			if detail.Session.ActiveBranchID != session.ActiveBranchID {
				t.Fatalf("ActiveBranchID drifted from primary CLI branch: got %s want %s", detail.Session.ActiveBranchID, session.ActiveBranchID)
			}

			view, err := s.Waits(t.Context(), session.ID)
			if err != nil {
				t.Fatalf("Waits failed: %v", err)
			}
			if !view.Supported || !view.Enabled || view.Status != engine.Waiting || view.TurnID != turnID || view.BranchID == session.ActiveBranchID || view.Snapshot.State.Status != durable.Waiting || view.CanResume {
				t.Fatalf("unexpected pre-resolution WaitView: %+v", view)
			}

			target := WaitTarget{BranchID: view.BranchID, TurnID: view.TurnID, Revision: view.Snapshot.Revision}
			if action == "resume" {
				if err = s.ResolveWait(t.Context(), session.ID, WaitResolution{
					Target:    target,
					RequestID: view.Snapshot.State.Requests[0].ID,
					Binding:   view.Snapshot.State.Requests[0].Binding,
					Result:    json.RawMessage(`{"allow":true}`),
				}); err != nil {
					t.Fatalf("ResolveWait on parked fallback branch failed: %v", err)
				}
				resolvedView, err := s.Waits(t.Context(), session.ID)
				if err != nil {
					t.Fatalf("Waits after resolve failed: %v", err)
				}
				if !resolvedView.CanResume || resolvedView.ResumeProblem != "" {
					t.Fatalf("expected CanResume=true after resolving parked fallback wait: %+v", resolvedView)
				}
				resumedTurn, err := s.ResumeWait(t.Context(), session.ID, WaitTarget{
					BranchID: resolvedView.BranchID,
					TurnID:   resolvedView.TurnID,
					Revision: resolvedView.Snapshot.Revision,
				})
				if err != nil {
					t.Fatalf("ResumeWait on parked fallback branch failed: %v", err)
				}
				if resumedTurn != turnID {
					t.Fatalf("ResumeWait returned turn %q, want %q", resumedTurn, turnID)
				}
				waitForSessionStatus(t, s, session.ID, engine.Succeeded)

				validatedMu.Lock()
				seen := append([]hub.Branch(nil), validatedBranches...)
				validatedMu.Unlock()
				if len(seen) < 2 {
					t.Fatalf("expected ValidateWaitRecipe calls for Waits + ResumeWait, got %d", len(seen))
				}
				for _, b := range seen {
					if b.ID != view.BranchID || b.Target.EngineID != "alva" || b.Target.ModelID != "alva-fallback-model" || b.NativeSessionID != "alva-fallback-native-1" {
						t.Fatalf("ValidateWaitRecipe received wrong branch/target: %+v", b)
					}
				}
			} else {
				if err = s.AbandonWait(t.Context(), session.ID, target); err != nil {
					t.Fatalf("AbandonWait on parked fallback branch failed: %v", err)
				}
				after := waitForSessionStatus(t, s, session.ID, engine.Interrupted)
				if after.Session.ActiveBranchID != session.ActiveBranchID {
					t.Fatalf("ActiveBranchID changed after abandon: %s", after.Session.ActiveBranchID)
				}
				afterView, err := s.Waits(t.Context(), session.ID)
				if err != nil {
					t.Fatalf("Waits after abandon failed: %v", err)
				}
				if afterView.BranchID != session.ActiveBranchID || afterView.Supported {
					t.Fatalf("expected post-abandon Waits to return to primary CLI branch: %+v", afterView)
				}
			}
		})
	}
}

func TestSameEngineFallbackWaitingValidatesAttemptTargetRecipe(t *testing.T) {
	t.Parallel()
	primaryTarget := hub.Target{
		EngineID:      "alva",
		ModelID:       "primary-model",
		ProviderID:    "openai_chat",
		AccountSource: "connection:primary",
		BillingRoute:  "https://primary.example/v1/chat/completions",
	}
	fallbackTarget := hub.Target{
		EngineID:            "alva",
		ModelID:             "fallback-model",
		ProviderID:          "openai_chat",
		AccountSource:       "connection:fallback",
		BillingRoute:        "https://fallback.example/v1/chat/completions",
		AutomaticAuthorized: true,
	}
	alvaEng := &fallbackWaitingAlvaEngine{failModel: "primary-model"}
	s := waitServiceFixture(t, primaryTarget, alvaEng)

	var validatedTargets []hub.Target
	s.ValidateWaitRecipe = func(_ context.Context, branch hub.Branch, _ hub.Settings) error {
		validatedTargets = append(validatedTargets, branch.Target)
		if branch.Target.ModelID != "fallback-model" {
			return errors.New("recipe validation used stale branch target instead of waiting attempt target: " + branch.Target.ModelID)
		}
		return nil
	}
	s.Targets = []hub.Target{primaryTarget, fallbackTarget}

	session, err := s.Create(t.Context(), "same-engine fallback recipe", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.SetDurableWaits(t.Context(), session.ID, true); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.SetFallback(t.Context(), session.ID, []hub.Target{fallbackTarget}); err != nil {
		t.Fatal(err)
	}

	if _, err = s.Submit(t.Context(), session.ID, "trigger same-engine fallback wait", nil); err != nil {
		t.Fatal(err)
	}
	waitForSessionStatus(t, s, session.ID, engine.Waiting)

	view, err := s.Waits(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ResolveWait(t.Context(), session.ID, WaitResolution{
		Target:    WaitTarget{BranchID: view.BranchID, TurnID: view.TurnID, Revision: view.Snapshot.Revision},
		RequestID: view.Snapshot.State.Requests[0].ID,
		Binding:   view.Snapshot.State.Requests[0].Binding,
		Result:    json.RawMessage(`{"allow":true}`),
	}); err != nil {
		t.Fatal(err)
	}
	resolvedView, err := s.Waits(t.Context(), session.ID)
	if err != nil || !resolvedView.CanResume {
		t.Fatalf("expected CanResume=true with attempt-level fallback Target validation; view=%+v err=%v", resolvedView, err)
	}
	if len(validatedTargets) == 0 || validatedTargets[len(validatedTargets)-1].ModelID != "fallback-model" {
		t.Fatalf("ValidateWaitRecipe did not receive attempt-level fallback Target: %+v", validatedTargets)
	}
}
