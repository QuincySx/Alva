//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func codexPickerFixture(t *testing.T, discover func(context.Context, hub.LocalEngine) ([]string, error)) *product.HubService {
	t.Helper()
	s, _ := connectionsFixture(t)
	fake := &uiLocalEngines{found: []hub.LocalEngineCandidate{{Vendor: "codex", Name: "Codex", Command: "/test/codex", Version: "codex-cli 0.1", Path: "/test", ConfigDirectory: "/test/.codex"}}, discover: discover}
	fake.install(t, s)
	if err := s.LocalEngines.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.LocalEngines.Enable(t.Context(), s.LocalEngines.Snapshot().Revision, "codex"); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCodexSubscriptionPickerDiscoveredModels(t *testing.T) {
	s := codexPickerFixture(t, func(context.Context, hub.LocalEngine) ([]string, error) {
		return []string{"test-model-a", "test-model-b"}, nil
	})
	if _, err := s.LocalEngines.RefreshModels(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.model.Draft = "保留草稿"
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	tester.Frame()
	for _, name := range []string{"engine-default", "test-model-a", "test-model-b"} {
		if _, ok := tester.Find("Use codex · " + name); !ok {
			t.Fatalf("missing subscription model %s, visible %q", name, tester.Texts())
		}
	}
	if codexTargets(s) != 1 {
		t.Fatal("browsing the catalog must not add configured targets")
	}
	saveDefaultModelScreenshot(t, tester, "codex-subscription-picker.png")
	connectionClick(t, tester, "Use codex · test-model-b")
	waitWorkspace(t, p, tester, func() bool { return !p.composer.targetOpen })
	target := p.workspaceComposerTarget()
	if target.EngineID != "codex" || target.ModelID != "test-model-b" || s.ValidateTarget(target) != nil || codexTargets(s) != 2 || p.model.Draft != "保留草稿" {
		t.Fatalf("failed to retain chosen route and draft: %+v", target)
	}
	session, err := s.Create(t.Context(), "old chat", "")
	if err != nil {
		t.Fatal(err)
	}
	p.selectSession(session.ID)
	waitWorkspace(t, p, tester, func() bool { return !p.polling && p.detail.Session.ID == session.ID })
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	connectionClick(t, tester, "Use codex · test-model-a")
	waitWorkspace(t, p, tester, func() bool { return !p.busy && p.workspaceComposerTarget().ModelID == "test-model-a" })
	if p.selected != session.ID || codexTargets(s) != 3 || s.Runtime.HasActive() {
		t.Fatal("did not switch existing session in place or dropped previously selected model")
	}
}

func TestCodexSubscriptionPickerRetry(t *testing.T) {
	var calls atomic.Int32
	s := codexPickerFixture(t, func(context.Context, hub.LocalEngine) ([]string, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("offline")
		}
		return []string{"after-retry"}, nil
	})
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Agent and model")
	if calls.Load() != 0 {
		t.Fatal("opened Codex for unrelated provider")
	}
	connectionClick(t, tester, "Filter models: Codex 订阅")
	waitWorkspace(t, p, tester, func() bool { return tester.HasText("未能获取模型") })
	if _, ok := tester.Find("Use codex · engine-default"); !ok {
		t.Fatal("lost default on failure")
	}
	saveDefaultModelScreenshot(t, tester, "codex-subscription-retry.png")
	connectionClick(t, tester, "Refresh Codex subscription models")
	waitWorkspace(t, p, tester, func() bool { _, ok := tester.Find("Use codex · after-retry"); return ok })
	if calls.Load() != 2 || codexTargets(s) != 1 {
		t.Fatal("retry or side effect", calls.Load(), codexTargets(s))
	}
}

func TestCodexSubscriptionPickerHosted(t *testing.T) {
	s := codexPickerFixture(t, func(context.Context, hub.LocalEngine) ([]string, error) { return []string{"hosted-model"}, nil })
	client := desktopapi.Local(s)
	p := newClientPage(nil, client)
	t.Cleanup(func() { clearPresentationSeed(client) })
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.refreshPresentation()
	waitForPresentationCondition(t, tester, p, func() bool { return !p.presentation.refreshing && p.presentationSnapshot().loaded })
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	waitForPresentationCondition(t, tester, p, func() bool { _, ok := tester.Find("Use codex · hosted-model"); return ok })
	if _, ok := tester.Find("Favorite model: hosted-model"); ok {
		t.Fatal("uncommitted route offered preferences before it had a key")
	}
	connectionClick(t, tester, "Use codex · hosted-model")
	// A native window may be occluded or reuse its last frame. Publishing
	// the committed route must finish the selection without another Build.
	deadline := time.Now().Add(4 * time.Second)
	for p.composer.targetOpen && time.Now().Before(deadline) {
		p.drainUpdates()
		time.Sleep(time.Millisecond)
	}
	if p.composer.targetOpen {
		t.Fatalf("selection stalled after the hosted save, refreshing=%t problem=%q", p.presentation.refreshing, p.composer.modelPicker.problem)
	}
	tester.Frame()
	target := p.workspaceComposerTarget()
	if target.ModelID != "hosted-model" || p.api().ValidateTarget(target) != nil {
		t.Fatal("failed to validate hosted target", target)
	}
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	if _, ok := tester.Find("Model options: hosted-model"); !ok {
		t.Fatal("saved subscription model did not regain its options")
	}
}

