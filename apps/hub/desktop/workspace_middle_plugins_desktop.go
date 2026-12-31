//go:build desktop

package hubdesktop

import (
	"errors"
	"maps"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks/charts"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks/diagrams"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks/tables"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/modules"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type UIPluginCategory string

const (
	UIPluginDynamic UIPluginCategory = "dynamic"
	UIPluginMedia   UIPluginCategory = "media"
	UIPluginBlock   UIPluginCategory = "block"
)

type UIPluginDescriptor struct {
	ID, Name string
	Category UIPluginCategory
	Enabled  bool
}
type MiddleSurface = blocks.Surface

const (
	MiddleSurfaceTranscript       = blocks.SurfaceTranscript
	MiddleSurfaceResourceMarkdown = blocks.SurfaceResourceMarkdown
)

type MiddleDocumentScope = blocks.Scope

func documentScope(surface MiddleSurface, b workspaceTranscriptBinding, row, text string, streaming bool) MiddleDocumentScope {
	return MiddleDocumentScope{Surface: surface, SessionID: b.session, BranchID: b.branch, ChildID: b.child, RowID: row, Text: text, Generation: b.generation, Streaming: streaming}
}

type MiddlePlugin struct {
	ID, Name     string
	Category     UIPluginCategory
	Surfaces     MiddleSurface
	Code         map[string]func(*ui.Context, *markdown.CodeBlockView)
	NoteBlock    func(*parser.Document, int)
	RenderBlock  func(*ui.Context, *parser.Document, int) bool
	RenderRow    func(*ui.Context, product.Block, MiddleDocumentScope) bool
	Scope        func(MiddleDocumentScope) func()
	Follow       func(string)
	Reset, Close func()
}

type middlePluginRegistry struct {
	actionChoice    actionSelection
	inlineMedia     inlineMedia
	plugins         []MiddlePlugin
	disabled        map[string]bool
	modules         *modules.Registry
	resourceOptions markdown.Options
	charts          *charts.Renderer
	tables          *tables.Renderer
	html            *transcriptHTML
	mermaid         *diagrams.Renderer
}

func (p *NativePage) RegisterMiddlePlugin(plugin MiddlePlugin) error {
	if !hub.ValidUIPluginID(plugin.ID) || !strings.HasPrefix(plugin.ID, "middle.") || strings.TrimSpace(plugin.Name) == "" || plugin.Surfaces == 0 || plugin.Surfaces & ^(MiddleSurfaceTranscript|MiddleSurfaceResourceMarkdown) != 0 {
		return errors.New("invalid middle plugin identity or surface")
	}
	if plugin.Category != UIPluginDynamic && plugin.Category != UIPluginMedia && plugin.Category != UIPluginBlock {
		return errors.New("invalid middle plugin category")
	}
	for k, v := range plugin.Code {
		if k == "" || v == nil {
			return errors.New("invalid code renderer")
		}
	}
	for _, other := range p.middlePluginRegistry.plugins {
		if other.ID == plugin.ID {
			return errors.New("duplicate middle plugin ID")
		}
		if other.Surfaces&plugin.Surfaces != 0 {
			for k := range plugin.Code {
				if other.Code[k] != nil {
					return errors.New("duplicate fenced code renderer")
				}
			}
		}
	}
	plugin.Code = maps.Clone(plugin.Code)
	if p.uiPluginSettings.revision != 0 {
		p.disabled[plugin.ID] = !p.uiPluginSettings.disabled.Enabled(plugin.ID)
	}
	p.middlePluginRegistry.plugins = append(p.middlePluginRegistry.plugins, plugin)
	p.refreshMiddleOptions()
	return nil
}

func (p *NativePage) refreshMiddleOptions() {
	for _, surface := range []MiddleSurface{MiddleSurfaceTranscript, MiddleSurfaceResourceMarkdown} {
		opts := p.transcriptMarkdown
		if surface == MiddleSurfaceResourceMarkdown {
			opts = &p.resourceOptions
		}
		if opts == nil {
			continue
		}
		opts.Code = map[string]func(*ui.Context, *markdown.CodeBlockView){}
		var notes []func(*parser.Document, int)
		var blocks []func(*ui.Context, *parser.Document, int) bool
		for _, plugin := range p.middlePluginRegistry.plugins {
			if plugin.Surfaces&surface == 0 || p.disabled[plugin.ID] {
				continue
			}
			maps.Copy(opts.Code, plugin.Code)
			if plugin.NoteBlock != nil {
				notes = append(notes, plugin.NoteBlock)
			}
			if plugin.RenderBlock != nil {
				blocks = append(blocks, plugin.RenderBlock)
			}
		}
		opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
			for _, note := range notes {
				note(d, i)
			}
			for _, build := range blocks {
				if build(c, d, i) {
					return true
				}
			}
			return false
		}
	}
}

