package relay

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestClassifyIPAndSortDirectListens(t *testing.T) {
	if tier, ok := ClassifyIP(netip.MustParseAddr("127.0.0.1")); !ok || tier != TierLoopback {
		t.Fatalf("loopback = (%v, %v)", tier, ok)
	}
	if tier, ok := ClassifyIP(netip.MustParseAddr("192.168.1.25")); !ok || tier != TierLAN {
		t.Fatalf("LAN = (%v, %v)", tier, ok)
	}
	if tier, ok := ClassifyIP(netip.MustParseAddr("100.88.12.3")); !ok || tier != TierOverlay {
		t.Fatalf("CGNAT overlay = (%v, %v)", tier, ok)
	}
	if _, ok := ClassifyIP(netip.MustParseAddr("8.8.8.8")); ok {
		t.Fatal("public IP must be rejected")
	}

	sorted := sortDirectListens([]string{"100.64.0.5:8443", "192.168.1.10:8443", "127.0.0.1:8443"})
	want := "127.0.0.1:8443,192.168.1.10:8443,100.64.0.5:8443"
	if got := strings.Join(sorted, ","); got != want {
		t.Fatalf("sortDirectListens = %q, want %q", got, want)
	}
}

func TestDirectSupervisorReactsToInterfaceDropAndRecovery(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	origin, _ := url.Parse("https://relay.example.com")
	var ifaceUp atomic.Bool
	ifaceUp.Store(true)

	c := &connector{
		listen:        "127.0.0.1:0",
		directTLS:     &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}}, MinVersion: tls.VersionTLS13},
		dial:          &websocket.Config{Origin: origin},
		watchInterval: 20 * time.Millisecond,
		probeIPs: func() map[netip.Addr]bool {
			if ifaceUp.Load() {
				return map[netip.Addr]bool{netip.MustParseAddr("127.0.0.1"): true}
			}
			return map[netip.Addr]bool{}
		},
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	path, stop, err := c.startDirectRoutes(ctx, host{}, make([]byte, 32))
	if err != nil {
		t.Fatalf("startDirectRoutes: %v", err)
	}
	defer stop()
	addr := strings.TrimPrefix(path, "/direct/")

	// Initially reachable.
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatalf("expected bound listener at %s: %v", addr, err)
	}
	_ = conn.Close()

	// Simulate interface dropping: supervisor should close the listener cleanly.
	ifaceUp.Store(false)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c2, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if dialErr != nil {
			break
		}
		_ = c2.Close()
		time.Sleep(25 * time.Millisecond)
	}
	if c2, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond); dialErr == nil {
		_ = c2.Close()
		t.Fatalf("expected listener at %s to close after interface vanished", addr)
	}

	// Simulate interface returning: supervisor should re-bind automatically.
	ifaceUp.Store(true)
	deadline = time.Now().Add(2 * time.Second)
	rebound := false
	for time.Now().Before(deadline) {
		c3, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if dialErr == nil {
			_ = c3.Close()
			rebound = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !rebound {
		t.Fatalf("expected listener at %s to re-bind after interface returned", addr)
	}
}
