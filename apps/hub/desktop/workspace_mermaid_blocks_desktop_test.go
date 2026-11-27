// INPUT: Product TranscriptService data, closed and streaming Mermaid replies, the native workspace and MyGo headless frames.
// OUTPUT: Checks rendered images, source toggling/copy, stream closure, error fallback, theme separation and large-diagram scrolling.
// POS: [L7 Hub UI tests] Exercising real Markdown rows and offline Mermaid rendering without starting a model.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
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

func mermaidPage(t *testing.T, reply string, streaming bool, width int) (*NativePage, *ui.Tester) {
	t.Helper()
	return chartPage(t, func(session string) []hub.HistoryEntry {
		return chartHistory(session, reply, streaming)
	}, width, 900)
}

func TestWorkspaceMermaidBlocksRenderAndToggleSource(t *testing.T) {
	for name, source := range map[string]string{
		"flowchart": mermaidFlow,
		"sequence":  "sequenceDiagram\n  participant A as 客户端\n  participant B as 服务端\n  A->>B: 请求\n  B-->>A: 响应\n",
		"pie":       "pie title 请求来源\n  \"网页\" : 60\n  \"桌面\" : 40\n",
	} {
		t.Run(name, func(t *testing.T) {
			reply := mermaidPrefix + source + mermaidEnd
			p, tester := mermaidPage(t, reply, false, 1240)
			bounds := waitMermaid(t, tester, "Mermaid diagram "+mermaidLabel)
			if bounds.W < 50 || bounds.H < 45 || !tester.HasText("查看源码") || tester.HasText("查看图形") {
				t.Fatal("default diagram is not usable", bounds, tester.Texts())
			}
			asset := tester.Image()
			first := asset.RGBAAt(int(bounds.X+2), int(bounds.Y+2))
			different := false
			for y := int(bounds.Y) + 3; y < int(bounds.Y+bounds.H)-3 && !different; y += 3 {
				for x := int(bounds.X) + 3; x < int(bounds.X+bounds.W)-3; x += 3 {
					if asset.RGBAAt(x, y) != first {
						different = true
						break
					}
				}
			}
			if !different {
				t.Fatal("the diagram has a view but no visible content")
			}
			if err := tester.Click("查看源码"); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			if _, ok := tester.Find("Mermaid diagram " + mermaidLabel); ok || !tester.HasText("查看图形") {
				t.Fatal("single click did not switch to source", tester.Texts())
			}
			if err := tester.Click("Copy code"); err != nil {
				t.Fatal(err)
			}
			if got := tester.Clipboard(); got != source {
				t.Fatalf("copied source = %q, want %q", got, source)
			}
			if err := tester.Click("查看图形"); err != nil {
				t.Fatal(err)
			}
			waitMermaid(t, tester, "Mermaid diagram "+mermaidLabel)
			if err := tester.Click("Copy message attempt/reply"); err != nil {
				t.Fatal(err)
			}
			if got := tester.Clipboard(); got != reply {
				t.Fatalf("message source changed: %q", got)
			}
			if p.trace.markdown.Code["mermaid"] != nil {
				t.Fatal("trace must display original source")
			}
		})
	}
}

func TestWorkspaceMermaidWaitsForStreamingClosingLine(t *testing.T) {
	for _, tc := range []struct {
		name, initial, eol string
	}{
		{"LF", mermaidPrefix + mermaidFlow + "```", "\n"},
		{"quoted CRLF", "> ~~~~mermaid\r\n> flowchart TD\r\n> A --> B\r\n> ~~~~  ", "\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, tester := mermaidPage(t, tc.initial, true, 1240)
			waitMermaid(t, tester, "正在生成 Mermaid 图形…")
			if p.mermaid.pending != nil || len(p.mermaid.cache) != 0 {
				t.Fatal("a line that can still grow started rendering")
			}
			appendTranscript(t, p, hub.HistoryEntry{
				Sequence: 4, SessionID: p.selected, AttemptID: "attempt",
				Event: engine.Event{Kind: engine.MessageDelta, ID: "reply", Text: tc.eol},
			})
			waitMermaid(t, tester, "Mermaid diagram "+mermaidLabel)
			if tester.HasText("无法绘制 Mermaid 图形，已显示源码") {
				t.Fatal("valid closed block fell back while its reply was running")
			}
		})
	}
}

func TestWorkspaceMermaidFallbackShowsInvalidOrUnclosedSource(t *testing.T) {
	for name, reply := range map[string]string{
		"invalid":  mermaidPrefix + "wrongDiagram\n  x --> y\n" + mermaidEnd,
		"unclosed": mermaidPrefix + mermaidFlow,
		"implicit": "> ```mermaid\n> flowchart TD\n> A --> B\n\nAnother paragraph\n",
	} {
		t.Run(name, func(t *testing.T) {
			p, tester := mermaidPage(t, reply, false, 1240)
			reason := "Mermaid 代码块未闭合"
			if name == "invalid" {
				reason = "无法绘制 Mermaid 图形，已显示源码"
			}
			waitMermaid(t, tester, reason)
			if _, ok := tester.Find("Code, mermaid"); !ok || tester.HasText("查看源码") {
				t.Fatal("fallback does not show the source clearly", tester.Texts())
			}
			if name != "invalid" && (p.mermaid.pending != nil || len(p.mermaid.cache) != 0) {
				t.Fatal("an unclosed fence reached the renderer")
			}
		})
	}
}

func TestWorkspaceMermaidDiagramThemeDoesNotChangeSourceToggle(t *testing.T) {
	p, tester := mermaidPage(t, mermaidPrefix+mermaidFlow+mermaidEnd, false, 1240)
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
	for key, entry := range p.mermaid.cache {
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
			p, tester := mermaidPage(t, mermaidPrefix+code.String()+mermaidEnd, false, 960)
			waitMermaid(t, tester, "Mermaid diagram "+mermaidLabel)
			view, ok := tester.Find("Mermaid scroll " + mermaidLabel)
			if !ok {
				t.Fatal("missing native scroll view")
			}
			var width, height float32
			for _, entry := range p.mermaid.cache {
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
			for _, state := range p.mermaid.views {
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

func TestWorkspaceMermaidSameContentHasIndependentToggles(t *testing.T) {
	reply := mermaidPrefix + mermaidFlow + mermaidEnd + "\n另一张图：\n\n" + "```mermaid\n" + mermaidFlow + mermaidEnd
	p, tester := mermaidPage(t, reply, false, 1240)
	waitMermaid(t, tester, "Mermaid diagram "+mermaidLabel)
	waitMermaid(t, tester, "Mermaid diagram attempt/reply#4")
	if err := tester.Click("查看源码"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("查看源码") || !tester.HasText("查看图形") || len(p.mermaid.cache) != 1 {
		t.Fatal("identical diagrams share source view state or duplicate rasterization", tester.Texts(), len(p.mermaid.cache))
	}
}
