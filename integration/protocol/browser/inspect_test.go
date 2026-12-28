package browser

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func TestInspectElementValidation(t *testing.T) {
	c := &Client{}
	for _, pt := range [][2]float64{{-1, 0}, {0, -5}, {math.NaN(), 0}, {math.Inf(1), 0}} {
		if _, err := c.InspectAt(context.Background(), pt[0], pt[1]); err == nil {
			t.Fatalf("expected error for invalid coordinates %v", pt)
		}
	}
	if err := validatePickedElement(&PickedElement{Tag: "div", Selector: "#x", Text: strings.Repeat("a", maxPickedTextBytes+1)}); err == nil {
		t.Fatal("expected oversized picked text rejected")
	}
}

func TestInspectAtAndElementPickerOverlayRealChrome(t *testing.T) {
	if _, err := os.Stat("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"); err != nil {
		t.Skip("Google Chrome not installed")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body style="margin:0;padding:24px;font-family:sans-serif">
			<div id="hero-card" style="width:240px;height:100px;padding:12px">核心卡片内容 DIV_PICK_OK</div>
			<div style="margin-top:24px">
				<a id="docs-link" href="/should-not-navigate" style="display:inline-block;padding:12px 24px">文档链接</a>
			</div>
		</body></html>`))
	}))
	defer srv.Close()

	alloc, allocCancel := chromedp.NewExecAllocator(t.Context(), chromedp.DefaultExecAllocatorOptions[:]...)
	defer allocCancel()
	tabCtx, tabCancel := chromedp.NewContext(alloc)
	defer tabCancel()
	ctx, cancel := context.WithTimeout(tabCtx, 25*time.Second)
	defer cancel()

	if _, err := chromedp.Run(ctx, chromedp.Navigate(srv.URL)); err != nil {
		t.Fatal(err)
	}
	c := &Client{ctx: tabCtx, cancel: tabCancel, allocatorCancel: allocCancel, tabs: []ownedTab{{ctx: tabCtx, cancel: tabCancel}}}

	// 1. Direct point inspection hits #hero-card div with exact selector & bounds.
	el, err := c.InspectAt(ctx, 80, 60)
	if err != nil {
		t.Fatalf("InspectAt failed: %v", err)
	}
	if el.Tag != "div" || el.Selector != "#hero-card" || !strings.Contains(el.Text, "DIV_PICK_OK") || el.Bounds.Width < 100 {
		t.Fatalf("unexpected picked element: %+v", el)
	}

	// 2. Interactive Chrome-style overlay intercepts link click, captures element, and cleans up.
	if err := c.EnableElementPickerOverlay(ctx, true); err != nil {
		t.Fatalf("EnableElementPickerOverlay(true) failed: %v", err)
	}
	// Locate #docs-link's real center in the live viewport instead of hardcoding Y.
	center, err := chromedp.Run(ctx, chromedp.Evaluate[[]float64](`(()=>{const r=document.getElementById("docs-link").getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2]})()`))
	if err != nil || len(center) != 2 {
		t.Fatalf("failed reading link center: %v (%v)", center, err)
	}
	linkRect, err := c.InspectAt(ctx, center[0], center[1])
	if err != nil {
		t.Fatalf("InspectAt(link) failed: %v", err)
	}
	if linkRect.Tag != "a" || linkRect.Selector != "#docs-link" {
		t.Fatalf("expected #docs-link at (%g,%g), got %+v", center[0], center[1], linkRect)
	}
	if err := c.Action(ctx, Action{Kind: "click", X: ptr(linkRect.Bounds.X + 10), Y: ptr(linkRect.Bounds.Y + 10)}); err != nil {
		t.Fatalf("Action click failed: %v", err)
	}
	picked, err := c.ConsumePickedElement(ctx)
	if err != nil || picked == nil {
		t.Fatalf("ConsumePickedElement failed: picked=%+v err=%v", picked, err)
	}
	if picked.Tag != "a" || picked.Selector != "#docs-link" || picked.Href != "/should-not-navigate" {
		t.Fatalf("unexpected overlay-picked element: %+v", picked)
	}
	// Second consume returns nil.
	if again, err := c.ConsumePickedElement(ctx); err != nil || again != nil {
		t.Fatalf("expected nil on second consume, got %+v err=%v", again, err)
	}
	// Verify page did NOT navigate away.
	curURL, err := chromedp.Run(ctx, chromedp.Evaluate[string](`location.href`))
	if err != nil || !strings.HasPrefix(curURL, srv.URL) || strings.Contains(curURL, "should-not-navigate") {
		t.Fatalf("picker overlay allowed navigation to %q (err=%v)", curURL, err)
	}
	// Explicit disable cleans up host element without error.
	if err := c.EnableElementPickerOverlay(ctx, false); err != nil {
		t.Fatalf("EnableElementPickerOverlay(false) failed: %v", err)
	}
}
