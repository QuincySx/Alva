package product

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestNavigationPrivateWorkspaceCaseAlias(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := t.Context()
	// A previous launch used a different spelling of the same data directory.
	other := filepath.Join(filepath.Dir(s.DataDirectory), strings.ToUpper(filepath.Base(s.DataDirectory)))
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(s.DataDirectory)
	if err != nil {
		t.Fatal(err)
	}
	alternate, err := os.Stat(other)
	if err != nil {
		t.Fatal(err)
	}
	managed, err := s.Create(ctx, "private task", "")
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(other, "workspaces", filepath.Base(managed.Workspace))
	project := filepath.Join(s.DataDirectory, "workspaces-extra", filepath.Base(managed.Workspace))
	for _, path := range []string{alias, project} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	old, err := s.Store.CreateSession(ctx, "earlier spelling", alias, s.DefaultTarget)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "user project", project); err != nil {
		t.Fatal(err)
	}
	page, err := s.BrowseWorkspaces(ctx, "", hub.WorkspaceCursor{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(original, alternate) {
		if len(page.Items) != 1 || page.Items[0].Path != alias || !page.HasMore {
			t.Fatal("case-distinct project must remain visible", page)
		}
		page, err = s.BrowseWorkspaces(ctx, "", page.Next, 1)
	}
	if err != nil || len(page.Items) != 1 || page.Items[0].Path != project || page.HasMore {
		t.Fatal("only the application workspace tree is excluded, before pagination", page, err)
	}
	for _, read := range []func(context.Context, string, hub.SessionCursor, int) (hub.SessionPage, error){
		s.Conversations.NavigationPage, s.Conversations.Page,
	} {
		found, err := read(ctx, "earlier spelling", hub.SessionCursor{}, 1)
		if err != nil || len(found.Sessions) != 1 || found.Sessions[0].ID != old.ID || found.Sessions[0].Workspace != alias || len(requests) != 0 {
			t.Fatal("the private task must remain available in recent and search", found, err)
		}
	}
}

func TestNavigationUsesSavedProjectsAndLeavesExecutionCold(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := t.Context()
	project := t.TempDir()
	for _, path := range []string{project, filepath.Join(s.DataDirectory, "workspaces", ".hidden"), filepath.Join(s.DataDirectory, "workspaces-extra")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		session, err := s.Create(ctx, "saved workspace", path)
		if err != nil {
			t.Fatal(err)
		}
		if path == project {
			project = session.Workspace
		}
	}
	page, err := s.BrowseWorkspaces(ctx, "", hub.WorkspaceCursor{}, 8)
	if err != nil || len(page.Items) != 2 {
		t.Fatal(page, err)
	}
	rows, err := s.BrowseWorkspaceSessions(ctx, project, "", hub.SessionCursor{}, 8)
	if err != nil || len(rows.Sessions) != 1 || rows.Sessions[0].Workspace != project {
		t.Fatal(rows, err)
	}
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("project browsing invoked an engine")
	}
	items, err := s.BrowseAutomations(ctx)
	if err != nil || len(items) != 0 || s.Runtime.HasActive() {
		t.Fatal("empty automation overview executed or failed", items, err)
	}
}

type workspacePageReplyStore struct {
	ServiceStore
	page hub.SessionPage
}

func (s workspacePageReplyStore) PageWorkspaces(context.Context, hub.WorkspaceNavigationQuery, hub.WorkspaceCursor, int) (hub.WorkspacePage, error) {
	return hub.WorkspacePage{}, nil
}
func (s workspacePageReplyStore) PageWorkspaceSessions(context.Context, string, string, hub.SessionCursor, int) (hub.SessionPage, error) {
	return s.page, nil
}

func TestNavigationRejectsChangedOptionalProviderSessionPage(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	store := s.Store
	workspace := t.TempDir()
	row := hub.Session{ID: "b", Workspace: workspace, UpdatedAt: 20}
	for name, page := range map[string]hub.SessionPage{
		"duplicate":  {Sessions: []hub.Session{row, row}, Next: hub.SessionCursor{Updated: 20, ID: "b"}},
		"wrong-next": {Sessions: []hub.Session{row}, Next: hub.SessionCursor{Updated: 20, ID: "other"}},
		"reordered":  {Sessions: []hub.Session{{ID: "a", Workspace: workspace, UpdatedAt: 10}, row}, Next: hub.SessionCursor{Updated: 20, ID: "b"}},
		"foreign":    {Sessions: []hub.Session{{ID: "a", Workspace: t.TempDir(), UpdatedAt: 20}}, Next: hub.SessionCursor{Updated: 20, ID: "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			s.Store = workspacePageReplyStore{ServiceStore: store, page: page}
			if _, err := s.BrowseWorkspaceSessions(t.Context(), workspace, "", hub.SessionCursor{}, 4); err == nil {
				t.Fatal("invalid provider page reached project navigation")
			}
		})
	}
}

type navigationAbsentStore struct{ ServiceStore }

func TestNavigationCapabilityAbsenceNeverFallsBackToRecentSessions(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	s.Store = navigationAbsentStore{s.Store}
	if _, err := s.BrowseWorkspaces(t.Context(), "", hub.WorkspaceCursor{}, 8); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatal(err)
	}
	if _, err := s.BrowseWorkspaceSessions(t.Context(), t.TempDir(), "", hub.SessionCursor{}, 8); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatal(err)
	}
	if _, err := s.BrowseAutomations(t.Context()); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatal(err)
	}
}
