//go:build relaybrowser

package relay

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/chromedp/chromedp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRejectOversizedInputBrowser(t *testing.T) {
	ctx, end := context.WithTimeout(t.Context(), 35*time.Second)
	defer end()
	chrome, stop := chromedp.NewContext(ctx)
	defer stop()
	var attached, submitted atomic.Int32
	f := func(ctx context.Context, in <-chan GUIAction, send func(syncwire.GUI) bool) {
		send(syncwire.GUI{Type: "ready", Write: true, Scope: [16]byte{1}})
		select {
		case <-ctx.Done():
			return
		case <-in:
			attached.Add(1)
		}
		send(syncwire.GUI{Type: "attached"})
		send(syncwire.GUI{Type: "checkpoint"})
		send(syncwire.GUI{Type: "state"})
		select {
		case <-ctx.Done():
			return
		case a := <-in:
			if a.Text != "ok" || a.Seq != 1 {
				t.Error("unexpected submit", a.Seq)
			}
			submitted.Add(1)
			<-ctx.Done()
		}
	}
	links := make(chan string, 1)
	share, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- ShareGUI(share, Config{Lifetime: time.Minute, AllowInput: true}, f, func(s string) error { links <- s; return nil })
	}()
	defer func() { cancel(); <-done }()
	select {
	case link := <-links:
		if _, err := chromedp.Run(chrome, chromedp.Navigate(link)); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("!document.querySelector('#send').disabled")); err != nil {
		t.Fatal(err)
	}
	_, e := chromedp.Run(chrome, chromedp.Evaluate[bool]("(()=>{document.querySelector('#prompt').value='测'.repeat(5500);document.querySelector('#send').click();return true})()"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = chromedp.Run(chrome, chromedp.Poll[bool](`document.querySelector("#error").textContent.includes("16 KiB") && !document.querySelector("#send").disabled && document.querySelector("#prompt").value.length===5500`)); e != nil {
		t.Fatal(e)
	}
	if _, e = chromedp.Run(chrome, chromedp.Evaluate[bool](`(()=>{document.querySelector("#prompt").value="ok";document.querySelector("#send").click();return true})()`)); e != nil {
		t.Fatal(e)
	}
	for submitted.Load() == 0 && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	if submitted.Load() != 1 || attached.Load() != 1 {
		t.Fatal("lost connection", submitted.Load(), attached.Load())
	}
}

type delayedTerminal struct{ workbench.Client }

func (delayedTerminal) Watch(ctx context.Context, _ workbench.Terminal, emit func(workbench.Screen)) error {
	emit(workbench.Screen{Lines: []string{"seen"}})
	<-ctx.Done()
	return ctx.Err()
}
func (delayedTerminal) WatchVT(ctx context.Context, _ workbench.Terminal, emit func(workbench.VTEvent) error) error {
	emit(workbench.VTEvent{Cols: 80, Rows: 24})
	time.Sleep(time.Second)
	emit(workbench.VTEvent{Data: []byte("seen")})
	<-ctx.Done()
	return ctx.Err()
}
func TestInitialHiddenBrowser(t *testing.T) {
	for _, vt := range []bool{false, true} {
		t.Run(map[bool]string{true: "vt", false: "grid"}[vt], func(t *testing.T) {
			t.Parallel()
			ctx, end := context.WithTimeout(t.Context(), 30*time.Second)
			defer end()
			chrome, stop := chromedp.NewContext(ctx)
			defer stop()
			links := make(chan string, 1)
			share, cancel := context.WithCancel(ctx)
			done := make(chan error, 1)
			go func() {
				done <- serve(share, host{backend: "hc", vt: vt, client: delayedTerminal{}}, Config{Lifetime: time.Minute}, nil, func(s string) error { links <- s; return nil })
			}()
			var link string
			select {
			case link = <-links:
			case e := <-done:
				cancel()
				t.Fatal(e)
			case <-ctx.Done():
				cancel()
				t.Fatal(ctx.Err())
			}
			defer func() { cancel(); <-done }()
			if _, e := chromedp.Run(chrome, chromedp.Navigate(strings.Split(link, "#")[0])); e != nil {
				t.Fatal(e)
			}
			_, e := chromedp.Run(chrome, chromedp.Evaluate[bool]("(()=>{Object.defineProperty(document,'hidden',{value:true,configurable:true});return true})()"))
			if e != nil {
				t.Fatal(e)
			}
			if _, e := chromedp.Run(chrome, chromedp.Navigate(link)); e != nil {
				t.Fatal(e)
			}
			if _, e := chromedp.Run(chrome, chromedp.Poll[bool](`document.hidden && document.querySelector("#status").textContent==="已连接"`)); e != nil {
				t.Fatal(e)
			}
			// Wait beyond the original 15-second handshake deadline with VT paused.
			time.Sleep(16 * time.Second)
			ok, e := chromedp.Run(chrome, chromedp.Evaluate[bool](`(()=>{delete document.hidden;document.dispatchEvent(new Event("visibilitychange"));return document.querySelector("#status").textContent==="已连接"})()`))
			if e != nil || !ok {
				t.Fatal("background handshake timed out", e)
			}
			if _, e := chromedp.Run(chrome, chromedp.Poll[bool](`document.querySelector("#screen").textContent.includes("seen")`)); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestGenUIBrowser(t *testing.T) {
	t.Run("write", func(t *testing.T) { checkGenUIBrowser(t, true) })
	t.Run("readonly", func(t *testing.T) { checkGenUIBrowser(t, false) })
}
func checkGenUIBrowser(t *testing.T, write bool) {
	ctx, end := context.WithTimeout(t.Context(), 35*time.Second)
	defer end()
	chrome, stop := chromedp.NewContext(ctx)
	defer stop()
	commit := make(chan struct{})
	var attached, submitted atomic.Int32
	f := func(ctx context.Context, in <-chan GUIAction, send func(syncwire.GUI) bool) {
		ready := syncwire.GUI{Type: "ready", Write: write}
		if write {
			ready.Scope = [16]byte{1}
		}
		send(ready)
		select {
		case <-ctx.Done():
			return
		case <-in:
			attached.Add(1)
		}
		send(syncwire.GUI{Type: "attached"})
		const sample = "```alva-ui\nv1|test|工作区\nfact|通过|128\nchoose|分支|main|dev\nask|重新测试\n```"
		send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{
			{Seq: 1, Kind: "input", Text: sample},
			{Seq: 2, Kind: "message", Text: strings.Replace(sample, "ask|重新测试", "ask|重新测试|隐藏参数", 1)},
			{Seq: 3, Kind: "message_delta", Text: "```alva-"},
			{Seq: 4, Kind: "message_delta", Text: "ui\nv1|test|工作区\nfact|通过|128\nask|尚未完成"},
		}})
		send(syncwire.GUI{Type: "checkpoint", Through: 4})
		select {
		case <-ctx.Done():
			return
		case <-commit:
		}
		send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{{Seq: 5, Kind: "message", Text: sample}}})
		send(syncwire.GUI{Type: "checkpoint", From: 4, Through: 5})
		send(syncwire.GUI{Type: "state"})
		select {
		case <-ctx.Done():
			return
		case a := <-in:
			if a.Text != "原文\n重新测试 · 分支：dev" || a.Seq != 1 {
				t.Error("unexpected submit", a.Seq)
			}
			submitted.Add(1)
			<-ctx.Done()
		}
	}
	links := make(chan string, 1)
	share, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- ShareGUI(share, Config{Lifetime: time.Minute, AllowInput: write}, f, func(s string) error { links <- s; return nil })
	}()
	defer func() { cancel(); <-done }()
	select {
	case link := <-links:
		if _, err := chromedp.Run(chrome, chromedp.Navigate(link)); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool](`(()=>{const s=document.querySelector(".action-sheet[aria-busy]");return !!s && s.textContent.includes("128") && !s.textContent.includes("尚未") && !s.querySelector("button,select")})()`)); err != nil {
		t.Fatal(err)
	}
	close(commit)
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool](`!document.querySelector(".action-sheet[aria-busy]")`)); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool](`document.querySelector(".action-sheet strong")?.textContent==="工作区"`)); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(chrome, chromedp.Evaluate[bool](`(()=>{if(document.querySelectorAll(".action-sheet").length!==1)throw Error("rendered untrusted source");return true})()`)); err != nil {
		t.Fatal(err)
	}
	if !write {
		if _, err := chromedp.Run(chrome, chromedp.Evaluate[bool](`(()=>{if(document.querySelector(".action-sheet button, .action-sheet select")||!document.querySelector("#compose").hidden)throw Error("controls on read-only link");return true})()`)); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("!document.querySelector('#send').disabled")); err != nil {
		t.Fatal(err)
	}
	_, e := chromedp.Run(chrome, chromedp.Evaluate[bool](`(()=>{document.querySelector("#prompt").value="原文";document.querySelector(".action-sheet select").value="dev";document.querySelector(".action-sheet button").click();return true})()`))
	if e != nil {
		t.Fatal(e)
	}
	if submitted.Load() != 0 {
		t.Fatal("sent without confirmation")
	}
	if _, e = chromedp.Run(chrome, chromedp.Evaluate[bool](`(()=>{document.querySelector("#send").click();return true})()`)); e != nil {
		t.Fatal(e)
	}
	for submitted.Load() == 0 && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	if submitted.Load() != 1 || attached.Load() != 1 {
		t.Fatal("lost connection", submitted.Load(), attached.Load())
	}
}
