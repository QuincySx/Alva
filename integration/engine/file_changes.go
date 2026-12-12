package engine

import "context"

// FileChangeInspector is an optional, read-only detail projection. A caller
// supplies the reference of one committed tool event, never a disk path. The
// inspector pairs the intent and outcome in the same native run. Only the
// inspector's bounded preview is returned, never a second copy in the stream.
type FileChangeInspector interface {
	FileChanges(context.Context, InspectionScope, Reference, string) ([]FileChange, error)
}

type FileChangeStatus string

const (
	ChangeApplied FileChangeStatus = "applied"
	ChangeFailed  FileChangeStatus = "failed"
	ChangeSkipped FileChangeStatus = "skipped"
)

// FileChangeReceipt summarizes an ordered write that stops at its first
// failure. If FailedPath is set the remaining files were skipped.
type FileChangeReceipt struct {
	Applied    int    `json:"applied"`
	FailedPath string `json:"failed_path,omitempty"`
	Failure    string `json:"failure,omitempty"`
}

func (r FileChangeReceipt) valid(files int) bool {
	if files <= 0 || r.Applied < 0 || r.Applied > files {
		return false
	}
	if r.FailedPath == "" {
		return r.Applied == files && r.Failure == ""
	}
	return r.Applied < files
}

// FileChange describes the request for one path. A blank status means a
// matching per-file receipt was unavailable. No execution can be inferred.
type FileChange struct {
	Path      string
	Status    FileChangeStatus
	Fragments []FileChangeFragment
}

// Whole means a complete proposed text with no known before image. Otherwise
// Old and New are a single replacement, with no implied absolute line numbers.
type FileChangeFragment struct {
	ToolDiff
	Whole bool
	All   bool
}
