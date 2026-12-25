package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

func initRegistration(t *testing.T) (string, string) {
	t.Helper()
	dir, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "registration")
	var output bytes.Buffer
	if err := run(t.Context(), []string{"init", "--registration-file", path}, &output); err != nil {
		t.Fatal(err)
	}
	token, err := relay.LoadRegistration(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(data) != 32 || strings.Contains(output.String(), token) {
		t.Fatal("invalid or disclosed registration")
	}
	return path, token
}

func TestInitCreatesPrivateRegistrationOnce(t *testing.T) {
	path, token := initRegistration(t)
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatal("registration file is not private")
	}
	if err := run(t.Context(), []string{"init", "--registration-file", path}, io.Discard); !errors.Is(err, os.ErrExist) {
		t.Fatal("existing registration file not rejected")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != token+"\n" {
		t.Fatal("registration file changed")
	}
	_, other := initRegistration(t)
	if token == other {
		t.Fatal("registration reused")
	}
}

func TestCommandRequiresExplicitConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registration")
	for _, args := range [][]string{
		nil, {"run"}, {"init"}, {"init", "--registration-file", "relative"},
		{"init", "--registration-file", path, "extra"},
		{"init", "--registration-file", path, "--listen", ":8443"},
		{"serve"}, {"serve", "--registration-file", path, "--listen", ":8443"},
	} {
		if err := run(t.Context(), args, io.Discard); err == nil {
			t.Errorf("accepted incomplete invocation %v", args)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := run(ctx, []string{"init", "--registration-file", path}, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid or canceled invocation created registration file")
	}
	for _, args := range [][]string{{"--help"}, {"init", "-h"}, {"serve", "--help"}} {
		var out bytes.Buffer
		if err := run(t.Context(), args, &out); err != nil || !strings.Contains(out.String(), "registration-file") {
			t.Errorf("missing help for %v", args)
		}
	}
}

// Use the standard library test certificate only, with a per-test root pool.
func certificateFixture(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	s := httptest.NewTLSServer(http.NotFoundHandler())
	defer s.Close()
	cert := s.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(kind string, data []byte) string {
		path := filepath.Join(dir, kind)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	return write("CERTIFICATE", cert.Certificate[0]), write("PRIVATE KEY", key), roots
}

type readyLine chan string

func (line readyLine) Write(p []byte) (int, error) {
	line <- string(p)
	return len(p), nil
}

func TestServeTLSAndCancellation(t *testing.T) {
	path, token := initRegistration(t)
	chain, key, roots := certificateFixture(t)
	if _, err := serverTLS("mismatch.invalid:8443", chain, key); err == nil {
		t.Fatal("accepted certificate for another domain")
	}
	const authority = "127.0.0.1:8443"
	args := []string{"serve", "--registration-file", path, "--listen", "127.0.0.1:0", "--origin", "https://" + authority, "--tls-cert", chain, "--tls-key", key}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(readyLine, 1)
	done := make(chan error, 1)
	go func() { done <- run(ctx, args, started) }()
	var addr string
	select {
	case line := <-started:
		if strings.Contains(line, token) {
			t.Fatal("registration was logged")
		}
		fields := strings.Fields(line)
		addr = fields[len(fields)-1]
	case err := <-done:
		t.Fatalf("early exit: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("startup timed out")
	}
	tlsCfg := &tls.Config{RootCAs: roots, NextProtos: []string{"h2", "http/1.1"}}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", addr, tlsCfg)
	if err != nil {
		t.Fatal(err)
	}
	state := conn.ConnectionState()
	conn.Close()
	if state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != "http/1.1" {
		t.Fatal("unexpected TLS negotiation")
	}
	legacy := tlsCfg.Clone()
	legacy.MaxVersion = tls.VersionTLS12
	if c, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", addr, legacy); err == nil {
		c.Close()
		t.Fatal("TLS 1.2 permitted")
	}
	cl := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: 3 * time.Second}
	defer cl.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+addr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = authority // the externally routed port differs from the listener
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || bytes.Contains(body, []byte(token)) || !bytes.Contains(body, []byte("Alva Relay")) {
		t.Fatal("wrong or unsafe relay response")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
	}
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		c.Close()
		t.Fatal("listener survived cancellation")
	}
}
