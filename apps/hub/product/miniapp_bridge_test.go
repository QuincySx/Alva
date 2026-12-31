package product_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

func setupMiniappFixture(t *testing.T, callbacks product.MiniappHostCallbacks, maxConc int) (*product.MiniappHost, *product.MiniappSession, string, string) {
	t.Helper()
	pkgDir := t.TempDir()
	wsDir := t.TempDir()

	indexHTML := []byte("<!doctype html><link rel=\"stylesheet\" href=\"/alva-tokens.css\"><h1>Anim Studio</h1>")
	appJS := []byte("console.log('ready');")
	if err := os.MkdirAll(filepath.Join(pkgDir, "ui"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "ui", "index.html"), indexHTML, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "ui", "app.js"), appJS, 0o644); err != nil {
		t.Fatal(err)
	}
	// Undeclared file present on disk inside pkgDir that MUST NOT be served.
	if err := os.WriteFile(filepath.Join(pkgDir, "ui", "undeclared.txt"), []byte("secret-undeclared"), 0o644); err != nil {
		t.Fatal(err)
	}

	plugin := hub.InstalledPlugin{
		ID:           "anim-studio",
		Name:         "Anim Studio",
		Version:      "1.0.0",
		BundleSHA256: strings.Repeat("c", 64),
		PackageDir:   pkgDir,
		Enabled:      true,
		Manifest: hub.PluginManifest{
			SchemaVersion:  1,
			ID:             "anim-studio",
			Name:           "Anim Studio",
			Version:        "1.0.0",
			MinAlvaVersion: "0.1.0",
			Capabilities:   []string{"stage:miniapp"},
			Files: map[string]string{
				"ui/index.html": sha256Hex(indexHTML),
				"ui/app.js":     sha256Hex(appJS),
			},
			Miniapp: &hub.PluginMiniappSpec{
				Entry:         "ui/index.html",
				Title:         "Anim Studio",
				MediaDirs:     []string{"assets/clips"},
				CompanionChat: "open",
			},
			Requires: &hub.PluginRequiresSpec{
				MCP:        []string{"media"},
				Connectors: []string{"feishu-1"},
				Tools:      []string{"ffmpeg"},
			},
		},
	}

	host := product.NewMiniappHost()
	t.Cleanup(host.Close)

	sess, err := host.Mount(product.MiniappSessionConfig{
		Plugin:             plugin,
		WorkspaceDir:       wsDir,
		Theme:              "dark",
		Callbacks:          callbacks,
		MaxToolConcurrency: maxConc,
	})
	if err != nil {
		t.Fatalf("Mount miniapp session: %v", err)
	}
	return host, sess, pkgDir, wsDir
}

