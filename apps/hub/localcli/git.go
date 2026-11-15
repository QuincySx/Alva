// INPUT: The same login-shell/process/well-known search directories as Detect, the macOS developer directory (`xcode-select -p`) and `git --version`
// OUTPUT: DetectGit producing one hub.GitCandidate; a real Git is preferred and the macOS /usr/bin/git shim is never run
// POS: [L7 Hub product] Locates an absolute Git executable for the user's explicit approval; reads no Git configuration, repository or credential
package localcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

// appleGitShim is the macOS stub that opens the system "install Command Line
// Tools" dialog when no developer directory is installed. Detection never runs
// it, even when the tools exist: it uses the real Git inside them instead.
const appleGitShim = "/usr/bin/git"

// commandLineTools is the standalone tools' default developer directory.
const commandLineTools = "/Library/Developer/CommandLineTools"

// DetectGit returns the first runnable Git in the search directories that is
// not the macOS shim (a Homebrew or other real install). When only the shim
// exists it uses <developer directory>/usr/bin/git if the developer tools are
// installed; otherwise it reports that they are missing without running anything.
func DetectGit(ctx context.Context, env Environment) hub.GitCandidate {
	shim := false
	var failed hub.GitCandidate
	for _, dir := range searchDirectories(ctx, env) {
		command := filepath.Join(dir, "git")
		if !executable(command) {
			continue
		}
		if gitShim(env, command) {
			shim = true
			continue
		}
		candidate := probeGit(ctx, env, command)
		if candidate.Usable() {
			return candidate
		}
		if failed.Command == "" {
			failed = candidate
		}
	}
	if shim {
		if developer, err := developerDirectory(ctx, env); err == nil {
			command := filepath.Join(developer, "usr", "bin", "git")
			if executable(command) && !gitShim(env, command) {
				candidate := probeGit(ctx, env, command)
				if candidate.Usable() {
					return candidate
				}
				if failed.Command == "" {
					failed = candidate
				}
			}
		}
		if failed.Command == "" {
			return hub.GitCandidate{Problem: "需要安装 Xcode 命令行工具", NeedsCommandLineTools: true}
		}
	}
	if failed.Command != "" {
		return failed
	}
	return hub.GitCandidate{Problem: "未找到 Git"}
}

// gitShim also catches a link that resolves to the shim.
func gitShim(env Environment, command string) bool {
	paths := []string{filepath.Clean(command)}
	if resolved, err := filepath.EvalSymlinks(command); err == nil {
		paths = append(paths, resolved)
	}
	for _, path := range paths {
		if runtime.GOOS == "darwin" && path == appleGitShim || slices.Contains(env.GitShims, path) {
			return true
		}
	}
	return false
}

// developerDirectory asks `xcode-select -p`, which only prints the selected
// directory and never offers an install, then falls back to the standalone
// tools' default location. Outside macOS there is no developer directory.
func developerDirectory(ctx context.Context, env Environment) (string, error) {
	if env.DeveloperDirectory != nil {
		return env.DeveloperDirectory(ctx)
	}
	if runtime.GOOS != "darwin" {
		return "", errors.New("no developer directory outside macOS")
	}
	output := runBounded(ctx, 5*time.Second, "/usr/bin/xcode-select", []string{"-p"}, []string{"PATH=/usr/bin:/bin"}, "/", 4<<10)
	if dir := firstLine(output); filepath.IsAbs(dir) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir, nil
		}
	}
	if executable(filepath.Join(commandLineTools, "usr", "bin", "git")) {
		return commandLineTools, nil
	}
	return "", errors.New("Xcode Command Line Tools are not installed")
}

// probeGit runs exactly `git --version` with a cleared environment, like the
// approved worktree owner: no HOME, system or global Git configuration.
func probeGit(ctx context.Context, env Environment, command string) hub.GitCandidate {
	timeout := env.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	environ := []string{"PATH=" + filepath.Dir(command), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "LC_ALL=C"}
	version := firstLine(runBounded(ctx, timeout, command, []string{"--version"}, environ, "/", 4<<10))
	if !strings.HasPrefix(version, "git version ") {
		return hub.GitCandidate{Command: command, Problem: "无法运行 git --version"}
	}
	return hub.GitCandidate{Command: command, Version: version}
}
