//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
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
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.workspace = project
	path := filepath.Join(project, "first-task.txt")
	if err := os.WriteFile(path, []byte("first task attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.captureWorkspaceFilePaths([]string{path})
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 1 })
	file := p.composerFiles[""][0]
	tester.Frame()
	if !tester.HasText("添加模型连接") || tester.HasText("还没有可用的模型") {
		t.Fatal("first run lost its compact connection action", tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "01-new-task-no-connection.png")

	// The real first-run path: guidance → OpenAI preset → key/model → Save.
	connectionClick(t, tester, "Add model connection")
	settleConnections(t, p, tester)
	connectionClick(t, tester, "Add OpenAI connection")
	connectionType(t, tester, "Edit API Key", "dummy-key-never-a-real-credential")
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "gpt-first")
	tester.Key(0, ui.KeyEnter)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if len(s.Connections.Targets()) != 1 {
		t.Fatal("first connection was not saved with an enabled model")
	}
	first := s.Connections.Targets()[0]
	tester.Frame()
	files := p.captureWorkspaceComposerFiles()
	if p.pane != "" || p.workspace != project || p.model.Draft != "你好" || len(files) != 1 || files[0] != file {
		t.Fatal("first connection did not return to the original task with its project, text and attachment", p.pane, p.workspace, p.model.Draft, files)
	}
	if p.composer.target.EngineID != "" || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(first) {
		t.Fatal("the unchosen new task did not adopt the first connection", p.composer.target, p.workspaceComposerTarget())
	}
	if !tester.HasText("gpt-first") || tester.HasText("添加模型连接") {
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

func TestFirstConnectionReturnRequiresAnActiveGuideAndUsableSave(t *testing.T) {
	for _, scenario := range []struct {
		name, pane, mode string
		usable           bool
	}{
		{name: "disabled model", pane: "connections"},
		{name: "cancel then create from settings", pane: "connections", usable: true},
		{name: "save fails", pane: "connections", mode: "form"},
		{name: "recover verified save", usable: true},
		{name: "leave before save completes", pane: "preferences", usable: true},
		{name: "reopen before save completes", pane: "connections", usable: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s, store := connectionsFixture(t)
			s.Demo, s.Targets, s.DefaultTarget = false, nil, hub.UnconfiguredTarget()
			p := NewNativePage(s)
			p.ctx = t.Context()
			p.model.Draft = "原草稿"
			tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
			connectionClick(t, tester, "Add model connection")
			settleConnections(t, p, tester)
			connectionClick(t, tester, "Add OpenAI connection")
			if scenario.name == "cancel then create from settings" {
				connectionClick(t, tester, "Cancel connection draft")
				startOpenAIConnection(t, tester)
			}
			connectionClick(t, tester, "Manage draft models")
			connectionType(t, tester, "Edit 模型 ID", "exact-model")
			tester.Key(0, ui.KeyEnter)
			switch scenario.name {
			case "disabled model":
				connectionClick(t, tester, "Enable model exact-model")
			case "save fails":
				store.failSave.Store(true)
			case "recover verified save":
				store.loseReceipt.Store(true)
			case "leave before save completes", "reopen before save completes":
				store.entered, store.release = make(chan struct{}, 1), make(chan struct{})
			}
			connectionClick(t, tester, "Save connection")
			if store.entered != nil {
				select {
				case <-store.entered:
				case <-time.After(time.Second):
					t.Fatal("save did not reach the store")
				}
				p.setPane("preferences")
				if scenario.name == "reopen before save completes" {
					p.setPane("connections")
				}
				close(store.release)
			}
			settleConnections(t, p, tester)
			if scenario.name == "recover verified save" {
				if p.pane != "connections" || p.connections.mode != "form" {
					t.Fatal("unconfirmed creation left the form")
				}
				connectionClick(t, tester, "Recover connection creation")
				settleConnections(t, p, tester)
			}
			if p.pane != scenario.pane || p.connections.mode != scenario.mode || p.model.Draft != "原草稿" {
				t.Fatalf("unexpected pane %q, mode %q, draft %q", p.pane, p.connections.mode, p.model.Draft)
			}
			if (len(s.Connections.Targets()) > 0) != scenario.usable || s.Runtime.HasActive() {
				t.Fatal("incorrect published route or implicit execution", s.Connections.Targets())
			}
		})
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
	if !tester.HasText("新任务默认模型") || !tester.HasText("自动 · alpha-model · Alpha") {
		t.Fatal("selector does not show the automatic first model", tester.Texts())
	}
	if tester.HasText("新任务或新标签页未指定模型时使用。") {
		t.Fatal("ordinary scope text should remain in the selector description")
	}
	saveDefaultModelScreenshot(t, tester, "03-settings-default-automatic.png")
	for i := 0; i < 16 && !tester.Focused("Default model"); i++ {
		tester.Key(0, ui.KeyTab)
	}
	if !tester.Focused("Default model") {
		t.Fatal("default selector is missing from the keyboard tab order")
	}
	tester.Key(0, ui.KeyEnter)
	if !tester.HasText(workspaceAutomaticModel) || !tester.HasText("当前：alpha-model · Alpha") {
		t.Fatal("the shared picker lacks the automatic choice", tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "04-settings-default-picker.png")
	connectionClick(t, tester, "Use alva · beta-model")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.defaultModel.saving })
	if p.connections.defaultModel.problem != "" || s.Preferences.Snapshot().DefaultModel != hub.RouteOf(chosen) || !tester.HasText("beta-model · Beta") {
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
	const prompt = "默认模型「beta-model · Beta」已停用或删除，请选择其他模型，或在设置中更换默认模型。"
	if hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(chosen) || hub.RouteKey(p.workspaceComposerTarget()) == hub.RouteKey(first) {
		t.Fatal("an unavailable default silently switched", p.workspaceComposerTarget())
	}
	if problem := p.workspaceComposerSendProblem(); problem != prompt || !tester.HasText("beta-model（不可用）") {
		t.Fatal("unavailable default prompt missing:", problem, tester.Texts())
	}
	assertWorkspaceSendHint(t, tester, prompt)
	saveDefaultModelScreenshot(t, tester, "06-new-task-default-unavailable.png")
	p.openConnections()
	settleConnections(t, p, tester)
	if !tester.HasText("beta-model · Beta · 不可用") || !tester.HasText("默认模型已停用或删除") {
		t.Fatal("selector does not mark the default unavailable", tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "07-settings-default-unavailable.png")

	// 自动 clears the explicit default back to the first available model.
	connectionClick(t, tester, "Default model")
	connectionClick(t, tester, "Use the first available model")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.defaultModel.saving })
	if !s.Preferences.Snapshot().DefaultModel.IsZero() || !tester.HasText("自动 · alpha-model · Alpha") {
		t.Fatal("automatic choice did not clear the default", s.Preferences.Snapshot().DefaultModel)
	}
	connectionClick(t, tester, "Back to workspace")
	tester.Frame()
	if hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(first) || p.model.Draft != "保留的草稿" || s.Runtime.HasActive() || p.selected != "" {
		t.Fatal("clearing the default did not return new tasks to the first model, or touched the draft")
	}
}

