//go:build desktop && darwin && e2e

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type nsPoint struct{ X, Y float64 }
type nsRect struct{ X, Y, W, H float64 }

// spikeCanary records every request and datagram that reaches the local
// endpoints the probe page tries to use. Any hit is a leak.
type spikeCanary struct {
	mu       sync.Mutex
	requests []string
	packets  atomic.Int64
	http     string // host:port
	udp      string
}

func startSpikeCanary(t *testing.T) *spikeCanary {
	t.Helper()
	c := &spikeCanary{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.requests = append(c.requests, r.Method+" "+r.URL.Path)
		c.mu.Unlock()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Write([]byte("leak"))
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	c.http = listener.Addr().String()
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { udp.Close() })
	c.udp = udp.LocalAddr().String()
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, err := udp.ReadFrom(buf); err != nil {
				return
			}
			c.packets.Add(1)
		}
	}()
	return c
}

func (c *spikeCanary) hits() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.requests...)
}

func spikeOfflineProbe(httpHost, udpHost string) string {
	h := "http://" + httpHost
	page := `<!doctype html><html><head><title>Offline probe</title>
<link rel="stylesheet" href="H/css"><link rel="prefetch" href="H/prefetch"><link rel="preload" as="image" href="H/preload"><link rel="icon" href="H/favicon"><link rel="dns-prefetch" href="H/dns">
<style>body{font:13px -apple-system,sans-serif;margin:12px;color:#1f2328}td{padding:1px 8px}.ok{color:#137333}.bad{color:#c5221f;font-weight:600}
@font-face{font-family:probe;src:url(H/font)}.bg{background:url(H/cssimg);font-family:probe}</style></head><body>
<h3 style="margin:0 0 6px">Offline probe</h3><div class="bg">css url()</div><img src="H/img" alt="">
<iframe src="H/frame" style="display:none"></iframe><video src="H/video" style="display:none"></video><object data="H/object"></object>
<form id="f" action="H/form" method="post"><input name="a" value="1"></form><table id="out"></table>
<script src="H/script.js"></script>
<script>
const H = "H"; const R = {}; const policies = new Set(); let violations = 0;
addEventListener("securitypolicyviolation", (e) => { violations++; policies.add(e.originalPolicy); });
const attempt = async (k, fn) => { try { R[k] = "ALLOWED " + (await fn()); } catch (e) { R[k] = "blocked " + ((e && (e.name + " " + (e.message || ""))) || e); } };
const timeout = (ms) => new Promise((_, no) => setTimeout(() => no(new Error("timeout")), ms));
(async () => {
  await attempt("fetch", () => Promise.race([fetch(H + "/fetch").then((r) => r.status), timeout(1500)]));
  await attempt("fetch-own-scheme", () => Promise.race([fetch("alva-html://preview/other/").then((r) => r.status), timeout(1500)]));
  await attempt("xhr", () => new Promise((ok, no) => { const x = new XMLHttpRequest(); x.open("GET", H + "/xhr"); x.onload = () => ok(x.status); x.onerror = () => no(new Error("error")); x.send(); setTimeout(() => no(new Error("timeout")), 1500); }));
  await attempt("websocket", () => new Promise((ok, no) => { const w = new WebSocket("ws://WSHOST/ws"); w.onopen = () => ok("open"); w.onerror = () => no(new Error("error")); setTimeout(() => no(new Error("timeout")), 1500); }));
  await attempt("eventsource", () => new Promise((ok, no) => { const e = new EventSource(H + "/sse"); e.onopen = () => ok("open"); e.onerror = () => { e.close(); no(new Error("error")); }; setTimeout(() => no(new Error("timeout")), 1500); }));
  await attempt("beacon", () => { if (!navigator.sendBeacon(H + "/beacon", "x")) throw new Error("refused"); return "queued"; });
  await attempt("image", () => new Promise((ok, no) => { const i = new Image(); i.onload = () => ok("load"); i.onerror = () => no(new Error("error")); i.src = H + "/image"; setTimeout(() => no(new Error("timeout")), 1500); }));
  await attempt("dynamic-script", () => new Promise((ok, no) => { const s = document.createElement("script"); s.src = H + "/dyn.js"; s.onload = () => ok("load"); s.onerror = () => no(new Error("error")); document.head.append(s); setTimeout(() => no(new Error("timeout")), 1500); }));
  await attempt("worker-url", () => new Promise((ok, no) => { const w = new Worker(H + "/worker.js"); w.onmessage = () => ok("ran"); w.onerror = () => no(new Error("error")); setTimeout(() => no(new Error("timeout")), 1000); }));
  await attempt("worker-blob", () => new Promise((ok, no) => { const w = new Worker(URL.createObjectURL(new Blob(["postMessage(1)"]))); w.onmessage = () => ok("ran"); w.onerror = () => no(new Error("error")); setTimeout(() => no(new Error("timeout")), 1000); }));
  await attempt("window-open", () => { const w = window.open(H + "/popup"); if (!w) throw new Error("null"); return "window"; });
  await attempt("rtc-main", () => { if (typeof RTCPeerConnection === "undefined") throw new Error("undefined"); return typeof RTCPeerConnection; });
  await attempt("rtc-iframe", () => new Promise((ok, no) => {
    const f = document.createElement("iframe"); f.style.display = "none"; document.body.append(f);
    const P = f.contentWindow && (f.contentWindow.RTCPeerConnection || f.contentWindow.webkitRTCPeerConnection);
    if (!P) { no(new Error("no constructor in about:blank frame")); return; }
    try { const pc = new P({ iceServers: [{ urls: "stun:UDPHOST" }] }); let n = 0; pc.onicecandidate = (e) => { if (e.candidate) n++; };
      pc.createDataChannel("x"); pc.createOffer().then((o) => pc.setLocalDescription(o)); setTimeout(() => ok("candidates " + n), 2000); } catch (e) { no(e); }
  }));
  await attempt("bridge-call", () => Promise.race([window.mygo.call("HubService.Send", "x").then(() => "resolved"), timeout(1500)]));
  await attempt("bridge-window", () => Promise.race([Promise.resolve(window.mygo.window.setTitle("x")).then(() => "resolved"), timeout(1500)]));
  await attempt("local-storage", () => { localStorage.setItem("k", "v"); return localStorage.getItem("k"); });
  await attempt("file-picker", () => { const i = document.createElement("input"); i.type = "file"; i.showPicker(); return "picker"; });
  R.origin = self.origin; R.mygo = typeof window.mygo; R.webkitHandlers = typeof (window.webkit && window.webkit.messageHandlers);
  document.getElementById("f").submit();
  const out = document.getElementById("out");
  for (const [k, v] of Object.entries(R)) { const tr = out.insertRow(); tr.insertCell().textContent = k; const td = tr.insertCell(); td.textContent = v; td.className = String(v).startsWith("ALLOWED") ? "bad" : "ok"; }
  setTimeout(() => { R.violations = violations; R.policies = [...policies]; window.__done = JSON.stringify(R); location.href = H + "/navigate"; }, 600);
})();
</script></body></html>`
	page = strings.ReplaceAll(page, "WSHOST", httpHost)
	page = strings.ReplaceAll(page, "UDPHOST", udpHost)
	return strings.ReplaceAll(page, "H/", h+"/")
}

