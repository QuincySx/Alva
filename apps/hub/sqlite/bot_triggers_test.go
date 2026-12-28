package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestBotTriggerSQLitePersistenceCASBudgetAndNoncePrune(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "product")

	store, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	trig, err := store.CreateBotTrigger(ctx, hub.BotTrigger{
		OwnerID: hub.LocalCompanionOwner, Kind: hub.BotTriggerSchedule, TargetKind: hub.BotTriggerTargetCompanion,
		TargetID: "comp-1", Title: "耐久定时", Prompt: "scan", IntervalMinutes: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	dueAt := time.Now().UTC().Add(-time.Minute).UnixMilli()
	trig, err = store.SetBotTriggerEnabled(ctx, hub.LocalCompanionOwner, trig.ID, trig.Revision, true, "fp-1", dueAt)
	if err != nil {
		t.Fatal(err)
	}
	// Stale revision must fail with ErrAutomationStale.
	if _, err := store.SetBotTriggerEnabled(ctx, hub.LocalCompanionOwner, trig.ID, trig.Revision-1, false, "", 0); !errors.Is(err, hub.ErrAutomationStale) {
		t.Fatalf("stale SetBotTriggerEnabled expected ErrAutomationStale, got %v", err)
	}
	// Cross-owner read must return ErrNotFound.
	if _, err := store.BotTrigger(ctx, "other-owner", trig.ID); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("cross-owner read expected ErrNotFound, got %v", err)
	}
	// Replay nonce persistence + expiry pruning across close/reopen.
	fresh, err := store.RecordWebhookNonce(ctx, trig.ID, "n-live", time.Now().Add(time.Hour).UnixMilli())
	if err != nil || !fresh {
		t.Fatalf("first live nonce failed: fresh=%v err=%v", fresh, err)
	}
	fresh, err = store.RecordWebhookNonce(ctx, trig.ID, "n-old", time.Now().Add(-time.Minute).UnixMilli())
	if err != nil || !fresh {
		t.Fatalf("first expired nonce failed: fresh=%v err=%v", fresh, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen from disk: trigger + live nonce survive; expired nonce is pruned on next write.
	store2, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store2.Close() })

	due, err := store2.DueBotTriggers(ctx, dueAt+1000, 16)
	if err != nil || len(due) != 1 || due[0].ID != trig.ID {
		t.Fatalf("expected persisted due trigger after reopen, got %+v (%v)", due, err)
	}
	// First CAS claim succeeds; second with same revision fails atomically.
	claimed, err := store2.ClaimBotTriggerRun(ctx, hub.LocalCompanionOwner, trig.ID, due[0].Revision, dueAt+1000, dueAt+600_000)
	if err != nil || !claimed {
		t.Fatalf("first CAS claim failed: claimed=%v err=%v", claimed, err)
	}
	claimed2, err := store2.ClaimBotTriggerRun(ctx, hub.LocalCompanionOwner, trig.ID, due[0].Revision, dueAt+1000, dueAt+600_000)
	if err != nil || claimed2 {
		t.Fatalf("duplicate CAS claim must return false: claimed=%v err=%v", claimed2, err)
	}
	// Live nonce still blocked after reopen; expired nonce gets pruned & accepted again.
	if fresh, err := store2.RecordWebhookNonce(ctx, trig.ID, "n-live", time.Now().Add(time.Hour).UnixMilli()); err != nil || fresh {
		t.Fatalf("live nonce must stay blocked across reopen: fresh=%v err=%v", fresh, err)
	}
	if fresh, err := store2.RecordWebhookNonce(ctx, trig.ID, "n-old", time.Now().Add(time.Hour).UnixMilli()); err != nil || !fresh {
		t.Fatalf("expired nonce should have been pruned: fresh=%v err=%v", fresh, err)
	}

	// Delete trigger removes its nonces and rejects stale revision.
	cur, err := store2.BotTrigger(ctx, hub.LocalCompanionOwner, trig.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store2.DeleteBotTrigger(ctx, hub.LocalCompanionOwner, trig.ID, cur.Revision-1); !errors.Is(err, hub.ErrAutomationStale) {
		t.Fatalf("stale delete expected ErrAutomationStale, got %v", err)
	}
	if err := store2.DeleteBotTrigger(ctx, hub.LocalCompanionOwner, trig.ID, cur.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := store2.BotTrigger(ctx, hub.LocalCompanionOwner, trig.ID); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("deleted trigger still readable: %v", err)
	}

	// Verify 64-trigger budget enforcement.
	for i := 0; i < hub.MaxBotTriggersPerOwner; i++ {
		if _, err := store2.CreateBotTrigger(ctx, hub.BotTrigger{
			OwnerID: "budget-owner", Kind: hub.BotTriggerSchedule, TargetKind: hub.BotTriggerTargetCompanion,
			TargetID: "comp-b", Title: "t", Prompt: "p", IntervalMinutes: 10,
		}); err != nil {
			t.Fatalf("create %d failed: %v", i, err)
		}
	}
	if _, err := store2.CreateBotTrigger(ctx, hub.BotTrigger{
		OwnerID: "budget-owner", Kind: hub.BotTriggerSchedule, TargetKind: hub.BotTriggerTargetCompanion,
		TargetID: "comp-b", Title: "over", Prompt: "p", IntervalMinutes: 10,
	}); err == nil {
		t.Fatal("expected 65th trigger to be rejected by budget cap")
	}
	_ = context.Background()
}