func TestDefaultModelShowsExactNameAndConnection(t *testing.T) {
	s := defaultModelFixture(t)
	model := hub.ConnectionModel{ID: "same-model", Name: "GPT · Shared", Enabled: true}
	add := func(name string) hub.ModelConnection {
		t.Helper()
		entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: name, Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{model}})
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	first := add("工作 · API")
	chosen := add("工作 · API")
	connections := s.Connections.Snapshot()
	names := workspaceModelConnectionNames(connections)
	firstName, chosenName := names[first.ID], names[chosen.ID]
	if firstName == chosenName || firstName == first.Name || chosenName == chosen.Name {
		t.Fatal("identical connection names were not disambiguated", names)
	}
	slices.Reverse(connections)
	if reversed := workspaceModelConnectionNames(connections); reversed[first.ID] != firstName || reversed[chosen.ID] != chosenName {
		t.Fatal("connection labels changed with snapshot ordering", names, reversed)
	}
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), chosen.Target(model)); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	if !tester.HasText("GPT · Shared · " + chosenName) {
		t.Fatal("the default lost its full model or connection name", tester.Texts())
	}
	connectionClick(t, tester, "Connection "+firstName)
	if slices.Contains(tester.Texts(), "新任务默认") {
		t.Fatal("same named model on the wrong connection was marked as default")
	}
	connectionClick(t, tester, "Connection "+chosenName)
	if !slices.Contains(tester.Texts(), "新任务默认") {
		t.Fatal("the chosen connection's model was not marked as default")
	}
	connectionClick(t, tester, "Model settings same-model")
	if !tester.HasText("same-model · " + chosenName) {
		t.Fatal("model settings lost the selected connection identity")
	}
	connectionClick(t, tester, "Cancel model dialog")
	connectionClick(t, tester, "Edit connection")
	if !tester.HasText(chosenName) || !tester.HasText("OpenAI Chat Completions") || p.connections.draft.Name != chosen.Name {
		t.Fatal("connection editor lost the selected identity or changed the stored name")
	}
}