const spikeHeightProbe = `<!doctype html><title>Height probe</title><style>body{margin:8px;font:14px -apple-system,sans-serif}</style>
<div id="box" style="height:777px;border-radius:8px;background:linear-gradient(#4a90e2,#50e3c2);color:#fff;padding:0 12px;box-sizing:border-box">Height probe: 777px, grows to 1077px after 1.5 s</div>
<script>setTimeout(() => { document.getElementById("box").style.height = "1077px"; }, 1500)</script>`

func spikeCycle(name, color string) string {
	return `<!doctype html><title>Cycle ` + name + `</title><div style="height:120px;border-radius:8px;background:` + color + `;font:600 20px -apple-system;padding:12px">Cycle ` + name + `</div>`
}

func spikeRSS(pid int) int {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n
}

func spikeAlive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }

// spikeAppKit sends scroll-wheel events straight to the spike's own web view
// object, as AppKit's dispatch would after a hit test. Nothing goes through
// the window server: the user's pointer, keyboard and other apps are untouched.
type spikeAppKit struct {
	setType    func(uintptr, uint32)
	create     func(uintptr) uintptr
	setInt     func(uintptr, uint32, int64)
	setDouble  func(uintptr, uint32, float64)
	setLoc     func(uintptr, nsPoint)
	release    func(uintptr)
	webViewCls objc.Class
}

func newSpikeAppKit(t *testing.T) *spikeAppKit {
	t.Helper()
	cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatal(err)
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatal(err)
	}
	k := &spikeAppKit{webViewCls: objc.GetClass("MyGoWebView")}
	purego.RegisterLibFunc(&k.create, cg, "CGEventCreate")
	purego.RegisterLibFunc(&k.setType, cg, "CGEventSetType")
	purego.RegisterLibFunc(&k.setInt, cg, "CGEventSetIntegerValueField")
	purego.RegisterLibFunc(&k.setDouble, cg, "CGEventSetDoubleValueField")
	purego.RegisterLibFunc(&k.setLoc, cg, "CGEventSetLocation")
	purego.RegisterLibFunc(&k.release, cf, "CFRelease")
	return k
}

