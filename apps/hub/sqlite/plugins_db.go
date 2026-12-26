package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

// PluginRegistry is a dedicated SQLite store backed by <pluginsDir>/registry.sqlite.
// It configures busy_timeout before WAL mode and holds NO exclusive file lock,
// FTS5 extension, or unrelated product crash recovery so a live Hub and
// concurrent `alva-hub plugin-exec` brokers coexist without contending on
// product.sqlite.
type PluginRegistry struct {
	db *sql.DB
}

// OpenPluginRegistry opens or initializes the dedicated plugin registry database
// at <pluginsDir>/registry.sqlite.
func OpenPluginRegistry(ctx context.Context, pluginsDir string) (*PluginRegistry, error) {
	canonical, err := privatefs.EnsureDir(pluginsDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(canonical, "registry.sqlite")
	file, err := privatefs.OpenFile(path)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Opaque: url.PathEscape(path), RawQuery: "_txlock=immediate"}).String()
	db, err := driver.Open(dsn, func(conn *sqlite3.Conn) error {
		for _, pragma := range []string{
			"PRAGMA busy_timeout=5000",
			"PRAGMA foreign_keys=ON",
			"PRAGMA journal_mode=WAL",
			"PRAGMA synchronous=NORMAL",
		} {
			if err := conn.Exec(pragma); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure plugin registry SQLite: %w", err)
	}
	r := &PluginRegistry{db: db}
	if err := r.transaction(ctx, func(tx *sql.Tx) error {
		return pluginsSchema(ctx, tx)
	}); err != nil {
		_ = db.Close()
		return nil, err
	}
	return r, nil
}

// Close closes the dedicated plugin registry SQLite handle.
func (r *PluginRegistry) Close() error {
	if r == nil || r.db == nil {
		return nil
	}
	return normalizeStoreError(r.db.Close())
}

func (r *PluginRegistry) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *PluginRegistry) ListPlugins(ctx context.Context) ([]hub.InstalledPlugin, error) {
	return listPlugins(ctx, r.transaction)
}

func (r *PluginRegistry) InstalledPlugin(ctx context.Context, id string) (hub.InstalledPlugin, error) {
	return getInstalledPlugin(ctx, r.transaction, id)
}

func (r *PluginRegistry) UpsertPlugin(ctx context.Context, expectedRevision uint64, plugin hub.InstalledPlugin) (hub.InstalledPlugin, error) {
	return commitPluginGeneration(ctx, r.transaction, expectedRevision, plugin, false, nil)
}

func (r *PluginRegistry) CommitPluginGeneration(ctx context.Context, expectedRevision uint64, plugin hub.InstalledPlugin, revokeApprovals bool, grant *hub.PluginApproval) (hub.InstalledPlugin, error) {
	return commitPluginGeneration(ctx, r.transaction, expectedRevision, plugin, revokeApprovals, grant)
}

func (r *PluginRegistry) SetPluginEnabled(ctx context.Context, id string, expectedRevision uint64, enabled bool) (hub.InstalledPlugin, error) {
	return setPluginEnabled(ctx, r.transaction, id, expectedRevision, enabled)
}

func (r *PluginRegistry) DeletePlugin(ctx context.Context, id string) error {
	return deletePlugin(ctx, r.transaction, id)
}

func (r *PluginRegistry) ListPluginApprovals(ctx context.Context, pluginID string) ([]hub.PluginApproval, error) {
	return listPluginApprovals(ctx, r.transaction, pluginID)
}

func (r *PluginRegistry) SavePluginApproval(ctx context.Context, approval hub.PluginApproval) error {
	return savePluginApproval(ctx, r.transaction, approval)
}

func (r *PluginRegistry) RevokePluginApprovals(ctx context.Context, pluginID string) error {
	return revokePluginApprovals(ctx, r.transaction, pluginID)
}

var _ hub.PluginStore = (*PluginRegistry)(nil)
