package process

import (
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/QuincySx/Alva/platform/storage/redaction"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
)

// Environment merge/defaults follow makecindy/cindy@5f9a219d8d789ac96de779e17c61b8126845f1bd:
// packages/maker-core/src/agents/codex/env-builder.ts and agents/shared/terminal-output.ts.
// Its desktop runtime-configs.ts supplies no HOME override. Alva has no bundled
// PATH prepend or optional toolchain-cap setting to contribute here.
func (a *Adapter) codexEnvironment() (map[string]string, error) {
	codexHome, err := a.codexHome()
	if err != nil {
		return nil, err
	}
	return composeCodexEnvironment(a.nativeEnvironment(), a.config.Env, codexHome, runtime.GOOS == "windows"), nil
}

// allowedNativeEnvKey reports whether an ambient host environment variable name
// belongs to the explicit safe allowlist for Codex/Claude native profiles.
// Arbitrary ambient variables and secrets (API keys, cloud credentials, tokens)
// are never inherited unless explicitly supplied through Config.Env or a
// connection overlay.
func allowedNativeEnvKey(raw string) bool {
	key := strings.ToUpper(strings.TrimSpace(raw))
	if key == "" {
		return false
	}
	normalized := strings.NewReplacer("-", "_", ".", "_").Replace(key)
	if isCredentialEnvKey(normalized) {
		return false
	}
	switch key {
	case "PATH", "PATHEXT", "HOME", "USER", "LOGNAME", "USERNAME", "SHELL",
		"USERPROFILE", "HOMEDRIVE", "HOMEPATH", "SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "COMSPEC",
		"APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "COMMONPROGRAMFILES",
		"TMPDIR", "TEMP", "TMP",
		"LANG", "LANGUAGE", "TZ", "TERM", "COLORTERM", "NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE", "FORCE_COLOR",
		"TERM_PROGRAM", "TERM_PROGRAM_VERSION",
		"PYTHONUTF8", "PYTHONIOENCODING", "NODE_OPTIONS", "NODE_TLS_REJECT_UNAUTHORIZED",
		"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
		"SSH_AUTH_SOCK", "SSH_AGENT_PID", "GPG_TTY",
		"EDITOR", "VISUAL", "PAGER", "DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS",
		"__CF_USER_TEXT_ENCODING", "SECURITYSESSIONID",
		"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR",
		"MISE_DATA_DIR", "MISE_CONFIG_DIR", "MISE_CACHE_DIR", "MISE_STATE_DIR", "MISE_SHIMS_DIR",
		"HOMEBREW_PREFIX", "HOMEBREW_CELLAR", "HOMEBREW_REPOSITORY",
		"VOLTA_HOME", "FNM_DIR", "NVM_DIR", "ASDF_DATA_DIR", "ASDF_DIR",
		"PNPM_HOME", "BUN_INSTALL", "DENO_DIR", "CARGO_HOME", "RUSTUP_HOME", "GOPATH", "GOROOT":
		return true
	}
	return strings.HasPrefix(key, "LC_")
}

func isCredentialEnvKey(normalized string) bool {
	return normalized == "KEY" || normalized == "TOKEN" || normalized == "SECRET" || normalized == "APIKEY" ||
		normalized == "PASSWORD" || normalized == "AUTH" || normalized == "AUTHORIZATION" ||
		normalized == "COOKIE" || normalized == "SET_COOKIE" ||
		strings.HasSuffix(normalized, "_KEY") || strings.HasSuffix(normalized, "_TOKEN") ||
		strings.HasSuffix(normalized, "_SECRET") || strings.HasSuffix(normalized, "_PASSWORD") ||
		strings.HasSuffix(normalized, "_AUTH") || strings.HasSuffix(normalized, "_COOKIE")
}

