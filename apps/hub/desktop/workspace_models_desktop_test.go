//go:build desktop

package hubdesktop

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceModelRowWholeSurfaceAndIndependentActions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(map[bool]string{false: "light", true: "dark"}[dark], func(t *testing.T) {
			service, _ := connectionsFixture(t)
			other := service.DefaultTarget
			other.ModelID = "second-model"
			service.Targets = append(service.Targets, other)
			p := NewNativePage(service)
			p.model.Draft = "preserve the prompt"
			var hover, selected ui.Color
			tester := ui.NewTester(func(c *ui.Context) {
				c.DisableAnimations()
				p.Build(c)
				hover, selected = modelPickerPalette(c).hover, modelPickerPalette(c).selected
			}, 1240, 850)
			tester.SetDark(dark)
			connectionClick(t, tester, "Agent and model")
			rect := func(label string) ui.Rect {
				t.Helper()
				r, ok := tester.Find(label)
				if !ok {
					t.Fatal("missing model row control", label)
				}
				return r
			}
			if menu := rect("Composer menu"); menu.W > 448 || menu.H > 320 {
				t.Fatal("short list left excess space", menu)
			}
			row := rect("Use alva · " + other.ModelID)
			star := rect("Favorite model: " + other.ModelID)
			options := rect("Model options: " + other.ModelID)
			close := func(a, b float32) bool { return math.Abs(float64(a-b)) <= .5 }
			if !close(row.H, 31) || star.W != 28 || star.H != 28 || options.W != 28 || options.H != 28 ||
				!close(star.Y+14, row.Y+row.H/2) || !close(options.Y+14, row.Y+row.H/2) ||
				!close(options.X-star.X-star.W, 2) || !close(row.X+row.W-options.X-options.W, 10) {
				t.Fatal("row actions do not follow centered 28px slots, gap2 and right inset10", row, star, options)
			}
			assertSurface := func(box ui.Rect, want ui.Color) {
				t.Helper()
				for _, x := range []float32{box.X + 3, box.X + box.W - 3} {
					pixel := tester.Image().RGBAAt(int(x), int(box.Y+box.H/2))
					if pixel.R != want.R || pixel.G != want.G || pixel.B != want.B || pixel.A == 0 {
						t.Fatalf("model row background stops before its actions: pixel=%v want=%v at%v", pixel, want, x)
					}
				}
			}
			// Hovering either child keeps a single surface all the way to the
			// row's right edge, rather than highlighting just a title button.
			for _, point := range []ui.Rect{row, star, options} {
				tester.Move(point.X+point.W/2, point.Y+point.H/2)
				assertSurface(row, hover)
			}
			connectionClick(t, tester, "Favorite model: "+other.ModelID)
			waitWorkspace(t, p, tester, func() bool { return !p.composer.modelPicker.saving })
			if !service.Connections.ModelPreference(other).Favorite || !p.composer.targetOpen ||
				hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(service.DefaultTarget) {
				t.Fatal("favorite action selected the row, closed the picker or failed to save")
			}
			connectionClick(t, tester, "Model options: "+other.ModelID)
			if p.composer.modelPicker.config == "" || !p.composer.targetOpen ||
				hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(service.DefaultTarget) {
				t.Fatal("options action also selected the row")
			}
			tester.Key(0, ui.KeyEscape)
			// The right padding is also part of the row's selection target.
			tester.ClickAt(row.X+row.W-3, row.Y+row.H/2)
			if p.composer.targetOpen || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(other) {
				t.Fatal("whole-row pointer selection did not choose the exact model")
			}
			connectionClick(t, tester, "Agent and model")
			row = rect("Use alva · " + other.ModelID)
			tester.Move(0, 0)
			assertSurface(row, selected)
			tester.Key(0, ui.KeyEscape)
			if !tester.Focused("Agent and model") || p.model.Draft != "preserve the prompt" || service.Runtime.HasActive() {
				t.Fatal("browsing changed the draft, started execution or lost trigger focus")
			}
			sessions, err := service.Store.ListSessions(t.Context(), 8)
			if err != nil || len(sessions) != 0 {
				t.Fatal("model actions created a session", err)
			}
		})
	}
}

