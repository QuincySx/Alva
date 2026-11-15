// INPUT: Fake Git executables, a fake shim that leaves a marker when run, stubbed developer directories and search paths in temp dirs
// OUTPUT: Regressions that DetectGit prefers a real Git, never runs the shim, uses the developer tools' Git only when installed and reports missing tools
// POS: [L7 Hub product test] Detection never runs the developer's real Git or the macOS /usr/bin/git shim
//go:build !windows

package localcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fakeGit answers exactly `git --version`; any other run leaves a marker.
func fakeGit(t *testing.T, path, version, marker string) {
	t.Helper()
	writeExecutable(t, path, "#!/bin/sh\nif [ \"$1\" = \"--version\" ] && [ $# -eq 1 ]; then echo '"+version+"'; exit 0; fi\ntouch '"+marker+"'\nexit 1\n")
}

// fakeShim stands in for /usr/bin/git: running it at all is the failure.
func fakeShim(t *testing.T, path, marker string) {
	t.Helper()
	writeExecutable(t, path, "#!/bin/sh\ntouch '"+marker+"'\necho 'git version 0.0.0 (shim)'\n")
}

func gitEnvironment(root string, shims []string, developer func(context.Context) (string, error), dirs ...string) Environment {
	return Environment{Home: filepath.Join(root, "home"), LoginPath: func(context.Context) (string, error) { return "", errors.New("no login shell") },
		KnownDirectories: func(string) []string { return dirs }, GitShims: shims, DeveloperDirectory: developer}
}

func realRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func noShimRun(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("detection ran the Git shim", err)
	}
}

func TestDetectGitPrefersARealGitOverTheShimAndNeverRunsTheShim(t *testing.T) {
	root := realRoot(t)
	marker := filepath.Join(root, "shim-ran")
	shimDir, brewDir := filepath.Join(root, "usr", "bin"), filepath.Join(root, "opt", "homebrew", "bin")
	fakeShim(t, filepath.Join(shimDir, "git"), marker)
	fakeGit(t, filepath.Join(brewDir, "git"), "git version 2.47.0", marker)
	developerAsked := false
	// The shim's directory comes first, as in a PATH with /usr/bin before Homebrew.
	found := DetectGit(t.Context(), gitEnvironment(root, []string{filepath.Join(shimDir, "git")}, func(context.Context) (string, error) {
		developerAsked = true
		return "", errors.New("unused")
	}, shimDir, brewDir))
	if !found.Usable() || found.Command != filepath.Join(brewDir, "git") || found.Version != "git version 2.47.0" || found.NeedsCommandLineTools {
		t.Fatalf("real Git not preferred: %+v", found)
	}
	if developerAsked {
		t.Fatal("asked for the developer directory although a real Git was found")
	}
	noShimRun(t, marker)
}

func TestDetectGitWithOnlyTheShimAndNoCommandLineToolsRunsNothing(t *testing.T) {
	root := realRoot(t)
	marker := filepath.Join(root, "shim-ran")
	shimDir := filepath.Join(root, "usr", "bin")
	fakeShim(t, filepath.Join(shimDir, "git"), marker)
	found := DetectGit(t.Context(), gitEnvironment(root, []string{filepath.Join(shimDir, "git")}, func(context.Context) (string, error) {
		return "", errors.New("xcode-select: error: unable to get active developer directory")
	}, shimDir))
	if found.Usable() || !found.NeedsCommandLineTools || found.Problem != "需要安装 Xcode 命令行工具" || found.Command != "" {
		t.Fatalf("missing tools not reported: %+v", found)
	}
	noShimRun(t, marker)
	// A link elsewhere that resolves to the shim is the shim too.
	linkDir := filepath.Join(root, "local", "bin")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(shimDir, "git"), filepath.Join(linkDir, "git")); err != nil {
		t.Fatal(err)
	}
	found = DetectGit(t.Context(), gitEnvironment(root, []string{filepath.Join(shimDir, "git")}, func(context.Context) (string, error) { return "", errors.New("none") }, linkDir))
	if !found.NeedsCommandLineTools {
		t.Fatalf("link to the shim was run or accepted: %+v", found)
	}
	noShimRun(t, marker)
}

func TestDetectGitUsesTheInstalledDeveloperToolsGitInsteadOfTheShim(t *testing.T) {
	root := realRoot(t)
	marker := filepath.Join(root, "shim-ran")
	shimDir, developer := filepath.Join(root, "usr", "bin"), filepath.Join(root, "CommandLineTools")
	fakeShim(t, filepath.Join(shimDir, "git"), marker)
	fakeGit(t, filepath.Join(developer, "usr", "bin", "git"), "git version 2.39.5 (Apple Git-154)", marker)
	found := DetectGit(t.Context(), gitEnvironment(root, []string{filepath.Join(shimDir, "git")}, func(context.Context) (string, error) { return developer, nil }, shimDir))
	if !found.Usable() || found.Command != filepath.Join(developer, "usr", "bin", "git") || found.Version != "git version 2.39.5 (Apple Git-154)" {
		t.Fatalf("developer tools Git not used: %+v", found)
	}
	noShimRun(t, marker)
}

func TestDetectGitReportsNotFoundAndBrokenVersion(t *testing.T) {
	root := realRoot(t)
	marker := filepath.Join(root, "ran")
	empty := filepath.Join(root, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if found := DetectGit(t.Context(), gitEnvironment(root, nil, nil, empty)); found.Problem != "未找到 Git" || found.Usable() || found.NeedsCommandLineTools {
		t.Fatalf("not found: %+v", found)
	}
	broken := filepath.Join(root, "broken")
	writeExecutable(t, filepath.Join(broken, "git"), "#!/bin/sh\necho 'not git'\n")
	found := DetectGit(t.Context(), gitEnvironment(root, nil, nil, broken))
	if found.Usable() || found.Problem != "无法运行 git --version" || found.Command != filepath.Join(broken, "git") {
		t.Fatalf("broken Git accepted: %+v", found)
	}
	// A later runnable Git still wins over an earlier broken one.
	good := filepath.Join(root, "good")
	fakeGit(t, filepath.Join(good, "git"), "git version 2.50.1", marker)
	if found = DetectGit(t.Context(), gitEnvironment(root, nil, nil, broken, good)); found.Command != filepath.Join(good, "git") || !found.Usable() {
		t.Fatalf("runnable Git after a broken one not used: %+v", found)
	}
	noShimRun(t, marker)
}

func TestTheSystemGitShimIsRecognizedWithoutConfiguration(t *testing.T) {
	if got := gitShim(Environment{}, "/usr/bin/git"); got != (runtime.GOOS == "darwin") {
		t.Fatalf("zero-value environment shim rule on %s: %v", runtime.GOOS, got)
	}
	if gitShim(Environment{}, "/opt/homebrew/bin/git") {
		t.Fatal("a Homebrew Git treated as the shim")
	}
}
