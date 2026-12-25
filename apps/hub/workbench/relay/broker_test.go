package relay

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/platform/system/loopback"
	"golang.org/x/net/websocket"
)

type brokerFixture struct {
	broker                      *Broker
	address, hostKey, viewerKey string
}

func startBroker(t *testing.T) brokerFixture {
	t.Helper()
	hostKey, err := loopback.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	viewerKey, err := loopback.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	b := NewBroker(addr, hostKey, viewerKey)
	s := &http.Server{Handler: b, ReadHeaderTimeout: 3 * time.Second}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	t.Cleanup(func() {
		_ = s.Close()
		_ = b.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	return brokerFixture{b, addr, hostKey, viewerKey}
}

func (f brokerFixture) open(t *testing.T, path string) *websocket.Conn {
	t.Helper()
	cfg, err := websocket.NewConfig("ws://"+f.address+path, "http://"+f.address)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ws, err := cfg.DialContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	if err := ws.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return ws
}

func brokerSend(t *testing.T, ws *websocket.Conn, msg string) {
	t.Helper()
	if err := websocket.Message.Send(ws, msg); err != nil {
		t.Fatal(err)
	}
}

func brokerRead(t *testing.T, ws *websocket.Conn) string {
	t.Helper()
	var data []byte
	if err := textFrame.Receive(ws, &data); err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func brokerClosed(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	var data []byte
	err := websocket.Message.Receive(ws, &data)
	var nerr net.Error
	if err == nil || errors.As(err, &nerr) && nerr.Timeout() {
		t.Fatalf("expected a closed socket, got %d bytes, error %v", len(data), err)
	}
}

func (f brokerFixture) join(t *testing.T, path, token, want string) *websocket.Conn {
	t.Helper()
	ws := f.open(t, path)
	brokerSend(t, ws, `{"type":"join","token":"`+token+`"}`)
	if got := brokerRead(t, ws); got != `{"type":"`+want+`"}` {
		t.Fatalf("expected %s, got %q", want, got)
	}
	return ws
}

func (f brokerFixture) pair(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	h := f.join(t, "/host", f.hostKey, "waiting")
	v := f.join(t, "/viewer", f.viewerKey, "connected")
	if got := brokerRead(t, h); got != `{"type":"connected"}` {
		t.Fatalf("host status %q", got)
	}
	return h, v
}

func TestBrokerSessionIsolation(t *testing.T) {
	f := startBroker(t)
	brokerClosed(t, f.join(t, "/viewer", f.viewerKey, "busy"))
	brokerClosed(t, f.join(t, "/host", f.viewerKey, "denied"))
	h := f.join(t, "/host", f.hostKey, "waiting")
	brokerClosed(t, f.join(t, "/viewer", f.hostKey, "denied"))
	brokerClosed(t, f.join(t, "/host", f.hostKey, "busy"))
	v := f.join(t, "/viewer", f.viewerKey, "connected")
	if got := brokerRead(t, h); got != `{"type":"connected"}` {
		t.Fatal(got)
	}
	brokerClosed(t, f.join(t, "/viewer", f.viewerKey, "busy"))

	screen := `{ "type":"screen","lines":["中文🙂","  42"] }`
	keys := `{"type":"key","value":"\\u001b[A"}`
	brokerSend(t, h, screen)
	brokerSend(t, v, keys)
	if brokerRead(t, v) != screen || brokerRead(t, h) != keys {
		t.Fatal("changed message or direction")
	}
	_ = v.Close()
	brokerClosed(t, h)
	h, v = f.pair(t)
	brokerSend(t, v, `{"type":"new"}`)
	if got := brokerRead(t, h); got != `{"type":"new"}` {
		t.Fatal("old message replayed")
	}
	_ = h.Close()
	brokerClosed(t, v)
}

func TestBrokerConcurrentViewers(t *testing.T) {
	f := startBroker(t)
	h := f.join(t, "/host", f.hostKey, "waiting")
	clients := make([]*websocket.Conn, 8)
	for i := range clients {
		clients[i] = f.open(t, "/viewer")
	}
	start := make(chan struct{})
	replies := make(chan error, len(clients))
	for _, ws := range clients {
		go func() { <-start; replies <- websocket.Message.Send(ws, `{"type":"join","token":"`+f.viewerKey+`"}`) }()
	}
	close(start)
	for range clients {
		if err := <-replies; err != nil {
			t.Fatal(err)
		}
	}
	var viewer *websocket.Conn
	for _, ws := range clients {
		switch brokerRead(t, ws) {
		case `{"type":"connected"}`:
			if viewer != nil {
				t.Fatal("admitted two viewers")
			}
			viewer = ws
		case `{"type":"busy"}`:
			brokerClosed(t, ws)
		default:
			t.Fatal("unexpected status")
		}
	}
	if viewer == nil || brokerRead(t, h) != `{"type":"connected"}` {
		t.Fatal("no pair")
	}
	brokerSend(t, viewer, `{"type":"ping"}`)
	if brokerRead(t, h) != `{"type":"ping"}` {
		t.Fatal("another viewer took over")
	}
}

func TestBrokerOriginAndHandshake(t *testing.T) {
	f := startBroker(t)
	for _, tc := range []struct{ path, origin, site string }{
		{"/host", "http://localhost:3333", ""},
		{"/viewer", "https://" + f.address, ""},
		{"/viewer", "http://" + f.address, "cross-site"},
		{"/viewer?token=secret", "http://" + f.address, ""},
		{"/other", "http://" + f.address, ""},
	} {
		cfg, err := websocket.NewConfig("ws://"+f.address+tc.path, tc.origin)
		if err != nil {
			t.Fatal(err)
		}
		if tc.site != "" {
			cfg.Header.Set("Sec-Fetch-Site", tc.site)
		}
		if ws, err := cfg.DialContext(t.Context()); err == nil {
			_ = ws.Close()
			t.Fatal("accepted invalid upgrade", tc)
		}
	}
	for _, bad := range []string{
		`{"type":"join","token":"` + f.hostKey + `","extra":true}`,
		`{"type":"join","type":"join","token":"` + f.hostKey + `"}`,
		`{"type":"connected","token":"` + f.hostKey + `"}`,
	} {
		ws := f.open(t, "/host")
		brokerSend(t, ws, bad)
		if brokerRead(t, ws) != `{"type":"denied"}` {
			t.Fatal("accepted invalid join")
		}
		brokerClosed(t, ws)
	}
}

func TestBrokerRejectsNonApplicationMessages(t *testing.T) {
	for _, data := range []string{
		`{"type":"join"}`, `{"type":"waiting"}`, `{"type":"connected"}`, `{"type":"busy"}`, `{"type":"denied"}`,
		`{"Type":"Busy"}`, `{"t\u0079pe":"connected"}`, `{"type":"connected","type":"app"}`,
		`{"type":"app","Type":"waiting"}`, `{"type":"app"} []`, `null`, `[]`, "{\"x\":\"\xff\"}",
	} {
		if applicationMessage([]byte(data)) {
			t.Errorf("accepted %q", data)
		}
	}
	for _, bad := range []any{`{"type":"busy"}`, `{"oops":`, []byte(`{"type":"keys"}`)} {
		f := startBroker(t)
		h, v := f.pair(t)
		if err := websocket.Message.Send(v, bad); err != nil {
			t.Fatal(err)
		}
		brokerClosed(t, h)
		brokerClosed(t, v)
	}
}

func TestBrokerFrameLimits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
	}{{"host", 2 << 20}, {"viewer", 64 << 10}} {
		t.Run(tc.name, func(t *testing.T) {
			f := startBroker(t)
			src, dst := f.pair(t)
			if tc.name == "viewer" {
				src, dst = dst, src
			}
			prefix := `{"type":"data","value":"`
			msg := prefix + strings.Repeat("x", tc.limit-len(prefix)-2) + `"}`
			brokerSend(t, src, msg)
			if got := brokerRead(t, dst); got != msg {
				t.Fatalf("wrong message length %d", len(got))
			}
			// A receiver may close the socket as soon as it reads the length.
			_ = websocket.Message.Send(src, msg+" ")
			brokerClosed(t, dst)
			brokerClosed(t, src)
		})
	}
}

func TestBrokerCloseInterruptsReaders(t *testing.T) {
	for _, paired := range []bool{false, true} {
		f := startBroker(t)
		peers := []*websocket.Conn{f.open(t, "/viewer")}
		if paired {
			h, v := f.pair(t)
			peers = append(peers, h, v)
		} else {
			peers = append(peers, f.join(t, "/host", f.hostKey, "waiting"))
		}
		done := make(chan error, 2)
		for range 2 {
			go func() { done <- f.broker.Close() }()
		}
		for range 2 {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Close blocked by an idle client")
			}
		}
		for _, peer := range peers {
			brokerClosed(t, peer)
		}
		if ws, err := websocket.Dial("ws://"+f.address+"/host", "", "http://"+f.address); err == nil {
			_ = ws.Close()
			t.Fatal("accepted client after shutdown")
		}
	}
}

