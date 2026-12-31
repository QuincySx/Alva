package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
)

func sha256HexForTest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func repoRootForMiniappTests(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func copyMiniappDraft(t *testing.T, srcDir string) string {
	t.Helper()
	dstDir := t.TempDir()
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if rel == "alva-plugin.json" {
			var m hub.PluginManifest
			if err := json.Unmarshal(data, &m); err != nil {
				return err
			}
			m.Files = nil
			data, err = json.MarshalIndent(m, "", "  ")
			if err != nil {
				return err
			}
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copyMiniappDraft(%s): %v", srcDir, err)
	}
	return dstDir
}

func TestMiniappCLIPackageAndDryRunExamples(t *testing.T) {
	root := repoRootForMiniappTests(t)
	cases := []struct {
		dir   string
		id    string
		entry string
	}{
		{dir: filepath.Join(root, "examples", "miniapps", "software-factory"), id: "software-factory", entry: "ui/index.html"},
		{dir: filepath.Join(root, "examples", "miniapps", "motion-studio"), id: "motion-studio", entry: "ui/index.html"},
	}

	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			draftDir := copyMiniappDraft(t, tc.dir)
			sealedDir := filepath.Join(t.TempDir(), "sealed")

			// 1. alva-hub miniapp package
			var out, diag bytes.Buffer
			err := run(t.Context(), []string{"miniapp", "package", "--src", draftDir, "--out", sealedDir}, io.NopCloser(strings.NewReader("")), &out, &diag)
			if err != nil {
				t.Fatalf("miniapp package failed: %v (diag=%s)", err, diag.String())
			}
			var pkg miniappPackageSummary
			if err := json.Unmarshal(out.Bytes(), &pkg); err != nil {
				t.Fatalf("decode package summary %q: %v", out.String(), err)
			}
			if pkg.ID != tc.id || pkg.Version == "" || pkg.Entry != tc.entry || pkg.FilesCount < 1 || pkg.OutDir != filepath.Clean(sealedDir) {
				t.Fatalf("unexpected package summary: %+v", pkg)
			}

			// 2. alva-hub miniapp dry-run WITHOUT --data-dir (isolated temp dir, no staging_token)
			out.Reset()
			diag.Reset()
			err = run(t.Context(), []string{"miniapp", "dry-run", "--bundle", sealedDir, "--timeout", "15s"}, io.NopCloser(strings.NewReader("")), &out, &diag)
			if err != nil {
				t.Fatalf("miniapp dry-run (ephemeral) failed: %v (out=%s diag=%s)", err, out.String(), diag.String())
			}
			var rawNoDataDir map[string]any
			if err := json.Unmarshal(out.Bytes(), &rawNoDataDir); err != nil {
				t.Fatalf("decode dry-run JSON %q: %v", out.String(), err)
			}
			if _, hasToken := rawNoDataDir["staging_token"]; hasToken {
				t.Fatalf("staging_token must be omitted when --data-dir is not provided, got %s", out.String())
			}
			var dryNoData miniappDryRunOutput
			if err := json.Unmarshal(out.Bytes(), &dryNoData); err != nil {
				t.Fatalf("decode dry-run output: %v", err)
			}
			if !dryNoData.Passed || dryNoData.ManifestID != tc.id || dryNoData.Version != pkg.Version || !hub.ValidSHA256(dryNoData.BundleSHA256) || len(dryNoData.Checks) == 0 {
				t.Fatalf("unexpected dry-run report (ephemeral): %+v", dryNoData)
			}

			// 3. alva-hub miniapp dry-run WITH explicit --data-dir (emits staging_token, NEVER commits)
			dataDir := filepath.Join(t.TempDir(), "hub-data")
			if err := os.MkdirAll(dataDir, 0o700); err != nil {
				t.Fatal(err)
			}
			out.Reset()
			diag.Reset()
			err = run(t.Context(), []string{"miniapp", "dry-run", "--bundle", sealedDir, "--data-dir", dataDir}, io.NopCloser(strings.NewReader("")), &out, &diag)
			if err != nil {
				t.Fatalf("miniapp dry-run (--data-dir) failed: %v (out=%s diag=%s)", err, out.String(), diag.String())
			}
			var dryWithData miniappDryRunOutput
			if err := json.Unmarshal(out.Bytes(), &dryWithData); err != nil {
				t.Fatalf("decode dry-run output (--data-dir): %v", err)
			}
			if !dryWithData.Passed || dryWithData.StagingToken == "" {
				t.Fatalf("expected passed=true and non-empty staging_token with explicit --data-dir, got %+v", dryWithData)
			}

			// Verify dry-run NEVER auto-committed to dataDir.
			out.Reset()
			diag.Reset()
			err = run(t.Context(), []string{"miniapp", "list", "--data-dir", dataDir}, io.NopCloser(strings.NewReader("")), &out, &diag)
			if err != nil {
				t.Fatalf("miniapp list after dry-run failed: %v", err)
			}
			var listed []hub.InstalledPlugin
			if err := json.Unmarshal(out.Bytes(), &listed); err != nil {
				t.Fatalf("decode miniapp list: %v", err)
			}
			if len(listed) != 0 {
				t.Fatalf("dry-run must never auto-commit; expected empty list, got %+v", listed)
			}
		})
	}
}

