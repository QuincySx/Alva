// INPUT: Shared hub local-engine policy and the private product SQLite transaction helpers.
// OUTPUT: Durable user-enabled local Agent CLI set with revision CAS.
// POS: [L7 SQLite adapter] Persistence and atomicity only; stores executable paths and PATH, never credentials.
package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

// localEnginesSchema idempotently adds the application-level singleton without
// a version bump, like hub_connection_tests: older binaries ignore the table
// and every existing schema step and downgrade path stays the same.
func localEnginesSchema(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS hub_local_engines(id INTEGER PRIMARY KEY CHECK(id=1),revision INTEGER NOT NULL CHECK(revision>0),data BLOB NOT NULL)`); err != nil {
		return err
	}
	data, err := body(hub.LocalEngines{Revision: 1, Engines: []hub.LocalEngine{}})
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO hub_local_engines(id,revision,data) VALUES(1,1,?)`, data); err != nil {
		return err
	}
	_, err = localEngines(ctx, tx)
	return err
}

func localEngines(ctx context.Context, q querier) (hub.LocalEngines, error) {
	value, err := read[hub.LocalEngines](ctx, q, `SELECT data FROM hub_local_engines WHERE id=1`)
	if err != nil {
		return hub.LocalEngines{}, err
	}
	var revision uint64
	if err = q.QueryRowContext(ctx, `SELECT revision FROM hub_local_engines WHERE id=1`).Scan(&revision); err != nil {
		return hub.LocalEngines{}, err
	}
	if revision != value.Revision || value.Validate() != nil {
		return hub.LocalEngines{}, errors.New("local engine settings are corrupt")
	}
	if value.Engines == nil {
		value.Engines = []hub.LocalEngine{}
	}
	return value, nil
}

func (s *Store) LocalEngines(ctx context.Context) (value hub.LocalEngines, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error { value, err = localEngines(ctx, tx); return err })
	return value, err
}

// SaveLocalEngines replaces the complete enabled set at the expected revision.
func (s *Store) SaveLocalEngines(ctx context.Context, expected uint64, engines []hub.LocalEngine) (value hub.LocalEngines, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		current, err := localEngines(ctx, tx)
		if err != nil {
			return err
		}
		if current.Revision != expected {
			return hub.ErrLocalEnginesConflict
		}
		value = hub.LocalEngines{Revision: current.Revision + 1, Engines: append([]hub.LocalEngine{}, engines...)}
		if err = value.Validate(); err != nil {
			return err
		}
		data, err := body(value)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE hub_local_engines SET revision=?,data=? WHERE id=1 AND revision=?`, value.Revision, data, expected)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(err, hub.ErrLocalEnginesConflict)
		}
		return nil
	})
	if err != nil {
		return hub.LocalEngines{}, err
	}
	return value, nil
}

var _ hub.LocalEnginesStore = (*Store)(nil)
