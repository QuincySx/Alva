// INPUT: A data directory with a saved Git approval and savepoint choice, fake Git executables that record any run and the real desktop startup path
// OUTPUT: Regression that the desktop opts into saved Git/savepoint choices exactly like --git-executable/--git-host-approved/--turn-changes and that the flags win
// POS: [L7 Hub product test] The desktop entry passes WorkspaceFeatures to the one bootstrap recipe; startup never runs Git
//go:build desktop && !smoke

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
)

func TestDesktopAppliesSavedGitAndSavepointsAndFlagsWin(t *testing.T) {
	root := t.TempDir()
	data, marker := filepath.Join(root, "data"), filepath.Join(root, "ran")
	executable := func(dir string) string {
		path := filepath.Join(root, dir, "git")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	saved, flagged := executable("brew"), executable("flag")
	store, err := productstore.Open(t.Context(), filepath.Join(data, "product"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SaveWorkspaceFeatures(t.Context(), 1, hub.WorkspaceFeatures{Git: hub.GitAccess{Executable: saved, Version: "git version 2.47.0", ApprovedAt: 1}, TurnChanges: true}); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args            []string
		gitState, turns string
		active          string
	}{
		{[]string{"--data-dir", data}, product.GitAccessEnabled, product.TurnChangesOn, saved},
		{[]string{"--data-dir", data, "--git-executable", flagged, "--git-host-approved", "--turn-changes"}, product.GitAccessStartup, product.TurnChangesStartup, flagged},
	} {
		startup, err := prepareDesktop(t.Context(), test.args, nil, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		service := startup.application.Service
		if service.WorkspaceFeatures == nil {
			t.Fatalf("%v: desktop did not install Git/savepoint settings", test.args)
		}
		view := service.WorkspaceFeatures.Snapshot()
		if view.GitState != test.gitState || view.TurnChanges != test.turns || view.ActiveGit != test.active {
			t.Fatalf("%v: %+v", test.args, view)
		}
		if service.Worktrees == nil || service.DeveloperWorkspaces == nil || service.Changes == nil || !service.Changes.Recording() || startup.application.Runtime.HasActive() {
			t.Fatalf("%v: saved choices did not build the Git owner and the recording savepoint service", test.args)
		}
		if err = startup.close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("startup ran Git", err)
	}
}
