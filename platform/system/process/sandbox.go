package process

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"unicode/utf8"
)

const (
	maxSandboxPathLen = 4096
	maxSandboxEntries = 256
)

var (
	// ErrSandboxUnsupported is returned when an OS sandbox was requested on a
	// platform or host where the sandbox backend is unavailable and
	// FallbackIfUnavailable is false.
	ErrSandboxUnsupported = errors.New("OS sandbox is unsupported or unavailable")
	// ErrInvalidSandboxPolicy is returned when a SandboxPolicy contains missing,
	// relative, oversized, or unsafe path values.
	ErrInvalidSandboxPolicy = errors.New("invalid OS sandbox policy")
)

// SandboxPolicy defines opt-in OS-level confinement for a child process.
// A nil *SandboxPolicy preserves unsandboxed process execution.
type SandboxPolicy struct {
	// WorkspaceDir is the primary read/write directory for the child process.
	// Required when SandboxPolicy is non-nil.
	WorkspaceDir string
	// WritableDirs are optional additional directories where writes are allowed.
	WritableDirs []string
	// DenyReadDirs are sensitive directories or files blocked from read access.
	DenyReadDirs []string
	// AllowNetwork permits network access when true. Default false blocks network.
	AllowNetwork bool
	// FallbackIfUnavailable permits unsandboxed execution when the OS sandbox
	// backend is unavailable. Default false fails closed with ErrSandboxUnsupported.
	FallbackIfUnavailable bool
}

// DefaultSensitiveReadDenies returns a standard set of sensitive host credential
// paths and container sockets to deny from read access inside a sandbox.
func DefaultSensitiveReadDenies(homeDir string) []string {
	denies := make([]string, 0, 12)
	if homeDir != "" {
		homeDir = filepath.Clean(homeDir)
		denies = append(denies,
			filepath.Join(homeDir, ".ssh"),
			filepath.Join(homeDir, ".aws"),
			filepath.Join(homeDir, ".gnupg"),
			filepath.Join(homeDir, ".kube"),
			filepath.Join(homeDir, ".config", "gh"),
			filepath.Join(homeDir, ".netrc"),
			filepath.Join(homeDir, ".npmrc"),
			filepath.Join(homeDir, ".pypirc"),
			filepath.Join(homeDir, "Library", "Keychains"),
			filepath.Join(homeDir, ".kiri", "run", "docker.sock"),
			filepath.Join(homeDir, ".orbstack", "run", "docker.sock"),
		)
	}
	denies = append(denies, "/var/run/docker.sock")
	return denies
}

// Clone returns a deep copy of the policy, or nil if p is nil.
func (p *SandboxPolicy) Clone() *SandboxPolicy {
	if p == nil {
		return nil
	}
	return &SandboxPolicy{
		WorkspaceDir:          p.WorkspaceDir,
		WritableDirs:          slices.Clone(p.WritableDirs),
		DenyReadDirs:          slices.Clone(p.DenyReadDirs),
		AllowNetwork:          p.AllowNetwork,
		FallbackIfUnavailable: p.FallbackIfUnavailable,
	}
}

// Equal reports whether p and other represent the same sandbox policy.
func (p *SandboxPolicy) Equal(other *SandboxPolicy) bool {
	if p == nil || other == nil {
		return p == other
	}
	return p.WorkspaceDir == other.WorkspaceDir &&
		p.AllowNetwork == other.AllowNetwork &&
		p.FallbackIfUnavailable == other.FallbackIfUnavailable &&
		slices.Equal(p.WritableDirs, other.WritableDirs) &&
		slices.Equal(p.DenyReadDirs, other.DenyReadDirs)
}

// Validate checks that the policy is well-formed and safe to translate into an
// OS sandbox profile.
func (p *SandboxPolicy) Validate() error {
	if p == nil {
		return nil
	}
	if _, err := validateSandboxPath(p.WorkspaceDir); err != nil {
		return fmt.Errorf("%w: workspace dir: %w", ErrInvalidSandboxPolicy, err)
	}
	if len(p.WritableDirs) > maxSandboxEntries || len(p.DenyReadDirs) > maxSandboxEntries {
		return fmt.Errorf("%w: sandbox path lists exceed %d entries", ErrInvalidSandboxPolicy, maxSandboxEntries)
	}
	for i, dir := range p.WritableDirs {
		if _, err := validateSandboxPath(dir); err != nil {
			return fmt.Errorf("%w: writable dir[%d]: %w", ErrInvalidSandboxPolicy, i, err)
		}
	}
	for i, dir := range p.DenyReadDirs {
		if _, err := validateSandboxPath(dir); err != nil {
			return fmt.Errorf("%w: deny read dir[%d]: %w", ErrInvalidSandboxPolicy, i, err)
		}
	}
	return nil
}

func validateSandboxPath(raw string) (string, error) {
	if raw == "" || len(raw) > maxSandboxPathLen || !utf8.ValidString(raw) {
		return "", errors.New("path must be non-empty valid UTF-8 within length limit")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("path contains NUL, newline, or control character")
		}
	}
	if !filepath.IsAbs(raw) {
		return "", errors.New("path must be absolute")
	}
	return filepath.Clean(raw), nil
}

// expandSandboxPaths validates raw and returns its cleaned form plus its
// symlink-resolved realpath when different. If the leaf does not yet exist, it
// resolves the longest existing ancestor and rejoins the remaining suffix so
// symlinked roots (such as /var -> /private/var or /tmp -> /private/tmp) are
// covered before target creation.
func expandSandboxPaths(raw string) ([]string, error) {
	cleaned, err := validateSandboxPath(raw)
	if err != nil {
		return nil, err
	}
	out := []string{cleaned}
	if resolved := resolveSymlinksBestEffort(cleaned); resolved != "" && resolved != cleaned {
		validResolved, err := validateSandboxPath(resolved)
		if err != nil {
			return nil, fmt.Errorf("resolved symlink target invalid: %w", err)
		}
		if validResolved != cleaned {
			out = append(out, validResolved)
		}
	}
	return out, nil
}

func resolveSymlinksBestEffort(cleaned string) string {
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	cur := cleaned
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...))
		}
	}
}
