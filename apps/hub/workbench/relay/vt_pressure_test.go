//go:build relaybrowser

package relay

import (
	"bytes"
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"golang.org/x/net/websocket"
)

type floodVT struct{ workbench.Client }

func (floodVT) WatchVT(ctx context.Context, _ workbench.Terminal, emit func(workbench.VTEvent) error) error {
	if err := emit(workbench.VTEvent{Cols: 80, Rows: 24}); err != nil {
		return err
	}
	for i := 1; i <= 16; i++ {
		if err := emit(workbench.VTEvent{Data: bytes.Repeat([]byte{byte(i)}, 65536)}); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return ctx.Err()
}

// The browser's four credits cover whole batches, not their fragments.
// A paused terminal may delay its own bytes but not another channel.
func TestVTSlowViewer(t *testing.T) {
	files, _ := fileGrant(t)
	h := host{client: floodVT{}, vt: true, backend: "hc", files: files, target: workbench.Terminal{ID: "test"}}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	links, done := make(chan string, 1), make(chan error, 1)
	go func() {
		done <- serve(ctx, h, Config{Lifetime: time.Minute}, nil, func(link string) error { links <- link; return nil })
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
	if err := websocket.JSON.Send(ws, map[string]any{"type": "join", "token": u.Fragment, "channels": true, "vt": true}); err != nil {
		t.Fatal(err)
	}
	viewerRead(t, ws, "connected")
	read := func(op byte) []byte {
		t.Helper()
		var f wireFrame
		_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := applicationFrame.Receive(ws, &f); err != nil || !f.binary || len(f.data) < 2 || f.data[0] != 1 || f.data[1] != op {
			t.Fatalf("expected %x, got %x: %v", op, f.data[:min(len(f.data), 4)], err)
		}
		return f.data[2:]
	}
	write := func(b ...byte) {
		t.Helper()
		if err := websocket.Message.Send(ws, b); err != nil {
			t.Fatal(err)
		}
	}
	read(0x3e)
	write(1, 0x3e, 1)
	read(readyData)
	if !bytes.Equal(read(0x3f), []byte{80, 0, 24, 0}) {
		t.Fatal("size")
	}
	preview := func() {
		b := syncwire.AppendBytes([]byte{1, 0x37, 7, 0}, []byte("note.txt"))
		write(append(b, 0)...)
		read(filesData)
		if string(read(0x40)) != "\x07original" {
			t.Fatal("file stream stalled")
		}
	}
	for i := byte(1); i <= 16; i++ {
		a, b := read(0x61), read(0x41)
		if a[0] != i || b[0] != i || !bytes.Equal(append(a[1:], b[1:]...), bytes.Repeat([]byte{i}, 65536)) {
			t.Fatal("lost VT bytes", i)
		}
		if i%4 == 0 {
			preview()
			write(1, 0x3d, 1)
			write(1, 0x3f, i, 0, 0)
			preview()
			write(1, 0x3d, 0)
		}
	}
}
