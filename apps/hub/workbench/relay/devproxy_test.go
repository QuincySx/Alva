package relay

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

type devRoundTrip func(*http.Request) (*http.Response, error)

func (f devRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDevelopmentOrigin(t *testing.T) {
	const origin = "test.localhost:8234"
	calls := 0
	h := devHandler(origin, "127.0.0.1:5173", devRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "127.0.0.1:5173" || r.Host != r.URL.Host || r.URL.RequestURI() != "/asset?v=2" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-Host") != "" {
			t.Error("unexpected upstream request")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": {"secret"}}, Body: http.NoBody}, nil
	}))
	for _, tc := range []struct {
		host, method, uri, source string
		want                      int
	}{
		{origin, "GET", "/asset?v=2", "http://" + origin, 200},
		{origin, "POST", "/", "https://other.example", 403},
		{"other.localhost", "GET", "/", "", 403},
		{origin, "CONNECT", "/", "", 400},
		{origin, "GET", "http://other.invalid/", "", 400},
		{origin, "GET", "//other.invalid/", "", 400},
	} {
		r := httptest.NewRequest(tc.method, tc.uri, nil)
		r.Host = tc.host
		r.Header.Set("Origin", tc.source)
		for _, k := range []string{"Authorization", "Cookie", "X-Forwarded-Host"} {
			r.Header.Set(k, "private")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s %s returned %d", tc.method, tc.uri, w.Code)
		}
	}
	if calls != 1 {
		t.Fatalf("forwarded %d", calls)
	}
}
func TestDevelopmentScope(t *testing.T) {
	for _, cfg := range []Config{{AllowInput: true}, {FilesRoot: "/"}, {TerminalID: "1"}, {VTStream: true}, {AutoRoute: true}} {
		cfg.Server = "https://relay.example"
		cfg.Lifetime = time.Minute
		if ShareDevPort(t.Context(), cfg, 5173, func(string) error { return nil }) == nil {
			t.Error("mixed permissions")
		}
	}
	for _, link := range []string{"https://relay.example/#v1." + testRoom(1), "https://other.example/#dev1." + testRoom(1)} {
		if err := OpenDevPort(context.Background(), "https://relay.example", "", strings.NewReader(link), func(string) error { return nil }); err == nil || !strings.Contains(err.Error(), "invalid development invitation") {
			t.Error("unbound origin or purpose", err)
		}
	}
}
func TestDirectAuthorityPolicy(t *testing.T) {
	for _, addr := range []string{"example.com:443", "1.1.1.1:80", "192.168.1.1:0", "192.168.1.1:81/other", "[::ffff:127.0.0.1]:7777", "127.0.0.1:443;"} {
		if directAuthority("/direct/"+addr) != "" {
			t.Error(addr)
		}
	}
	for _, addr := range []string{"192.168.1.5:7777", "[::1]:1234", "100.64.2.3:4455"} {
		if directAuthority("/direct/"+addr) != addr {
			t.Error(addr)
		}
	}
}

func TestDevOpenCancelAndJoin(t *testing.T) {
	var workers devWorkers
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	client, peer := net.Pipe()
	defer peer.Close()
	done := make(chan error, 1)
	go func() {
		_, err := workers.dial(ctx, func() (net.Conn, error) { close(entered); <-release; return client, nil })
		done <- err
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("blocked dial")
	}
	close(release)
	workers.wait()
	if workers.start() {
		t.Fatal("admitted late handler")
	}
	if _, err := peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("leaked abandoned stream")
	}
}

func TestDevShutdownJoinsWebSocket(t *testing.T) {
	left, right := net.Pipe()
	server, err := yamux.Server(left, devMuxConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := yamux.Client(right, devMuxConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	backend, peer := net.Pipe()
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(4 * time.Second))
	done := make(chan error, 1)
	go func() {
		done <- serveDev(ctx, server, server, "", "dev.invalid", func() (net.Conn, error) { return backend, nil })
	}()
	c, err := client.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err = io.WriteString(c, "GET / HTTP/1.1\r\nHost: dev.invalid\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err = http.ReadRequest(bufio.NewReader(peer)); err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(peer, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if res, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil || res.StatusCode != 101 {
		t.Fatal(res, err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stuck hijacked handler")
	}
	if _, err = peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal(err)
	}
}
