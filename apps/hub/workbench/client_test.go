package workbench

import (
	"context"
	"errors"
	"testing"
)

type observer struct {
	Client
	ready, viewing, writing chan struct{}
	input                   <-chan []byte
}

func TestTerminalCursorModeFromScreen(t *testing.T) {
	for _, cfg := range []Config{{}, {Host: "dev@studio"}} {
		if !cfg.ManualCursor(Screen{}) || cfg.ManualCursor(Screen{Renderer: "vt"}) {
			t.Fatalf("only snapshots need manual cursor mode, host=%q", cfg.Host)
		}
	}
}

func (o *observer) Watch(ctx context.Context, t Terminal, emit func(Screen)) error {
	close(o.viewing)
	<-o.ready
	emit(Screen{Lines: []string{"ok"}, ApplicationCursor: true})
	<-ctx.Done()
	return ctx.Err()
}
func (o *observer) Control(ctx context.Context, t Terminal, in <-chan []byte, onReady func()) error {
	o.input = in
	if onReady != nil {
		onReady()
	}
	close(o.writing)
	<-ctx.Done()
	return ctx.Err()
}

func TestViewOwnsInputLifetime(t *testing.T) {
	server := &observer{ready: make(chan struct{}), viewing: make(chan struct{}), writing: make(chan struct{})}
	c := &client{remote: server}
	term := Terminal{ID: "same", Identity: "original"}
	input := make(chan []byte)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	shown := make(chan struct{})
	go func() { done <- c.Watch(ctx, term, func(Screen) { close(shown) }) }()
	<-server.viewing
	unexpected := func() { t.Error("announced unavailable control") }
	if c.Control(t.Context(), term, input, unexpected) == nil {
		t.Fatal("wrote before first screen")
	}
	close(server.ready)
	<-shown
	if c.Control(t.Context(), Terminal{ID: term.ID, Identity: "replaced"}, input, unexpected) == nil {
		t.Fatal("stale target")
	}
	if c.Watch(ctx, term, func(Screen) {}) == nil {
		t.Fatal("two views share the same grant")
	}
	result := make(chan error, 1)
	ready := make(chan struct{})
	go func() { result <- c.Control(t.Context(), term, input, func() { close(ready) }) }()
	<-server.writing
	select {
	case <-ready:
	default:
		t.Fatal("missing backend grant")
	}
	if server.input != input {
		t.Fatalf("lost input stream: %+v", server.input)
	}
	if c.Control(t.Context(), term, input, unexpected) == nil {
		t.Fatal("queued duplicate input")
	}
	stop()
	if !errors.Is(<-done, context.Canceled) || !errors.Is(<-result, context.Canceled) {
		t.Fatal("view cancellation did not reach input")
	}
	if c.Control(t.Context(), term, input, unexpected) == nil {
		t.Fatal("sent after leaving the terminal")
	}
}
