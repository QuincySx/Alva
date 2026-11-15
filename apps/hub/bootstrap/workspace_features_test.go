// INPUT: Temporary product storage with saved Git/savepoint choices, a fake Git that only answers --version and stubbed detection
// OUTPUT: Saved Git approval building the same Git owner as the flags at Open, flags winning, a vanished executable staying on its row, detection→approval→restart, and saved/live savepoint recording
// POS: [L7 Hub product test] Saved "Git 与改动保存点" choices behave like --git-executable/--git-host-approved and --turn-changes and never run Git at startup
package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/apps/hub/product"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
)

// fakeGitExecutable answers only `git --version`; any other run leaves a marker.
func fakeGitExecutable(t *testing.T, dir, marker string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "git")
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ] && [ $# -eq 1 ]; then echo 'git version 2.47.0'; exit 0; fi\ntouch '" + marker + "'\nexit 1\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func saveFeatures(t *testing.T, directory string, value hub.WorkspaceFeatures) {
	t.Helper()
	store, err := productstore.Open(t.Context(), filepath.Join(directory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	current, err := store.WorkspaceFeatures(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SaveWorkspaceFeatures(t.Context(), current.Revision, value); err != nil {
		t.Fatal(err)
	}
}

func noGitRun(t *testing.T, marker string) {
	t.Helper()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("assembly ran Git beyond --version", err)
	}
}

func TestSavedGitApprovalBuildsTheFlagGitOwnerAndFlagsWin(t *testing.T) {
	root := t.TempDir()
	directory, marker := filepath.Join(root, "data"), filepath.Join(root, "ran")
	saved := fakeGitExecutable(t, filepath.Join(root, "brew"), marker)
	flagged := fakeGitExecutable(t, filepath.Join(root, "flag"), marker)
	saveFeatures(t, directory, hub.WorkspaceFeatures{Git: hub.GitAccess{Executable: saved, Version: "git version 2.47.0", ApprovedAt: 1}})
	config := Config{Demo: true, OpenStores: testStores, DataDirectory: directory, WorkspaceFeatures: true}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	view := a.Service.WorkspaceFeatures.Snapshot()
	if a.Service.Worktrees == nil || a.Service.DeveloperWorkspaces == nil || view.GitState != product.GitAccessEnabled || view.ActiveGit != saved {
		t.Fatalf("saved Git approval did not build the --git-executable owner: %+v", view)
	}
	closeApp(t, a)
	// Without the program opt-in the same data builds nothing.
	config.WorkspaceFeatures = false
	if a, err = Open(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	if a.Service.Worktrees != nil || a.Service.WorkspaceFeatures != nil || a.Service.Changes != nil {
		t.Fatal("saved Git/savepoint choices applied without the program opting in")
	}
	closeApp(t, a)
	// Explicit flags win over the saved approval and the row is read-only.
	config.WorkspaceFeatures, config.GitExecutable, config.GitHostAccessApproved = true, flagged, true
	if a, err = Open(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	view = a.Service.WorkspaceFeatures.Snapshot()
	if a.Service.Worktrees == nil || view.GitState != product.GitAccessStartup || view.ActiveGit != flagged {
		t.Fatalf("flags did not win: %+v", view)
	}
	if err = a.Service.WorkspaceFeatures.DisableGit(t.Context(), view.Revision); err == nil {
		t.Fatal("settings changed flag-configured Git")
	}
	closeApp(t, a)
	// A flag without its approval still fails loudly, exactly as before.
	config.GitHostAccessApproved = false
	if a, err = Open(t.Context(), config); err == nil {
		closeApp(t, a)
		t.Fatal("unapproved --git-executable accepted")
	}
	// A saved executable that disappeared stays on its row; the app still opens.
	config.GitExecutable = ""
	if err = os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	if a, err = Open(t.Context(), config); err != nil {
		t.Fatal("a vanished saved Git blocked startup", err)
	}
	view = a.Service.WorkspaceFeatures.Snapshot()
	if a.Service.Worktrees != nil || view.GitState != product.GitAccessFailed || view.GitProblem != "Git 可执行文件已不存在："+saved {
		t.Fatalf("vanished executable: %+v", view)
	}
	closeApp(t, a)
	noGitRun(t, marker)
}

func TestGitDetectionApprovalTakesEffectOnTheNextStart(t *testing.T) {
	root := t.TempDir()
	directory, marker := filepath.Join(root, "data"), filepath.Join(root, "ran")
	git := fakeGitExecutable(t, filepath.Join(root, "brew"), marker)
	detection := &localcli.Environment{Home: filepath.Join(root, "home"), LoginPath: func(context.Context) (string, error) { return "", errors.New("none") },
		KnownDirectories: func(string) []string { return []string{filepath.Dir(git)} }}
	config := Config{Demo: true, OpenStores: testStores, DataDirectory: directory, WorkspaceFeatures: true, DetectGit: detection}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	features := a.Service.WorkspaceFeatures
	if a.Service.Worktrees != nil || features.Snapshot().GitState != product.GitAccessUndetected {
		t.Fatal("Git configured or detected without the user")
	}
	if err = features.DetectGit(t.Context()); err != nil {
		t.Fatal(err)
	}
	view := features.Snapshot()
	if view.GitState != product.GitAccessAvailable || view.Candidate.Command != git || view.Candidate.Version != "git version 2.47.0" {
		t.Fatalf("detection: %+v", view)
	}
	if err = features.EnableGit(t.Context(), view.Revision); err != nil {
		t.Fatal(err)
	}
	if view = features.Snapshot(); view.GitState != product.GitAccessRestart || a.Service.Worktrees != nil {
		t.Fatalf("Git approval claimed to be live: %+v", view)
	}
	closeApp(t, a)
	if a, err = Open(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	if view = a.Service.WorkspaceFeatures.Snapshot(); view.GitState != product.GitAccessEnabled || a.Service.Worktrees == nil || a.Service.DeveloperWorkspaces == nil {
		t.Fatalf("approval did not apply on the next start: %+v", view)
	}
	noGitRun(t, marker)
}

func finishedDemoTurn(t *testing.T, a *Application, session string) string {
	t.Helper()
	start, err := a.Service.Turns.Start(t.Context(), session, "hello")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-start.Done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("demo Turn stuck")
	}
	return start.TurnID
}

func TestSavedSavepointsRecordLikeTheFlagAndSwitchLive(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "data")
	config := Config{Demo: true, OpenStores: LocalStores, DataDirectory: directory, WorkspaceFeatures: true}
	a, err := Open(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	features := a.Service.WorkspaceFeatures
	if a.Service.Changes == nil || a.Service.Changes.Recording() || features.Snapshot().TurnChanges != product.TurnChangesOff {
		t.Fatal("savepoints must exist for the live switch but start off")
	}
	c, err := a.Service.Create(t.Context(), "private workspace", "")
	if err != nil {
		t.Fatal(err)
	}
	off := finishedDemoTurn(t, a, c.ID)
	if v, err := a.Service.Changes.Review(t.Context(), c.ID, off); err != nil || v.Revision != 0 {
		t.Fatal("recorded while off", v, err)
	}
	if err = features.SetTurnChanges(t.Context(), features.Snapshot().Revision, true); err != nil {
		t.Fatal(err)
	}
	on := finishedDemoTurn(t, a, c.ID)
	if v, err := a.Service.Changes.Review(t.Context(), c.ID, on); err != nil || v.State != "ready" {
		t.Fatal("switching on did not record the next Turn", v, err)
	}
	closeApp(t, a)
	// The saved choice records at the next start like --turn-changes.
	if a, err = Open(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	if !a.Service.Changes.Recording() || a.Service.WorkspaceFeatures.Snapshot().TurnChanges != product.TurnChangesOn {
		t.Fatal("saved savepoints did not apply at start")
	}
	if err = a.Service.WorkspaceFeatures.SetTurnChanges(t.Context(), a.Service.WorkspaceFeatures.Snapshot().Revision, false); err != nil {
		t.Fatal(err)
	}
	if a.Service.Changes.Recording() {
		t.Fatal("switching off did not apply live")
	}
	closeApp(t, a)
	// --turn-changes keeps recording whatever the setting says.
	config.TurnChanges = true
	if a, err = Open(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	view := a.Service.WorkspaceFeatures.Snapshot()
	if !a.Service.Changes.Recording() || view.TurnChanges != product.TurnChangesStartup || view.Saved.TurnChanges {
		t.Fatalf("flag did not win: %+v", view)
	}
	if err = a.Service.WorkspaceFeatures.SetTurnChanges(t.Context(), view.Revision, false); err == nil || !a.Service.Changes.Recording() {
		t.Fatal("settings turned off flag-configured savepoints")
	}
}