func TestMiniappCLIDryRunFailuresReturnExitError(t *testing.T) {
	t.Run("offline_audit_failure", func(t *testing.T) {
		draftDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(draftDir, "ui"), 0o755); err != nil {
			t.Fatal(err)
		}
		badHTML := `<!doctype html><html><head><script src="https://evil.example.com/cdn.js"></script></head><body>hi</body></html>`
		if err := os.WriteFile(filepath.Join(draftDir, "ui", "index.html"), []byte(badHTML), 0o644); err != nil {
			t.Fatal(err)
		}
		manifest := hub.PluginManifest{
			SchemaVersion:  hub.PluginManifestSchemaVersion,
			ID:             "bad-net-app",
			Name:           "Bad Net App",
			Version:        "0.1.0",
			MinAlvaVersion: "0.1.0",
			Capabilities:   []string{"stage:miniapp"},
			Miniapp: &hub.PluginMiniappSpec{
				Entry: "ui/index.html",
				Title: "Bad Net App",
			},
		}
		raw, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(draftDir, "alva-plugin.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		sealedDir := filepath.Join(t.TempDir(), "sealed")
		var out, diag bytes.Buffer
		if err := run(t.Context(), []string{"miniapp", "package", "--src", draftDir, "--out", sealedDir}, io.NopCloser(strings.NewReader("")), &out, &diag); err != nil {
			t.Fatalf("package failed: %v", err)
		}

		dataDir := t.TempDir()
		out.Reset()
		diag.Reset()
		err = run(t.Context(), []string{"miniapp", "dry-run", "--bundle", sealedDir, "--data-dir", dataDir}, io.NopCloser(strings.NewReader("")), &out, &diag)
		if err == nil {
			t.Fatalf("expected non-nil exit error for failing dry-run, got nil (out=%s)", out.String())
		}
		var rep miniappDryRunOutput
		if decErr := json.Unmarshal(out.Bytes(), &rep); decErr != nil {
			t.Fatalf("expected structured JSON report even on failure, got %q (%v)", out.String(), decErr)
		}
		if rep.Passed {
			t.Fatalf("expected passed=false, got %+v", rep)
		}
		if rep.StagingToken != "" {
			t.Fatalf("staging_token must be empty when passed=false, got %q", rep.StagingToken)
		}
		foundAuditFail := false
		for _, c := range rep.Checks {
			if c.Name == "offline_html_audit" && !c.Passed {
				foundAuditFail = true
			}
		}
		if !foundAuditFail {
			t.Fatalf("expected offline_html_audit failure in checks, got %+v", rep.Checks)
		}
	})

	t.Run("failing_smoke_command", func(t *testing.T) {
		root := repoRootForMiniappTests(t)
		bundleDir := filepath.Join(root, "examples", "miniapps", "software-factory")

		var out, diag bytes.Buffer
		err := run(t.Context(), []string{"miniapp", "dry-run", "--bundle", bundleDir, "--smoke", "exit 7"}, io.NopCloser(strings.NewReader("")), &out, &diag)
		if err == nil {
			t.Fatalf("expected non-nil exit error for failing --smoke command, got nil (out=%s)", out.String())
		}
		var rep miniappDryRunOutput
		if decErr := json.Unmarshal(out.Bytes(), &rep); decErr != nil {
			t.Fatalf("decode dry-run JSON: %v (out=%q)", decErr, out.String())
		}
		if rep.Passed || rep.StagingToken != "" {
			t.Fatalf("expected failed dry-run report without staging token, got %+v", rep)
		}
		foundSmokeFail := false
		for _, c := range rep.Checks {
			if c.Name == "smoke_command" && !c.Passed {
				foundSmokeFail = true
			}
		}
		if !foundSmokeFail {
			t.Fatalf("expected smoke_command failure in checks, got %+v", rep.Checks)
		}
	})
}

