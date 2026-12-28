package relay

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"golang.org/x/net/websocket"
)

func TestPreviewRejectsInvalidSelectionBeforeConnect(t *testing.T) {
	// If validation misses a bad selection, a canceled context rejects
	// the first list operation without launching hc.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	check := func(ids string) error {
		return Preview(ctx, Config{TerminalID: ids, Lifetime: time.Minute}, func(string) error {
			t.Fatal("announced an invalid share")
			return nil
		})
	}
	valid := make([]string, MaxTabs)
	for i := range valid {
		valid[i] = fmt.Sprintf("t%d", i)
	}
	full := strings.Join(valid, ",")
	for _, ids := range []string{"", " ", ",t1", "t1,", "t1,,t2", "t1,  ,t2", "t1,t2,t1", full + ",extra"} {
		if err := check(ids); err == nil || errors.Is(err, context.Canceled) {
			t.Errorf("invalid selection %q reached connection setup: %v", ids, err)
		}
	}
	if err := check(full); !errors.Is(err, context.Canceled) {
		t.Fatalf("valid selection of %d terminals should reach canceled list operation: %v", MaxTabs, err)
	}
}

// Use the standard library's loopback test certificate. Test the real TLS
// listener without opening a LAN interface or changing the system trust store.
func httpsFixture(t *testing.T) Config {
	t.Helper()
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	cert := server.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(typ string, data []byte) string {
		path := filepath.Join(dir, typ+".pem")
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: data}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	return Config{Listen: "127.0.0.1:0", CertFile: write("CERTIFICATE", cert.Certificate[0]), KeyFile: write("PRIVATE KEY", key), Lifetime: time.Minute}
}

func TestRelayTLSViewer(t *testing.T) {
	cfg := httpsFixture(t)
	st, err := cfg.viewerTLS()
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(st.Certificates[0].Leaf)
	trusted := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	shared := &sharedTerminal{watching: make(chan bool, 2)}
	h := host{client: shared, target: workbench.Terminal{ID: "t1"}}
	done := make(chan error, 1)
	links := make(chan string, 1)
	go func() { done <- serve(ctx, h, cfg, st, func(link string) error { links <- link; return nil }) }()
	var u *url.URL
	select {
	case link := <-links:
		u, err = url.Parse(link)
		if err != nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" || len(u.Fragment) != 43 {
			t.Fatal("bad TLS invitation")
		}
	case err := <-done:
		t.Fatalf("service stopped early: %v", err)
	case <-time.After(4 * time.Second):
		t.Fatal("host did not register")
	}
	cl := &http.Client{Transport: &http.Transport{TLSClientConfig: trusted}, Timeout: 3 * time.Second}
	defer cl.CloseIdleConnections()
	origin := "https://" + u.Host
	for path, want := range map[string]int{"/": 200, "/host": 404, "/v1/sessions": 404} {
		resp, err := cl.Get(origin + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "connect-src wss://"+u.Host) {
			t.Fatalf("bad TLS route %s (%d)", path, resp.StatusCode)
		}
	}
	dial := func(origin string) (*websocket.Conn, error) {
		cfg, err := websocket.NewConfig("wss://"+u.Host+"/viewer", origin)
		if err != nil {
			t.Fatal(err)
		}
		cfg.TlsConfig = trusted
		ctx, stop := context.WithTimeout(ctx, 3*time.Second)
		defer stop()
		return cfg.DialContext(ctx)
	}
	if c, err := dial("http://" + u.Host); err == nil {
		c.Close()
		t.Fatal("accepted plaintext origin")
	}
	c, err := dial(origin)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := websocket.JSON.Send(c, map[string]string{"type": "join", "token": u.Fragment}); err != nil {
		t.Fatal(err)
	}
	viewerRead(t, c, "connected")
	if viewerRead(t, c, "ready").CanControl {
		t.Fatal("TLS defaulted to writable")
	}
	viewerRead(t, c, "screen")
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("listeners did not close")
	}
	brokerClosed(t, c)
}

func TestRelayRejectsUnsafeListeners(t *testing.T) {
	base := httpsFixture(t)
	for _, addr := range []string{"", "0.0.0.0:8443", "[::]:8443", "[::ffff:127.0.0.1]:8443", "localhost:443", "8.8.8.8:443", "192.168.1.1:443", "127.0.0.1:001"} {
		cfg := base
		cfg.Listen = addr
		if _, err := cfg.viewerTLS(); err == nil {
			t.Fatalf("permitted unsafe or mismatched TLS endpoint %q", addr)
		}
	}
	if _, err := (Config{Listen: base.Listen}).viewerTLS(); err == nil {
		t.Fatal("allowed missing TLS material")
	}
}

func TestRelayStopsListeningWhilePublisherBlocked(t *testing.T) {
	release := make(chan struct{})
	published := make(chan string, 1)
	done := make(chan error, 1)
	defer func() {
		close(release)
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("shutdown did not join publisher")
		}
	}()
	go func() {
		done <- serve(t.Context(), host{}, Config{Lifetime: 500 * time.Millisecond}, nil, func(link string) error {
			published <- link
			<-release
			return nil
		})
	}()
	var u *url.URL
	select {
	case link := <-published:
		u, _ = url.Parse(link)
	case <-time.After(3 * time.Second):
		t.Fatal("not announced")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", u.Host, time.Second)
		if err != nil {
			break
		}
		c.Close()
		if time.Now().After(deadline) {
			t.Fatal("listener outlived deadline")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(done) != 0 {
		t.Fatal("did not wait for publisher")
	}
}
