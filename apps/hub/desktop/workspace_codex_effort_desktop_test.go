//go:build desktop

package hubdesktop

import (
	"context"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func codexEffortFixture(t *testing.T, models ...string) *product.HubService {
	t.Helper()
	s := codexPickerFixture(t, func(context.Context, hub.LocalEngine) ([]string, error) { return models, nil })
	// Codex accepts effort independently of sampling controls.
	if err := s.Runtime.RegisterDescriptor("codex", engine.Descriptor{Runtime: &settingsRunningEngine{}, Config: engine.ConfigSurface{ProviderProtocol: "native", SupportsReasoningEffort: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LocalEngines.RefreshModels(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	return s
}

func checkCodexEffort(t *testing.T, v *ui.Tester, want string) {
	t.Helper()
	for _, choice := range []string{"默认", "低", "中", "高"} {
		button, ok := v.Access("Model effort: " + choice)
		if !ok || button.Disabled || button.Checked != (choice == want) {
			t.Fatalf("effort %q: present=%t disabled=%t checked=%t, want %q selected", choice, ok, button.Disabled, button.Checked, want)
		}
	}
}

func TestCodexSubscriptionPickerEffortStaysWithCandidate(t *testing.T) {
	const first, second = "gpt-6.2-sol", "gpt-6.3-astra"
	s := codexEffortFixture(t, first, second)
	p := NewNativePage(s)
	p.model.Draft = "保留草稿"
	v := ui.NewTester(workspaceStaticView(p), 1240, 850)
	original := p.workspaceComposerTarget()
	revision := s.LocalEngines.Snapshot().Revision
	open := func() {
		t.Helper()
		connectionClick(t, v, "Agent and model")
		connectionClick(t, v, "Filter models: Codex 订阅")
		connectionClick(t, v, "Model options: "+first)
		checkCodexEffort(t, v, "默认")
	}
	open()
	connectionClick(t, v, "Model effort: 中")
	checkCodexEffort(t, v, "中")
	v.Key(0, ui.KeyEscape)
	v.Key(0, ui.KeyEscape)
	if p.composer.targetOpen {
		t.Fatal("Escape did not dismiss the picker")
	}
	open()
	connectionClick(t, v, "Model effort: 高")
	checkCodexEffort(t, v, "高")
	connectionType(t, v, "Search models", "astra")
	connectionClick(t, v, "Model options: "+second)
	checkCodexEffort(t, v, "默认")
	connectionClick(t, v, "Model effort: 低")
	checkCodexEffort(t, v, "低")
	connectionClick(t, v, "Model effort: 默认")
	checkCodexEffort(t, v, "默认")
	connectionClick(t, v, "Clear model search")
	connectionClick(t, v, "Model options: "+first)
	checkCodexEffort(t, v, "高")
	saveDefaultModelScreenshot(t, v, "codex-candidate-effort.png")

	base := s.LocalEngines.Targets()[0]
	for _, model := range []string{"engine-default", first, second} {
		target := base
		target.ModelID = model
		if pref := s.Connections.ModelPreference(target); pref.Revision != 0 {
			t.Fatalf("effort was written before selecting %q: %+v", model, pref)
		}
	}
	if s.LocalEngines.Snapshot().Revision != revision || codexTargets(s) != 1 || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(original) {
		t.Fatal("previewing effort selected or saved a model")
	}
	connectionClick(t, v, "Use codex · "+first)
	waitWorkspace(t, p, v, func() bool { return !p.composer.targetOpen && !p.composer.modelPicker.saving })
	chosen := p.workspaceComposerTarget()
	pref := s.Connections.ModelPreference(chosen)
	if chosen.EngineID != "codex" || chosen.ModelID != first || pref.Options.Generation.ReasoningEffort != "high" || p.workspaceTargetOptions(chosen).Generation.ReasoningEffort != "high" {
		t.Fatalf("selected model did not retain its draft effort: %+v preference=%+v", chosen, pref)
	}
	other := base
	other.ModelID = second
	if s.Connections.ModelPreference(other).Revision != 0 || s.Connections.ModelPreference(base).Revision != 0 || codexTargets(s) != 2 {
		t.Fatal("choosing one model changed another model or the default")
	}
	sessions, err := s.Store.ListSessions(t.Context(), 8)
	if err != nil || len(sessions) != 0 || s.Runtime.HasActive() || p.model.Draft != "保留草稿" {
		t.Fatal("selecting effort sent or lost the draft", err)
	}
}

func TestCodexSubscriptionPickerEffortCurrentSession(t *testing.T) {
	const model = "gpt-6.2-sol"
	s := codexEffortFixture(t, model)
	session, err := s.Create(t.Context(), "existing chat", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	v := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.selectSession(session.ID)
	waitWorkspace(t, p, v, func() bool {
		return !p.polling && p.detail.Session.ID == session.ID && p.workspaceSessionModelOptionsProblem() == ""
	})
	connectionClick(t, v, "Agent and model")
	connectionClick(t, v, "Filter models: Codex 订阅")
	connectionClick(t, v, "Model options: "+model)
	connectionClick(t, v, "Model effort: 中")
	checkCodexEffort(t, v, "中")
	if before, err := s.SessionModelOptions(t.Context(), session.ID); err != nil || len(before.Entries) != 0 || codexTargets(s) != 1 {
		t.Fatal("pending effort changed the session or subscription", before, err)
	}
	connectionClick(t, v, "Use codex · "+model)
	waitWorkspace(t, p, v, func() bool {
		return !p.busy && !p.polling && p.workspaceComposerTarget().ModelID == model && p.workspaceSessionModelOptionsProblem() == ""
	})
	chosen := p.workspaceComposerTarget()
	value, err := s.SessionModelOptions(t.Context(), session.ID)
	options, found := value.Options(chosen)
	if err != nil || !found || len(value.Entries) != 1 || options.Generation.ReasoningEffort != "medium" || p.workspaceTargetOptions(chosen).Generation.ReasoningEffort != "medium" {
		t.Fatal("selected model lost its session effort", value, err)
	}
	if p.selected != session.ID || chosen.EngineID != "codex" || s.Connections.ModelPreference(chosen).Revision != 0 || s.Runtime.HasActive() {
		t.Fatal("session selection changed model defaults, switched session or ran a turn")
	}
}
