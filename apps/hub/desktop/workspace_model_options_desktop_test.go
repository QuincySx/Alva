//go:build desktop

package hubdesktop

import (
	"math"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/modelmenu"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceModelOptionsHoverDiscoveredCodexIsReadOnly(t *testing.T) {
	s := codexEffortFixture(t, "gpt-6.2-sol")
	p := NewNativePage(s)
	p.model.Draft = "保留草稿"
	v := ui.NewTester(workspaceStaticView(p), 1240, 850)
	before := p.workspaceComposerTarget()
	revision := s.LocalEngines.Snapshot().Revision
	connectionClick(t, v, "Agent and model")
	connectionClick(t, v, "Filter models: Codex 订阅")
	connectionClick(t, v, "Search models")
	hover := func(id string) {
		t.Helper()
		row, ok := v.Find("Use codex · " + id)
		if !ok {
			t.Fatal("missing model", id, v.Texts())
		}
		v.Move(row.X+row.W/3, row.Y+row.H/2)
		v.Advance(modelmenu.OpenDelay + modelmenu.TriangleGrace)
		v.Frame()
		source, sourceOK := v.Access("Model options source")
		executor, executorOK := v.Access("Model executor name")
		if !sourceOK || source.Description != "Codex 订阅" || !executorOK || executor.Description != "Codex" || !v.Focused("Search models") {
			t.Fatalf("hover changed search focus or omitted route details: focused=%t source=%t/%q executor=%t/%q", v.Focused("Search models"), sourceOK, source.Description, executorOK, executor.Description)
		}
		checkCodexEffort(t, v, "默认")
	}
	hover("gpt-6.2-sol")
	if id, ok := v.Access("Model options ID"); !ok || id.Description != "gpt-6.2-sol" {
		t.Fatal("hover omitted exact model ID", v.Texts())
	}
	for _, label := range []string{"Edit model defaults: gpt-6.2-sol", "Favorite model in options: gpt-6.2-sol"} {
		if _, ok := v.Find(label); ok {
			t.Fatal("uncommitted route offered a write", label)
		}
	}
	saveDefaultModelScreenshot(t, v, "codex-hover.png")
	v.SetDark(true)
	saveDefaultModelScreenshot(t, v, "codex-hover-dark.png")
	hover("engine-default")
	_, hasID := v.Find("Model options ID")
	if _, ok := v.Find("Edit model defaults: engine-default"); !ok || hasID {
		t.Fatal("default model did not regain its options or showed an internal ID", v.Texts())
	}
	if s.LocalEngines.Snapshot().Revision != revision || codexTargets(s) != 1 ||
		hub.RouteKey(before) != hub.RouteKey(p.workspaceComposerTarget()) || p.model.Draft != "保留草稿" || s.Runtime.HasActive() {
		t.Fatal("hover changed configuration, draft, route, or execution")
	}
}

func workspaceOptionsFixture(t *testing.T, width, height int) (*NativePage, *ui.Tester, hub.Target) {
	return workspaceOptionsFixtureWithDescriptor(t, width, height, true)
}

func workspaceOptionsFixtureWithDescriptor(t *testing.T, width, height int, register bool) (*NativePage, *ui.Tester, hub.Target) {
	t.Helper()
	service, _ := connectionsFixture(t)
	if register {
		if err := service.Runtime.RegisterDescriptor("alva", engine.Descriptor{Runtime: &settingsRunningEngine{}, Config: engine.ConfigSurface{ProviderProtocol: "native", SupportsGeneration: true, SupportsSystemPrompt: true, SupportsMaxTurns: true}}); err != nil {
			t.Fatal(err)
		}
	}
	connection, err := service.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "Declared connection", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/chat", Auth: "none", Enabled: true,
		Models: []hub.ConnectionModel{{ID: "declared-model", Name: "Declared model", Enabled: true, ImageCapable: true}}})
	if err != nil {
		t.Fatal(err)
	}
	route := connection.Target(connection.Models[0])
	other := route
	other.EngineID = "pi"
	service.Targets = append(service.Targets, other)
	p := NewNativePage(service)
	p.composer.target, p.model.Draft = route, "preserve the draft"
	tester := ui.NewTester(workspaceStaticView(p), width, height)
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Model options: "+route.ModelID)
	return p, tester, route
}

