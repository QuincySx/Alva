// INPUT: Explicit workspace view store, caller cancellation and owner lifecycle.
// OUTPUT: WorkspaceViewsService with tracked durable view reads/saves and cancel/join Close.
// POS: [L7 Hub product] Owns observation I/O through actual completion without owning or stopping execution.
package product

import (
	"context"
	"errors"
	"reflect"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

type WorkspaceViewsService struct {
	store hub.WorkspaceViewStore
	owner concurrentOwner
}

func NewWorkspaceViewsService(store hub.WorkspaceViewStore) (*WorkspaceViewsService, error) {
	if storage.Missing(store) {
		return nil, errors.New("workspace view store is required")
	}
	return &WorkspaceViewsService{store: store, owner: newConcurrentOwner(errWorkspaceViewsClosed)}, nil
}

func (s *WorkspaceViewsService) Read(ctx context.Context, id string) (hub.WorkspaceView, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return hub.WorkspaceView{}, err
	}
	defer end()
	value, err := s.store.WorkspaceView(ctx, id)
	if err != nil {
		return hub.WorkspaceView{}, err
	}
	if err = ctx.Err(); err != nil {
		return hub.WorkspaceView{}, err
	}
	if value.SessionID != id || value.Validate() != nil {
		return hub.WorkspaceView{}, errors.New("workspace view store returned an invalid or foreign read receipt")
	}
	return hub.CloneWorkspaceView(value), nil
}

func (s *WorkspaceViewsService) Save(ctx context.Context, view hub.WorkspaceView, expected uint64) (hub.WorkspaceView, error) {
	view = hub.CloneWorkspaceView(view)
	if expected >= 1<<63-1 {
		return hub.WorkspaceView{}, hub.ErrWorkspaceViewConflict
	}
	if err := view.Validate(); err != nil {
		return hub.WorkspaceView{}, err
	}
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return hub.WorkspaceView{}, err
	}
	defer end()
	value, err := s.store.SaveWorkspaceView(ctx, hub.CloneWorkspaceView(view), expected)
	if err != nil {
		return hub.WorkspaceView{}, err
	}
	if err = ctx.Err(); err != nil {
		return hub.WorkspaceView{}, err
	}
	view.Revision = expected + 1
	if value.Validate() != nil || !reflect.DeepEqual(value, view) {
		return hub.WorkspaceView{}, errors.New("workspace view save returned an invalid receipt; reload committed positions before saving again")
	}
	return hub.CloneWorkspaceView(value), nil
}

func (s *WorkspaceViewsService) Close(ctx context.Context) error { return s.owner.close(ctx) }
