package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

type txRunner func(context.Context, func(*sql.Tx) error) error

// pluginsSchema idempotently creates the installed plugin registry and
// fingerprint-bound execution approval tables without bumping user_version.
func pluginsSchema(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS hub_installed_plugins(
			id TEXT PRIMARY KEY,
			version TEXT NOT NULL,
			bundle_sha256 TEXT NOT NULL,
			binary_sha256 TEXT NOT NULL,
			enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
			revision INTEGER NOT NULL CHECK(revision>0),
			installed_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			data BLOB NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS hub_plugin_approvals(
			plugin_id TEXT NOT NULL,
			workspace TEXT NOT NULL,
			bundle_sha256 TEXT NOT NULL,
			binary_sha256 TEXT NOT NULL,
			approved_at INTEGER NOT NULL,
			PRIMARY KEY(plugin_id, workspace)
		)`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func installedPluginTx(ctx context.Context, q querier, id string) (hub.InstalledPlugin, error) {
	if !hub.ValidPluginID(id) {
		return hub.InstalledPlugin{}, hub.ErrPluginNotFound
	}
	p, err := read[hub.InstalledPlugin](ctx, q, `SELECT data FROM hub_installed_plugins WHERE id=?`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return hub.InstalledPlugin{}, hub.ErrPluginNotFound
	}
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	var revision uint64
	var enabled int
	if err := q.QueryRowContext(ctx, `SELECT revision, enabled FROM hub_installed_plugins WHERE id=?`, id).Scan(&revision, &enabled); err != nil {
		return hub.InstalledPlugin{}, err
	}
	if p.ID != id || p.Revision != revision || revision == 0 || p.Enabled != (enabled == 1) || p.Validate() != nil {
		return hub.InstalledPlugin{}, errors.New("installed plugin record is corrupt")
	}
	return p, nil
}

func listPlugins(ctx context.Context, runTx txRunner) (list []hub.InstalledPlugin, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = runTx(ctx, func(tx *sql.Tx) error {
		if err := pluginsSchema(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id FROM hub_installed_plugins ORDER BY id ASC`)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		list = make([]hub.InstalledPlugin, 0, len(ids))
		for _, id := range ids {
			item, err := installedPluginTx(ctx, tx, id)
			if err != nil {
				return err
			}
			list = append(list, item)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}

func getInstalledPlugin(ctx context.Context, runTx txRunner, id string) (value hub.InstalledPlugin, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = runTx(ctx, func(tx *sql.Tx) error {
		if err := pluginsSchema(ctx, tx); err != nil {
			return err
		}
		value, err = installedPluginTx(ctx, tx, id)
		return err
	})
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	return value, nil
}

func commitPluginGeneration(ctx context.Context, runTx txRunner, expectedRevision uint64, plugin hub.InstalledPlugin, revokeApprovals bool, grant *hub.PluginApproval) (value hub.InstalledPlugin, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if err = plugin.Validate(); err != nil {
		return hub.InstalledPlugin{}, err
	}
	if grant != nil {
		if grant.PluginID != plugin.ID || !hub.ValidSHA256(grant.BundleSHA256) || (grant.BinarySHA256 != "" && !hub.ValidSHA256(grant.BinarySHA256)) {
			return hub.InstalledPlugin{}, hub.ErrInvalidPluginManifest
		}
	}
	err = runTx(ctx, func(tx *sql.Tx) error {
		if err := pluginsSchema(ctx, tx); err != nil {
			return err
		}
		existing, e := installedPluginTx(ctx, tx, plugin.ID)
		ts := time.Now().UTC()
		value = plugin
		if errors.Is(e, hub.ErrPluginNotFound) {
			if expectedRevision != 0 {
				return hub.ErrPluginConflict
			}
			value.Revision = 1
			if value.InstalledAt.IsZero() {
				value.InstalledAt = ts
			}
			value.UpdatedAt = ts
		} else if e != nil {
			return e
		} else {
			if existing.Revision != expectedRevision || expectedRevision >= 1<<63-1 {
				return hub.ErrPluginConflict
			}
			value.Revision = expectedRevision + 1
			value.InstalledAt = existing.InstalledAt
			value.UpdatedAt = ts
		}
		data, e := body(value)
		if e != nil {
			return e
		}
		enabledInt := 0
		if value.Enabled {
			enabledInt = 1
		}
		if expectedRevision == 0 {
			if _, e = tx.ExecContext(ctx,
				`INSERT INTO hub_installed_plugins(id,version,bundle_sha256,binary_sha256,enabled,revision,installed_at,updated_at,data) VALUES(?,?,?,?,?,?,?,?,?)`,
				value.ID, value.Version, value.BundleSHA256, value.BinarySHA256, enabledInt, value.Revision,
				value.InstalledAt.UnixMilli(), value.UpdatedAt.UnixMilli(), data,
			); e != nil {
				return e
			}
		} else {
			res, e := tx.ExecContext(ctx,
				`UPDATE hub_installed_plugins SET version=?,bundle_sha256=?,binary_sha256=?,enabled=?,revision=?,updated_at=?,data=? WHERE id=? AND revision=?`,
				value.Version, value.BundleSHA256, value.BinarySHA256, enabledInt, value.Revision,
				value.UpdatedAt.UnixMilli(), data, value.ID, expectedRevision,
			)
			if e != nil {
				return e
			}
			if n, e := res.RowsAffected(); e != nil || n != 1 {
				return errors.Join(e, hub.ErrPluginConflict)
			}
		}
		if revokeApprovals {
			if _, e := tx.ExecContext(ctx, `DELETE FROM hub_plugin_approvals WHERE plugin_id=?`, value.ID); e != nil {
				return e
			}
		}
		if grant != nil {
			grantTS := grant.ApprovedAt
			if grantTS.IsZero() {
				grantTS = ts
			}
			if _, e := tx.ExecContext(ctx,
				`INSERT INTO hub_plugin_approvals(plugin_id,workspace,bundle_sha256,binary_sha256,approved_at) VALUES(?,?,?,?,?)
				 ON CONFLICT(plugin_id, workspace) DO UPDATE SET bundle_sha256=excluded.bundle_sha256, binary_sha256=excluded.binary_sha256, approved_at=excluded.approved_at`,
				grant.PluginID, strings.TrimSpace(grant.Workspace), grant.BundleSHA256, grant.BinarySHA256, grantTS.UnixMilli(),
			); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	return value, nil
}

func setPluginEnabled(ctx context.Context, runTx txRunner, id string, expectedRevision uint64, enabled bool) (value hub.InstalledPlugin, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = runTx(ctx, func(tx *sql.Tx) error {
		if err := pluginsSchema(ctx, tx); err != nil {
			return err
		}
		current, e := installedPluginTx(ctx, tx, id)
		if e != nil {
			return e
		}
		if current.Revision != expectedRevision || expectedRevision >= 1<<63-1 {
			return hub.ErrPluginConflict
		}
		value = current
		value.Enabled = enabled
		value.Revision = expectedRevision + 1
		value.UpdatedAt = time.Now().UTC()
		data, e := body(value)
		if e != nil {
			return e
		}
		enabledInt := 0
		if enabled {
			enabledInt = 1
		}
		res, e := tx.ExecContext(ctx,
			`UPDATE hub_installed_plugins SET enabled=?,revision=?,updated_at=?,data=? WHERE id=? AND revision=?`,
			enabledInt, value.Revision, value.UpdatedAt.UnixMilli(), data, id, expectedRevision,
		)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return errors.Join(e, hub.ErrPluginConflict)
		}
		return nil
	})
	if err != nil {
		return hub.InstalledPlugin{}, err
	}
	return value, nil
}

func deletePlugin(ctx context.Context, runTx txRunner, id string) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return runTx(ctx, func(tx *sql.Tx) error {
		if err := pluginsSchema(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM hub_plugin_approvals WHERE plugin_id=?`, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM hub_installed_plugins WHERE id=?`, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return hub.ErrPluginNotFound
		}
		return nil
	})
}

func listPluginApprovals(ctx context.Context, runTx txRunner, pluginID string) (approvals []hub.PluginApproval, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = runTx(ctx, func(tx *sql.Tx) error {
		if err := pluginsSchema(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT plugin_id, workspace, bundle_sha256, binary_sha256, approved_at FROM hub_plugin_approvals WHERE plugin_id=? ORDER BY workspace ASC`,
			pluginID,
		)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a hub.PluginApproval
			var ms int64
			if err := rows.Scan(&a.PluginID, &a.Workspace, &a.BundleSHA256, &a.BinarySHA256, &ms); err != nil {
				return err
			}
			a.ApprovedAt = time.UnixMilli(ms).UTC()
			approvals = append(approvals, a)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return approvals, nil
}

func savePluginApproval(ctx context.Context, runTx txRunner, approval hub.PluginApproval) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	if !hub.ValidPluginID(approval.PluginID) || !hub.ValidSHA256(approval.BundleSHA256) {
		return hub.ErrInvalidPluginManifest
	}
	if approval.BinarySHA256 != "" && !hub.ValidSHA256(approval.BinarySHA256) {
		return hub.ErrInvalidPluginManifest
	}
	return runTx(ctx, func(tx *sql.Tx) error {
		if err := pluginsSchema(ctx, tx); err != nil {
			return err
		}
		if _, err := installedPluginTx(ctx, tx, approval.PluginID); err != nil {
			return err
		}
		ts := approval.ApprovedAt
		if ts.IsZero() {
			ts = time.Now().UTC()
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO hub_plugin_approvals(plugin_id,workspace,bundle_sha256,binary_sha256,approved_at) VALUES(?,?,?,?,?)
			 ON CONFLICT(plugin_id, workspace) DO UPDATE SET bundle_sha256=excluded.bundle_sha256, binary_sha256=excluded.binary_sha256, approved_at=excluded.approved_at`,
			approval.PluginID, strings.TrimSpace(approval.Workspace), approval.BundleSHA256, approval.BinarySHA256, ts.UnixMilli(),
		)
		return err
	})
}

func revokePluginApprovals(ctx context.Context, runTx txRunner, pluginID string) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return runTx(ctx, func(tx *sql.Tx) error {
		if err := pluginsSchema(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM hub_plugin_approvals WHERE plugin_id=?`, pluginID)
		return err
	})
}

func (s *Store) ListPlugins(ctx context.Context) ([]hub.InstalledPlugin, error) {
	return listPlugins(ctx, s.transaction)
}

func (s *Store) InstalledPlugin(ctx context.Context, id string) (hub.InstalledPlugin, error) {
	return getInstalledPlugin(ctx, s.transaction, id)
}

func (s *Store) UpsertPlugin(ctx context.Context, expectedRevision uint64, plugin hub.InstalledPlugin) (hub.InstalledPlugin, error) {
	return commitPluginGeneration(ctx, s.transaction, expectedRevision, plugin, false, nil)
}

// CommitPluginGeneration atomically switches the active plugin generation (with
// optimistic CAS on revision), optionally revokes prior approvals, and optionally
// records a new fingerprint-bound approval inside a single SQLite transaction.
func (s *Store) CommitPluginGeneration(ctx context.Context, expectedRevision uint64, plugin hub.InstalledPlugin, revokeApprovals bool, grant *hub.PluginApproval) (hub.InstalledPlugin, error) {
	return commitPluginGeneration(ctx, s.transaction, expectedRevision, plugin, revokeApprovals, grant)
}

func (s *Store) SetPluginEnabled(ctx context.Context, id string, expectedRevision uint64, enabled bool) (hub.InstalledPlugin, error) {
	return setPluginEnabled(ctx, s.transaction, id, expectedRevision, enabled)
}

func (s *Store) DeletePlugin(ctx context.Context, id string) error {
	return deletePlugin(ctx, s.transaction, id)
}

func (s *Store) ListPluginApprovals(ctx context.Context, pluginID string) ([]hub.PluginApproval, error) {
	return listPluginApprovals(ctx, s.transaction, pluginID)
}

func (s *Store) SavePluginApproval(ctx context.Context, approval hub.PluginApproval) error {
	return savePluginApproval(ctx, s.transaction, approval)
}

func (s *Store) RevokePluginApprovals(ctx context.Context, pluginID string) error {
	return revokePluginApprovals(ctx, s.transaction, pluginID)
}

var _ hub.PluginStore = (*Store)(nil)
