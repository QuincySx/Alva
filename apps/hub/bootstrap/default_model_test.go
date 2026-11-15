// INPUT: The shared connections-only assembly, real temporary SQLite stores, saved connections and an explicit external CLI fixture
// OUTPUT: New-task route precedence across reopen: launch flag, application default model, first available route and unavailable default
// POS: [L7 Hub product test] The actual Open wiring decides new-task routes without executing, and never retargets saved sessions
package bootstrap

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

func activeRoute(t *testing.T, a *Application, id string) hub.Target {
	t.Helper()
	detail, err := a.Store.Detail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := product.ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	return branch.Target
}

func TestConnectionsOnlyDefaultModelPersistsAndNeverSilentlySwitches(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "private")
	config := Config{OpenStores: testStores, OpenMemory: LocalMemory, OpenBindings: LocalBindings, DataDirectory: directory}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	if route := a.Service.NewTaskRoute(); route.Source != product.NewTaskRouteNone || !hub.IsUnconfiguredTarget(route.Target) {
		t.Fatal("a fresh install offers a route", route)
	}
	before, err := a.Service.Create(t.Context(), "before the first connection", "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := a.Service.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "first", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: "first-model", Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.Service.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "second", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: "second-model", Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	auto := first.Target(first.Models[0])
	if route := a.Service.NewTaskRoute(); route.Source != product.NewTaskRouteAutomatic || hub.RouteKey(route.Target) != hub.RouteKey(auto) {
		t.Fatal("the first saved connection is not the automatic route", route)
	}
	chosen := second.Target(second.Models[0])
	if _, err := a.Service.SetDefaultModel(t.Context(), a.Service.Preferences.Snapshot(), chosen); err != nil {
		t.Fatal(err)
	}
	closeApp(t, a)

	a, err = Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()
	if route := a.Service.NewTaskRoute(); route.Source != product.NewTaskRouteDefault || route.Unavailable || hub.RouteKey(route.Target) != hub.RouteKey(chosen) {
		t.Fatal("the saved default model did not survive reopen", route)
	}
	fresh, err := a.Service.Create(t.Context(), "after reopen", "")
	if err != nil {
		t.Fatal(err)
	}
	if hub.RouteKey(activeRoute(t, a, fresh.ID)) != hub.RouteKey(chosen) || !hub.IsUnconfiguredTarget(activeRoute(t, a, before.ID)) {
		t.Fatal("default applied to the wrong sessions")
	}
	current, _ := a.Service.Connections.Connection(second.ID)
	if err := a.Service.Connections.Delete(t.Context(), current.ID, current.Revision); err != nil {
		t.Fatal(err)
	}
	route := a.Service.NewTaskRoute()
	if route.Source != product.NewTaskRouteDefault || !route.Unavailable || hub.RouteKey(route.Target) != hub.RouteKey(chosen) {
		t.Fatal("a deleted default was replaced by another account", route)
	}
	orphan, err := a.Service.Create(t.Context(), "default deleted", "")
	if err != nil {
		t.Fatal(err)
	}
	if hub.RouteKey(activeRoute(t, a, orphan.ID)) == hub.RouteKey(auto) || hub.RouteKey(activeRoute(t, a, fresh.ID)) != hub.RouteKey(chosen) {
		t.Fatal("an unavailable default silently switched new or saved work to another route")
	}
	if a.Runtime.HasActive() {
		t.Fatal("route selection executed a model")
	}
}

func TestDefaultEngineFlagWinsOverApplicationDefaultModel(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "not-started")
	config := externalProfileConfig(t, filepath.Join(t.TempDir(), "data"), t.TempDir(), marker)
	config.Demo, config.OpenMemory = false, LocalMemory
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := a.Service.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "saved", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: "saved-model", Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	chosen := entry.Target(entry.Models[0])
	if route := a.Service.NewTaskRoute(); route.Source != product.NewTaskRouteAutomatic || hub.RouteKey(route.Target) != hub.RouteKey(chosen) {
		t.Fatal("a connection did not come before the external engine", route)
	}
	if _, err := a.Service.SetDefaultModel(t.Context(), a.Service.Preferences.Snapshot(), chosen); err != nil {
		t.Fatal(err)
	}
	closeApp(t, a)

	config.DefaultEngine = "codex"
	a, err = Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	route := a.Service.NewTaskRoute()
	if route.Source != product.NewTaskRouteLaunch || route.Target.EngineID != "codex" {
		t.Fatal("--default-engine did not win over the application default", route)
	}
	launched, err := a.Service.Create(t.Context(), "launch flag", "")
	if err != nil {
		t.Fatal(err)
	}
	if activeRoute(t, a, launched.ID).EngineID != "codex" || a.Service.Preferences.Snapshot().DefaultModel != hub.RouteOf(chosen) {
		t.Fatal("launch flag changed the saved default or the new task route")
	}
	closeApp(t, a)

	config.DefaultEngine = ""
	a, err = Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeApp(t, a) }()
	if route := a.Service.NewTaskRoute(); route.Source != product.NewTaskRouteDefault || hub.RouteKey(route.Target) != hub.RouteKey(chosen) {
		t.Fatal("without the flag the application default did not apply", route)
	}
	if hub.RouteKey(activeRoute(t, a, launched.ID)) == hub.RouteKey(chosen) {
		t.Fatal("a saved session moved to the application default")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) || a.Runtime.HasActive() {
		t.Fatal("default selection started a CLI", err)
	}
}
