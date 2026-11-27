// INPUT: Saved Hub workspace and active branch, bounded shared project file browsing, and the workspace view owner.
// OUTPUT: Session-bound directory listings and file indexes, plus the existing value types and matching entry point.
// POS: [L7 Hub product] Binds project file metadata to the active branch and joins reads through the view owner.
package product

import (
	"context"
	"errors"
	"os"

	"github.com/QuincySx/Alva/apps/projectfiles"
)

const (
	WorkspaceDirectoryReadLimit = projectfiles.DirectoryReadLimit
	WorkspaceFileIndexNodes     = projectfiles.IndexNodes
)

type WorkspaceDirectoryEntry = projectfiles.DirectoryEntry
type WorkspaceDirectoryListing = projectfiles.DirectoryListing
type WorkspaceFileIndexEntry = projectfiles.IndexEntry
type WorkspaceFileIndex = projectfiles.Index

// workspaceFilesDirectory identifies the saved workspace while branch remains
// active. A stale files tab cannot browse the task's new worktree.
func (s *HubService) workspaceFilesDirectory(ctx context.Context, id, branch string) (string, error) {
	detail, err := s.Store.Detail(ctx, id)
	if err != nil {
		return "", err
	}
	active, err := ActiveBranch(detail)
	if err != nil {
		return "", err
	}
	if branch == "" || active.ID != branch {
		return "", ErrWorkspaceReferenceChanged
	}
	// Report a moved or deleted workspace before checking canonical identity.
	if _, err = os.Stat(detail.Session.Workspace); err != nil {
		return "", err
	}
	return detail.Session.Workspace, nil
}

// ListWorkspaceDirectory lists one level of the saved workspace at dir ("."
// for the root), while branch is the task's active branch.
func (s *HubService) ListWorkspaceDirectory(ctx context.Context, id, branch, dir string) (WorkspaceDirectoryListing, error) {
	if s.WorkspaceViews == nil {
		return WorkspaceDirectoryListing{}, errors.New("workspace view service is unavailable")
	}
	if dir != "." && !workspaceReferencePath(dir) {
		return WorkspaceDirectoryListing{}, errors.New("canonical project-relative folder path required")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return WorkspaceDirectoryListing{}, err
	}
	defer end()
	directory, err := s.workspaceFilesDirectory(ctx, id, branch)
	if err != nil {
		return WorkspaceDirectoryListing{}, err
	}
	browser, err := projectfiles.Open(directory)
	if err != nil {
		return WorkspaceDirectoryListing{}, err
	}
	defer browser.Close()
	return browser.List(ctx, dir)
}

// WorkspaceFileIndex reads the bounded names and types in the task's saved
// workspace, while branch is still active.
func (s *HubService) WorkspaceFileIndex(ctx context.Context, id, branch string) (WorkspaceFileIndex, error) {
	if s.WorkspaceViews == nil {
		return WorkspaceFileIndex{}, errors.New("workspace view service is unavailable")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return WorkspaceFileIndex{}, err
	}
	defer end()
	directory, err := s.workspaceFilesDirectory(ctx, id, branch)
	if err != nil {
		return WorkspaceFileIndex{}, err
	}
	browser, err := projectfiles.Open(directory)
	if err != nil {
		return WorkspaceFileIndex{}, err
	}
	defer browser.Close()
	return browser.Index(ctx)
}

// WorkspaceFileMatch retains the Hub entry's field name for existing clients.
type WorkspaceFileMatch struct {
	WorkspaceFileIndexEntry
	Parent             string
	NameHit, ParentHit [2]int
	NameMatch          bool
}

// MatchWorkspaceFiles applies the shared project filename and path matching.
func MatchWorkspaceFiles(index WorkspaceFileIndex, query string) []WorkspaceFileMatch {
	found := projectfiles.Match(index, query)
	if len(found) == 0 {
		return nil
	}
	matches := make([]WorkspaceFileMatch, len(found))
	for i, match := range found {
		matches[i] = WorkspaceFileMatch{
			WorkspaceFileIndexEntry: match.IndexEntry,
			Parent:                  match.Parent,
			NameHit:                 match.NameHit,
			ParentHit:               match.ParentHit,
			NameMatch:               match.NameMatch,
		}
	}
	return matches
}
