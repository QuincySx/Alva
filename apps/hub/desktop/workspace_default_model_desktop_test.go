// INPUT: A connections-only product service with real connection/preference owners, the headless native window and optional ALVA_F3_SCREENSHOT_DIR
// OUTPUT: First-connection adoption by the unchosen new task, explicit-choice retention, the 默认模型 selector and the unavailable-default prompt
// POS: [L7 Hub UI test] New work follows the new-task route only while it has no route of its own; nothing silently switches
//go:build desktop

package hubdesktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func saveDefaultModelScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_F3_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

// defaultModelFixture is the shipped connections-only shape with the real
// application preference owner the default model is stored in.
func defaultModelFixture(t *testing.T) *product.HubService {
	t.Helper()
	s, _ := connectionsFixture(t)
	s.Demo, s.Targets, s.DefaultTarget = false, nil, hub.UnconfiguredTarget()
	preferences, err := product.NewPreferencesService(t.Context(), s.Store.(hub.PreferencesStore))
	if err != nil {
		t.Fatal(err)
	}
	s.Preferences = preferences
	t.Cleanup(func() { _ = preferences.Close(context.Background()) })
	return s
}

func saveDefaultModelConnection(t *testing.T, s *product.HubService, name, model string) hub.Target {
	t.Helper()
	time.Sleep(2 * time.Millisecond) // saved order is (created millisecond, id)
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: name, Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: model, Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	return entry.Target(entry.Models[0])
}

func TestFirstConnectionBecomesTheNewTaskModelWithoutPicking(t *testing.T) {
	s := defaultModelFixture(t)
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.model.Draft = "你好"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.Frame()
	if !tester.HasText("选择模型") || !tester.HasText("还没有可用的模型") {
		t.Fatal("first run does not ask for a connection", tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "01-new-task-no-connection.png")

	// The real first-run path: guidance → OpenAI preset → key/model → Save.
	connectionClick(t, tester, "Add model connection")
	settleConnections(t, p, tester)
	connectionClick(t, tester, "Add OpenAI connection")
	connectionType(t, tester, "Edit API Key", "dummy-key-never-a-real-credential")
	connectionType(t, tester, "Edit 模型 ID", "gpt-first")
	tester.Key(0, ui.KeyEnter)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if len(s.Connections.Targets()) != 1 {
		t.Fatal("first connection was not saved with an enabled model")
	}
	first := s.Connections.Targets()[0]
	connectionClick(t, tester, "Back to workspace")
	tester.Frame()
	if p.composer.target.EngineID != "" || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(first) {
		t.Fatal("the unchosen new task did not adopt the first connection", p.composer.target, p.workspaceComposerTarget())
	}
	if !tester.HasText("gpt-first") || tester.HasText("选择模型") || tester.HasText("还没有可用的模型") {
		t.Fatal("composer still asks for a model after the first connection", tester.Texts())
	}
	if problem := p.workspaceComposerSendProblem(); problem != "" {
		t.Fatal("send is still blocked after the first connection:", problem)
	}
	saveDefaultModelScreenshot(t, tester, "02-new-task-adopted-first-connection.png")

	// An explicit pick is the draft's own route: a later default never moves it.
	second := saveDefaultModelConnection(t, s, "second", "gpt-second")
	tester.Frame()
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Use alva · gpt-second")
	if hub.RouteKey(p.composer.target) != hub.RouteKey(second) {
		t.Fatal("explicit pick was not kept as the draft's route")
	}
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), first); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(second) {
		t.Fatal("a later application default replaced the user's explicit choice")
	}
	if s.Runtime.HasActive() || p.selected != "" || p.model.Draft != "你好" {
		t.Fatal("route selection created a session, executed or lost the draft")
	}
}

