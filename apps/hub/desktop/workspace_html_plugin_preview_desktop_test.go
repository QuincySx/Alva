//go:build desktop

package hubdesktop

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPluginHTMLPreviewLifecycleSnapshotErrorAndHandoff(t *testing.T) {
	fake := &fakeHTMLPreviews{height: 280}
	middle := &fakeHTMLPreviews{height: 200}

	p, _ := artideckPageFixture(t)
	p.html.open = middle.open
	p.html.activate(htmlBlockKey{session: p.selected, row: "r1"}, htmlFixture)

	preview := newPluginHTMLPreview(p, fake.open)
	t.Cleanup(func() { preview.stop() })

	var hostClicks int
	docV1 := `<!doctype html><html><body><h1>Artboard Preview v1</h1></body></html>`
	docV2 := `<!doctype html><html><body><h1>Artboard Preview v2</h1></body></html>`
	curDoc := docV1

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.drainUpdates()
		ui.Column(c.Key("root")).Fill().Children(func() {
			ui.Row(c.Key("bar")).FillWidth().Padding(8).Children(func() {
				preview.buildModeToggle(c, "mode", curDoc)
			})
			ui.Column(c.Key("content")).FillWidth().Grow(1).MinHeight(0).Padding(8).Children(func() {
				if preview.modeHTML {
					preview.buildBody(c, "body", "Demo", curDoc)
				} else {
					ui.Text(c, "原生渲染内容")
				}
			})
			ui.Row(c.Key("host-footer")).FillWidth().Padding(8).Children(func() {
				ui.ButtonBase(c.Key("host-submit")).Label("宿主提交按钮").OnClick(func() {
					hostClicks++
				}).Children(func() {
					ui.Text(c, "宿主提交按钮")
				})
			})
		})
	}, 440, 680)

	// Starts in native mode with host footer outside WebView.
	view.Frame()
	if !view.HasText("原生渲染内容") || !view.HasText("宿主提交按钮") {
		t.Fatalf("expected native mode and host footer, texts=%v", view.Texts())
	}

	// Switching to HTML mode opens isolated preview and hands off middle-pane WebView.
	connectionClick(t, view, "HTML")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if preview.state == htmlLive {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if preview.state != htmlLive || preview.height != 280 {
		t.Fatalf("preview did not reach live state: state=%v height=%v", preview.state, preview.height)
	}
	if _, ok := view.Find("Plugin HTML live Demo"); !ok {
		t.Fatalf("live WebView element missing from tree; texts=%v", view.Texts())
	}
	if p.html.state != htmlIdle {
		t.Fatalf("middle-pane WebView was not stopped on right-panel handoff: state=%v", p.html.state)
	}

	// Host-owned footer remains clickable outside the WebView.
	connectionClick(t, view, "宿主提交按钮")
	view.Frame()
	if hostClicks != 1 {
		t.Fatalf("expected host footer click=1, got %d", hostClicks)
	}

	// Stopping preview captures static PNG snapshot and closes WebView.
	connectionClick(t, view, "停止预览")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if preview.snap != nil && view.HasText("已停止 · 截图") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if preview.snap == nil || preview.stats.captured != 1 || preview.stats.closed < 1 {
		t.Fatalf("expected snapshot capture on stop: snap=%v stats=%+v", preview.snap, preview.stats)
	}
	if _, ok := view.Find("Plugin HTML snapshot Demo"); !ok {
		t.Fatalf("snapshot image element missing; texts=%v", view.Texts())
	}

	// Resuming with failing opener renders error state + retry without crashing.
	fake.mu.Lock()
	fake.fail = errors.New("sandbox denied")
	fake.mu.Unlock()
	connectionClick(t, view, "恢复预览")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if preview.state == htmlFailed {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !view.HasText("HTML 预览不可用：sandbox denied") || !view.HasText("重试预览") {
		t.Fatalf("expected failure banner + retry, texts=%v", view.Texts())
	}

	// Recovering opener + retrying succeeds; updating doc opens v2 and closes v1 (maxAlive==1).
	fake.mu.Lock()
	fake.fail = nil
	fake.mu.Unlock()
	connectionClick(t, view, "重试预览")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if preview.state == htmlLive {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	curDoc = docV2
	view.Frame()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if preview.state == htmlLive && preview.activeHash == pluginHTMLHash(docV2) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	fake.mu.Lock()
	maxAlive := fake.maxAlive
	docCount := len(fake.documents)
	fake.mu.Unlock()
	if maxAlive != 1 || docCount != 3 {
		t.Fatalf("expected strict 1-live-WebView invariant (maxAlive=1, docs=3), got maxAlive=%d docs=%d", maxAlive, docCount)
	}

	// Switching back to 原生 captures snapshot and restores native view.
	connectionClick(t, view, "原生")
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if !preview.modeHTML && view.HasText("原生渲染内容") && preview.stats.captured >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if preview.modeHTML || !view.HasText("原生渲染内容") {
		t.Fatalf("failed to return to native mode; texts=%v", view.Texts())
	}
}

func TestPluginHTMLPreviewStaticCSPAndCrossTabWindowSerialization(t *testing.T) {
	// 1. Static plugin HTML preview documents must serve script-src 'none' CSP.
	staticPolicy := htmlPreviewCSPForDocument(htmlPreviewDocument{
		path:   "/static-plugin-test/",
		html:   `<!doctype html><html><body><div>Static</div></body></html>`,
		static: true,
	})
	if !strings.Contains(staticPolicy, "script-src 'none'") {
		t.Fatalf("static plugin HTML CSP must enforce script-src 'none', got %q", staticPolicy)
	}
	if strings.Contains(staticPolicy, "script-src 'unsafe-inline'") {
		t.Fatalf("static plugin HTML CSP must not allow script-src 'unsafe-inline', got %q", staticPolicy)
	}

	// 2. Switching between two HTML plugin tabs sharing one NativePage serializes close-before-open (maxAlive == 1).
	fake := &fakeHTMLPreviews{height: 240}
	p, _ := artideckPageFixture(t)
	tabA := newPluginHTMLPreview(p, fake.open)
	tabB := newPluginHTMLPreview(p, fake.open)
	t.Cleanup(func() {
		tabA.stop()
		tabB.stop()
	})

	view := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.drainUpdates()
	}, 400, 300)

	tabA.setMode(true, `<!doctype html><html><body>Tab A</body></html>`)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if tabA.state == htmlLive {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if tabA.state != htmlLive {
		t.Fatalf("tabA did not reach live state: %v", tabA.state)
	}

	// Immediately activate tabB on the same window; tabA must close strictly before tabB opens.
	tabB.setMode(true, `<!doctype html><html><body>Tab B</body></html>`)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if tabB.state == htmlLive && tabA.state == htmlIdle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if tabB.state != htmlLive || tabA.state != htmlIdle {
		t.Fatalf("cross-tab handoff failed: tabA=%v tabB=%v", tabA.state, tabB.state)
	}
	fake.mu.Lock()
	maxAlive := fake.maxAlive
	fake.mu.Unlock()
	if maxAlive != 1 {
		t.Fatalf("cross-tab HTML switch violated 1-live-WebView invariant: maxAlive=%d", maxAlive)
	}

	// 3. Switching tabs while tabA is STILL inside async open() must await tabA's close before opening tabB (maxAlive == 1).
	fakeInFlight := &fakeHTMLPreviews{height: 240}
	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	gatedOpen := func(doc string) (htmlPreviewPage, error) {
		if strings.Contains(doc, "Slow Tab A") {
			close(enteredA)
			<-releaseA
		}
		return fakeInFlight.open(doc)
	}
	slowA := newPluginHTMLPreview(p, gatedOpen)
	fastB := newPluginHTMLPreview(p, gatedOpen)
	t.Cleanup(func() {
		slowA.stop()
		fastB.stop()
	})
	slowA.setMode(true, `<!doctype html><html><body>Slow Tab A</body></html>`)
	<-enteredA
	// Switch to fastB while slowA is still mid-open(); fastB must wait for slowA's barrier.
	fastB.setMode(true, `<!doctype html><html><body>Fast Tab B</body></html>`)
	close(releaseA)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if fastB.state == htmlLive && slowA.state == htmlIdle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if fastB.state != htmlLive || slowA.state != htmlIdle {
		t.Fatalf("in-flight cross-tab handoff failed: slowA=%v fastB=%v", slowA.state, fastB.state)
	}
	fakeInFlight.mu.Lock()
	inFlightMax := fakeInFlight.maxAlive
	fakeInFlight.mu.Unlock()
	if inFlightMax != 1 {
		t.Fatalf("in-flight open() switch violated 1-live-WebView invariant: maxAlive=%d", inFlightMax)
	}
}
