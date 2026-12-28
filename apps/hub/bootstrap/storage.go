package bootstrap

import (
	"context"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/apps/hub/sqlite/searchindex"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/storage/bindings"
	memorysqlite "github.com/QuincySx/Alva/platform/storage/memory"
	"github.com/QuincySx/Alva/platform/storage/session"
)

// ProductStorage is the complete current Hub product profile, composed from
// the same consumer contracts used by Runtime, settings, Team and automation.
type ProductStorage interface {
	hub.Store
	hub.TraceHistoryStore
	hub.WaitStore
	hub.ToolSettingsStore
	hub.TeamStore
	hub.WorkerDraftStore
	hub.AutomationStore
	hub.WorktreeStore
	hub.NativeOwnerResolver
	hub.PreferencesStore
	hub.AppSettingsStore
	hub.ConnectionsStore
	hub.LocalEnginesStore
	hub.WorkspaceFeaturesStore
	hub.GoalStore
	hub.CompanionStore
	hub.WorkspaceViewStore
	hub.PluginStore
	hub.DeveloperRepositoryStore
	hub.ConversationTabStore
	hub.ConversationTabAdmissionStore
	hub.SessionModelOptionsStore
	hub.ComposerDraftStore
	hub.ComposerFileStore
	hub.ComposerFileOwnershipStore
	hub.ComposerDraftAdmissionStore
	hub.ComposerExecutionStore
	hub.PendingStore
	hub.VersionStore
	hub.MessageSearchStore
	Close() error
}

// PluginStorage is the dedicated plugin registry store port backed by
// <dataDir>/plugins/registry.sqlite so Hub and plugin-exec coexist without
// contending on product.sqlite.
type PluginStorage interface {
	hub.PluginStore
	Close() error
}

// RemoteCommandStorage is the dedicated remote-command idempotency journal
// backed by <dataDir>/remote/commands.sqlite so core product.sqlite does not
// depend on remote sharing tables.
type RemoteCommandStorage interface {
	hub.RemoteCommandStore
	Close() error
}

// SearchIndexStorage is the dedicated rebuildable FTS5 search projection backed
// by <dataDir>/search/index.sqlite.
type SearchIndexStorage interface {
	hub.MessageSearchStore
	Close() error
}

type Stores struct {
	Product  ProductStorage
	Sessions storage.Repository
}

// Factories are selected by the program/Plugin assembly, never by components.
// A StoresFactory may return partial resources with an error; Application keeps
// their ownership and closes them through the same shutdown sequence.
type StoresFactory func(context.Context, string) (Stores, error)
type MemoryFactory func(context.Context, string) (storage.MemoryStore, error)
type BindingsFactory func(context.Context, string) (storage.BindingStore, error)
type PluginRegistryFactory func(context.Context, string) (PluginStorage, error)
type RemoteCommandFactory func(context.Context, string) (RemoteCommandStorage, error)
type SearchIndexFactory func(context.Context, string, hub.MessageSearchSource) (SearchIndexStorage, error)

func LocalStores(ctx context.Context, directory string) (Stores, error) {
	var result Stores
	product, err := productstore.Open(ctx, filepath.Join(directory, "product"))
	if err != nil {
		return result, err
	}
	result.Product = product
	result.Sessions, err = session.Open(ctx, filepath.Join(directory, "native"))
	return result, err
}

func LocalPluginRegistry(ctx context.Context, directory string) (PluginStorage, error) {
	return productstore.OpenPluginRegistry(ctx, filepath.Join(directory, "plugins"))
}

func LocalRemoteCommandStore(ctx context.Context, directory string) (RemoteCommandStorage, error) {
	return productstore.OpenRemoteCommandStore(ctx, filepath.Join(directory, "remote"))
}

func LocalSearchIndex(ctx context.Context, directory string, source hub.MessageSearchSource) (SearchIndexStorage, error) {
	return searchindex.Open(ctx, filepath.Join(directory, "search"), source)
}

func LocalMemory(ctx context.Context, directory string) (storage.MemoryStore, error) {
	return memorysqlite.Open(ctx, directory)
}
func LocalBindings(ctx context.Context, directory string) (storage.BindingStore, error) {
	return bindings.Open(ctx, directory)
}
