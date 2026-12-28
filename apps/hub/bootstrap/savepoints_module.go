package bootstrap

import (
	"context"
	"errors"
	"path/filepath"
	"sync"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/worktree"
	"github.com/QuincySx/Alva/platform/storage"
)

// savepointsModule owns Turn-change snapshot storage and recording state as a
// non-background module. It never requires Git, never registers a timer or
// detached-host retention probe, and closes only after Runtime stops admitting
// and running Turns.
type savepointsModule struct {
	service *product.TurnChangesService
	mu      sync.Mutex
	closed  bool
}

func mountSavepointsModule(dir string, store CoreProductStorage, git *worktree.Manager, toggle FeatureToggle, plan workspaceFeaturePlan) (*savepointsModule, error) {
	mount := plan.changes
	switch toggle {
	case FeatureDisabled:
		if plan.turnChangesFlags {
			return nil, errors.New(`hub module "savepoints" cannot be disabled while TurnChanges flag is enabled`)
		}
		mount = false
	case FeatureEnabled:
		mount = true
	}
	if !mount {
		return nil, nil
	}
	changeStore, ok := store.(hub.TurnChangesStore)
	if !ok || storage.Missing(changeStore) {
		return nil, errors.New(`hub module "savepoints" requires hub.TurnChangesStore`)
	}
	snapshots, err := worktree.NewTurnSnapshots(filepath.Join(dir, "turn-changes"), git)
	if err != nil {
		return nil, err
	}
	service, err := product.NewTurnChangesService(changeStore, snapshots)
	if err != nil {
		return nil, err
	}
	service.SetRecording(plan.recording)
	return &savepointsModule{service: service}, nil
}

func (m *savepointsModule) close(ctx context.Context) error {
	if m == nil || m.service == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()
	if err := m.service.Close(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}
