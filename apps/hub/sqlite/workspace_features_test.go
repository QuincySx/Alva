// INPUT: Real private product SQLite and the shared hub Git access/savepoint policy
// OUTPUT: Fresh singleton, CAS save/conflict, validation, durable reopen and corrupt-row regressions
// POS: [L7 SQLite adapter test] Proves persistence and atomicity without duplicating the policy
package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestWorkspaceFeaturesFreshCASDurableAndValidated(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	store, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := store.WorkspaceFeatures(ctx)
	if err != nil || fresh != (hub.WorkspaceFeatures{Revision: 1}) {
		t.Fatalf("fresh settings must be off with revision 1: %+v %v", fresh, err)
	}
	approved := hub.WorkspaceFeatures{Revision: 99, Git: hub.GitAccess{Executable: "/opt/homebrew/bin/git", Version: "git version 2.47.0", ApprovedAt: 5}, TurnChanges: true}
	saved, err := store.SaveWorkspaceFeatures(ctx, 1, approved)
	approved.Revision = 2
	if err != nil || saved != approved {
		t.Fatalf("save must commit the next revision, not the supplied one: %+v %v", saved, err)
	}
	if _, err = store.SaveWorkspaceFeatures(ctx, 1, hub.WorkspaceFeatures{}); !errors.Is(err, hub.ErrWorkspaceFeaturesConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	for _, invalid := range []hub.GitAccess{{Executable: "git", ApprovedAt: 1}, {Executable: "/usr/bin/git"}, {Version: "git version 2"}} {
		if _, err = store.SaveWorkspaceFeatures(ctx, 2, hub.WorkspaceFeatures{Git: invalid}); err == nil {
			t.Fatalf("stored invalid Git access %+v", invalid)
		}
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reopened, err := store.WorkspaceFeatures(ctx)
	if err != nil || reopened != saved {
		t.Fatalf("reopen lost or changed the committed choice: %+v %v", reopened, err)
	}
	cleared, err := store.SaveWorkspaceFeatures(ctx, 2, hub.WorkspaceFeatures{})
	if err != nil || cleared != (hub.WorkspaceFeatures{Revision: 3}) {
		t.Fatalf("clear: %+v %v", cleared, err)
	}
	if _, err = store.db.ExecContext(ctx, `UPDATE hub_workspace_features SET revision=9 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.WorkspaceFeatures(ctx); err == nil {
		t.Fatal("revision mismatch read as valid")
	}
}
