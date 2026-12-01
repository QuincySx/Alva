// INPUT: Approved native environment snapshot, explicit overrides, canonical Antigravity profile directory and semver strings
// OUTPUT: Antigravity launch constants, sanitized native/private environment builders, metadata-only profile check and semver comparison
// POS: [integration / native external-engine adapter] Keeps agy on its own local login without reading credentials while stripping conflicting auth/ACP overrides and disabling paid credits and auto-update
package process

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// agySessionSettings is session-only ("never saved" per `agy --help`):
	// prevents burning paid Google AI credits after subscription quota ends
	// (following makecindy/cindy-antigravity-plugin@b48546e4 resolve-agy.js).
	agySessionSettings = `{"useG1Credits":false}`

	// agyServerName and minimum versions follow stablyai/orca@d9f911ad
	// (antigravity-host-acp.ts and antigravity-dialect.ts).
	agyServerName     = "Antigravity ACP Server"
	agyMinVersion     = "1.5.5"
	agyRecentVersion  = "1.5.15"
	agyAutoUpdateEnv  = "AGY_CLI_DISABLE_AUTO_UPDATE"
	agyAuthRequiredID = -32000
)

// shouldScrubAgyEnv reports inherited variables that can hijack agy's keyring
// login, switch auth providers, or leak Chromium Crashpad pipes (following
// stablyai/orca@d9f911ad antigravity-acp-environment-sanitizer.ts).
func shouldScrubAgyEnv(key string) bool {
	upper := strings.ToUpper(key)
	switch upper {
	case "GEMINI_API_KEY",
		"GCLOUD_PROJECT",
		"CLOUDSDK_CORE_PROJECT",
		"AGY_ADC_AUTH",
		"AGY_ACCOUNT",
		"CHROME_CRASHPAD_PIPE_NAME":
		return true
	}
	return strings.HasPrefix(upper, "AGY_ACP_") ||
		strings.HasPrefix(upper, "AGY_LLM_GATEWAY_") ||
		strings.HasPrefix(upper, "GOOGLE_") ||
		strings.HasPrefix(upper, "CRASHPAD_")
}

func composeAgyNativeEnvironment(inherited []string, overrides map[string]string, windows bool) map[string]string {
	env := make(map[string]string)
	for _, entry := range inherited {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || shouldScrubAgyEnv(key) {
			continue
		}
		if windows && strings.EqualFold(key, agyAutoUpdateEnv) {
			continue
		}
		env[key] = value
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
	remove(agyAutoUpdateEnv)
	env[agyAutoUpdateEnv] = "true"
	return env
}

func composeAgyPrivateEnvironment(home string, overrides map[string]string, windows bool) (map[string]string, error) {
	env := make(map[string]string, len(overrides)+8)
	for key, value := range overrides {
		if windows && strings.EqualFold(key, agyAutoUpdateEnv) {
			continue
		}
		env[key] = value
	}
	env["HOME"] = home
	env["CODEX_HOME"] = filepath.Join(home, "codex")
	env["CLAUDE_CONFIG_DIR"] = filepath.Join(home, "claude")
	env["PI_CODING_AGENT_DIR"] = filepath.Join(home, "pi")
	env[agyAutoUpdateEnv] = "true"
	platformEnv, err := platformHome(home)
	if err != nil {
		return nil, err
	}
	for key, value := range platformEnv {
		env[key] = value
	}
	return env, nil
}

// agyNativeProfile checks, by directory metadata only, that the native HOME
// resolves Antigravity's default profile to the approved canonical directory.
// Nothing inside the profile directory is ever opened or read.
func agyNativeProfile(env map[string]string, profile string, windows bool) error {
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
		return errors.New("native Antigravity profile requires an absolute native home directory")
	}
	canonical, err := filepath.EvalSymlinks(filepath.Join(home, ".gemini", "antigravity-cli"))
	if err != nil || canonical != profile {
		return errors.New("native Antigravity profile is no longer the approved home .gemini/antigravity-cli directory; choose the local account again")
	}
	return nil
}

func parseSemver3(version string) ([3]int, bool) {
	v := strings.TrimSpace(strings.TrimPrefix(version, "v"))
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, part := range parts {
		if part == "" {
			return [3]int{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func compareSemver(a, b string) (int, bool) {
	va, okA := parseSemver3(a)
	vb, okB := parseSemver3(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range 3 {
		if va[i] < vb[i] {
			return -1, true
		}
		if va[i] > vb[i] {
			return 1, true
		}
	}
	return 0, true
}
