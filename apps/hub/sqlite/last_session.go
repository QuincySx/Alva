// INPUT: Shared hub last-session location bound and the private product SQLite transaction helpers.
// OUTPUT: Durable single last-shown session location (LastSession/SetLastSession).
// POS: [L7 SQLite adapter] A view location only; stores one ID, never selects, resumes or validates execution.
package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

// lastSessionSchema idempotently adds the location row without a version
// bump, like hub_local_engines: older binaries ignore the table and every
// existing schema step and downgrade path stays the same.
func lastSessionSchema(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS hub_last_session(id INTEGER PRIMARY KEY CHECK(id=1),session TEXT NOT NULL)`)
	return err
}

// LastSession returns the stored location; none recorded yet is empty.
func (s *Store) LastSession(ctx context.Context) (value string, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		e := tx.QueryRowContext(ctx, `SELECT session FROM hub_last_session WHERE id=1`).Scan(&value)
		if errors.Is(e, sql.ErrNoRows) {
			value = ""
			return nil
		}
		if e == nil && !hub.ValidLastSession(value) {
			return errors.New("last session location is corrupt")
		}
		return e
	})
	return value, err
}

// SetLastSession replaces the location. The ID is not checked against
// sessions: a reader treats a session that is gone as no location.
func (s *Store) SetLastSession(ctx context.Context, id string) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	if !hub.ValidLastSession(id) {
		return errors.New("last session location must be a bounded session ID")
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `INSERT INTO hub_last_session(id,session) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET session=excluded.session`, id)
		return e
	})
}
