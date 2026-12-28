package bootstrap

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestBotTriggersModuleRequiresTargetAndFourCombinationMatrix(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Missing Bot/Companion target must reject explicit BotTriggers configuration.
	if _, err := OpenWithOptions(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: filepath.Join(t.TempDir(), "missing-target"),
		Demo:          true,
	}, WithFeatures(FeatureSet{Bot: false, BotTriggers: FeatureEnabled})); err == nil || !strings.Contains(err.Error(), "bot-triggers") {
		t.Fatalf("expected missing target rejection for bot-triggers, got %v", err)
	}

	dataDir := filepath.Join(t.TempDir(), "four-matrix")
	// Seed one ordinary automation, one scheduled Bot trigger, and one webhook Bot trigger.
	seed, err := Open(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := seed.Service.Create(ctx, "ordinary-session", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	autoJob, err := seed.Store.CreateAutomation(ctx, sess.ID, hub.AutomationDraft{
		Title:           "ordinary job",
		Prompt:          "check",
		IntervalMinutes: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	autoJob, err = seed.Service.SetAutomationEnabled(ctx, sess.ID, autoJob.ID, autoJob.Revision, true, true)
	if err != nil {
		t.Fatal(err)
	}
	trigStore, ok := seed.Store.(hub.BotTriggerClaimStore)
	if !ok {
		t.Fatal("sqlite store missing BotTriggerClaimStore")
	}
	schedTrig, err := trigStore.CreateBotTrigger(ctx, hub.BotTrigger{
		OwnerID:         hub.LocalCompanionOwner,
		Kind:            hub.BotTriggerSchedule,
		TargetKind:      hub.BotTriggerTargetCompanion,
		TargetID:        "comp-matrix",
		Title:           "scheduled bot",
		Prompt:          "inspect",
		IntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	schedTrig, err = trigStore.SetBotTriggerEnabled(ctx, schedTrig.OwnerID, schedTrig.ID, schedTrig.Revision, true, "fp", time.Now().Add(time.Hour).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	webhookTrig, err := trigStore.CreateBotTrigger(ctx, hub.BotTrigger{
		OwnerID:      hub.LocalCompanionOwner,
		Kind:         hub.BotTriggerWebhook,
		TargetKind:   hub.BotTriggerTargetCompanion,
		TargetID:     "comp-matrix",
		Title:        "webhook bot",
		Prompt:       "handle hook",
		SecretHint:   "abc...xyz",
		SecretSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trigStore.SetBotTriggerEnabled(ctx, webhookTrig.OwnerID, webhookTrig.ID, webhookTrig.Revision, true, "fp", 0); err != nil {
		t.Fatal(err)
	}
	closeApp(t, seed)

	checkMatrix := func(name string, f FeatureSet, wantAuto, wantBot, wantWork bool) {
		t.Helper()
		app, err := OpenWithOptions(ctx, Config{
			OpenStores:    LocalStores,
			DataDirectory: dataDir,
			Demo:          true,
		}, WithFeatures(f))
		if err != nil {
			t.Fatalf("%s: Open: %v", name, err)
		}
		defer closeApp(t, app)
		if (app.Service.Automations != nil) != wantAuto || (app.Service.BotTriggers != nil) != wantBot {
			t.Fatalf("%s: mounted=(auto:%v, bot:%v), want=(%v,%v)", name, app.Service.Automations != nil, app.Service.BotTriggers != nil, wantAuto, wantBot)
		}
		if err := app.StartBackground(ctx); err != nil {
			t.Fatalf("%s: StartBackground: %v", name, err)
		}
		got, err := app.HasScheduledWork(ctx)
		if err != nil || got != wantWork {
			t.Fatalf("%s: HasScheduledWork=(%v,%v), want (%v,nil)", name, got, err, wantWork)
		}
	}

	// Combination 1: Only Bot scheduled enabled.
	checkMatrix("bot-only", FeatureSet{Bot: true, Automations: FeatureDisabled}, false, true, true)
	// Combination 2: Only ordinary Automations enabled.
	checkMatrix("automations-only", FeatureSet{Bot: false, Automations: FeatureEnabled}, true, false, true)
	// Combination 3: Both enabled.
	checkMatrix("both-enabled", FeatureSet{Bot: true, Automations: FeatureEnabled}, true, true, true)
	// Combination 4: Both disabled -> leftover enabled rows do not retain host.
	checkMatrix("both-disabled", FeatureSet{Bot: false, Automations: FeatureDisabled}, false, false, false)

	// Pause ordinary automation: Bot-only and Both still retain, Automations-only releases.
	p1, err := Open(ctx, Config{OpenStores: LocalStores, DataDirectory: dataDir, Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	curAuto, err := p1.Store.Automation(ctx, sess.ID, autoJob.ID)
	if err != nil {
		closeApp(t, p1)
		t.Fatal(err)
	}
	if _, err := p1.Service.SetAutomationEnabled(ctx, sess.ID, curAuto.ID, curAuto.Revision, false, false); err != nil {
		closeApp(t, p1)
		t.Fatal(err)
	}
	if hasWork, err := p1.HasScheduledWork(ctx); err != nil || !hasWork {
		closeApp(t, p1)
		t.Fatalf("after pausing ordinary automation, scheduled Bot trigger should still retain: (%v,%v)", hasWork, err)
	}
	closeApp(t, p1)
	checkMatrix("automations-only-after-pause", FeatureSet{Bot: false, Automations: FeatureEnabled}, true, false, false)

	// Pause scheduled Bot trigger too: webhook-only trigger must NOT retain detached Hub.
	p2, err := Open(ctx, Config{OpenStores: LocalStores, DataDirectory: dataDir, Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, p2)
	ts := p2.Store.(hub.BotTriggerClaimStore)
	if _, err := ts.SetBotTriggerEnabled(ctx, schedTrig.OwnerID, schedTrig.ID, schedTrig.Revision, false, "", 0); err != nil {
		t.Fatal(err)
	}
	if hasWork, err := p2.HasScheduledWork(ctx); err != nil || hasWork {
		t.Fatalf("webhook-only trigger unexpectedly retained Hub: (%v, %v)", hasWork, err)
	}
}
