//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const (
	htmlPreviewMinHeight     = 64
	htmlPreviewMaxHeight     = 1600
	htmlPreviewInitialHeight = 240
	htmlPreviewPollEvery     = 250 * time.Millisecond
	htmlPreviewEvalTimeout   = 2 * time.Second
	htmlParseEntries         = 32
	htmlViewEntries          = 256
	htmlSnapshotEntries      = 6
	htmlSnapshotBytes        = 24 << 20
	htmlCopiedFor            = 1500 * time.Millisecond
	// htmlPreviewNotice explains the preview sandbox on its Run action.
	htmlPreviewNotice = "页面在隔离的离线环境中运行：不能联网，不能读取你的文件，也不能调用 Alva。"
)

// htmlBlockKey names one HTML block within one message of one session.
type htmlBlockKey struct {
	session, branch, child, row string
	block                       int
}

// htmlBlockView survives virtual-list recycling.
type htmlBlockView struct {
	offered  bool // An automatic presentation is offered only once per mounted message identity.
	source   bool
	copiedAt time.Time
}

type htmlParsed struct {
	block product.HTMLBlock
	err   error
	used  uint64
}

// htmlSnapshot is what a page showed when it stopped being the live one.
type htmlSnapshot struct {
	bitmap *ui.Bitmap
	height float32
	bytes  int
	used   uint64
}

type htmlLiveState uint8

const (
	htmlIdle     htmlLiveState = iota
	htmlStarting               // asked the worker to open it
	htmlLive                   // its page exists and shows in place
	htmlFailed                 // the last open failed; problem says why
)

// htmlLiveStats are the facts the spike and tests read: how many pages were
// opened and closed and the last open/close/first-height timings.
type htmlLiveStats struct {
	opened, closed      int
	lastOpen, lastClose time.Duration
	lastFirstHeight     time.Duration
	lastFirstValue      float64
	// captured and missed count stopped pages with and without a snapshot:
	// a page scrolled out of view captures as an empty image.
	captured, missed int
}

// htmlPreviewRequest asks the worker to make key the live page, or, with an
// empty document, to have none.
type htmlPreviewRequest struct {
	stream   *visualStream
	epoch    uint64
	key      htmlBlockKey
	document string
	ctx      context.Context
	read     func(context.Context) (product.HTMLBlock, error)
	waitDone <-chan struct{}
}

// transcriptHTML belongs to one window. Everything but the worker's own
// fields runs on the UI thread.
type transcriptHTML struct {
	heights        map[htmlBlockKey]visualHeight
	stream         *visualStream
	streamingReply func(htmlBlockKey) bool
	offer          string
	stage          func(*ui.Context, htmlBlockKey, string)
	readFile       func(context.Context, string, string, string) (product.HTMLBlock, error)
	latestReply    func(htmlBlockKey) bool
	holdPlace      func()
	cancelRead     context.CancelFunc
	branch, child  string
	open           htmlPreviewOpener // nil: this window cannot run previews
	dispatch       func(func())      // to the UI thread

	parsed    map[string]*htmlParsed
	views     map[htmlBlockKey]*htmlBlockView
	viewOrder []htmlBlockKey
	snapshots map[htmlBlockKey]*htmlSnapshot
	snapBytes int
	clock     uint64
	parses    int

	// The live preview as the UI sees it.
	state   htmlLiveState
	liveKey htmlBlockKey
	page    htmlPreviewPage
	visual  *product.HTMLBlock // Source for inline visuals, Title for workspace file references.
	height  float32
	problem string
	epoch   uint64
	stats   htmlLiveStats

	// The message being built; set only around that call.
	session, row, text string
	streaming          bool

	// Worker: one goroutine at most, taking the latest request. alive and
	// maxAlive count the worker's own pages, the ground truth for "one".
	beforeOpen  func() <-chan struct{}
	alive       atomic.Int64
	maxAlive    atomic.Int64
	mu          sync.Mutex
	pending     *htmlPreviewRequest
	stopWaiters []chan struct{}
	wake        chan struct{}
	running     bool
	shutdown    bool
	shutdownCh  chan struct{}
	done        chan struct{}
}