func TestCodexSubscriptionPickerDefault(t *testing.T) {
	s := codexPickerFixture(t, func(context.Context, hub.LocalEngine) ([]string, error) { return []string{"default-codex"}, nil })
	if s.Preferences == nil {
		prefs, err := product.NewPreferencesService(t.Context(), s.Store.(hub.PreferencesStore))
		if err != nil {
			t.Fatal(err)
		}
		s.Preferences = prefs
		t.Cleanup(func() { _ = prefs.Close(context.Background()) })
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	connectionClick(t, tester, "Default model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	waitWorkspace(t, p, tester, func() bool { _, ok := tester.Find("Use codex · default-codex"); return ok })
	connectionClick(t, tester, "Use codex · default-codex")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.defaultModel.open && !p.connections.defaultModel.saving })
	if s.Preferences.Snapshot().DefaultModel.Target().ModelID != "default-codex" {
		t.Fatal("did not commit configured subscription model", p.connections.defaultModel.problem)
	}
}

// The server snapshot must contain both the saved model and its effort before
// the composer can display or send the newly selected route.
func TestCodexSubscriptionPickerHostedEffort(t *testing.T) {
	const id = "hosted-effort"
	s := codexEffortFixture(t, id)
	client := desktopapi.Local(s)
	p := newClientPage(nil, client)
	t.Cleanup(func() { clearPresentationSeed(client) })
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.refreshPresentation()
	waitForPresentationCondition(t, tester, p, func() bool { return !p.presentation.refreshing && p.presentationSnapshot().loaded })
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	waitForPresentationCondition(t, tester, p, func() bool { _, ok := tester.Find("Use codex · " + id); return ok })
	connectionClick(t, tester, "Model options: "+id)
	connectionClick(t, tester, "Model effort: 低")
	checkCodexEffort(t, tester, "低")
	connectionClick(t, tester, "Use codex · "+id)
	deadline := time.Now().Add(4 * time.Second)
	for p.composer.targetOpen && time.Now().Before(deadline) {
		p.drainUpdates()
		time.Sleep(time.Millisecond)
	}
	chosen := p.workspaceComposerTarget()
	if p.composer.targetOpen || chosen.ModelID != id || p.workspaceTargetOptions(chosen).Generation.ReasoningEffort != "low" || s.Connections.ModelPreference(chosen).Options.Generation.ReasoningEffort != "low" {
		t.Fatalf("selection ran ahead of hosted preference publication: target=%s problem=%q", chosen.ModelID, p.composer.modelPicker.problem)
	}
}

type failingCodexEffortStore struct{ product.ServiceStore }

func (s failingCodexEffortStore) SaveSessionModelOptions(context.Context, hub.SessionModelOptionsUpdate) (hub.SessionModelOptionsSnapshot, error) {
	return hub.SessionModelOptionsSnapshot{}, errors.New("cannot store reasoning effort")
}

func TestCodexSubscriptionPickerEffortFailureDoesNotSwitch(t *testing.T) {
	s := codexEffortFixture(t, "candidate")
	session, err := s.Create(t.Context(), "existing chat", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Store = failingCodexEffortStore{s.Store}
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.selectSession(session.ID)
	waitWorkspace(t, p, tester, func() bool { return !p.polling && p.workspaceSessionModelOptionsProblem() == "" })
	original := p.workspaceComposerTarget()
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	connectionClick(t, tester, "Model options: candidate")
	connectionClick(t, tester, "Model effort: 高")
	connectionClick(t, tester, "Use codex · candidate")
	picker := &p.composer.modelPicker
	waitWorkspace(t, p, tester, func() bool { return !picker.codex.saving })
	if !p.composer.targetOpen || picker.problem == "" || p.busy || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(original) || codexTargets(s) != 2 {
		t.Fatal("failed parameter write must surface the partial save and preserve the current branch", picker.problem)
	}
}
