//go:build desktop

package hubdesktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// pluginHTMLWindowOwners tracks the single active right-panel HTML preview per
// window so switching between two HTML plugin tabs serializes close-before-open.
var pluginHTMLWindowOwners = struct {
	mu     sync.Mutex
	active map[*NativePage]*pluginHTMLPreview
}{active: make(map[*NativePage]*pluginHTMLPreview)}

const (
	pluginHTMLDefaultHeight = 320
	pluginHTMLMeasureWait   = 2 * time.Second
)

// pluginHTMLPreview hosts an optional isolated offline HTML preview inside a
// right-panel plugin while keeping all trusted host action controls outside the
// WebView and preserving the 1-live-WebView-per-window handoff invariant.
type pluginHTMLPreview struct {
	pageHost   *NativePage
	customOpen htmlPreviewOpener
	dispatch   func(func())
	onActivate func()

	modeHTML      bool
	stoppedByUser bool
	state         htmlLiveState
	livePage   htmlPreviewPage
	activeDoc  string
	activeHash string
	height     float32
	problem    string

	snap     *htmlSnapshot
	snapHash string

	epoch     uint64
	cancel    context.CancelFunc
	closeDone <-chan struct{}
	startDone <-chan struct{}
	stats     htmlLiveStats
}

// deactivatePluginHTMLForPage deactivates any active right-panel HTML preview
// owned by p and returns a channel closed once its WebView has closed.
func deactivatePluginHTMLForPage(p *NativePage) <-chan struct{} {
	if p == nil {
		return nil
	}
	pluginHTMLWindowOwners.mu.Lock()
	owner := pluginHTMLWindowOwners.active[p]
	pluginHTMLWindowOwners.mu.Unlock()
	if owner == nil {
		return nil
	}
	return owner.deactivateWithDone(true)
}

func newPluginHTMLPreview(p *NativePage, open htmlPreviewOpener) *pluginHTMLPreview {
	h := &pluginHTMLPreview{
		pageHost:   p,
		customOpen: open,
		height:     pluginHTMLDefaultHeight,
	}
	if p != nil {
		h.dispatch = p.dispatch
	}
	return h
}

func (h *pluginHTMLPreview) runUI(fn func()) {
	if h.dispatch != nil {
		h.dispatch(fn)
		return
	}
	fn()
}

func (h *pluginHTMLPreview) opener() htmlPreviewOpener {
	if h.customOpen != nil {
		return h.customOpen
	}
	if h.pageHost != nil {
		if h.pageHost.window != nil {
			return newMyGoStaticHTMLPreviewOpener(h.pageHost.window)
		}
		if h.pageHost.html != nil && h.pageHost.html.open != nil {
			return h.pageHost.html.open
		}
	}
	return nil
}

func (h *pluginHTMLPreview) canOpen() bool {
	return h.opener() != nil
}

func pluginHTMLHash(doc string) string {
	if doc == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(doc))
	return hex.EncodeToString(sum[:])
}

func (h *pluginHTMLPreview) clampHeight(measured float64) float32 {
	if measured <= 0 {
		return pluginHTMLDefaultHeight
	}
	v := float32(measured)
	if v < htmlPreviewMinHeight {
		return htmlPreviewMinHeight
	}
	if v > htmlPreviewMaxHeight {
		return htmlPreviewMaxHeight
	}
	return v
}

// setMode switches between native MyGo rendering (false) and isolated HTML
// preview (true). Switching back to native captures a static snapshot and
// closes the live WebView.
func (h *pluginHTMLPreview) setMode(htmlMode bool, doc string) {
	if htmlMode == h.modeHTML {
		if htmlMode && doc != "" {
			h.ensureDocument(doc)
		}
		return
	}
	h.modeHTML = htmlMode
	if !htmlMode {
		h.stoppedByUser = false
		h.deactivate(true)
		return
	}
	h.stoppedByUser = false
	if doc != "" {
		h.ensureDocument(doc)
	}
}