func composeCodexEnvironment(inherited []string, overrides map[string]string, codexHome string, windows bool) map[string]string {
	env := make(map[string]string)
	for _, entry := range inherited {
		if key, value, ok := strings.Cut(entry, "="); ok && allowedNativeEnvKey(key) {
			env[key] = value
		}
	}
	set := func(key, value string) {
		if windows {
			for inherited := range env {
				if strings.EqualFold(inherited, key) {
					delete(env, inherited)
				}
			}
		}
		env[key] = value
	}
	for key, value := range overrides {
		if key == "NO_PROXY" || key == "no_proxy" || windows && strings.EqualFold(key, "NO_PROXY") {
			env[key] = value
		} else {
			set(key, value)
		}
	}
	set("CODEX_HOME", codexHome)
	for key, value := range map[string]string{"PYTHONUTF8": "1", "PYTHONIOENCODING": "utf-8", "NO_COLOR": "1", "CLICOLOR": "0", "FORCE_COLOR": "0", "TERM": "dumb", "PSStyle__OutputRendering": "PlainText"} {
		_, exists := env[key]
		if !exists && windows {
			for inherited := range env {
				if strings.EqualFold(inherited, key) {
					exists = true
					break
				}
			}
		}
		if !exists {
			set(key, value)
		}
	}
	var bypass []string
	seen := make(map[string]bool)
	proxyValues := []string{env["NO_PROXY"], env["no_proxy"]}
	if windows {
		var aliases []string
		for key := range env {
			if key != "NO_PROXY" && key != "no_proxy" && strings.EqualFold(key, "NO_PROXY") {
				aliases = append(aliases, key)
			}
		}
		sort.Strings(aliases)
		for _, key := range aliases {
			proxyValues = append(proxyValues, env[key])
		}
	}
	for _, value := range append(proxyValues, "127.0.0.1,localhost,::1") {
		for _, entry := range strings.Split(value, ",") {
			entry = strings.TrimSpace(entry)
			if entry != "" && !seen[entry] {
				seen[entry] = true
				bypass = append(bypass, entry)
			}
		}
	}
	delete(env, "no_proxy")
	set("NO_PROXY", strings.Join(bypass, ","))
	return env
}

// Inherited public paths/locales are not credentials. Only known credential
// keys join the existing conservative policy for explicitly supplied overrides.
func nativeEnvironmentSecrets(effective, overrides map[string]string) []string {
	known := make(map[string]bool)
	for _, value := range redaction.EnvironmentSecrets(overrides) {
		known[value] = true
	}
	for key, value := range effective {
		key = strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(key))
		if value != "" && isCredentialEnvKey(key) {
			known[value] = true
		}
	}
	values := make([]string, 0, len(known))
	for value := range known {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		if len(values[i]) != len(values[j]) {
			return len(values[i]) > len(values[j])
		}
		return values[i] < values[j]
	})
	return values
}

// printEnvironment isolates HOME and supplies only the selected vendor profile.
func (a *Adapter) printEnvironment() (map[string]string, error) {
	env := make(map[string]string)
	for key, value := range a.config.Env {
		env[key] = value
	}
	// Only the selected CLI may read an explicitly approved configuration directory.
	// HOME and every other vendor profile remain inside the private engine state.
	home, err := private.EnsureDir(filepath.Join(a.config.StateDirectory, "home"))
	if err != nil {
		return nil, err
	}
	env["HOME"] = home
	env["CODEX_HOME"] = filepath.Join(home, "codex")
	env["CLAUDE_CONFIG_DIR"] = filepath.Join(home, "claude")
	env["PI_CODING_AGENT_DIR"] = filepath.Join(home, "pi")
	if a.config.CLIConfigDirectory != "" {
		if key := processDrivers[a.config.Vendor].profileEnv; key != "" {
			env[key] = a.config.CLIConfigDirectory
		}
	}
	platformEnv, err := platformHome(home)
	if err != nil {
		return nil, err
	}
	for key, value := range platformEnv {
		env[key] = value
	}
	return env, nil
}
