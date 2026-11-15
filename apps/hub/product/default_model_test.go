// INPUT: Real temporary product/native stores, committed connections, application preferences and launch routes.
// OUTPUT: New-task route precedence, first-available order, unconfigured adoption and unavailable-default regressions.
// POS: [L7 Hub product testing] New work adopts routes only when it has none; saved routes and an unavailable default never move.
package product

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

// connectionsOnlyService mirrors the shipped desktop assembly: no built-in
// route, the typed placeholder default and real connection/preference owners.
func connectionsOnlyService(t *testing.T) *HubService {
	t.Helper()
	s, _ := fixture(t)
	s.Demo, s.Targets, s.DefaultTarget = false, nil, hub.UnconfiguredTarget()
	var err error
	if s.Connections, err = NewConnectionsService(t.Context(), s.Store.(hub.ConnectionsStore)); err != nil {
		t.Fatal(err)
	}
	connections := s.Connections
	t.Cleanup(func() { _ = connections.Close(context.Background()) })
	if s.Preferences, err = NewPreferencesService(t.Context(), s.Store.(hub.PreferencesStore)); err != nil {
		t.Fatal(err)
	}
	preferences := s.Preferences
	t.Cleanup(func() { _ = preferences.Close(context.Background()) })
	return s
}

func saveTestConnection(t *testing.T, s *HubService, name string, enabled bool, models ...hub.ConnectionModel) hub.ModelConnection {
	t.Helper()
	// Saved order is (created millisecond, id); keep creations distinct.
	time.Sleep(2 * time.Millisecond)
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: name, Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: enabled, Models: models})
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func connectionRoute(t *testing.T, entry hub.ModelConnection, model string) hub.Target {
	t.Helper()
	for _, m := range entry.Models {
		if m.ID == model {
			return entry.Target(m)
		}
	}
	t.Fatal("model not in connection", model)
	return hub.Target{}
}

