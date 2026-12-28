package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// coreOnlyStore wraps a real CoreProductStorage while hiding all optional
// module interfaces (AutomationStore, TeamStore, CompanionStore, BotTriggerClaimStore, etc.).
type coreOnlyStore struct {
	CoreProductStorage
}

type probeTrackingStore struct {
	ProductStorage
	autoProbes atomic.Int32
	botProbes  atomic.Int32
}

func (s *probeTrackingStore) HasScheduledAutomations(ctx context.Context) (bool, error) {
	s.autoProbes.Add(1)
	if r, ok := s.ProductStorage.(scheduledAutomationsReader); ok {
		return r.HasScheduledAutomations(ctx)
	}
	return false, nil
}

func (s *probeTrackingStore) HasScheduledBotTriggers(ctx context.Context) (bool, error) {
	s.botProbes.Add(1)
	if r, ok := s.ProductStorage.(scheduledBotTriggersReader); ok {
		return r.HasScheduledBotTriggers(ctx)
	}
	return false, nil
}

func TestMinimalCoreOpensWithStoreWithoutAutomationOrBotPorts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	factory := func(ctx context.Context, dir string) (Stores, error) {
		full, err := LocalStores(ctx, dir)
		if err != nil {
			return full, err
		}
		return Stores{Core: coreOnlyStore{CoreProductStorage: full.Product}, Sessions: full.Sessions}, nil
	}

	// Minimal core opens and executes a Session without implementing AutomationStore or Bot ports.
	minimalDir := filepath.Join(t.TempDir(), "minimal-core-only")
	app, err := OpenWithOptions(ctx, Config{
		OpenStores:    factory,
		DataDirectory: minimalDir,
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()))
	if err != nil {
		t.Fatalf("Open minimal core with coreOnlyStore: %v", err)
	}
	if app.Service.Automations != nil || app.Service.BotTriggers != nil || app.Service.Companions != nil || app.Service.Teams != nil {
		closeApp(t, app)
		t.Fatal("optional services unexpectedly mounted in minimal core")
	}
	sess, err := app.Service.Create(ctx, "core-only", "")
	if err != nil {
		closeApp(t, app)
		t.Fatal(err)
	}
	if _, err := app.Service.Submit(ctx, sess.ID, "hello without automations", nil); err != nil {
		closeApp(t, app)
		t.Fatal(err)
	}
	if detail := awaitTerminal(t, app, sess.ID); detail.Session.Status != engine.Succeeded {
		closeApp(t, app)
		t.Fatalf("status = %q, want Succeeded", detail.Session.Status)
	}
	closeApp(t, app)

	// Reopen minimal core: saved history is readable and no optional directories exist.
	reopened, err := OpenWithOptions(ctx, Config{
		OpenStores:    factory,
		DataDirectory: minimalDir,
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()))
	if err != nil {
		t.Fatalf("Reopen minimal core: %v", err)
	}
	history, err := reopened.coreStore.History(ctx, sess.ID, 0, 64)
	if err != nil || len(history) == 0 {
		closeApp(t, reopened)
		t.Fatalf("minimal core reopened history missing: len=%d err=%v", len(history), err)
	}
	for _, sub := range []string{"remote", "plugins", "search", "browser-profiles", "turn-changes", "managed-workers"} {
		if _, err := os.Stat(filepath.Join(minimalDir, sub)); !errors.Is(err, os.ErrNotExist) {
			closeApp(t, reopened)
			t.Fatalf("minimal core unexpectedly created %q directory (err=%v)", sub, err)
		}
	}
	closeApp(t, reopened)

	// Explicitly enabling Automations against a store missing AutomationStore fails before start.
	_, err = OpenWithOptions(ctx, Config{
		OpenStores:    factory,
		DataDirectory: filepath.Join(t.TempDir(), "missing-auto-port"),
		Demo:          true,
	}, WithFeatures(FeatureSet{Automations: FeatureEnabled}))
	if err == nil || !strings.Contains(err.Error(), "automations") || !strings.Contains(err.Error(), "AutomationStore") {
		t.Fatalf("expected explicit missing AutomationStore error, got %v", err)
	}
}