func TestWorkspaceModelRowKeepsFavoriteSlotWithoutPreferenceStore(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	tester := composerTester(p, 900)
	connectionClick(t, tester, "Agent and model")
	label := "Favorite model: " + service.DefaultTarget.ModelID
	star, exists := tester.Find(label)
	if !exists || math.Abs(float64(star.W-28)) > 0.01 || math.Abs(float64(star.H-28)) > 0.01 {
		t.Fatal("missing service removed the canonical favorite slot", star)
	}
	connectionClick(t, tester, label)
	// The owning row may take focus; Tester.Focused also matches a label's
	// focused ancestor. The disabled child must neither save nor select.
	if p.composer.modelPicker.saving || !p.composer.targetOpen || service.Runtime.HasActive() ||
		hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(service.DefaultTarget) {
		t.Fatal("unavailable preference store accepted a favorite action or selected the model")
	}
}

func TestWorkspaceModelRowsGroupOnlyExactConnectionAndModel(t *testing.T) {
	base := hub.Target{EngineID: "alva", ModelID: "shared", ProviderID: "p", AccountSource: "a", BillingRoute: "first"}
	otherAgent, otherAccount := base, base
	otherAgent.EngineID = "pi"
	otherAccount.AccountSource = "b"
	rows, sources := workspaceModelRows([]hub.Target{base, otherAgent, base, otherAccount}, nil, otherAgent, base)
	if len(rows) != 2 || len(sources) != 3 || len(rows[0].routes) != 2 || rows[0].routes[rows[0].chosen].EngineID != "pi" {
		t.Fatalf("wrong model identity, duplicate handling or compatible Agent: rows=%+v sources=%+v", rows, sources)
	}
	entry := hub.ModelConnection{ID: "stable", Revision: 8, Name: "Work account", Models: []hub.ConnectionModel{{ID: "shared", Name: "Friendly name", ImageCapable: true}}}
	route := entry.Target(entry.Models[0])
	rows, _ = workspaceModelRows([]hub.Target{route}, []hub.ModelConnection{entry}, base, base)
	if rows[0].name != "Friendly name" || rows[0].source != "Work account" || rows[0].capabilities != "视觉" {
		t.Fatalf("committed metadata was ignored: %+v", rows[0])
	}
	newRevision := route
	newRevision.AccountSource = "connection:stable@9"
	if workspaceModelIdentity(route) != workspaceModelIdentity(newRevision) || hub.RouteKey(route) != hub.RouteKey(newRevision) {
		t.Fatal("presentation or routing identity depends on the connection revision")
	}
	duplicateName := entry.Clone()
	duplicateName.ID = "separate-connection"
	otherRoute := duplicateName.Target(duplicateName.Models[0])
	rows, sources = workspaceModelRows([]hub.Target{route, otherRoute}, []hub.ModelConnection{entry, duplicateName}, route, route)
	if len(rows) != 2 || len(sources) != 3 || !rows[0].sameModel || !rows[1].sameModel || rows[0].source == rows[1].source || sources[1].name == sources[2].name {
		t.Fatal("matching connection and model names concealed distinct identities", rows, sources)
	}
}