func TestUnchosenHomeDraftAdoptsRoutesButAChoiceSurvivesNavigation(t *testing.T) {
	s := defaultModelFixture(t)
	p := NewNativePage(s)
	p.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.Frame()
	if !hub.IsUnconfiguredTarget(p.workspaceComposerTarget()) {
		t.Fatal("no connection must show the placeholder")
	}
	// Leaving and re-entering home with no choice keeps "no choice", so a
	// connection added meanwhile is adopted; the placeholder is never a choice.
	p.stashWorkspaceHomeTransient()
	first := saveDefaultModelConnection(t, s, "first", "first-model")
	p.restoreWorkspaceHomeTransient()
	if p.composer.target.EngineID != "" || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(first) {
		t.Fatal("an unconfigured home draft did not adopt the new route", p.composer.target)
	}
	p.composer.target = hub.UnconfiguredTarget()
	p.stashWorkspaceHomeTransient()
	p.restoreWorkspaceHomeTransient()
	if p.composer.target.EngineID != "" {
		t.Fatal("a stored placeholder was restored as an explicit choice")
	}
	second := saveDefaultModelConnection(t, s, "second", "second-model")
	p.composer.target = second
	p.stashWorkspaceHomeTransient()
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), first); err != nil {
		t.Fatal(err)
	}
	p.restoreWorkspaceHomeTransient()
	if hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(second) {
		t.Fatal("navigation replaced an explicit home choice with the default")
	}
}

func TestDefaultModelSelectorSavesShowsUnavailableAndClears(t *testing.T) {
	s := defaultModelFixture(t)
	first := saveDefaultModelConnection(t, s, "Alpha", "alpha-model")
	chosen := saveDefaultModelConnection(t, s, "Beta", "beta-model")
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.model.Draft = "保留的草稿"
	tester := openConnectionTestPage(t, p, 1240, 850)
	if !tester.HasText("默认模型") || !tester.HasText("自动 · alpha-model") {
		t.Fatal("selector does not show the automatic first model", tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "03-settings-default-automatic.png")
	connectionClick(t, tester, "Default model")
	if !tester.HasText(workspaceAutomaticModel) || !tester.HasText("当前：alpha-model · Alpha") {
		t.Fatal("the shared picker lacks the automatic choice", tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "04-settings-default-picker.png")
	connectionClick(t, tester, "Use alva · beta-model")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.defaultModel.saving })
	if p.connections.defaultModel.problem != "" || s.Preferences.Snapshot().DefaultModel != hub.RouteOf(chosen) || !tester.HasText("beta-model · ALVA") {
		t.Fatal("explicit default not saved", p.connections.defaultModel.problem, s.Preferences.Snapshot().DefaultModel)
	}
	saveDefaultModelScreenshot(t, tester, "05-settings-default-explicit.png")
	connectionClick(t, tester, "Back to workspace")
	tester.Frame()
	if hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(chosen) || !tester.HasText("beta-model") {
		t.Fatal("new task does not start on the explicit default")
	}

	// Disable the default's connection: the new task shows it as unavailable
	// and asks for another model instead of falling back to Alpha.
	entry, _ := s.Connections.Connection(strings.TrimPrefix(chosen.AccountSource, "connection:"))
	if _, err := s.Connections.SetEnabled(t.Context(), entry.ID, entry.Revision, false); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Frame()
	const prompt = "默认模型「beta-model · Beta」已停用或删除，请选择其他模型，或在设置中更换默认模型。草稿已保留。"
	if hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(chosen) || hub.RouteKey(p.workspaceComposerTarget()) == hub.RouteKey(first) {
		t.Fatal("an unavailable default silently switched", p.workspaceComposerTarget())
	}
	if problem := p.workspaceComposerSendProblem(); problem != prompt || !tester.HasText(prompt) || !tester.HasText("beta-model（不可用）") {
		t.Fatal("unavailable default prompt missing:", problem, tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "06-new-task-default-unavailable.png")
	p.openConnections()
	settleConnections(t, p, tester)
	if !tester.HasText("beta-model · ALVA · 不可用") {
		t.Fatal("selector does not mark the default unavailable", tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "07-settings-default-unavailable.png")

	// 自动 clears the explicit default back to the first available model.
	connectionClick(t, tester, "Default model")
	connectionClick(t, tester, "Use the first available model")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.defaultModel.saving })
	if !s.Preferences.Snapshot().DefaultModel.IsZero() || !tester.HasText("自动 · alpha-model") {
		t.Fatal("automatic choice did not clear the default", s.Preferences.Snapshot().DefaultModel)
	}
	connectionClick(t, tester, "Back to workspace")
	tester.Frame()
	if hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(first) || p.model.Draft != "保留的草稿" || s.Runtime.HasActive() || p.selected != "" {
		t.Fatal("clearing the default did not return new tasks to the first model, or touched the draft")
	}
}