func newTranscriptHTML(dispatch func(func())) *transcriptHTML {
	return &transcriptHTML{dispatch: dispatch, parsed: make(map[string]*htmlParsed), views: make(map[htmlBlockKey]*htmlBlockView), snapshots: make(map[htmlBlockKey]*htmlSnapshot), wake: make(chan struct{}, 1), shutdownCh: make(chan struct{})}
}

// scope binds the HTML hook to one message for the duration of build.
func (t *transcriptHTML) scope(session, row, text string, streaming bool, build func()) {
	if t == nil {
		build()
		return
	}
	restore := t.bindScope(MiddleDocumentScope{SessionID: session, RowID: row, Text: text, Streaming: streaming})
	defer restore()
	build()
}

func (t *transcriptHTML) bindScope(scope MiddleDocumentScope) func() {
	session, row, text, streaming := scope.SessionID, scope.RowID, scope.Text, scope.Streaming
	previousBranch, previousChild := t.branch, t.child
	t.branch, t.child = scope.BranchID, scope.ChildID
	previousSession, previousRow, previousText, previousStreaming := t.session, t.row, t.text, t.streaming
	t.session, t.row, t.text, t.streaming = session, row, text, streaming
	return func() {
		t.branch, t.child = previousBranch, previousChild
		t.session, t.row, t.text, t.streaming = previousSession, previousRow, previousText, previousStreaming
	}
}

func (p *NativePage) isLatestVisualReply(key htmlBlockKey) bool {
	return p.visualReplyStatus(key, product.BlockStatusCompleted)
}
func (p *NativePage) visualReplyStatus(key htmlBlockKey, status product.BlockStatus) bool {
	if p.pane == miniappStagePane {
		return false
	}
	binding := p.transcriptBinding()
	if p.transcript.MoreAfter() || binding.session != key.session || binding.branch != key.branch || key.child != "" {
		return false
	}
	b, ok := p.transcriptBlocks[key.row]
	if !ok || b.Kind != product.BlockKindReply || b.Status != status || b.Truncated {
		return false
	}
	// Reading older history must not steal a running preview from the current turn.
	for i := len(p.model.Messages) - 1; i >= 0; i-- {
		row := p.model.Messages[i]
		block := p.transcriptBlocks[row.ID]
		if block.Kind == product.BlockKindUser || block.Kind == product.BlockKindReply {
			return row.ID == key.row
		}
	}
	return false
}

// follow stops the live preview once the window shows another session, so a
// page nobody can see does not keep running.
func (t *transcriptHTML) follow(session, branch string) {
	if t != nil && (t.state == htmlStarting || t.state == htmlLive) && (t.liveKey.session != session || t.liveKey.branch != branch) {
		t.stop()
	}
}

func (t *transcriptHTML) parse(code string) *htmlParsed {
	t.clock++
	if e, ok := t.parsed[code]; ok {
		e.used = t.clock
		return e
	}
	t.parses++
	if len(t.parsed) >= htmlParseEntries {
		var oldest string
		stamp := uint64(math.MaxUint64)
		for k, e := range t.parsed {
			if e.used < stamp {
				oldest, stamp = k, e.used
			}
		}
		delete(t.parsed, oldest)
	}
	block, err := product.ParseHTMLBlock(code)
	e := &htmlParsed{block: block, err: err, used: t.clock}
	t.parsed[code] = e
	return e
}

func (t *transcriptHTML) view(key htmlBlockKey) *htmlBlockView {
	if v, ok := t.views[key]; ok {
		return v
	}
	if len(t.viewOrder) >= htmlViewEntries {
		delete(t.views, t.viewOrder[0])
		t.viewOrder = t.viewOrder[1:]
	}
	v := &htmlBlockView{}
	t.views[key] = v
	t.viewOrder = append(t.viewOrder, key)
	return v
}

