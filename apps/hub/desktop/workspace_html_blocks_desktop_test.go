// INPUT: Product TranscriptService pages of replies with html blocks, the actual NativePage renderer and transcriptHTML worker, a recording fake htmlPreviewOpener and headless frames
// OUTPUT: Static card, single live preview with ordered close-before-open, snapshots, Stop, source view and copy, invalid/streaming/unclosed fallbacks, open failure, window without opener, session change, trace raw text, light/dark frames and a source guard against Go bindings and other schemes
// POS: [L7 Hub UI tests] HTML blocks in the Message Stream without a model, process, OS window or WebView; the real WebView is the opt-in spike's
//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const htmlFixture = `<!doctype html><html><head><title>计数器演示</title><style>button{font-size:16px}</style></head>` +
	`<body><button id="b">点我</button><span id="n">0</span><script>b.onclick=()=>n.textContent=+n.textContent+1</script></body></html>`

const htmlLabel = "attempt/reply#2"

func htmlReply(sources ...string) string {
	var b strings.Builder
	b.WriteString("页面如下：\n\n")
	for _, source := range sources {
		b.WriteString("```html\n" + source + "\n```\n\n")
	}
	return b.String()
}

// fakeHTMLPreviews records every open and close in order and how many pages
// were alive at once; it never creates a WebView.
type fakeHTMLPreviews struct {
	mu        sync.Mutex
	events    []string
	documents []string
	alive     int
	maxAlive  int
	height    float64
	fail      error
}

type fakeHTMLPage struct {
	owner  *fakeHTMLPreviews
	id     int
	closed bool
}

func (f *fakeHTMLPreviews) open(document string) (htmlPreviewPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return nil, f.fail
	}
	f.documents = append(f.documents, document)
	f.alive++
	f.maxAlive = max(f.maxAlive, f.alive)
	page := &fakeHTMLPage{owner: f, id: len(f.documents)}
	f.events = append(f.events, fmt.Sprintf("open %d", page.id))
	return page, nil
}

func (f *fakeHTMLPreviews) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.events...)
}

// A typed nil web view: the frame places it like a real one and the tester
// reports it under the pointer, but there is no page behind it.
func (p *fakeHTMLPage) view() ui.NativeWebView { return (*mygo.WebView)(nil) }

func (p *fakeHTMLPage) contentHeight(context.Context) (float64, error) {
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	return p.owner.height, nil
}

func (p *fakeHTMLPage) snapshot() ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 1200, int(2*p.owner.height)))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 0x4a, 0x90, 0xe2, 0xff
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	return buf.Bytes(), err
}

func (p *fakeHTMLPage) close() {
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	if !p.closed {
		p.closed = true
		p.owner.alive--
		p.owner.events = append(p.owner.events, fmt.Sprintf("close %d", p.id))
	}
}

func htmlPage(t *testing.T, reply string, streaming bool, width, height int) (*NativePage, *ui.Tester, *fakeHTMLPreviews) {
	t.Helper()
	p, tester := tablePage(t, reply, streaming, width, height)
	fake := &fakeHTMLPreviews{height: 180}
	p.html.open = fake.open
	t.Cleanup(p.html.close)
	tester.Frame()
	return p, tester, fake
}

// settleHTML runs frames, which apply the worker's results, until cond holds.
func settleHTML(t *testing.T, tester *ui.Tester, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		tester.Frame()
		if cond() {
			return
		}
	}
	t.Fatal("timed out waiting for", what, tester.Texts())
}

func saveHTMLScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_HTML_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceHTMLBlockShowsAStaticCardUntilRun(t *testing.T) {
	p, tester, fake := htmlPage(t, htmlReply(htmlFixture), false, 1240, 900)
	if _, ok := tester.Find("HTML block " + htmlLabel); !ok {
		t.Fatal("html card missing", tester.Texts())
	}
	for _, text := range []string{"计数器演示", "运行预览", "查看源码", "复制源码", htmlSize(len(htmlFixture) + 1)} {
		if !tester.HasText(text) {
			t.Fatal("card text missing", text, tester.Texts())
		}
	}
	if tester.HasText("点我") || tester.HasText("<button") || tester.HasText("HTML 页面无效") || tester.HasText(htmlPreviewNotice) {
		t.Fatal("a card must neither run nor dump its source before asked", tester.Texts())
	}
	if len(fake.log()) != 0 || p.html.state != htmlIdle {
		t.Fatal("drawing a card opened a preview", fake.log())
	}
	requireSettingsHelp(t, tester, "Run HTML preview "+htmlLabel, htmlPreviewNotice)
	saveHTMLScreenshot(t, tester, "html-card-light.png")
	tester.SetDark(true)
	tester.Frame()
	saveHTMLScreenshot(t, tester, "html-card-dark.png")
	if p.html.parses != 1 {
		t.Fatal("one block text parsed more than once across frames", p.html.parses)
	}
	// The product projection keeps the original text; only the view draws a card.
	found := false
	for _, b := range p.transcriptBlocks {
		found = found || strings.Contains(b.Text, "```html\n"+htmlFixture)
	}
	if !found {
		t.Fatal("transcript projection lost the original html text")
	}
	// Trace details and exports keep their own options without the hook.
	if p.trace.markdown == nil || p.trace.markdown.Code["html"] != nil {
		t.Fatal("trace details must keep html blocks as original text")
	}
}

func TestWorkspaceHTMLBlockRunsOneLivePreviewAtATime(t *testing.T) {
	second := strings.Replace(htmlFixture, "计数器演示", "第二个页面", 1)
	p, tester, fake := htmlPage(t, htmlReply(htmlFixture, second), false, 1240, 1400)
	var labels []string
	for _, text := range tester.Texts() {
		if strings.HasPrefix(text, "Run HTML preview ") {
			labels = append(labels, strings.TrimPrefix(text, "Run HTML preview "))
		}
	}
	if len(labels) != 2 {
		t.Fatal("two run buttons expected", tester.Texts())
	}
	first, other := labels[0], labels[1]

	if err := tester.Click("Run HTML preview " + first); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "first live", func() bool { return tester.HasText("Stop HTML preview "+first) && p.html.state == htmlLive })
	// The block's text runs to its closing fence, newline included.
	if docs := fake.documents; len(docs) != 1 || docs[0] != product.HTMLPreviewDocument(htmlFixture+"\n") {
		t.Fatal("the preview must load exactly the offline document of its block", docs)
	}
	settleHTML(t, tester, "content height", func() bool { return p.html.height == 180 })
	live, ok := tester.Find("HTML live " + first)
	if !ok || live.H < 179 || live.H > 183 {
		t.Fatal("live page not placed at its content height", live, ok)
	}
	if tester.WebViewAt(live.X+live.W/2, live.Y+live.H/2) == nil {
		t.Fatal("the live web view does not take the pointer where it shows")
	}
	saveHTMLScreenshot(t, tester, "html-live-hole.png")

	// Running the other block captures and closes the first before opening.
	if err := tester.Click("Run HTML preview " + other); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "second live", func() bool {
		return p.html.state == htmlLive && p.html.height == 180 && p.html.liveKey.block != 0 &&
			tester.HasText("Stop HTML preview "+other) && tester.HasText("HTML snapshot "+first)
	})
	if got := strings.Join(fake.log(), ","); got != "open 1,close 1,open 2" || fake.maxAlive != 1 {
		t.Fatalf("lifecycle %s, at most %d alive: want close before open and one at a time", got, fake.maxAlive)
	}
	if _, ok := tester.Find("HTML live " + first); ok {
		t.Fatal("the first block still shows a live page")
	}
	snap := p.html.snapshots[p.html.liveKeyFor(first)]
	if snap == nil {
		t.Fatal("no snapshot kept for the stopped page")
	}
	if w, h := snap.bitmap.Size(); w != 600 || h != 180 || snap.height != 180 {
		t.Fatalf("snapshot %dx%d for %v DIP: want it kept at one pixel per DIP", w, h, snap.height)
	}
	if !tester.HasText("运行预览") || !tester.HasText("停止预览") {
		t.Fatal("one card runs, the other offers to run again", tester.Texts())
	}

	// Stop leaves no live page; both keep their snapshots.
	if err := tester.Click("Stop HTML preview " + other); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "stopped", func() bool { return tester.HasText("HTML snapshot "+other) && len(fake.log()) == 4 })
	if fake.alive != 0 || p.html.state != htmlIdle || p.html.maxAlive.Load() != 1 || p.html.alive.Load() != 0 {
		t.Fatal("stop left a page alive", fake.log(), p.html.maxAlive.Load())
	}
	saveHTMLScreenshot(t, tester, "html-snapshots.png")
}

