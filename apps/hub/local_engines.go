// INPUT: context and pure values for user-enabled local Agent CLI executables
// OUTPUT: LocalEngine, LocalEngines, LocalEngineCandidate, ErrLocalEnginesConflict and the application-scoped LocalEnginesStore port
// POS: [L7 Hub product] One local-engine enablement policy independent of detection, SQLite, adapters and UI; stores paths, never credentials
package hub

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var ErrLocalEnginesConflict = errors.New("local engine settings changed; reload before saving")

// MaxLocalEngines bounds the enabled set to the five supported vendors.
const MaxLocalEngines = 5

// LocalEngine is one locally installed Agent CLI the user explicitly chose to
// use with its own local account. It records where the executable is and the
// PATH it needs to run; the CLI alone reads ConfigDirectory. No credential,
// login or session value is ever stored here.
type LocalEngine struct {
	Vendor  string `json:"vendor"`
	Command string `json:"command"`
	// Version is the display line `--version` printed when the user enabled it.
	Version string `json:"version,omitempty"`
	// Path is the PATH (absolute directories) the CLI process runs with.
	Path string `json:"path"`
	// ConfigDirectory is the CLI's own configuration directory: Codex CODEX_HOME,
	// Pi PI_CODING_AGENT_DIR, and for Claude the default ~/.claude it resolves
	// itself under the native HOME (no CLAUDE_CONFIG_DIR is set). Only the CLI
	// reads it; Alva checks that it exists.
	ConfigDirectory     string `json:"config_directory,omitempty"`
	Transport           string `json:"transport"`
	CodexSandbox        string `json:"codex_sandbox,omitempty"`
	CodexApprovalPolicy string `json:"codex_approval_policy,omitempty"`
	EnabledAt           int64  `json:"enabled_at"`
}

// LocalEngines is the committed application-level set with a positive CAS revision.
type LocalEngines struct {
	Revision uint64        `json:"revision"`
	Engines  []LocalEngine `json:"engines"`
}

// LocalEngineCandidate is one detection result: an executable location and the
// `--version` line it printed under Path. Problem explains why it is unusable.
type LocalEngineCandidate struct {
	Vendor          string `json:"vendor"`
	Name            string `json:"name"`
	Command         string `json:"command,omitempty"`
	Version         string `json:"version,omitempty"`
	Path            string `json:"path,omitempty"`
	ConfigDirectory string `json:"config_directory,omitempty"`
	Problem         string `json:"problem,omitempty"`
}

// Usable reports whether the candidate ran `--version` successfully.
func (c LocalEngineCandidate) Usable() bool {
	return c.Problem == "" && c.Command != "" && c.Version != "" && c.Path != ""
}

// LocalEnginesStore is an optional application configuration port beside
// ConnectionsStore; it never widens the six-method ExecutionStore.
type LocalEnginesStore interface {
	LocalEngines(context.Context) (LocalEngines, error)
	SaveLocalEngines(context.Context, uint64, []LocalEngine) (LocalEngines, error)
}

// LocalEngineVendors is the display order of supported local Agent CLIs.
var LocalEngineVendors = []string{"codex", "claude", "pi", "antigravity", "antigravity-cli"}

// LocalEngineName is the product display name of a supported vendor.
func LocalEngineName(vendor string) string {
	switch vendor {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude Code"
	case "pi":
		return "Pi"
	case "antigravity":
		return "Antigravity ACP"
	case "antigravity-cli":
		return "Antigravity CLI"
	}
	return vendor
}

// LocalEngineBrand returns the brand logo key for a supported local CLI vendor.
func LocalEngineBrand(vendor string) string {
	switch vendor {
	case "codex":
		return "codex"
	case "claude":
		return "claude"
	case "pi":
		return "pi"
	case "antigravity", "antigravity-cli":
		return "antigravity"
	}
	return ""
}

// ProtocolBrand returns the brand logo key for a known model connection protocol.
func ProtocolBrand(protocol string) string {
	switch protocol {
	case "anthropic":
		return "claude"
	case "gemini":
		return "gemini"
	case "openai_chat", "openai_responses":
		return "openai"
	}
	return ""
}

func localText(value string, max int, required bool) bool {
	if value == "" {
		return !required
	}
	return len(value) <= max && utf8.ValidString(value) && !strings.ContainsAny(value, "\x00\r\n")
}

func localAbsolute(value string) bool {
	return localText(value, 4096, true) && filepath.IsAbs(value)
}

