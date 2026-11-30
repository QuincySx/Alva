// INPUT: context and pure values for the application-level Git host access and per-Turn file savepoint choices
// OUTPUT: WorkspaceFeatures, GitAccess, GitCandidate, ErrWorkspaceFeaturesConflict, the WorkspaceFeaturesStore port
// POS: [L7 Hub product] Settings counterpart of --git-executable/--git-host-approved and --turn-changes; stores one executable path and two choices, never credentials
package hub

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
)

var ErrWorkspaceFeaturesConflict = errors.New("Git and savepoint settings changed; reload before saving")

// WorkspaceFeatures are the application-level choices that otherwise need the
// launch flags --git-executable with --git-host-approved and --turn-changes.
// They are not session capabilities: AppSettings never stores host approval
// and is copied into session overrides, so these live in their own singleton.
type WorkspaceFeatures struct {
	Revision uint64 `json:"revision"`
	// Git is the user's confirmed Git host approval; an empty executable is off.
	Git GitAccess `json:"git"`
	// TurnChanges records bounded per-Turn file savepoints like --turn-changes.
	TurnChanges bool `json:"turn_changes"`
}

// GitAccess is one Git executable the user explicitly approved after the
// confirmation. It is a path and display facts only.
type GitAccess struct {
	Executable string `json:"executable,omitempty"`
	// Version is the `git --version` line shown when the user approved it.
	Version    string `json:"version,omitempty"`
	ApprovedAt int64  `json:"approved_at,omitempty"`
}

// Enabled reports whether the user approved a Git executable.
func (g GitAccess) Enabled() bool { return g.Executable != "" }

// GitCandidate is one Git detection result: an absolute executable and the
// `git --version` line it printed. Problem explains why nothing is usable;
// NeedsCommandLineTools means only the macOS /usr/bin/git shim exists while no
// developer tools are installed, so detection ran nothing.
type GitCandidate struct {
	Command               string `json:"command,omitempty"`
	Version               string `json:"version,omitempty"`
	Problem               string `json:"problem,omitempty"`
	NeedsCommandLineTools bool   `json:"needs_command_line_tools,omitempty"`
}

// Usable reports whether the candidate ran `git --version` successfully.
func (c GitCandidate) Usable() bool {
	return c.Problem == "" && !c.NeedsCommandLineTools && localAbsolute(c.Command) && c.Version != ""
}

// WorkspaceFeaturesStore is an optional application configuration port beside
// LocalEnginesStore; it never widens the six-method ExecutionStore.
type WorkspaceFeaturesStore interface {
	WorkspaceFeatures(context.Context) (WorkspaceFeatures, error)
	SaveWorkspaceFeatures(context.Context, uint64, WorkspaceFeatures) (WorkspaceFeatures, error)
}

func (g GitAccess) Validate() error {
	if g.Executable == "" {
		if g.Version != "" || g.ApprovedAt != 0 {
			return errors.New("disabled Git access keeps no executable facts")
		}
		return nil
	}
	if !localAbsolute(g.Executable) || filepath.Clean(g.Executable) != g.Executable {
		return errors.New("Git access requires an absolute executable")
	}
	if g.ApprovedAt <= 0 {
		return errors.New("Git access requires the user's confirmation")
	}
	if !localText(g.Version, 512, false) {
		return errors.New("invalid Git display facts")
	}
	return nil
}

func (w WorkspaceFeatures) Validate() error {
	if w.Revision == 0 || w.Revision > math.MaxInt64 {
		return errors.New("Git and savepoint settings revision required")
	}
	return w.Git.Validate()
}

// GitAccessFromCandidate turns a usable detection into the approval record.
func GitAccessFromCandidate(candidate GitCandidate, approvedAt int64) (GitAccess, error) {
	if !candidate.Usable() {
		return GitAccess{}, errors.New("Git was not detected as runnable")
	}
	access := GitAccess{Executable: filepath.Clean(candidate.Command), Version: strings.TrimSpace(candidate.Version), ApprovedAt: approvedAt}
	if len([]rune(access.Version)) > 120 {
		access.Version = string([]rune(access.Version)[:120])
	}
	return access, access.Validate()
}
