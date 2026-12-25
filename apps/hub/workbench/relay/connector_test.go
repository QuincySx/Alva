package relay

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

func TestPublicAuthority(t *testing.T) {
	for origin, want := range map[string]string{
		"https://Relay.example.com:443/": "relay.example.com",
		"https://relay.example.com:8443": "relay.example.com:8443",
		"https://[::1]:1234":             "[::1]:1234",
	} {
		if got, err := PublicAuthority(origin); err != nil || got != want {
			t.Errorf("%q: %q %v", origin, got, err)
		}
	}
	for _, origin := range []string{
		"", "http://relay.test", "wss://relay.test", "https://u@relay.test", "https://relay.test?",
		"https://relay.test/#abc", "https://relay.test/a", "https://relay.test:", "https://relay.test:09",
		"https://relay.test:0", "https://relay.test:70000", "https://relay..test", "https://relay.test\n",
		"https://0.0.0.0", "https://[::]", "https://[::1%25lo0]", "https://127.1", "https://[example.com]",
	} {
		if _, err := PublicAuthority(origin); err == nil {
			t.Errorf("accepted %q", origin)
		}
	}
}

func publicFixture(t *testing.T) (*connector, Config) {
	t.Helper()
	keys := httpsFixture(t)
	cfg, err := keys.viewerTLS()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://" + ln.Addr().String()
	registration := testRoom(70)
	path := filepath.Join(t.TempDir(), "registration")
	if err := os.WriteFile(path, []byte(registration+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- ServePublic(ctx, tls.NewListener(ln, cfg), origin, registration) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Error("public daemon did not stop")
		}
	})
	options := Config{Server: origin, CAFile: keys.CertFile, RegistrationFile: path}
	c, err := options.remote(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return c, options
}

func TestPublicRelayRequiresTrustAndRegistration(t *testing.T) {
	c, cfg := publicFixture(t)
	cl := &http.Client{Transport: &http.Transport{TLSClientConfig: c.dial.TlsConfig}, Timeout: 3 * time.Second}
	defer cl.CloseIdleConnections()
	for path, expected := range map[string]int{"/": 200, "/viewer-wire.js": 200, "/?code=ignored": 403, "/v1/sessions": 404} {
		resp, err := cl.Get(cfg.Server + path)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != expected || strings.Contains(string(b), c.registration) ||
			path == "/" && (!strings.Contains(string(b), `data-relay="public"`) || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "connect-src wss://")) {
			t.Fatalf("unexpected public route %s, status %d", path, resp.StatusCode)
		}
	}
	noLink := func(string) error { t.Error("announced an unauthenticated link"); return nil }
	c.registration = testRoom(71)
	if err := c.share(t.Context(), host{}, 3*time.Second, noLink); !errors.Is(err, errRegistration) {
		t.Fatal(err)
	}
	cfg.CAFile = ""
	untrusted, err := cfg.remote(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := untrusted.share(t.Context(), host{}, 3*time.Second, noLink); err == nil {
		t.Fatal("untrusted TLS")
	}
	if err := os.WriteFile(cfg.RegistrationFile, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.remote(t.Context()); err == nil {
		t.Fatal("invalid enrollment data accepted")
	}
}

// Model the browser against the real connector and TLS service. Use separate
// sockets and a fresh handshake for each viewer, including after a reload.
func dialViewer(t *testing.T, c *connector, secret []byte, prove bool) *publicStream {
	t.Helper()
	cfg, err := websocket.NewConfig("wss://"+c.dial.Location.Host+"/viewer", "https://"+c.dial.Location.Host)
	if err != nil {
		t.Fatal(err)
	}
	cfg.TlsConfig = c.dial.TlsConfig
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		ws, err := cfg.DialContext(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { interrupt(ws) })
		v := &publicStream{ws: ws}
		brokerSend(t, ws, viewerJoin(roomID(secret)))
		status, err := v.receive(end)
		if err != nil {
			t.Fatal(err)
		}
		if status.Type == "busy" {
			interrupt(ws)
			time.Sleep(40 * time.Millisecond)
			continue
		}
		if status.Type != "connected" {
			t.Fatal("no pair")
		}
		challenge, err := v.receive(end)
		if err != nil || challenge.Type != "hello" {
			t.Fatal("missing host hello")
		}
		hn, err := base64.RawURLEncoding.DecodeString(challenge.Nonce)
		if err != nil || len(hn) != 32 {
			t.Fatal("bad challenge")
		}
		nonce := testRoom(77)
		vn, _ := base64.RawURLEncoding.DecodeString(nonce)
		salt := append(hn, vn...)
		if !prove {
			secret = make([]byte, 32)
		}
		v.tx, err = trafficKey(secret, salt, "viewer")
		if err != nil {
			t.Fatal(err)
		}
		v.rx, err = trafficKey(secret, salt, "host")
		if err != nil {
			t.Fatal(err)
		}
		if err := v.send(packet{Type: "hello", Nonce: nonce}); err != nil {
			t.Fatal(err)
		}
		if err := v.encrypt(map[string]string{"type": "open"}); err != nil {
			t.Fatal(err)
		}
		return v
	}
	t.Fatal("relay did not become available")
	return nil
}

