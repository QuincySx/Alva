// INPUT: Smoke build, isolated QA paths and an existing profile fixture
// OUTPUT: Regressions for refusing real data and host integrations and opening fresh demo stores
// POS: [L7 Hub product test] Exercises smoke startup without starting a native window
//go:build desktop && smoke

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

func TestSmokeRejectsAppDataBeforeCreatingStorage(t *testing.T) {
	previousResolver := userDataDirectory
	userDataDirectory = func() (string, error) {
		t.Fatal("smoke startup resolved the installed app's data directory")
		return "", nil
	}
	t.Cleanup(func() { userDataDirectory = previousResolver })
	previousRoot := smokeRoot
	smokeRoot = t.TempDir()
	t.Cleanup(func() { smokeRoot = previousRoot })

	startup, err := prepareDesktopFromExecutable(t.Context(), "", []string{"--demo", "--use-app-data"}, nil, io.Discard)
	if startup != nil || err == nil || !strings.Contains(err.Error(), "flag provided but not defined: -use-app-data") {
		t.Fatal("smoke accepted the app-data flag", err)
	}
	entries, err := os.ReadDir(smokeRoot)
	if err != nil || len(entries) != 0 {
		t.Fatal("rejected smoke launch created storage", entries, err)
	}
}

func TestSmokeRefusesPopulatedDataDirectoryWithoutOpeningStores(t *testing.T) {
	directory, err := privatefs.EnsureDir(filepath.Join(t.TempDir(), "existing-profile"))
	if err != nil {
		t.Fatal(err)
	}
	product, err := privatefs.EnsureDir(filepath.Join(directory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(product, "product.sqlite")
	const original = "existing product data fixture"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	startup, err := prepareDesktopFromExecutable(t.Context(), "", []string{"--data-dir", directory}, nil, io.Discard)
	if startup != nil || err == nil || !strings.Contains(err.Error(), "--data-dir must be empty") {
		t.Fatalf("smoke startup accepted populated data directory: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != original {
		t.Fatalf("existing data changed: %q, %v", data, err)
	}
	for dir, want := range map[string]string{directory: "product", product: "product.sqlite"} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != want {
			t.Fatalf("smoke startup changed directory %q: %v, %v", dir, entries, err)
		}
	}
}

func TestSmokeRefusesLiveAndHostFlagsBeforeCreatingData(t *testing.T) {
	for _, tc := range []struct {
		flag, errorText string
	}{
		{"--live", "no live provider"},
		{"--codex-command=/test/codex", "flag provided but not defined: -codex-command"},
		{"--external-host-approved", "flag provided but not defined: -external-host-approved"},
		{"--git-executable=/test/git", "flag provided but not defined: -git-executable"},
		{"--git-host-approved", "flag provided but not defined: -git-host-approved"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "unused")
			startup, err := prepareDesktopFromExecutable(t.Context(), "", []string{"--data-dir", directory, tc.flag}, nil, io.Discard)
			if startup != nil || err == nil || !strings.Contains(err.Error(), tc.errorText) {
				t.Fatalf("smoke startup accepted %s: %v", tc.flag, err)
			}
			if _, err := os.Stat(directory); !os.IsNotExist(err) {
				t.Fatalf("rejected smoke launch must leave no data directory: %v", err)
			}
		})
	}
}

func TestSmokeStartsFreshDemoStores(t *testing.T) {
	for _, tc := range []struct {
		name   string
		exists bool
	}{
		{"explicit new directory", false},
		{"explicit empty directory", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "profile")
			if tc.exists {
				if _, err := privatefs.EnsureDir(directory); err != nil {
					t.Fatal(err)
				}
			}
			startup, err := prepareDesktopFromExecutable(t.Context(), "", []string{"--data-dir", directory}, nil, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := startup.close(t.Context()); err != nil {
					t.Error(err)
				}
			}()
			service := startup.application.Service
			targets := service.AvailableTargets()
			if !service.Demo || len(targets) != 1 || !hub.IsDemoTarget(targets[0]) {
				t.Fatalf("expected a single local demo target: %v", targets)
			}
			if service.LocalEngines != nil || service.WorkspaceFeatures != nil {
				t.Fatal("smoke startup installed host integrations")
			}
			if _, err := os.Stat(filepath.Join(directory, "product", "product.sqlite")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