func TestOrdinaryAutomationsRunWithoutBotAndDeduplicateConcurrentTicks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := filepath.Join(t.TempDir(), "auto-only")
	var tracker *probeTrackingStore
	factory := func(ctx context.Context, dir string) (Stores, error) {
		full, err := LocalStores(ctx, dir)
		if err != nil {
			return full, err
		}
		tracker = &probeTrackingStore{ProductStorage: full.Product}
		full.Product = tracker
		return full, nil
	}

	app, err := OpenWithOptions(ctx, Config{
		OpenStores:    factory,
		DataDirectory: dataDir,
		Demo:          true,
	}, WithFeatures(FeatureSet{Automations: FeatureEnabled}))
	if err != nil {
		t.Fatalf("Open automations-only: %v", err)
	}
	defer closeApp(t, app)

	if app.Service.Automations == nil {
		t.Fatal("expected Automations coordinator")
	}
	if app.Service.Companions != nil || app.Service.Teams != nil || app.Service.BotTriggers != nil {
		t.Fatal("Bot services unexpectedly mounted in automations-only profile")
	}
	if err := app.StartBackground(ctx); err != nil {
		t.Fatalf("StartBackground: %v", err)
	}

	sess, err := app.Service.Create(ctx, "headless-auto", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.Store.CreateAutomation(ctx, sess.ID, hub.AutomationDraft{
		Title:           "periodic check",
		Prompt:          "run scheduled check",
		IntervalMinutes: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	job, err = app.Service.SetAutomationEnabled(ctx, sess.ID, job.ID, job.Revision, true, true)
	if err != nil {
		t.Fatal(err)
	}

	// Keep-alive probe must report true and must never query Bot triggers.
	hasWork, err := app.HasScheduledWork(ctx)
	if err != nil || !hasWork {
		t.Fatalf("HasScheduledWork = (%v, %v), want (true, nil)", hasWork, err)
	}
	if tracker.autoProbes.Load() == 0 || tracker.botProbes.Load() != 0 {
		t.Fatalf("probes = (auto:%d, bot:%d), want auto>0 and bot==0", tracker.autoProbes.Load(), tracker.botProbes.Load())
	}

	// Concurrent ticks for the same due timestamp must admit exactly one execution.
	dueAt := job.NextRunAt + 1000
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = app.Service.Automations.Tick(ctx, dueAt)
		}()
	}
	wg.Wait()

	detail := awaitTerminal(t, app, sess.ID)
	if detail.Session.Status != engine.Succeeded {
		t.Fatalf("scheduled turn status = %q, want Succeeded", detail.Session.Status)
	}
	history, err := app.Store.History(ctx, sess.ID, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	turnIDs := map[string]struct{}{}
	for _, row := range history {
		if row.TurnID != "" {
			turnIDs[row.TurnID] = struct{}{}
		}
	}
	if len(turnIDs) != 1 {
		t.Fatalf("concurrent ticks produced %d turns, want exactly 1", len(turnIDs))
	}
}

func TestAutomationsTogglePreservesSavedRowsAcrossDisableAndReenable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := filepath.Join(t.TempDir(), "toggle-preserve")

	// 1. Enable ordinary automations and persist an enabled job.
	app, err := OpenWithOptions(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	}, WithFeatures(FeatureSet{Automations: FeatureEnabled}))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := app.Service.Create(ctx, "keep-job", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	job, err := app.Store.CreateAutomation(ctx, sess.ID, hub.AutomationDraft{Title: "keep", Prompt: "ping", IntervalMinutes: 30})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Service.SetAutomationEnabled(ctx, sess.ID, job.ID, job.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	closeApp(t, app)

	// 2. Reopen with Bot enabled and Automations explicitly disabled:
	//    chat still works and leftover automation row does NOT retain host.
	app, err = OpenWithOptions(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	}, WithFeatures(FeatureSet{Bot: true, Automations: FeatureDisabled}))
	if err != nil {
		t.Fatal(err)
	}
	if app.Service.Automations != nil || app.Service.Companions == nil {
		closeApp(t, app)
		t.Fatalf("unexpected modules: automations=%v companions=%v", app.Service.Automations != nil, app.Service.Companions != nil)
	}
	if hasWork, err := app.HasScheduledWork(ctx); err != nil || hasWork {
		closeApp(t, app)
		t.Fatalf("disabled automation retained host: (%v, %v)", hasWork, err)
	}
	if _, err := app.Service.Submit(ctx, sess.ID, "chat with bot on and automations off", nil); err != nil {
		closeApp(t, app)
		t.Fatal(err)
	}
	if detail := awaitTerminal(t, app, sess.ID); detail.Session.Status != engine.Succeeded {
		closeApp(t, app)
		t.Fatalf("chat turn status = %q, want Succeeded", detail.Session.Status)
	}
	closeApp(t, app)

	// 3. Reopen with both Bot and Automations disabled: leftover rows still do not retain host.
	app, err = OpenWithOptions(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()))
	if err != nil {
		t.Fatal(err)
	}
	if hasWork, err := app.HasScheduledWork(ctx); err != nil || hasWork {
		closeApp(t, app)
		t.Fatalf("minimal core retained host on leftover rows: (%v, %v)", hasWork, err)
	}
	closeApp(t, app)

	// 4. Re-enable Automations: original saved job is still intact and retains host again.
	app, err = OpenWithOptions(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	}, WithFeatures(FeatureSet{Automations: FeatureEnabled}))
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, app)
	got, err := app.Store.Automation(ctx, sess.ID, job.ID)
	if err != nil || !got.Enabled {
		t.Fatalf("saved automation lost across toggle: %+v err=%v", got, err)
	}
	if hasWork, err := app.HasScheduledWork(ctx); err != nil || !hasWork {
		t.Fatalf("re-enabled automations did not report scheduled work: (%v, %v)", hasWork, err)
	}
}
