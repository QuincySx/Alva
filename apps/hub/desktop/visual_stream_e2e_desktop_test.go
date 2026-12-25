//go:build desktop && darwin && e2e

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Replay an explicitly supplied, reviewed model response. The two series
// are separate top-level divs and the summary paragraph has id "delta".
func TestVisualStreamModelCapture(t *testing.T) {
	dir := os.Getenv("ALVA_VISUAL_CAPTURE_DIR")
	if dir == "" || os.Getenv("ALVA_HTML_SPIKE") != "1" {
		t.Skip("opt-in reviewed model response")
	}
	data, err := os.ReadFile(filepath.Join(dir, "visual.txt"))
	if err != nil {
		t.Fatal(err)
	}
	full := strings.TrimSpace(string(data))
	cut := strings.LastIndex(full, "<div>")
	if cut < 0 || !strings.HasSuffix(full, "\n```") {
		t.Fatal("need a fenced two-series sample")
	}
	history := func(id, src string, running bool) []hub.HistoryEntry {
		rows := chartHistory(id, src, running)
		rows[0].Input = "比较 main 和 feat/relay 的通过数。"
		return rows
	}
	p, _ := chartPage(t, func(id string) []hub.HistoryEntry { return history(id, full[:cut], true) }, 1060, 780)
	w := mygo.NewWindow(mygo.WindowOptions{Title: "Alva stream", Hidden: true, Opacity: .02, Width: 1060, Height: 780, Content: ui.View(workspaceStaticView(p))})
	defer w.Destroy()
	mygo.RunOnMain(func() {
		p.window = w
		p.html.open = newMyGoHTMLPreviewOpener(w)
		w.SetIgnoreMouseEvents(true)
		w.ShowInactive()
		w.Invalidate()
	})
	defer func() {
		var done chan struct{}
		mygo.RunOnMain(func() { p.html.close(); done = p.html.done })
		if done != nil {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("preview worker did not stop")
			}
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	capture := func(name string, count int, stream bool) float32 {
		t.Helper()
		var height float32
		var page *mygoHTMLPreview
		for ctx.Err() == nil {
			mygo.RunOnMain(func() {
				w.Invalidate()
				page = nil
				if (p.html.stream != nil) == stream {
					page, _ = p.html.page.(*mygoHTMLPreview)
					height = p.html.height
				}
			})
			if page != nil {
				value, err := page.page.EvalContext(ctx, `[...document.querySelectorAll("body > div")].filter(x=>x.querySelector("span")).length`)
				delta, _ := page.page.EvalContext(ctx, `!!document.querySelector("#delta")`)
				if err == nil && value == float64(count) && delta == (count == 2) && height != htmlPreviewInitialHeight {
					time.Sleep(200 * time.Millisecond)
					png, err := page.snapshot()
					if err != nil || len(png) < 1000 {
						t.Fatal("capture", name, len(png), err)
					}
					if err := os.WriteFile(filepath.Join(dir, name+".png"), png, 0600); err != nil {
						t.Fatal(err)
					}
					mygo.RunOnMain(func() { height = p.html.height })
					t.Log(name, height, len(png))
					return height
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal(name, ctx.Err())
		return 0
	}
	first := capture("first", 1, true)
	update := func(src string, partial bool) {
		mygo.RunOnMain(func() { replaceTranscript(t, p, history(p.selected, src, partial)...); p.applyDetail(); w.Invalidate() })
	}
	update(strings.TrimSuffix(full, "```"), true)
	second := capture("second", 2, true)
	update(full, false)
	final := capture("final", 2, false)
	if second <= first || final != second {
		t.Fatal("unexpected transition", first, second, final)
	}
	var key htmlBlockKey
	var source string
	mygo.RunOnMain(func() { key = p.html.liveKey; source = p.html.visual.Source; p.html.stop() })
	for ctx.Err() == nil {
		closed := false
		mygo.RunOnMain(func() { closed = p.html.stats.closed == 2 })
		if closed {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	mygo.RunOnMain(func() {
		p.html.snapshots = make(map[htmlBlockKey]*htmlSnapshot)
		p.html.snapBytes = 0
		p.html.activate(key, source)
		if p.html.height != final {
			t.Error("lost height after bitmap eviction", p.html.height, final)
		}
	})
	capture("reopened", 2, false)
}
