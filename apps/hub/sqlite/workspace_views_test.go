// INPUT: Temporary real SQLite, owned session branches and resource view CAS.
// OUTPUT: Reopen/position isolation, competing window and failed-commit regressions.
// POS: [L7 SQLite tests] Proves view persistence without execution or native fact changes.
package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestWorkspaceViewsReopenAndSessionIsolation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "product")
	s, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	a, err := s.CreateSession(t.Context(), "A", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateSession(t.Context(), "B", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.WorkspaceView(t.Context(), a.ID)
	if err != nil || view.Revision != 0 || len(view.Tabs) != 0 {
		t.Fatal(view, err)
	}
	view.Tabs = []hub.WorkspaceTab{{ID: "files-tab", Kind: "files", Title: "Saved position", BranchID: a.ActiveBranchID, Query: "notes", After: "scoped-metadata-cursor", ScrollY: 24}, {ID: "artifact-tab", Kind: "artifact", Title: "Original", BranchID: a.ActiveBranchID, URI: "alva-artifact://owned-source", Offset: 4096, ScrollY: 120}}
	view.Tabs = append(view.Tabs, hub.WorkspaceTab{ID: "deleted", Kind: "git-file", BranchID: a.ActiveBranchID, Title: "old.go", URI: "pkg/old.go"})
	view.Tabs = append(view.Tabs, hub.WorkspaceTab{ID: "rename", Kind: "git-diff", BranchID: a.ActiveBranchID, Title: "new.go",
		GitDiff: &hub.GitDiffRequest{Path: "pkg/new.go", OrigPath: "pkg/old.go", Side: hub.GitDiffStaged}})
	for _, kind := range []string{"browser", "processes", "agents"} {
		view.Tabs = append(view.Tabs, hub.WorkspaceTab{ID: kind + "-tab", Kind: kind, BranchID: a.ActiveBranchID})
	}
	view.Active, view.Focused, view.Collapsed = "artifact-tab", true, true
	view.Width = 640
	saved, err := s.SaveWorkspaceView(t.Context(), view, 0)
	if err != nil || saved.Revision != 1 {
		t.Fatal(saved, err)
	}
	if _, err = s.SaveWorkspaceView(t.Context(), view, 0); !errors.Is(err, hub.ErrWorkspaceViewConflict) {
		t.Fatal("stale window overwrote saved view", err)
	}
	other, err := s.WorkspaceView(t.Context(), b.ID)
	if err != nil || other.Revision != 0 || len(other.Tabs) != 0 {
		t.Fatal("scope leaked", other, err)
	}
	foreign := hub.CloneWorkspaceView(saved)
	foreign.Tabs[3].GitDiff.Path = "pkg/next.go"
	if saved.Tabs[3].GitDiff.Path != "pkg/new.go" {
		t.Fatal("view clone shared its mutable Git location")
	}
	foreign.SessionID = b.ID
	if _, err = s.SaveWorkspaceView(t.Context(), foreign, 0); err == nil {
		t.Fatal("foreign branch location accepted")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.WorkspaceView(t.Context(), a.ID)
	if err != nil || !reflect.DeepEqual(got, saved) {
		t.Fatal("reopen lost exact locations", got, saved, err)
	}
	if _, err = s.WorkspaceView(t.Context(), "missing-session"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("missing session semantics", err)
	}
}

func TestDeletedFileTabRejectsNonProjectPaths(t *testing.T) {
	tab := hub.WorkspaceTab{ID: "removed", Kind: "git-file", BranchID: "branch"}
	view := hub.WorkspaceView{SessionID: "s", Active: tab.ID, Tabs: []hub.WorkspaceTab{tab}}
	for _, path := range []string{"", ".", "../outside", "/outside", "a//b", "a/.git/config", "a\\b"} {
		view.Tabs[0].URI = path
		if view.Validate() == nil {
			t.Errorf("accepted %q", path)
		}
	}
	view.Tabs[0].URI = "docs/Old Notes.md"
	if err := view.Validate(); err != nil {
		t.Fatal(err)
	}
	view.Tabs[0].File = &hub.WorkspaceFileSource{}
	if view.Validate() == nil {
		t.Fatal("deleted path unexpectedly accepted an on-disk reference")
	}
}

func TestGitDiffTabRequiresAValidRepositoryComparison(t *testing.T) {
	tab := hub.WorkspaceTab{ID: "change", Kind: "git-diff", BranchID: "branch"}
	view := hub.WorkspaceView{SessionID: "s", Active: tab.ID, Tabs: []hub.WorkspaceTab{tab}}
	for _, request := range []*hub.GitDiffRequest{
		nil,
		{Path: ".", Side: hub.GitDiffStaged},
		{Path: "a/.git/config", Side: hub.GitDiffUnstaged},
		{Path: "docs/file", OrigPath: "../outside", Side: hub.GitDiffStaged},
		{Path: "docs/file", OrigPath: "other", Side: hub.GitDiffUnstaged},
		{Path: "docs/file", Side: "both"},
	} {
		view.Tabs[0].GitDiff = request
		if view.Validate() == nil {
			t.Errorf("accepted malformed comparison %+v", request)
		}
	}
	view.Tabs[0].GitDiff = &hub.GitDiffRequest{Path: "docs/Current File.md", OrigPath: "docs/Old File.md", Side: hub.GitDiffStaged}
	if err := view.Validate(); err != nil {
		t.Fatal(err)
	}
	view.Tabs[0].Kind = "git"
	if view.Validate() == nil {
		t.Fatal("review overview accepted an extra diff location")
	}
}

func TestWorkspaceViewsCanceledFailedCommitAndCorruptionRemainExplicit(t *testing.T) {
	s := newStore(t)
	a, err := s.CreateSession(t.Context(), "A", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	view := hub.WorkspaceView{SessionID: a.ID, Active: "one", Tabs: []hub.WorkspaceTab{{ID: "one", Kind: "files", Title: "Files", BranchID: a.ActiveBranchID}}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.SaveWorkspaceView(ctx, view, 0); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled save committed", err)
	}
	if _, err = s.db.ExecContext(t.Context(), `CREATE TRIGGER reject_workspace_view BEFORE INSERT ON hub_workspace_views BEGIN SELECT RAISE(ABORT,'view fixture failure'); END`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SaveWorkspaceView(t.Context(), view, 0); err == nil || got.Revision != 0 {
		t.Fatal("failed save returned success", got, err)
	}
	got, err := s.WorkspaceView(t.Context(), a.ID)
	if err != nil || got.Revision != 0 {
		t.Fatal("failed save left partial fact", got, err)
	}
	if _, err = s.db.ExecContext(t.Context(), `DROP TRIGGER reject_workspace_view`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveWorkspaceView(t.Context(), view, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(t.Context(), `UPDATE hub_workspace_views SET revision=revision+1 WHERE session=?`, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.WorkspaceView(t.Context(), a.ID); err == nil {
		t.Fatal("corrupt revision silently reset")
	}
}
