package product_test

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/sqlite"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func makePluginBundleDir(t *testing.T, id, version, binScript, skillBody string, extraCaps []string) string {
	t.Helper()
	dir := t.TempDir()
	platform := runtime.GOOS + "-" + runtime.GOARCH
	binRel := "bin/" + platform + "/alva-" + id
	binBytes := []byte(binScript)
	skillBytes := []byte(skillBody)

	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(filepath.FromSlash(binRel))), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(binRel)), binBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), skillBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	caps := append([]string{"workspace:read", "workspace:write_owned", "mcp:stdio", "panel:right", "skill"}, extraCaps...)
	manifest := hub.PluginManifest{
		SchemaVersion:       1,
		ID:                  id,
		Name:                "协作工件",
		Version:             version,
		MinAlvaVersion:      "0.1.0",
		Description:         "Test bundle " + version,
		Capabilities:        caps,
		OwnedWorkspacePaths: []string{".alva-deck"},
		Targets: map[string]hub.PluginBinaryTarget{
			platform: {Path: binRel, SHA256: sha256Hex(binBytes)},
		},
		Files: map[string]string{
			"SKILL.md": sha256Hex(skillBytes),
			binRel:     sha256Hex(binBytes),
		},
		Skill: &hub.PluginSkillSpec{Path: "SKILL.md"},
		MCP: &hub.PluginMCPSpec{
			Name:            id,
			Transport:       "stdio",
			UsePluginBinary: true,
			Args:            []string{"mcp", "--root", "${WORKSPACE_ROOT}"},
		},
		RightPanel: &hub.PluginRightPanelSpec{
			ID:         "right." + id,
			Kind:       "plugin:" + id,
			Title:      "协作工件",
			Icon:       "sparkles",
			Renderer:   "declarative.v1",
			DriverArgs: []string{"panel-view", "--root", "${WORKSPACE_ROOT}", "--json"},
		},
		Effects: hub.PluginEffects{
			WorkspacePaths: []string{".alva-deck"},
			NativeProcess:  true,
		},
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alva-plugin.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func archiveDirToTarGz(t *testing.T, srcDir string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "bundle.tar.gz")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	err = filepath.Walk(srcDir, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || p == srcDir || info.IsDir() {
			return walkErr
		}
		rel, _ := filepath.Rel(srcDir, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		hdr := &tar.Header{
			Name:     filepath.ToSlash(rel),
			Mode:     int64(info.Mode().Perm()),
			Size:     int64(len(b)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err = tw.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

func archiveDirToZip(t *testing.T, srcDir string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "bundle.zip")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	err = filepath.Walk(srcDir, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || p == srcDir || info.IsDir() {
			return walkErr
		}
		rel, _ := filepath.Rel(srcDir, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		hdr := &zip.FileHeader{Name: filepath.ToSlash(rel), Method: zip.Deflate}
		hdr.SetMode(info.Mode())
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPluginsServiceInstallUpgradeLeaseDrainPanelAndUninstall(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	// Pre-existing workspace artifact data that must NEVER be touched by upgrade or uninstall.
	deckFeedback := filepath.Join(workspace, ".alva-deck", "feedback", "plan.json")
	if err := os.MkdirAll(filepath.Dir(deckFeedback), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deckFeedback, []byte(`{"choice":"A"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := sqlite.Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	svc, err := product.NewPluginsService(store, dataDir, product.WithAlvaVersion("0.2.0"), product.WithHubExecutable("alva-hub"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	scriptV1 := "#!/bin/sh\necho '{\"schema\":\"alva.panel.v1\",\"title\":\"协作工件 v1\",\"revision\":\"rev-1\"}'\n"
	v1Dir := makePluginBundleDir(t, "artideck", "1.0.0", scriptV1, "# Artideck v1\n", nil)

	// Phase 1: Inspect from local directory (must execute zero code).
	receipt1, err := svc.InspectInstall(t.Context(), v1Dir)
	if err != nil {
		t.Fatalf("InspectInstall v1: %v", err)
	}
	if receipt1.VersionChange != "install" || !receipt1.RequiresApproval || receipt1.StagingToken == "" {
		t.Fatalf("unexpected v1 receipt: %+v", receipt1)
	}

	// TOCTOU test: mutate source directory AFTER InspectInstall; CommitInstall must promote staged copy untouched.
	if err := os.WriteFile(filepath.Join(v1Dir, "SKILL.md"), []byte("TAMPERED AFTER INSPECT"), 0o644); err != nil {
		t.Fatal(err)
	}

	installed1, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken:     receipt1.StagingToken,
		Enable:           true,
		Approve:          true,
		ApproveWorkspace: workspace,
	})
	if err != nil {
		t.Fatalf("CommitInstall v1: %v", err)
	}
	if installed1.Version != "1.0.0" || !installed1.Enabled || installed1.Revision != 1 {
		t.Fatalf("unexpected installed1: %+v", installed1)
	}

	// RenderDeclarativePanel executes v1 helper under verified lease.
	view1, err := svc.RenderDeclarativePanel(t.Context(), "artideck", workspace)
	if err != nil {
		t.Fatalf("RenderDeclarativePanel v1: %v", err)
	}
	if view1.Title != "协作工件 v1" || view1.Revision != "rev-1" {
		t.Fatalf("unexpected view1: %+v", view1)
	}

	// ExternalMCPConfig emits stable upgrade-proof launcher config with explicit --data-dir.
	mcpCfg, err := svc.ExternalMCPConfig(t.Context(), "artideck", workspace)
	if err != nil {
		t.Fatalf("ExternalMCPConfig: %v", err)
	}
	rawCfg, _ := json.Marshal(mcpCfg)
	if !strings.Contains(string(rawCfg), `"plugin-exec"`) || !strings.Contains(string(rawCfg), `"--data-dir"`) || !strings.Contains(string(rawCfg), `"artideck"`) {
		t.Fatalf("unexpected ExternalMCPConfig: %s", string(rawCfg))
	}

	// Hold an active binary lease on v1 while upgrading to v1.1.0 from a .tar.gz archive.
	leaseV1, err := svc.AcquireBinary(t.Context(), "artideck", workspace)
	if err != nil {
		t.Fatalf("AcquireBinary v1: %v", err)
	}

	scriptV2 := "#!/bin/sh\necho '{\"schema\":\"alva.panel.v1\",\"title\":\"协作工件 v1.1\",\"revision\":\"rev-2\"}'\n"
	v2Dir := makePluginBundleDir(t, "artideck", "1.1.0", scriptV2, "# Artideck v1.1\n", []string{"network"})
	v2Tar := archiveDirToTarGz(t, v2Dir)

	receipt2, err := svc.InspectInstall(t.Context(), v2Tar)
	if err != nil {
		t.Fatalf("InspectInstall v1.1 tar.gz: %v", err)
	}
	if receipt2.VersionChange != "upgrade" || receipt2.OldVersion != "1.0.0" || !receipt2.RequiresApproval {
		t.Fatalf("unexpected v1.1 receipt: %+v", receipt2)
	}
	if len(receipt2.CapabilitiesAdded) != 1 || receipt2.CapabilitiesAdded[0] != "network" {
		t.Fatalf("expected added capability [network], got %v", receipt2.CapabilitiesAdded)
	}

	// Release v1 lease shortly after CommitInstall starts so lease draining is exercised.
	go func() {
		time.Sleep(40 * time.Millisecond)
		leaseV1.Release()
	}()

	installed2, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken: receipt2.StagingToken,
		Enable:       true,
		Approve:      false, // Intentionally omit approval to prove old v1 approval was invalidated!
	})
	if err != nil {
		t.Fatalf("CommitInstall v1.1: %v", err)
	}
	if installed2.Version != "1.1.0" || installed2.Revision != 2 {
		t.Fatalf("unexpected installed2: %+v", installed2)
	}

	// Old v1 approval must NOT authorize v1.1 binary.
	if _, err := svc.AcquireBinary(t.Context(), "artideck", workspace); !errors.Is(err, hub.ErrPluginApprovalRequired) {
		t.Fatalf("expected ErrPluginApprovalRequired after upgrade, got %v", err)
	}

	// Explicit re-approval authorizes v1.1.
	if err := svc.Approve(t.Context(), "artideck", installed2.BundleSHA256, workspace); err != nil {
		t.Fatalf("Approve v1.1: %v", err)
	}
	view2, err := svc.RenderDeclarativePanel(t.Context(), "artideck", workspace)
	if err != nil {
		t.Fatalf("RenderDeclarativePanel v1.1: %v", err)
	}
	if view2.Title != "协作工件 v1.1" || view2.Revision != "rev-2" {
		t.Fatalf("unexpected view2: %+v", view2)
	}

	// Disk tamper detection: corrupt SKILL.md (not just binary!) inside immutable package dir -> AcquireBinary must reject.
	skillPath := filepath.Join(installed2.PackageDir, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("# TAMPERED SKILL\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcquireBinary(t.Context(), "artideck", workspace); !errors.Is(err, hub.ErrPluginDigestMismatch) {
		t.Fatalf("expected ErrPluginDigestMismatch after SKILL.md tamper, got %v", err)
	}

	// Uninstall removes package & DB rows but preserves workspace .alva-deck/feedback/plan.json.
	if err := svc.Uninstall(t.Context(), "artideck"); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := svc.Get(t.Context(), "artideck"); !errors.Is(err, hub.ErrPluginNotFound) {
		t.Fatalf("expected ErrPluginNotFound after uninstall, got %v", err)
	}
	if _, err := os.Stat(installed2.PackageDir); !os.IsNotExist(err) {
		t.Fatalf("expected package dir removed on uninstall, err=%v", err)
	}
	gotFeedback, err := os.ReadFile(deckFeedback)
	if err != nil || string(gotFeedback) != `{"choice":"A"}` {
		t.Fatalf("workspace feedback data must survive upgrade/uninstall, got %q err=%v", string(gotFeedback), err)
	}

	// Reinstall from .zip archive works cleanly (rejecting empty ApproveWorkspace wildcard first!).
	v2Zip := archiveDirToZip(t, v2Dir)
	receiptZipBad, err := svc.InspectInstall(t.Context(), v2Zip)
	if err != nil {
		t.Fatalf("InspectInstall zip bad: %v", err)
	}
	if _, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken:     receiptZipBad.StagingToken,
		Enable:           true,
		Approve:          true,
		ApproveWorkspace: "",
	}); !errors.Is(err, hub.ErrPluginApprovalRequired) {
		t.Fatalf("expected ErrPluginApprovalRequired for empty ApproveWorkspace wildcard, got %v", err)
	}
	receiptZip, err := svc.InspectInstall(t.Context(), v2Zip)
	if err != nil {
		t.Fatalf("InspectInstall zip: %v", err)
	}
	if _, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken:     receiptZip.StagingToken,
		Enable:           true,
		Approve:          true,
		ApproveWorkspace: workspace,
	}); err != nil {
		t.Fatalf("CommitInstall zip: %v", err)
	}
	// Approve with empty workspace must also be rejected.
	if err := svc.Approve(t.Context(), "artideck", receiptZip.BundleSHA256, ""); !errors.Is(err, hub.ErrPluginApprovalRequired) {
		t.Fatalf("expected ErrPluginApprovalRequired for empty Approve workspace, got %v", err)
	}
}

func TestPluginsServiceRejectsSymlinksBadDigestAndRollbackOnStoreError(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	svc, err := product.NewPluginsService(store, dataDir, product.WithAlvaVersion("0.1.0"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	// Symlink inside local dir must be rejected.
	symDir := makePluginBundleDir(t, "artideck", "1.0.0", "#!/bin/sh\necho ok\n", "# skill\n", nil)
	if err := os.Symlink("/etc/hosts", filepath.Join(symDir, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InspectInstall(t.Context(), symDir); !errors.Is(err, hub.ErrInvalidPluginManifest) {
		t.Fatalf("expected symlink rejection, got %v", err)
	}

	// Undeclared extra file must be rejected.
	extraDir := makePluginBundleDir(t, "artideck", "1.0.0", "#!/bin/sh\necho ok\n", "# skill\n", nil)
	if err := os.WriteFile(filepath.Join(extraDir, "sneaky.sh"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InspectInstall(t.Context(), extraDir); !errors.Is(err, hub.ErrInvalidPluginManifest) {
		t.Fatalf("expected undeclared file rejection, got %v", err)
	}

	// Bad SHA-256 must be rejected.
	badDir := makePluginBundleDir(t, "artideck", "1.0.0", "#!/bin/sh\necho ok\n", "# skill\n", nil)
	if err := os.WriteFile(filepath.Join(badDir, "SKILL.md"), []byte("corrupted"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InspectInstall(t.Context(), badDir); !errors.Is(err, hub.ErrPluginDigestMismatch) {
		t.Fatalf("expected digest mismatch, got %v", err)
	}

	// Hardlink inside local dir must be rejected.
	hlDir := makePluginBundleDir(t, "artideck", "1.0.0", "#!/bin/sh\necho ok\n", "# skill\n", nil)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(hlDir, "linked.txt")); err == nil {
		if _, err := svc.InspectInstall(t.Context(), hlDir); !errors.Is(err, hub.ErrInvalidPluginManifest) {
			t.Fatalf("expected hardlink rejection, got %v", err)
		}
	}

	// Cross-instance shared flock lease blocks uninstall drain until released, and symlinked workspace canonicalizes identically.
	wsReal := t.TempDir()
	wsLink := filepath.Join(t.TempDir(), "ws-link")
	if err := os.Symlink(wsReal, wsLink); err != nil {
		t.Fatal(err)
	}
	goodDir2 := makePluginBundleDir(t, "artideck", "1.0.0", "#!/bin/sh\necho ok\n", "# skill\n", nil)
	rGood, err := svc.InspectInstall(t.Context(), goodDir2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken:     rGood.StagingToken,
		Enable:           true,
		Approve:          true,
		ApproveWorkspace: wsLink,
	}); err != nil {
		t.Fatal(err)
	}
	// Separate PluginsService instance (simulating external plugin-exec process) acquires shared flock lease via real path.
	svcPeer, err := product.NewPluginsService(store, dataDir, product.WithAlvaVersion("0.1.0"))
	if err != nil {
		t.Fatal(err)
	}
	defer svcPeer.Close(context.Background())
	peerLease, err := svcPeer.AcquireBinary(t.Context(), "artideck", wsReal)
	if err != nil {
		t.Fatalf("peer AcquireBinary via canonical workspace failed: %v", err)
	}
	shortCtx, shortCancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer shortCancel()
	if err := svc.Uninstall(shortCtx, "artideck"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected Uninstall drain to block on peer flock lease, got %v", err)
	}
	peerLease.Release()
	if err := svc.Uninstall(t.Context(), "artideck"); err != nil {
		t.Fatalf("expected Uninstall to succeed after peer lease release, got %v", err)
	}

	// Rollback when SQLite CommitPluginGeneration fails: packages dir must not leak promoted slot.
	failingStore := &failingUpsertPluginStore{PluginStore: store, failErr: errors.New("simulated sqlite failure")}
	svcFail, err := product.NewPluginsService(failingStore, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer svcFail.Close(context.Background())
	goodDir := makePluginBundleDir(t, "artideck", "1.0.0", "#!/bin/sh\necho ok\n", "# skill\n", nil)
	r, err := svcFail.InspectInstall(t.Context(), goodDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcFail.CommitInstall(t.Context(), hub.PluginCommitRequest{StagingToken: r.StagingToken, Enable: true}); err == nil {
		t.Fatal("expected CommitInstall to fail when store fails")
	}
	slotDir := filepath.Join(dataDir, "plugins", "packages", "artideck", "1.0.0", r.BundleSHA256[:16])
	if _, err := os.Stat(slotDir); !os.IsNotExist(err) {
		t.Fatalf("expected rolled-back slot dir to be removed, stat err=%v", err)
	}
}

type failingUpsertPluginStore struct {
	hub.PluginStore
	failErr error
}

func (f *failingUpsertPluginStore) UpsertPlugin(ctx context.Context, expectedRevision uint64, plugin hub.InstalledPlugin) (hub.InstalledPlugin, error) {
	return hub.InstalledPlugin{}, f.failErr
}

func (f *failingUpsertPluginStore) CommitPluginGeneration(ctx context.Context, expectedRevision uint64, plugin hub.InstalledPlugin, revokeApprovals bool, grant *hub.PluginApproval) (hub.InstalledPlugin, error) {
	return hub.InstalledPlugin{}, f.failErr
}

func makeMiniappBundleDir(t *testing.T, id, version string, files map[string]string, mini *hub.PluginMiniappSpec, req *hub.PluginRequiresSpec) string {
	t.Helper()
	dir := t.TempDir()
	fileHashes := make(map[string]string, len(files))
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		b := []byte(content)
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatal(err)
		}
		fileHashes[rel] = sha256Hex(b)
	}
	manifest := hub.PluginManifest{
		SchemaVersion:  1,
		ID:             id,
		Name:           "Studio Miniapp",
		Version:        version,
		MinAlvaVersion: "0.1.0",
		Capabilities:   []string{"stage:miniapp"},
		Files:          fileHashes,
		Miniapp:        mini,
		Requires:       req,
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alva-plugin.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPluginsServiceMiniappInstallAndUpgradeReconsent(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()

	store, err := sqlite.Open(t.Context(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	svc, err := product.NewPluginsService(store, dataDir, product.WithAlvaVersion("0.2.0"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	// Missing miniapp.entry on disk must be rejected during InspectInstall.
	brokenDir := makeMiniappBundleDir(t, "anim-studio", "1.0.0",
		map[string]string{"ui/index.html": "<h1>v1</h1>"},
		&hub.PluginMiniappSpec{Entry: "ui/index.html", Title: "Anim Studio"},
		&hub.PluginRequiresSpec{Tools: []string{"ffmpeg"}},
	)
	if err := os.Remove(filepath.Join(brokenDir, "ui", "index.html")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.InspectInstall(t.Context(), brokenDir); !errors.Is(err, hub.ErrPluginDigestMismatch) {
		t.Fatalf("expected digest mismatch when miniapp entry file missing on disk, got %v", err)
	}

	// Install v1.0.0 with initial miniapp + requires.
	v1Dir := makeMiniappBundleDir(t, "anim-studio", "1.0.0",
		map[string]string{"ui/index.html": "<!doctype html><h1>v1</h1>"},
		&hub.PluginMiniappSpec{Entry: "ui/index.html", Title: "Anim Studio", StateDirs: []string{".alva/apps/anim-studio"}},
		&hub.PluginRequiresSpec{Tools: []string{"ffmpeg"}},
	)
	r1, err := svc.InspectInstall(t.Context(), v1Dir)
	if err != nil {
		t.Fatalf("InspectInstall miniapp v1: %v", err)
	}
	if !r1.RequiresApproval {
		t.Fatal("expected initial miniapp install to require approval")
	}
	inst1, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken:     r1.StagingToken,
		Enable:           true,
		Approve:          true,
		ApproveWorkspace: workspace,
	})
	if err != nil {
		t.Fatalf("CommitInstall miniapp v1: %v", err)
	}
	approvals1, err := store.ListPluginApprovals(t.Context(), "anim-studio")
	if err != nil || len(approvals1) != 1 || approvals1[0].BundleSHA256 != inst1.BundleSHA256 {
		t.Fatalf("expected 1 approval bound to v1, got %+v err=%v", approvals1, err)
	}

	// AcquireMiniapp authorizes binary-less v1 miniapp for approved workspace and rejects empty/other workspaces.
	if _, err := svc.AcquireMiniapp(t.Context(), "anim-studio", ""); !errors.Is(err, hub.ErrPluginApprovalRequired) {
		t.Fatalf("expected ErrPluginApprovalRequired for empty workspace, got %v", err)
	}
	lease1, err := svc.AcquireMiniapp(t.Context(), "anim-studio", workspace)
	if err != nil {
		t.Fatalf("AcquireMiniapp v1: %v", err)
	}
	if lease1.Plugin.Version != "1.0.0" {
		t.Fatalf("unexpected leased miniapp version: %q", lease1.Plugin.Version)
	}

	// Upgrade v1.0.0 -> v1.1.0 expanding state_dirs, media_dirs, and requires (tools/mcp/connectors).
	v2Dir := makeMiniappBundleDir(t, "anim-studio", "1.1.0",
		map[string]string{"ui/index.html": "<!doctype html><h1>v1</h1>", "ui/v2.html": "<!doctype html><h1>v2</h1>"},
		&hub.PluginMiniappSpec{
			Entry:     "ui/v2.html",
			Title:     "Anim Studio",
			StateDirs: []string{".alva/apps/anim-studio", "timeline-data"},
			MediaDirs: []string{"assets/raw"},
		},
		&hub.PluginRequiresSpec{
			MCP:        []string{"media-mcp"},
			Connectors: []string{"feishu-1"},
			Tools:      []string{"ffmpeg", "ffprobe"},
		},
	)
	r2, err := svc.InspectInstall(t.Context(), v2Dir)
	if err != nil {
		t.Fatalf("InspectInstall miniapp v1.1: %v", err)
	}
	if !r2.RequiresApproval || r2.VersionChange != "upgrade" {
		t.Fatalf("expected upgrade re-consent required, got %+v", r2)
	}
	for _, wantPriv := range []string{
		"miniapp:entry:ui/v2.html",
		"miniapp:state_dir:timeline-data",
		"miniapp:media_dir:assets/raw",
		"requires:mcp:media-mcp",
		"requires:connector:feishu-1",
		"requires:tool:ffprobe",
	} {
		found := false
		for _, got := range r2.CapabilitiesAdded {
			if got == wantPriv {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected %q in receipt.CapabilitiesAdded, got %v", wantPriv, r2.CapabilitiesAdded)
		}
	}

	// Release v1 miniapp lease shortly after upgrade starts so lease draining is verified.
	go func() {
		time.Sleep(40 * time.Millisecond)
		lease1.Release()
	}()

	// Committing without Approve must invalidate prior v1 approval and block AcquireMiniapp even though Enabled==true.
	inst2, err := svc.CommitInstall(t.Context(), hub.PluginCommitRequest{
		StagingToken: r2.StagingToken,
		Enable:       true,
		Approve:      false,
	})
	if err != nil {
		t.Fatalf("CommitInstall miniapp v1.1: %v", err)
	}
	approvals2, err := store.ListPluginApprovals(t.Context(), "anim-studio")
	if err != nil || len(approvals2) != 0 {
		t.Fatalf("expected prior approvals revoked after miniapp/requires expansion, got %+v err=%v", approvals2, err)
	}
	if _, err := svc.AcquireMiniapp(t.Context(), "anim-studio", workspace); !errors.Is(err, hub.ErrPluginApprovalRequired) {
		t.Fatalf("expected AcquireMiniapp to require re-consent after upgrade, got %v", err)
	}

	// Explicit re-consent binds to v1.1 and re-enables AcquireMiniapp.
	if err := svc.Approve(t.Context(), "anim-studio", inst2.BundleSHA256, workspace); err != nil {
		t.Fatalf("Approve v1.1: %v", err)
	}
	approvals3, err := store.ListPluginApprovals(t.Context(), "anim-studio")
	if err != nil || len(approvals3) != 1 || approvals3[0].BundleSHA256 != inst2.BundleSHA256 {
		t.Fatalf("expected re-consent approval bound to v1.1, got %+v err=%v", approvals3, err)
	}
	lease2, err := svc.AcquireMiniapp(t.Context(), "anim-studio", workspace)
	if err != nil {
		t.Fatalf("AcquireMiniapp v1.1 after re-consent: %v", err)
	}
	if lease2.Plugin.Version != "1.1.0" {
		t.Fatalf("unexpected leased miniapp v1.1 version: %q", lease2.Plugin.Version)
	}
	lease2.Release()

	// Tampering with immutable miniapp bundle on disk must fail AcquireMiniapp with ErrPluginDigestMismatch.
	if err := os.WriteFile(filepath.Join(inst2.PackageDir, "ui", "v2.html"), []byte("<h1>TAMPERED</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AcquireMiniapp(t.Context(), "anim-studio", workspace); !errors.Is(err, hub.ErrPluginDigestMismatch) {
		t.Fatalf("expected ErrPluginDigestMismatch after miniapp disk tamper, got %v", err)
	}
}
