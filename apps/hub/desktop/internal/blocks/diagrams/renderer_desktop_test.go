//go:build desktop

package diagrams

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	mermaidLabel  = "attempt/reply#2"
	mermaidFlow   = "flowchart TD\n  A[开始] --> B[收到结果]\n"
	mermaidPrefix = "结果如下：\n\n" + "```mermaid\n"
	mermaidEnd    = "```\n"
)

func waitMermaid(t *testing.T, tester *ui.Tester, label string) ui.Rect {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		tester.Advance(32 * time.Millisecond)
		if bounds, ok := tester.Find(label); ok {
			return bounds
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("missing %q in %q", label, tester.Texts())
	return ui.Rect{}
}

func renderDiagram(reply string, width int) (*Renderer, *ui.Tester) {
	r := New()
	opts := &markdown.Options{Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"mermaid": r.Render}, Block: func(_ *ui.Context, d *parser.Document, i int) bool {
		r.NoteBlock(d, i)
		return false
	}}
	tester := ui.NewTester(func(c *ui.Context) {
		defer r.Bind(blocks.Scope{SessionID: "session", RowID: "attempt/reply", Text: reply})()
		markdown.View(c, reply, opts)
	}, width, 900)
	tester.Frame()
	return r, tester
}
func TestWorkspaceMermaidDiagramThemeDoesNotChangeSourceToggle(t *testing.T) {
	p, tester := renderDiagram(mermaidPrefix+mermaidFlow+mermaidEnd, 1240)
	waitMermaid(t, tester, "Mermaid diagram "+mermaidLabel)
	if err := tester.Click("查看源码"); err != nil {
		t.Fatal(err)
	}
	tester.SetDark(true)
	tester.Frame()
	if !tester.HasText("查看图形") {
		t.Fatal("theme change did not preserve source mode")
	}
	if err := tester.Click("查看图形"); err != nil {
		t.Fatal(err)
	}
	waitMermaid(t, tester, "Mermaid diagram "+mermaidLabel)
	var light, dark *ui.Bitmap
	for key, entry := range p.cache {
		if key.dark {
			dark = entry.diagram.Image
		} else {
			light = entry.diagram.Image
		}
	}
	if dark == nil || light == nil || dark == light {
		t.Fatal("appearance change did not use a separately rendered diagram")
	}
}

func TestWorkspaceMermaidLargeDiagramsScrollAtNativeSize(t *testing.T) {
	for _, direction := range []string{"LR", "TD"} {
		t.Run(direction, func(t *testing.T) {
			var code strings.Builder
			fmt.Fprintf(&code, "flowchart %s\n", direction)
			for i := range 14 {
				fmt.Fprintf(&code, "%d[步骤 %d] --> %d[步骤 %d]\n", i, i, i+1, i+1)
			}
			p, tester := renderDiagram(mermaidPrefix+code.String()+mermaidEnd, 960)
			waitMermaid(t, tester, "Mermaid diagram "+mermaidLabel)
			view, ok := tester.Find("Mermaid scroll " + mermaidLabel)
			if !ok {
				t.Fatal("missing native scroll view")
			}
			var width, height float32
			for _, entry := range p.cache {
				width, height = entry.diagram.Width, entry.diagram.Height
			}
			var dx, dy float32
			if direction == "LR" {
				if width <= view.W+150 {
					t.Fatal("wide diagram lacks horizontal overflow", width, view)
				}
				dx = 180
			} else {
				if height <= view.H+150 {
					t.Fatal("tall diagram lacks vertical overflow", height, view)
				}
				dy = 180
			}
			before := tester.Image()
			tester.Scroll(view.X+view.W/2, view.Y+view.H/2, dx, dy)
			tester.Frame()
			after := tester.Image()
			visibleChange := false
			for y := int(view.Y) + 8; y < int(view.Y+view.H)-12 && !visibleChange; y += 3 {
				for x := int(view.X) + 8; x < int(view.X+view.W)-12; x += 3 {
					if before.RGBAAt(x, y) != after.RGBAAt(x, y) {
						visibleChange = true
						break
					}
				}
			}
			if !visibleChange {
				t.Fatal("scrolling did not move any visible diagram content")
			}
			for _, state := range p.views {
				if direction == "LR" && state.scroll.X <= 0 || direction == "TD" && state.scroll.Y <= 0 {
					t.Fatal("graph's viewport did not scroll", state.scroll)
				}
				x, y := state.scroll.X, state.scroll.Y
				if err := tester.Click("查看源码"); err != nil {
					t.Fatal(err)
				}
				if err := tester.Click("查看图形"); err != nil {
					t.Fatal(err)
				}
				if state.scroll.X != x || state.scroll.Y != y {
					t.Fatalf("source toggle lost its graph position: want (%v, %v), got (%v, %v)", x, y, state.scroll.X, state.scroll.Y)
				}
			}
		})
	}
}