func (p *NativePage) withMiddleScope(scope MiddleDocumentScope, build func()) {
	for _, plugin := range p.middlePluginRegistry.plugins {
		if plugin.Scope != nil && plugin.Surfaces&scope.Surface != 0 && !p.disabled[plugin.ID] {
			if restore := plugin.Scope(scope); restore != nil {
				defer restore()
			}
		}
	}
	build()
}
func (p *NativePage) SetMiddlePluginEnabled(id string, enabled bool) bool {
	for _, plugin := range p.middlePluginRegistry.plugins {
		if plugin.ID == id {
			if enabled == !p.disabled[id] {
				return true
			}
			p.disabled[id] = !enabled
			if !enabled && plugin.Reset != nil {
				plugin.Reset()
			}
			p.refreshMiddleOptions()
			if p.window != nil {
				p.window.Invalidate()
			}
			return true
		}
	}
	return false
}
func (p *NativePage) MiddlePlugins() []UIPluginDescriptor {
	var out []UIPluginDescriptor
	for _, v := range p.middlePluginRegistry.plugins {
		out = append(out, UIPluginDescriptor{v.ID, v.Name, v.Category, !p.disabled[v.ID]})
	}
	return out
}
func (p *NativePage) RegisterModuleRenderer(kind string, version int, renderer modules.Renderer) error {
	return p.modules.Register(kind, version, renderer)
}
func (p *NativePage) bindMiddlePlugins() {
	p.disabled = map[string]bool{}
	p.modules = modules.NewRegistry()
	p.charts = charts.New()
	p.tables = tables.New()
	p.html = newTranscriptHTML(p.dispatch)
	p.html.beforeOpen = func() <-chan struct{} {
		return joinHTMLBarriers(deactivatePluginHTMLForPage(p), p.deactivateMiniappWebViewWithDone())
	}
	p.html.readFile = p.api().ReadWorkspaceHTML
	p.html.latestReply = p.isLatestVisualReply
	p.html.streamingReply = func(k htmlBlockKey) bool { return p.visualReplyStatus(k, product.BlockStatusRunning) }
	p.html.stage = p.buildVisualAction
	p.html.holdPlace = p.chat.HoldPlace
	p.mermaid = diagrams.New()
	p.transcriptMarkdown = &markdown.Options{}
	both := MiddleSurfaceTranscript | MiddleSurfaceResourceMarkdown
	plugins := []MiddlePlugin{
		p.inlineMedia.plugin(p),
		p.actionPlugin(),
		{ID: "middle.alva-module", Name: "Alva 消息模块", Category: UIPluginDynamic, Surfaces: MiddleSurfaceTranscript, Code: p.modules.Options().Code},
		{ID: "middle.chart", Name: "图表", Category: UIPluginDynamic, Surfaces: both, Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"chart": p.charts.Render}, Scope: p.charts.Bind},
		{ID: "middle.table", Name: "表格", Category: UIPluginDynamic, Surfaces: both, Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"table": p.tables.RenderCode}, Scope: p.tables.Bind, RenderBlock: p.tables.RenderBlock},
		{ID: "middle.mermaid", Name: "Mermaid 图", Category: UIPluginDynamic, Surfaces: both, Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"mermaid": p.mermaid.Render}, NoteBlock: p.mermaid.NoteBlock, Scope: p.mermaid.Bind},
		{ID: "middle.html", Name: "HTML 预览", Category: UIPluginDynamic, Surfaces: MiddleSurfaceTranscript, Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"html": p.html.render, "alva-visual": p.html.render}, Scope: p.html.bindScope, Follow: func(session string) {
			p.html.follow(session, p.transcriptBinding().branch)
			if p.html.stream != nil && !p.html.streamingReply(p.html.liveKey) {
				p.html.stop()
			}
		}, Reset: p.html.stop, Close: p.html.close},
	}
	for _, v := range plugins {
		if err := p.RegisterMiddlePlugin(v); err != nil {
			panic(err)
		}
	}
}