func TestMiniappCLIListFiltersMiniappsAndStaysReadOnlyOnEmptyDir(t *testing.T) {
	emptyDir := t.TempDir()
	var out, diag bytes.Buffer
	err := run(t.Context(), []string{"miniapp", "list", "--data-dir", emptyDir}, io.NopCloser(strings.NewReader("")), &out, &diag)
	if err != nil {
		t.Fatalf("miniapp list on empty dir: %v", err)
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("expected [] on empty dir, got %q", out.String())
	}
	if _, statErr := os.Stat(filepath.Join(emptyDir, "plugins", "registry.sqlite")); !os.IsNotExist(statErr) {
		t.Fatalf("miniapp list should not create registry.sqlite on empty dir, stat err=%v", statErr)
	}

	// Install one miniapp and one skill-only non-miniapp plugin into dataDir.
	dataDir := t.TempDir()
	reg, err := bootstrap.LocalPluginRegistry(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := product.NewPluginsService(reg, dataDir)
	if err != nil {
		_ = reg.Close()
		t.Fatal(err)
	}

	root := repoRootForMiniappTests(t)
	sfBundle := filepath.Join(root, "examples", "miniapps", "software-factory")
	receipt, err := svc.InspectInstall(t.Context(), sfBundle)
	if err != nil {
		t.Fatalf("InspectInstall software-factory: %v", err)
	}
	if _, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken: receipt.StagingToken,
		Enable:       true,
	}); err != nil {
		t.Fatalf("CommitInstall software-factory: %v", err)
	}

	// Install a non-miniapp skill plugin to verify list filters strictly on Manifest.Miniapp != nil.
	skillDir := t.TempDir()
	skillContent := []byte("# Skill Only\n")
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), skillContent, 0o644); err != nil {
		t.Fatal(err)
	}
	skillManifest := hub.PluginManifest{
		SchemaVersion:  hub.PluginManifestSchemaVersion,
		ID:             "skill-only",
		Name:           "Skill Only",
		Version:        "1.0.0",
		MinAlvaVersion: "0.1.0",
		Capabilities:   []string{"skill"},
		Files: map[string]string{
			"SKILL.md": sha256HexForTest(skillContent),
		},
		Skill: &hub.PluginSkillSpec{Path: "SKILL.md"},
	}
	rawSkill, err := json.MarshalIndent(skillManifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "alva-plugin.json"), rawSkill, 0o644); err != nil {
		t.Fatal(err)
	}
	skillReceipt, err := svc.InspectInstall(t.Context(), skillDir)
	if err != nil {
		t.Fatalf("InspectInstall skill-only: %v", err)
	}
	if _, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken: skillReceipt.StagingToken,
		Enable:       true,
	}); err != nil {
		t.Fatalf("CommitInstall skill-only: %v", err)
	}
	_ = svc.Close(context.Background())
	_ = reg.Close()

	out.Reset()
	diag.Reset()
	err = run(t.Context(), []string{"miniapp", "list", "--data-dir", dataDir}, io.NopCloser(strings.NewReader("")), &out, &diag)
	if err != nil {
		t.Fatalf("miniapp list failed: %v", err)
	}
	var listed []hub.InstalledPlugin
	if err := json.Unmarshal(out.Bytes(), &listed); err != nil {
		t.Fatalf("decode miniapp list: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != "software-factory" || listed[0].Manifest.Miniapp == nil {
		t.Fatalf("expected only software-factory miniapp, got %+v", listed)
	}
}