func TestWorkspaceModelOptionsMatchCanonicalFieldsAndOutsidePlacement(t *testing.T) {
	_, tester, target := workspaceOptionsFixture(t, 1440, 960)
	rect := func(label string) ui.Rect {
		t.Helper()
		box, ok := tester.Find(label)
		if !ok {
			t.Fatal("missing option component", label)
		}
		return box
	}
	close := func(a, b float32) bool { return math.Abs(float64(a-b)) <= .5 }
	panel, picker := rect("Model options"), rect("Composer menu")
	if !close(panel.W, 264) || !close(picker.X-panel.X-panel.W, 12) || panel.X < 4 || panel.Y < 4 || panel.Y+panel.H > 956 {
		t.Fatal("options are not 264px wide outside the picker with a 12px gap", panel, picker)
	}
	if panel.H < 240 || panel.H > 380 {
		t.Fatal("compact option content height out of bounds", panel)
	}
	for _, label := range []string{
		"Model options header", "Model options source", "Model Agent field",
		"Model options effort title", "Model effort segments", "Model capabilities",
		"Edit model defaults: " + target.ModelID,
	} {
		box := rect(label)
		if !close(box.X-panel.X, 16) {
			t.Fatal("option field left inset changed", label, box, panel)
		}
	}
	star := rect("Favorite model in options: " + target.ModelID)
	if !close(star.W, 28) || !close(star.H, 28) || !close(panel.X+panel.W-star.X-star.W, 16) {
		t.Fatal("header star is not aligned in the header slot", star)
	}
	if tester.HasText("128000") || tester.HasText("未声明") || !tester.HasText("视觉输入") {
		t.Fatal("capability badges should show only declared capabilities", tester.Texts())
	}
	if settings, ok := tester.Access("Edit model defaults: " + target.ModelID); !ok || settings.Description != "模型默认 · 保存后下一轮生效。" || tester.HasText("保存后下一轮生效") {
		t.Fatal("model options scope should be available on demand", settings, tester.Texts())
	}
}

func TestWorkspaceModelOptionsAgentPillsSwitchExecutorAndPersist(t *testing.T) {
	p, tester, target := workspaceOptionsFixture(t, 1440, 960)
	id, idOK := tester.Access("Model options ID")
	if current, ok := tester.Access("Use executor: Alva"); !ok || !current.Checked || !idOK || id.Description != target.ModelID {
		t.Fatal("model details lack the current executor or exact ID", tester.Texts())
	}
	connectionClick(t, tester, "Use executor: Pi")
	waitWorkspace(t, p, tester, func() bool { return !p.composer.modelPicker.saving })
	if current, ok := tester.Access("Use executor: Pi"); !ok || !current.Checked {
		t.Fatal("new executor isn't marked as selected", tester.Texts())
	}
	var chosen string
	for _, row := range p.composer.modelPicker.rows {
		if row.model == target.ModelID {
			chosen = row.routes[row.chosen].EngineID
		}
	}
	if chosen != "pi" {
		t.Fatalf("clicking executor pill did not switch row executor, got %q", chosen)
	}
	if p.workspaceComposerTarget().EngineID != "pi" {
		t.Fatalf("switching executor on the active model should update composer target immediately, got %+v", p.workspaceComposerTarget())
	}
	if pref := p.Service.Connections.ModelPreference(target); pref.PreferredEngine != "pi" {
		t.Fatalf("clicking executor pill did not persist preferred engine, got %+v", pref)
	}
	tester.Key(0, ui.KeyEscape)
	if p.composer.modelPicker.config != "" || !p.composer.targetOpen {
		t.Fatalf("Escape did not close inline options while keeping model picker open: config=%q targetOpen=%v", p.composer.modelPicker.config, p.composer.targetOpen)
	}
}

func TestWorkspaceModelOptionsEffortAndStarPersistImmediately(t *testing.T) {
	p, tester, target := workspaceOptionsFixture(t, 1440, 960)
	connectionClick(t, tester, "Model effort: 高")
	waitWorkspace(t, p, tester, func() bool { return !p.composer.modelPicker.saving })
	if pref := p.Service.Connections.ModelPreference(target); pref.Options.Generation.ReasoningEffort != "high" {
		t.Fatalf("inline effort click did not immediately persist defaults, got %+v", pref)
	}
	connectionClick(t, tester, "Favorite model in options: "+target.ModelID)
	waitWorkspace(t, p, tester, func() bool { return !p.composer.modelPicker.saving })
	if pref := p.Service.Connections.ModelPreference(target); !pref.Favorite || pref.Options.Generation.ReasoningEffort != "high" || !p.composer.targetOpen {
		t.Fatalf("header star lost effort or closed picker: %+v", pref)
	}
	sessions, err := p.Service.Store.ListSessions(t.Context(), 8)
	if err != nil || len(sessions) != 0 || p.model.Draft != "preserve the draft" || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(target) || p.Service.Runtime.HasActive() {
		t.Fatal("row option actions sent or created a session", err)
	}
}

