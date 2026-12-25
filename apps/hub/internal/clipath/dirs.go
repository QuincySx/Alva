// Package clipath builds search paths for local CLI discovery and interactive shells.
// It never runs shell startup files or opens agent configuration.
package clipath

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// KnownDirectories are common install locations of npm/mise/asdf/nvm
// /Homebrew CLIs and the node they need, after the user's own login PATH.
func KnownDirectories(home string) []string {
	dirs := []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".agy", "bin")}
	if runtime.GOOS == "windows" {
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			dirs = append(dirs, filepath.Join(localAppData, "agy", "bin"))
		}
	}
	for _, pattern := range []string{
		filepath.Join(home, ".local", "share", "mise", "installs", "*", "latest", "node_modules", ".bin"),
		filepath.Join(home, ".local", "share", "mise", "installs", "*", "latest", "bin"),
		filepath.Join(home, ".nvm", "versions", "node", "*", "bin"),
	} {
		matches, _ := filepath.Glob(pattern)
		slices.Sort(matches)
		dirs = append(dirs, matches...)
	}
	return append(dirs,
		filepath.Join(home, ".local", "share", "mise", "shims"),
		filepath.Join(home, ".asdf", "shims"),
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, "Library", "pnpm"),
		"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
}

// Unique keeps the first absolute occurrence of each directory and drops
// entries that could not survive a PATH round trip.
func Unique(dirs []string) []string {
	seen := make(map[string]bool, len(dirs))
	var out []string
	for _, dir := range dirs {
		if dir == "" || !filepath.IsAbs(dir) || strings.ContainsAny(dir, string(os.PathListSeparator)+"\x00\r\n") {
			continue
		}
		dir = filepath.Clean(dir)
		if !seen[dir] {
			seen[dir] = true
			out = append(out, dir)
		}
	}
	return out
}
