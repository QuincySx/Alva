//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const notchPanelWindowTitle = "__alva_notch_panel__"

type notchTargetState uint8

const (
	notchHidden notchTargetState = iota
	notchCompact
	notchExpanded
)

type notchPendingKind uint8

const (
	notchPendingApproval notchPendingKind = iota
	notchPendingQuestion
	notchPendingWait
	notchPendingPreview
)

type notchPendingItem struct {
	Kind         notchPendingKind
	SessionID    string
	SessionTitle string
	RequestID    string
	Title        string
	Detail       string
}

type notchSnapshot struct {
	RunningCount int
	Pending      []notchPendingItem
}

// notchHUD manages Alva's macOS notch status & direct approval overlay.
// State mutations happen on the MyGo main thread via window.Update or direct
// test invocation.
type notchHUD struct {
	mu           sync.Mutex
	service      *desktopapi.Client
	openSession  func(string)
	dataDir      string
	cfg          NotchConfig
	spec         NotchShapeSpec
	metrics      notchMetrics
	win          *mygo.Window
	nativeHandle uintptr
	closed       bool

	snapshot      notchSnapshot
	previewActive bool
	busyReqID     string
	problem       string

	target       notchTargetState
	width        notchAnimatedValue
	drop         notchAnimatedValue
	pendingWidth *float32
	pendingDrop  *float32
	animating    bool
	lastTick     time.Time
	lastFrameW   float64
	lastFrameH   float64
	lastIgnore   *bool
	animTicker   *time.Ticker
	animStop     chan struct{}
}

func newNotchHUD(service *desktopapi.Client, dataDir string, openSession func(string)) *notchHUD {
	cfg := loadNotchConfig(dataDir)
	m := notchMetrics{notchW: 200, barH: 32}
	h := &notchHUD{
		service:     service,
		openSession: openSession,
		dataDir:     dataDir,
		cfg:         cfg,
		spec:        defaultNotchShapeSpec(),
		metrics:     m,
		target:      notchHidden,
		width:       newNotchAnimatedValue(float32(m.notchW), notchSpringAppear),
		drop:        newNotchAnimatedValue(0, notchSpringOpen),
	}
	return h
}

func (h *notchHUD) Config() NotchConfig {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg
}

func (h *notchHUD) SetConfig(cfg NotchConfig) {
	cfg.Style = parseNotchStyle(string(cfg.Style))
	_ = saveNotchConfig(h.dataDir, cfg)
	h.mu.Lock()
	h.cfg = cfg
	if !cfg.Enabled {
		h.previewActive = false
	}
	win := h.win
	h.mu.Unlock()
	if win != nil {
		win.Update(func() {
			h.recomputeTarget()
			h.syncNativeFrame()
		})
	} else if cfg.Enabled && notchSupportedPlatform() && mygo.App.IsReady() {
		mygo.RunOnMain(func() {
			h.ensureWindowOnMain()
			h.recomputeTarget()
			h.syncNativeFrame()
		})
	}
}

func (h *notchHUD) TriggerPreview() {
	h.mu.Lock()
	h.previewActive = !h.previewActive
	enabled := h.cfg.Enabled
	win := h.win
	h.mu.Unlock()
	if !enabled {
		return
	}
	if win == nil && notchSupportedPlatform() && mygo.App.IsReady() {
		mygo.RunOnMain(func() {
			h.ensureWindowOnMain()
			h.recomputeTarget()
			h.syncNativeFrame()
		})
		return
	}
	if win != nil {
		win.Update(func() {
			h.recomputeTarget()
			h.syncNativeFrame()
		})
	}
}

func (h *notchHUD) Start() {
	if !notchSupportedPlatform() || !mygo.App.IsReady() {
		return
	}
	mygo.RunOnMain(func() {
		if h.Config().Enabled {
			h.ensureWindowOnMain()
		}
	})
}

func (h *notchHUD) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	win := h.win
	h.win = nil
	stop := h.animStop
	h.animStop = nil
	h.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if win != nil {
		mygo.RunOnMain(func() {
			if !win.IsDestroyed() {
				win.Destroy()
			}
		})
	}
}

