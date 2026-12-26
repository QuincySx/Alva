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

// RemoteCommandDB is a dedicated SQLite idempotency journal backed by
// <remoteDir>/commands.sqlite. It uses WAL mode + busy_timeout with NO
// exclusive .lock file, NO FTS5, and NO coupling to product.sqlite.
type RemoteCommandDB struct {
	db *sql.DB
}

// OpenRemoteCommandStore opens or initializes <remoteDir>/commands.sqlite.
func OpenRemoteCommandStore(ctx context.Context, remoteDir string) (*RemoteCommandDB, error) {
	canonical, err := privatefs.EnsureDir(remoteDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(canonical, "commands.sqlite")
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
		return nil, fmt.Errorf("configure remote commands SQLite: %w", err)
	}
	if _, err := db.ExecContext(ctx, commandSchema); err != nil {
		_ = db.Close()
		return nil, normalizeStoreError(err)
	}
	return &RemoteCommandDB{db: db}, nil
}

// Close closes the dedicated remote commands SQLite handle.
func (r *RemoteCommandDB) Close() error {
	if r == nil || r.db == nil {
		return nil
	}
	return normalizeStoreError(r.db.Close())
}

func (r *RemoteCommandDB) LastRemoteCommand(ctx context.Context, k hub.RemoteCommandKey) (hub.RemoteCommand, error) {
	return lastRemoteCommandDB(ctx, r.db, k)
}

func (r *RemoteCommandDB) ClaimRemoteCommand(ctx context.Context, k hub.RemoteCommandKey, cmd hub.RemoteCommand) (bool, error) {
	return claimRemoteCommandDB(ctx, r.db, k, cmd)
}

func (r *RemoteCommandDB) FinishRemoteCommand(ctx context.Context, k hub.RemoteCommandKey, cmd hub.RemoteCommand) error {
	return finishRemoteCommandDB(ctx, r.db, k, cmd)
}

var _ hub.RemoteCommandStore = (*RemoteCommandDB)(nil)
