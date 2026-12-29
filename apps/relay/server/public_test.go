package server

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicAuthorityAndEnvelope(t *testing.T) {
	if got, err := PublicAuthority("https://relay.example.com:443"); err != nil || got != "relay.example.com" {
		t.Fatalf("PublicAuthority = (%q, %v)", got, err)
	}
	if _, err := PublicAuthority("http://relay.example.com"); err == nil {
		t.Fatal("expected http scheme rejected")
	}
	if _, err := PublicAuthority("https://user:pass@relay.example.com"); err == nil {
		t.Fatal("expected userinfo rejected")
	}
	if got := DirectAuthority("/direct/127.0.0.1:8443"); got != "127.0.0.1:8443" {
		t.Fatalf("DirectAuthority loopback = %q", got)
	}
	if got := DirectAuthority("/direct/8.8.8.8:8443"); got != "" {
		t.Fatalf("DirectAuthority public IP should be rejected, got %q", got)
	}
	multi := DirectAuthorities("/direct/192.168.1.10:8443,100.64.0.5:8443")
	if len(multi) != 2 || multi[0] != "192.168.1.10:8443" || multi[1] != "100.64.0.5:8443" {
		t.Fatalf("DirectAuthorities multi = %v", multi)
	}
	for _, bad := range []string{
		"/direct/192.168.1.10:8443,192.168.1.10:8443",                     // duplicate
		"/direct/192.168.1.10:8443,8.8.8.8:8443",                          // public IP mixed in
		"/direct/127.0.0.1:8443,192.168.1.10:8443,10.0.0.2:8443,100.64.0.1:8443", // >3
	} {
		if got := DirectAuthorities(bad); len(got) != 0 {
			t.Fatalf("DirectAuthorities(%q) should fail, got %v", bad, got)
		}
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	tok := base64.RawURLEncoding.EncodeToString(raw)
	if !ValidToken(tok) {
		t.Fatal("valid token rejected")
	}
	if kind := publicEnvelope([]byte(`{"type":"hello","nonce":"` + tok + `"}`)); kind != "hello" {
		t.Fatalf("publicEnvelope hello = %q", kind)
	}
	if kind := publicEnvelope([]byte(`{"type":"pong","extra":1}`)); kind != "" {
		t.Fatalf("unknown member accepted: %q", kind)
	}
}

func TestViewerRoutesServesMobileOutboxAndRemoteDesktopAssets(t *testing.T) {
	handler := ViewerRoutes("127.0.0.1:8443", false, false, nil)
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/", `id="desktop-pane"`},
		{"/", `src="/viewer_mobile_outbox.js"`},
		{"/", `id="outbox-status"`},
		{"/viewer_mobile_outbox.js", "AlvaMobileOutbox"},
		{"/viewer.js", "desktop_subscribe"},
		{"/viewer.css", "#desktop-stage"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Host = "127.0.0.1:8443"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", tc.path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("GET %s missing %q", tc.path, tc.want)
		}
		if tc.path == "/" {
			csp := rec.Header().Get("Content-Security-Policy")
			if !strings.Contains(csp, "img-src 'self' data:") {
				t.Fatalf("expected CSP img-src data: for remote desktop JPEG frames, got %q", csp)
			}
		}
	}
}
