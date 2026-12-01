// INPUT: Compiled custom middle renderers and headless MyGo Markdown
// OUTPUT: Shared document registration, duplicate rejection, fallback and lifecycle checks
// POS: [L7 Hub UI test] Exercises window-local extension points without a native window.
//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"testing"
)

func TestMiddlePluginRegistrationAndFallback(t *testing.T) {
	s, _ := fixture(t)
	p := NewNativePage(s)
	scoped, resets := 0, 0
	plugin := MiddlePlugin{ID: "middle.fixture", Name: "测试", Category: UIPluginDynamic, Surfaces: MiddleSurfaceTranscript | MiddleSurfaceResourceMarkdown, Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"fixture": func(c *ui.Context, v *markdown.CodeBlockView) {
		if scoped != 1 {
			t.Fatal("scope missing")
		}
		ui.Text(c, "custom output")
	}}, Scope: func(MiddleDocumentScope) func() { scoped++; return func() { scoped-- } }, Reset: func() { resets++ }}
	if err := p.RegisterMiddlePlugin(plugin); err != nil {
		t.Fatal(err)
	}
	if err := p.RegisterMiddlePlugin(plugin); err == nil {
		t.Fatal("duplicate accepted")
	}
	render := func(surface MiddleSurface, opts *markdown.Options) *ui.Tester {
		return ui.NewTester(func(c *ui.Context) {
			p.withMiddleScope(MiddleDocumentScope{Surface: surface}, func() { markdown.View(c, "```fixture\nraw output\n```", opts) })
		}, 500, 300)
	}
	for _, surface := range []MiddleSurface{MiddleSurfaceTranscript, MiddleSurfaceResourceMarkdown} {
		opts := p.transcriptMarkdown
		if surface == MiddleSurfaceResourceMarkdown {
			opts = &p.resourceOptions
		}
		if !render(surface, opts).HasText("custom output") || scoped != 0 {
			t.Fatal("custom view or scope release")
		}
	}
	p.SetMiddlePluginEnabled("middle.fixture", false)
	if p.transcriptMarkdown.Code["fixture"] != nil || p.resourceOptions.Code["fixture"] != nil || resets != 1 {
		t.Fatal("disabled renderer still active")
	}
	p.SetMiddlePluginEnabled("middle.fixture", true)
	if !render(MiddleSurfaceTranscript, p.transcriptMarkdown).HasText("custom output") {
		t.Fatal("did not resume")
	}
}
func TestCustomRowPluginReplacesMessage(t *testing.T) {
	p, _ := chartPage(t, func(id string) []hub.HistoryEntry { return chartHistory(id, "original", false) }, 960, 720)
	err := p.RegisterMiddlePlugin(MiddlePlugin{ID: "middle.row", Name: "Row", Category: UIPluginBlock, Surfaces: MiddleSurfaceTranscript, RenderRow: func(c *ui.Context, b product.Block, s MiddleDocumentScope) bool {
		if b.ID != "attempt/reply" {
			return false
		}
		ui.Text(c, "custom row")
		return true
	}})
	if err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(workspaceStaticView(p), 960, 720)
	if !view.HasText("custom row") {
		t.Fatal(view.Texts())
	}
}
