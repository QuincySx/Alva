//go:build desktop

package hubdesktop

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo"
)

func TestMiniappNavigationAllowed(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"alva-app://anim-studio/app/index.html", true},
		{"alva-app://anim-studio/app/views/timeline.html?scene=1#frame-4", true},
		{"alva-app://ANIM-STUDIO/app/index.html#top", true},
		{"alva-app://other-app/app/index.html", false},
		{"alva-app://anim-studio/_alva/state/read", false},
		{"alva-app://anim-studio/media/clip.mp4", false},
		{"alva-app://anim-studio/alva-tokens.css", false},
		{"alva-html://preview/abc/", false},
		{"https://example.com/app/index.html", false},
		{"http://127.0.0.1:8080/app/index.html", false},
		{"file:///etc/passwd", false},
		{"javascript:alert(1)", false},
		{"data:text/html,<h1>hi</h1>", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := miniappNavigationAllowed("anim-studio", tc.url); got != tc.want {
			t.Errorf("miniappNavigationAllowed(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}

func TestMiniappThemeHelpers(t *testing.T) {
	if got := miniappNormalizedTheme("DARK"); got != "dark" {
		t.Fatalf("miniappNormalizedTheme(DARK) = %q, want dark", got)
	}
	if got := miniappNormalizedTheme("system"); got != "light" {
		t.Fatalf("miniappNormalizedTheme(system) = %q, want light", got)
	}
	if script := miniappSetThemeScript("dark"); !strings.Contains(script, `dataset.theme = "dark"`) {
		t.Fatalf("unexpected dark theme script: %s", script)
	}
	if script := miniappSetThemeScript("light"); !strings.Contains(script, `dataset.theme = "light"`) {
		t.Fatalf("unexpected light theme script: %s", script)
	}
}

func TestMiniappProtocolRefusesUnboundCallerAndIsolatesFromL1(t *testing.T) {
	pkgDir := t.TempDir()
	wsDir := t.TempDir()
	html := []byte("<!doctype html><html><body>Miniapp L2</body></html>")
	if err := os.MkdirAll(filepath.Join(pkgDir, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "app", "index.html"), html, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(html)

	host := product.NewMiniappHost()
	t.Cleanup(host.Close)
	sess, err := host.Mount(product.MiniappSessionConfig{
		Plugin: hub.InstalledPlugin{
			ID:           "demo-app",
			Name:         "Demo App",
			Version:      "1.0.0",
			Enabled:      true,
			BundleSHA256: strings.Repeat("a", 64),
			PackageDir:   pkgDir,
			Manifest: hub.PluginManifest{
				SchemaVersion:  hub.PluginManifestSchemaVersion,
				ID:             "demo-app",
				Name:           "Demo App",
				Version:        "1.0.0",
				MinAlvaVersion: "0.1.0",
				Capabilities:   []string{"stage:miniapp"},
				Files:          map[string]string{"app/index.html": hex.EncodeToString(sum[:])},
				Miniapp: &hub.PluginMiniappSpec{
					Entry: "app/index.html",
					Title: "Demo App",
				},
			},
		},
		WorkspaceDir: wsDir,
		Theme:        "light",
	})
	if err != nil {
		t.Fatalf("Mount: %v", err)
	}

	// Request with no CallerPage in context MUST be refused (404).
	refusedBefore := miniappProtocolPages.refused.Load()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "alva-app://demo-app/app/index.html", nil)
	serveMiniappProtocol(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unbound caller status = %d, want 404", rec.Code)
	}
	if miniappProtocolPages.refused.Load() != refusedBefore+1 {
		t.Fatalf("expected refused counter increment")
	}

	// Directly calling host.ServeCallerHTTP with a bound opaque page key works for same plugin only.
	fakePage := new(mygo.Page)
	registerMiniappProtocolPage(fakePage, host, sess)
	defer unregisterMiniappProtocolPage(fakePage, host)

	okRec := httptest.NewRecorder()
	host.ServeCallerHTTP(fakePage, okRec, httptest.NewRequest(http.MethodGet, sess.EntryURL(), nil))
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), "Miniapp L2") {
		t.Fatalf("bound caller failed: status=%d body=%q", okRec.Code, okRec.Body.String())
	}
	if csp := okRec.Header().Get("Content-Security-Policy"); csp != product.MiniappCSP {
		t.Fatalf("unexpected CSP: %q", csp)
	}

	// Cross-plugin host on the same bound caller MUST be rejected.
	crossRec := httptest.NewRecorder()
	host.ServeCallerHTTP(fakePage, crossRec, httptest.NewRequest(http.MethodGet, "alva-app://other-app/app/index.html", nil))
	if crossRec.Code != http.StatusNotFound {
		t.Fatalf("cross-plugin request status = %d, want 404", crossRec.Code)
	}

	// L1 alva-html://preview document map never overlaps with L2 miniapp protocol map.
	htmlPreviewDocuments.Lock()
	_, inL1 := htmlPreviewDocuments.byPage[fakePage]
	htmlPreviewDocuments.Unlock()
	if inL1 {
		t.Fatalf("L2 miniapp page leaked into L1 htmlPreviewDocuments")
	}
}
