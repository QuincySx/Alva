package projectfiles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestIsSensitivePathRules(t *testing.T) {
	t.Parallel()
	for _, denied := range []string{
		".env", ".env.local", "config/.env.production",
		".ssh/config", "keys/id_rsa", "keys/id_ed25519",
		".aws/credentials", ".gnupg/secring.gpg", ".azure/profile",
		".kube/config", "Keychains/login.keychain", ".npmrc", ".netrc", ".pypirc",
		"tls/server.pem", "tls/server.key", "cert.p12", "cert.pfx", "app.keystore",
	} {
		if !IsSensitivePath(denied) {
			t.Errorf("expected IsSensitivePath(%q) == true", denied)
		}
	}
	for _, allowed := range []string{
		"README.md", "src/main.go", "docs/env.md", "env.go", "config/app.json",
	} {
		if IsSensitivePath(allowed) {
			t.Errorf("expected IsSensitivePath(%q) == false", allowed)
		}
	}
}

func TestRootPathGuardRejectsTraversalSymlinksAndSensitiveFiles(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(dir, "linkdir")); err != nil {
		t.Fatal(err)
	}

	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })

	if got, err := b.guard.CheckRead(t.Context(), "ok.txt"); err != nil || got != filepath.Join(dir, "ok.txt") {
		t.Fatalf("CheckRead(ok.txt) = (%q, %v)", got, err)
	}
	for _, bad := range []string{
		"", "a\x00b", ".env", "../outside.txt", filepath.Join(outside, "secret.txt"),
		"link.txt", "linkdir/secret.txt",
	} {
		if got, err := b.guard.CheckRead(t.Context(), bad); err == nil {
			t.Errorf("CheckRead(%q) unexpectedly succeeded with %q", bad, got)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := b.guard.CheckRead(ctx, "ok.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Open rejects symlinked root directory.
	linkRoot := filepath.Join(outside, "project-link")
	if err = os.Symlink(dir, linkRoot); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(linkRoot); err == nil {
		t.Fatal("Open accepted symlinked directory")
	}
}
