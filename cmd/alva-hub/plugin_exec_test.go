package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	productsqlite "github.com/QuincySx/Alva/apps/hub/sqlite"
)

func TestPluginExecEnforcesApprovalAndForwardsStdio(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "hub-data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()

	// Create a verifiable bundle with an executable shell script echoing args, stdin, and ambient secret check.
	bundleDir := t.TempDir()
	platform := runtime.GOOS + "-" + runtime.GOARCH
	binRel := "bin/" + platform + "/alva-echo"
	binBytes := []byte("#!/bin/sh\nread line\necho \"args=$* stdin=$line secret=$ALVA_TEST_SECRET_API_KEY\"\n")
	skillBytes := []byte("# Echo skill\n")
	if err := os.MkdirAll(filepath.Join(bundleDir, filepath.Dir(filepath.FromSlash(binRel))), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, filepath.FromSlash(binRel)), binBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "SKILL.md"), skillBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	binSum := sha256.Sum256(binBytes)
	skillSum := sha256.Sum256(skillBytes)
	manifest := hub.PluginManifest{
		SchemaVersion:  1,
		ID:             "echoplug",
		Name:           "Echo",
		Version:        "1.0.0",
		MinAlvaVersion: "0.1.0",
		Capabilities:   []string{"workspace:read", "mcp:stdio"},
		Targets: map[string]hub.PluginBinaryTarget{
			platform: {Path: binRel, SHA256: hex.EncodeToString(binSum[:])},
		},
		Files: map[string]string{
			"SKILL.md": hex.EncodeToString(skillSum[:]),
			binRel:     hex.EncodeToString(binSum[:]),
		},
		Skill: &hub.PluginSkillSpec{Path: "SKILL.md"},
		MCP: &hub.PluginMCPSpec{
			Name:            "echoplug",
			Transport:       "stdio",
			UsePluginBinary: true,
			Args:            []string{"mcp", "--root", "${WORKSPACE_ROOT}"},
		},
		Effects: hub.PluginEffects{NativeProcess: true},
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "alva-plugin.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// Open a LIVE Hub application against dataDir (holding product.sqlite.lock)
	// to prove plugin-exec never touches or contends on product.sqlite.
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{
		OpenStores:    bootstrap.LocalStores,
		DataDirectory: dataDir,
		Demo:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = app.Close(cctx)
	}()

	// Install enabled but unapproved first via the live Hub's Plugins service.
	receipt, err := app.Service.Plugins.InspectInstall(t.Context(), bundleDir)
	if err != nil {
		t.Fatal(err)
	}
	installed, err := app.Service.Plugins.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken: receipt.StagingToken,
		Enable:       true,
		Approve:      false,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify dedicated registry.sqlite exists and plugin-exec works concurrently with live Hub.
	if _, err := os.Stat(filepath.Join(dataDir, "plugins", "registry.sqlite")); err != nil {
		t.Fatalf("expected dedicated plugins/registry.sqlite: %v", err)
	}

	// Unapproved execution must fail with ErrPluginApprovalRequired (even while live Hub holds product.sqlite.lock).
	var out, diag bytes.Buffer
	err = run(t.Context(), []string{"plugin-exec", "--data-dir", dataDir, "--plugin", "echoplug", "--workspace", workspace, "--", "mcp"}, io.NopCloser(strings.NewReader("hello\n")), &out, &diag)
	if !errors.Is(err, hub.ErrPluginApprovalRequired) {
		t.Fatalf("expected ErrPluginApprovalRequired, got %v", err)
	}

	// Approve for this workspace via dedicated registry handle directly.
	reg, err := productsqlite.OpenPluginRegistry(t.Context(), filepath.Join(dataDir, "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := product.NewPluginsService(reg, dataDir)
	if err != nil {
		_ = reg.Close()
		t.Fatal(err)
	}
	if err := svc.Approve(t.Context(), "echoplug", installed.BundleSHA256, workspace); err != nil {
		t.Fatal(err)
	}
	_ = svc.Close(context.Background())
	_ = reg.Close()

	// Approved execution via symlinked workspace resolves canonical EvalSymlinks path for --root and cmd.Dir,
	// while the live Hub application is STILL open and holding product.sqlite.lock.
	wsLink := filepath.Join(t.TempDir(), "ws-symlink")
	if err := os.Symlink(workspace, wsLink); err != nil {
		t.Fatal(err)
	}
	canonWS, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALVA_TEST_SECRET_API_KEY", "sk-secret-must-not-leak")
	out.Reset()
	diag.Reset()
	err = run(t.Context(), []string{"plugin-exec", "--data-dir", dataDir, "--plugin", "echoplug", "--workspace", wsLink, "--", "mcp"}, io.NopCloser(strings.NewReader("hello-mcp\n")), &out, &diag)
	if err != nil {
		t.Fatalf("plugin-exec approved failed while live Hub open: %v (stderr=%s)", err, diag.String())
	}
	if !strings.Contains(out.String(), "args=mcp --root "+canonWS) || !strings.Contains(out.String(), "stdin=hello-mcp") {
		t.Fatalf("unexpected plugin-exec stdout: %q (want canonical %q)", out.String(), canonWS)
	}
	if strings.Contains(out.String(), "sk-secret-must-not-leak") || !strings.Contains(out.String(), "secret=\n") {
		t.Fatalf("ambient secret leaked into plugin-exec child env: %q", out.String())
	}
}
