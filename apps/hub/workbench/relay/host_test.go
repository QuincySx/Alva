package relay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/projectfiles"
)

type sharedTerminal struct {
	workbench.Client
	watching, controlling chan bool
	keys                  chan string
	rejectControl         atomic.Bool
}

func (s *sharedTerminal) Watch(ctx context.Context, t workbench.Terminal, emit func(workbench.Screen)) error {
	s.watching <- true
	defer func() { s.watching <- false }()
	emit(workbench.Screen{Lines: []string{"vt-shell$"}, CursorVisible: true, CursorX: 9, ApplicationCursor: true})
	<-ctx.Done()
	return ctx.Err()
}

func (s *sharedTerminal) Control(ctx context.Context, t workbench.Terminal, input <-chan []byte, onReady func()) error {
	s.controlling <- true
	defer func() { s.controlling <- false }()
	if s.rejectControl.Load() {
		return errors.New("control busy")
	}
	onReady()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case data := <-input:
			s.keys <- string(data)
		}
	}
}

func startTestShare(t *testing.T, allow bool, lifetime time.Duration) (*sharedTerminal, *url.URL, context.CancelFunc, <-chan error) {
	t.Helper()
	return startScopedShare(t, allow, lifetime, nil)
}

func startScopedShare(t *testing.T, allow bool, lifetime time.Duration, files *projectfiles.Browser) (*sharedTerminal, *url.URL, context.CancelFunc, <-chan error) {
	t.Helper()
	s := &sharedTerminal{watching: make(chan bool, 8), controlling: make(chan bool, 8), keys: make(chan string, 8)}
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	links := make(chan string, 1)
	done := make(chan error, 1)
	h := host{files: files, backend: "hc", device: "test", target: workbench.Terminal{ID: "t1", Identity: "term_fixture"}, client: s, allowInput: allow}
	go func() {
		done <- serve(ctx, h, Config{Lifetime: lifetime}, nil, func(link string) error { links <- link; return nil })
	}()
	select {
	case raw := <-links:
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() != "127.0.0.1" || len(u.Fragment) != 43 || u.RawQuery != "" {
			t.Fatal("invalid loopback invitation")
		}
		return s, u, stop, done
	case err := <-done:
		t.Fatalf("early exit %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("host registration timed out")
	}
	panic("unreachable")
}

type viewerMessage struct {
	Seq, Base          uint64
	Type, Target       string
	Active, CanControl bool
	Screen             workbench.Screen
}

func viewerRead(t *testing.T, c *websocket.Conn, want string) viewerMessage {
	t.Helper()
	var got viewerMessage
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := websocket.JSON.Receive(c, &got); err != nil || got.Type != want {
		t.Fatalf("expected %q got %q err=%v", want, got.Type, err)
	}
	return got
}

func viewerSend(t *testing.T, c *websocket.Conn, data string) {
	t.Helper()
	if err := websocket.Message.Send(c, data); err != nil {
		t.Fatal(err)
	}
}

func joinShare(t *testing.T, u *url.URL, allow bool) *websocket.Conn {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, err := websocket.Dial("ws://"+u.Host+"/viewer", "", "http://"+u.Host)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := websocket.JSON.Send(conn, map[string]string{"type": "join", "token": u.Fragment}); err != nil {
			t.Fatal(err)
		}
		var state viewerMessage
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := websocket.JSON.Receive(conn, &state); err != nil {
			t.Fatal(err)
		}
		if state.Type == "busy" && time.Now().Before(deadline) {
			conn.Close()
			time.Sleep(25 * time.Millisecond)
			continue
		}
		if state.Type != "connected" {
			t.Fatalf("failed to pair: %s", state.Type)
		}
		msg := viewerRead(t, conn, "ready")
		if msg.Target != "t1" || msg.CanControl != allow {
			t.Fatalf("grant mismatch %+v", msg)
		}
		if screen := viewerRead(t, conn, "screen").Screen; len(screen.Lines) != 1 || screen.Lines[0] != "vt-shell$" || !screen.CursorVisible {
			t.Fatal("missing terminal grid")
		}
		return conn
	}
}

func assertEvent[T comparable](t *testing.T, ch <-chan T, want T) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("got %v expected %v", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("missing event %v", want)
	}
}

