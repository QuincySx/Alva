// INPUT: Admitted Turn identity, bounded workspace snapshot receipts and explicit reviewed undo intent
// OUTPUT: Optional Turn change recording/storage contracts, separate from execution and native facts
// POS: [L7 Hub product] Workspace evidence only; does not claim tool attribution or reversibility of external effects
package hub

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
)

// TurnChanges records workspace bytes between execution intervals. It does not
// undo model history, Git HEAD/index, network actions or writes outside this root.
type TurnChanges struct {
	Revision  uint64           `json:"revision"`
	SessionID string           `json:"session_id"`
	TurnID    string           `json:"turn_id"`
	Workspace string           `json:"workspace"`
	State     string           `json:"state"`
	Before    string           `json:"before,omitempty"`
	After     string           `json:"after,omitempty"`
	Scope     string           `json:"scope,omitempty"`
	Problem   string           `json:"problem,omitempty"`
	Files     []TurnFileChange `json:"files,omitempty"`
}

type TurnFileChange struct {
	Path       string `json:"path"`
	BeforeSHA  string `json:"before_sha,omitempty"`
	AfterSHA   string `json:"after_sha,omitempty"`
	BeforeMode uint32 `json:"before_mode,omitempty"`
	AfterMode  uint32 `json:"after_mode,omitempty"`
	BeforeSize int64  `json:"before_size,omitempty"`
	AfterSize  int64  `json:"after_size,omitempty"`
}

func (v TurnChanges) Validate() error {
	if v.SessionID == "" || v.TurnID == "" || !filepath.IsAbs(v.Workspace) || filepath.Clean(v.Workspace) != v.Workspace || len(v.Problem) > 2048 || len(v.Files) > 128 {
		return errors.New("invalid bounded Turn change identity")
	}
	switch v.State {
	case "recording", "ready", "waiting", "unknown", "undoing", "undone":
	default:
		return errors.New("invalid Turn change state")
	}
	if v.Before == "" || (v.Scope != "directory" && v.Scope != "git-unignored") {
		return errors.New("Turn change original snapshot and coverage required")
	}
	if v.State != "recording" && v.State != "unknown" && v.After == "" {
		return errors.New("settled Turn change result snapshot required")
	}
	for _, id := range []string{v.Before, v.After} {
		if id != "" && (!strings.HasPrefix(id, "snapshot-") || len(id) != 73 || strings.Trim(strings.TrimPrefix(id, "snapshot-"), "0123456789abcdef") != "") {
			return errors.New("invalid private snapshot identity")
		}
	}
	seen := map[string]bool{}
	for _, f := range v.Files {
		if !filepath.IsLocal(f.Path) || filepath.Clean(f.Path) != f.Path || len(f.Path) > 4096 || strings.ContainsAny(f.Path, "\x00\r\n\t\\") || seen[f.Path] || f.BeforeSize < 0 || f.AfterSize < 0 || f.BeforeSize > 20<<20 || f.AfterSize > 20<<20 || f.BeforeMode > 0777 || f.AfterMode > 0777 {
			return errors.New("invalid changed file evidence")
		}
		for _, part := range strings.Split(filepath.ToSlash(f.Path), "/") {
			if strings.EqualFold(part, ".git") {
				return errors.New("Git metadata cannot be a changed target")
			}
		}
		for _, hash := range []string{f.BeforeSHA, f.AfterSHA} {
			if hash != "" && (len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "") {
				return errors.New("invalid changed file hash")
			}
		}
		if f.BeforeSHA == "" && f.AfterSHA == "" {
			return errors.New("changed file requires an original or result")
		}
		seen[f.Path] = true
	}
	return nil
}

// TurnChangesStore is an independent optional product capability. Revision zero
// means no evidence; writes compare the existing revision atomically.
type TurnChangesStore interface {
	Detail(context.Context, string) (Detail, error)
	ReadTurnChanges(context.Context, string, string) (TurnChanges, error)
	SaveTurnChanges(context.Context, TurnChanges) (TurnChanges, error)
}

// TurnChangeRecorder is installed by outer assembly. Begin runs under the real
// workspace lease before Execute. Finish runs before that lease is released.
type TurnChangeRecorder interface {
	BeginTurnChanges(context.Context, Claim) (TurnChangeRecording, error)
}
type TurnChangeRecording interface {
	FinishTurnChanges(context.Context, bool, bool) error // physical resources settled, waiting
}

type RuntimeOption func(*Runtime)

func WithTurnChangeRecorder(recorder TurnChangeRecorder) RuntimeOption {
	return func(r *Runtime) { r.changes = recorder }
}
