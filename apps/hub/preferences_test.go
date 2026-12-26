package hub_test

import (
	"errors"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestPreferenceChoicesBelongToConsumer(t *testing.T) {
	choices := hub.PreferenceChoices()
	choices.Themes[0] = "consumer-theme"
	choices.Densities[0] = "consumer-density"
	choices.FontSizes[0] = 99
	defaults := hub.DefaultPreferences()
	if err := defaults.Validate(); err != nil {
		t.Fatalf("editing choices changed default policy: %v", err)
	}
	_, err := defaults.Apply(hub.PreferenceUpdate{
		ExpectedRevision: defaults.Revision,
		Theme:            &choices.Themes[0],
	})
	if !errors.Is(err, hub.ErrInvalidPreferences) {
		t.Fatalf("consumer option unexpectedly became valid: %v", err)
	}
}

func TestPreferenceSidebarSparseUpdatesPreserveIndependentAppearance(t *testing.T) {
	value := hub.DefaultPreferences()
	value.Theme, value.FontSize, value.ReducedMotion = "dark", 16, true
	width, collapsed := 348, true
	saved, err := value.Apply(hub.PreferenceUpdate{ExpectedRevision: value.Revision, SidebarWidth: &width, SidebarCollapsed: &collapsed})
	if err != nil || saved.SidebarWidth != width || !saved.SidebarCollapsed || saved.Theme != value.Theme || saved.FontSize != value.FontSize || !saved.ReducedMotion {
		t.Fatal("layout update changed independent appearance", saved, err)
	}
	theme := "light"
	appearance, err := saved.Apply(hub.PreferenceUpdate{ExpectedRevision: saved.Revision, Theme: &theme})
	if err != nil || appearance.Theme != theme || appearance.SidebarWidth != width || !appearance.SidebarCollapsed {
		t.Fatal("appearance update replaced layout", appearance, err)
	}
	width, collapsed = 0, false
	reset, err := appearance.Apply(hub.PreferenceUpdate{ExpectedRevision: appearance.Revision, SidebarWidth: &width, SidebarCollapsed: &collapsed})
	if err != nil || reset.SidebarWidth != 0 || reset.SidebarCollapsed || reset.Theme != theme || reset.FontSize != 16 || !reset.ReducedMotion {
		t.Fatal("explicit default width/expanded state was treated as absent", reset, err)
	}
}

func TestPreferenceSidebarUsesSharedBoundedPolicy(t *testing.T) {
	initial := hub.DefaultPreferences()
	for _, width := range []int{0, hub.MinSidebarWidth, 348, hub.MaxSidebarWidth} {
		if _, err := initial.Apply(hub.PreferenceUpdate{ExpectedRevision: initial.Revision, SidebarWidth: &width}); err != nil {
			t.Fatal("valid width rejected", width, err)
		}
	}
	for _, width := range []int{-1, 1, hub.MinSidebarWidth - 1, hub.MaxSidebarWidth + 1} {
		actual, err := initial.Apply(hub.PreferenceUpdate{ExpectedRevision: initial.Revision, SidebarWidth: &width})
		if !errors.Is(err, hub.ErrInvalidPreferences) || actual != (hub.Preferences{}) {
			t.Fatal("invalid width escaped the shared policy", width, actual, err)
		}
	}
}

func TestChatReadingPreferencesSharePolicyAndKeepLayout(t *testing.T) {
	initial := hub.DefaultPreferences()
	for _, size := range []int{12, 13, 14, 16, 18} {
		for _, spacing := range []string{"compact", "", "relaxed"} {
			next, err := initial.Apply(hub.PreferenceUpdate{ExpectedRevision: initial.Revision, FontSize: &size, ReadingSpacing: &spacing})
			if err != nil {
				t.Fatal(size, spacing, err)
			}
			line, paragraph, turn := next.ReadingMetrics()
			if line <= 1 || paragraph <= 0 || turn <= paragraph || next.Density != initial.Density {
				t.Fatal(next, line, paragraph, turn)
			}
			width := 320
			layout, err := next.Apply(hub.PreferenceUpdate{ExpectedRevision: next.Revision, SidebarWidth: &width})
			if err != nil || layout.ReadingSpacing != spacing || layout.FontSize != size {
				t.Fatal(layout, err)
			}
		}
	}
	bad := "unbounded"
	if _, err := initial.Apply(hub.PreferenceUpdate{ExpectedRevision: initial.Revision, ReadingSpacing: &bad}); !errors.Is(err, hub.ErrInvalidPreferences) {
		t.Fatal(err)
	}
	for width, want := range map[string]float32{"narrow": 760, "": 820, "wide": 960, "full": 0} {
		w := width
		next, err := initial.Apply(hub.PreferenceUpdate{ExpectedRevision: initial.Revision, ReadingWidth: &w})
		if err != nil || next.ReadingWidth != width || next.ReadingMaxWidth() != want {
			t.Fatalf("width %q -> %+v max=%v err=%v", width, next, next.ReadingMaxWidth(), err)
		}
	}
	if _, err := initial.Apply(hub.PreferenceUpdate{ExpectedRevision: initial.Revision, ReadingWidth: &bad}); !errors.Is(err, hub.ErrInvalidPreferences) {
		t.Fatal(err)
	}
	choices := hub.PreferenceChoices()
	choices.ReadingSpacings[0] = bad
	choices.ReadingWidths[0] = bad
	if err := initial.Validate(); err != nil {
		t.Fatal("consumer changed policy", err)
	}
}

func TestPreferenceDefaultModelIsSparseValidatedAndClearable(t *testing.T) {
	value := hub.DefaultPreferences()
	value.Theme, value.SidebarWidth = "dark", 348
	if !value.DefaultModel.IsZero() {
		t.Fatal("a fresh preference singleton has an explicit default model")
	}
	route := hub.RouteOf(hub.Target{EngineID: "alva", ModelID: "gpt-4o", ProviderID: "openai_responses", AccountSource: "connection:abc", BillingRoute: "https://api.example/v1/responses", AutomaticAuthorized: true, RequiredCapabilities: []string{"vision"}})
	if route.Target().AutomaticAuthorized || route.Target().RequiredCapabilities != nil {
		t.Fatal("stored default carries per-Turn authorization or capabilities")
	}
	saved, err := value.Apply(hub.PreferenceUpdate{ExpectedRevision: value.Revision, DefaultModel: &route})
	if err != nil || saved.DefaultModel != route || saved.Theme != "dark" || saved.SidebarWidth != 348 {
		t.Fatal("default model update replaced independent fields", saved, err)
	}
	theme := "light"
	appearance, err := saved.Apply(hub.PreferenceUpdate{ExpectedRevision: saved.Revision, Theme: &theme})
	if err != nil || appearance.DefaultModel != route {
		t.Fatal("appearance update dropped the default model", appearance, err)
	}
	for _, bad := range []hub.ModelRoute{hub.RouteOf(hub.UnconfiguredTarget()), {EngineID: "alva", ModelID: "local-demo", ProviderID: "local", AccountSource: "local-fixture", BillingRoute: "no-billing"}, {EngineID: "alva", ModelID: "partial"}} {
		if actual, err := appearance.Apply(hub.PreferenceUpdate{ExpectedRevision: appearance.Revision, DefaultModel: &bad}); !errors.Is(err, hub.ErrInvalidPreferences) || actual != (hub.Preferences{}) {
			t.Fatal("invalid default model accepted", bad, actual, err)
		}
	}
	automatic := hub.ModelRoute{}
	cleared, err := appearance.Apply(hub.PreferenceUpdate{ExpectedRevision: appearance.Revision, DefaultModel: &automatic})
	if err != nil || !cleared.DefaultModel.IsZero() || cleared.Theme != theme {
		t.Fatal("explicit automatic choice did not clear only the default", cleared, err)
	}
}

func TestTerminalThemeSparseUpdate(t *testing.T) {
	p := hub.DefaultPreferences()
	for _, id := range hub.PreferenceChoices().TerminalThemes {
		next, err := p.Apply(hub.PreferenceUpdate{ExpectedRevision: p.Revision, TerminalTheme: &id})
		if err != nil || next.TerminalTheme != id || next.Theme != p.Theme {
			t.Fatal(next, err)
		}
		p = next
	}
	invalid := "custom"
	if _, err := p.Apply(hub.PreferenceUpdate{ExpectedRevision: p.Revision, TerminalTheme: &invalid}); !errors.Is(err, hub.ErrInvalidPreferences) {
		t.Fatal(err)
	}
}

func TestCodeThemeSparseUpdate(t *testing.T) {
	p := hub.DefaultPreferences()
	for _, id := range hub.PreferenceChoices().CodeThemes {
		next, err := p.Apply(hub.PreferenceUpdate{ExpectedRevision: p.Revision, CodeTheme: &id})
		if err != nil || next.CodeTheme != id || next.Theme != p.Theme || next.TerminalTheme != p.TerminalTheme {
			t.Fatal(next, err)
		}
		p = next
	}
	invalid := "custom"
	if _, err := p.Apply(hub.PreferenceUpdate{ExpectedRevision: p.Revision, CodeTheme: &invalid}); !errors.Is(err, hub.ErrInvalidPreferences) {
		t.Fatal(err)
	}
}