// render is the Markdown "html" code-block hook.
func (t *transcriptHTML) render(c *ui.Context, block *markdown.CodeBlockView) {
	label := fmt.Sprintf("%s#%d", t.row, block.Index)
	visual := block.Language == "alva-visual"
	key := htmlBlockKey{session: t.session, branch: t.branch, child: t.child, row: t.row, block: block.Index}
	if visual && t.streaming && t.renderStream(c, key, block.Code(), label) {
		return
	}
	if block.Open {
		if t.streaming || !blocks.UnclosedAtEnd(block.Code(), t.text, block.Language) {
			htmlPlaceholder(c, label, visual)
			return
		}
		htmlInvalid(c, block, label, "代码块未闭合")
		return
	}
	if visual && t.streaming {
		htmlPlaceholder(c, label, visual)
		return
	}
	if visual && t.child != "" {
		markdown.DefaultCodeBlock(c, block)
		return
	}

	source := block.Code()
	file := ""
	var value product.HTMLBlock
	if trimmed := strings.TrimSpace(source); visual && trimmed != "" && !strings.HasPrefix(trimmed, "<") {
		file = trimmed
		value.Title = file
	} else {
		e := t.parse(source)
		if e.err != nil {
			if t.streaming {
				htmlPlaceholder(c, label, visual)
				return
			}
			htmlInvalid(c, block, label, e.err.Error())
			return
		}
		value = e.block
	}
	v := t.view(key)
	dark := c.Theme().Dark
	run := func() {
		if visual && file == "" {
			css := visualLight
			if dark {
				css = visualDark
			}
			doc := strings.Replace(product.HTMLPreviewDocument(value.Source), "</head>", css+"</head>", 1)
			t.startPreview(key, htmlPreviewRequest{document: doc})
		} else if file == "" {
			t.activate(key, value.Source)
		} else {
			t.activateFile(key, file)
		}
		if visual && t.liveKey == key && t.state == htmlStarting {
			t.visual = &value
		}
	}
	if visual && !v.offered && t.open != nil && t.latestReply != nil && t.latestReply(key) {
		v.offered = true
		if t.stream != nil || t.state == htmlIdle || t.liveKey.row != key.row || t.liveKey.session != key.session {
			run()
		}
	}
	t.card(c, block, value, key, v, label, file, run)
}

