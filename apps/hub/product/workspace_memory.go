// INPUT: The saved session/workspace binding and the assembled memory catalog.
// OUTPUT: WorkspaceMemoryService for user-owned list, read, edit and forget actions.
// POS: [L7 Hub product] Chooses the actual saved workspace while the memory backend owns revisions and storage.
package product

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/agent/memory"
)

type WorkspaceMemoryService struct {
	sessions *ConversationService
	bind     func(context.Context, string) (memory.Backend, error)
}

func NewWorkspaceMemoryService(sessions *ConversationService, bind func(context.Context, string) (memory.Backend, error)) *WorkspaceMemoryService {
	return &WorkspaceMemoryService{sessions: sessions, bind: bind}
}

func (s *WorkspaceMemoryService) catalog(ctx context.Context, session string) (storage.MemoryCatalog, error) {
	detail, err := s.sessions.Detail(ctx, session)
	if err != nil {
		return nil, err
	}
	backend, err := s.bind(ctx, detail.Session.Workspace)
	if err != nil {
		return nil, err
	}
	catalog, ok := backend.(storage.MemoryCatalog)
	if !ok || storage.Missing(catalog) {
		return nil, errors.New("project memory catalog is unavailable for this store")
	}
	return catalog, nil
}

func (s *WorkspaceMemoryService) Page(ctx context.Context, session, after string) ([]memory.File, string, error) {
	const limit = 32
	catalog, err := s.catalog(ctx, session)
	if err != nil {
		return nil, "", err
	}
	files, err := catalog.PageMemory(ctx, after, limit+1)
	if err != nil {
		return nil, "", err
	}
	if len(files) > limit {
		return files[:limit], files[limit-1].Path, nil
	}
	return files, "", nil
}

func (s *WorkspaceMemoryService) Read(ctx context.Context, session, path string) (memory.File, string, error) {
	catalog, err := s.catalog(ctx, session)
	if err != nil {
		return memory.File{}, "", err
	}
	return catalog.ReadMemory(ctx, path)
}

func (s *WorkspaceMemoryService) Save(ctx context.Context, session string, expected memory.File, text string) error {
	catalog, err := s.catalog(ctx, session)
	if err != nil {
		return err
	}
	return catalog.ReviseMemory(ctx, expected, text)
}

func (s *WorkspaceMemoryService) Forget(ctx context.Context, session string, expected memory.File) error {
	catalog, err := s.catalog(ctx, session)
	if err != nil {
		return err
	}
	return catalog.ForgetMemory(ctx, expected)
}
