//go:build relaybrowser

package relay

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/chromedp/chromedp"
)

// Alternate two authorized slots on one socket. Only the selected slot may
// run its handler. The other may change its activity bit, but nothing else.
func TestWorkspaceResumeBrowser(t *testing.T) {
	for _, secure := range []bool{false, true} {
		t.Run(fmt.Sprintf("public=%t", secure), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
			defer cancel()
			var chrome context.Context
			var cfg Config
			if secure {
				_, cfg = publicFixture(t)
				_, chrome = secureViewer(t, cfg)
			} else {
				var closeChrome context.CancelFunc
				chrome, closeChrome = chromedp.NewContext(ctx)
				defer closeChrome()
			}
			cfg.Lifetime = time.Minute
			var activity atomic.Uint32
			var attached, live atomic.Int32
			handler := func(index byte) GUIHandler {
				return func(ctx context.Context, in <-chan GUIAction, send func(syncwire.GUI) bool) {
					if live.Add(1) != 1 {
						t.Error("simultaneous active grants")
					}
					defer live.Add(-1)
					if !send(syncwire.GUI{Type: "ready", Write: true, Scope: [16]byte{index + 1}}) {
						return
					}
					var a GUIAction
					select {
					case <-ctx.Done():
						return
					case a = <-in:
					}
					if a.Type != "attach" {
						t.Error(a.Type)
						return
					}
					n := attached.Add(1)
					if (n == 3 || n == 4) != a.Resume || (a.Resume && a.After != 1) {
						t.Errorf("attach %d resume=%v cursor=%d", n, a.Resume, a.After)
						return
					}
					send(syncwire.GUI{Type: "attached", Resumed: a.Resume})
					text := "other"
					if n == 4 {
						text = "update"
					}
					if index == 0 {
						text = "first"
						if a.Resume {
							text = "tail"
						}
					}
					send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{{Seq: a.After + 1, Kind: "message", Text: text}}})
					send(syncwire.GUI{Type: "checkpoint", From: a.After, Through: a.After + 1})
					send(syncwire.GUI{Type: "state"})
					select {
					case <-ctx.Done():
					case unexpected := <-in:
						t.Error("unexpected action", unexpected.Type)
					}
				}
			}
			tabs := []Tab{{Label: "one", Conversation: handler(0), Activity: func(context.Context) TabActivity { return TabActivity(activity.Load()) }}, {Label: "two", Conversation: handler(1)}}
			links := make(chan string, 1)
			done := make(chan error, 1)
			go func() { done <- ShareWorkspace(ctx, cfg, tabs, func(link string) error { links <- link; return nil }) }()
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case e := <-done:
				t.Fatal(e)
			case url := <-links:
				defer func() { cancel(); <-done }()
				if _, err := chromedp.Run(chrome, chromedp.Navigate(url)); err != nil {
					t.Fatal(err)
				}
			}
			poll := func(expression string) {
				t.Helper()
				if _, err := chromedp.Run(chrome, chromedp.Poll[bool](expression)); err != nil {
					t.Fatal(expression, err)
				}
			}
			change := func(i int) {
				t.Helper()
				if _, e := chromedp.Run(chrome, chromedp.Evaluate[bool](fmt.Sprintf(`(()=>{const s=document.querySelector("#tabs");s.selectedIndex=%d;s.dispatchEvent(new Event("change"));return true})()`, i))); e != nil {
					t.Fatal(e)
				}
			}
			poll(`document.querySelector('#conversation').textContent==='first'`)
			if _, e := chromedp.Run(chrome, chromedp.Evaluate[string](`document.querySelector("#prompt").value="draft"`)); e != nil {
				t.Fatal(e)
			}
			change(1)
			poll(`document.querySelector('#conversation').textContent==='other' && !document.querySelector('#prompt').value`)
			activity.Store(uint32(TabRunning))
			poll(`document.querySelector('#tabs').options[0].text.includes("运行中")`)
			activity.Store(uint32(TabWaiting))
			poll(`document.querySelector('#tabs').options[0].text.includes("待确认") && document.querySelector('#attention:not([hidden]):enabled')?.textContent==="one · 待确认" && !document.querySelector('#pending').childElementCount`)
			activity.Store(uint32(TabIdle))
			poll(`document.querySelector('#tabs').options[0].text==="one" && document.querySelector('#attention').hidden`)
			change(0)
			poll(`document.querySelector('#conversation').textContent==='firsttail' && document.querySelector('#prompt').value==='draft'`)
			change(1)
			poll(`document.querySelector('#conversation').textContent==='otherupdate'`)
			if _, e := chromedp.Run(chrome, chromedp.Reload()); e != nil {
				t.Fatal(e)
			}
			poll(`document.querySelector('#tabs').selectedIndex===1 && document.querySelector('#conversation').textContent==='other' && !document.querySelector('#prompt').value`)
			if attached.Load() != 5 {
				t.Fatal("duplicate attach")
			}
		})
	}
}