func encryptedMessage(t *testing.T, v *publicStream, want string) viewerMessage {
	t.Helper()
	data, err := v.decrypt(time.Now().Add(3 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	var msg viewerMessage
	if err := json.Unmarshal(data, &msg, json.MatchCaseInsensitiveNames(true)); err != nil || msg.Type != want {
		t.Fatalf("expected %s: %v", want, err)
	}
	return msg
}

func TestPublicRelayEncryptedTerminalLifecycle(t *testing.T) {
	c, cfg := publicFixture(t)
	s := &sharedTerminal{watching: make(chan bool, 8), controlling: make(chan bool, 8), keys: make(chan string, 8)}
	files, root := fileGrant(t)
	h := host{files: files, client: s, backend: "hc", allowInput: true, target: workbench.Terminal{ID: "t1"}}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	links := make(chan string, 2)
	done := make(chan error, 1)
	go func() { done <- c.share(ctx, h, time.Minute, func(raw string) error { links <- raw; return nil }) }()
	var secret []byte
	select {
	case raw := <-links:
		u, err := url.Parse(raw)
		if err != nil || !strings.HasPrefix(raw, cfg.Server+"/#v1.") || strings.Contains(raw, c.registration) {
			t.Fatal("invalid public link")
		}
		secret, err = base64.RawURLEncoding.DecodeString(strings.TrimPrefix(u.Fragment, "v1."))
		if err != nil || len(secret) != 32 {
			t.Fatal("invalid invitation format")
		}
	case err := <-done:
		t.Fatal(err)
	case <-time.After(4 * time.Second):
		t.Fatal("no invitation")
	}
	bad := dialViewer(t, c, secret, false)
	brokerClosed(t, bad.ws)
	if len(s.watching) != 0 {
		t.Fatal("started observing on room ID alone")
	}
	v := dialViewer(t, c, secret, true)
	if ready := encryptedMessage(t, v, "ready"); !ready.CanControl || ready.Target != "t1" {
		t.Fatal("wrong control scope")
	}
	if screen := encryptedMessage(t, v, "screen").Screen; len(screen.Lines) != 1 || screen.Lines[0] != "vt-shell$" {
		t.Fatal("missing screen")
	}
	assertEvent(t, s.watching, true)
	// A verified viewer can request a new baseline without acquiring control.
	if err := v.encrypt(map[string]any{"type": "painted", "seq": 1, "gzip": true}); err != nil {
		t.Fatal(err)
	}
	if err := v.encrypt(map[string]any{"type": "resync", "seq": 1}); err != nil {
		t.Fatal(err)
	}
	if f := encryptedMessage(t, v, "screen"); f.Seq != 2 || f.Base != 0 || len(f.Screen.Lines) != 1 || len(s.controlling) != 0 {
		t.Fatal("encrypted grid reset did not produce a fresh read-only frame")
	}
	verifyRelayPreview(t, v, "original")
	if err := v.encrypt(map[string]string{"type": "control"}); err != nil {
		t.Fatal(err)
	}
	if !encryptedMessage(t, v, "control").Active {
		t.Fatal("grant rejected")
	}
	assertEvent(t, s.controlling, true)
	if err := v.encrypt(map[string]string{"type": "text", "text": "你好"}); err != nil {
		t.Fatal(err)
	}
	assertEvent(t, s.keys, "你好")
	interrupt(v.ws)
	assertEvent(t, s.controlling, false)
	assertEvent(t, s.watching, false)
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("updated offline"), 0600); err != nil {
		t.Fatal(err)
	}
	v = dialViewer(t, c, secret, true)
	encryptedMessage(t, v, "ready")
	encryptedMessage(t, v, "screen")
	verifyRelayPreview(t, v, "updated offline")
	assertEvent(t, s.watching, true)
	if err := v.encrypt(map[string]string{"type": "key", "key": "Enter"}); err != nil {
		t.Fatal(err)
	}
	if encryptedMessage(t, v, "control").Active || len(s.keys) > 0 || len(links) > 0 {
		t.Fatal("reconnected with stale control or duplicate invitation")
	}
	stop()
	assertEvent(t, s.watching, false)
	brokerClosed(t, v.ws)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connector did not stop")
	}
}
