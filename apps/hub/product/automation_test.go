package product

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

type automationReadBarrier struct {
	hub.AutomationStore
	entered chan struct{}
	release chan struct{}
}

func (b automationReadBarrier) Automation(ctx context.Context, owner, id string) (hub.Automation, error) {
	a, err := b.AutomationStore.Automation(ctx, owner, id)
	close(b.entered)
	<-b.release // Deliberately ignores cancellation to exercise the next seam.
	return a, err
}

func TestAutomationCloseDuringColdReadCannotAdmitAfterOwnerCancellation(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := context.Background()
	p, err := s.Create(ctx, "close race", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Automations.Store.CreateAutomation(ctx, p.ID, hub.AutomationDraft{Title: "review", Prompt: "must not execute", IntervalMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	a, err = s.SetAutomationEnabled(ctx, p.ID, a.ID, a.Revision, true, true)
	if err != nil {
		t.Fatal(err)
	}
	b := automationReadBarrier{AutomationStore: s.Automations.Store, entered: make(chan struct{}), release: make(chan struct{})}
	s.Automations.Store = b
	tickDone := make(chan error, 1)
	go func() { tickDone <- s.Automations.Tick(ctx, a.NextRunAt) }()
	<-b.entered
	closeDone := make(chan error, 1)
	go func() {
		cleanup, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		closeDone <- s.Automations.Close(cleanup)
	}()
	<-s.Automations.owner.Done()
	close(b.release)
	if err = <-tickDone; !errors.Is(err, context.Canceled) {
		t.Fatal("read admitted beyond cancelled owner", err)
	}
	if err = <-closeDone; err != nil {
		t.Fatal(err)
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("shutdown started a model request")
	}
	if entries, err := s.Store.History(ctx, p.ID, 0, 32); err != nil || len(entries) != 0 {
		t.Fatal("shutdown created a Turn", entries, err)
	}
}

func TestAutomationActualNativeConversationAndExplicitOwner(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := context.Background()
	p, err := s.Create(ctx, "schedule", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Automations.Store.CreateAutomation(ctx, p.ID, hub.AutomationDraft{Title: "review", Prompt: "scheduled input", IntervalMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("creating/observing started a model")
	}
	if _, err = s.SetAutomationEnabled(ctx, p.ID, a.ID, a.Revision, true, false); err == nil {
		t.Fatal("billing auto approved")
	}
	a, err = s.SetAutomationEnabled(ctx, p.ID, a.ID, a.Revision, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("enabling ran immediately rather than waiting interval")
	}
	if err = s.Automations.Tick(ctx, a.NextRunAt); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s, p.ID)
	request := <-requests
	if request.OwnerID != p.ID || request.Prompt != "scheduled input" {
		t.Fatal("not ordinary pinned request", request)
	}
	settled, err := s.Automations.Store.Automation(ctx, p.ID, a.ID)
	if err != nil || !settled.Enabled || settled.LastStatus != "completed" || settled.RunningTurnID != "" {
		t.Fatal("not settled", settled, err)
	}
	history, err := s.Store.History(ctx, p.ID, 0, 32)
	if err != nil || len(history) < 3 || history[0].Input != "scheduled input" {
		t.Fatal("not normal durable history", history, err)
	}
	if err = s.Automations.Start(); err != nil {
		t.Fatal(err)
	}
	cleanup, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if err = s.Automations.Close(cleanup); err != nil {
		t.Fatal(err)
	}
	if err = s.Automations.Tick(ctx, time.Now().Add(24*time.Hour).UnixMilli()); err == nil {
		t.Fatal("closed owner started work")
	}
	if err = s.Automations.Start(); err == nil {
		t.Fatal("closed owner revived")
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("timer Start/Close replayed work")
	}
}

func TestAutomationSurvivesCosmeticConnectionEdit(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := t.Context()
	connections, err := NewConnectionsService(ctx, s.Store.(hub.ConnectionsStore))
	if err != nil {
		t.Fatal(err)
	}
	s.Connections = connections
	t.Cleanup(func() { _ = connections.Close(context.Background()) })
	saved, err := connections.Save(ctx, productConnectionFixture())
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create(ctx, "cosmetic edit schedule", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.Switch(ctx, p.ID, saved.Target(saved.Models[0]), "explicit saved connection"); err != nil {
		t.Fatal(err)
	}
	a, err := s.Automations.Store.CreateAutomation(ctx, p.ID, hub.AutomationDraft{Title: "review", Prompt: "exact scheduled fixture", IntervalMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	a, err = s.SetAutomationEnabled(ctx, p.ID, a.ID, a.Revision, true, true)
	if err != nil {
		t.Fatal(err)
	}
	edit := connectionEdit(saved)
	edit.Name = "renamed, same model and endpoint"
	saved, err = connections.Save(ctx, edit)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Automations.Tick(ctx, a.NextRunAt); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s, p.ID)
	request := <-requests
	if request.AccountSource != saved.Target(saved.Models[0]).AccountSource || request.Prompt != a.Prompt || len(requests) != 0 {
		t.Fatal("a cosmetic connection edit changed or lost the approved automation route", request)
	}
}

func TestAutomationPausesWhenConnectionIsDeleted(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := t.Context()
	connections, err := NewConnectionsService(ctx, s.Store.(hub.ConnectionsStore))
	if err != nil {
		t.Fatal(err)
	}
	s.Connections = connections
	t.Cleanup(func() { _ = connections.Close(context.Background()) })
	saved, err := connections.Save(ctx, productConnectionFixture())
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create(ctx, "deleted connection schedule", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.Switch(ctx, p.ID, saved.Target(saved.Models[0]), "explicit saved connection"); err != nil {
		t.Fatal(err)
	}
	a, err := s.Automations.Store.CreateAutomation(ctx, p.ID, hub.AutomationDraft{Title: "review", Prompt: "exact scheduled fixture", IntervalMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	a, err = s.SetAutomationEnabled(ctx, p.ID, a.ID, a.Revision, true, true)
	if err != nil {
		t.Fatal(err)
	}
	edit := connectionEdit(saved)
	edit.Enabled = false
	if saved, err = connections.Save(ctx, edit); err != nil {
		t.Fatal(err)
	}
	if err = s.Automations.Tick(ctx, a.NextRunAt); err != nil {
		t.Fatal(err)
	}
	a, err = s.Automations.Store.Automation(ctx, p.ID, a.ID)
	if err != nil || a.Enabled || a.RunningTurnID != "" || a.LastStatus != "failed" || s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("a disabled connection admitted or fabricated automation work", a, err)
	}
}

// A manual model change inside the same engine never retargets an automation:
// it runs on the model and connection it was approved with.
func TestAutomationKeepsItsOwnModelAfterManualSameEngineSwitch(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := t.Context()
	connections, err := NewConnectionsService(ctx, s.Store.(hub.ConnectionsStore))
	if err != nil {
		t.Fatal(err)
	}
	s.Connections = connections
	t.Cleanup(func() { _ = connections.Close(context.Background()) })
	update := productConnectionFixture()
	update.Models = append(update.Models, hub.ConnectionModel{ID: "second-ID", Enabled: true})
	saved, err := connections.Save(ctx, update)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create(ctx, "frozen model schedule", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.Switch(ctx, p.ID, saved.Target(saved.Models[0]), "approved model"); err != nil {
		t.Fatal(err)
	}
	a, err := s.Automations.Store.CreateAutomation(ctx, p.ID, hub.AutomationDraft{Title: "review", Prompt: "exact scheduled fixture", IntervalMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if a, err = s.SetAutomationEnabled(ctx, p.ID, a.ID, a.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.Switch(ctx, p.ID, saved.Target(saved.Models[1]), "user tries another model"); err != nil {
		t.Fatal(err)
	}
	if err = s.Automations.Tick(ctx, a.NextRunAt); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s, p.ID)
	request := <-requests
	if request.Model != "accurate-ID" || request.Prompt != a.Prompt {
		t.Fatal("the automation followed the user's manual model switch", request.Model)
	}
}

func TestAutomationCapacityExhaustionSkipsWithoutPausing(t *testing.T) {
	t.Parallel()
	stub := &stubEngine{caps: engine.Capabilities{Resume: true, Cancel: true}, started: make(chan string, 80), gate: make(chan struct{})}
	s, _ := queueFixture(t, stub)
	ctx := t.Context()
	// Fill the runtime's 64-slot execution budget.
	for range 64 {
		sess, err := s.Create(ctx, "filler", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Runtime.Start(context.Background(), sess.ID, "hold"); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { close(stub.gate) })
	p, err := s.Create(ctx, "due-automation", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Automations.Store.CreateAutomation(ctx, p.ID, hub.AutomationDraft{Title: "cap", Prompt: "run later", IntervalMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	a, err = s.SetAutomationEnabled(ctx, p.ID, a.ID, a.Revision, true, true)
	if err != nil {
		t.Fatal(err)
	}
	dueAt := a.NextRunAt
	if err = s.Automations.Tick(ctx, dueAt); err != nil {
		t.Fatalf("Tick at capacity failed: %v", err)
	}
	after, err := s.Automations.Store.Automation(ctx, p.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !after.Enabled || after.LastStatus != "skipped_busy" || after.NextRunAt <= dueAt {
		t.Fatalf("capacity exhaustion must skip transiently instead of pausing: %+v (dueAt=%d)", after, dueAt)
	}
}

func TestAutomationAuthorizationFingerprintPausesOnEndpointChange(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := t.Context()
	connections, err := NewConnectionsService(ctx, s.Store.(hub.ConnectionsStore))
	if err != nil {
		t.Fatal(err)
	}
	s.Connections = connections
	t.Cleanup(func() { _ = connections.Close(context.Background()) })

	update := productConnectionFixture()
	saved, err := connections.Save(ctx, update)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create(ctx, "auth-fp-automation", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.Switch(ctx, p.ID, saved.Target(saved.Models[0]), "approved connection"); err != nil {
		t.Fatal(err)
	}
	a, err := s.Automations.Store.CreateAutomation(ctx, p.ID, hub.AutomationDraft{Title: "review", Prompt: "must pause on endpoint change", IntervalMinutes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if a, err = s.SetAutomationEnabled(ctx, p.ID, a.ID, a.Revision, true, true); err != nil {
		t.Fatal(err)
	}

	// Change endpoint of the saved connection after approval.
	edit := connectionEdit(saved)
	edit.Endpoint = "http://127.0.0.1:54321/v1/chat/completions"
	if _, err = connections.Save(ctx, edit); err != nil {
		t.Fatal(err)
	}

	if err = s.Automations.Tick(ctx, a.NextRunAt); err != nil {
		t.Fatalf("Tick after endpoint change failed: %v", err)
	}
	after, err := s.Automations.Store.Automation(ctx, p.ID, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Enabled {
		t.Fatalf("automation must pause when connection AuthorizationFingerprint changes: %+v", after)
	}
	if len(requests) != 0 {
		t.Fatalf("changed endpoint received %d unattended requests", len(requests))
	}
}

func TestNewCoordinatorsRequireNarrowDependencies(t *testing.T) {
	t.Parallel()
	if _, err := NewAutomationCoordinator(AutomationCoordinatorDependencies{}); err == nil {
		t.Fatal("expected missing automation coordinator dependencies error")
	}
	if _, err := NewBotTriggerCoordinator(BotTriggerCoordinatorDependencies{}); err == nil {
		t.Fatal("expected missing bot trigger coordinator dependencies error")
	}
}