func doMiniappRPC(t *testing.T, handler http.Handler, endpoint, token, contentType string, rawBody []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "alva-app://anim-studio/_alva/"+endpoint, bytes.NewReader(rawBody))
	if token != "" {
		req.Header.Set(product.MiniappBridgeTokenHeader, token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestMiniappStaticAssetsTokensAndMediaRangeStreaming(t *testing.T) {
	host, sess, pkgDir, wsDir := setupMiniappFixture(t, product.MiniappHostCallbacks{}, 0)

	if sess.EntryURL() != "alva-app://anim-studio/app/ui/index.html" {
		t.Fatalf("unexpected EntryURL: %q", sess.EntryURL())
	}

	// 1. Declared static asset succeeds with strict L2 CSP and security headers.
	req := httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/app/ui/index.html", nil)
	rec := httptest.NewRecorder()
	host.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /app/ui/index.html status=%d body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != product.MiniappCSP {
		t.Fatalf("unexpected CSP:\ngot:  %q\nwant: %q", got, product.MiniappCSP)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("expected nosniff, got %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected no-store, got %q", got)
	}
	if !strings.Contains(rec.Body.String(), "Anim Studio") {
		t.Fatalf("unexpected body: %q", rec.Body.String())
	}

	// 2. Undeclared file inside PackageDir must be rejected (404).
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/app/ui/undeclared.txt", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for undeclared file, got %d", rec.Code)
	}

	// 3. Traversal and symlink inside PackageDir must be rejected (403).
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/app/../../etc/passwd", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for traversal, got %d", rec.Code)
	}
	// Replace declared file with a symlink to outside secret -> must be rejected.
	outsideSecret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("TOP-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(pkgDir, "ui", "app.js")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(pkgDir, "ui", "app.js")); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/app/ui/app.js", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for symlinked package asset, got %d", rec.Code)
	}

	// 4. GET /alva-tokens.css serves light/dark and prefers-color-scheme variables.
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/alva-tokens.css", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /alva-tokens.css status=%d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("expected text/css, got %q", ct)
	}
	css := rec.Body.String()
	for _, needle := range []string{
		"--alva-bg:", "--alva-surface:", "--alva-text:", "--alva-text-muted:",
		"--alva-border:", "--alva-accent:", `[data-theme="light"]`, `[data-theme="dark"]`, "prefers-color-scheme: dark",
	} {
		if !strings.Contains(css, needle) {
			t.Fatalf("expected %q in /alva-tokens.css", needle)
		}
	}

	// 5. GET /media/<relpath> supports HTTP Range (206 Partial Content) within media_dirs & state_dirs.
	clipData := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	clipPath := filepath.Join(wsDir, "assets", "clips", "intro.mp4")
	if err := os.MkdirAll(filepath.Dir(clipPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clipPath, clipData, 0o644); err != nil {
		t.Fatal(err)
	}
	rangeReq := httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/media/assets/clips/intro.mp4", nil)
	rangeReq.Header.Set("Range", "bytes=0-9")
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, rangeReq)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content for media Range, got %d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "0123456789" {
		t.Fatalf("expected first 10 bytes, got %q", rec.Body.String())
	}
	if cr := rec.Header().Get("Content-Range"); cr != "bytes 0-9/36" {
		t.Fatalf("expected Content-Range bytes 0-9/36, got %q", cr)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); csp != product.MiniappMediaCSP {
		t.Fatalf("expected scriptless MiniappMediaCSP on /media/*, got %q", csp)
	}
	// Active HTML/extensionless HTML/SVG files under /media/* MUST get scriptless CSP and never text/html.
	for _, tc := range []struct {
		name   string
		body   string
		wantCT string
	}{
		{name: "evil.html", body: "<!doctype html><script>alert(1)</script>", wantCT: "application/octet-stream"},
		{name: "sniffme", body: "<html><body><script>alert(1)</script></body></html>", wantCT: "application/octet-stream"},
		{name: "vector.svg", body: "<svg xmlns=\"http://www.w3.org/2000/svg\"><script>alert(1)</script></svg>", wantCT: "image/svg+xml"},
	} {
		p := filepath.Join(wsDir, "assets", "clips", tc.name)
		if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
			t.Fatal(err)
		}
		rec = httptest.NewRecorder()
		host.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/media/assets/clips/"+tc.name, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /media/%s status=%d", tc.name, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != tc.wantCT {
			t.Fatalf("GET /media/%s Content-Type=%q, want %q", tc.name, ct, tc.wantCT)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); csp != product.MiniappMediaCSP || !strings.Contains(csp, "script-src 'none'") {
			t.Fatalf("GET /media/%s missing scriptless CSP, got %q", tc.name, csp)
		}
	}
	// Media inside default state_dir (.alva/apps/anim-studio) is also streamable with Range.
	stateClip := filepath.Join(wsDir, ".alva", "apps", "anim-studio", "preview.wav")
	if err := os.MkdirAll(filepath.Dir(stateClip), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateClip, []byte("RIFF0123456789WAVE"), 0o644); err != nil {
		t.Fatal(err)
	}
	stateRangeReq := httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/media/.alva/apps/anim-studio/preview.wav", nil)
	stateRangeReq.Header.Set("Range", "bytes=4-13")
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, stateRangeReq)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123456789" {
		t.Fatalf("expected 206 + 0123456789 for state_dir media, got %d %q", rec.Code, rec.Body.String())
	}

	// 6. Media outside declared dirs, .git, or symlink escape must be rejected (403).
	if err := os.WriteFile(filepath.Join(wsDir, "private.env"), []byte("API_KEY=123"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/media/private.env", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for out-of-scope media, got %d", rec.Code)
	}
	// Symlink inside media_dirs pointing to workspace secret (still inside workspace!) must be rejected.
	if err := os.Symlink(filepath.Join("..", "..", "private.env"), filepath.Join(wsDir, "assets", "clips", "leak.mp4")); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	host.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/media/assets/clips/leak.mp4", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for intra-workspace symlink escape in media, got %d", rec.Code)
	}
	// Caller binding rejects unbound callers and cross-plugin hosts.
	caller := new(int)
	host.BindCaller(caller, sess)
	rec = httptest.NewRecorder()
	host.ServeCallerHTTP(new(int), rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/alva-tokens.css", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unbound caller, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	host.ServeCallerHTTP(caller, rec, httptest.NewRequest(http.MethodGet, "alva-app://other-app/alva-tokens.css", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-plugin host on bound caller, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	host.ServeCallerHTTP(caller, rec, httptest.NewRequest(http.MethodGet, "alva-app://anim-studio/alva-tokens.css", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for bound caller, got %d", rec.Code)
	}
}

