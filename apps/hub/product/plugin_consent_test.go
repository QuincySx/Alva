package product

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPluginTreeHashConsentFingerprintAndCooldown(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"id":"demo"}`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "main.js"), []byte(`export default 1;`), 0o600)

	h1, err := HashPluginTree(dir)
	if err != nil {
		t.Fatalf("HashPluginTree: %v", err)
	}
	fp1 := ComputeConsentFingerprint(PluginConsentInput{
		PluginID: "demo", ExecutionTier: "sandboxed-ui", Capabilities: []string{"ui", "tools"}, ContentHash: h1,
	})

	// Changing 1 byte invalidates contentHash and consentFingerprint.
	_ = os.WriteFile(filepath.Join(dir, "main.js"), []byte(`export default 2;`), 0o600)
	h2, err := HashPluginTree(dir)
	if err != nil {
		t.Fatalf("HashPluginTree after edit: %v", err)
	}
	fp2 := ComputeConsentFingerprint(PluginConsentInput{
		PluginID: "demo", ExecutionTier: "sandboxed-ui", Capabilities: []string{"tools", "ui"}, ContentHash: h2,
	})
	if h1 == h2 || fp1 == fp2 {
		t.Fatal("expected 1-byte modification to change both contentHash and consentFingerprint")
	}

	// Symlink inside plugin tree is strictly refused.
	_ = os.Symlink(filepath.Join(dir, "main.js"), filepath.Join(dir, "escape.js"))
	if _, err := HashPluginTree(dir); err == nil {
		t.Fatal("expected symlink rejection in HashPluginTree")
	}

	// Cooldown gate blocks repeated prompts within 30s.
	gate := NewConsentCooldownGate(30 * time.Second)
	now := time.Now().UTC()
	if !gate.AllowPrompt("demo", now) {
		t.Fatal("expected initial prompt allowed")
	}
	gate.RecordRejection("demo", now)
	if gate.AllowPrompt("demo", now.Add(10*time.Second)) {
		t.Fatal("expected prompt blocked during cooldown")
	}
	if !gate.AllowPrompt("demo", now.Add(31*time.Second)) {
		t.Fatal("expected prompt allowed after cooldown")
	}
}
