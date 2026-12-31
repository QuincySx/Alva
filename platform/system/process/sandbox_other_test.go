//go:build !darwin

package process

import (
	"errors"
	"testing"
)

func TestNonDarwinSandboxFailsClosedUnlessFallback(t *testing.T) {
	ws := t.TempDir()
	if SandboxEffective(&SandboxPolicy{WorkspaceDir: ws}) || SandboxEffective(&SandboxPolicy{WorkspaceDir: ws, FallbackIfUnavailable: true}) {
		t.Fatal("SandboxEffective must be false on platforms without an OS sandbox backend")
	}
	_, _, err := wrapSandbox(&SandboxPolicy{WorkspaceDir: ws}, "/bin/sh", []string{"-c", "true"})
	if !errors.Is(err, ErrSandboxUnsupported) {
		t.Fatalf("expected ErrSandboxUnsupported, got: %v", err)
	}
	cmd, args, err := wrapSandbox(&SandboxPolicy{WorkspaceDir: ws, FallbackIfUnavailable: true}, "/bin/sh", []string{"-c", "true"})
	if err != nil || cmd != "/bin/sh" || len(args) != 2 {
		t.Fatalf("expected fallback passthrough, got cmd=%q args=%v err=%v", cmd, args, err)
	}
	_, _, err = wrapSandbox(&SandboxPolicy{WorkspaceDir: "", FallbackIfUnavailable: true}, "/bin/sh", nil)
	if !errors.Is(err, ErrInvalidSandboxPolicy) {
		t.Fatalf("expected ErrInvalidSandboxPolicy even with fallback, got: %v", err)
	}
}