func (t *transcriptHTML) card(c *ui.Context, block *markdown.CodeBlockView, value product.HTMLBlock, key htmlBlockKey, v *htmlBlockView, label, file string, run func()) {
	th := c.Theme()
	live := t.liveKey == key && t.state != htmlIdle
	visual := block.Language == "alva-visual"
	running := live && (t.state == htmlStarting || t.state == htmlLive)
	container := ui.Column(c).Label("HTML block " + label).AlignSelf(ui.Stretch).FillWidth().MinWidth(0).Gap(theme.Space2)
	if !visual {
		container.Padding(theme.Space3).Radius(12).Border(1, th.Border)
	}
	// Keep the footprint even after the much larger bitmap was evicted.
	if visual && !running && t.snapshots[key] == nil {
		if h, ok := t.heights[key]; ok {
			container.MinHeight(h.height).Justify(ui.Center)
		}
	}
	container.Children(func() {
		if !visual || (!running && t.snapshots[key] == nil) {
			title := value.Title
			if title == "" {
				title = "HTML 页面"
			}
			ui.Row(c).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				kit.Icon(c, icon.Globe, kit.IconProps{})
				ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(th.Text).SingleLine().MinWidth(0).Shrink(1)
				if file == "" {
					ui.Text(c, htmlSize(value.Bytes)).FontSize(workspaceFontCaption).TextColor(th.TextMuted).SingleLine().Shrink(0)
				}
			})
		}
		switch {
		case live && t.state == htmlLive && t.page != nil:
			page := ui.WebView(c.Key("html-live"), t.page.view()).Label("HTML live " + label).AlignSelf(ui.Stretch).FillWidth().Height(t.height)
			if !visual {
				page.Radius(theme.RadiusCtrl).Border(1, th.Border)
			}
			if t.height >= htmlPreviewMaxHeight {
				htmlCaption(c, "HTML clipped "+label, fmt.Sprintf("页面高于 %d 像素，只显示上部。", htmlPreviewMaxHeight))
			}
		case live && t.state == htmlStarting:
			placeholder := ui.Column(c).Label("HTML starting " + label).AlignSelf(ui.Stretch).FillWidth().Height(t.startingHeight(key))
			if visual {
				break
			}
			placeholder.Radius(theme.RadiusCtrl).Background(workspacePalette(c).subtle).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "正在启动预览…").FontSize(workspaceFontCaption).TextColor(th.TextMuted)
			})
		default:
			if snap := t.snapshots[key]; snap != nil {
				t.clock++
				snap.used = t.clock
				ui.Column(c).Label("HTML snapshot " + label).AlignSelf(ui.Stretch).FillWidth().Gap(theme.Space1).Children(func() {
					// One pixel per DIP: the page as wide as it ran, from the left.
					width, _ := snap.bitmap.Size()
					image := ui.Image(c.Key("html-snapshot"), snap.bitmap).AlignSelf(ui.Start).Width(float32(width)).MaxWidthPercent(100).Height(snap.height).Fit(ui.Contain)
					if !visual {
						image.Radius(theme.RadiusCtrl).Border(1, th.Border)
					}
					htmlCaption(c, "HTML snapshot note "+label, "已停止 · 截图")
				})
			}
		}
		if visual && live && t.state == htmlLive && t.offer != "" && t.stage != nil && t.latestReply != nil && t.latestReply(key) {
			t.stage(c, key, t.offer)
		}
		if live && t.state == htmlFailed {
			htmlCaption(c, "HTML problem "+label, "HTML 预览暂不可用："+t.problem)
		}
		if !visual || !running {
			ui.Row(c).Label("HTML actions " + label).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				if running {
					kit.Button(c, "停止预览", kit.ButtonProps{Kind: kit.Ghost, Icon: icon.Pause, Key: "html-stop", OnClick: t.stop}).Label("Stop HTML preview " + label)
				} else {
					kit.Button(c, "运行预览", kit.ButtonProps{Kind: kit.Ghost, Icon: icon.Play, Key: "html-run", Disabled: t.open == nil,
						Tooltip: map[bool]string{true: "此窗口不能运行预览", false: htmlPreviewNotice}[t.open == nil],
						OnClick: run}).Label("Run HTML preview " + label)
				}
				if file == "" {
					toggle := "查看源码"
					if v.source {
						toggle = "隐藏源码"
					}
					kit.Button(c, toggle, kit.ButtonProps{Kind: kit.Ghost, Icon: icon.Code, Key: "html-source", OnClick: func() { v.source = !v.source }}).
						Label("HTML source toggle " + label)
				}
				copyText, copyIcon := "复制源码", icon.Copy
				copyValue := value.Source
				if file != "" {
					copyText, copyValue = "复制路径", file
				}
				if left := htmlCopiedFor - c.Now().Sub(v.copiedAt); !v.copiedAt.IsZero() && left > 0 {
					copyText, copyIcon = "已复制", icon.Check
					c.After(left)
				}
				kit.Button(c, copyText, kit.ButtonProps{Kind: kit.Ghost, Icon: copyIcon, Key: "html-copy", OnClick: func() {
					c.WriteClipboard(copyValue)
					c.Announce("已复制")
					v.copiedAt = c.Now()
				}}).Label("Copy HTML source " + label)
			})
		}
		if file == "" && v.source {
			markdown.DefaultCodeBlock(c, block)
		}
	})
}

