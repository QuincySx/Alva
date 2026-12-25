//go:build relaybrowser

package relay

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/chromedp/chromedp"
)

type losingTerminal struct {
	*sharedTerminal
	drop chan struct{}
}

func (s losingTerminal) Watch(ctx context.Context, t workbench.Terminal, emit func(workbench.Screen)) error {
	s.watching <- true
	defer func() { s.watching <- false }()
	emit(workbench.Screen{Lines: []string{"ready"}})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.drop:
		return context.Canceled
	}
}

// Exercise the actual embedded viewer with a disposable local project.
// This test needs a headless Chrome installation and no external account.
func TestRelayBrowserFileReconnect(t *testing.T) {
	b, root := fileGrant(t)
	term := losingTerminal{&sharedTerminal{watching: make(chan bool, 8)}, make(chan struct{})}
	h := host{files: b, backend: "hc", device: "test", target: workbench.Terminal{ID: "t1"}, client: term}
	ctx, stop := context.WithTimeout(t.Context(), 35*time.Second)
	links := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, h, Config{Lifetime: time.Minute}, nil, func(url string) error { links <- url; return nil })
	}()
	var url string
	select {
	case url = <-links:
	case e := <-done:
		stop()
		t.Fatal(e)
	case <-ctx.Done():
		stop()
		t.Fatal("no invitation")
	}
	defer func() { stop(); <-done }()
	chrome, cancel := chromedp.NewContext(ctx)
	defer cancel()
	run := func(action chromedp.Action[chromedp.Void]) {
		t.Helper()
		if _, err := chromedp.Run(chrome, action); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(text string) {
		t.Helper()
		if _, err := chromedp.Run(chrome, chromedp.Poll[bool]("document.querySelector('#file-pane').open && document.querySelector('#file-rows pre')?.textContent === '"+text+"'")); err != nil {
			t.Fatal(err)
		}
	}
	run(chromedp.Navigate(url))
	run(chromedp.WaitVisible("#files"))
	run(chromedp.Click("#files"))
	run(chromedp.Click("#file-rows button:not(.folder)"))
	wait("original")
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("live update"), 0600); err != nil {
		t.Fatal(err)
	}
	wait("live update")
	// Drop the host's observation, causing the real WebSocket to close.
	assertEvent(t, term.watching, true)
	term.drop <- struct{}{}
	assertEvent(t, term.watching, false)
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("after reconnect"), 0600); err != nil {
		t.Fatal(err)
	}
	assertEvent(t, term.watching, true)
	wait("after reconnect")
}

// Run the shipped browser against a real TLS relay. The split lands in
// the middle of a UTF-8 character; decode only after joining raw fragments.
func TestChannelBrowserEncryptedStream(t *testing.T) {
	c, cfg := publicFixture(t)
	ctx, chrome := secureViewer(t, cfg)
	files, root := fileGrant(t)
	const end = "界尾!"
	data := make([]byte, 65536-len(end))
	for i := range data {
		data[i] = 'x'
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), append(data, end...), 0600); err != nil {
		t.Fatal(err)
	}
	term := &sharedTerminal{watching: make(chan bool, 4)}
	h := host{client: term, files: files, backend: "hc", target: workbench.Terminal{ID: "t"}}
	run, stop := context.WithCancel(ctx)
	links, done := make(chan string, 1), make(chan error, 1)
	go func() { done <- c.share(run, h, time.Minute, func(link string) error { links <- link; return nil }) }()
	var link string
	select {
	case link = <-links:
	case err := <-done:
		stop()
		t.Fatal(err)
	case <-ctx.Done():
		stop()
		t.Fatal(ctx.Err())
	}
	defer func() { stop(); <-done }()
	for _, a := range []chromedp.Action[chromedp.Void]{
		chromedp.Navigate(link), chromedp.WaitVisible("#files"), chromedp.Click("#files"), chromedp.Click("#file-rows button:not(.folder)"),
	} {
		if _, err := chromedp.Run(chrome, a); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := chromedp.Run(chrome, chromedp.Poll[bool](`document.querySelector('#screen').textContent.includes("vt-shell") && document.querySelector('#file-rows pre')?.textContent==="x".repeat(65529)+"界尾!"`)); err != nil {
		t.Fatal(err)
	}
}