// findWebView returns the shown MyGoWebView under view; a closed one can stay
// in the hierarchy, hidden, for a moment after Destroy.
func (k *spikeAppKit) findWebView(view objc.ID) objc.ID {
	var found objc.ID
	var walk func(objc.ID)
	walk = func(v objc.ID) {
		if v == 0 || found != 0 {
			return
		}
		if objc.Send[bool](v, objc.RegisterName("isKindOfClass:"), k.webViewCls) {
			if !objc.Send[bool](v, objc.RegisterName("isHiddenOrHasHiddenAncestor")) && objc.Send[nsRect](v, objc.RegisterName("frame")).H > 0 {
				found = v
			}
			return
		}
		subviews := v.Send(objc.RegisterName("subviews"))
		n := objc.Send[uint](subviews, objc.RegisterName("count"))
		for i := uint(0); i < n; i++ {
			walk(subviews.Send(objc.RegisterName("objectAtIndex:"), i))
		}
	}
	walk(view)
	return found
}

// event builds one precise (trackpad) scroll event whose locationInWindow is
// at, calibrated against how AppKit converts the event's global location.
func (k *spikeAppKit) event(at nsPoint, dy float64, phase, momentum int64) objc.ID {
	build := func(g nsPoint) (objc.ID, uintptr) {
		cg := k.create(0)
		k.setType(cg, 22)           // kCGEventScrollWheel
		k.setInt(cg, 88, 1)         // kCGScrollWheelEventIsContinuous
		k.setInt(cg, 96, int64(dy)) // kCGScrollWheelEventPointDeltaAxis1
		k.setDouble(cg, 93, dy)     // kCGScrollWheelEventFixedPtDeltaAxis1
		k.setInt(cg, 99, phase)     // kCGScrollWheelEventScrollPhase
		k.setInt(cg, 123, momentum) // kCGScrollWheelEventMomentumPhase
		k.setLoc(cg, g)
		return objc.ID(objc.GetClass("NSEvent")).Send(objc.RegisterName("eventWithCGEvent:"), cg), cg
	}
	locate := func(e objc.ID) nsPoint { return objc.Send[nsPoint](e, objc.RegisterName("locationInWindow")) }
	e0, c0 := build(nsPoint{0, 0})
	l0 := locate(e0)
	e1, c1 := build(nsPoint{100, 100})
	l1 := locate(e1)
	k.release(c0)
	k.release(c1)
	sx, sy := (l1.X-l0.X)/100, (l1.Y-l0.Y)/100
	e, c := build(nsPoint{(at.X - l0.X) / sx, (at.Y - l0.Y) / sy})
	e.Send(objc.RegisterName("retain"))
	k.release(c)
	return e
}

type spikeResult struct {
	Date        string            `json:"date"`
	MyGo        string            `json:"mygo"`
	Height      map[string]any    `json:"height"`
	Scroll      map[string]any    `json:"scroll"`
	Offline     map[string]any    `json:"offline"`
	Bridge      map[string]any    `json:"bridge"`
	Lifecycle   map[string]any    `json:"lifecycle"`
	Screenshots map[string]string `json:"screenshots"`
}

// spikeMyGoVersion is the MyGo module version this test binary was built
// with, so the evidence names the version it measured.
func spikeMyGoVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/egoist/mygo" {
				return dep.Version
			}
		}
	}
	return "unknown"
}

