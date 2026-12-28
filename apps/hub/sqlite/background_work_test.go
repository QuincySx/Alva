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