func TestWorkspaceModelPickerShowsExactConnectionAndLocalAgent(t *testing.T) {
	s := defaultModelFixture(t)
	const sharedID = "claude-sonnet-4-6"
	const sharedName = "Claude Sonnet 4.6"
	const longName = "Qwen 3.6 Coder · Long Context 128K · Preview 2026-11"
	const directName, gatewayName = "团队直连", "共享网关"
	shared := hub.ConnectionModel{ID: sharedID, Name: sharedName, Enabled: true, ImageCapable: true}
	direct, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: directName, Protocol: "anthropic", Endpoint: "http://127.0.0.1:1/v1/messages", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{
		shared, {ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Enabled: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	gatewayUpdate := hub.ConnectionUpdate{Name: gatewayName, Protocol: "openai_chat", Endpoint: "http://127.0.0.1:2/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{
		shared, {ID: "qwen-coder-long-context-preview", Name: longName, Enabled: true},
	}}
	gateway, err := s.Connections.Save(t.Context(), gatewayUpdate)
	if err != nil {
		t.Fatal(err)
	}
	first, second := direct.Target(shared), gateway.Target(shared)
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), first); err != nil {
		t.Fatal(err)
	}
	local := &uiLocalEngines{}
	local.install(t, s)
	if _, err := s.LocalEngines.ProbeExecutable(t.Context(), "codex", "/usr/local/bin/codex"); err != nil {
		t.Fatal(err)
	}
	if err := s.LocalEngines.Enable(t.Context(), s.LocalEngines.Snapshot().Revision, "codex"); err != nil {
		t.Fatal(err)
	}
	localRoutes := s.LocalEngines.Targets()
	if len(localRoutes) != 1 {
		t.Fatalf("expected one enabled local Agent, got %v", localRoutes)
	}
	p := NewNativePage(s)
	p.model.Draft = "梳理本周改动，列出值得优先验证的回归风险。"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if !tester.HasText(sharedName) || !tester.HasText(directName) || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(first) {
		t.Fatal("closed composer does not show the committed default and its source", tester.Texts())
	}
	saveChatScreenshot(t, tester, "01-已选默认模型.png")
	connectionClick(t, tester, "Agent and model")
	for _, label := range []string{"Use alva · " + sharedID + " · " + directName, "Use alva · " + sharedID + " · " + gatewayName,
		"Use codex · engine-default", "Filter models: " + directName, "Filter models: " + gatewayName, "Filter models: Codex 订阅"} {
		if _, ok := tester.Find(label); !ok {
			t.Fatalf("picker does not distinguish %q: %v", label, tester.Texts())
		}
	}
	saveChatScreenshot(t, tester, "02-模型与本机智能体菜单.png")
	connectionType(t, tester, "Search models", "api")
	if len(p.composer.modelPicker.visible) != 4 {
		t.Fatal("API source search did not isolate connections")
	}
	connectionClick(t, tester, "Clear model search")
	tester.Frame()
	if len(p.composer.modelPicker.visible) != 5 || !tester.Focused("Search models") {
		t.Fatal("clear should restore results and focus")
	}

	tester.SetDark(true)
	saveChatScreenshot(t, tester, "07-深色模型菜单.png")
	tester.SetDark(false)
	connectionClick(t, tester, "Filter models: "+gatewayName)
	connectionType(t, tester, "Search models", "sonnet")
	if len(p.composer.modelPicker.visible) != 1 || !tester.HasText(sharedName) {
		t.Fatal("source and model search did not narrow to the exact connection", tester.Texts())
	}
	tester.Key(0, ui.KeyEnter)
	if p.composer.targetOpen || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(second) || !tester.HasText(gatewayName) || tester.HasText(directName) {
		t.Fatal("selecting the same model on a second connection did not update the composer", tester.Texts())
	}
	saveChatScreenshot(t, tester, "03-同名模型换连接.png")
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: Codex 订阅")
	if len(p.composer.modelPicker.visible) != 1 || !tester.HasText("Codex 订阅") {
		t.Fatal("local Agent filter does not show its own route type", tester.Texts())
	}
	connectionClick(t, tester, "Use codex · engine-default")
	if p.composer.targetOpen || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(localRoutes[0]) || !tester.HasText("Codex") {
		t.Fatal("local Agent selection showed a model connection or picked the wrong route", tester.Texts())
	}
	saveChatScreenshot(t, tester, "04-已选本机智能体.png")
	connectionClick(t, tester, "Agent and model")
	connectionType(t, tester, "Search models", "qwen")
	tester.Key(0, ui.KeyEnter)
	narrow := ui.NewTester(workspaceStaticView(p), 840, 680)
	if model, ok := narrow.Find(longName); !ok || model.W > 237 || narrow.HasText(gatewayName) {
		t.Fatal("unique long model should omit redundant source and keep bounded width in composer", model, narrow.Texts())
	}
	saveChatScreenshot(t, narrow, "05-窄窗长模型与来源.png")
	connectionClick(t, narrow, "Agent and model")
	saveChatScreenshot(t, narrow, "06-窄窗模型菜单.png")
	if row, ok := narrow.Find("Use alva · qwen-coder-long-context-preview"); ok {
		narrow.Move(row.X+100, row.Y+row.H/2)
		narrow.Advance(time.Second)
		name, hasName := narrow.Access("Model options name")
		source, hasSource := narrow.Access("Model options source")
		if !hasName || !hasSource || name.Description != longName || source.Description != gatewayName {
			t.Fatal("hover doesn't show the unabridged model name and connection", narrow.Texts())
		}
	} else {
		t.Fatal("long selected model is outside the visible narrow picker")
	}
	narrow.Move(0, 0)
	tester = narrow
	tester.Key(0, ui.KeyEscape)
	gatewayUpdate.ID, gatewayUpdate.ExpectedRevision, gatewayUpdate.Name = gateway.ID, gateway.Revision, "新的共享网关"
	updated, err := s.Connections.Save(t.Context(), gatewayUpdate)
	if err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if _, _, fullSource := p.workspaceComposerTargetCopy(p.workspaceComposerTarget()); fullSource != gatewayUpdate.Name || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(gateway.Target(gateway.Models[1])) {
		t.Fatal("closed composer did not pick up a saved connection rename on the same route", fullSource)
	}
	if err := s.Connections.Delete(t.Context(), updated.ID, updated.Revision); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("已删除的连接") || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(gateway.Target(gateway.Models[1])) {
		t.Fatal("removing the source hid or replaced the selected route", tester.Texts())
	}
	sessions, err := s.Store.ListSessions(t.Context(), 8)
	if err != nil || len(sessions) != 0 || s.Runtime.HasActive() || p.model.Draft != "梳理本周改动，列出值得优先验证的回归风险。" {
		t.Fatal("selection created a session, ran an Agent, or lost the text", err)
	}
}

