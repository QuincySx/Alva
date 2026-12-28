package hub

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var ErrWorkspaceViewConflict = errors.New("workspace view changed in another window; reload before saving")

const WorkspacePluginKindPrefix = "plugin:"

func ValidWorkspacePluginKind(kind string) bool {
	slug, ok := strings.CutPrefix(kind, WorkspacePluginKindPrefix)
	return ok && engineIDPattern.MatchString(slug)
}

// WorkspaceFileSource pins a metadata search result. It grants no filesystem
// access; the product reader revalidates its workspace and source identity.
type WorkspaceFileSource struct {
	ID, BranchID, WorkspaceID, Path, Name, Kind, Revision string
	Bytes                                                 int64
}

// WorkspaceTab retains small locations only. Bodies, previews, processes and
// subscriptions never enter the product view store. A "tool-diff" tab locates
// an edit tool call: URI is its Message Stream block ID and Cursor the
// committed history sequence of that block; the diff is re-read from there.
// A git-file tab stores the workspace-relative path of a removed file in URI.
// A git-diff tab stores a repository-relative comparison in GitDiff.
// A command-output tab names a committed block at Cursor or, at Cursor 0,
// a live owned job. ChildPath is the zero-padded chain of parent-to-child
// link sequences for a tool, process or trace. A trace stores only its
// branch, optional child path and parent turn, and selected record at Cursor.
// For a child tool Cursor refers to its own native event. Offset and HighWater
// locate captured output.
type WorkspaceTab struct {
	Dock                           string `json:",omitempty"` // Empty is the original right pane.
	DockActive                     bool   `json:",omitempty"`
	ID, Kind, Title, BranchID, URI string
	File                           *WorkspaceFileSource `json:",omitempty"`
	GitDiff                        *GitDiffRequest      `json:",omitempty"`
	TraceTurn                      uint64               `json:",omitempty"`
	ChildPath                      [8]uint64            `json:",omitzero"`
	TeamID, WorkerID, TaskID       string
	TaskSequence                   uint64
	Offset                         int64
	ScrollX, ScrollY               float32
	Cursor, HighWater              uint64
	Query, After                   string
}

type WorkspaceView struct {
	SessionID          string
	Revision           uint64
	Tabs               []WorkspaceTab
	Active             string
	Collapsed, Focused bool
	// Width is the preferred split-pane width in logical display units;
	// zero uses the current view's default. Viewport clamping does not alter it.
	Width float32
}

type WorkspaceViewStore interface {
	WorkspaceView(context.Context, string) (WorkspaceView, error)
	SaveWorkspaceView(context.Context, WorkspaceView, uint64) (WorkspaceView, error)
}

