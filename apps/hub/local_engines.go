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
	CodexSandbox        string   `json:"codex_sandbox,omitempty"`
	CodexApprovalPolicy string   `json:"codex_approval_policy,omitempty"`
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
	ID, Name, Brand          string
	Binary, ProfileDirectory string
	Transports               []string
	NativeHome               bool
	CodexPolicy              bool
	ValidateVersion          func(string) error
}

var engineIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func (s EngineSpec) Validate() error {
	if !engineIDPattern.MatchString(s.ID) || s.ID == "alva" || !localText(s.Name, 128, true) || len(s.Transports) == 0 {
		return errors.New("invalid engine specification")
	}
	if (s.Binary != "" && !engineIDPattern.MatchString(s.Binary)) || (s.ProfileDirectory != "" && (s.Binary == "" || !filepath.IsLocal(s.ProfileDirectory))) || s.NativeHome && s.ProfileDirectory == "" {
		return errors.New("invalid local engine probe")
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
