package smallpen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderPagePreviewHTMLSanitizesAndInlinesTokens(t *testing.T) {
	root := t.TempDir()
	pkgDir := filepath.Join(root, "demo.smallpen")
	if err := os.MkdirAll(filepath.Join(pkgDir, "pages", "main"), 0o755); err != nil {
		t.Fatal(err)
	}
	tokens := `@font-face { font-family: "X"; src: url(https://evil.example/f.woff2); }
:root { --color-canvas: #FAFAFA; --color-surface: #FFFFFF; --color-accent: #4D5CCE; }
:root[data-appearance="dark"] { --color-canvas: #12141A; }`
	if err := os.WriteFile(filepath.Join(pkgDir, "tokens.css"), []byte(tokens), 0o644); err != nil {
		t.Fatal(err)
	}
	page := `<!doctype html><html><head><title>XSS &amp; Preview</title><link rel="stylesheet" href="https://evil.example/a.css"></head>
<body class="w-full"><div class="bg-surface p-3 rounded-card border" onclick="alert(1)">
<script>alert('xss')</script>
<iframe src="https://evil.example"></iframe>
<a href="javascript:alert(2)">Bad</a>
<img src="https://tracker.example/p.png" onerror="alert(3)">
<sp-use component="MenuItem" data-name="Save"><p data-name="Label">保存</p></sp-use>
<div style="background-image:url(https://evil.example/bg.png)">SafeText</div>
</div></body></html>`
	if err := os.WriteFile(filepath.Join(pkgDir, "pages", "main", "home.html"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := RenderPagePreviewHTML(root, "demo.smallpen", "pages/main/home.html", true)
	if err != nil {
		t.Fatalf("RenderPagePreviewHTML: %v", err)
	}
	if !strings.Contains(out, `data-appearance="dark"`) || !strings.Contains(out, `--color-canvas: #12141A`) {
		t.Fatalf("missing dark mode or inlined tokens:\n%s", out)
	}
	if !strings.Contains(out, `data-sp-component="MenuItem"`) || !strings.Contains(out, "保存") {
		t.Fatalf("sp-use not expanded cleanly:\n%s", out)
	}
	for _, banned := range []string{"<script", "<iframe", "onclick=", "onerror=", "javascript:", "https://evil.example", "https://tracker.example", "@font-face", "<link "} {
		if strings.Contains(strings.ToLower(out), banned) {
			t.Fatalf("sanitized preview still contains %q:\n%s", banned, out)
		}
	}
}

func TestRenderRealAlvaSmallPenPageReadOnly(t *testing.T) {
	const realPkg = "../../docs/design/alva/alva.smallpen"
	if info, err := os.Stat(realPkg); err != nil || !info.IsDir() {
		t.Skip("real alva.smallpen package not present")
	}
	out, err := RenderPagePreviewHTML("../../docs/design/alva", "alva.smallpen", "pages/交互/46b 会话操作.html", false)
	if err != nil {
		t.Fatalf("RenderPagePreviewHTML real page: %v", err)
	}
	if len(out) == 0 || len(out) > MaxPreviewHTMLBytes {
		t.Fatalf("unexpected output length: %d", len(out))
	}
	if !strings.Contains(out, "--color-surface: #FFFFFF") || !strings.Contains(out, "路由与故障切换") || !strings.Contains(out, `data-sp-component="MenuItem"`) {
		t.Fatalf("real page preview missing expected tokens or content")
	}
	if strings.Contains(out, "@font-face") || strings.Contains(out, "<script") {
		t.Fatalf("real page preview leaked @font-face or <script>")
	}
}

func TestRenderPagePreviewBlocksStyleBreakoutAndSymlinkTokens(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secretCSS := filepath.Join(outside, "secret.css")
	if err := os.WriteFile(secretCSS, []byte(`:root { --secret: "leaked"; }`), 0o600); err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Join(root, "sec.smallpen")
	if err := os.MkdirAll(filepath.Join(pkgDir, "pages"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Mixed-case </Style><script> breakout in tokens.css must be stripped.
	if err := os.WriteFile(filepath.Join(pkgDir, "tokens.css"), []byte(`:root { --a: 1; } </Style><script>alert(9)</script>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "pages", "p.html"), []byte(`<body><svg><foreignObject><script>alert(10)</script></foreignObject></svg><p>ok</p></body>`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := RenderPagePreviewHTML(root, "sec.smallpen", "pages/p.html", false)
	if err != nil {
		t.Fatalf("RenderPagePreviewHTML: %v", err)
	}
	lower := strings.ToLower(out)
	for _, banned := range []string{"</style><script", "<script", "alert(9)", "<foreignobject"} {
		if strings.Contains(lower, banned) {
			t.Fatalf("preview leaked %q:\n%s", banned, out)
		}
	}

	// Replace tokens.css with symlink -> must be rejected.
	if err := os.Remove(filepath.Join(pkgDir, "tokens.css")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretCSS, filepath.Join(pkgDir, "tokens.css")); err != nil {
		t.Fatal(err)
	}
	if _, err := RenderPagePreviewHTML(root, "sec.smallpen", "pages/p.html", false); err == nil {
		t.Fatal("expected symlinked tokens.css to be rejected")
	}
}