func (h *notchHUD) ensureWindowOnMain() {
	h.mu.Lock()
	if h.closed || h.win != nil {
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()

	if m, ok := measureNotchScreen(); ok {
		h.metrics = m
		h.width = newNotchAnimatedValue(float32(m.notchW), notchSpringAppear)
	}
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:             notchPanelWindowTitle,
		Width:             1,
		Height:            1,
		Frameless:         true,
		Transparent:       true,
		DisableShadow:     true,
		DisableResize:     true,
		DisableMove:       true,
		AlwaysOnTop:       true,
		Panel:             true,
		IgnoreMouseEvents: true,
		Content:           ui.View(h.Build),
	})
	h.mu.Lock()
	h.win = w
	h.mu.Unlock()
	if handle, ok := prepareNotchNativeWindow(notchPanelWindowTitle); ok {
		h.nativeHandle = handle
		setNotchNativeFrame(handle, h.metrics, 1, 1)
		orderNotchFront(handle)
	}
	mygo.Screen.OnDisplaysChanged(func() {
		if h.win == nil || h.win.IsDestroyed() {
			return
		}
		h.win.Update(func() {
			if m, ok := measureNotchScreen(); ok {
				h.metrics = m
				h.lastFrameW, h.lastFrameH = 0, 0
				h.syncNativeFrame()
			}
		})
	})
}

func (h *notchHUD) UpdateSnapshot(snap notchSnapshot) {
	h.mu.Lock()
	h.snapshot = snap
	win := h.win
	enabled := h.cfg.Enabled
	closed := h.closed
	h.mu.Unlock()
	if closed || !enabled {
		return
	}
	if win == nil {
		if notchSupportedPlatform() && mygo.App.IsReady() && (snap.RunningCount > 0 || len(snap.Pending) > 0) {
			mygo.RunOnMain(func() {
				h.ensureWindowOnMain()
				h.recomputeTarget()
				h.syncNativeFrame()
			})
		}
		return
	}
	win.Update(func() {
		h.recomputeTarget()
		h.syncNativeFrame()
	})
}

func (h *notchHUD) effectivePending() []notchPendingItem {
	if len(h.snapshot.Pending) > 0 {
		return h.snapshot.Pending
	}
	if h.previewActive {
		return []notchPendingItem{{
			Kind:         notchPendingPreview,
			SessionTitle: "Alva 预览任务",
			Title:        "请求运行命令",
			Detail:       "git status --short",
		}}
	}
	return nil
}

func (h *notchHUD) desiredTarget() notchTargetState {
	if !h.cfg.Enabled {
		return notchHidden
	}
	if len(h.effectivePending()) > 0 {
		return notchExpanded
	}
	if h.snapshot.RunningCount > 0 {
		return notchCompact
	}
	return notchHidden
}

func (h *notchHUD) targetDimensions(t notchTargetState) (width, drop float32) {
	notchW := float32(max(h.metrics.notchW, 160))
	barH := float32(max(h.metrics.barH, 28))
	widened := max(notchW+notchCompactSideExtra, notchCompactMinWidth)
	switch t {
	case notchHidden:
		return notchW, 0
	case notchCompact:
		return widened, 0
	case notchExpanded:
		need := notchCardContentWidth + 2*notchCardPadding
		if h.cfg.Style == NotchStyleCapsule {
			need += barH
		}
		return max(widened, need), notchCardDropHeight
	default:
		return notchW, 0
	}
}

func (h *notchHUD) recomputeTarget() {
	next := h.desiredTarget()
	if next == h.target && h.pendingDrop == nil && h.pendingWidth == nil {
		// Still re-check target width in case style changed.
		wT, _ := h.targetDimensions(next)
		if math.Abs(float64(wT-h.width.target)) < 0.5 {
			return
		}
	}
	wT, dT := h.targetDimensions(next)
	if dT > h.drop.target+0.01 {
		sp := notchSpringOpen
		if h.target == notchHidden {
			sp = notchSpringAppear
		}
		h.width.setTarget(wT, sp)
		d := dT
		h.pendingDrop = &d
		h.pendingWidth = nil
	} else if dT < h.drop.target-0.01 {
		h.drop.setTarget(0, notchSpringClose)
		w := wT
		h.pendingWidth = &w
		h.pendingDrop = nil
	} else if h.drop.settled() && h.pendingDrop == nil {
		h.pendingWidth = nil
		sp := notchSpringAppear
		if wT < h.width.target {
			sp = notchSpringClose
		}
		h.width.setTarget(wT, sp)
	} else {
		w := wT
		h.pendingWidth = &w
	}
	h.target = next
	h.animating = true
	h.lastTick = time.Time{}
	h.ensureAnimLoop()
}