func TestDefaultModelSharesHeadingAndKeepsMenuInsideWindow(t *testing.T) {
	s := defaultModelFixture(t)
	model := hub.ConnectionModel{ID: "same-model", Name: strings.Repeat("模型长名称", 8), Enabled: true}
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "Production", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/chat", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{model}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), entry.Target(model)); err != nil {
		t.Fatal(err)
	}
	for _, size := range []struct{ width, height int }{{1440, 960}, {960, 680}, {960, 352}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			p := NewNativePage(s)
			tester := openConnectionTestPage(t, p, size.width, size.height)
			title, titleOK := tester.AccessByRole(ui.RoleHeading, "模型与连接")
			trigger, triggerOK := tester.AccessByRole(ui.RoleButton, "Default model")
			caption, captionOK := tester.Find("新任务默认模型")
			header, headerOK := tester.Find("Connection manager header")
			wantDescription := model.Name + " · Production。新任务或新标签页未指定模型时使用。"
			if !titleOK || !triggerOK || !captionOK || !headerOK || title.Bounds.W < 90 || title.Bounds.X != header.X ||
				title.Bounds.X+title.Bounds.W > caption.X || caption.X+caption.W > trigger.Bounds.X || trigger.Bounds.W > 460 ||
				trigger.Bounds.X+trigger.Bounds.W > header.X+header.W || math.Abs(float64(title.Bounds.Y+title.Bounds.H/2-trigger.Bounds.Y-trigger.Bounds.H/2)) > .5 ||
				trigger.Description != wantDescription {
				t.Fatalf("default control displaced the heading or lost its full name: title=%+v caption=%+v trigger=%+v header=%+v", title, caption, trigger, header)
			}
			if size.height == 680 {
				tester.Move(trigger.Bounds.X+trigger.Bounds.W/2, trigger.Bounds.Y+trigger.Bounds.H/2)
				tester.Advance(700 * time.Millisecond)
				if !tester.HasText(wantDescription) {
					t.Fatal("truncated selection did not expose its full description on hover")
				}
				saveDefaultModelScreenshot(t, tester, "long-name-hover-960.png")
				tester.Move(1, 1)
			}
			connectionClick(t, tester, "Default model")
			menu, ok := tester.Find("Default model menu")
			if !ok || menu.W <= 0 || menu.H <= 0 || menu.X < 0 || menu.Y < trigger.Bounds.Y+trigger.Bounds.H || menu.X+menu.W > float32(size.width) || menu.Y+menu.H > float32(size.height) {
				t.Fatalf("default menu escaped %dx%d: %+v", size.width, size.height, menu)
			}
			saveDefaultModelScreenshot(t, tester, fmt.Sprintf("long-name-menu-%dx%d.png", size.width, size.height))
		})
	}
}

func TestDefaultModelKeepsStartupOverrideAndUnavailableVisible(t *testing.T) {
	s := defaultModelFixture(t)
	s.DefaultTarget = saveDefaultModelConnection(t, s, "Startup", "startup-model")
	chosen := saveDefaultModelConnection(t, s, "Saved default", "saved-model")
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), chosen); err != nil {
		t.Fatal(err)
	}
	id, _ := hub.ConnectionAccount(chosen)
	entry, _ := s.Connections.Connection(id)
	if _, err := s.Connections.SetEnabled(t.Context(), id, entry.Revision, false); err != nil {
		t.Fatal(err)
	}
	tester := openConnectionTestPage(t, NewNativePage(s), 960, 680)
	if !tester.HasText("默认模型已停用或删除") || !tester.HasText("启动参数覆盖") {
		t.Fatal("one exceptional state hid the other below the heading", tester.Texts())
	}
	saveDefaultModelScreenshot(t, tester, "startup-override-and-unavailable-960.png")
}

func TestDefaultModelExecutorSearchAndReset(t *testing.T) {
	s := defaultModelFixture(t)
	target := saveDefaultModelConnection(t, s, "团队网关", "shared-model")
	pi := target
	pi.EngineID = "pi"
	s.Targets = append(s.Targets, pi)
	p := NewNativePage(s)
	p.ctx = t.Context()
	v := openConnectionTestPage(t, p, 960, 680)
	connectionClick(t, v, "Default model")
	connectionType(t, v, "Search models", "shared-model pi")
	picker := &p.connections.defaultModel.picker
	if len(picker.visible) != 1 || picker.rows[picker.visible[0]].routes[0].EngineID != "pi" {
		t.Fatal("search leaked sibling executor", v.Texts())
	}
	connectionClick(t, v, "Use pi · shared-model")
	waitWorkspace(t, p, v, func() bool { return !p.connections.defaultModel.saving })
	if s.Preferences.Snapshot().DefaultModel != hub.RouteOf(pi) || !v.HasText("shared-model · 团队网关 · Pi") {
		t.Fatal("wrong executor", p.connections.defaultModel.problem)
	}
	connectionClick(t, v, "Default model")
	saveDefaultModelScreenshot(t, v, "default-executors.png")
	connectionType(t, v, "Search models", "nonexistent")
	connectionClick(t, v, "Reset default model")
	waitWorkspace(t, p, v, func() bool { return !p.connections.defaultModel.saving })
	if !s.Preferences.Snapshot().DefaultModel.IsZero() || s.Connections.ModelPreference(target).PreferredEngine != "" {
		t.Fatal("reset changed per-model preference or retained default")
	}
}
