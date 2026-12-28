package relay

import (
	"bytes"
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"golang.org/x/net/websocket"
)

func TestTerminalReadyWire(t *testing.T) {
	h := host{device: "mac", allowInput: true, target: workbench.Terminal{ID: "t1", Title: "shell"}}
	// Existing viewers read four length-prefixed strings, including the
	// service field between the device and the target.
	want := []byte("\x01\x30\x06\x03mac\x02hc\x02t1\x05shell")
	if got := h.readyData(true); !bytes.Equal(got, want) {
		t.Fatalf("unexpected terminal ready message %q", got)
	}
}

func TestChannelCommands(t *testing.T) {
	for _, b := range [][]byte{{1, 0x34, 1, 1}, {1, 0x35, 1}, {1, 0x36, 1, 0, 1, '.', 0}, {1, 0x37, 1, 0, 1, 'a', 0}, {1, 0x38}, {1, 0x39}, {1, 0x3a, 0, 2, 'U', 'p'}, {1, 0x3b, 1, 'x'}, {1, 0x3c, 1, 'y'}, {1, 0x3d, 1}} {
		if a, e := terminalAction(b); e != nil || a.Type == "" {
			t.Fatal(b, e)
		}
		for i := range b {
			if _, e := terminalAction(b[:i]); e == nil {
				t.Fatal("accepted prefix", b, i)
			}
		}
		if _, e := terminalAction(append(b, 0)); e == nil {
			t.Fatal("accepted suffix")
		}
	}
	for _, bad := range [][]byte{{2, 0x38}, {1, 0x25}, {1, 0x80}, {1, 0x40}, {1, 0x3b, 1, 255}, {1, 0x34, 1, 2}, {1, 0x35, 128, 0}, {1, 0x37, 1, 100, 1, 'a', 0}} {
		if _, e := terminalAction(bad); e == nil {
			t.Fatal(bad)
		}
	}
}

type burstClient struct {
	workbench.Client
	burst, done chan struct{}
}

func (c burstClient) Watch(ctx context.Context, _ workbench.Terminal, emit func(workbench.Screen)) error {
	emit(workbench.Screen{Lines: []string{"first"}})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.burst:
	}
	for i := 0; i < 1000; i++ {
		emit(workbench.Screen{Lines: []string{"obsolete"}})
	}
	emit(workbench.Screen{Lines: []string{"last"}})
	close(c.done)
	<-ctx.Done()
	return ctx.Err()
}

func TestFrameBackpressureAllowsFileStream(t *testing.T) {
	b, _ := fileGrant(t)
	c := burstClient{burst: make(chan struct{}), done: make(chan struct{})}
	h := host{client: c, files: b, target: workbench.Terminal{ID: "t"}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	links, done := make(chan string, 1), make(chan error, 1)
	go func() {
		done <- serve(ctx, h, Config{Lifetime: time.Minute}, nil, func(s string) error { links <- s; return nil })
	}()
	var raw string
	select {
	case raw = <-links:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() { cancel(); <-done }()
	u, _ := url.Parse(raw)
	ws, err := websocket.Dial("ws://"+u.Host+"/viewer", "", "http://"+u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetDeadline(time.Now().Add(5 * time.Second))
	if err := websocket.JSON.Send(ws, map[string]any{"type": "join", "token": u.Fragment, "channels": true}); err != nil {
		t.Fatal(err)
	}
	viewerRead(t, ws, "connected")
	read := func(op byte) []byte {
		t.Helper()
		var f wireFrame
		if err := applicationFrame.Receive(ws, &f); err != nil || !f.binary || len(f.data) < 2 || f.data[0] != 1 || f.data[1] != op {
			t.Fatal(op, err, f.data)
		}
		return f.data[2:]
	}
	write := func(b []byte) {
		if err := websocket.Message.Send(ws, b); err != nil {
			t.Fatal(err)
		}
	}
	read(readyData)
	if !bytes.Contains(read(0x80), []byte("first")) {
		t.Fatal("missing first")
	}
	close(c.burst)
	select {
	case <-c.done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// No ACK yet. Even a burst cannot get ahead of the file response.
	preview := []byte{1, 0x37, 7, 0}
	preview = syncwire.AppendBytes(preview, []byte("note.txt"))
	write(append(preview, 0))
	meta := read(filesData)
	if meta[0] != 7 || meta[1] != 16 || bytes.Contains(meta, []byte("original")) {
		t.Fatal(meta)
	}
	if b := read(0x40); string(b) != "\x07original" {
		t.Fatal(b)
	}
	write([]byte{1, 0x34, 1, 0})
	if got := read(0x80); got[0] != 2 || !strings.Contains(string(got), "last") {
		t.Fatal(got)
	}
}
