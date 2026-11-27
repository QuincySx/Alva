// INPUT: runtime/filepath and reviewed source, executable, desktop and verification paths
// OUTPUT: Shared checkout scope and role paths for architecture guards
// POS: Keeps physical role locations explicit while negative fixtures independently verify exact package boundaries.
package architecture_test

import (
	"path/filepath"
	"runtime"
	"testing"
)

const (
	commandRoot       = "cmd"
	directDesktopRoot = "apps/direct/desktop"
	hubDesktopRoot    = "apps/hub/desktop"
	sharedChatRoot    = "apps/ui/chat"
	sharedModulesRoot = "apps/ui/modules"
	sharedKitRoot     = "apps/ui/kit"
	validationRoot    = "tests/architecture"
	extensibilityRoot = "tests/extensibility"
)

func goRoot() string {
	_, source, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(filepath.Dir(source)))
}

func skipSourceDirectory(root, path string) bool {
	if path == root {
		return false
	}
	switch filepath.Base(path) {
	case ".git", ".mygo", "build", "vendor":
		return true
	}
	return path == filepath.Join(root, ".claude", "worktrees")
}

func TestSourceDirectoryScope(t *testing.T) {
	root := filepath.Join(t.TempDir(), "build")
	for _, tc := range []struct {
		path string
		skip bool
	}{
		{".", false},
		{".git", true},
		{".claude", false},
		{".claude/worktrees", true},
		{"docs/.claude/worktrees", false},
		{"docs/hidden/worktrees", false},
		{"apps/hub/build", true},
		{".mygo", true},
		{"vendor", true},
	} {
		if got := skipSourceDirectory(root, filepath.Join(root, filepath.FromSlash(tc.path))); got != tc.skip {
			t.Errorf("skipSourceDirectory(%q) = %v, want %v", tc.path, got, tc.skip)
		}
	}
}

func desktopPackage(name string) bool {
	return under(name, directDesktopRoot) || under(name, hubDesktopRoot) || under(name, sharedChatRoot) || under(name, sharedModulesRoot) || under(name, sharedKitRoot)
}
