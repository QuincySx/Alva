//go:build desktop

package diagrams

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/mermaid"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	mermaidCacheEntries = 24
	mermaidCacheBytes   = 24 << 20
	mermaidViewEntries  = 256
	mermaidViewHeight   = 360
)

type mermaidRenderKey struct {
	source [sha256.Size]byte
	dark   bool
}

type mermaidCacheEntry struct {
	diagram mermaid.Diagram
	bytes   int
	used    uint64
}

type mermaidViewKey struct {
	session, branch, child, row string
	start                       int
	source                      [sha256.Size]byte
}

type mermaidView struct {
	source bool
	scroll ui.ScrollState
	height float32
}

type mermaidMarkdownScope struct {
	blocks.Scope
	fence mermaidFence
}

type mermaidFence struct {
	start   int
	closed  bool
	pending bool
}

// The UI thread owns all state. The sole background job only receives code
// and theme and can publish once to its buffered channel, even after close.
type Renderer struct {
	scope mermaidMarkdownScope
	cache map[mermaidRenderKey]*mermaidCacheEntry
	bytes int
	clock uint64

	pendingKey mermaidRenderKey
	pending    <-chan mermaid.Diagram

	views     map[mermaidViewKey]*mermaidView
	viewOrder []mermaidViewKey
}

func New() *Renderer {
	return &Renderer{cache: make(map[mermaidRenderKey]*mermaidCacheEntry), views: make(map[mermaidViewKey]*mermaidView)}
}

// Bind scopes one synchronous document build and returns its restore function.
func (t *Renderer) Bind(s blocks.Scope) func() {
	previous := t.scope
	t.scope = mermaidMarkdownScope{Scope: s}
	return func() { t.scope = previous }
}

// NoteBlock captures the parser's byte bounds immediately before the code
// hook. An implicit end (e.g. a block quote ending) leaves End on the last
// content line. An explicit closing delimiter puts End on its own line.
func (t *Renderer) NoteBlock(d *parser.Document, i int) {
	b := d.Block(i)
	if b.Kind != parser.CodeBlock || b.Language() != "mermaid" {
		return
	}
	shown := d.Source()
	last := b.Start
	if n := d.LineCount(i); n > 0 {
		_, last = d.Line(i, n-1)
	}
	f := mermaidFence{start: b.Start, pending: b.Open && (t.scope.Streaming || len(shown) < len(t.scope.Text))}
	if !b.Open && last < b.End && b.End <= min(len(shown), len(t.scope.Text)) &&
		strings.ContainsAny(shown[last:b.End], "\r\n") {
		// While the line is growing, its backticks only tentatively close
		// the fence. A following non-space byte would make them code again.
		rest := strings.TrimLeft(t.scope.Text[b.End:], " \t")
		f.closed = strings.HasPrefix(rest, "\n") || strings.HasPrefix(rest, "\r") || rest == "" && !t.scope.Streaming
		f.pending = !f.closed
	}
	t.scope.fence = f
}

func (t *Renderer) entry(c *ui.Context, key mermaidRenderKey, code string, visible bool) (mermaid.Diagram, bool) {
	t.collect()
	if entry := t.cache[key]; entry != nil {
		if visible {
			t.clock++
			entry.used = t.clock
		}
		return entry.diagram, true
	}
	if !visible {
		return mermaid.Diagram{}, false
	}
	if t.pending == nil {
		result := make(chan mermaid.Diagram, 1)
		t.pendingKey, t.pending = key, result
		go func() {
			diagram, err := mermaid.Render(code, key.dark, blocks.Colors(key.dark))
			if err != nil {
				diagram = mermaid.Diagram{}
			}
			result <- diagram
		}()
	}
	c.After(time.Second / 60)
	return mermaid.Diagram{}, false
}

func (t *Renderer) collect() {
	select {
	case diagram := <-t.pending:
		entry := &mermaidCacheEntry{diagram: diagram, used: t.clock}
		if diagram.Image != nil {
			w, h := diagram.Image.Size()
			entry.bytes = w * h * 4
		}
		for len(t.cache) > 0 && (len(t.cache) >= mermaidCacheEntries || t.bytes+entry.bytes > mermaidCacheBytes) {
			var oldestKey mermaidRenderKey
			var oldest *mermaidCacheEntry
			for key, cached := range t.cache {
				if oldest == nil || cached.used < oldest.used {
					oldest, oldestKey = cached, key
				}
			}
			t.bytes -= oldest.bytes
			delete(t.cache, oldestKey)
		}
		t.cache[t.pendingKey] = entry
		t.bytes += entry.bytes
		t.pending = nil
	default:
	}
}

