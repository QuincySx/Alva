//go:build desktop

package hubdesktop

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestCodexSubscriptionPickerEmptyRefreshClearsDiscoveredOnly(t *testing.T) {
	var calls atomic.Int32
	s := codexPickerFixture(t, func(context.Context, hub.LocalEngine) ([]string, error) {
		if calls.Add(1) == 1 {
			return []string{"saved-model", "old-discovery"}, nil
		}
		return []string{}, nil
	})
	local := s.LocalEngines
	if err := local.SaveModels(t.Context(), local.Snapshot().Revision, "codex", []string{"saved-model"}); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	waitWorkspace(t, p, tester, func() bool { _, ok := tester.Find("Use codex · old-discovery"); return ok })
	connectionClick(t, tester, "Refresh Codex subscription models")
	waitWorkspace(t, p, tester, func() bool { return calls.Load() == 2 && !p.composer.modelPicker.codex.loading })
	if _, ok := tester.Find("Use codex · old-discovery"); ok {
		t.Fatal("empty subscription list left an unsaved model selectable")
	}
	for _, id := range []string{"engine-default", "saved-model"} {
		if _, ok := tester.Find("Use codex · " + id); !ok {
			t.Fatalf("empty subscription list hid configured model %s", id)
		}
	}
	if codexTargets(s) != 2 {
		t.Fatal("refresh changed configured models")
	}
}

func TestCodexSubscriptionPickerSlowDiscoveryPreservesOtherSourceFocus(t *testing.T) {
	release := make(chan struct{})
	s := codexPickerFixture(t, func(ctx context.Context, _ hub.LocalEngine) ([]string, error) {
		select {
		case <-release:
			return []string{"late-discovery"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	other := s.DefaultTarget
	other.ModelID = "second-model"
	s.Targets = append(s.Targets, other)
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	connectionClick(t, tester, "Filter models: "+workspaceTargetSource(other))
	connectionClick(t, tester, "Search models")
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeyEnd)
	picker := &p.composer.modelPicker
	const label = "Use alva · second-model"
	if !tester.Focused(label) || picker.active != 1 || !picker.codex.loading {
		t.Fatal("expected keyboard focus on the second model during subscription discovery")
	}
	close(release)
	waitWorkspace(t, p, tester, func() bool { return !picker.codex.loading })
	if !tester.Focused(label) || picker.active != 1 || picker.provider != workspaceModelConnection(other) {
		t.Fatalf("late subscription result moved keyboard selection: active=%d source=%q", picker.active, picker.provider)
	}
	tester.Key(0, ui.KeyEnter)
	if target := p.workspaceComposerTarget(); hub.RouteKey(target) != hub.RouteKey(other) {
		t.Fatalf("Enter chose the wrong route after discovery: %+v", target)
	}
}

func TestCodexSubscriptionPickerRejectsOldAccountChoice(t *testing.T) {
	s := codexPickerFixture(t, func(context.Context, hub.LocalEngine) ([]string, error) {
		return []string{"old-account-model"}, nil
	})
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	const label = "Use codex · old-account-model"
	waitWorkspace(t, p, tester, func() bool { _, ok := tester.Find(label); return ok })

	// A second window replaces the CLI account while the original menu is open.
	local := s.LocalEngines
	if err := local.Disable(t.Context(), local.Snapshot().Revision, "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := local.ProbeExecutable(t.Context(), "codex", "/other/codex"); err != nil {
		t.Fatal(err)
	}
	if err := local.Enable(t.Context(), local.Snapshot().Revision, "codex"); err != nil {
		t.Fatal(err)
	}
	revision := local.Snapshot().Revision
	connectionClick(t, tester, label)
	picker := &p.composer.modelPicker
	waitWorkspace(t, p, tester, func() bool { return !picker.codex.saving })
	if !p.composer.targetOpen || picker.problem == "" && picker.codex.notice == "" {
		t.Fatal("a stale selection needs a visible error in the picker")
	}
	if local.Snapshot().Revision != revision || codexTargets(s) != 1 || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(s.DefaultTarget) {
		t.Fatal("old subscription model was saved or selected for a replacement account")
	}
}