func sessionRoute(t *testing.T, s *HubService, id string) hub.Target {
	t.Helper()
	detail, err := s.Store.Detail(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	return branch.Target
}

func sameRoute(a, b hub.Target) bool { return hub.RouteKey(a) == hub.RouteKey(b) }

func TestNewTaskRouteFirstAvailableOrderAndPrecedence(t *testing.T) {
	s := connectionsOnlyService(t)
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteNone || !hub.IsUnconfiguredTarget(route.Target) || route.Unavailable {
		t.Fatal("nothing configured must stay on the placeholder", route)
	}
	unrouted, err := s.Create(t.Context(), "before any connection", "")
	if err != nil {
		t.Fatal(err)
	}
	// A disabled connection saved first, then two enabled ones; the first has a
	// disabled model before two enabled ones.
	saveTestConnection(t, s, "disabled first", false, hub.ConnectionModel{ID: "never", Enabled: true})
	a := saveTestConnection(t, s, "A", true, hub.ConnectionModel{ID: "a-off", Enabled: false}, hub.ConnectionModel{ID: "a-one", Enabled: true}, hub.ConnectionModel{ID: "a-two", Enabled: true})
	b := saveTestConnection(t, s, "B", true, hub.ConnectionModel{ID: "b-one", Enabled: true})
	first := connectionRoute(t, a, "a-one")
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteAutomatic || !sameRoute(route.Target, first) {
		t.Fatal("automatic choice is not the first enabled model of the first enabled connection", route)
	}
	// The session created before any connection keeps its saved route; only new
	// work adopts the route that appeared.
	if !hub.IsUnconfiguredTarget(sessionRoute(t, s, unrouted.ID)) {
		t.Fatal("an existing session was retargeted when a connection appeared")
	}
	fresh, err := s.Create(t.Context(), "after the first connection", "")
	if err != nil {
		t.Fatal(err)
	}
	if !sameRoute(sessionRoute(t, s, fresh.ID), first) {
		t.Fatal("a new task did not start on the first available route")
	}

	// Startup-configured external engines come after every connection.
	codex := hub.Target{EngineID: "codex", ModelID: "engine-default", ProviderID: "engine-default", AccountSource: "explicit CLI configuration", BillingRoute: "external runtime account"}
	s.Targets = []hub.Target{codex}
	if route := s.NewTaskRoute(); !sameRoute(route.Target, first) {
		t.Fatal("an external engine was preferred over saved connections", route)
	}
	for _, entry := range []hub.ModelConnection{a, b} {
		current, _ := s.Connections.Connection(entry.ID)
		if _, err := s.Connections.SetEnabled(t.Context(), current.ID, current.Revision, false); err != nil {
			t.Fatal(err)
		}
	}
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteAutomatic || !sameRoute(route.Target, codex) {
		t.Fatal("external engine is not the next automatic route", route)
	}
	for _, entry := range []hub.ModelConnection{a, b} {
		current, _ := s.Connections.Connection(entry.ID)
		if _, err := s.Connections.SetEnabled(t.Context(), current.ID, current.Revision, true); err != nil {
			t.Fatal(err)
		}
	}

	// The explicit default model wins over the automatic order.
	chosen := connectionRoute(t, b, "b-one")
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), chosen); err != nil {
		t.Fatal(err)
	}
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteDefault || route.Unavailable || !sameRoute(route.Target, chosen) {
		t.Fatal("explicit default not used", route)
	}
	explicit, err := s.Create(t.Context(), "explicit default", "")
	if err != nil {
		t.Fatal(err)
	}
	if !sameRoute(sessionRoute(t, s, explicit.ID), chosen) || !sameRoute(sessionRoute(t, s, fresh.ID), first) {
		t.Fatal("explicit default not applied to new work only")
	}

	// A launch route (--default-engine codex) wins over the application default.
	s.DefaultTarget, s.LaunchEngine = codex, "codex"
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteLaunch || !sameRoute(route.Target, codex) {
		t.Fatal("launch flag did not win", route)
	}
	// --default-engine alva keeps the engine: an external default is skipped and
	// the automatic rule only looks at Alva routes.
	s.DefaultTarget, s.LaunchEngine = hub.UnconfiguredTarget(), "alva"
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), codex); err != nil {
		t.Fatal(err)
	}
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteAutomatic || !sameRoute(route.Target, first) {
		t.Fatal("launch engine did not restrict the default/automatic rules", route)
	}
	s.LaunchEngine = ""
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteDefault || !sameRoute(route.Target, codex) {
		t.Fatal("explicit external default not used without a launch engine", route)
	}
	if s.Runtime.HasActive() {
		t.Fatal("route resolution executed something")
	}
}

