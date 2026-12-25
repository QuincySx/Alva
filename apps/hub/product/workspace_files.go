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
	return s.ListWorkspaceDirectoryProgress(ctx, id, branch, dir, 0, nil)
}

func (s *HubService) ListWorkspaceDirectoryProgress(ctx context.Context, id, branch, dir string, first int, emit func(WorkspaceDirectoryListing)) (WorkspaceDirectoryListing, error) {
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
	select {
	case s.WorkspaceViews.directorySlots <- struct{}{}:
		defer func() { <-s.WorkspaceViews.directorySlots }()
	case <-ctx.Done():
		return WorkspaceDirectoryListing{}, ctx.Err()
	}
	directory, err := s.workspaceFilesDirectory(ctx, id, branch)
	if err != nil {
		return WorkspaceDirectoryListing{}, err
	}
	browser, err := projectfiles.Open(directory)
	if err != nil {
		return WorkspaceDirectoryListing{}, err
	}
	defer browser.Close()
	return browser.ListProgress(ctx, dir, first, emit)
}

// WorkspaceFileIndex reads the bounded names and types in the task's saved
// workspace, while branch is still active.
func (s *HubService) WorkspaceFileIndex(ctx context.Context, id, branch string) (WorkspaceFileIndex, error) {
	return s.workspaceIndex(ctx, id, branch, false)
}

func (s *HubService) WorkspaceSearchIndex(ctx context.Context, id, branch string) (WorkspaceFileIndex, error) {
	return s.workspaceIndex(ctx, id, branch, true)
}

func (s *HubService) workspaceIndex(ctx context.Context, id, branch string, search bool) (WorkspaceFileIndex, error) {
	if s.WorkspaceViews == nil {
		return WorkspaceFileIndex{}, errors.New("workspace view service is unavailable")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return WorkspaceFileIndex{}, err
	}
	defer end()
	select {
	case s.WorkspaceViews.indexSlot <- struct{}{}:
		defer func() { <-s.WorkspaceViews.indexSlot }()
	case <-ctx.Done():
		return WorkspaceFileIndex{}, ctx.Err()
	}
	directory, err := s.workspaceFilesDirectory(ctx, id, branch)
	if err != nil {
		return WorkspaceFileIndex{}, err
	}
	browser, err := projectfiles.Open(directory)
	if err != nil {
		return WorkspaceFileIndex{}, err
	}
	defer browser.Close()
	if !search {
		return browser.Index(ctx)
	}
	index, err := browser.SearchIndex(ctx)
	if err != nil {
		return WorkspaceFileIndex{}, err
	}
	if current, err := s.workspaceFilesDirectory(ctx, id, branch); err != nil || current != directory {
		return WorkspaceFileIndex{}, ErrWorkspaceReferenceChanged
	}
	return index, nil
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

// WatchWorkspaceDirectories never publishes OS-supplied filenames. Every hint
// goes through a fresh branch check and guarded listing before becoming UI data.
func (s *HubService) WatchWorkspaceDirectories(ctx context.Context, id, branch string, dirs []string, notify func([]string)) error {
	return s.watchWorkspace(ctx, id, branch, func(b *projectfiles.Browser, ctx context.Context) error { return b.Watch(ctx, dirs, notify) })
}

func (s *HubService) WatchWorkspaceFile(ctx context.Context, id, branch, relative string, notify func()) error {
	if !workspaceReferencePath(relative) {
		return ErrWorkspaceReferenceChanged
	}
	return s.watchWorkspace(ctx, id, branch, func(b *projectfiles.Browser, ctx context.Context) error { return b.WatchFile(ctx, relative, notify) })
}

func (s *HubService) watchWorkspace(ctx context.Context, id, branch string, watch func(*projectfiles.Browser, context.Context) error) error {
	if s.WorkspaceViews == nil {
		return errors.New("workspace view service is unavailable")
	}
	ctx, end, err := s.WorkspaceViews.owner.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	directory, err := s.workspaceFilesDirectory(ctx, id, branch)
	if err != nil {
		return err
	}
	b, err := projectfiles.Open(directory)
	if err != nil {
		return err
	}
	defer b.Close()
	return watch(b, ctx)
}

// WorkspaceDirectoryUpdates reconciles one bounded batch. Reserve two of the
// three listing slots for interactive navigation, even with many open panels.
func (s *HubService) WorkspaceDirectoryUpdates(ctx context.Context, id, branch string, dirs map[string]string) (map[string]WorkspaceDirectoryListing, error) {
	if s.WorkspaceViews == nil {
		return nil, errors.New("workspace view service is unavailable")
	}
	views := s.WorkspaceViews
	ctx, end, err := views.owner.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	select {
	case views.refreshSlot <- struct{}{}:
		defer func() { <-views.refreshSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case views.directorySlots <- struct{}{}:
		defer func() { <-views.directorySlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	directory, err := s.workspaceFilesDirectory(ctx, id, branch)
	if err != nil {
		return nil, err
	}
	b, err := projectfiles.Open(directory)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	result := map[string]WorkspaceDirectoryListing{}
	for dir, rev := range dirs {
		current, err := b.DirectoryRevision(ctx, dir)
		if err != nil {
			return nil, err
		}
		if rev == current {
			continue
		}
		list, err := b.List(ctx, dir)
		if err != nil {
			return nil, err
		}
		result[dir] = list
	}
	if len(result) > 0 {
		if now, err := s.workspaceFilesDirectory(ctx, id, branch); err != nil || now != directory {
			return nil, ErrWorkspaceReferenceChanged
		}
	}
	return result, nil
}