func TestWorkspaceModelOptionsPlacementFlipsAndUsesOutsideSpace(t *testing.T) {
	for _, test := range []struct {
		name     string
		viewport float32
		picker   ui.Rect
		width    float32
		left     bool
	}{
		{"left", 1440, ui.Rect{X: 600, W: 640}, 264, true},
		{"flip-right", 1440, ui.Rect{X: 40, W: 640}, 264, false},
		{"narrow-left", 960, ui.Rect{X: 240, W: 640}, 224, true},
		{"narrow-right", 960, ui.Rect{X: 40, W: 640}, 264, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			width, left := workspaceModelOptionsWidth(test.viewport, test.picker)
			if width != test.width || left != test.left {
				t.Fatal("outside placement changed", width, left)
			}
		})
	}
	p, tester, target := workspaceOptionsFixture(t, 960, 400)
	const name = "Qwen 3.6 Coder · Long Context 128K · Preview 2026-11"
	const source = "共享网关 · 开发组的模型与长上下文评估账号"
	for i := range p.composer.modelPicker.rows {
		if row := &p.composer.modelPicker.rows[i]; row.model == target.ModelID {
			row.name, row.source = name, source
		}
	}
	tester.Frame()
	panel, ok := tester.Find("Model options")
	picker, found := tester.Find("Composer menu")
	if !ok || !found || panel.X < 4 || panel.Y < 4 || panel.X+panel.W > 956 || panel.Y+panel.H > 396 || panel.X+panel.W > picker.X-11.5 && panel.X < picker.X+picker.W+11.5 {
		t.Fatal("short viewport options overlap the picker or escape the viewport", panel, picker)
	}
	if title, ok := tester.Access("Model options name"); !ok || title.Description != name || title.Bounds.H < 28 {
		t.Fatal("long name should wrap inside the details panel", title)
	}
	if origin, ok := tester.Access("Model options source"); !ok || origin.Description != source || origin.Bounds.H < 24 {
		t.Fatal("long source should wrap inside the details panel", origin)
	}
	saveDefaultModelScreenshot(t, tester, "model-hover-narrow.png")
}

func TestWorkspaceModelOptionsUseSelectedAgentGenerationDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name, agent string
		supported   bool
	}{
		{"extension-enabled", "extension-agent", true},
		{"extension-disabled", "extension-agent", false},
		{"builtin-explicitly-disabled", "alva", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, tester, target := workspaceOptionsFixtureWithDescriptor(t, 1440, 960, false)
			if err := p.Service.Runtime.RegisterDescriptor(tc.agent, engine.Descriptor{
				Runtime: &settingsRunningEngine{}, Config: engine.ConfigSurface{ProviderProtocol: "native", SupportsGeneration: tc.supported},
			}); err != nil {
				t.Fatal(err)
			}
			for i := range p.composer.modelPicker.rows {
				row := &p.composer.modelPicker.rows[i]
				if row.model == target.ModelID {
					route := target
					route.EngineID = tc.agent
					row.routes = append(row.routes, route)
					row.chosen = len(row.routes) - 1
				}
			}
			tester.Frame()
			connectionClick(t, tester, "Model effort: 高")
			waitWorkspace(t, p, tester, func() bool { return !p.composer.modelPicker.saving })
			savedEffort := p.Service.Connections.ModelPreference(target).Options.Generation.ReasoningEffort
			if (savedEffort == "high") != tc.supported {
				t.Fatalf("effort control ignored selected Agent declaration: supported=%v saved=%q", tc.supported, savedEffort)
			}
			connectionClick(t, tester, "Edit model defaults: "+target.ModelID)
			connectionClick(t, tester, "Model default temperature")
			if tester.Focused("Model default temperature") != tc.supported {
				t.Fatal("options and defaults disagree about selected Agent capability")
			}
			if p.Service.Runtime.HasActive() {
				t.Fatal("checking capabilities executed a model")
			}
		})
	}
}

func TestWorkspaceModelOptionsScopeAndQuickEffort(t *testing.T) {
	p, v, target := workspaceOptionsFixture(t, 1240, 850)
	connectionClick(t, v, "Model effort: 高")
	waitWorkspace(t, p, v, func() bool { return !p.composer.modelPicker.saving })
	if _, ok := v.Find("Model options effort title"); !ok || !v.HasText("模型默认") {
		t.Fatal(v.Texts())
	}
	saveDefaultModelScreenshot(t, v, "effort.png")
	v.SetDark(true)
	saveDefaultModelScreenshot(t, v, "effort-dark.png")
	p.selected = "unloaded"
	p.saveWorkspaceInlineEffort(target, "low")
	if p.composer.modelPicker.saving || p.Service.Connections.ModelPreference(target).Options.Generation.ReasoningEffort != "high" {
		t.Fatal("unready session wrote model defaults")
	}
}