// Stall one browser upgrade before admission, then send a syntactically
// valid page with a wrong base. A fresh attach must replace that page.
func TestHedgedUpgradeAndGapBrowser(t *testing.T) {
	_, cfg := publicFixture(t)
	ctx, browser := secureViewer(t, cfg)
	cfg.Lifetime = time.Minute
	var connections atomic.Int32
	f := func(ctx context.Context, in <-chan GUIAction, send func(syncwire.GUI) bool) {
		if !send(syncwire.GUI{Type: "ready"}) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case a := <-in:
			if a.Type != "attach" || a.Resume {
				t.Error("stale resume or replay")
				return
			}
		}
		n := connections.Add(1)
		send(syncwire.GUI{Type: "attached"})
		if n == 1 {
			send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{{Seq: 1, Kind: "message", Text: "OLD"}}})
			send(syncwire.GUI{Type: "checkpoint", Through: 1})
			send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{{Seq: 4, Kind: "message", Text: "INVALID"}}})
			send(syncwire.GUI{Type: "checkpoint", From: 3, Through: 4})
		} else {
			send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{{Seq: 5, Kind: "message", Text: "RECOVERED"}}})
			send(syncwire.GUI{Type: "checkpoint", Through: 5})
			send(syncwire.GUI{Type: "state"})
		}
		select {
		case <-ctx.Done():
		case a := <-in:
			t.Error("unexpected input", a.Type)
		}
	}
	share, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	links := make(chan string, 1)
	go func() { done <- ShareGUI(share, cfg, f, func(link string) error { links <- link; return nil }) }()
	var url string
	select {
	case url = <-links:
	case e := <-done:
		t.Fatal(e)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() { stop(); <-done }()
	if _, e := chromedp.Run(browser, chromedp.Navigate(strings.Split(url, "#")[0])); e != nil {
		t.Fatal(e)
	}
	// Only the first stalled socket is injected. All actual bytes pass
	// through Chromium and the real WSS listener.
	if _, e := chromedp.Run(browser, chromedp.Evaluate[bool](`(()=>{
 const Native=window.WebSocket;
 window.attempts=window.retired=window.sentOnLoser=0;
 window.WebSocket=class extends Native{
 constructor(url){
 if(++window.attempts===1)return {close(){window.retired++},send(){window.sentOnLoser++}};
 super(url);
 }
 };
 return true;
 })()`)); e != nil {
		t.Fatal(e)
	}
	if _, e := chromedp.Run(browser, chromedp.Navigate(url)); e != nil {
		t.Fatal(e)
	}
	if _, e := chromedp.Run(browser, chromedp.Poll[bool](`document.querySelector("#conversation").textContent==="RECOVERED"`)); e != nil {
		t.Fatal(e)
	}
	ok, e := chromedp.Run(browser, chromedp.Evaluate[bool](`window.retired===1 && window.sentOnLoser===0 && window.attempts>=3`))
	if e != nil || !ok || connections.Load() != 2 {
		t.Fatal(ok, e, connections.Load())
	}
}
