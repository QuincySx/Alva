// INPUT: testing, real private product/native stores and a plain HubServiceDependencies value
// OUTPUT: Regression tests for dependency-driven HubService construction, route lists and delegation from NewHubService
// POS: [L7 Hub product] Headless construction tests without windows, credentials or external engines.
package product

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/platform/storage/session"
)

type dependencyFixture struct {
	deps HubServiceDependencies
}

func newDependencyFixture(t *testing.T) dependencyFixture {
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
	runtime := hub.New(store)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = runtime.Close(ctx)
	})
	target := hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	return dependencyFixture{deps: HubServiceDependencies{Store: store, Runtime: runtime, Repository: repo, DefaultTarget: target, DataDirectory: directory, Demo: true}}
}

func TestHubServiceDependenciesDefaultsToTheDefaultTargetRoute(t *testing.T) {
	f := newDependencyFixture(t)
	service, err := NewHubServiceWithDependencies(f.deps)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(service.Targets, []hub.Target{f.deps.DefaultTarget}) {
		t.Fatalf("targets = %+v, want only the default route", service.Targets)
	}
	if service.Traces == nil || service.Conversations == nil || service.Turns == nil || service.SubagentTranscripts == nil {
		t.Fatal("construction left a built-in reader unset")
	}
	if service.HasWorktrees() {
		t.Fatal("service reports worktrees that were never supplied")
	}
}

func TestHubServiceDependenciesHonoursAnEmptyConfiguredRouteList(t *testing.T) {
	f := newDependencyFixture(t)
	f.deps.TargetsConfigured = true
	service, err := NewHubServiceWithDependencies(f.deps)
	if err != nil {
		t.Fatal(err)
	}
	if len(service.Targets) != 0 {
		t.Fatalf("a connections-only service exposed routes %+v", service.Targets)
	}
	external := hub.Target{EngineID: "codex", ModelID: "m", ProviderID: "p", AccountSource: "a", BillingRoute: "b"}
	f.deps.Targets = []hub.Target{f.deps.DefaultTarget, external}
	service, err = NewHubServiceWithDependencies(f.deps)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(service.Targets, f.deps.Targets) {
		t.Fatalf("targets = %+v", service.Targets)
	}
	f.deps.Targets[1].ModelID = "mutated"
	if service.Targets[1].ModelID != "m" {
		t.Fatal("service aliases the caller's route list")
	}
}

func TestHubServiceDependenciesRejectsMissingRequiredOwners(t *testing.T) {
	f := newDependencyFixture(t)
	missingRuntime := f.deps
	missingRuntime.Runtime = nil
	if _, err := NewHubServiceWithDependencies(missingRuntime); err == nil {
		t.Fatal("constructed without a runtime")
	}
	invalid := f.deps
	invalid.DefaultTarget = hub.Target{}
	if _, err := NewHubServiceWithDependencies(invalid); err == nil {
		t.Fatal("constructed with an invalid default target")
	}
}

func TestNewHubServiceDelegatesToDependencies(t *testing.T) {
	f := newDependencyFixture(t)
	legacy, err := NewHubService(f.deps.Store, f.deps.Runtime, f.deps.Repository, f.deps.DefaultTarget, f.deps.DataDirectory, true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(legacy.DefaultTarget, f.deps.DefaultTarget) || !legacy.Demo || len(legacy.Targets) != 1 || legacy.Settings == nil {
		t.Fatalf("legacy constructor drifted: %+v", legacy.Targets)
	}
}
