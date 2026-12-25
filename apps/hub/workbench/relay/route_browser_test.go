//go:build relaybrowser

package relay

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/chromedp/chromedp"
	"golang.org/x/net/websocket"
)

func TestRouteBrowser(t *testing.T) {
	_, cfg := publicFixture(t)
	keys := httpsFixture(t)
	cfg.Listen, cfg.CertFile, cfg.KeyFile, cfg.AutoRoute, cfg.Lifetime = keys.Listen, keys.CertFile, keys.KeyFile, true, time.Minute
	ctx, b := secureViewer(t, cfg)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var seq, live atomic.Int32
	cut := make(chan struct{})
	h := func(ctx context.Context, in <-chan GUIAction, send func(syncwire.GUI) bool) {
		if live.Add(1) != 1 {
			t.Error("overlapping viewers")
		}
		defer live.Add(-1)
		n := seq.Add(1)
		send(syncwire.GUI{Type: "ready", Write: true, Scope: [16]byte{1}})
		var a GUIAction
		select {
		case <-ctx.Done():
			return
		case a = <-in:
		}
		if a.Type != "attach" || int32(a.After) != n-1 {
			t.Errorf("attach %d %v after %d", n, a.Type, a.After)
			return
		}
		send(syncwire.GUI{Type: "attached", Resumed: a.Resume})
		send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{{Seq: uint64(n), Kind: "message", Text: fmt.Sprint(n)}}})
		send(syncwire.GUI{Type: "checkpoint", From: a.After, Through: uint64(n)})
		send(syncwire.GUI{Type: "state"})
		if n == 1 {
			select {
			case <-ctx.Done():
			case <-cut:
			}
			return
		}
		<-ctx.Done()
	}
	ch := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- ShareGUI(ctx, cfg, h, func(link string) error { ch <- link; return nil }) }()
	var link string
	select {
	case e := <-done:
		t.Fatal(e)
	case link = <-ch:
	}
	defer func() { stop(); <-done }()
	poll := func(route, text string) {
		t.Helper()
		if _, err := chromedp.Run(b, chromedp.Poll[bool](fmt.Sprintf(`document.querySelector('#route-name').textContent===%q && document.querySelector('#conversation').textContent===%q`, route, text), chromedp.WithPollingTimeout(7*time.Second))); err != nil {
			var info string
			info, _ = chromedp.Run(b, chromedp.Evaluate[string](`document.querySelector("#route-name").textContent+" "+document.querySelector("#history").textContent+" "+document.querySelector("#conversation").textContent`))
			t.Fatalf("%v: %d %s", err, seq.Load(), info)
		}
		t.Log(route, text)
	}
	if _, e := chromedp.Run(b, chromedp.Navigate(link)); e != nil {
		t.Fatal(e)
	}
	poll("局域网直连", "1")
	close(cut)
	poll("公网中继", "12")
	if _, e := chromedp.Run(b, chromedp.Evaluate[bool](`window.dispatchEvent(new Event('online'))`)); e != nil {
		t.Fatal(e)
	}
	poll("局域网直连", "123")
}

func TestDevProxyBrowser(t *testing.T) {
	_, cfg := publicFixture(t)
	cfg.Lifetime = time.Minute
	ctx, b := secureViewer(t, cfg)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var calls atomic.Int32
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != r.Context().Value(http.LocalAddrContextKey).(net.Addr).String() || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected authority or credentials")
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<body>loading<script>
 document.cookie="private=1";
 Promise.all([fetch("/save?q=1",{method:"POST",body:"once",headers:{Authorization:"Bearer private"}}).then(x=>x.text()),fetch("/asset").then(x=>x.text()),new Promise(resolve=>{window.ws=new WebSocket("ws://"+location.host+"/hmr","vite-hmr");ws.onopen=()=>ws.send("reload");ws.onmessage=e=>resolve(e.data);ws.onclose=()=>window.closedHMR=true})]).then(x=>document.body.textContent=x.join(":"))</script>`)
		case "/save":
			calls.Add(1)
			body, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "%s%s", body, r.URL.Query().Get("q"))
		case "/asset":
			io.WriteString(w, strings.Repeat("a", 200000))
		case "/hmr":
			websocket.Handler(func(ws *websocket.Conn) {
				var m string
				if websocket.Message.Receive(ws, &m) == nil {
					websocket.Message.Send(ws, m)
					websocket.Message.Receive(ws, &m)
				}
			}).ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer app.Close()
	ch := make(chan string, 1)
	done := make(chan error, 2)
	announce := func(link string) error { ch <- link; return nil }
	next := func() string {
		select {
		case e := <-done:
			t.Fatal(e)
		case raw := <-ch:
			return raw
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return ""
	}
	go func() { done <- ShareDevPort(ctx, cfg, app.Listener.Addr().(*net.TCPAddr).Port, announce) }()
	invite := next()
	go func() { done <- OpenDevPort(ctx, cfg.Server, cfg.CAFile, strings.NewReader(invite), announce) }()
	addr := next()
	if _, e := chromedp.Run(b, chromedp.Navigate(addr)); e != nil {
		t.Fatal(e)
	}
	if _, e := chromedp.Run(b, chromedp.Poll[bool](`document.body.innerText==="once1:"+"a".repeat(200000)+":reload"`, chromedp.WithPollingTimeout(8*time.Second))); e != nil {
		info, _ := chromedp.Run(b, chromedp.Evaluate[string](`document.body.innerText.slice(0,80)+" "+window.ws?.readyState`))
		t.Fatalf("%v %s", e, info)
	}
	cancel()
	if _, e := chromedp.Run(b, chromedp.Poll[bool](`!!window.closedHMR`)); e != nil {
		t.Fatal(e)
	}
	<-done
	<-done
	if calls.Load() != 1 {
		t.Fatal("side effect count", calls.Load())
	}
	t.Log("POST once, 200000 byte asset, vite-hmr socket, cancelled on revoke")
}
