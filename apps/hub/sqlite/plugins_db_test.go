package sqlite

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestPluginRegistryCoexistsAcrossConcurrentHandlesAndProductStoreLock(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	// Open product.sqlite (acquires exclusive product.sqlite.lock).
	prodStore, err := Open(ctx, filepath.Join(dataDir, "product"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = prodStore.Close() }()

	// Two independent PluginRegistry handles (representing live Hub + plugin-exec)
	// must open and operate concurrently without any lock contention.
	regA, err := OpenPluginRegistry(ctx, pluginsDir)
	if err != nil {
		t.Fatalf("OpenPluginRegistry A: %v", err)
	}
	defer func() { _ = regA.Close() }()

	regB, err := OpenPluginRegistry(ctx, pluginsDir)
	if err != nil {
		t.Fatalf("OpenPluginRegistry B while A open: %v", err)
	}
	defer func() { _ = regB.Close() }()

	// Confirm registry.sqlite is stored under pluginsDir and does NOT create a .lock file.
	if _, err := os.Stat(filepath.Join(pluginsDir, "registry.sqlite")); err != nil {
		t.Fatalf("registry.sqlite missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pluginsDir, "registry.sqlite.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registry.sqlite must not hold an exclusive .lock file (stat err=%v)", err)
	}

	sha1 := strings.Repeat("a", 64)
	plugin := sampleInstalledPlugin("coexist-plug", "1.0.0", sha1)

	// Commit through regA, observe immediately through regB.
	saved, err := regA.CommitPluginGeneration(ctx, 0, plugin, false, &hub.PluginApproval{
		PluginID:     plugin.ID,
		Workspace:    "/tmp/ws-1",
		BundleSHA256: sha1,
		BinarySHA256: sha1,
	})
	if err != nil {
		t.Fatalf("CommitPluginGeneration via A: %v", err)
	}
	if saved.Revision != 1 {
		t.Fatalf("expected revision 1, got %d", saved.Revision)
	}

	gotB, err := regB.InstalledPlugin(ctx, plugin.ID)
	if err != nil || gotB.Revision != 1 || gotB.BundleSHA256 != sha1 {
		t.Fatalf("regB did not observe committed plugin: %+v err=%v", gotB, err)
	}
	approvals, err := regB.ListPluginApprovals(ctx, plugin.ID)
	if err != nil || len(approvals) != 1 || approvals[0].Workspace != "/tmp/ws-1" {
		t.Fatalf("regB approvals mismatch: %+v err=%v", approvals, err)
	}

	// CAS conflict across handles is enforced atomically.
	if _, err := regB.SetPluginEnabled(ctx, plugin.ID, 99, false); !errors.Is(err, hub.ErrPluginConflict) {
		t.Fatalf("expected ErrPluginConflict on stale revision, got %v", err)
	}

	// Concurrent reads and approval writes across both handles must succeed cleanly.
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := regA.ListPlugins(ctx); err != nil {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := regB.InstalledPlugin(ctx, plugin.ID); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent registry read failed: %v", err)
	}

	// Delete via regB and confirm gone from regA.
	if err := regB.DeletePlugin(ctx, plugin.ID); err != nil {
		t.Fatalf("DeletePlugin via B: %v", err)
	}
	if _, err := regA.InstalledPlugin(ctx, plugin.ID); !errors.Is(err, hub.ErrPluginNotFound) {
		t.Fatalf("expected ErrPluginNotFound after delete, got %v", err)
	}
}