// ValidLocalPath accepts a non-empty list of absolute directories.
func ValidLocalPath(path string) bool {
	if !localText(path, 32<<10, true) {
		return false
	}
	for _, directory := range filepath.SplitList(path) {
		if !filepath.IsAbs(directory) {
			return false
		}
	}
	return true
}

func (e LocalEngine) Validate() error {
	if e.Vendor != "codex" && e.Vendor != "claude" && e.Vendor != "pi" && e.Vendor != "antigravity" && e.Vendor != "antigravity-cli" {
		return errors.New("unsupported local engine vendor")
	}
	if !localAbsolute(e.Command) {
		return errors.New("local engine requires an absolute executable")
	}
	if !ValidLocalPath(e.Path) {
		return errors.New("local engine PATH must contain explicit absolute directories")
	}
	if e.ConfigDirectory != "" && !localAbsolute(e.ConfigDirectory) {
		return errors.New("local engine configuration directory must be absolute")
	}
	if !localText(e.Version, 512, false) || e.EnabledAt < 0 {
		return errors.New("invalid local engine display facts")
	}
	switch e.Vendor {
	case "codex":
		if e.Transport != "app-server" && e.Transport != "exec" {
			return errors.New("Codex transport must be app-server or exec")
		}
		if e.Transport == "exec" {
			if e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
				return errors.New("Codex native policy requires app-server transport")
			}
		} else if (e.CodexSandbox != "readOnly" && e.CodexSandbox != "workspaceWrite") || (e.CodexApprovalPolicy != "onRequest" && e.CodexApprovalPolicy != "unlessTrusted" && e.CodexApprovalPolicy != "never") {
			return errors.New("invalid Codex native policy")
		}
	case "claude":
		if e.Transport != "stream-json" && e.Transport != "exec" || e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
			return errors.New("Claude transport must be stream-json or exec")
		}
	case "pi":
		if e.Transport != "rpc" && e.Transport != "exec" || e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
			return errors.New("Pi transport must be rpc or exec")
		}
	case "antigravity":
		if e.Transport != "acp" || e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
			return errors.New("Antigravity ACP transport must be acp")
		}
	case "antigravity-cli":
		if e.Transport != "exec" || e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
			return errors.New("Antigravity CLI transport must be exec")
		}
	}
	return nil
}

func (l LocalEngines) Validate() error {
	if l.Revision == 0 || l.Revision > math.MaxInt64 {
		return errors.New("local engine settings revision required")
	}
	if len(l.Engines) > MaxLocalEngines {
		return errors.New("at most five local engines")
	}
	seen := make(map[string]bool, len(l.Engines))
	for _, engine := range l.Engines {
		if err := engine.Validate(); err != nil {
			return err
		}
		if seen[engine.Vendor] {
			return errors.New("local engine vendors must be unique")
		}
		seen[engine.Vendor] = true
	}
	return nil
}

// Find returns the enabled engine of vendor.
func (l LocalEngines) Find(vendor string) (LocalEngine, bool) {
	for _, engine := range l.Engines {
		if engine.Vendor == vendor {
			return engine, true
		}
	}
	return LocalEngine{}, false
}

func (l LocalEngines) Clone() LocalEngines {
	l.Engines = append([]LocalEngine(nil), l.Engines...)
	return l
}

// DefaultLocalEngine turns a usable detection into the enablement record with
// each vendor's default transport and, for Codex, the same native defaults as
// the --codex-sandbox/--codex-approval-policy flags.
func DefaultLocalEngine(candidate LocalEngineCandidate, enabledAt int64) (LocalEngine, error) {
	if !candidate.Usable() {
		return LocalEngine{}, errors.New("local engine was not detected as runnable")
	}
	engine := LocalEngine{Vendor: candidate.Vendor, Command: candidate.Command, Version: candidate.Version, Path: candidate.Path, ConfigDirectory: candidate.ConfigDirectory, EnabledAt: enabledAt}
	switch candidate.Vendor {
	case "codex":
		engine.Transport, engine.CodexSandbox, engine.CodexApprovalPolicy = "app-server", "workspaceWrite", "onRequest"
	case "claude":
		engine.Transport = "stream-json"
	case "pi":
		engine.Transport = "rpc"
	case "antigravity":
		engine.Transport = "acp"
	case "antigravity-cli":
		engine.Transport = "exec"
	}
	if utf8.RuneCountInString(engine.Version) > 120 {
		engine.Version = string([]rune(engine.Version)[:120])
	}
	return engine, engine.Validate()
}