// replyMenu puts the live visual's controls in its own reply's existing overflow menu.
func (t *transcriptHTML) replyMenu(c *ui.Context, m *ui.Menu, binding workspaceTranscriptBinding, row string) {
	if t == nil || t.visual == nil || (t.state != htmlStarting && t.state != htmlLive) {
		return
	}
	key := t.liveKey
	if key.session != binding.session || key.branch != binding.branch || key.child != binding.child || key.row != row {
		return
	}
	value := t.visual
	// A delayed menu choice belongs to the preview that opened the menu.
	id := fmt.Sprintf("html-preview-%d/", t.epoch)
	m.Separator()
	if m.Item("停止预览").ID(id + "stop").Chosen() {
		t.stop()
		return
	}
	label, content := "复制路径", value.Title
	if value.Source != "" {
		label, content = "复制源码", value.Source
		v := t.view(key)
		toggle := "查看源码"
		if v.source {
			toggle = "隐藏源码"
		}
		if m.Item(toggle).ID(id + toggle).Chosen() {
			v.source = !v.source
		}
	}
	if m.Item(label).ID(id + "copy").Chosen() {
		c.WriteClipboard(content)
		c.Announce("已复制")
	}
}

func (t *transcriptHTML) startingHeight(key htmlBlockKey) float32 {
	if v, ok := t.heights[key]; ok {
		t.rememberHeight(key, v.height)
		return v.height
	}
	if snap := t.snapshots[key]; snap != nil {
		return snap.height
	}
	return htmlPreviewInitialHeight
}

// activate makes key the window's only live preview. The current one, if
// any, is captured and closed by the worker before the new one opens.
func (t *transcriptHTML) activate(key htmlBlockKey, source string) {
	t.startPreview(key, htmlPreviewRequest{document: product.HTMLPreviewDocument(source)})
}

func (t *transcriptHTML) activateFile(key htmlBlockKey, name string) {
	if t.readFile == nil || t.open == nil {
		return
	}
	t.startPreview(key, htmlPreviewRequest{read: func(ctx context.Context) (product.HTMLBlock, error) {
		return t.readFile(ctx, key.session, key.branch, name)
	}})
}

func (t *transcriptHTML) startPreview(key htmlBlockKey, req htmlPreviewRequest) {
	if t.open == nil {
		return
	}
	t.cancelFileRead()
	if req.read != nil {
		req.ctx, t.cancelRead = context.WithCancel(context.Background())
	}
	t.offer = ""
	t.epoch++
	t.stream = req.stream
	t.liveKey, t.state, t.problem, t.page = key, htmlStarting, "", nil
	t.visual = nil
	t.height = t.startingHeight(key)
	if t.beforeOpen != nil {
		req.waitDone = t.beforeOpen()
	}
	req.epoch, req.key = t.epoch, key
	t.request(req)
}

func (t *transcriptHTML) cancelFileRead() {
	if t.cancelRead != nil {
		t.cancelRead()
		t.cancelRead = nil
	}
}

// stop leaves no live preview; the last one keeps its snapshot.
func (t *transcriptHTML) stop() {
	_ = t.stopWithDone()
}

// stopWithDone stops any live preview and returns a channel closed once the
// worker has retired and closed its current WebView (or nil if no worker runs).
func (t *transcriptHTML) stopWithDone() <-chan struct{} {
	if t == nil {
		return nil
	}
	t.cancelFileRead()
	t.stream = nil
	if t.state == htmlIdle {
		t.mu.Lock()
		running := t.running && !t.shutdown
		if !running {
			t.mu.Unlock()
			return nil
		}
		done := make(chan struct{})
		t.stopWaiters = append(t.stopWaiters, done)
		t.mu.Unlock()
		select {
		case t.wake <- struct{}{}:
		default:
		}
		return done
	}
	t.offer = ""
	t.epoch++
	t.state, t.page, t.problem, t.visual = htmlIdle, nil, "", nil
	t.mu.Lock()
	if t.shutdown || !t.running {
		t.mu.Unlock()
		return nil
	}
	done := make(chan struct{})
	t.stopWaiters = append(t.stopWaiters, done)
	t.pending = &htmlPreviewRequest{epoch: t.epoch}
	t.mu.Unlock()
	select {
	case t.wake <- struct{}{}:
	default:
	}
	return done
}

