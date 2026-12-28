package bootstrap

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

func TestModuleLifecycleRollbackOnStartFailureAndIdempotentStart(t *testing.T) {
	t.Parallel()
	var (
		firstStarts  atomic.Int32
		firstCloses  atomic.Int32
		secondStarts atomic.Int32
		failSecond   atomic.Bool
	)
	failSecond.Store(true)

	app, err := OpenWithOptions(t.Context(), Config{
		OpenStores:    LocalStores,
		DataDirectory: filepath.Join(t.TempDir(), "rollback"),
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()), WithModules(
		Module{
			Name: "mod-first",
			Start: func(context.Context) error {
				firstStarts.Add(1)
				return nil
			},
			Close: func(context.Context) error {
				firstCloses.Add(1)
				return nil
			},
		},
		Module{
			Name:  "mod-second",
			After: []string{"mod-first"},
			Start: func(context.Context) error {
				secondStarts.Add(1)
				if failSecond.Load() {
					return errors.New("boom")
				}
				return nil
			},
		},
	))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer closeApp(t, app)

	// Ordinary Open never starts background modules.
	if firstStarts.Load() != 0 || secondStarts.Load() != 0 {
		t.Fatalf("Open started background modules unexpectedly: first=%d second=%d", firstStarts.Load(), secondStarts.Load())
	}

	// Second module failure must roll back the first module.
	if err := app.StartBackground(t.Context()); err == nil || !strings.Contains(err.Error(), "mod-second") {
		t.Fatalf("expected mod-second start error, got %v", err)
	}
	if firstStarts.Load() != 1 || firstCloses.Load() != 1 || secondStarts.Load() != 1 {
		t.Fatalf("expected rollback of mod-first: starts=(%d,%d) firstCloses=%d", firstStarts.Load(), secondStarts.Load(), firstCloses.Load())
	}

	// Subsequent concurrent starts succeed and launch each module only once.
	failSecond.Store(false)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- app.StartBackground(t.Context())
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent StartBackground failed: %v", err)
		}
	}
	if firstStarts.Load() != 2 || secondStarts.Load() != 2 {
		t.Fatalf("expected exactly one new start per module after rollback, got first=%d second=%d", firstStarts.Load(), secondStarts.Load())
	}
}

func TestModuleCloseTimeoutDoesNotBlockSiblingsAndRetryNeverDoubleReleases(t *testing.T) {
	t.Parallel()
	var (
		independentCloses atomic.Int32
		dependentCloses   atomic.Int32
		dependencyCloses  atomic.Int32
		releaseDependent  atomic.Bool
		closeOrder        []string
		orderMu           sync.Mutex
	)
	record := func(name string) {
		orderMu.Lock()
		closeOrder = append(closeOrder, name)
		orderMu.Unlock()
	}

	app, err := OpenWithOptions(t.Context(), Config{
		OpenStores:    LocalStores,
		DataDirectory: filepath.Join(t.TempDir(), "close-retry"),
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()), WithModules(
		Module{
			Name: "independent",
			Close: func(context.Context) error {
				independentCloses.Add(1)
				record("independent")
				return nil
			},
		},
		Module{
			Name: "base-dep",
			Close: func(context.Context) error {
				dependencyCloses.Add(1)
				record("base-dep")
				return nil
			},
		},
		Module{
			Name:  "slow-dependent",
			After: []string{"base-dep"},
			Close: func(ctx context.Context) error {
				dependentCloses.Add(1)
				if !releaseDependent.Load() {
					<-ctx.Done()
					return ctx.Err()
				}
				record("slow-dependent")
				return nil
			},
		},
	))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	shortCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	err = app.Close(shortCtx)
	cancel()
	if err == nil {
		t.Fatal("expected Close timeout when slow-dependent blocks")
	}
	// Independent sibling closed despite slow-dependent timing out.
	if independentCloses.Load() != 1 {
		t.Fatalf("independent module close calls = %d, want 1", independentCloses.Load())
	}
	// Base dependency must stay open until slow-dependent finishes closing.
	if dependencyCloses.Load() != 0 {
		t.Fatalf("base-dep closed before its dependent finished: %d", dependencyCloses.Load())
	}

	// Retry Close after unblocking dependent.
	releaseDependent.Store(true)
	if err := app.Close(t.Context()); err != nil {
		t.Fatalf("retry Close failed: %v", err)
	}
	// Already-closed independent sibling must not be double-released.
	if independentCloses.Load() != 1 {
		t.Fatalf("independent module was double-closed on retry: %d", independentCloses.Load())
	}
	if dependentCloses.Load() != 2 || dependencyCloses.Load() != 1 {
		t.Fatalf("unexpected retry counts: dependent=%d base=%d", dependentCloses.Load(), dependencyCloses.Load())
	}
	orderMu.Lock()
	gotOrder := append([]string(nil), closeOrder...)
	orderMu.Unlock()
	depIdx, baseIdx := -1, -1
	for i, name := range gotOrder {
		if name == "slow-dependent" {
			depIdx = i
		}
		if name == "base-dep" {
			baseIdx = i
		}
	}
	if depIdx == -1 || baseIdx == -1 || depIdx > baseIdx {
		t.Fatalf("expected slow-dependent to close before base-dep, order=%v", gotOrder)
	}
}