func TestWorkspaceModelPickerSearchProviderAndAgentDraft(t *testing.T) {
	service, requests := fixture(t)
	base := service.DefaultTarget
	alt := base
	alt.EngineID = "pi"
	other := base
	other.AccountSource, other.ModelID = "different-account", "second-model"
	service.Targets = []hub.Target{base, alt, other}
	p := NewNativePage(service)
	p.model.Draft = "保留这条草稿"
	tester := composerTester(p, 900)
	connectionClick(t, tester, "Agent and model")
	if len(p.composer.modelPicker.rows) != 2 || len(p.composer.modelPicker.visible) != 2 {
		t.Fatal("Agent compatibility duplicated a model row")
	}
	connectionClick(t, tester, "Model options: "+base.ModelID)
	connectionClick(t, tester, "Use executor: Pi")
	if !p.composer.targetOpen || p.composer.modelPicker.rows[0].chosen != 1 || p.workspaceComposerTarget().EngineID != "pi" {
		t.Fatalf("clicking executor pill did not switch active model executor while keeping picker open: targetOpen=%v chosen=%d engine=%q routes=%+v",
			p.composer.targetOpen, p.composer.modelPicker.rows[0].chosen, p.workspaceComposerTarget().EngineID, p.composer.modelPicker.rows[0].routes)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Key(0, ui.KeyEscape)
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Filter models: local · different-account")
	if len(p.composer.modelPicker.visible) != 1 || p.composer.modelPicker.rows[p.composer.modelPicker.visible[0]].model != other.ModelID {
		t.Fatal("Provider filter leaked another account")
	}
	connectionClick(t, tester, "Filter models: 全部")
	connectionType(t, tester, "Search models", "SECOND different-ACCOUNT")
	if len(p.composer.modelPicker.visible) != 1 {
		t.Fatal("case-insensitive model/source search did not match")
	}
	tester.Key(0, ui.KeyEnter)
	if p.composer.targetOpen || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(other) || p.model.Draft != "保留这条草稿" {
		t.Fatal("single Enter did not choose the exact searched connection")
	}
	sessions, err := service.Store.ListSessions(t.Context(), 8)
	if err != nil || len(sessions) != 0 || len(requests) != 0 || service.Runtime.HasActive() {
		t.Fatal("model browsing/selection created a session or sent a request", err)
	}
}

func TestWorkspaceModelPickerRejectsChangedExactRoute(t *testing.T) {
	service, _ := connectionsFixture(t)
	entry, err := service.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "selected account", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Auth: "none", Enabled: true, Models: []hub.ConnectionModel{{ID: "model", Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.model.Draft = "保留"
	tester := composerTester(p, 900)
	connectionClick(t, tester, "Agent and model")
	index := -1
	for i, row := range p.composer.modelPicker.rows {
		if row.model == "model" {
			index = i
		}
	}
	if index < 0 {
		t.Fatal("enabled committed route missing")
	}
	if _, err = service.Connections.SetEnabled(t.Context(), entry.ID, entry.Revision, false); err != nil {
		t.Fatal(err)
	}
	p.chooseWorkspaceModel(index)
	tester.Frame()
	if !p.composer.targetOpen || !strings.Contains(p.composer.modelPicker.problem, "停用") || hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(service.DefaultTarget) {
		t.Fatal("stale model silently selected another route")
	}
	if p.model.Draft != "保留" || p.selected != "" || service.Runtime.HasActive() {
		t.Fatal("stale route changed the draft or admitted a session")
	}
}

func TestWorkspaceModelPickerVirtualizesLargeCatalogAndHasEmptyStates(t *testing.T) {
	service, _ := connectionsFixture(t)
	service.Targets = nil
	p := NewNativePage(service)
	p.model.Draft = "未发送的草稿"
	settingsTester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, settingsTester, "Agent and model")
	if !settingsTester.HasText("没有可用模型。") {
		t.Fatal("empty catalog has no explicit configuration path")
	}
	connectionClick(t, settingsTester, "Configure models")
	settleConnections(t, p, settingsTester)
	if _, found := settingsTester.Find("Connection manager header"); !found || p.pane != "connections" || p.composer.targetOpen || p.selected != "" || p.model.Draft != "未发送的草稿" {
		t.Fatal("the empty catalog could not open connection settings without changing the draft", p.pane, settingsTester.Texts())
	}
	connectionClick(t, settingsTester, "Back to workspace")
	if p.pane != "" || p.model.Draft != "未发送的草稿" {
		t.Fatal("returning from connection settings lost the home draft", p.pane, p.model.Draft)
	}
	p = NewNativePage(service)
	tester := composerTester(p, 900)
	for i := range 16384 {
		target := service.DefaultTarget
		target.ModelID = fmt.Sprintf("catalog-%05d", i)
		service.Targets = append(service.Targets, target)
	}
	// The empty-catalog action disappears when targets arrive. Lay out the
	// populated toolbar before clicking the model selector at its new position.
	tester.Frame()
	connectionClick(t, tester, "Agent and model")
	menu, ok := tester.Find("Composer menu")
	if !ok || menu.H > 339 || menu.W > 448 {
		t.Fatal("large picker outside compact bounds", menu)
	}
	saveDefaultModelScreenshot(t, tester, "large.png")
	if len(p.composer.modelPicker.rows) != 16384 {
		t.Fatal("catalog was truncated")
	}
	// Native List builds only the viewport and overscan. The 16,384 models
	// must not become 16,384 controls.
	if len(tester.Texts()) > 150 {
		t.Fatalf("large catalog built all controls: %d texts", len(tester.Texts()))
	}
	tester.Key(0, ui.KeyEnd)
	lastLabel := "Use alva · catalog-16383"
	if !tester.Focused(lastLabel) {
		t.Fatal("End did not materialize and focus the final virtual row")
	}
	tester.Key(0, ui.KeyUp)
	if !tester.Focused("Use alva · catalog-16382") {
		t.Fatal("Up did not navigate the virtual catalog")
	}
	connectionType(t, tester, "Search models", "nothing matches this")
	if filtered, ok := tester.Find("Composer menu"); !ok || filtered != menu {
		t.Fatal("search moved the picker", menu, filtered)
	}
	if !tester.HasText("没有匹配的模型") || len(p.composer.modelPicker.visible) != 0 {
		t.Fatal("search miss did not expose an empty result")
	}
	tester.Key(0, ui.KeyEnter)
	if !p.composer.targetOpen || p.selected != "" {
		t.Fatal("Enter on no results selected or created a session")
	}
	tester.Key(0, ui.KeyEscape)
	if p.composer.targetOpen || !tester.Focused("Agent and model") {
		t.Fatal("Escape did not restore the model trigger")
	}
}
