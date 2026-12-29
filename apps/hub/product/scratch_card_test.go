package product

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadScratchCardMutuallyExclusiveCSPAndContainment(t *testing.T) {
	dir := t.TempDir()
	// Create a valid local PNG and a local-image HTML card.
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte("png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gallery.html"), []byte(`<div><img src="shot.png"></div>`), 0o600); err != nil {
		t.Fatal(err)
	}
	card, err := LoadScratchCard(dir, "sess-1", "gallery.html", "Scene 1")
	if err != nil {
		t.Fatalf("LoadScratchCard local image failed: %v", err)
	}
	if !card.HasLocalImages || card.ExternalCDNLoaded || !strings.Contains(card.CSP, "script-src 'none'") {
		t.Fatalf("expected strict local-image CSP blocking scripts/CDNs: %+v", card)
	}

	// Mixing local image + external CDN MUST be rejected (prevents exfiltration).
	mixed := `<div><img src="shot.png"><script src="https://cdn.jsdelivr.net/npm/chart.js"></script></div>`
	if err := os.WriteFile(filepath.Join(dir, "mixed.html"), []byte(mixed), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadScratchCard(dir, "sess-1", "mixed.html", "Mixed"); err == nil {
		t.Fatal("expected mutually exclusive CSP error for mixed local image + CDN")
	}

	// Pure CDN chart card with zero local images is allowed and blocks connect-src.
	cdnCard := `<div><script src="https://cdn.jsdelivr.net/npm/chart.js"></script></div>`
	if err := os.WriteFile(filepath.Join(dir, "chart.html"), []byte(cdnCard), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := LoadScratchCard(dir, "sess-1", "chart.html", "Chart")
	if err != nil {
		t.Fatalf("LoadScratchCard pure CDN failed: %v", err)
	}
	if !doc.ExternalCDNLoaded || doc.HasLocalImages || !strings.Contains(doc.CSP, "connect-src 'none'") {
		t.Fatalf("unexpected pure CDN card: %+v", doc)
	}

	// Symlink escape MUST be rejected.
	outside := filepath.Join(t.TempDir(), "secret.html")
	_ = os.WriteFile(outside, []byte("<b>secret</b>"), 0o600)
	_ = os.Symlink(outside, filepath.Join(dir, "link.html"))
	if _, err := LoadScratchCard(dir, "sess-1", "link.html", "Escape"); err == nil {
		t.Fatal("expected symlink rejection")
	}
}
