package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"math"

	"github.com/QuincySx/Alva/apps/hub"
)

const commandSchema = `CREATE TABLE IF NOT EXISTS hub_remote_commands(
 scope BLOB NOT NULL CHECK(length(scope)=16),
 client BLOB NOT NULL CHECK(length(client)=16),
 seq INTEGER NOT NULL CHECK(seq BETWEEN 1 AND 4294967295),
 digest BLOB NOT NULL CHECK(length(digest)=32),
 ok INTEGER CHECK(ok IN (0,1)),
 PRIMARY KEY(scope,client)) WITHOUT ROWID`

func lastRemoteCommandDB(ctx context.Context, db *sql.DB, k hub.RemoteCommandKey) (hub.RemoteCommand, error) {
	var r hub.RemoteCommand
	var digest []byte
	var ok sql.NullBool
	err := db.QueryRowContext(ctx, `SELECT seq,digest,ok FROM hub_remote_commands WHERE scope=? AND client=?`, k.Scope[:], k.Client[:]).Scan(&r.Seq, &digest, &ok)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, normalizeStoreError(err)
	}
	if len(digest) != 32 || r.Seq == 0 || r.Seq > math.MaxUint32 {
		return r, errors.New("invalid remote command record")
	}
	copy(r.Digest[:], digest)
	r.Finished, r.OK = ok.Valid, ok.Bool
	return r, nil
}

func claimRemoteCommandDB(ctx context.Context, db *sql.DB, k hub.RemoteCommandKey, r hub.RemoteCommand) (bool, error) {
	if r.Seq == 0 || r.Seq > math.MaxUint32 {
		return false, errors.New("invalid remote command sequence")
	}
	// Keep the highest sequence even on crash. Bound new identities without
	// evicting any writer that could later replay an accepted command.
	var result sql.Result
	var err error
	if r.Seq == 1 {
		result, err = db.ExecContext(ctx, `INSERT INTO hub_remote_commands(scope,client,seq,digest)
 SELECT ?,?,1,? WHERE (SELECT count(*) FROM hub_remote_commands WHERE scope=?)<4096
 ON CONFLICT(scope,client) DO NOTHING`, k.Scope[:], k.Client[:], r.Digest[:], k.Scope[:])
	} else {
		result, err = db.ExecContext(ctx, `UPDATE hub_remote_commands SET seq=?,digest=?,ok=NULL WHERE scope=? AND client=? AND seq=?`, r.Seq, r.Digest[:], k.Scope[:], k.Client[:], r.Seq-1)
	}
	if err != nil {
		return false, normalizeStoreError(err)
	}
	n, err := result.RowsAffected()
	return n == 1, normalizeStoreError(err)
}

func finishRemoteCommandDB(ctx context.Context, db *sql.DB, k hub.RemoteCommandKey, r hub.RemoteCommand) error {
	res, err := db.ExecContext(ctx, `UPDATE hub_remote_commands SET ok=? WHERE scope=? AND client=? AND seq=? AND digest=? AND ok IS NULL`, r.OK, k.Scope[:], k.Client[:], r.Seq, r.Digest[:])
	if err != nil {
		return normalizeStoreError(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return normalizeStoreError(err)
	}
	if n != 1 {
		return errors.New("remote command claim lost")
	}
	return nil
}

func (s *Store) LastRemoteCommand(ctx context.Context, k hub.RemoteCommandKey) (hub.RemoteCommand, error) {
	return lastRemoteCommandDB(ctx, s.db, k)
}

func (s *Store) ClaimRemoteCommand(ctx context.Context, k hub.RemoteCommandKey, r hub.RemoteCommand) (bool, error) {
	return claimRemoteCommandDB(ctx, s.db, k, r)
}

func (s *Store) FinishRemoteCommand(ctx context.Context, k hub.RemoteCommandKey, r hub.RemoteCommand) error {
	return finishRemoteCommandDB(ctx, s.db, k, r)
}

var _ hub.RemoteCommandStore = (*Store)(nil)