func (v WorkspaceView) Validate() error {
	valid := func(s string, max int) bool {
		return len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
	}
	if v.SessionID == "" || !valid(v.SessionID, 256) || len(v.Tabs) > 12 {
		return errors.New("workspace view needs a session and at most 12 resource tabs")
	}
	if math.IsNaN(float64(v.Width)) || math.IsInf(float64(v.Width), 0) || v.Width != 0 && (v.Width < 320 || v.Width > 960) {
		return errors.New("workspace width must be zero or between 320 and 960 logical display units")
	}
	seen, active := map[string]bool{}, v.Active == ""
	selectedDock := map[string]bool{}
	for _, tab := range v.Tabs {
		switch tab.Dock {
		case "", "left", "top", "bottom":
		default:
			return errors.New("unknown resource tab group")
		}
		if tab.DockActive {
			if tab.Dock == "" || selectedDock[tab.Dock] {
				return errors.New("invalid resource group selection")
			}
			selectedDock[tab.Dock] = true
		}
		if tab.ID == "" || seen[tab.ID] || !valid(tab.ID, 256) || tab.BranchID == "" || !valid(tab.BranchID, 256) || !valid(tab.Title, 512) || !valid(tab.URI, 4096) || !valid(tab.Query, 256) || !valid(tab.After, 8<<10) || tab.Offset < 0 || tab.ScrollX < 0 || tab.ScrollY < 0 || tab.ScrollX > 1e7 || tab.ScrollY > 1e7 || math.IsNaN(float64(tab.ScrollX)) || math.IsNaN(float64(tab.ScrollY)) {
			return errors.New("invalid or duplicate workspace resource location")
		}
		seen[tab.ID] = true
		active = active || tab.ID == v.Active
		if tab.Kind != "git-diff" && tab.GitDiff != nil {
			return errors.New("Git comparison belongs to a Git diff tab")
		}
		if tab.TraceTurn != 0 && (tab.Kind != "trace" || tab.ChildPath[0] == 0) {
			return errors.New("a parent turn requires a child trace")
		}
		allowsChild := tab.Kind == "trace" || tab.Kind == "command-output" || tab.Kind == "tool-diff" && tab.Cursor != 0
		for i, link := range tab.ChildPath {
			if link != 0 && (!allowsChild || i > 0 && tab.ChildPath[i-1] == 0) {
				return errors.New("child links require a continuous path to an owned tool, process or trace")
			}
		}
		switch tab.Kind {
		case "files", "artifacts", "inspector", "tasks", "media", "git", "browser", "trace", "processes", "agents":
		case "file":
			if tab.File == nil || tab.File.ID == "" || !valid(tab.File.ID, 256) || tab.File.BranchID != tab.BranchID || !valid(tab.File.Path, 4096) || !valid(tab.File.Name, 512) || !valid(tab.File.WorkspaceID, 256) || !valid(tab.File.Revision, 256) || tab.File.Kind != "file" || tab.File.Bytes < 0 {
				return errors.New("file tab needs a pinned file source")
			}
		case "git-file":
			if tab.File != nil || tab.URI == "." || !fs.ValidPath(tab.URI) || strings.ContainsRune(tab.URI, '\\') || !ValidGitReviewPath(filepath.FromSlash(tab.URI)) {
				return errors.New("Git file tab needs a relative workspace path")
			}
		case "git-diff":
			diff := tab.GitDiff
			if tab.File != nil || tab.URI != "" || diff == nil || diff.Path == "." || !ValidGitReviewPath(diff.Path) ||
				diff.Side != GitDiffStaged && diff.Side != GitDiffUnstaged ||
				diff.OrigPath != "" && (diff.Side != GitDiffStaged || diff.OrigPath == "." || !ValidGitReviewPath(diff.OrigPath)) {
				return errors.New("Git diff tab needs a repository-relative path and a valid comparison side")
			}
		case "artifact", "record":
			if tab.URI == "" {
				return errors.New("evidence tab needs a reference URI")
			}
		case "tool-diff":
			if tab.URI == "" {
				return errors.New("tool diff tab needs its tool block ID")
			}
		case "command-output":
			if tab.URI == "" || uint64(tab.Offset) > tab.HighWater || tab.File != nil {
				return errors.New("command output requires a source and bounded cursor")
			}
		case "task":
			if tab.TeamID == "" || tab.WorkerID == "" || tab.TaskID == "" || tab.TaskSequence == 0 {
				return errors.New("task tab needs owned team/worker/task IDs")
			}
		default:
			if !ValidWorkspacePluginKind(tab.Kind) || tab.File != nil {
				return errors.New("unsupported workspace resource kind")
			}
		}
		for _, id := range []string{tab.TeamID, tab.WorkerID, tab.TaskID} {
			if !valid(id, 256) {
				return errors.New("invalid task resource identity")
			}
		}
	}
	if !active || len(v.Tabs) > 0 && v.Active == "" {
		return errors.New("active workspace tab is missing")
	}
	return nil
}

func CloneWorkspaceView(v WorkspaceView) WorkspaceView {
	v.Tabs = append([]WorkspaceTab(nil), v.Tabs...)
	for i := range v.Tabs {
		if v.Tabs[i].File != nil {
			file := *v.Tabs[i].File
			v.Tabs[i].File = &file
		}
		if v.Tabs[i].GitDiff != nil {
			diff := *v.Tabs[i].GitDiff
			v.Tabs[i].GitDiff = &diff
		}
	}
	return v
}