func TestModuleValidationRejectsMissingDependencyBeforeStart(t *testing.T) {
	t.Parallel()
	_, err := OpenWithOptions(t.Context(), Config{
		OpenStores:    LocalStores,
		DataDirectory: filepath.Join(t.TempDir(), "missing-dep"),
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()), WithModules(
		Module{
			Name:  "orphan",
			After: []string{"nonexistent-dep"},
		},
	))
	if err == nil || !strings.Contains(err.Error(), "orphan") || !strings.Contains(err.Error(), "nonexistent-dep") {
		t.Fatalf("expected missing dependency error naming module and dep, got %v", err)
	}
}

func TestModuleValidationRejectsCycleWithoutCloseDeadlock(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := OpenWithOptions(ctx, Config{
		OpenStores:    LocalStores,
		DataDirectory: filepath.Join(t.TempDir(), "cycle-dep"),
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()), WithModules(
		Module{Name: "cycle-a", After: []string{"cycle-b"}},
		Module{Name: "cycle-b", After: []string{"cycle-a"}},
	))
	if err == nil || !strings.Contains(err.Error(), "cyclic") {
		t.Fatalf("expected cyclic dependency error, got %v", err)
	}
}

func TestModuleHasWorkRespectsSharedContextTimeout(t *testing.T) {
	t.Parallel()
	app, err := OpenWithOptions(t.Context(), Config{
		OpenStores:    LocalStores,
		DataDirectory: filepath.Join(t.TempDir(), "probe-timeout"),
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()), WithModules(
		Module{
			Name: "slow-probe",
			HasWork: func(ctx context.Context) (bool, error) {
				<-ctx.Done()
				return false, ctx.Err()
			},
		},
	))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer closeApp(t, app)

	probeCtx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	hasWork, err := app.HasScheduledWork(probeCtx)
	if hasWork || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HasScheduledWork = (%v, %v), want (false, DeadlineExceeded)", hasWork, err)
	}
}

type bootstrapAttentionSource struct {
	name  string
	items []hub.AttentionItem
}

func (s bootstrapAttentionSource) Name() string { return s.name }
func (s bootstrapAttentionSource) Collect(context.Context) ([]hub.AttentionItem, error) {
	return s.items, nil
}

func TestMinimalCoreWiresOptionalAttentionSourceWithoutTouchingCoreStorage(t *testing.T) {
	t.Parallel()
	app, err := OpenWithOptions(t.Context(), Config{
		OpenStores:    LocalStores,
		DataDirectory: filepath.Join(t.TempDir(), "attention-ext"),
		Demo:          true,
	}, WithFeatures(MinimalCoreFeatures()), WithAttentionSources(product.AttentionSource(bootstrapAttentionSource{
		name: "pr-workbench",
		items: []hub.AttentionItem{{
			Kind:     hub.AttentionKindPullReview,
			Severity: hub.AttentionOwnerTurn,
			TargetID: "QuincySx/Alva#1",
			Version:  "deadbeef",
			Title:    "Merge QuincySx/Alva#1?",
		}},
	})))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer closeApp(t, app)

	snap, err := app.Service.Attention.Snapshot(t.Context())
	if err != nil {
		t.Fatalf("Attention.Snapshot: %v", err)
	}
	if snap.OwnerTurnCount != 1 || len(snap.Items) != 1 || snap.Items[0].TargetID != "QuincySx/Alva#1" {
		t.Fatalf("unexpected attention snapshot: %+v", snap)
	}
}