func TestMiniappBridgeAuthStateAndSymlinkRejection(t *testing.T) {
	host, sess, _, wsDir := setupMiniappFixture(t, product.MiniappHostCallbacks{}, 0)
	tok := sess.BridgeToken()

	// Missing or wrong token -> 403.
	if rec := doMiniappRPC(t, host, "state/list", "", "application/json", []byte(`{}`)); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing bridge token, got %d", rec.Code)
	}
	if rec := doMiniappRPC(t, host, "state/list", "wrong-token", "application/json", []byte(`{}`)); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong bridge token, got %d", rec.Code)
	}
	// Wrong Content-Type -> 415.
	if rec := doMiniappRPC(t, host, "state/list", tok, "text/plain", []byte(`{}`)); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for non-json content-type, got %d", rec.Code)
	}
	// Oversized RPC body (>256 KiB for non-state/write, >4 MiB for state/write) -> 413.
	oversized := bytes.Repeat([]byte("a"), int(product.MiniappMaxRPCBodyBytes)+10)
	if rec := doMiniappRPC(t, host, "state/list", tok, "application/json", oversized); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized RPC body, got %d", rec.Code)
	}
	oversizedWrite := bytes.Repeat([]byte("w"), int(product.MiniappMaxStateWriteBytes)+10)
	if rec := doMiniappRPC(t, host, "state/write", tok, "application/json", oversizedWrite); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >4 MiB state/write body, got %d", rec.Code)
	}

	// Non-existent state dir lists cleanly before first write.
	rec := doMiniappRPC(t, host, "state/list", tok, "application/json", []byte(`{}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("state/list non-existent status=%d body=%q", rec.Code, rec.Body.String())
	}

	// Existing empty state directory MUST return 200 [] (not HTTP 500 on io.EOF).
	emptyStateDir := filepath.Join(wsDir, ".alva", "apps", "anim-studio")
	if err := os.MkdirAll(emptyStateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec = doMiniappRPC(t, host, "state/list", tok, "application/json", []byte(`{}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Fatalf("state/list existing empty dir status=%d body=%q", rec.Code, rec.Body.String())
	}

	// Atomic state write + read + list inside default state dir (.alva/apps/anim-studio).
	writePayload, _ := json.Marshal(map[string]string{
		"path":    ".alva/apps/anim-studio/scenes/scene1.json",
		"content": `{"fps":24,"frames":120}`,
	})
	rec = doMiniappRPC(t, host, "state/write", tok, "application/json", writePayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("state/write status=%d body=%q", rec.Code, rec.Body.String())
	}
	// Ensure no temp files left behind in scenes dir.
	sceneDirEntries, err := os.ReadDir(filepath.Join(wsDir, ".alva", "apps", "anim-studio", "scenes"))
	if err != nil || len(sceneDirEntries) != 1 || sceneDirEntries[0].Name() != "scene1.json" {
		t.Fatalf("unexpected files after atomic write: %v err=%v", sceneDirEntries, err)
	}

	readPayload, _ := json.Marshal(map[string]string{"path": ".alva/apps/anim-studio/scenes/scene1.json"})
	rec = doMiniappRPC(t, host, "state/read", tok, "application/json", readPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("state/read status=%d body=%q", rec.Code, rec.Body.String())
	}
	var readResp struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Size    int    `json:"size"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &readResp); err != nil {
		t.Fatal(err)
	}
	if readResp.Content != `{"fps":24,"frames":120}` || readResp.Size != len(readResp.Content) {
		t.Fatalf("unexpected state/read response: %+v", readResp)
	}

	listPayload, _ := json.Marshal(map[string]string{"path": ".alva/apps/anim-studio/scenes"})
	rec = doMiniappRPC(t, host, "state/list", tok, "application/json", listPayload)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scene1.json"`) {
		t.Fatalf("unexpected state/list response: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// Out-of-scope write/read and symlink escape must be rejected (403).
	for _, bad := range []string{"outside.json", ".git/config", ".alva/apps/anim-studio/../../escape.txt"} {
		p, _ := json.Marshal(map[string]string{"path": bad, "content": "evil"})
		if rec := doMiniappRPC(t, host, "state/write", tok, "application/json", p); rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for state/write %q, got %d", bad, rec.Code)
		}
		rp, _ := json.Marshal(map[string]string{"path": bad})
		if rec := doMiniappRPC(t, host, "state/read", tok, "application/json", rp); rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for state/read %q, got %d", bad, rec.Code)
		}
	}

	// Symlink inside state dir pointing outside state dir must be rejected on both read & write.
	outsideTarget := filepath.Join(wsDir, "ws-secret.txt")
	if err := os.WriteFile(outsideTarget, []byte("DO-NOT-TOUCH"), 0o600); err != nil {
		t.Fatal(err)
	}
	symInState := filepath.Join(wsDir, ".alva", "apps", "anim-studio", "escape-link.txt")
	if err := os.Symlink(outsideTarget, symInState); err != nil {
		t.Fatal(err)
	}
	symRead, _ := json.Marshal(map[string]string{"path": ".alva/apps/anim-studio/escape-link.txt"})
	if rec := doMiniappRPC(t, host, "state/read", tok, "application/json", symRead); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for symlink state/read, got %d", rec.Code)
	}
	symWrite, _ := json.Marshal(map[string]string{"path": ".alva/apps/anim-studio/escape-link.txt", "content": "overwritten"})
	if rec := doMiniappRPC(t, host, "state/write", tok, "application/json", symWrite); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for symlink state/write, got %d", rec.Code)
	}
	if b, err := os.ReadFile(outsideTarget); err != nil || string(b) != "DO-NOT-TOUCH" {
		t.Fatalf("outside target modified via symlink: %q err=%v", string(b), err)
	}
}