func TestLocalHeartbeat(t *testing.T) {
	ticks := make(chan time.Time, 2)
	ticks <- time.Now()
	ticks <- time.Now()
	calls := 0
	if localHeartbeat(t.Context().Done(), ticks, func() error {
		calls++
		if calls == 2 {
			return net.ErrClosed
		}
		return nil
	}) || calls != 2 {
		t.Fatal("failed ping did not stop viewer")
	}
	done := make(chan struct{})
	close(done)
	if !localHeartbeat(done, nil, nil) {
		t.Fatal("heartbeat did not stop")
	}
}

func TestDirectHeartbeatPongBeforePayload(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	done := make(chan error, 1)
	go func() {
		defer server.Close()
		rw := bufio.NewReadWriter(bufio.NewReader(server), bufio.NewWriter(server))
		req, err := http.ReadRequest(rw.Reader)
		if err != nil {
			done <- err
			return
		}
		websocket.Handler(func(ws *websocket.Conn) {
			stream := publicStream{ws: ws, directHeartbeat: true}
			if err := stream.send(packet{Type: "ping"}); err != nil {
				done <- err
				return
			}
			p, err := stream.receive(time.Now().Add(3 * time.Second))
			if err == nil && p.Type != "binary" {
				err = errWire
			}
			done <- err
		}).ServeHTTP(tabPipe{conn: server, rw: rw}, req)
	}()
	cfg, err := websocket.NewConfig("ws://localhost/", "http://localhost/")
	if err != nil {
		t.Fatal(err)
	}
	client.SetDeadline(time.Now().Add(4 * time.Second))
	ws, err := websocket.NewClient(cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if brokerRead(t, ws) != `{"type":"ping"}` {
		t.Fatal("missing ping")
	}
	brokerSend(t, ws, `{"type":"pong"}`)
	if err := websocket.Message.Send(ws, []byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