func TestUnavailableExplicitDefaultIsNeverSilentlySwitched(t *testing.T) {
	s := connectionsOnlyService(t)
	a := saveTestConnection(t, s, "A", true, hub.ConnectionModel{ID: "shared-name", Enabled: true}, hub.ConnectionModel{ID: "a-other", Enabled: true})
	// Another account offering a model with the same ID must never stand in.
	saveTestConnection(t, s, "B", true, hub.ConnectionModel{ID: "shared-name", Enabled: true})
	chosen := connectionRoute(t, a, "shared-name")
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), chosen); err != nil {
		t.Fatal(err)
	}
	expectUnavailable := func(why string) {
		t.Helper()
		route := s.NewTaskRoute()
		if route.Source != NewTaskRouteDefault || !route.Unavailable || !sameRoute(route.Target, chosen) {
			t.Fatal(why+": unavailable default was replaced", route)
		}
		if err := s.ValidateTarget(route.Target); err == nil {
			t.Fatal(why + ": unavailable default validates as sendable")
		}
		created, err := s.Create(t.Context(), why, "")
		if err != nil {
			t.Fatal(err)
		}
		if !hub.IsUnconfiguredTarget(sessionRoute(t, s, created.ID)) {
			t.Fatal(why+": a new task silently started on another route", sessionRoute(t, s, created.ID))
		}
		if s.Preferences.Snapshot().DefaultModel != hub.RouteOf(chosen) {
			t.Fatal(why + ": the saved default itself changed")
		}
	}

	// Model disabled on the same connection.
	current, _ := s.Connections.Connection(a.ID)
	edit := connectionEdit(current)
	edit.Models[0].Enabled = false
	if _, err := s.Connections.Save(t.Context(), edit); err != nil {
		t.Fatal(err)
	}
	expectUnavailable("model disabled")
	// Re-enabled: the same exact default resolves again.
	current, _ = s.Connections.Connection(a.ID)
	edit = connectionEdit(current)
	edit.Models[0].Enabled = true
	if _, err := s.Connections.Save(t.Context(), edit); err != nil {
		t.Fatal(err)
	}
	if route := s.NewTaskRoute(); route.Unavailable || !sameRoute(route.Target, chosen) {
		t.Fatal("re-enabled default did not resolve", route)
	}
	// Connection disabled, then deleted.
	current, _ = s.Connections.Connection(a.ID)
	if _, err := s.Connections.SetEnabled(t.Context(), current.ID, current.Revision, false); err != nil {
		t.Fatal(err)
	}
	expectUnavailable("connection disabled")
	current, _ = s.Connections.Connection(a.ID)
	if err := s.Connections.Delete(t.Context(), current.ID, current.Revision); err != nil {
		t.Fatal(err)
	}
	expectUnavailable("connection deleted")
	// Choosing an unavailable route as the default is refused outright.
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), chosen); !errors.Is(err, ErrRouteUnavailable) {
		t.Fatal("an unavailable route was saved as the default", err)
	}
	// Only the explicit 自动 choice returns to the first available route.
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), hub.Target{}); err != nil {
		t.Fatal(err)
	}
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteAutomatic || route.Unavailable || route.Target.ModelID != "shared-name" || sameRoute(route.Target, chosen) {
		t.Fatal("clearing the default did not return to automatic", route)
	}
}

func TestSetDefaultModelMergesOtherFieldsButNotAConcurrentDefault(t *testing.T) {
	s := connectionsOnlyService(t)
	a := saveTestConnection(t, s, "A", true, hub.ConnectionModel{ID: "one", Enabled: true}, hub.ConnectionModel{ID: "two", Enabled: true})
	one, two := connectionRoute(t, a, "one"), connectionRoute(t, a, "two")
	base := s.Preferences.Snapshot()
	theme := "dark"
	if _, err := s.Preferences.Update(t.Context(), hub.PreferenceUpdate{ExpectedRevision: base.Revision, Theme: &theme}); err != nil {
		t.Fatal(err)
	}
	saved, err := s.SetDefaultModel(t.Context(), base, one)
	if err != nil || saved.Theme != theme || saved.DefaultModel != hub.RouteOf(one) {
		t.Fatal("an independent theme edit blocked or was lost by the default save", saved, err)
	}
	stale := saved
	if _, err := s.SetDefaultModel(t.Context(), saved, two); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetDefaultModel(t.Context(), stale, hub.Target{}); !errors.Is(err, hub.ErrPreferenceConflict) {
		t.Fatal("a stale window overwrote another window's default", err)
	}
	if s.Preferences.Snapshot().DefaultModel != hub.RouteOf(two) {
		t.Fatal("conflicting save changed the default")
	}
	s.Preferences = nil
	if _, err := s.SetDefaultModel(t.Context(), saved, one); err == nil {
		t.Fatal("default saved without a preference owner")
	}
	if route := s.NewTaskRoute(); route.Source != NewTaskRouteAutomatic || !sameRoute(route.Target, one) {
		t.Fatal("missing preference owner must fall back to the automatic rule", route)
	}
}