// close ends the worker with the window. It does not wait: closing the page
// needs the main thread, which is this one. The window destroys its web views
// itself; the worker only drops its record and stops polling.
func (t *transcriptHTML) close() {
	if t == nil {
		return
	}
	t.cancelFileRead()
	t.stream = nil
	t.mu.Lock()
	alreadyShutdown := t.shutdown
	t.shutdown = true
	waiters := t.stopWaiters
	if !t.running {
		t.stopWaiters = nil
	}
	t.mu.Unlock()
	if !alreadyShutdown && t.shutdownCh != nil {
		close(t.shutdownCh)
	}
	if !t.running {
		for _, ch := range waiters {
			close(ch)
		}
	}
	select {
	case t.wake <- struct{}{}:
	default:
	}
	t.state, t.page, t.visual = htmlIdle, nil, nil
}

func (t *transcriptHTML) request(req htmlPreviewRequest) {
	t.mu.Lock()
	if t.shutdown {
		t.mu.Unlock()
		return
	}
	t.pending = &req
	if !t.running {
		t.running, t.done = true, make(chan struct{})
		go t.work(t.open, t.done)
	}
	t.mu.Unlock()
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// send hands a result to the UI thread unless the window has closed.
func (t *transcriptHTML) send(fn func()) {
	t.mu.Lock()
	closed := t.shutdown
	t.mu.Unlock()
	if !closed {
		t.dispatch(fn)
	}
}

// htmlWorkerPage is the worker's own record of the live page.
type htmlWorkerPage struct {
	stream *visualStream
	key    htmlBlockKey
	page   htmlPreviewPage
	cancel context.CancelFunc
	polled sync.WaitGroup
	height atomic.Uint64 // math.Float64bits of the last content height read
}

// work serializes every open and close: the current page is captured and
// destroyed before the next one is created, so a window never has two.
func (t *transcriptHTML) work(open htmlPreviewOpener, done chan struct{}) {
	defer close(done)
	var current *htmlWorkerPage
	retire := func(capture bool) {
		if current == nil {
			return
		}
		old := current
		current = nil
		old.cancel()
		old.polled.Wait()
		height := htmlClampHeight(math.Float64frombits(old.height.Load()))
		var bitmap *ui.Bitmap
		size := 0
		if capture && old.stream == nil {
			if data, err := old.page.snapshot(); err == nil {
				bitmap, size = htmlSnapshotBitmap(data, height)
			}
		}
		start := time.Now()
		old.page.close()
		closed := time.Since(start)
		t.alive.Add(-1)
		t.send(func() { t.retired(old.key, bitmap, height, size, closed) })
	}
	closeWaiters := func(waiters []chan struct{}) {
		for _, ch := range waiters {
			close(ch)
		}
	}
	for {
		<-t.wake
		t.mu.Lock()
		req, shutdown := t.pending, t.shutdown
		t.pending = nil
		waiters := t.stopWaiters
		t.stopWaiters = nil
		t.mu.Unlock()
		if shutdown {
			retire(false)
			closeWaiters(waiters)
			t.mu.Lock()
			extra := t.stopWaiters
			t.stopWaiters = nil
			t.mu.Unlock()
			closeWaiters(extra)
			return
		}
		if req == nil && len(waiters) == 0 {
			continue
		}
		retire(true)
		closeWaiters(waiters)
		if req == nil {
			continue
		}
		if req.waitDone != nil {
			select {
			case <-req.waitDone:
			case <-t.shutdownCh:
				continue
			}
			t.mu.Lock()
			superseded := t.shutdown || t.pending != nil || len(t.stopWaiters) > 0
			t.mu.Unlock()
			if superseded {
				continue
			}
		}
		if req.read != nil {
			value, err := req.read(req.ctx)
			if req.ctx.Err() != nil {
				continue
			}
			if err != nil {
				t.send(func() { t.failed(req.epoch, err) })
				continue
			}
			req.document = product.HTMLPreviewDocument(value.Source)
		}
		if req.document == "" {
			continue
		}
		start := time.Now()
		page, err := open(req.document)
		opened := time.Since(start)
		epoch := req.epoch
		if err != nil {
			t.send(func() { t.failed(epoch, err) })
			continue
		}
		if alive := t.alive.Add(1); alive > t.maxAlive.Load() {
			t.maxAlive.Swap(alive) // only this goroutine raises it
		}
		ctx, cancel := context.WithCancel(context.Background())
		current = &htmlWorkerPage{key: req.key, page: page, cancel: cancel, stream: req.stream}
		t.send(func() { t.opened(epoch, page, opened) })
		current.polled.Add(1)
		go t.poll(ctx, current, epoch, start)
	}
}

// poll reads the page's content height until it is closed, and reports
// changes. The page cannot report it: an untrusted page calls nothing.
func (t *transcriptHTML) poll(ctx context.Context, w *htmlWorkerPage, epoch uint64, start time.Time) {
	defer w.polled.Done()
	page := w.page
	interval := htmlPreviewPollEvery
	if w.stream != nil {
		interval = visualUpdateEvery
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	last := -1.0
	lastOffer := ""
	var pending string
	for {
		if w.stream != nil {
			select {
			case <-ctx.Done():
				return
			case pending = <-w.stream.latest:
			default:
			}
			if pending != "" {
				patch, done := context.WithTimeout(ctx, htmlPreviewEvalTimeout)
				ok := page.patch(patch, pending)
				done()
				if ok {
					pending = ""
				} else {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						continue
					}
				}
			} else {
				// Sleep without polling WebKit until another revision arrives.
				select {
				case <-ctx.Done():
					return
				case pending = <-w.stream.latest:
					ticker.Reset(interval)
					continue
				}
			}
		}
		read, cancel := context.WithTimeout(ctx, htmlPreviewEvalTimeout)
		height, offer, err := page.measure(read)
		cancel()
		if w.stream == nil && err == nil && offer != lastOffer {
			lastOffer = offer
			t.send(func() {
				if t.epoch == epoch && t.state == htmlLive {
					t.offer = offer
				}
			})
		}
		if err == nil && height > 0 && math.Abs(height-last) >= 1 {
			first := last < 0
			last = height
			w.height.Swap(math.Float64bits(height))
			elapsed := time.Since(start)
			t.send(func() { t.resized(epoch, height, first, elapsed) })
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// The handlers below run on the UI thread with the worker's results. A
// result for an older request only updates counts: the worker has already
// been asked to replace it.

func (t *transcriptHTML) opened(epoch uint64, page htmlPreviewPage, took time.Duration) {
	t.stats.opened++
	t.stats.lastOpen = took
	if epoch == t.epoch && t.state == htmlStarting {
		t.state, t.page = htmlLive, page
	}
}

func (t *transcriptHTML) failed(epoch uint64, err error) {
	if epoch == t.epoch {
		t.state, t.page, t.problem, t.visual = htmlFailed, nil, err.Error(), nil
	}
}

func (t *transcriptHTML) resized(epoch uint64, height float64, first bool, elapsed time.Duration) {
	if first {
		t.stats.lastFirstHeight, t.stats.lastFirstValue = elapsed, height
	}
	if epoch == t.epoch && t.state == htmlLive {
		next := htmlClampHeight(height)
		t.rememberHeight(t.liveKey, next)
		if (t.visual != nil || t.stream != nil) && t.height != next && t.holdPlace != nil {
			t.holdPlace()
		}
		t.height = next
	}
}

// htmlClampHeight bounds what a page reports; 0 (never read) is the initial height.
func htmlClampHeight(height float64) float32 {
	if !(height > 0) {
		return htmlPreviewInitialHeight
	}
	return float32(min(max(math.Ceil(height), htmlPreviewMinHeight), htmlPreviewMaxHeight))
}

func (t *transcriptHTML) retired(key htmlBlockKey, bitmap *ui.Bitmap, height float32, size int, took time.Duration) {
	t.stats.closed++
	t.stats.lastClose = took
	if bitmap == nil {
		t.stats.missed++
		return
	}
	t.stats.captured++
	if snap := t.snapshots[key]; snap != nil {
		t.snapBytes -= snap.bytes
	}
	t.clock++
	snap := &htmlSnapshot{bitmap: bitmap, height: height, bytes: size, used: t.clock}
	for len(t.snapshots) > 0 && (len(t.snapshots) >= htmlSnapshotEntries || t.snapBytes+snap.bytes > htmlSnapshotBytes) {
		var oldest htmlBlockKey
		stamp := uint64(math.MaxUint64)
		for k, s := range t.snapshots {
			if s.used < stamp && k != key {
				oldest, stamp = k, s.used
			}
		}
		if stamp == math.MaxUint64 {
			break
		}
		t.snapBytes -= t.snapshots[oldest].bytes
		delete(t.snapshots, oldest)
	}
	delete(t.snapshots, key)
	t.snapshots[key] = snap
	t.snapBytes += snap.bytes
}

func htmlSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KiB", float64(n)/1024)
}

func htmlCaption(c *ui.Context, label, text string) {
	ui.Row(c).Label(label).Children(func() {
		ui.Text(c, text).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(c.Theme().TextMuted)
	})
}

// htmlInvalid keeps the model's original text visible with one short reason.
func htmlInvalid(c *ui.Context, block *markdown.CodeBlockView, label, reason string) {
	markdown.DefaultCodeBlock(c, block)
	htmlCaption(c, "HTML invalid "+label, "HTML 页面无效："+reason)
}

func htmlPlaceholder(c *ui.Context, label string, visual bool) {
	if visual {
		htmlCaption(c, "HTML pending "+label, "正在生成 HTML 页面…")
		return
	}
	th := c.Theme()
	ui.Column(c).Label("HTML pending "+label).AlignSelf(ui.Stretch).FillWidth().Gap(theme.Space2).Padding(theme.Space3).Radius(12).
		Border(1, th.Border).Children(func() {
		ui.Text(c, "正在生成 HTML 页面…").FontSize(workspaceFontBody).TextColor(th.TextMuted).SingleLine()
	})
}

// htmlSnapshotBitmap keeps a stopped page as a bitmap at about one pixel per
// DIP: the capture is at the display's scale, and a picture of a page that is
// no longer running needs no more. It returns the bitmap and its estimated
// cost (pixels kept on the CPU by NewBitmap and their GPU copy).
func htmlSnapshotBitmap(data []byte, height float32) (*ui.Bitmap, int) {
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0
	}
	bounds := decoded.Bounds()
	factor := 1
	if height > 0 {
		factor = min(max(int(math.Round(float64(bounds.Dy())/float64(height))), 1), 4)
	}
	src, ok := decoded.(*image.RGBA)
	if !ok {
		src = image.NewRGBA(bounds)
		draw.Draw(src, bounds, decoded, bounds.Min, draw.Src)
	}
	out := image.NewRGBA(image.Rect(0, 0, max(bounds.Dx()/factor, 1), max(bounds.Dy()/factor, 1)))
	area := uint32(factor * factor)
	for y := 0; y < out.Rect.Dy(); y++ {
		for x := 0; x < out.Rect.Dx(); x++ {
			var sum [4]uint32
			for dy := 0; dy < factor; dy++ {
				row := src.Pix[(y*factor+dy)*src.Stride:]
				for dx := 0; dx < factor; dx++ {
					px := row[(x*factor+dx)*4:]
					sum[0], sum[1], sum[2], sum[3] = sum[0]+uint32(px[0]), sum[1]+uint32(px[1]), sum[2]+uint32(px[2]), sum[3]+uint32(px[3])
				}
			}
			o := out.Pix[y*out.Stride+x*4:]
			o[0], o[1], o[2], o[3] = uint8(sum[0]/area), uint8(sum[1]/area), uint8(sum[2]/area), uint8(sum[3]/area)
		}
	}
	return ui.NewBitmap(out), len(out.Pix) * 2
}