func (h *notchHUD) ensureAnimLoop() {
	h.mu.Lock()
	if h.closed || h.win == nil || h.animStop != nil {
		h.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	h.animStop = stop
	win := h.win
	h.mu.Unlock()
	go func() {
		ticker := time.NewTicker(16 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				win.Update(func() {
					still := h.stepAnimation()
					h.syncNativeFrame()
					if !still {
						h.stopAnimLoop()
					}
				})
			}
		}
	}()
}

func (h *notchHUD) stopAnimLoop() {
	h.mu.Lock()
	stop := h.animStop
	h.animStop = nil
	h.mu.Unlock()
	if stop != nil {
		close(stop)
	}
}

func (h *notchHUD) stepAnimation() bool {
	now := time.Now()
	dt := float32(0)
	if !h.lastTick.IsZero() {
		dt = float32(now.Sub(h.lastTick).Seconds())
	}
	h.lastTick = now
	if h.animating && dt > 0 {
		h.width.step(dt)
		h.drop.step(dt)
	}
	if h.pendingDrop != nil {
		if math.Abs(float64(h.width.target-h.width.value)) < 1.5 && math.Abs(float64(h.width.velocity)) < 80 {
			h.drop.setTarget(*h.pendingDrop, notchSpringOpen)
			h.pendingDrop = nil
		}
	}
	if h.pendingWidth != nil {
		if math.Abs(float64(h.drop.target-h.drop.value)) < 1.5 && math.Abs(float64(h.drop.velocity)) < 80 {
			h.width.setTarget(*h.pendingWidth, notchSpringClose)
			h.pendingWidth = nil
		}
	}
	h.animating = !(h.width.settled() && h.drop.settled() && h.pendingWidth == nil && h.pendingDrop == nil)
	return h.animating
}

func (h *notchHUD) nativeFrameSize() (float64, float64) {
	if h.target == notchHidden && !h.animating {
		return 1, 1
	}
	maxW, _ := h.targetDimensions(notchExpanded)
	barH := float32(max(h.metrics.barH, 28))
	height := barH
	if h.target == notchExpanded || h.drop.value > 0.5 {
		height = barH + notchCardDropHeight
	}
	return float64(maxW), float64(height + notchBottomOverlap)
}

func (h *notchHUD) syncNativeFrame() {
	if h.nativeHandle == 0 {
		return
	}
	w, height := h.nativeFrameSize()
	if math.Abs(w-h.lastFrameW) > 0.5 || math.Abs(height-h.lastFrameH) > 0.5 {
		h.lastFrameW, h.lastFrameH = w, height
		setNotchNativeFrame(h.nativeHandle, h.metrics, w, height)
		if w > 1 {
			orderNotchFront(h.nativeHandle)
		}
	}
	ignore := h.target != notchExpanded
	if h.lastIgnore == nil || *h.lastIgnore != ignore {
		v := ignore
		h.lastIgnore = &v
		setNotchNativeClickThrough(h.nativeHandle, ignore)
	}
}