// ensureDocument starts loading doc into the isolated preview if modeHTML is
// active and doc is not already starting/live. Never blocks the UI thread.
func (h *pluginHTMLPreview) ensureDocument(doc string) {
	if !h.modeHTML {
		return
	}
	if doc == "" {
		h.deactivate(false)
		return
	}
	hash := pluginHTMLHash(doc)
	if (h.state == htmlStarting || h.state == htmlLive) && h.activeHash == hash {
		return
	}
	h.startDocument(doc, hash)
}

func (h *pluginHTMLPreview) startDocument(doc, hash string) {
	open := h.opener()
	if open == nil {
		h.state = htmlFailed
		h.problem = "此窗口不能运行预览"
		h.activeDoc = doc
		h.activeHash = hash
		return
	}
	// Serialize window-level WebView handoff: deactivate any other right-panel
	// HTML preview, middle-pane HTML block, and main-stage miniapp WebView and
	// wait for their close strictly before opening the new WebView (maxAlive <= 1).
	var otherCloseDone <-chan struct{}
	var middleCloseDone <-chan struct{}
	var miniappCloseDone <-chan struct{}
	if h.pageHost != nil {
		pluginHTMLWindowOwners.mu.Lock()
		prevOwner := pluginHTMLWindowOwners.active[h.pageHost]
		pluginHTMLWindowOwners.active[h.pageHost] = h
		pluginHTMLWindowOwners.mu.Unlock()
		if prevOwner != nil && prevOwner != h {
			otherCloseDone = prevOwner.deactivateWithDone(true)
		}
		if h.pageHost.html != nil {
			middleCloseDone = h.pageHost.html.stopWithDone()
		}
		miniappCloseDone = h.pageHost.deactivateMiniappWebViewWithDone()
	}

	// Detach any prior live right-panel page so the worker goroutine closes it
	// strictly before opening the replacement (guaranteeing maxAlive <= 1).
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	prevPage := h.livePage
	h.livePage = nil
	prevCloseDone := h.closeDone
	prevStartDone := h.startDone
	if h.onActivate != nil {
		h.onActivate()
	}

	parent := context.Background()
	if h.pageHost != nil && h.pageHost.ctx != nil {
		parent = h.pageHost.ctx
	}
	ctx, cancel := context.WithCancel(parent)
	h.epoch++
	epoch := h.epoch
	h.cancel = cancel
	startedDone := make(chan struct{})
	h.startDone = startedDone
	h.stoppedByUser = false
	h.state = htmlStarting
	h.problem = ""
	h.activeDoc = doc
	h.activeHash = hash

	go func() {
		closeStarted := true
		defer func() {
			if closeStarted {
				close(startedDone)
			}
		}()
		for _, barrier := range []<-chan struct{}{otherCloseDone, middleCloseDone, miniappCloseDone, prevCloseDone, prevStartDone} {
			if barrier == nil {
				continue
			}
			select {
			case <-barrier:
			case <-ctx.Done():
				return
			}
		}
		if prevPage != nil {
			prevPage.close()
			h.runUI(func() { h.stats.closed++ })
		}
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		page, err := open(doc)
		took := time.Since(started)
		if err != nil {
			cancel()
			h.runUI(func() {
				if h.epoch != epoch {
					return
				}
				h.cancel = nil
				h.state = htmlFailed
				h.problem = err.Error()
			})
			return
		}
		// If superseded before open returned, close immediately off the UI thread.
		if ctx.Err() != nil {
			page.close()
			h.runUI(func() {
				h.stats.closed++
			})
			return
		}

		measureCtx, measureCancel := context.WithTimeout(ctx, pluginHTMLMeasureWait)
		measured, _, _ := page.measure(measureCtx)
		measureCancel()
		if ctx.Err() != nil {
			page.close()
			h.runUI(func() {
				h.stats.closed++
			})
			return
		}

		closeStarted = false
		h.runUI(func() {
			if h.epoch != epoch || !h.modeHTML {
				go func() {
					defer close(startedDone)
					page.close()
					h.runUI(func() { h.stats.closed++ })
				}()
				return
			}
			h.cancel = nil
			h.livePage = page
			h.state = htmlLive
			h.problem = ""
			h.height = h.clampHeight(measured)
			h.stats.opened++
			h.stats.lastOpen = took
			if measured > 0 {
				h.stats.lastFirstValue = measured
			}
			close(startedDone)
		})
	}()
}

