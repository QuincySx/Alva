// INPUT: Loaded workspace Markdown, MyGo's parser and native view, and the shared chart, table, and Mermaid renderers.
// OUTPUT: Document format detection and a reading view with project-scoped interactive blocks and highlighted fences.
// POS: [L7 Hub UI] Renders the complete loaded range as one read-only native document.
//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func workspaceFileMarkdown(name string, body product.WorkspaceResourceBody) bool {
	return !body.Binary && projectfiles.IsMarkdown(name, body.MediaType)
}

func (p *NativePage) buildWorkspaceResourceMarkdown(c *ui.Context, tab *hub.WorkspaceTab, name, text string) {
	options := &p.resources.markdown
	style := markdown.Theme{FontSize: c.Theme().FontSize, CodeFont: workspaceCodeFont, LineHeight: 1.75, BlockSpacing: 24.0 / 14}
	syntax := workspaceSyntaxTheme(c.Theme())
	style.CodeColors = syntax
	// Keep the palette identity across frames so MyGo reuses its code spans.
	if old := options.Theme; old != nil && old.CodeColors != nil && *old.CodeColors == *syntax {
		style.CodeColors = old.CodeColors
	}
	for i := range style.Headings {
		style.Headings[i] = markdown.HeadingStyle{Size: 16.0 / 14, Weight: 600, Top: 24.0 / 14, Bottom: 8.0 / 14}
	}
	style.Headings[0].Size, style.Headings[0].Bottom = 24.0/14, 24.0/14
	options.Theme = &style
	options.WrapCode = true
	projectFile := tab.Kind == "file" || tab.Kind == "git-file"
	if projectFile {
		options.Extensions = parser.Default | parser.ExtDollarMath
	} else {
		options.Extensions = parser.Default
		options.Code, options.Block = nil, nil
	}
	ui.Column(c).Label("Resource document").FillWidth().MinWidth(0).Children(func() {
		// Reference definitions, footnotes and heading anchors share one document.
		if !projectFile {
			markdown.View(c, text, options)
			return
		}
		if options.Code == nil {
			options.Code = map[string]func(*ui.Context, *markdown.CodeBlockView){
				"chart":   p.charts.render,
				"mermaid": p.mermaid.render,
			}
			options.Block = func(c *ui.Context, d *parser.Document, i int) bool {
				p.mermaid.noteBlock(d, i)
				return p.tables.renderBlock(c, d, i)
			}
		}
		binding := workspaceTranscriptBinding{session: p.selected, branch: tab.BranchID}
		row := "file:" + tab.ID + ":" + name
		restore := p.mermaid.bind(binding, row, text, false)
		defer restore()
		p.charts.scope(binding.session, row, text, false, func() {
			p.tables.scope(binding.session, row, text, false, func() { markdown.View(c, text, options) })
		})
	})
}
