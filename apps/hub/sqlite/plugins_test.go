package sqlite

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func sampleInstalledPlugin(id, version, digest string) hub.InstalledPlugin {
	return hub.InstalledPlugin{
		ID:           id,
		Name:         "协作工件",
		Version:      version,
		BundleSHA256: digest,
		BinarySHA256: digest,
		PackageDir:   "/tmp/packages/" + id + "/" + version + "/" + digest[:16],
		Enabled:      true,
		Manifest: hub.PluginManifest{
			SchemaVersion:       1,
			ID:                  id,
			Name:                "协作工件",
			Version:             version,
			MinAlvaVersion:      "0.1.0",
			Capabilities:        []string{"workspace:read", "workspace:write_owned", "mcp:stdio", "panel:right"},
			OwnedWorkspacePaths: []string{".alva-deck"},
			RightPanel: &hub.PluginRightPanelSpec{
				ID:       "right." + id,
				Kind:     "plugin:" + id,
				Title:    "协作工件",
				Icon:     "sparkles",
				Renderer: "artideck.v1",
			},
		},
	}
}

func TestPluginStoreCRUDCASAndApprovals(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	list, err := store.ListPlugins(t.Context())
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty plugin list, got %+v err=%v", list, err)
	}
	if _, err := store.InstalledPlugin(t.Context(), "artideck"); !errors.Is(err, hub.ErrPluginNotFound) {
		t.Fatalf("expected ErrPluginNotFound, got %v", err)
	}

	d1 := strings.Repeat("1", 64)
	p1, err := store.UpsertPlugin(t.Context(), 0, sampleInstalledPlugin("artideck", "1.0.0", d1))
	if err != nil {
		t.Fatal(err)
	}
	if p1.Revision != 1 || p1.InstalledAt.IsZero() {
		t.Fatalf("unexpected inserted plugin: %+v", p1)
	}

	// Duplicate insert with expectedRevision=0 must conflict.
	if _, err := store.UpsertPlugin(t.Context(), 0, sampleInstalledPlugin("artideck", "1.0.0", d1)); !errors.Is(err, hub.ErrPluginConflict) {
		t.Fatalf("expected ErrPluginConflict on duplicate insert, got %v", err)
	}

	// Approval persists and lists.
	if err := store.SavePluginApproval(t.Context(), hub.PluginApproval{
		PluginID:     "artideck",
		Workspace:    "/work/demo",
		BundleSHA256: d1,
		BinarySHA256: d1,
	}); err != nil {
		t.Fatal(err)
	}
	approvals, err := store.ListPluginApprovals(t.Context(), "artideck")
	if err != nil || len(approvals) != 1 || approvals[0].Workspace != "/work/demo" {
		t.Fatalf("unexpected approvals: %+v err=%v", approvals, err)
	}

	// SetEnabled CAS.
	if _, err := store.SetPluginEnabled(t.Context(), "artideck", 99, false); !errors.Is(err, hub.ErrPluginConflict) {
		t.Fatalf("expected ErrPluginConflict on stale revision, got %v", err)
	}
	p2, err := store.SetPluginEnabled(t.Context(), "artideck", p1.Revision, false)
	if err != nil || p2.Enabled || p2.Revision != 2 {
		t.Fatalf("SetPluginEnabled failed: %+v err=%v", p2, err)
	}

	// Upgrade CAS atomically revokes old approvals + grants new approval in one transaction.
	d2 := strings.Repeat("2", 64)
	p3, err := store.CommitPluginGeneration(t.Context(), p2.Revision, sampleInstalledPlugin("artideck", "1.1.0", d2), true, &hub.PluginApproval{
		PluginID:     "artideck",
		Workspace:    "/work/demo-v2",
		BundleSHA256: d2,
		BinarySHA256: d2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if p3.Revision != 3 || p3.Version != "1.1.0" || !p3.InstalledAt.Equal(p1.InstalledAt) {
		t.Fatalf("upgrade mismatch: %+v", p3)
	}
	approvals, err = store.ListPluginApprovals(t.Context(), "artideck")
	if err != nil || len(approvals) != 1 || approvals[0].Workspace != "/work/demo-v2" || approvals[0].BundleSHA256 != d2 {
		t.Fatalf("expected atomic approval swap, got %+v err=%v", approvals, err)
	}

	// RevokePluginApprovals clears approvals.
	if err := store.RevokePluginApprovals(t.Context(), "artideck"); err != nil {
		t.Fatal(err)
	}
	approvals, err = store.ListPluginApprovals(t.Context(), "artideck")
	if err != nil || len(approvals) != 0 {
		t.Fatalf("expected revoked approvals, got %+v err=%v", approvals, err)
	}

	// DeletePlugin removes plugin and its approvals.
	if err := store.SavePluginApproval(t.Context(), hub.PluginApproval{
		PluginID: "artideck", BundleSHA256: d2, BinarySHA256: d2,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePlugin(t.Context(), "artideck"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InstalledPlugin(t.Context(), "artideck"); !errors.Is(err, hub.ErrPluginNotFound) {
		t.Fatalf("expected ErrPluginNotFound after delete, got %v", err)
	}
	approvals, err = store.ListPluginApprovals(t.Context(), "artideck")
	if err != nil || len(approvals) != 0 {
		t.Fatalf("expected approvals cleaned up on delete, got %+v err=%v", approvals, err)
	}
}