// deactivate closes the live WebView (capturing a static PNG snapshot first
// when captureSnapshot is true) while keeping modeHTML unchanged.
func (h *pluginHTMLPreview) deactivate(captureSnapshot bool) {
	_ = h.deactivateWithDone(captureSnapshot)
}

func (h *pluginHTMLPreview) deactivateWithDone(captureSnapshot bool) <-chan struct{} {
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	h.epoch++
	page := h.livePage
	snapHash := h.activeHash
	snapHeight := h.height
	h.livePage = nil
	h.state = htmlIdle
	h.problem = ""
	if h.pageHost != nil {
		pluginHTMLWindowOwners.mu.Lock()
		if pluginHTMLWindowOwners.active[h.pageHost] == h {
			delete(pluginHTMLWindowOwners.active, h.pageHost)
		}
		pluginHTMLWindowOwners.mu.Unlock()
	}
	if page == nil {
		return joinHTMLBarriers(h.closeDone, h.startDone)
	}
	done := make(chan struct{})
	h.closeDone = done
	go func() {
		defer close(done)
		var raw []byte
		var err error
		if captureSnapshot {
			raw, err = page.snapshot()
		}
		started := time.Now()
		page.close()
		took := time.Since(started)
		var snap *htmlSnapshot
		if captureSnapshot && err == nil && len(raw) > 0 {
			if bmp, cost := htmlSnapshotBitmap(raw, snapHeight); bmp != nil {
				snap = &htmlSnapshot{bitmap: bmp, height: snapHeight, bytes: cost}
			}
		}
		h.runUI(func() {
			h.stats.closed++
			h.stats.lastClose = took
			if captureSnapshot {
				if snap != nil {
					h.snap = snap
					h.snapHash = snapHash
					h.stats.captured++
				} else {
					h.stats.missed++
				}
			}
		})
	}()
	return done
}

func joinHTMLBarriers(a, b <-chan struct{}) <-chan struct{} {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	out := make(chan struct{})
	go func() {
		<-a
		<-b
		close(out)
	}()
	return out
}

// stop terminates any live preview and clears cached snapshots (for panel stop/reset).
func (h *pluginHTMLPreview) stop() {
	h.deactivate(false)
	h.modeHTML = false
	h.stoppedByUser = false
	h.activeDoc = ""
	h.activeHash = ""
	h.snap = nil
	h.snapHash = ""
}

// buildModeToggle renders compact 原生 / HTML toggle controls.
func (h *pluginHTMLPreview) buildModeToggle(c *ui.Context, key, doc string) {
	pl := theme.Of(c)
	ui.Row(c.Key(key)).Padding(2).Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
		for _, opt := range []struct {
			id     string
			label  string
			isHTML bool
		}{
			{"native", "原生", false},
			{"html", "HTML", true},
		} {
			opt := opt
			selected := h.modeHTML == opt.isHTML
			bg := theme.UI(pl.Transparent)
			fg := theme.UI(pl.Secondary)
			if selected {
				bg = theme.UI(pl.Surface)
				fg = theme.UI(pl.Text)
			}
			btn := ui.ButtonBase(c.Key(opt.id)).Label(opt.label).Height(22).Padding(0, theme.Space2).
				Radius(theme.RadiusSmall).Background(bg).AlignItems(ui.Center).Justify(ui.Center).Selected(selected)
			btn.OnClick(func() {
				h.setMode(opt.isHTML, doc)
			})
			btn.Children(func() {
				ui.Text(c, opt.label).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(fg).SingleLine()
			})
		}
	})
}