func (h *notchHUD) respondApproval(item notchPendingItem, allowed bool) {
	if item.Kind == notchPendingPreview {
		h.previewActive = false
		h.recomputeTarget()
		h.syncNativeFrame()
		return
	}
	if h.service == nil || item.SessionID == "" || item.RequestID == "" || h.busyReqID == item.RequestID {
		return
	}
	h.busyReqID = item.RequestID
	h.problem = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := h.service.RespondApproval(ctx, item.SessionID, item.RequestID, allowed)
		apply := func() {
			if h.busyReqID == item.RequestID {
				h.busyReqID = ""
			}
			if err != nil {
				h.problem = err.Error()
				return
			}
			// Remove the answered item immediately for snappy UI collapse/advance.
			filtered := h.snapshot.Pending[:0]
			for _, it := range h.snapshot.Pending {
				if !(it.SessionID == item.SessionID && it.RequestID == item.RequestID) {
					filtered = append(filtered, it)
				}
			}
			h.snapshot.Pending = filtered
			h.problem = ""
			h.recomputeTarget()
			h.syncNativeFrame()
		}
		if h.win != nil {
			h.win.Update(apply)
		} else {
			apply()
		}
	}()
}

func (h *notchHUD) openInAlva(item notchPendingItem) {
	if item.Kind == notchPendingPreview {
		h.previewActive = false
		h.recomputeTarget()
		h.syncNativeFrame()
		return
	}
	if h.openSession != nil && item.SessionID != "" {
		h.openSession(item.SessionID)
	}
}

