package relay

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

type publicBrokerFixture struct {
	b   *publicBroker
	tls *tls.Config
}

func testRoom(n byte) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{n}, 32))
}

func startPublicBroker(t *testing.T, interval time.Duration) publicBrokerFixture {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	b := newPublicBroker(server.Listener.Addr().String(), testRoom(255))
	if interval > 0 {
		b.pingInterval = interval
	}
	server.Config.Handler = b
	server.StartTLS()
	t.Cleanup(func() { _ = b.Close(); server.Close() })
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	return publicBrokerFixture{b, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13}}
}

func (f publicBrokerFixture) dial(t *testing.T, path, origin, header, value string) (*websocket.Conn, error) {
	t.Helper()
	cfg, err := websocket.NewConfig("wss://"+f.b.authority+path, origin)
	if err != nil {
		t.Fatal(err)
	}
	if header == "Sec-WebSocket-Protocol" {
		cfg.Protocol = []string{value}
	} else if header != "" {
		cfg.Header.Add(header, value)
	}
	cfg.TlsConfig = f.tls
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ws, err := cfg.DialContext(ctx)
	if err == nil {
		t.Cleanup(func() { _ = ws.Close() })
		if err := ws.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	return ws, err
}

func (f publicBrokerFixture) open(t *testing.T, path string) *websocket.Conn {
	t.Helper()
	ws, err := f.dial(t, path, "https://"+f.b.authority, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func (f publicBrokerFixture) status(t *testing.T, path, msg, want string) *websocket.Conn {
	t.Helper()
	ws := f.open(t, path)
	brokerSend(t, ws, msg)
	if got := brokerRead(t, ws); got != `{"type":"`+want+`"}` {
		t.Fatalf("expected %q, got %q", want, got)
	}
	return ws
}

func hostJoin(token, room string, ttl int) string {
	return fmt.Sprintf(`{"type":"join","token":%q,"room":%q,"ttl":%d}`, token, room, ttl)
}

func viewerJoin(room string) string {
	return `{"type":"join","token":"` + room + `"}`
}

func publicHello(n byte) string {
	return `{"type":"hello","nonce":"` + testRoom(n) + `"}`
}

func publicBox(n byte, size int) string {
	return `{"type":"box","data":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{n}, size+16)) + `"}`
}

func (f publicBrokerFixture) pair(t *testing.T, room string, ttl int) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	h := f.status(t, "/host", hostJoin(f.b.registration, room, ttl), "waiting")
	v := f.status(t, "/viewer", viewerJoin(room), "connected")
	if brokerRead(t, h) != `{"type":"connected"}` {
		t.Fatal("host missing connected")
	}
	brokerSend(t, h, publicHello(1))
	if brokerRead(t, v) != publicHello(1) {
		t.Fatal("host hello changed")
	}
	brokerSend(t, v, publicHello(2))
	if brokerRead(t, h) != publicHello(2) {
		t.Fatal("viewer hello changed")
	}
	return h, v
}

func TestPublicBrokerRequiresDirectTLSOrigin(t *testing.T) {
	f := startPublicBroker(t, 0)
	origin := "https://" + f.b.authority
	for _, tc := range []struct{ path, origin, header, value string }{
		{"/host", "http://" + f.b.authority, "", ""},
		{"/viewer", "https://wrong.example", "", ""},
		{"/viewer?x=1", origin, "", ""},
		{"/host?", origin, "", ""},
		{"/%76iewer", origin, "", ""},
		{"/host", origin, "Sec-Fetch-Site", "cross-site"},
		{"/viewer", origin, "Sec-WebSocket-Protocol", "other"},
		{"/viewer", origin, "Forwarded", "host=other"},
		{"/host", origin, "X-Forwarded-Host", "other"},
		{"/host", origin, "X-HTTP-Method-Override", "POST"},
	} {
		if ws, err := f.dial(t, tc.path, tc.origin, tc.header, tc.value); err == nil {
			ws.Close()
			t.Fatalf("accepted bad upgrade %+v", tc)
		}
	}
	clear := httptest.NewUnstartedServer(nil)
	addr := clear.Listener.Addr().String()
	clear.Config.Handler = newPublicBroker(addr, testRoom(255))
	clear.Start()
	defer clear.Close()
	if ws, err := websocket.Dial("ws://"+addr+"/host", "", "https://"+addr); err == nil {
		ws.Close()
		t.Fatal("upgraded without TLS")
	}
}

func TestPublicBrokerRejectsInvalidJoin(t *testing.T) {
	f := startPublicBroker(t, 0)
	reg, room := f.b.registration, testRoom(1)
	for _, raw := range []string{
		hostJoin(testRoom(2), room, 3), hostJoin(reg, room, 0), hostJoin(reg, room, 3601), hostJoin(reg, "bad", 3), hostJoin(reg, reg, 3),
		viewerJoin(reg), strings.Replace(hostJoin(reg, room, 3), `"ttl":3`, `"ttl":3,"ttl":4`, 1),
		strings.Replace(hostJoin(reg, room, 3), `"ttl":3`, `"ttl":3,"admin":true`, 1),
	} {
		brokerClosed(t, f.status(t, "/host", raw, "denied"))
	}
	for _, raw := range []string{hostJoin(reg, room, 3), viewerJoin("bad"), `null`, `{"type":"join","token":null}`} {
		brokerClosed(t, f.status(t, "/viewer", raw, "denied"))
	}
	brokerClosed(t, f.status(t, "/viewer", viewerJoin(room), "busy"))
}

func TestPublicBrokerIsolatesAndReplacesRooms(t *testing.T) {
	f := startPublicBroker(t, 0)
	first, second := testRoom(1), testRoom(2)
	h, v := f.pair(t, first, 3600)
	other, client := f.pair(t, second, 60)
	brokerClosed(t, f.status(t, "/host", hostJoin(f.b.registration, first, 5), "busy"))
	brokerClosed(t, f.status(t, "/viewer", viewerJoin(first), "busy"))
	brokerSend(t, h, publicBox(3, 80))
	brokerSend(t, other, publicBox(4, 50))
	brokerSend(t, v, publicBox(5, 30))
	brokerSend(t, client, publicBox(6, 60))
	if brokerRead(t, client) != publicBox(4, 50) || brokerRead(t, v) != publicBox(3, 80) || brokerRead(t, h) != publicBox(5, 30) || brokerRead(t, other) != publicBox(6, 60) {
		t.Fatal("message crossed rooms or changed direction")
	}
	_ = v.Close()
	brokerClosed(t, h)
	h, v = f.pair(t, first, 60)
	brokerSend(t, v, publicBox(7, 10))
	if brokerRead(t, h) != publicBox(7, 10) {
		t.Fatal("data replayed on replacement pair")
	}
	_ = h.Close()
	brokerClosed(t, v)
	brokerSend(t, other, publicBox(8, 70))
	if brokerRead(t, client) != publicBox(8, 70) {
		t.Fatal("unrelated session interrupted")
	}
}

func TestPublicBrokerConcurrentAdmissions(t *testing.T) {
	f := startPublicBroker(t, 0)
	room := testRoom(1)
	h := f.status(t, "/host", hostJoin(f.b.registration, room, 60), "waiting")
	viewers := make([]*websocket.Conn, 8)
	for i := range viewers {
		viewers[i] = f.open(t, "/viewer")
	}
	start := make(chan struct{})
	var tasks sync.WaitGroup
	for _, ws := range viewers {
		tasks.Go(func() {
			<-start
			if err := websocket.Message.Send(ws, viewerJoin(room)); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	tasks.Wait()
	count := 0
	for _, ws := range viewers {
		switch brokerRead(t, ws) {
		case `{"type":"connected"}`:
			count++
		case `{"type":"busy"}`:
			brokerClosed(t, ws)
		default:
			t.Fatal("unexpected status")
		}
	}
	if count != 1 || brokerRead(t, h) != `{"type":"connected"}` {
		t.Fatal("expected one exclusive pair")
	}
}

func TestPublicBrokerRoomCapacityReservesViewerSlots(t *testing.T) {
	f := startPublicBroker(t, 0)
	var first *websocket.Conn
	for i := range maxPublicRooms {
		owner := f.status(t, "/host", hostJoin(f.b.registration, testRoom(byte(i)), 60), "waiting")
		if i == 0 {
			first = owner
		}
	}
	next := hostJoin(f.b.registration, testRoom(maxPublicRooms), 60)
	brokerClosed(t, f.status(t, "/host", next, "busy"))
	viewer := f.status(t, "/viewer", viewerJoin(testRoom(0)), "connected")
	if brokerRead(t, first) != `{"type":"connected"}` {
		t.Fatal("reached capacity before viewer could join")
	}
	_ = viewer.Close()
	brokerClosed(t, first)
	f.status(t, "/host", next, "waiting")
}

func TestPublicBrokerForwardsOnlyEncryptedEnvelopes(t *testing.T) {
	f := startPublicBroker(t, 0)
	beforeHello := testRoom(2)
	h := f.status(t, "/host", hostJoin(f.b.registration, beforeHello, 60), "waiting")
	v := f.status(t, "/viewer", viewerJoin(beforeHello), "connected")
	if brokerRead(t, h) != `{"type":"connected"}` {
		t.Fatal("expected connected")
	}
	brokerSend(t, v, publicBox(1, 100))
	brokerClosed(t, h)
	brokerClosed(t, v)
	for _, raw := range []string{`{"type":"screen","lines":[]}`, `{"type":"control"}`, `{"type":"connected"}`, `{"type":"ping"}`,
		`{"type":"box","data":"clear!"}`, `{"type":"box","data":"AAAA"}`, `{"type":"pong","active":true}`, publicHello(2)} {
		h, v := f.pair(t, testRoom(1), 60)
		brokerSend(t, v, raw)
		brokerClosed(t, h)
		brokerClosed(t, v)
	}
	h, v = f.pair(t, testRoom(2), 60)
	box := publicBox(1, 2<<20)
	brokerSend(t, h, box)
	if brokerRead(t, v) != box {
		t.Fatal("maximum encrypted screen changed")
	}
	box = publicBox(2, 64<<10)
	brokerSend(t, v, box)
	if brokerRead(t, h) != box {
		t.Fatal("maximum encrypted input changed")
	}
	_ = websocket.Message.Send(v, publicBox(3, 96<<10))
	brokerClosed(t, h)
}

func TestPublicBrokerPongAndSilentDisconnect(t *testing.T) {
	f := startPublicBroker(t, 80*time.Millisecond)
	h := f.status(t, "/host", hostJoin(f.b.registration, testRoom(1), 60), "waiting")
	for range 5 {
		if brokerRead(t, h) != `{"type":"ping"}` {
			t.Fatal("waiting host missing ping")
		}
		brokerSend(t, h, `{"type":"pong"}`)
	}
	// With no viewer yet a stale host must still disappear.
	_ = h.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		var msg string
		if err := websocket.Message.Receive(h, &msg); err != nil {
			var nerr net.Error
			if errors.As(err, &nerr) && nerr.Timeout() {
				t.Fatal("silent host retained")
			}
			break
		}
		if msg != `{"type":"ping"}` {
			t.Fatal("unexpected message")
		}
	}
	brokerClosed(t, f.status(t, "/viewer", viewerJoin(testRoom(1)), "busy"))
}

func TestPublicBrokerDeadlineAndClose(t *testing.T) {
	f := startPublicBroker(t, 0)
	h, v := f.pair(t, testRoom(1), 1)
	brokerClosed(t, v)
	brokerClosed(t, h)
	h, v = f.pair(t, testRoom(1), 60)
	joining := f.open(t, "/host")
	waiting := f.status(t, "/host", hostJoin(f.b.registration, testRoom(2), 60), "waiting")
	closed := make(chan error, 2)
	for range 2 {
		go func() { closed <- f.b.Close() }()
	}
	for range 2 {
		select {
		case err := <-closed:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("shutdown did not release all connections")
		}
	}
	for _, ws := range []*websocket.Conn{h, v, joining, waiting} {
		brokerClosed(t, ws)
	}
	if ws, err := f.dial(t, "/host", "https://"+f.b.authority, "", ""); err == nil {
		ws.Close()
		t.Fatal("new host after shutdown")
	}
}