// liveKeyFor finds the key of a block by its label, for tests.
func (t *transcriptHTML) liveKeyFor(label string) htmlBlockKey {
	for key := range t.views {
		if fmt.Sprintf("%s#%d", key.row, key.block) == label {
			return key
		}
	}
	return htmlBlockKey{}
}

func TestWorkspaceHTMLBlockSourceViewAndCopy(t *testing.T) {
	_, tester, fake := htmlPage(t, htmlReply(htmlFixture), false, 1240, 900)
	if err := tester.Click("HTML source toggle " + htmlLabel); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("隐藏源码") || !strings.Contains(strings.Join(tester.Texts(), "\n"), "<button id=\"b\">点我</button>") {
		t.Fatal("source view does not show the original text", tester.Texts())
	}
	saveHTMLScreenshot(t, tester, "html-source.png")
	if err := tester.Click("Copy HTML source " + htmlLabel); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tester.Clipboard() != htmlFixture+"\n" || !tester.HasText("已复制") {
		t.Fatal("copy must put the exact source on the clipboard", tester.Clipboard())
	}
	tester.Advance(htmlCopiedFor + time.Millisecond)
	tester.Frame()
	if tester.HasText("已复制") {
		t.Fatal("copy feedback did not end")
	}
	if len(fake.log()) != 0 {
		t.Fatal("viewing or copying the source ran it", fake.log())
	}
}

func TestWorkspaceHTMLBlockFallbacks(t *testing.T) {
	// Empty and oversized blocks show their text with a reason, never a card.
	_, tester, _ := htmlPage(t, "看：\n\n```html\n   \n```\n", false, 1240, 900)
	if !tester.HasText("HTML 页面无效：页面为空") || tester.HasText("运行预览") {
		t.Fatal("empty block must fall back to its text", tester.Texts())
	}
	big := "<p>" + strings.Repeat("长", product.HTMLMaxBytes/3+10) + "</p>"
	_, tester, _ = htmlPage(t, htmlReply(big), false, 1240, 900)
	if !tester.HasText(fmt.Sprintf("HTML 页面无效：页面超过 %d KiB", product.HTMLMaxBytes>>10)) {
		t.Fatal("oversized block must fall back with its reason", tester.Texts())
	}
	// While the reply streams, an open block is a placeholder.
	_, tester, _ = htmlPage(t, "页面：\n\n```html\n<!doctype html><title>半", true, 1240, 900)
	tester.Advance(2 * time.Second)
	tester.Frame()
	if !tester.HasText("正在生成 HTML 页面…") || tester.HasText("代码块未闭合") {
		t.Fatal("streaming block must show the placeholder", tester.Texts())
	}
	// A finished reply that ended inside the block keeps its text.
	_, tester, _ = htmlPage(t, "页面：\n\n```html\n<!doctype html><title>半", false, 1240, 900)
	tester.Advance(2 * time.Second)
	tester.Frame()
	if !tester.HasText("HTML 页面无效：代码块未闭合") {
		t.Fatal("unclosed block of a finished reply must say so", tester.Texts())
	}
}

func TestWorkspaceHTMLBlockOpenFailureAndNoWindow(t *testing.T) {
	p, tester, fake := htmlPage(t, htmlReply(htmlFixture), false, 1240, 900)
	fake.fail = errors.New("断网规则编译失败")
	if err := tester.Click("Run HTML preview " + htmlLabel); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "failure", func() bool { return tester.HasText("HTML 预览暂不可用：断网规则编译失败") })
	if p.html.state != htmlFailed || p.html.alive.Load() != 0 {
		t.Fatal("a failed open must leave nothing alive", p.html.state)
	}
	// It can be tried again once the cause is gone.
	fake.mu.Lock()
	fake.fail = nil
	fake.mu.Unlock()
	if err := tester.Click("Run HTML preview " + htmlLabel); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "retry", func() bool { return p.html.state == htmlLive })

	// A page without a window has no opener: the button is there but does nothing.
	q, other := tablePage(t, htmlReply(htmlFixture), false, 1240, 900)
	if q.html.open != nil {
		t.Fatal("a page outside a window must not have an opener")
	}
	if err := other.Click("Run HTML preview " + htmlLabel); err == nil {
		other.Frame()
	}
	if q.html.state != htmlIdle || q.html.running {
		t.Fatal("running without a window started a worker")
	}
}