// buildBody renders the isolated HTML preview area (live WebView, loading state,
// error + retry, or static snapshot fallback). Host action buttons stay outside.
func (h *pluginHTMLPreview) buildBody(c *ui.Context, key, title, doc string) {
	t := c.Theme()
	pl := theme.Of(c)
	docHash := pluginHTMLHash(doc)

	if h.modeHTML && doc != "" && !h.stoppedByUser && h.state == htmlIdle && h.snapHash != docHash {
		h.ensureDocument(doc)
	} else if h.modeHTML && doc != "" && (h.state == htmlLive || h.state == htmlStarting) && h.activeHash != docHash {
		h.ensureDocument(doc)
	}

	ui.Column(c.Key(key)).FillWidth().Gap(theme.Space2).Children(func() {
		switch {
		case h.state == htmlLive && h.livePage != nil:
			ui.Row(c.Key("html-bar")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				workspacePluginChip(c, "html-tag", "隔离预览", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
				ui.Box(c.Key("html-bar-spacer")).Grow(1)
				kit.Button(c, "停止预览", kit.ButtonProps{
					Key:  "plugin-html-stop",
					Kind: kit.Ghost,
					Icon: kiticon.Pause,
					OnClick: func() {
						h.stoppedByUser = true
						h.deactivate(true)
					},
				})
			})
			ui.WebView(c.Key("plugin-html-live"), h.livePage.view()).
				Label("Plugin HTML live " + title).
				AlignSelf(ui.Stretch).FillWidth().Height(h.height).
				Radius(theme.RadiusCtrl).Border(1, t.Border)

		case h.state == htmlStarting:
			ui.Column(c.Key("plugin-html-starting")).FillWidth().Height(h.height).
				Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Border(1, t.Border).
				AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space2).Children(func() {
				ui.Text(c, "正在启动隔离预览…").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
			})

		case h.state == htmlFailed:
			ui.Column(c.Key("plugin-html-failed")).FillWidth().Padding(theme.Space3).Gap(theme.Space2).
				Radius(theme.RadiusCtrl).Background(theme.UI(pl.DangerBg)).Border(1, t.Border).Children(func() {
				ui.Text(c, "HTML 预览不可用："+h.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.Danger).FillWidth()
				ui.Row(c.Key("plugin-html-retry-row")).Gap(theme.Space2).Children(func() {
					kit.Button(c, "重试预览", kit.ButtonProps{
						Key:      "plugin-html-retry",
						Kind:     kit.Secondary,
						Disabled: !h.canOpen(),
						OnClick:  func() { h.startDocument(doc, docHash) },
					})
					kit.Button(c, "切回原生", kit.ButtonProps{
						Key:     "plugin-html-fallback-native",
						Kind:    kit.Ghost,
						OnClick: func() { h.setMode(false, doc) },
					})
				})
			})

		default:
			if h.snap != nil && h.snapHash == docHash {
				ui.Column(c.Key("plugin-html-snapshot")).FillWidth().Gap(theme.Space2).Children(func() {
					ui.Row(c.Key("plugin-html-snap-bar")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
						workspacePluginChip(c, "html-snap-tag", "已停止 · 截图", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
						ui.Box(c.Key("html-snap-spacer")).Grow(1)
						kit.Button(c, "恢复预览", kit.ButtonProps{
							Key:      "plugin-html-resume",
							Kind:     kit.Secondary,
							Icon:     kiticon.Play,
							Disabled: !h.canOpen(),
							OnClick:  func() { h.startDocument(doc, docHash) },
						})
					})
					width, _ := h.snap.bitmap.Size()
					ui.Image(c.Key("plugin-html-snap-img"), h.snap.bitmap).
						Label("Plugin HTML snapshot "+title).
						AlignSelf(ui.Start).Width(float32(width)).MaxWidthPercent(100).Height(h.snap.height).Fit(ui.Contain).
						Radius(theme.RadiusCtrl).Border(1, t.Border)
				})
				return
			}
			ui.Column(c.Key("plugin-html-idle")).FillWidth().Padding(theme.Space4).Gap(theme.Space2).
				Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Border(1, t.Border).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				kit.Button(c, "启动预览", kit.ButtonProps{
					Key:      "plugin-html-start",
					Kind:     kit.Secondary,
					Icon:     kiticon.Play,
					Disabled: !h.canOpen() || doc == "",
					Tooltip:  map[bool]string{true: "此窗口不能运行预览", false: htmlPreviewNotice}[!h.canOpen()],
					OnClick:  func() { h.startDocument(doc, docHash) },
				})
			})
		}
	})
}
