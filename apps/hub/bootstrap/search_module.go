package bootstrap

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/platform/storage"
)

const searchModuleName = "search"

func (a *Application) mountSearchModule(ctx context.Context, config Config, dir string, store CoreProductStorage) error {
	if !a.features.Search {
		return nil
	}
	// Message search runs against the dedicated rebuildable <dir>/search/index.sqlite
	// projection when the product store exposes MessageSearchSource (falling back
	// to store directly for synthetic test stores).
	var searchStore hub.MessageSearchStore
	if source, ok := store.(hub.MessageSearchSource); ok {
		openSearch := config.OpenSearchIndex
		if openSearch == nil {
			openSearch = LocalSearchIndex
		}
		idx, err := openSearch(ctx, dir, source)
		if !storage.Missing(idx) {
			a.searchIndex = idx
		}
		if err != nil {
			return err
		}
		// Dedicated search/index.sqlite owns FTS5 writes; avoid synchronous
		// duplicate FTS5 updates inside product.sqlite transactions.
		if toggle, ok := store.(interface{ SetInlineMessageIndexEnabled(bool) }); ok {
			toggle.SetInlineMessageIndexEnabled(false)
		}
		searchStore = a.searchIndex
	} else if direct, ok := store.(hub.MessageSearchStore); ok && !storage.Missing(direct) {
		searchStore = direct
	} else {
		return errors.New(`hub module "search" requires hub.MessageSearchSource or hub.MessageSearchStore`)
	}
	svc, err := product.NewSearchService(searchStore)
	if err != nil {
		return err
	}
	a.deps.Search = svc
	if err = a.modules.register(Module{Name: searchModuleName, Close: svc.Close}); err != nil {
		return err
	}
	if !config.SkipBackgroundSearchIndex {
		if err = svc.StartIndexing(); err != nil {
			return err
		}
	}
	return nil
}
