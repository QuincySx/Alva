package hub

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var ErrLocalEnginesConflict = errors.New("local engine settings changed; reload before saving")

// MaxLocalEngines bounds the size of the persisted application record.
const MaxLocalEngines = 64

// MaxLocalEngineModels bounds optional concrete model IDs stored per local engine.
const MaxLocalEngineModels = 32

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
	// Models are optional explicit model IDs offered beside engine-default.
	Models    []string `json:"models,omitempty"`
	EnabledAt int64    `json:"enabled_at"`
}

// IsLocalEngineTarget reports whether t routes through a local external CLI
// engine (either its engine-default route or an explicit concrete model ID).
func IsLocalEngineTarget(t Target) bool {
	return t.EngineID != "" && t.EngineID != "alva" && t.ProviderID == "engine-default"
}

// NormalizeLocalModels trims, deduplicates, and validates user-entered model IDs
// for a local external CLI engine.
func NormalizeLocalModels(models []string) ([]string, error) {
	if len(models) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, raw := range models {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if id == "engine-default" || !localText(id, 256, true) {
			return nil, fmt.Errorf("invalid local engine model %q", id)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > MaxLocalEngineModels {
			return nil, errors.New("local engine model limit exceeded")
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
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

// EngineSpec describes one engine at the product boundary. Executable adapters
// and probing are installed by the host. The first transport is the local default.
type EngineSpec struct {
	Interactive, Standalone  bool
	ID, Name, Brand          string
	Binary, ProfileDirectory string
	NPMPackage               string
	Transports               []string
	NativeHome               bool
	CodexPolicy              bool
	ValidateVersion          func(string) error
}

const (
	LocalInstallMise = "mise"
	LocalInstallNPM  = "npm"
)

var (
	engineIDPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	npmPackagePattern = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]{0,127}$`)
)

// LocalInstallCommand returns the safe, argument-separated executable and args
// for installing an official npm CLI package with mise or npm.
func LocalInstallCommand(pkg, method string) (binary string, args []string, display string, ok bool) {
	if !npmPackagePattern.MatchString(pkg) {
		return "", nil, "", false
	}
	switch method {
	case LocalInstallMise:
		args = []string{"use", "-g", "npm:" + pkg}
		return "mise", args, "mise use -g npm:" + pkg, true
	case LocalInstallNPM:
		args = []string{"install", "-g", pkg}
		return "npm", args, "npm install -g " + pkg, true
	default:
		return "", nil, "", false
	}
}

// SuggestedLocalModels returns well-known model IDs for a local external engine
// so users can immediately click to select models even before or without a live
// CLI model-list query.
func SuggestedLocalModels(vendor string) []string {
	switch vendor {
	case "codex", "codex-acp":
		return []string{"gpt-5.4", "gpt-5.3-codex", "gpt-5.2-codex", "o3", "o4-mini"}
	case "claude", "claude-acp":
		return []string{"sonnet", "opus", "haiku", "claude-sonnet-4-6", "claude-opus-4-6", "claude-haiku-4-5"}
	case "pi":
		return []string{"claude-sonnet-4-6", "gpt-5.4", "o3"}
	case "antigravity", "antigravity-cli":
		return []string{"gemini-2.5-pro", "gemini-2.5-flash"}
	default:
		return nil
	}
}

// LocalEngineShortName returns a concise human-readable executor name for UI
// chips and executor pills (never raw uppercase engine IDs).
func LocalEngineShortName(engineID string) string {
	switch engineID {
	case "alva":
		return "Alva"
	case "codex":
		return "Codex"
	case "codex-acp":
		return "Codex ACP"
	case "claude":
		return "Claude Code"
	case "claude-acp":
		return "Claude ACP"
	case "pi":
		return "Pi"
	case "antigravity":
		return "Antigravity ACP"
	case "antigravity-cli":
		return "Antigravity CLI"
	default:
		return LocalEngineName(engineID)
	}
}

// LocalEngineAccountGroup maps engines that share the same underlying local
// subscription/account (e.g. codex + codex-acp both use ~/.codex) to one
// unified model source group so subscription models are not listed twice.
func LocalEngineAccountGroup(engineID string) (groupKey, label, brand, defaultName string) {
	switch engineID {
	case "codex", "codex-acp":
		return "local-account:codex", "Codex 订阅", "codex", "Codex 默认"
	case "claude", "claude-acp":
		return "local-account:claude", "Claude 订阅", "claude", "Claude 默认"
	case "pi":
		return "local-account:pi", "Pi 本地", "pi", "Pi 默认"
	case "antigravity", "antigravity-cli":
		return "local-account:antigravity", "Antigravity", "antigravity", "Antigravity 默认"
	default:
		name := LocalEngineName(engineID)
		return "local-account:" + engineID, name, LocalEngineBrand(engineID), name + " 默认"
	}
}

// ConnectionCompatibleEngine reports whether an external local engine can
// execute turns against a saved API connection using the given protocol.
func ConnectionCompatibleEngine(protocol, engineID string) bool {
	switch protocol {
	case "openai_responses", "openai_chat":
		return engineID == "codex" || engineID == "codex-acp" || engineID == "pi"
	case "anthropic":
		return engineID == "claude" || engineID == "claude-acp" || engineID == "pi"
	case "gemini":
		return engineID == "pi"
	default:
		return false
	}
}

func (s EngineSpec) Validate() error {
	if !engineIDPattern.MatchString(s.ID) || s.ID == "alva" || !localText(s.Name, 128, true) || len(s.Transports) == 0 {
		return errors.New("invalid engine specification")
	}
	if (s.Binary != "" && !engineIDPattern.MatchString(s.Binary)) || (s.ProfileDirectory != "" && (s.Binary == "" || !filepath.IsLocal(s.ProfileDirectory))) || s.NativeHome && s.ProfileDirectory == "" {
		return errors.New("invalid local engine probe")
	}
	if s.NPMPackage != "" && !npmPackagePattern.MatchString(s.NPMPackage) {
		return errors.New("invalid local engine npm package")
	}
	for _, t := range s.Transports {
		if !engineIDPattern.MatchString(t) {
			return errors.New("invalid engine transport")
		}
	}
	return nil
}

func BuiltinEngineSpecs() []EngineSpec {
	return []EngineSpec{codexSpec(), codexACPSpec(), claudeSpec(), claudeACPSpec(), piSpec(), agyACPSpec(), agyCLISpec()}
}

func engineSpec(id string) (EngineSpec, bool) {
	for _, spec := range BuiltinEngineSpecs() {
		if spec.ID == id {
			return spec, true
		}
	}
	return EngineSpec{}, false
}

var LocalEngineVendors = func() []string {
	var ids []string
	for _, spec := range BuiltinEngineSpecs() {
		ids = append(ids, spec.ID)
	}
	return ids
}()

func LocalEngineName(vendor string) string {
	if s, ok := engineSpec(vendor); ok {
		return s.Name
	}
	return vendor
}

func LocalEngineBrand(vendor string) string {
	s, _ := engineSpec(vendor)
	return s.Brand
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
	if !engineIDPattern.MatchString(e.Vendor) || e.Vendor == "alva" || !engineIDPattern.MatchString(e.Transport) {
		return errors.New("invalid local engine identity or transport")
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
	if len(e.Models) > MaxLocalEngineModels {
		return errors.New("local engine model limit exceeded")
	}
	seenModels := make(map[string]bool, len(e.Models))
	for _, id := range e.Models {
		if id != strings.TrimSpace(id) || id == "engine-default" || !localText(id, 256, true) || seenModels[id] {
			return errors.New("invalid or duplicate local engine model")
		}
		seenModels[id] = true
	}
	if spec, ok := engineSpec(e.Vendor); ok {
		return spec.ValidateLocal(e)
	}
	// Uninstalled plugins can retain their persisted settings. Admission is
	// checked against the installed specification before activation.
	if e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
		return errors.New("unsupported engine policy")
	}
	return nil
}

func (s EngineSpec) ValidateLocal(e LocalEngine) error {
	if e.Vendor != s.ID || !slices.Contains(s.Transports, e.Transport) {
		return fmt.Errorf("unsupported %s transport %q", s.Name, e.Transport)
	}
	if s.CodexPolicy {
		if e.Transport == "exec" {
			if e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
				return errors.New("Codex native policy requires app-server transport")
			}
		} else if (e.CodexSandbox != "readOnly" && e.CodexSandbox != "workspaceWrite") || (e.CodexApprovalPolicy != "onRequest" && e.CodexApprovalPolicy != "unlessTrusted" && e.CodexApprovalPolicy != "never") {
			return errors.New("invalid Codex native policy")
		}
	} else if e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
		return errors.New("unsupported engine policy")
	}
	return nil
}

func (l LocalEngines) Validate() error {
	if l.Revision == 0 || l.Revision > math.MaxInt64 {
		return errors.New("local engine settings revision required")
	}
	if len(l.Engines) > MaxLocalEngines {
		return errors.New("local engine limit exceeded")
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
	for i := range l.Engines {
		if l.Engines[i].Models != nil {
			l.Engines[i].Models = append([]string(nil), l.Engines[i].Models...)
		}
	}
	return l
}

// DefaultLocalEngine turns a usable detection into the enablement record with
// each vendor's default transport and, for Codex, the same native defaults as
// the --codex-sandbox/--codex-approval-policy flags.
func DefaultLocalEngine(candidate LocalEngineCandidate, enabledAt int64) (LocalEngine, error) {
	spec, ok := engineSpec(candidate.Vendor)
	if !ok {
		return LocalEngine{}, errors.New("unsupported local engine vendor")
	}
	return spec.DefaultLocalEngine(candidate, enabledAt)
}

func (s EngineSpec) DefaultLocalEngine(candidate LocalEngineCandidate, enabledAt int64) (LocalEngine, error) {
	if err := s.Validate(); err != nil {
		return LocalEngine{}, err
	}
	if !candidate.Usable() {
		return LocalEngine{}, errors.New("local engine was not detected as runnable")
	}
	engine := LocalEngine{Vendor: candidate.Vendor, Command: candidate.Command, Version: candidate.Version, Path: candidate.Path, ConfigDirectory: candidate.ConfigDirectory, EnabledAt: enabledAt}
	engine.Transport = s.Transports[0]
	if s.CodexPolicy {
		engine.CodexSandbox, engine.CodexApprovalPolicy = "workspaceWrite", "onRequest"
	}
	if err := s.ValidateLocal(engine); err != nil {
		return LocalEngine{}, err
	}
	if utf8.RuneCountInString(engine.Version) > 120 {
		engine.Version = string([]rune(engine.Version)[:120])
	}
	return engine, engine.Validate()
}
