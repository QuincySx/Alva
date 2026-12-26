package product

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestReadCompanionKnowledgeSourceSecurityAndBounds(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	outside := t.TempDir()

	// Valid .md file.
	docsDir := filepath.Join(ws, "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "guide.md"), []byte("# Guide\nUse bounded reads.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, reason, err := readCompanionKnowledgeSource(t.Context(), ws, "docs/guide.md")
	if err != nil || reason != "" || res.SHA256 == "" || res.Truncated {
		t.Fatalf("valid guide.md read failed: res=%+v reason=%q err=%v", res, reason, err)
	}

	// Reject traversal, absolute paths, hidden dirs (.git/.alva/.env), and unsupported extensions (.sh/.json).
	for _, bad := range []string{"../escape.md", "/etc/hosts", ".git/config", ".alva/secret.md", ".env", "docs/script.sh", "docs/data.json", "C:guide.md"} {
		if _, reason, err := readCompanionKnowledgeSource(t.Context(), ws, bad); err == nil || reason != hub.CompanionKnowledgeStaleSourceDenied {
			t.Fatalf("expected denied for %q, got reason=%q err=%v", bad, reason, err)
		}
	}

	// Missing file -> source_missing.
	if _, reason, err := readCompanionKnowledgeSource(t.Context(), ws, "docs/missing.md"); err == nil || reason != hub.CompanionKnowledgeStaleSourceMissing {
		t.Fatalf("expected source_missing, got reason=%q err=%v", reason, err)
	}

	// Symlink file -> source_denied.
	secretFile := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(secretFile, []byte("top secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretFile, filepath.Join(docsDir, "sym.md")); err != nil {
		t.Fatal(err)
	}
	if _, reason, err := readCompanionKnowledgeSource(t.Context(), ws, "docs/sym.md"); err == nil || reason != hub.CompanionKnowledgeStaleSourceDenied {
		t.Fatalf("expected symlink file denied, got reason=%q err=%v", reason, err)
	}

	// Symlink parent dir -> source_denied.
	if err := os.Symlink(outside, filepath.Join(ws, "linkeddir")); err != nil {
		t.Fatal(err)
	}
	if _, reason, err := readCompanionKnowledgeSource(t.Context(), ws, "linkeddir/secret.md"); err == nil || reason != hub.CompanionKnowledgeStaleSourceDenied {
		t.Fatalf("expected symlink dir denied, got reason=%q err=%v", reason, err)
	}

	// Hardlinked file (nlink > 1) -> source_denied on unix.
	if err := os.Link(secretFile, filepath.Join(docsDir, "hard.md")); err == nil {
		if _, reason, err := readCompanionKnowledgeSource(t.Context(), ws, "docs/hard.md"); err == nil || reason != hub.CompanionKnowledgeStaleSourceDenied {
			t.Fatalf("expected hardlink denied, got reason=%q err=%v", reason, err)
		}
	}

	// Binary/NUL bytes -> source_denied.
	if err := os.WriteFile(filepath.Join(docsDir, "bin.txt"), []byte("hello\x00world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, reason, err := readCompanionKnowledgeSource(t.Context(), ws, "docs/bin.txt"); err == nil || reason != hub.CompanionKnowledgeStaleSourceDenied {
		t.Fatalf("expected NUL binary denied, got reason=%q err=%v", reason, err)
	}

	// Oversized > 512 KiB -> source_denied.
	big := strings.Repeat("a", hub.MaxCompanionKnowledgeSourceBytes+10)
	if err := os.WriteFile(filepath.Join(docsDir, "big.txt"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, reason, err := readCompanionKnowledgeSource(t.Context(), ws, "docs/big.txt"); err == nil || reason != hub.CompanionKnowledgeStaleSourceDenied {
		t.Fatalf("expected >512 KiB denied, got reason=%q err=%v", reason, err)
	}

	// File between 16 KiB and 512 KiB succeeds with Truncated=true and exact SHA-256 over full bytes.
	medium := strings.Repeat("中文测", 6000) // ~54 KiB
	if err := os.WriteFile(filepath.Join(docsDir, "med.md"), []byte(medium), 0o644); err != nil {
		t.Fatal(err)
	}
	medRes, _, err := readCompanionKnowledgeSource(t.Context(), ws, "docs/med.md")
	if err != nil || !medRes.Truncated || len(medRes.Content) > hub.MaxCompanionKnowledgeContentBytes || medRes.Bytes != int64(len(medium)) {
		t.Fatalf("expected clean UTF-8 truncation, got len=%d bytes=%d truncated=%v err=%v", len(medRes.Content), medRes.Bytes, medRes.Truncated, err)
	}
}
