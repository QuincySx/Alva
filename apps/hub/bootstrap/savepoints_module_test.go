package bootstrap

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/llm/provider"
)

func TestSavepointsModuleLifecycleWithoutGit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := filepath.Join(t.TempDir(), "savepoints-data")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(root, "note.txt")
	if err := os.WriteFile(notePath, []byte("v0-original"), 0o640); err != nil {
		t.Fatal(err)
	}

	var writeSeq atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := writeSeq.Add(1)
		switch n {
		case 1:
			waitReply(w, "write", `{"files":[{"path":"note.txt","content":"v1-unmounted"}]}`, "")
		case 2:
			waitReply(w, "", "", "done 1")
		case 3:
			waitReply(w, "write", `{"files":[{"path":"note.txt","content":"v2-recorded"}]}`, "")
		case 4:
			waitReply(w, "", "", "done 2")
		case 5:
			waitReply(w, "write", `{"files":[{"path":"note.txt","content":"v3-paused"}]}`, "")
		case 6:
			waitReply(w, "", "", "done 3")
		case 7:
			waitReply(w, "write", `{"files":[{"path":"note.txt","content":"v4-disabled-again"}]}`, "")
		default:
			waitReply(w, "", "", "done 4")
		}
	}))
	defer upstream.Close()

	baseCfg := Config{
		OpenStores:    LocalStores,
		DataDirectory: dataDir,
		ProviderKind:  provider.OpenAIChatKind,
		Provider:      provider.Config{Endpoint: upstream.URL, Model: "local-fixture"},
	}

	runTurn := func(app *Application, sessionID, prompt string) string {
		t.Helper()
		start, err := app.Service.Turns.Start(ctx, sessionID, prompt)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case err = <-start.Done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(12 * time.Second):
			t.Fatal("turn did not settle")
		}
		return start.TurnID
	}

	// 1. Unmounted: no turn-changes directory, no Git, ordinary file writes still work.
	unmounted, err := OpenWithOptions(ctx, baseCfg, WithFeatures(MinimalCoreFeatures()))
	if err != nil {
		t.Fatal(err)
	}
	if unmounted.Service.Changes != nil || unmounted.Service.Worktrees != nil {
		closeApp(t, unmounted)
		t.Fatal("savepoints or git unexpectedly mounted")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "turn-changes")); !errors.Is(err, os.ErrNotExist) {
		closeApp(t, unmounted)
		t.Fatalf("unmounted savepoints created turn-changes directory: %v", err)
	}
	sess, err := unmounted.Service.Create(ctx, "savepoints-lifecycle", root)
	if err != nil {
		closeApp(t, unmounted)
		t.Fatal(err)
	}
	if err := unmounted.Service.SetPermissionPolicy(ctx, sess.ID, hub.PermissionAuto, false); err != nil {
		closeApp(t, unmounted)
		t.Fatal(err)
	}
	runTurn(unmounted, sess.ID, "write without savepoints")
	if data, _ := os.ReadFile(notePath); string(data) != "v1-unmounted" {
		closeApp(t, unmounted)
		t.Fatalf("file = %q, want v1-unmounted", string(data))
	}
	closeApp(t, unmounted)

	// 2. Mounted & recording (without Git, without background retention): records savepoint.
	wsCfg := baseCfg
	wsCfg.WorkspaceFeatures = true
	app, err := OpenWithOptions(ctx, wsCfg, WithFeatures(FeatureSet{Savepoints: FeatureEnabled}))
	if err != nil {
		t.Fatal(err)
	}
	if app.Service.Changes == nil || app.Service.Worktrees != nil {
		closeApp(t, app)
		t.Fatalf("expected savepoints mounted without git: changes=%v git=%v", app.Service.Changes != nil, app.Service.Worktrees != nil)
	}
	if hasWork, err := app.HasScheduledWork(ctx); err != nil || hasWork {
		closeApp(t, app)
		t.Fatalf("savepoints must not register background work: (%v, %v)", hasWork, err)
	}
	if err := app.Service.WorkspaceFeatures.SetTurnChanges(ctx, app.Service.WorkspaceFeatures.Snapshot().Revision, true); err != nil {
		closeApp(t, app)
		t.Fatal(err)
	}
	recordedTurn := runTurn(app, sess.ID, "write with savepoints on")
	rec, err := app.Service.Changes.Review(ctx, sess.ID, recordedTurn)
	if err != nil || rec.State != "ready" {
		closeApp(t, app)
		t.Fatalf("recorded savepoint = %+v err=%v", rec, err)
	}

	// 3. Pause recording: next Turn writes file without recording; old record remains readable.
	if err := app.Service.WorkspaceFeatures.SetTurnChanges(ctx, app.Service.WorkspaceFeatures.Snapshot().Revision, false); err != nil {
		closeApp(t, app)
		t.Fatal(err)
	}
	pausedTurn := runTurn(app, sess.ID, "write while savepoints paused")
	if v, err := app.Service.Changes.Review(ctx, sess.ID, pausedTurn); err != nil || v.Revision != 0 {
		closeApp(t, app)
		t.Fatalf("paused turn unexpectedly recorded savepoint: %+v err=%v", v, err)
	}
	if data, _ := os.ReadFile(notePath); string(data) != "v3-paused" {
		closeApp(t, app)
		t.Fatalf("file = %q, want v3-paused", string(data))
	}
	closeApp(t, app)

	// 4. Reopen while still paused: old savepoint is readable; external change causes undo refusal;
	//    once workspace matches recorded state, undo succeeds cleanly.
	reopened, err := OpenWithOptions(ctx, wsCfg, WithFeatures(FeatureSet{Savepoints: FeatureEnabled}))
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Service.Changes.Recording() {
		t.Fatal("savepoints unexpectedly resumed recording after reopen")
	}
	restored, err := reopened.Service.Changes.Review(ctx, sess.ID, recordedTurn)
	if err != nil || restored.State != "ready" {
		t.Fatalf("old savepoint unreadable after reopen: %+v err=%v", restored, err)
	}
	// Workspace currently has v3-paused (differs from v2-recorded) -> undo must be refused.
	if err := reopened.Service.Turns.UndoChanges(ctx, sess.ID, recordedTurn, restored.Revision); err == nil {
		t.Fatal("expected external/later modification to refuse undo")
	}
	// Restore file to v2-recorded and verify undo restores v1-unmounted.
	if err := os.WriteFile(notePath, []byte("v2-recorded"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Service.Turns.UndoChanges(ctx, sess.ID, recordedTurn, restored.Revision); err != nil {
		t.Fatalf("undo after matching state failed: %v", err)
	}
	if data, _ := os.ReadFile(notePath); string(data) != "v1-unmounted" {
		t.Fatalf("after undo file = %q, want v1-unmounted", string(data))
	}
	closeApp(t, reopened)

	// 5. Reopen with Savepoints explicitly disabled: ordinary writes still work
	//    and previously saved turn-changes history on disk is not deleted.
	disabled, err := OpenWithOptions(ctx, baseCfg, WithFeatures(FeatureSet{Savepoints: FeatureDisabled}))
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, disabled)
	if disabled.Service.Changes != nil {
		t.Fatal("savepoints unexpectedly mounted when disabled")
	}
	runTurn(disabled, sess.ID, "write after disabling savepoints")
	if data, _ := os.ReadFile(notePath); string(data) != "v4-disabled-again" {
		t.Fatalf("file = %q, want v4-disabled-again", string(data))
	}
	if _, err := os.Stat(filepath.Join(dataDir, "turn-changes")); err != nil {
		t.Fatalf("disabling savepoints removed existing history directory: %v", err)
	}
}
