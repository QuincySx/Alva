// INPUT: Approved native environment snapshot, explicit overrides and the canonical Claude profile directory
// OUTPUT: Claude native-profile environment (native HOME, no CLAUDE_CONFIG_DIR) and its metadata-only pre-start profile check
// POS: [integration / native external-engine adapter] The user's own Claude login resolves exactly as in a terminal; nothing inside the profile is read
package process

import (
	"errors"
	"path/filepath"
	"strings"
)

// Claude Code keeps the user's own login under the default profile only.
// Checked against the installed Claude Code 2.1.325 bundle (2026-11-15,
// without running it): the keychain item is "Claude Code-credentials" only
// while CLAUDE_CONFIG_DIR is unset; any value, even ~/.claude, appends
// "-<sha256(dir)[:8]>" to the item name, and the global config moves from
// $HOME/.claude.json to $CLAUDE_CONFIG_DIR/.claude.json; without it the
// profile is homedir()/.claude. So "use the local account" means the native
// environment and HOME with both Claude profile variables removed.
var claudeProfileVariables = []string{"CLAUDE_CONFIG_DIR", "CLAUDE_SECURESTORAGE_CONFIG_DIR"}

func composeClaudeNativeEnvironment(inherited []string, overrides map[string]string, windows bool) map[string]string {
	env := make(map[string]string)
	for _, entry := range inherited {
		if key, value, ok := strings.Cut(entry, "="); ok {
			env[key] = value
		}
	}
	remove := func(key string) {
		for existing := range env {
			if existing == key || windows && strings.EqualFold(existing, key) {
				delete(env, existing)
			}
		}
	}
	for key, value := range overrides {
		remove(key)
		env[key] = value
	}
	for _, key := range claudeProfileVariables {
		remove(key)
	}
	return env
}

// claudeNativeProfile checks, by directory metadata only, that the native HOME
// resolves Claude's default profile to the approved canonical directory, so
// the route's account identity is the profile the CLI will actually use.
func claudeNativeProfile(env map[string]string, profile string, windows bool) error {
	key := "HOME"
	if windows {
		key = "USERPROFILE"
	}
	home := ""
	for existing, value := range env {
		if existing == key || windows && strings.EqualFold(existing, key) {
			home = value
		}
	}
	if home == "" || !filepath.IsAbs(home) {
		return errors.New("native Claude profile requires an absolute native home directory")
	}
	canonical, err := filepath.EvalSymlinks(filepath.Join(home, ".claude"))
	if err != nil || canonical != profile {
		return errors.New("native Claude profile is no longer the approved home .claude directory; choose the local account again")
	}
	return nil
}