func TestMiniappBridgeCatalogToolsChatUIAndPreload(t *testing.T) {
	var (
		mu             sync.Mutex
		gotDraft       product.MiniappDraftRequest
		gotToast       string
		gotPill        product.MiniappLivePillSpec
		toolBlockCh    = make(chan struct{})
		toolStartedCh  = make(chan struct{}, 4)
		toolCanceledCh = make(chan struct{}, 1)
	)

	callbacks := product.MiniappHostCallbacks{
		Catalog: func(ctx context.Context, kind string) ([]product.MiniappCatalogItem, error) {
			return []product.MiniappCatalogItem{
				{
					ID:           "model-1",
					Name:         "Claude",
					Kind:         kind,
					Status:       "ready",
					Capabilities: []string{"vision", "tools"},
				},
			}, nil
		},
		InvokeTool: func(ctx context.Context, name string, args json.RawMessage) (any, error) {
			switch name {
			case "ffmpeg":
				var m map[string]any
				_ = json.Unmarshal(args, &m)
				if m["mode"] == "huge" {
					return strings.Repeat("Z", int(product.MiniappMaxToolOutputBytes)+1024), nil
				}
				if m["mode"] == "block" {
					toolStartedCh <- struct{}{}
					select {
					case <-toolBlockCh:
						return map[string]any{"ok": true}, nil
					case <-ctx.Done():
						toolCanceledCh <- struct{}{}
						return nil, ctx.Err()
					}
				}
				return map[string]any{"tool": name, "args": m}, nil
			default:
				return map[string]any{"mcp_tool": name}, nil
			}
		},
		StageDraft: func(ctx context.Context, req product.MiniappDraftRequest) error {
			mu.Lock()
			gotDraft = req
			mu.Unlock()
			return nil
		},
		ShowToast: func(ctx context.Context, message string) error {
			mu.Lock()
			gotToast = message
			mu.Unlock()
			return nil
		},
		SetLivePill: func(ctx context.Context, spec product.MiniappLivePillSpec) error {
			mu.Lock()
			gotPill = spec
			mu.Unlock()
			return nil
		},
	}

	host, sess, _, _ := setupMiniappFixture(t, callbacks, 1)
	tok := sess.BridgeToken()

	// 1. host/catalog returns sanitized summary and rejects unsupported kind.
	rec := doMiniappRPC(t, host, "host/catalog", tok, "application/json", []byte(`{"kind":"models"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("host/catalog status=%d body=%q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"model-1"`) || !strings.Contains(rec.Body.String(), `"vision"`) {
		t.Fatalf("unexpected catalog body: %q", rec.Body.String())
	}
	rec = doMiniappRPC(t, host, "host/catalog", tok, "application/json", []byte(`{"kind":"credentials"}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid catalog kind, got %d", rec.Code)
	}

	// 2. tool/invoke allows declared tool and unambiguous MCP forms; rejects undeclared or malformed forms with 403.
	rec = doMiniappRPC(t, host, "tool/invoke", tok, "application/json", []byte(`{"name":"ffmpeg","args":{"fps":24}}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ffmpeg"`) {
		t.Fatalf("expected 200 for declared tool ffmpeg, got %d %q", rec.Code, rec.Body.String())
	}
	for _, allowed := range []string{"media:probe", "media.probe", "mcp:media:probe", "mcp__media__probe"} {
		payload, _ := json.Marshal(map[string]string{"name": allowed})
		rec = doMiniappRPC(t, host, "tool/invoke", tok, "application/json", payload)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"`+allowed+`"`) {
			t.Fatalf("expected 200 for declared MCP tool %q, got %d %q", allowed, rec.Code, rec.Body.String())
		}
	}
	for _, forbidden := range []string{
		"rm_rf",
		"shell",
		"media-evil:probe",
		"other:tool",
		"media:",
		"media.",
		"media:a:b",
		"media.a.b",
		"mcp:media:",
		"mcp:other:probe",
		"mcp:media:a:b",
		"mcp__media__",
		"mcp__media___probe",
		"mcp__media__a__b",
		"mcp__other__probe",
	} {
		payload, _ := json.Marshal(map[string]string{"name": forbidden})
		rec = doMiniappRPC(t, host, "tool/invoke", tok, "application/json", payload)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for undeclared/malformed tool %q, got %d", forbidden, rec.Code)
		}
	}
	// Output exceeding 512 KiB is rejected.
	rec = doMiniappRPC(t, host, "tool/invoke", tok, "application/json", []byte(`{"name":"ffmpeg","args":{"mode":"huge"}}`))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for >512 KiB tool output, got %d", rec.Code)
	}

	// 3. chat/stageDraft stages draft without auto-sending and enforces 32 KiB cap.
	rec = doMiniappRPC(t, host, "chat/stageDraft", tok, "application/json", []byte(`{"text":"Refine scene 2 pacing","contextRef":"scenes/scene2.json"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("chat/stageDraft status=%d body=%q", rec.Code, rec.Body.String())
	}
	mu.Lock()
	if gotDraft.PluginID != "anim-studio" || gotDraft.Text != "Refine scene 2 pacing" || gotDraft.ContextRef != "scenes/scene2.json" {
		t.Fatalf("unexpected staged draft: %+v", gotDraft)
	}
	mu.Unlock()
	hugeDraft, _ := json.Marshal(map[string]string{"text": strings.Repeat("d", product.MiniappMaxDraftTextBytes+1)})
	if rec = doMiniappRPC(t, host, "chat/stageDraft", tok, "application/json", hugeDraft); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >32 KiB draft, got %d", rec.Code)
	}

	// 4. ui/toast and ui/setLivePill enforce bounds and reject arbitrary coordinates.
	rec = doMiniappRPC(t, host, "ui/toast", tok, "application/json", []byte(`{"message":"Export complete"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("ui/toast status=%d body=%q", rec.Code, rec.Body.String())
	}
	mu.Lock()
	if gotToast != "Export complete" {
		t.Fatalf("unexpected toast: %q", gotToast)
	}
	mu.Unlock()

	rec = doMiniappRPC(t, host, "ui/setLivePill", tok, "application/json", []byte(`{"active":true,"label":"Rendering 48%","progress":48,"tone":"accent"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("ui/setLivePill status=%d body=%q", rec.Code, rec.Body.String())
	}
	mu.Lock()
	if !gotPill.Active || gotPill.Label != "Rendering 48%" || gotPill.Progress != 48 || gotPill.Tone != "accent" {
		t.Fatalf("unexpected live pill: %+v", gotPill)
	}
	mu.Unlock()
	// Out-of-range progress, >80 rune label, and unknown coordinate fields must fail with 400.
	for _, badPill := range []string{
		`{"active":true,"label":"x","progress":101}`,
		`{"active":true,"label":"x","progress":-1}`,
		`{"active":true,"label":"` + strings.Repeat("a", 81) + `","progress":10}`,
		`{"active":true,"label":"x","progress":10,"x":100,"y":200}`,
	} {
		if rec = doMiniappRPC(t, host, "ui/setLivePill", tok, "application/json", []byte(badPill)); rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid live pill %s, got %d", badPill, rec.Code)
		}
	}

	// 5. Concurrency limit (MaxToolConcurrency=1) returns 429 and session Close cancels in-flight call.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = doMiniappRPC(t, host, "tool/invoke", tok, "application/json", []byte(`{"name":"ffmpeg","args":{"mode":"block"}}`))
	}()
	select {
	case <-toolStartedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for blocking tool invocation to start")
	}
	rec = doMiniappRPC(t, host, "tool/invoke", tok, "application/json", []byte(`{"name":"ffmpeg","args":{"fps":24}}`))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when tool concurrency limit reached, got %d", rec.Code)
	}
	sess.Close()
	select {
	case <-toolCanceledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected session Close() to cancel in-flight tool invocation")
	}
	close(toolBlockCh)
	wg.Wait()

	// 6. Preload script freezes window.alva, injects token/theme, and strips WebRTC/file-picker hatches.
	preload := product.MiniappPreloadScript("tok-123", "anim-studio", "dark")
	for _, needle := range []string{
		"Object.freeze",
		`lock(window, "alva", alva)`,
		"RTCPeerConnection",
		"showPicker",
		`dataset.theme = theme`,
		`"dark"`,
		`"tok-123"`,
		`alva-app://`,
		product.MiniappBridgeTokenHeader,
		`state/read`,
		`state/write`,
		`state/list`,
		`host/catalog`,
		`tool/invoke`,
		`chat/stageDraft`,
		`ui/toast`,
		`ui/setLivePill`,
	} {
		if !strings.Contains(preload, needle) {
			t.Fatalf("expected %q in MiniappPreloadScript", needle)
		}
	}

	// 7. Content rules validate plugin ID and allow only same-plugin alva-app origin + data/blob/about.
	rules, err := product.MiniappContentRules("anim-studio")
	if err != nil {
		t.Fatalf("MiniappContentRules: %v", err)
	}
	if !strings.Contains(rules, `"^alva-app://anim-studio/"`) {
		t.Fatalf("unexpected content rules: %s", rules)
	}
	if _, err := product.MiniappContentRules("../evil"); err == nil {
		t.Fatal("expected invalid plugin id to fail MiniappContentRules")
	}
}
