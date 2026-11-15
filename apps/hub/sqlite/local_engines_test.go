// INPUT: Real private product SQLite and the shared hub local-engine policy
// OUTPUT: Fresh singleton, CAS save/conflict, validation, durable reopen and corrupt-row regressions
// POS: [L7 SQLite adapter test] Proves persistence and atomicity without duplicating local-engine rules
package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func localCodex() hub.LocalEngine {
	return hub.LocalEngine{Vendor: "codex", Command: "/opt/tools/codex", Version: "codex-cli 0.169.0", Path: "/opt/tools:/opt/node/bin:/usr/bin:/bin",
		ConfigDirectory: "/Users/someone/.codex", Transport: "app-server", CodexSandbox: "workspaceWrite", CodexApprovalPolicy: "onRequest", EnabledAt: 1}
}

func TestLocalEnginesFreshCASDurableAndValidated(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	store, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := store.LocalEngines(ctx)
	if err != nil || fresh.Revision != 1 || fresh.Engines == nil || len(fresh.Engines) != 0 {
		t.Fatalf("fresh local engines: %+v %v", fresh, err)
	}
	saved, err := store.SaveLocalEngines(ctx, 1, []hub.LocalEngine{localCodex()})
	if err != nil || saved.Revision != 2 || !reflect.DeepEqual(saved.Engines, []hub.LocalEngine{localCodex()}) {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if _, err = store.SaveLocalEngines(ctx, 1, nil); !errors.Is(err, hub.ErrLocalEnginesConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	invalid := localCodex()
	invalid.Path = "relative/bin:/usr/bin"
	if _, err = store.SaveLocalEngines(ctx, 2, []hub.LocalEngine{invalid}); err == nil {
		t.Fatal("relative PATH stored")
	}
	if _, err = store.SaveLocalEngines(ctx, 2, []hub.LocalEngine{localCodex(), localCodex()}); err == nil {
		t.Fatal("duplicate vendor stored")
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reopened, err := store.LocalEngines(ctx)
	if err != nil || !reflect.DeepEqual(reopened, saved) {
		t.Fatalf("reopen lost or changed the committed set: %+v %v", reopened, err)
	}
	cleared, err := store.SaveLocalEngines(ctx, 2, nil)
	if err != nil || cleared.Revision != 3 || len(cleared.Engines) != 0 {
		t.Fatalf("clear: %+v %v", cleared, err)
	}
	if _, err = store.db.ExecContext(ctx, `UPDATE hub_local_engines SET revision=9 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.LocalEngines(ctx); err == nil {
		t.Fatal("revision mismatch read as valid")
	}
}