func TestWorkspaceHTMLBlockStopsWhenTheSessionChanges(t *testing.T) {
	p, tester, fake := htmlPage(t, htmlReply(htmlFixture), false, 1240, 900)
	if err := tester.Click("Run HTML preview " + htmlLabel); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "live", func() bool { return p.html.state == htmlLive })
	p.selected = "another-session"
	settleHTML(t, tester, "stopped", func() bool { return len(fake.log()) == 2 })
	if p.html.state != htmlIdle || fake.alive != 0 {
		t.Fatal("a preview of a session no longer shown kept running", fake.log())
	}
}

func TestWorkspaceHTMLBlockWindowCloseEndsTheWorker(t *testing.T) {
	p, tester, fake := htmlPage(t, htmlReply(htmlFixture), false, 1240, 900)
	if err := tester.Click("Run HTML preview " + htmlLabel); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "live", func() bool { return p.html.state == htmlLive })
	p.html.close()
	select {
	case <-p.html.done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not end with the window")
	}
	if got := fake.log(); len(got) != 2 || got[1] != "close 1" || fake.alive != 0 {
		t.Fatal("closing the window must close the live page", got)
	}
	// Requests after close are ignored.
	p.html.activate(p.html.liveKeyFor(htmlLabel), htmlFixture+"\n")
	time.Sleep(50 * time.Millisecond)
	if len(fake.log()) != 2 {
		t.Fatal("a closed window opened a preview", fake.log())
	}
}

func TestHTMLSnapshotBitmapKeepsOnePixelPerDIP(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x % 2 * 255), G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	bitmap, size := htmlSnapshotBitmap(buf.Bytes(), 100)
	if bitmap == nil {
		t.Fatal("no bitmap")
	}
	if w, h := bitmap.Size(); w != 200 || h != 100 || size != 200*100*4*2 {
		t.Fatalf("bitmap %dx%d (%d bytes): want 200x100", w, h, size)
	}
	if b, _ := htmlSnapshotBitmap(nil, 100); b != nil {
		t.Fatal("an empty capture (a page scrolled out of view) must give no snapshot")
	}
}