// Build renders the single continuous notch silhouette + wings + approval card.
func (h *notchHUD) Build(c *ui.Context) {
	if h.target == notchHidden && !h.animating {
		ui.Box(c.Key("notch-idle")).Fill()
		return
	}
	winW, _ := c.Size()
	if winW <= 0 {
		w, _ := h.nativeFrameSize()
		winW = float32(w)
	}
	barH := float32(max(h.metrics.barH, 28))
	notchW := float32(max(h.metrics.notchW, 160))
	curW := max(h.width.value, notchW)
	curDrop := max(h.drop.value, 0)
	curH := barH + curDrop + notchBottomOverlap
	ox := max((winW-curW)/2.0, 0)

	pending := h.effectivePending()
	expanded := len(pending) > 0 && curDrop > notchCardDropHeight*0.55

	root := ui.Box(c.Key("notch-root")).Fill().Draw(func(pt *ui.Painter, _ ui.Rect) {
		path := buildNotchOutlinePath(h.spec, h.cfg.Style, ox, 0, curW, curH, barH)
		pt.FillPath(path, ui.RGB(0, 0, 0))
		if curDrop > 4 {
			pt.StrokePath(path, 1, ui.RGBA(255, 255, 255, 0.12))
		}
	})
	root.Children(func() {
		sideInset := notchCardPadding
		if h.cfg.Style == NotchStyleCapsule {
			sideInset += barH / 2.0
		}
		ui.Column(c.Key("notch-content")).
			Absolute().Left(ox).Top(0).Width(curW).Height(curH).
			Gap(0).Children(func() {
			// Top wings flanking the physical notch cutout.
			wingW := max((curW-notchW)/2.0-sideInset, 0)
			ui.Row(c.Key("notch-wings")).FillWidth().Height(barH).Padding(0, sideInset).AlignItems(ui.Center).Children(func() {
				// Left wing
				ui.Row(c.Key("notch-wing-left")).Width(wingW).Gap(6).AlignItems(ui.Center).Children(func() {
					dotColor := ui.RGB(99, 102, 241) // Indigo running indicator
					wingLabel := "Alva"
					if len(pending) > 0 {
						dotColor = ui.RGB(245, 158, 11) // Amber approval alert
						wingLabel = "待审批"
						if pending[0].Kind == notchPendingQuestion {
							wingLabel = "待回答"
						} else if pending[0].Kind == notchPendingWait {
							wingLabel = "待处理"
						}
					}
					ui.Box(c.Key("dot")).Size(7, 7).Radius(4).Background(dotColor).Shrink(0)
					ui.Text(c, wingLabel).FontSize(12).FontWeight(600).TextColor(ui.RGB(244, 244, 248)).SingleLine()
				})
				// Physical notch center spacer
				ui.Box(c.Key("notch-cutout-spacer")).Width(notchW).Height(barH).Shrink(0)
				// Right wing
				ui.Row(c.Key("notch-wing-right")).Width(wingW).Justify(ui.End).AlignItems(ui.Center).Children(func() {
					rightText := ""
					if len(pending) > 1 {
						rightText = fmt.Sprintf("1/%d", len(pending))
					} else if len(pending) == 1 {
						rightText = "Alva"
					} else if h.snapshot.RunningCount > 1 {
						rightText = fmt.Sprintf("%d 运行中", h.snapshot.RunningCount)
					} else if h.snapshot.RunningCount == 1 {
						rightText = "运行中"
					}
					ui.Text(c, rightText).FontSize(11).TextColor(ui.RGB(168, 174, 190)).SingleLine()
				})
			})

			// Expanded dropdown approval / attention card.
			if expanded {
				item := pending[0]
				busy := h.busyReqID != "" && h.busyReqID == item.RequestID
				ui.Column(c.Key("notch-card")).FillWidth().Grow(1).Padding(10, sideInset, 14, sideInset).Gap(8).Children(func() {
					// Session + action title
					ui.Row(c.Key("notch-card-head")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						kit.Icon(c, kiticon.Shield, kit.IconProps{Small: true}).TextColor(ui.RGB(245, 158, 11))
						title := strings.TrimSpace(item.Title)
						if title == "" {
							title = "需要你的确认"
						}
						ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(ui.RGB(248, 248, 252)).SingleLine().Grow(1).MinWidth(0)
						if st := strings.TrimSpace(item.SessionTitle); st != "" {
							ui.Text(c, st).FontSize(11).TextColor(ui.RGB(148, 154, 170)).SingleLine().MaxWidth(120)
						}
					})

					// Concise detail / command preview
					detail := strings.TrimSpace(item.Detail)
					if detail == "" {
						detail = "请在下方确认是否继续执行此操作。"
					}
					ui.Text(c, detail).FontSize(12).LineHeight(1.35).TextColor(ui.RGB(196, 202, 216)).MaxLines(2).Wrap()

					if h.problem != "" {
						ui.Text(c, h.problem).FontSize(11).TextColor(ui.RGB(248, 113, 113)).SingleLine()
					}

					ui.Spacer(c)

					// Action buttons
					ui.Row(c.Key("notch-card-actions")).FillWidth().Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
						if item.Kind == notchPendingApproval || item.Kind == notchPendingPreview {
							ui.ButtonBase(c.Key("notch-deny")).Label("Notch deny approval").
								Height(28).Padding(0, 12).Radius(8).AlignItems(ui.Center).Justify(ui.Center).
								Background(ui.RGBA(239, 68, 68, 0.18)).TextColor(ui.RGB(252, 165, 165)).
								Disabled(busy).OnClick(func() { h.respondApproval(item, false) }).Children(func() {
								ui.Text(c, "拒绝").FontSize(12).FontWeight(500)
							})
							if item.Kind == notchPendingApproval {
								ui.ButtonBase(c.Key("notch-open")).Label("Notch open session").
									Height(28).Padding(0, 10).Radius(8).AlignItems(ui.Center).Justify(ui.Center).
									Background(ui.RGBA(255, 255, 255, 0.10)).TextColor(ui.RGB(226, 232, 240)).
									Disabled(busy).OnClick(func() { h.openInAlva(item) }).Children(func() {
									ui.Text(c, "查看").FontSize(12)
								})
							}
							ui.ButtonBase(c.Key("notch-allow")).Label("Notch allow once").
								Height(28).Padding(0, 14).Radius(8).AlignItems(ui.Center).Justify(ui.Center).
								Background(ui.RGB(99, 102, 241)).TextColor(ui.RGB(255, 255, 255)).
								Disabled(busy).OnClick(func() { h.respondApproval(item, true) }).Children(func() {
								ui.Text(c, "允许一次").FontSize(12).FontWeight(600)
							})
						} else {
							ui.ButtonBase(c.Key("notch-open-wait")).Label("Notch handle in Alva").
								Height(28).Padding(0, 14).Radius(8).AlignItems(ui.Center).Justify(ui.Center).
								Background(ui.RGB(99, 102, 241)).TextColor(ui.RGB(255, 255, 255)).
								OnClick(func() { h.openInAlva(item) }).Children(func() {
								ui.Text(c, "打开并处理").FontSize(12).FontWeight(600)
							})
						}
					})
				})
			}
		})
	})
}
