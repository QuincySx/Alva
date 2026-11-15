// INPUT: Shared hub Git access/savepoint policy and the private product SQLite transaction helpers.
// OUTPUT: Durable application-level Git host approval and per-Turn savepoint choice with revision CAS.
// POS: [L7 SQLite adapter] Persistence and atomicity only; stores one executable path and two choices, never credentials.
package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

// workspaceFeaturesSchema idempotently adds the application-level singleton
// without a version bump, like hub_local_engines: older binaries ignore the
// table and every existing schema step and downgrade path stays the same.
func workspaceFeaturesSchema(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS hub_workspace_features(id INTEGER PRIMARY KEY CHECK(id=1),revision INTEGER NOT NULL CHECK(revision>0),data BLOB NOT NULL)`); err != nil {
		return err
	}
	data, err := body(hub.WorkspaceFeatures{Revision: 1})
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO hub_workspace_features(id,revision,data) VALUES(1,1,?)`, data); err != nil {
		return err
	}
	_, err = workspaceFeatures(ctx, tx)
	return err
}

func workspaceFeatures(ctx context.Context, q querier) (hub.WorkspaceFeatures, error) {
	value, err := read[hub.WorkspaceFeatures](ctx, q, `SELECT data FROM hub_workspace_features WHERE id=1`)
	if err != nil {
		return hub.WorkspaceFeatures{}, err
	}
	var revision uint64
	if err = q.QueryRowContext(ctx, `SELECT revision FROM hub_workspace_features WHERE id=1`).Scan(&revision); err != nil {
		return hub.WorkspaceFeatures{}, err
	}
	if revision != value.Revision || value.Validate() != nil {
		return hub.WorkspaceFeatures{}, errors.New("Git and savepoint settings are corrupt")
	}
	return value, nil
}

func (s *Store) WorkspaceFeatures(ctx context.Context) (value hub.WorkspaceFeatures, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error { value, err = workspaceFeatures(ctx, tx); return err })
	return value, err
}

// SaveWorkspaceFeatures replaces both choices at the expected revision; the
// supplied revision is ignored and the committed one is returned.
func (s *Store) SaveWorkspaceFeatures(ctx context.Context, expected uint64, next hub.WorkspaceFeatures) (value hub.WorkspaceFeatures, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		current, err := workspaceFeatures(ctx, tx)
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return hub.ErrWorkspaceFeaturesConflict
		}
		value = next
		value.Revision = current.Revision + 1
		if err = value.Validate(); err != nil {
			return err
		}
		data, err := body(value)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE hub_workspace_features SET revision=?,data=? WHERE id=1 AND revision=?`, value.Revision, data, expected)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(err, hub.ErrWorkspaceFeaturesConflict)
		}
		return nil
	})
	if err != nil {
		return hub.WorkspaceFeatures{}, err
	}
	return value, nil
}

var _ hub.WorkspaceFeaturesStore = (*Store)(nil)