// Untrusted preview pages are refused by MyGo whatever they call; this keeps
// Alva from ever giving pages anything to call or another scheme to reach.
func TestHubDesktopBindsNothingForPages(t *testing.T) {
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(data)
		if strings.Contains(text, "mygo.Bind(") || strings.Contains(text, "mygo.NewEvent[") {
			t.Errorf("%s exposes Go to web pages", path)
		}
		if (strings.Contains(text, "Protocol.Handle(") || strings.Contains(text, "Protocol.HandleFunc(")) && filepath.Base(path) != "html_preview_host_desktop.go" {
			t.Errorf("%s registers a URL scheme pages could reach", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInlineVisualPresentsOnceAndCanStop(t *testing.T) {
	reply := strings.Replace(htmlReply(htmlFixture), "```html", "```alva-visual", 1)
	p, tester, fake := htmlPage(t, reply, false, 1240, 900)
	settleHTML(t, tester, "automatic HTML visual", func() bool { return p.html.state == htmlLive && len(fake.log()) == 1 })
	block, ok := tester.Find("HTML block " + htmlLabel)
	page, visible := tester.Find("HTML live " + htmlLabel)
	if !ok || !visible || block != page || tester.HasText("HTML actions "+htmlLabel) || tester.HasText("计数器演示") {
		t.Fatalf("visual must fill the reply block without a file header, inset or toolbar: block=%+v page=%+v", block, page)
	}
	choose := func(action string) {
		t.Helper()
		if err := tester.Click("Message actions " + p.html.liveKey.row); err != nil {
			t.Fatal(err)
		}
		if err := tester.ChooseMenuItem(action); err != nil {
			t.Fatal(err)
		}
	}
	choose("复制源码")
	if tester.Clipboard() != htmlFixture+"\n" {
		t.Fatal("visual menu did not copy the source")
	}
	choose("查看源码")
	choose("隐藏源码")
	choose("停止预览")
	settleHTML(t, tester, "stopped", func() bool { return p.html.alive.Load() == 0 })
	for range 5 {
		tester.Frame()
	}
	if p.html.state != htmlIdle || len(fake.log()) != 2 {
		t.Fatal("stopped visual restarted", fake.log())
	}
	if err := tester.Click("Run HTML preview " + htmlLabel); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "explicit restart", func() bool { return p.html.state == htmlLive })
}

func TestInlineVisualFileRetryAndStreaming(t *testing.T) {
	reply := strings.Replace(htmlReply("design.html"), "```html", "```alva-visual", 1)
	p, tester, fake := htmlPage(t, reply, false, 1240, 900)
	settleHTML(t, tester, "missing file", func() bool { return p.html.state == htmlFailed })
	if len(fake.log()) != 0 {
		t.Fatal("missing file opened a page")
	}
	if err := os.WriteFile(filepath.Join(p.detail.Session.Workspace, "design.html"), []byte(htmlFixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Run HTML preview " + htmlLabel); err != nil {
		t.Fatal(err)
	}
	settleHTML(t, tester, "retried file", func() bool { return p.html.state == htmlLive })
	if !strings.Contains(fake.documents[0], htmlFixture) {
		t.Fatal("wrong HTML bytes")
	}
	if err := tester.Click("Message actions " + p.html.liveKey.row); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("复制路径"); err != nil {
		t.Fatal(err)
	}
	if tester.Clipboard() != "design.html" {
		t.Fatalf("copied %q", tester.Clipboard())
	}
	q, stream, unopened := htmlPage(t, reply, true, 1240, 900)
	stream.Frame()
	if q.html.state != htmlIdle || len(unopened.log()) != 0 {
		t.Fatal("streaming page ran")
	}
}

func TestInlineVisualDisableCancelsPendingFile(t *testing.T) {
	p, tester := tablePage(t, "页面如下：\n\n```alva-visual\ncomparison.html\n```", false, 1240, 900)
	fake := &fakeHTMLPreviews{height: 180}
	p.html.open = fake.open
	t.Cleanup(p.html.close)
	entered, exited := make(chan struct{}), make(chan struct{})
	p.html.readFile = func(ctx context.Context, session, branch, path string) (product.HTMLBlock, error) {
		close(entered)
		<-ctx.Done()
		close(exited)
		return product.HTMLBlock{}, ctx.Err()
	}
	tester.Frame()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("read did not start")
	}
	p.SetMiddlePluginEnabled("middle.html", false)
	tester.Frame()
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("disabled visual kept reading")
	}
	if len(fake.log()) != 0 || p.html.state != htmlIdle {
		t.Fatal("disabled preview opened", fake.log())
	}
}

func TestInlineVisualSwitchKeepsReadingPosition(t *testing.T) {
	// The preceding text makes both layouts scrollable, even with a short page.
	reply := strings.Repeat("上一段。\n\n", 12) + strings.Replace(htmlReply(htmlFixture), "```html", "```alva-visual", 1)
	p, tester, fake := htmlPage(t, reply, false, 1000, 720)
	settleHTML(t, tester, "measured visual", func() bool { return p.html.height == 180 })
	p.chat.ScrollToEnd()
	tester.Frame()
	var label string
	for _, candidate := range tester.Texts() {
		if strings.HasPrefix(candidate, "HTML live ") {
			label = candidate
			break
		}
	}
	start, ok := tester.Find(label)
	if !ok || label == "" {
		t.Fatal("missing live page")
	}
	for _, height := range []float64{280, 180, 280, 180} {
		fake.mu.Lock()
		fake.height = height
		fake.mu.Unlock()
		settleHTML(t, tester, "changed content height", func() bool { return p.html.height == float32(height) })
		tester.Frame()
		live, ok := tester.Find(label)
		if !ok || live.Y != start.Y || live.W != start.W || len(fake.log()) != 1 {
			t.Fatalf("switch moved or reopened the page: before=%+v after=%+v opens=%v", start, live, fake.log())
		}
	}
}
