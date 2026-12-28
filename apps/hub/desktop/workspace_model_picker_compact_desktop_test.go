//go:build desktop

package hubdesktop

import (
	"context"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/modelmenu"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceModelCompactCatalogHoverAndSearch(t *testing.T) {
	s := codexPickerFixture(t, func(context.Context, hub.LocalEngine) ([]string, error) {
		return []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-terra", "gpt-6.1-sol", "gpt-5.6-luna", "gpt-6-astra", "gpt-6-sol", "gpt-6-luna"}, nil
	})
	if _, err := s.LocalEngines.RefreshModels(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.model.Draft = "保留草稿"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.SetDark(true)
	connectionClick(t, tester, "Agent and model")
	picker := &p.composer.modelPicker
	before := hub.RouteKey(p.workspaceComposerTarget())
	if !tester.Focused("Search models") {
		t.Error("typing should start in model search")
	}
	connectionClick(t, tester, "Filter models: Codex 订阅")
	tester.Move(0, 0)
	tester.Frame()
	panel, _ := tester.Find("Composer menu")
	search, _ := tester.Find("Search models")
	if panel.W > 448 || panel.H > 339 || search.Y > panel.Y+16 || search.W < 180 {
		t.Error("compact search header", panel, search)
	}
	saveDefaultModelScreenshot(t, tester, "compact.png")
	move := func(id string) {
		t.Helper()
		r, ok := tester.Find("Use codex · " + id)
		if !ok {
			t.Fatal("missing row", id)
		}
		tester.Move(r.X+50, r.Y+r.H/2)
		tester.Advance(modelmenu.OpenDelay + time.Millisecond)
		tester.Frame()
		modelID, found := tester.Access("Model options ID")
		if _, ok := tester.Find("Model options"); !ok || picker.config == "" || !found || modelID.Description != id {
			t.Fatal("hover failed to show exact discovered model", id, picker.config, tester.Texts())
		}
	}
	move("gpt-6.2-sol")
	saveDefaultModelScreenshot(t, tester, "hover.png")
	move("gpt-6.1-terra")
	if codexTargets(s) != 1 || hub.RouteKey(p.workspaceComposerTarget()) != before || p.model.Draft != "保留草稿" || s.Runtime.HasActive() {
		t.Fatal("hover must not save models, select or send")
	}
	connectionType(t, tester, "Search models", "Codex 6.2 Sol")
	if len(picker.visible) != 1 || picker.rows[picker.visible[0]].model != "gpt-6.2-sol" || picker.config != "" {
		t.Fatal("search should clear stale details and match name, account and ID", picker.visible, picker.config)
	}
	connectionClick(t, tester, "Clear model search")
	connectionClick(t, tester, "Filter model series")
	connectionClick(t, tester, "Filter model series: 6.2")
	if len(picker.visible) != 2 {
		t.Fatal("series filter", picker.visible)
	}
	connectionClick(t, tester, "Clear model series")
	if len(picker.visible) != 10 {
		t.Fatal("did not restore all subscription models", picker.visible)
	}
	tester.Type("gpt-6.2-sol")
	if len(picker.visible) != 1 || !tester.Focused("Search models") {
		t.Fatal("raw id keyboard search", picker.visible)
	}
	tester.SetDark(false)
	saveDefaultModelScreenshot(t, tester, "search.png")
}
