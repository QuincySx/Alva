package sqlite

import (
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestHasScheduledWork(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()
	check := func(want bool) {
		t.Helper()
		got, err := s.HasScheduledWork(ctx)
		if err != nil || got != want {
			t.Fatalf("scheduled work = %v, %v, want %v", got, err, want)
		}
	}
	check(false)
	trigger, err := s.CreateBotTrigger(ctx, hub.BotTrigger{OwnerID: hub.LocalCompanionOwner, Kind: hub.BotTriggerSchedule, TargetKind: hub.BotTriggerTargetCompanion, TargetID: "comp-1", Title: "later", Prompt: "inspect", IntervalMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	check(false)
	trigger, err = s.SetBotTriggerEnabled(ctx, trigger.OwnerID, trigger.ID, trigger.Revision, true, "fp", time.Now().Add(time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	check(true)
	if _, err = s.SetBotTriggerEnabled(ctx, trigger.OwnerID, trigger.ID, trigger.Revision, false, "", 0); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestHasScheduledAutomationsAndBotTriggersAreIsolated(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()

	sess, err := s.CreateSession(ctx, "sched", t.TempDir(), hub.Target{EngineID: "alva", ModelID: "m", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.CreateAutomation(ctx, sess.ID, hub.AutomationDraft{Title: "auto", Prompt: "ping", IntervalMinutes: 15})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAutomationEnabled(ctx, sess.ID, job.ID, job.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.HasScheduledAutomations(ctx); err != nil || !ok {
		t.Fatalf("HasScheduledAutomations = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := s.HasScheduledBotTriggers(ctx); err != nil || ok {
		t.Fatalf("HasScheduledBotTriggers = (%v, %v), want (false, nil)", ok, err)
	}

	// Webhook-only trigger must not report scheduled Bot work.
	hook, err := s.CreateBotTrigger(ctx, hub.BotTrigger{
		OwnerID:      hub.LocalCompanionOwner,
		Kind:         hub.BotTriggerWebhook,
		TargetKind:   hub.BotTriggerTargetCompanion,
		TargetID:     "comp-1",
		Title:        "hook",
		Prompt:       "handle",
		SecretHint:   "abc...xyz",
		SecretSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetBotTriggerEnabled(ctx, hook.OwnerID, hook.ID, hook.Revision, true, "fp", 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.HasScheduledBotTriggers(ctx); err != nil || ok {
		t.Fatalf("webhook trigger unexpectedly reported scheduled Bot work: (%v, %v)", ok, err)
	}

	// Enabled schedule trigger with next_run_at=0 must not retain detached Hub.
	zeroNext, err := s.CreateBotTrigger(ctx, hub.BotTrigger{
		OwnerID:         hub.LocalCompanionOwner,
		Kind:            hub.BotTriggerSchedule,
		TargetKind:      hub.BotTriggerTargetCompanion,
		TargetID:        "comp-1",
		Title:           "zero-next",
		Prompt:          "wait",
		IntervalMinutes: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetBotTriggerEnabled(ctx, zeroNext.OwnerID, zeroNext.ID, zeroNext.Revision, true, "fp", 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.HasScheduledBotTriggers(ctx); err != nil || ok {
		t.Fatalf("schedule trigger with next_run_at=0 unexpectedly retained Hub: (%v, %v)", ok, err)
	}
}
