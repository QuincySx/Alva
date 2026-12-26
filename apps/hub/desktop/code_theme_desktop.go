//go:build desktop

package hubdesktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

type codePalette struct {
	name string
	// Keyword, string, number and type, in that order.
	light, dark [4]string
}

var codePalettes = map[string]codePalette{
	"ocean":  {"海蓝", [4]string{"#1456ae", "#057366", "#a0471b", "#6342aa"}, [4]string{"#83bcff", "#75decb", "#ffc08e", "#c4adff"}},
	"forest": {"松绿", [4]string{"#006752", "#74521c", "#99405a", "#24658a"}, [4]string{"#75dfac", "#ebd38a", "#ffa7bc", "#89cced"}},
	"violet": {"暮紫", [4]string{"#713bb0", "#176785", "#a43468", "#554cb0"}, [4]string{"#cda2ff", "#87d4ef", "#ffa3d1", "#abaeff"}},
	"amber":  {"琥珀", [4]string{"#994009", "#496921", "#99405a", "#7f4897"}, [4]string{"#ffb76d", "#bdde84", "#ffa7a0", "#e3b4fa"}},
}

func codeThemeLabel(id string) string {
	if v, ok := codePalettes[id]; ok {
		return v.name
	}
	return "跟随应用"
}

func codeThemePreview(c *ui.Context, id string) {
	s := workspaceSyntaxTheme(c.Theme(), id)
	ui.Row(c).AlignItems(ui.Center).Gap(5).Padding(4, 8).Radius(6).Background(workspacePalette(c).subtle).Children(func() {
		ui.Text(c, "return").Font(workspaceCodeFont).FontSize(12).TextColor(s.Tokens[editor.TokenKeyword].Color)
		ui.Text(c, `"ok"`).Font(workspaceCodeFont).FontSize(12).TextColor(s.Tokens[editor.TokenString].Color)
	})
}

// MyGo caches highlighted spans by palette identity. Windows can have different appearances.
type codeStyleCache struct {
	id                                                                           string
	dark                                                                         bool
	text, muted, accent, success, warning, danger, background, selection, border ui.Color
}

func (p *NativePage) codeStyle(c *ui.Context) *editor.Theme {
	t := c.Theme()
	key := codeStyleCache{p.readingPreferences().CodeTheme, t.Dark, t.Text, t.TextMuted, t.Accent, t.Success, t.Warning, t.Danger, t.Background, t.Selection, t.Border}
	if p.syntax == nil || key != p.syntaxKey {
		p.syntaxKey = key
		p.syntax = workspaceSyntaxTheme(t, key.id)
	}
	return p.syntax
}

func (p *NativePage) styleMarkdownCode(c *ui.Context, s *markdown.Theme, o *markdown.Options) {
	s.CodeColors = p.codeStyle(c)
	s.CodeFont = workspaceCodeFont
	s.CodeSize = 13.0 / 14
	s.CodeLineHeight = 1.6
	s.CodeBlockPadding = 16 / s.FontSize
	s.CodeBlockBackground = workspacePalette(c).subtle
	s.CodeBlockBorder = c.Theme().Border.Alpha(.55)
	s.CodeBlockRadius = 10
	if o.CodeBlock != nil {
		return
	}
	o.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		label := "Code"
		if b.Language != "" {
			label += ", " + b.Language
		}
		border := c.Theme().Border.Alpha(.55)
		box := ui.Column(c).Direction(ui.LeftToRight).FillWidth().MinWidth(0).Background(workspacePalette(c).subtle).Radius(10).Clip().Role(ui.RoleGroup).Label(label).
			DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
				painter.Stroke(bounds, border, 10, 1)
			})
		wrap := ui.Local(box, "code-wrap", func() bool { return o.WrapCode || b.Language == "" || b.Language == "text" })
		box.Children(func() {
			buildActions := func(floating bool) {
				actions := ui.Row(c.Key("code-actions")).AlignItems(ui.Center).Gap(4)
				if floating {
					actions.Absolute().Top(6).Right(6).Padding(2, 4).Radius(6).
						Background(workspacePalette(c).subtle.Alpha(.88)).
						DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
							painter.Stroke(bounds, border, 6, 1)
						})
				}
				if !box.Hovered() && !box.FocusWithin() {
					actions.Opacity(0)
				}
				actions.Children(func() {
					workspaceControlButton(c, "wrap", "换行", "ghost").Height(22).FontSize(11).Padding(0, 6).Selected(*wrap).Label("Toggle code wrap").Tooltip("自动换行").OnClick(func() { *wrap = !*wrap })
					b.CopyButton(c).Height(22)
				})
			}
			if b.Language != "" {
				ui.Row(c.Key("code-header")).Height(26).AlignItems(ui.Center).Padding(0, 6, 0, 12).Children(func() {
					ui.Text(c, b.Language).Font(workspaceCodeFont).FontSize(11).TextColor(c.Theme().TextMuted).Unselectable()
					ui.Spacer(c)
					buildActions(false)
				})
			}
			prev := o.WrapCode
			o.WrapCode = *wrap
			defer func() { o.WrapCode = prev }()
			b.Body(c)
			if b.Language == "" {
				buildActions(true)
			}
		})
	}
}