func TestRelaySessionLifetimeAndTerminalScope(t *testing.T) {
	s, u, stop, done := startTestShare(t, true, time.Minute)
	for _, path := range []string{"/", "/viewer.css", "/viewer.js", "/v1/sessions", "/?key=x"} {
		resp, err := http.Get("http://" + u.Host + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := http.StatusOK
		switch path {
		case "/v1/sessions":
			want = http.StatusNotFound
		case "/?key=x":
			want = http.StatusForbidden
		}
		if err != nil || resp.StatusCode != want || strings.Contains(string(body), u.Fragment) || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatal(path, resp.StatusCode, err)
		}
	}
	if len(s.watching) != 0 {
		t.Fatal("started observation without viewer")
	}
	c := joinShare(t, u, true)
	assertEvent(t, s.watching, true)
	viewerSend(t, c, `{"type":"key","key":"Enter"}`)
	if viewerRead(t, c, "control").Active || len(s.controlling) > 0 {
		t.Fatal("write before grant")
	}
	viewerSend(t, c, `{"type":"control"}`)
	if !viewerRead(t, c, "control").Active {
		t.Fatal("not controlling")
	}
	assertEvent(t, s.controlling, true)
	for _, msg := range []string{`{"type":"text","text":"中文"}`, `{"type":"key","key":"Down"}`, `{"type":"key","key":"Ctrl+C"}`} {
		viewerSend(t, c, msg)
	}
	for _, expected := range []string{"中文", "\x1bOB", "\x03"} {
		assertEvent(t, s.keys, expected)
	}
	viewerSend(t, c, `{"type":"paste","text":"invalid\nnext"}`)
	if viewerRead(t, c, "control").Active {
		t.Fatal("unsafe paste retained control")
	}
	viewerRead(t, c, "error")
	assertEvent(t, s.controlling, false)
	viewerSend(t, c, `{"type":"control"}`)
	viewerRead(t, c, "control")
	assertEvent(t, s.controlling, true)
	c.Close()
	assertEvent(t, s.controlling, false)
	assertEvent(t, s.watching, false)
	second := joinShare(t, u, true)
	assertEvent(t, s.watching, true)
	viewerSend(t, second, `{"type":"text","text":"late"}`)
	if viewerRead(t, second, "control").Active || len(s.keys) > 0 || len(s.controlling) > 0 {
		t.Fatal("stale input on reattach")
	}
	stop()
	assertEvent(t, s.watching, false)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown stuck")
	}
}

func TestRelayReadOnlyAndExpiry(t *testing.T) {
	s, u, _, done := startTestShare(t, false, 1500*time.Millisecond)
	c := joinShare(t, u, false)
	assertEvent(t, s.watching, true)
	viewerSend(t, c, `{"type":"control"}`)
	if viewerRead(t, c, "control").Active || len(s.controlling) > 0 {
		t.Fatal("read-only elevated")
	}
	viewerRead(t, c, "error")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("share outlived deadline")
	}
	assertEvent(t, s.watching, false)
}

func TestRelayRejectsTargetOverride(t *testing.T) {
	s, u, _, _ := startTestShare(t, true, time.Minute)
	c := joinShare(t, u, true)
	assertEvent(t, s.watching, true)
	viewerSend(t, c, `{"type":"control","target":"another"}`)
	assertEvent(t, s.watching, false)
	if len(s.controlling) > 0 {
		t.Fatal("target override accepted")
	}
}

func TestRelayDeniedControlNeverAnnouncesWritable(t *testing.T) {
	s, u, _, _ := startTestShare(t, true, time.Minute)
	s.rejectControl.Store(true)
	c := joinShare(t, u, true)
	viewerSend(t, c, `{"type":"control"}`)
	if viewerRead(t, c, "control").Active {
		t.Fatal("control announced before backend accepted")
	}
	viewerRead(t, c, "error")
	assertEvent(t, s.controlling, true)
	assertEvent(t, s.controlling, false)
	viewerSend(t, c, `{"type":"text","text":"ignored"}`)
	if viewerRead(t, c, "control").Active || len(s.keys) != 0 {
		t.Fatal("accepted input after backend refusal")
	}
}