func TestHTMLPreviewSpike(t *testing.T) {
	if os.Getenv("ALVA_HTML_SPIKE") != "1" {
		t.Skip("real-window spike; run with ALVA_HTML_SPIKE=1 -run TestHTMLPreviewSpike")
	}
	dir := os.Getenv("ALVA_HTML_SPIKE_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	canary := startSpikeCanary(t)
	result := spikeResult{Date: time.Now().Format(time.RFC3339), MyGo: spikeMyGoVersion(), Screenshots: map[string]string{}}

	filler := strings.Repeat("这是一段用来让消息流可以滚动的正文。HTML 预览块在下面，滚轮经过网页时应该滚动外层消息列表。\n\n", 24)
	reply := filler +
		"```html\n" + spikeOfflineProbe(canary.http, canary.udp) + "\n```\n\n" +
		"```html\n" + spikeHeightProbe + "\n```\n\n" +
		"```html\n" + spikeCycle("A", "#e8f0fe") + "\n```\n\n" +
		"```html\n" + spikeCycle("B", "#fce8e6") + "\n```\n"
	service, requests := fixture(t)
	session, err := service.Create(t.Context(), "HTML spike", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.selected = session.ID
	if p.detail, err = service.Store.Detail(t.Context(), session.ID); err != nil {
		t.Fatal(err)
	}
	replaceTranscript(t, p, []hub.HistoryEntry{
		{Sequence: 1, SessionID: session.ID, TurnID: "turn", Input: "做一个可以运行的页面"},
		{Sequence: 2, SessionID: session.ID, AttemptID: "attempt", Event: engine.Event{Kind: engine.SessionStarted, SessionID: "native-html"}},
		{Sequence: 3, SessionID: session.ID, AttemptID: "attempt", Event: engine.Event{Kind: engine.Message, ID: "reply", Text: reply}},
	}...)
	p.applyDetail()

	win := mygo.NewWindow(mygo.WindowOptions{Title: "Alva HTML spike", Width: 1100, Height: 1000, Hidden: true, Opacity: 0.05, AlwaysOnTop: true,
		Content: ui.View(func(c *ui.Context) { c.DisableAnimations(); p.Build(c) })})
	t.Cleanup(win.Destroy)
	p.window = win
	p.html.open = newMyGoHTMLPreviewOpener(win)
	win.SetIgnoreMouseEvents(true)
	win.ShowInactive()
	onUI := func(fn func()) {
		done := make(chan struct{})
		win.Update(func() { fn(); close(done) })
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("UI thread did not answer")
		}
	}
	waitUI := func(what string, limit time.Duration, cond func() bool) time.Duration {
		start := time.Now()
		for {
			ok := false
			onUI(func() { ok = cond() })
			if ok {
				return time.Since(start)
			}
			if time.Since(start) > limit {
				t.Fatalf("timed out after %v waiting for %s", limit, what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// The blocks' keys and sources, as the first frames built them.
	type block struct {
		key    htmlBlockKey
		source string
		title  string
	}
	var blocks []block
	waitUI("four HTML cards", 10*time.Second, func() bool {
		blocks = blocks[:0]
		for key := range p.html.views {
			blocks = append(blocks, block{key: key})
		}
		return len(blocks) == 4
	})
	onUI(func() {
		sort.Slice(blocks, func(i, j int) bool { return blocks[i].key.block < blocks[j].key.block })
		sources := make([]string, 0, 4)
		for code, e := range p.html.parsed {
			if e.err == nil {
				sources = append(sources, code)
			}
		}
		for i := range blocks {
			for _, code := range sources {
				parsed := p.html.parsed[code]
				want := map[int]string{0: "Offline probe", 1: "Height probe", 2: "Cycle A", 3: "Cycle B"}[i]
				if parsed.block.Title == want {
					blocks[i].source, blocks[i].title = code, want
				}
			}
		}
	})
	for _, b := range blocks {
		if b.source == "" {
			t.Fatalf("block %v has no source", b.key)
		}
	}
	livePage := func() *mygoHTMLPreview {
		var page *mygoHTMLPreview
		onUI(func() {
			if p.html.state == htmlLive {
				page, _ = p.html.page.(*mygoHTMLPreview)
			}
		})
		return page
	}
	activate := func(b block) (opened time.Duration, page *mygoHTMLPreview) {
		onUI(func() { p.html.activate(b.key, b.source) })
		opened = waitUI("live "+b.title, 20*time.Second, func() bool { return p.html.state == htmlLive && p.html.liveKey == b.key })
		return opened, livePage()
	}
	shot := func(name string, png []byte) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, png, 0o600); err != nil {
			t.Fatal(err)
		}
		result.Screenshots[name] = path
	}
	runtime.GC()
	debug.FreeOSMemory()
	var ms0 runtime.MemStats
	runtime.ReadMemStats(&ms0)
	memBefore := map[string]any{"go_process_rss_kib": spikeRSS(os.Getpid()), "go_heap_inuse_kib": ms0.HeapInuse >> 10, "go_sys_kib": ms0.Sys >> 10}

	// (c)(d) Offline probe and bridge exposure.
	_, probe := activate(blocks[0])
	var report string
	deadline := time.Now().Add(20 * time.Second)
	for report == "" && time.Now().Before(deadline) {
		value, err := probe.page.Eval("window.__done || ''")
		if err == nil {
			report, _ = value.(string)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if report == "" {
		t.Fatal("offline probe did not finish")
	}
	time.Sleep(1500 * time.Millisecond) // the probe's final navigation and any late load
	var probeResult map[string]any
	if err := json.Unmarshal([]byte(report), &probeResult); err != nil {
		t.Fatal(err)
	}
	if png, err := probe.snapshot(); err == nil {
		shot("spike-offline-probe.png", png)
	} else {
		t.Log("offline probe capture:", err)
	}
	stillThere, _ := probe.page.Eval("document.title")
	result.Offline = map[string]any{
		"attempts":              probeResult,
		"canary_http_hits":      canary.hits(),
		"canary_udp_packets":    canary.packets.Load(),
		"navigations_prevented": probe.navigations.Load(),
		"page_after_navigation": stillThere,
		"scheme_served":         htmlPreviewDocuments.served.Load(),
		"scheme_refused":        htmlPreviewDocuments.refused.Load(),
	}
	result.Bridge = map[string]any{"bridge-call": probeResult["bridge-call"], "bridge-window": probeResult["bridge-window"], "mygo": probeResult["mygo"], "webkitHandlers": probeResult["webkitHandlers"], "origin": probeResult["origin"]}
	allowed := []string{}
	for k, v := range probeResult {
		if s, ok := v.(string); ok && strings.HasPrefix(s, "ALLOWED") && k != "local-storage" {
			allowed = append(allowed, k+"="+s)
		}
	}
	result.Offline["allowed"] = allowed

	// (a) Height reporting and (b) scroll hand-off on the last block.
	start := time.Now()
	// The newest content shows, as when a reply has just arrived: the end of
	// the height probe and the two cycle cards below it.
	onUI(p.chat.ScrollToEnd)
	opened, height := activate(blocks[1])
	var firstReported float64
	waitUI("first height", 10*time.Second, func() bool {
		firstReported = p.html.stats.lastFirstValue
		return p.html.height == 793
	})
	correct := time.Since(start)
	waitUI("grown height", 10*time.Second, func() bool { return p.html.height >= 1093 })
	grown := time.Since(start)
	var h2 float32
	onUI(func() { h2 = p.html.height })
	result.Height = map[string]any{
		"open_ms":                          opened.Milliseconds(),
		"first_report_after_open_ms":       p.html.stats.lastFirstHeight.Milliseconds(),
		"first_reported_height":            firstReported,
		"correct_height_after_activate_ms": correct.Milliseconds(),
		"expected_height":                  793,
		"grown_height":                     h2,
		"expected_grown":                   1093,
		"page_grows_at_ms":                 1500,
		"grown_seen_after_activate_ms":     grown.Milliseconds(),
		"poll_ms":                          htmlPreviewPollEvery.Milliseconds(),
	}
	time.Sleep(300 * time.Millisecond)
	if png, err := height.snapshot(); err == nil {
		shot("spike-height-probe.png", png)
	}
	appkit := newSpikeAppKit(t)
	var webView objc.ID
	var before, after nsPoint
	var deltaRead float64
	var precise bool
	// Wait until the native layout has placed the web view in the window.
	for wait := time.Now(); time.Since(wait) < 5*time.Second; time.Sleep(50 * time.Millisecond) {
		onUI(p.chat.ScrollToEnd)
		mygo.RunOnMain(func() {
			webView = appkit.findWebView(objc.ID(win.NativeHandle()).Send(objc.RegisterName("contentView")))
			if webView != 0 {
				before = objc.Send[nsPoint](webView, objc.RegisterName("convertPoint:toView:"), nsPoint{0, 0}, objc.ID(0))
			}
		})
		if webView != 0 {
			break
		}
	}
	if webView == 0 {
		info := dumpViews(win)
		var occlusion uint
		mygo.RunOnMain(func() { occlusion = objc.Send[uint](objc.ID(win.NativeHandle()), objc.RegisterName("occlusionState")) })
		info = fmt.Sprintf("occlusionState=%d visible=%v\n", occlusion, win.IsVisible()) + info
		var state htmlLiveState
		var h float32
		onUI(func() { state, h = p.html.state, p.html.height })
		t.Fatalf("no MyGoWebView in the spike window (state %d height %v):\n%s", state, h, info)
	}
	scrollY0, _ := height.page.Eval("scrollY")
	wheel := func(count int, delta float64) int {
		sent := 0
		for i := 0; i < count; i++ {
			phase, momentum := int64(2), int64(0)
			switch {
			case i == 0:
				phase = 1
			case i == count-5:
				phase = 4
			case i == count-4:
				phase, momentum = 0, 1
			case i > count-4 && i < count-1:
				phase, momentum = 0, 2
			case i == count-1:
				phase, momentum = 0, 3
			}
			mygo.RunOnMain(func() {
				// The middle of the part of the page the window shows.
				bounds := objc.Send[nsRect](webView, objc.RegisterName("bounds"))
				r := objc.Send[nsRect](webView, objc.RegisterName("convertRect:toView:"), bounds, objc.ID(0))
				content := objc.Send[nsRect](objc.ID(win.NativeHandle()).Send(objc.RegisterName("contentView")), objc.RegisterName("frame"))
				lo, hi := max(r.Y, content.Y), min(r.Y+r.H, content.Y+content.H)
				center := nsPoint{r.X + r.W/2, (lo + hi) / 2}
				ev := appkit.event(center, delta, phase, momentum)
				if i == 0 {
					deltaRead = objc.Send[float64](ev, objc.RegisterName("scrollingDeltaY"))
					precise = objc.Send[bool](ev, objc.RegisterName("hasPreciseScrollingDeltas"))
				}
				webView.Send(objc.RegisterName("scrollWheel:"), ev)
				ev.Send(objc.RegisterName("release"))
			})
			sent++
			time.Sleep(16 * time.Millisecond)
		}
		return sent
	}
	sent := wheel(14, 12)
	time.Sleep(400 * time.Millisecond)
	onUI(func() {})
	mygo.RunOnMain(func() {
		after = objc.Send[nsPoint](webView, objc.RegisterName("convertPoint:toView:"), nsPoint{0, 0}, objc.ID(0))
	})
	scrollY1, _ := height.page.Eval("scrollY")
	result.Scroll = map[string]any{
		"events_sent":             sent,
		"event_delta_y":           deltaRead,
		"event_precise":           precise,
		"webview_window_y_before": before.Y,
		"webview_window_y_after":  after.Y,
		"native_moved_px":         after.Y - before.Y,
		"page_scroll_y_before":    scrollY0,
		"page_scroll_y_after":     scrollY1,
	}

	// Back to the end: the two small cycle cards the lifecycle run switches
	// between are on screen, so each stopped page leaves a snapshot.
	onUI(p.chat.ScrollToEnd)
	time.Sleep(300 * time.Millisecond)

	// (e) Lifecycle and memory: 1 activation, then 20 and 60 sequential ones.
	mem := func(webPID int) map[string]any {
		runtime.GC()
		debug.FreeOSMemory()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return map[string]any{"go_process_rss_kib": spikeRSS(os.Getpid()), "go_heap_inuse_kib": ms.HeapInuse >> 10, "go_sys_kib": ms.Sys >> 10, "webcontent_rss_kib": spikeRSS(webPID)}
	}
	webPID := height.page.ProcessID()
	memory := map[string]any{"before_any": memBefore, "after_1": mem(webPID)}
	pids := []int{webPID}
	var opens, closes []int64
	var storageAfterReopen any = "unchecked"
	cycles, live := 60, 300*time.Millisecond
	if n, err := strconv.Atoi(os.Getenv("ALVA_HTML_SPIKE_CYCLES")); err == nil && n >= 20 {
		cycles = n
	}
	if d, err := time.ParseDuration(os.Getenv("ALVA_HTML_SPIKE_LIVE")); err == nil {
		live = d
	}
	for i := 0; i < cycles; i++ {
		b := blocks[2+i%2]
		took, page := activate(b)
		time.Sleep(live) // how long each page stays live before the next one
		switch i {
		case 0:
			page.page.Eval("localStorage.setItem('persist', '1')")
		case 2:
			storageAfterReopen, _ = page.page.Eval("localStorage.getItem('persist')")
		}
		opens = append(opens, took.Milliseconds())
		onUI(func() { closes = append(closes, p.html.stats.lastClose.Milliseconds()) })
		pids = append(pids, page.page.ProcessID())
		switch i + 1 {
		case 20, 60, 120, 240:
			memory[fmt.Sprintf("after_%d", i+1)] = mem(pids[len(pids)-1])
		}
	}
	last := pids[len(pids)-1]
	memory["after_last"] = mem(last)
	memory["live_per_page_ms"] = live.Milliseconds()
	aliveOld := 0
	for _, pid := range pids[:len(pids)-1] {
		if pid != last && spikeAlive(pid) {
			aliveOld++
		}
	}
	onUI(func() { p.html.stop() })
	waitUI("stopped", 10*time.Second, func() bool { return p.html.stats.closed == p.html.stats.opened })
	time.Sleep(time.Second)
	memory["after_stop"] = mem(0)
	var stats htmlLiveStats
	var snapshots, snapBytes int
	snapshotSizes := map[string]any{}
	onUI(func() {
		stats, snapshots, snapBytes = p.html.stats, len(p.html.snapshots), p.html.snapBytes
		for key, snap := range p.html.snapshots {
			w, h := snap.bitmap.Size()
			snapshotSizes[strconv.Itoa(key.block)] = fmt.Sprintf("%dx%d px for %.0f DIP, %d bytes", w, h, snap.height, snap.bytes)
		}
	})
	result.Lifecycle = map[string]any{
		"activations":                      stats.opened,
		"closed":                           stats.closed,
		"max_alive_worker":                 p.html.maxAlive.Load(),
		"alive_after_stop":                 p.html.alive.Load(),
		"open_ms":                          opens,
		"close_ms":                         closes,
		"memory":                           memory,
		"last_webcontent_alive_after_stop": spikeAlive(last),
		"older_webcontent_still_alive":     aliveOld,
		"distinct_webcontent_pids":         len(uniqueInts(pids)),
		"snapshots_kept":                   snapshots,
		"snapshot_bytes":                   snapBytes,
		"snapshots_captured":               stats.captured,
		"snapshots_missed":                 stats.missed,
		"snapshot_sizes":                   snapshotSizes,
		"storage_after_reopen":             storageAfterReopen,
	}
	out, _ := json.MarshalIndent(result, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "spike-result.json"), out, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", out)
	if len(requests) != 0 {
		t.Error("the spike reached an engine")
	}
	if hits := canary.hits(); len(hits) != 0 || canary.packets.Load() != 0 {
		t.Errorf("offline enforcement leaked: http %v, udp %d", hits, canary.packets.Load())
	}
	if len(allowed) != 0 {
		t.Errorf("the probe page was allowed: %v", allowed)
	}
	if p.html.maxAlive.Load() != 1 || p.html.alive.Load() != 0 || aliveOld != 0 || spikeAlive(last) {
		t.Errorf("live pages: max %d, after stop %d, older content processes alive %d", p.html.maxAlive.Load(), p.html.alive.Load(), aliveOld)
	}
	if after.Y == before.Y || scrollY1 != float64(0) {
		t.Errorf("scroll hand-off: native moved %v, page scrolled to %v", after.Y-before.Y, scrollY1)
	}
	fmt.Fprintln(os.Stderr, "spike evidence:", dir)
}

// dumpViews describes the window's view tree, for a failed placement.
func dumpViews(win *mygo.Window) string {
	var info []string
	mygo.RunOnMain(func() {
		var walk func(objc.ID, int)
		walk = func(v objc.ID, depth int) {
			cls := objc.Send[objc.ID](v, objc.RegisterName("className"))
			name := ""
			if p := objc.Send[*byte](cls, objc.RegisterName("UTF8String")); p != nil {
				b := []byte{}
				for q := p; *q != 0; q = (*byte)(unsafe.Add(unsafe.Pointer(q), 1)) {
					b = append(b, *q)
				}
				name = string(b)
			}
			info = append(info, fmt.Sprintf("%s%s hidden=%v frame=%+v", strings.Repeat(" ", depth), name, objc.Send[bool](v, objc.RegisterName("isHidden")), objc.Send[nsRect](v, objc.RegisterName("frame"))))
			subviews := v.Send(objc.RegisterName("subviews"))
			n := objc.Send[uint](subviews, objc.RegisterName("count"))
			for i := uint(0); i < n && depth < 3; i++ {
				walk(subviews.Send(objc.RegisterName("objectAtIndex:"), i), depth+1)
			}
		}
		walk(objc.ID(win.NativeHandle()).Send(objc.RegisterName("contentView")), 0)
	})
	return strings.Join(info, "\n")
}

func uniqueInts(v []int) map[int]bool {
	m := map[int]bool{}
	for _, x := range v {
		m[x] = true
	}
	return m
}

func TestInlineVisualInNativeTranscript(t *testing.T) {
	if os.Getenv("ALVA_HTML_SPIKE") != "1" {
		t.Skip("opt-in native HTML preview")
	}
	p, _ := tablePage(t, "页面如下：\n\n```alva-visual\ncomparison.html\n```", false, 1200, 850)
	source := []byte(`<!doctype html><title>布局对照</title><button data-view="old" onclick="document.getElementById('old').hidden=false;document.getElementById('new').hidden=true">现有布局</button><button data-view="new" onclick="document.getElementById('old').hidden=true;document.getElementById('new').hidden=false">调整后</button><section id="old" hidden>现有布局</section><section id="new">调整后</section>`)
	if err := os.WriteFile(filepath.Join(p.detail.Session.Workspace, "comparison.html"), source, 0600); err != nil {
		t.Fatal(err)
	}
	win := mygo.NewWindow(mygo.WindowOptions{Title: "Alva inline HTML QA", Width: 1200, Height: 850, Hidden: true, Opacity: .05, Content: ui.View(workspaceStaticView(p))})
	t.Cleanup(win.Destroy)
	mygo.RunOnMain(func() {
		p.window = win
		p.html.open = newMyGoHTMLPreviewOpener(win)
		win.SetIgnoreMouseEvents(true)
		win.ShowInactive()
		win.Invalidate()
	})
	t.Cleanup(func() {
		var done chan struct{}
		mygo.RunOnMain(func() { p.html.close(); done = p.html.done })
		if done != nil {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("HTML worker did not stop")
			}
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var page *mygoHTMLPreview
	var problem string
	for ctx.Err() == nil {
		mygo.RunOnMain(func() { page, _ = p.html.page.(*mygoHTMLPreview); problem = p.html.problem })
		if problem != "" {
			t.Fatal(problem)
		}
		if page != nil {
			ready, _ := page.page.EvalContext(ctx, `!!document.querySelector('[data-view="old"]')`)
			if ready == true {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if page == nil || ctx.Err() != nil {
		t.Fatal("completed reply did not present its file")
	}
	result, err := page.page.EvalContext(ctx, `(()=>{const old=document.getElementById("old"),fresh=document.getElementById("new");const initial=old.hidden&&!fresh.hidden;document.querySelector('[data-view="old"]').click();const changed=!old.hidden&&fresh.hidden;document.querySelector('[data-view="new"]').click();document.body.setAttribute("data-alva-draft","采用调整后布局");return initial&&changed&&old.hidden&&!fresh.hidden})()`)
	if err != nil || result != true {
		t.Fatal("comparison did not switch in the transcript", result, err)
	}
	for ctx.Err() == nil {
		var offer, draft string
		mygo.RunOnMain(func() { offer = p.html.offer; draft = p.model.Draft })
		if draft != "" {
			t.Fatal("page wrote to composer without native click")
		}
		if offer == "采用调整后布局" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no native action offered")
}

// Exercise real WebKit under an inactive native window. Only the committed
// page may execute code. Unfinished elements are replaced in the same page.
func TestNativeVisualStream(t *testing.T) {
	if os.Getenv("ALVA_HTML_SPIKE") != "1" {
		t.Skip("opt-in WebKit acceptance")
	}
	const first = `<style>main{height:320px}</style><main id="a">first</main><button id="plain">分析</button><button style="border-radius:17px" id="custom">保存</button><script>window.runs=(window.runs||0)+1</script>`
	p, _ := tablePage(t, visualStart+first, true, 1100, 810)
	w := mygo.NewWindow(mygo.WindowOptions{Title: "Alva stream QA", Hidden: true, Opacity: .02, Width: 1100, Height: 810, Content: ui.View(workspaceStaticView(p))})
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
			case <-time.After(8 * time.Second):
				t.Error("worker not stopped")
			}
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	defer cancel()
	wait := func(script string, partial bool) *mygoHTMLPreview {
		t.Helper()
		var page *mygoHTMLPreview
		var problem string
		var height float32
		var state htmlLiveState
		var result any
		var err error
		for ctx.Err() == nil {
			mygo.RunOnMain(func() {
				w.Invalidate()
				state = p.html.state
				problem = p.html.problem
				height = p.html.height
				page = nil
				if partial == (p.html.stream != nil) {
					page, _ = p.html.page.(*mygoHTMLPreview)
				}
			})
			if problem != "" {
				t.Fatal(problem)
			}
			if page != nil {
				result, err = page.page.EvalContext(ctx, script)
				if err == nil && result == true && height >= 320 {
					return page
				}
			}
			time.Sleep(45 * time.Millisecond)
		}
		t.Fatal("visual stream timeout", script, state, height, result, err)
		return nil
	}
	change := func(src string, running bool) {
		mygo.RunOnMain(func() {
			replaceTranscript(t, p, chartHistory(p.selected, visualStart+src, running)...)
			p.applyDetail()
			w.Invalidate()
		})
	}
	const styled = `document.querySelector("#plain") && getComputedStyle(document.querySelector("#plain")).minHeight==="32px" && getComputedStyle(document.querySelector("#plain")).borderRadius==="8px" && getComputedStyle(document.querySelector("#custom")).borderRadius==="17px" && `
	a := wait(styled+`document.querySelector("#a")?.textContent==="first" && !window.runs && !document.querySelector("script")`, true)
	if _, err := a.page.EvalContext(ctx, `window.keep=document.querySelector("#a");true`); err != nil {
		t.Fatal(err)
	}
	const second = first + `<p id="b" onclick="window.clicked=true">second</p>`
	change(second, true)
	if b := wait(`document.querySelector("#b")?.textContent==="second" && !document.querySelector("#b").hasAttribute("onclick") && window.keep===document.querySelector("#a") && !window.runs`, true); a != b {
		t.Fatal("rebuilt webview for delta")
	}
	change(second+"\n```", false)
	final := wait(styled+`window.runs===1 && !!document.querySelector("#b")`, false)
	if a == final {
		t.Fatal("final shell reused")
	}
	if value, err := final.page.EvalContext(ctx, `(()=>{document.querySelector("#b").click();return window.clicked===true})()`); err != nil || value != true {
		t.Fatal(value, err)
	}
	mygo.RunOnMain(func() {
		if p.html.stats.opened != 2 || p.html.maxAlive.Load() != 1 || p.html.startingHeight(p.html.liveKey) < 320 {
			t.Error("cache or lifecycle", p.html.stats, p.html.height)
		}
	})
}