func (t *Renderer) view(key mermaidViewKey) *mermaidView {
	if len(t.viewOrder) == mermaidViewEntries {
		delete(t.views, t.viewOrder[0])
		t.viewOrder = t.viewOrder[1:]
	}
	v := &mermaidView{}
	t.views[key] = v
	t.viewOrder = append(t.viewOrder, key)
	return v
}

func (t *Renderer) Render(c *ui.Context, block *markdown.CodeBlockView) {
	label := fmt.Sprintf("%s#%d", t.scope.RowID, block.Index)
	f := t.scope.fence
	if f.pending {
		mermaidStatus(c, "正在生成 Mermaid 图形…")
		return
	}
	if !f.closed {
		mermaidStatus(c, "Mermaid 代码块未闭合")
		markdown.DefaultCodeBlock(c, block)
		return
	}

	code := block.Code()
	source := sha256.Sum256([]byte(code))
	binding := t.scope
	key := mermaidViewKey{binding.SessionID, binding.BranchID, binding.ChildID, t.scope.RowID, f.start, source}
	slot := ui.Column(c.Key("mermaid-slot")).FillWidth().MinWidth(0)
	// A long message can lay out many fenced blocks at once. Only the
	// visible blocks request rendering or keep their cached bitmap hot.
	visible := slot.InView()
	slot.Children(func() { t.draw(c, block, key, code, label, visible) })
}

func (t *Renderer) draw(c *ui.Context, block *markdown.CodeBlockView, key mermaidViewKey, code, label string, visible bool) {
	v := t.views[key]
	var diagram mermaid.Diagram
	if v == nil || !v.source {
		result, ready := t.entry(c, mermaidRenderKey{key.source, c.Theme().Dark}, code, visible)
		if !ready && v == nil {
			mermaidStatus(c, "正在生成 Mermaid 图形…")
			return
		}
		if ready && result.Image == nil {
			mermaidStatus(c, "无法绘制 Mermaid 图形，已显示源码")
			markdown.DefaultCodeBlock(c, block)
			return
		}
		diagram = result
	}
	if v == nil {
		v = t.view(key)
	}
	if diagram.Image != nil {
		v.height = min(diagram.Height, mermaidViewHeight)
	}
	ui.Column(c.Key("mermaid-card")).Label("Mermaid block "+label).FillWidth().MinWidth(0).
		Gap(theme.Space1).PaddingX(theme.Space3).PaddingY(theme.Space2).Radius(theme.RadiusCard).
		Background(c.Theme().Surface).Border(1, c.Theme().Border).Children(func() {
		title, symbol := "查看源码", icon.Code
		if v.source {
			title, symbol = "查看图形", icon.Image
		}
		kit.Button(c, title, kit.ButtonProps{Kind: kit.Ghost, Icon: symbol, Key: "mermaid-toggle", OnClick: func() { v.source = !v.source }}).
			AlignSelf(ui.End)
		if v.source {
			markdown.DefaultCodeBlock(c, block)
			return
		}
		if diagram.Image == nil {
			ui.Column(c).Height(v.height).Justify(ui.Center).Children(func() {
				if visible {
					mermaidStatus(c, "正在生成 Mermaid 图形…")
				}
			})
			return
		}
		ui.ScrollBoth(c.Key("mermaid-diagram-scroll")).Label("Mermaid scroll " + label).
			FillWidth().MinWidth(0).Height(v.height).KeepScrollbars(true).TrackScroll(&v.scroll).Children(func() {
			ui.Image(c.Key("mermaid-diagram"), diagram.Image).Label("Mermaid diagram "+label).
				AlignSelf(ui.Start).Shrink(0).Size(diagram.Width, diagram.Height).Fit(ui.Contain)
		})
	})
}

func mermaidStatus(c *ui.Context, message string) {
	ui.Text(c, message).FontSize(theme.FontSizeCaption).LineHeight(theme.LineNormal).TextColor(c.Theme().TextMuted)
}

// Stats reports retained diagrams and active view state without exposing bitmaps.
type Stats struct {
	Entries, Views int
	Pending        bool
}

func (t *Renderer) Stats() Stats {
	return Stats{Entries: len(t.cache), Views: len(t.views), Pending: t.pending != nil}
}
