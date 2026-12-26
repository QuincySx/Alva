package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

func companionExperienceSchema(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS hub_companion_experience(
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			id TEXT NOT NULL UNIQUE,
			owner TEXT NOT NULL,
			scope TEXT NOT NULL CHECK(scope IN ('companion','shared')),
			companion_id TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL CHECK(kind IN ('experience','summary','spec')),
			status TEXT NOT NULL CHECK(status IN ('draft','confirmed','archived')),
			group_allowed INTEGER NOT NULL DEFAULT 0 CHECK(group_allowed IN (0,1)),
			title TEXT NOT NULL CHECK(length(CAST(title AS BLOB)) BETWEEN 1 AND 256),
			content TEXT NOT NULL CHECK(length(CAST(content AS BLOB)) BETWEEN 1 AND 8192),
			revision INTEGER NOT NULL CHECK(revision >= 1),
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL,
			confirmed_at INTEGER NOT NULL DEFAULT 0,
			CHECK((scope = 'companion' AND companion_id <> '' AND kind IN ('experience','summary')) OR (scope = 'shared' AND companion_id = '' AND kind = 'spec'))
		)`,
		`CREATE INDEX IF NOT EXISTS hub_companion_experience_lookup ON hub_companion_experience(owner, scope, companion_id, status, seq DESC)`,
		`CREATE TABLE IF NOT EXISTS hub_companion_group_shared_links(
			owner TEXT NOT NULL,
			group_id TEXT NOT NULL,
			item_id TEXT NOT NULL,
			created INTEGER NOT NULL,
			PRIMARY KEY(owner, group_id, item_id),
			FOREIGN KEY(item_id) REFERENCES hub_companion_experience(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS hub_companion_group_shared_links_group ON hub_companion_group_shared_links(owner, group_id)`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func scanCompanionExperience(sc companionKnowledgeScanner) (hub.CompanionExperienceItem, error) {
	var it hub.CompanionExperienceItem
	var scope, kind, status string
	var groupAllowed int
	if err := sc.Scan(
		&it.ID, &it.OwnerID, &scope, &it.CompanionID, &kind, &status, &groupAllowed,
		&it.Title, &it.Content, &it.Revision, &it.CreatedAt, &it.UpdatedAt, &it.ConfirmedAt,
	); err != nil {
		return it, err
	}
	it.Scope = hub.CompanionExperienceScope(scope)
	it.Kind = hub.CompanionExperienceKind(kind)
	it.Status = hub.CompanionExperienceStatus(status)
	it.GroupAllowed = groupAllowed == 1
	return it, nil
}

const selectCompanionExpCols = `id,owner,scope,companion_id,kind,status,group_allowed,title,content,revision,created,updated,confirmed_at`

func (s *Store) SaveCompanionExperience(ctx context.Context, item hub.CompanionExperienceItem) (result hub.CompanionExperienceItem, err error) {
	defer func() { err = normalizeStoreError(err) }()
	item.Title = strings.TrimSpace(item.Title)
	item.Content = strings.TrimSpace(item.Content)
	if item.Scope == "" {
		item.Scope = hub.CompanionScopePersonal
	}
	if item.Kind == "" {
		if item.Scope == hub.CompanionScopeShared {
			item.Kind = hub.CompanionKindSpec
		} else {
			item.Kind = hub.CompanionKindExperience
		}
	}
	if err = item.Validate(); err != nil {
		return result, err
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		ts := now()
		if item.ID == "" {
			var count int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_companion_experience WHERE owner=? AND scope=? AND companion_id=? AND status<>'archived'`, item.OwnerID, string(item.Scope), item.CompanionID).Scan(&count); err != nil {
				return err
			}
			if count >= hub.MaxCompanionExpPerScope {
				return errors.New("experience item budget reached (200 active items per scope)")
			}
			id, err := hub.NewID("cexp-")
			if err != nil {
				return err
			}
			status := item.Status
			if status == "" {
				status = hub.CompanionExpDraft
			}
			if status != hub.CompanionExpDraft && status != hub.CompanionExpConfirmed {
				return errors.New("new experience item must start as draft or confirmed")
			}
			confirmedAt := int64(0)
			if status == hub.CompanionExpConfirmed {
				confirmedAt = ts
			}
			groupAllowed := 0
			if item.GroupAllowed && item.Scope == hub.CompanionScopePersonal {
				groupAllowed = 1
			}
			item.ID = id
			item.Status = status
			item.Revision = 1
			item.CreatedAt = ts
			item.UpdatedAt = ts
			item.ConfirmedAt = confirmedAt
			item.GroupAllowed = groupAllowed == 1
			_, err = tx.ExecContext(ctx, `INSERT INTO hub_companion_experience(id,owner,scope,companion_id,kind,status,group_allowed,title,content,revision,created,updated,confirmed_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				item.ID, item.OwnerID, string(item.Scope), item.CompanionID, string(item.Kind), string(item.Status), groupAllowed, item.Title, item.Content, item.Revision, item.CreatedAt, item.UpdatedAt, item.ConfirmedAt,
			)
			result = item
			return err
		}
		existing, err := scanCompanionExperience(tx.QueryRowContext(ctx, `SELECT `+selectCompanionExpCols+` FROM hub_companion_experience WHERE id=? AND owner=?`, item.ID, item.OwnerID))
		if errors.Is(err, sql.ErrNoRows) {
			return hub.ErrNotFound
		}
		if err != nil {
			return err
		}
		if item.Revision != 0 && existing.Revision != item.Revision {
			return hub.ErrCompanionConflict
		}
		existing.Title = item.Title
		existing.Content = item.Content
		existing.Kind = item.Kind
		existing.GroupAllowed = item.GroupAllowed && existing.Scope == hub.CompanionScopePersonal
		existing.Revision++
		existing.UpdatedAt = ts
		groupAllowed := 0
		if existing.GroupAllowed {
			groupAllowed = 1
		}
		if _, err = tx.ExecContext(ctx, `UPDATE hub_companion_experience SET kind=?,group_allowed=?,title=?,content=?,revision=?,updated=? WHERE id=? AND owner=?`,
			string(existing.Kind), groupAllowed, existing.Title, existing.Content, existing.Revision, existing.UpdatedAt, existing.ID, existing.OwnerID,
		); err != nil {
			return err
		}
		result = existing
		return nil
	})
	return result, err
}

func (s *Store) ListCompanionExperience(ctx context.Context, owner string, scope hub.CompanionExperienceScope, companionID string, includeArchived bool) (items []hub.CompanionExperienceItem, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if scope == hub.CompanionScopeShared {
		companionID = ""
	}
	query := `SELECT ` + selectCompanionExpCols + ` FROM hub_companion_experience WHERE owner=? AND scope=? AND companion_id=?`
	if !includeArchived {
		query += ` AND status<>'archived'`
	}
	query += ` ORDER BY CASE status WHEN 'confirmed' THEN 0 WHEN 'draft' THEN 1 ELSE 2 END, updated DESC, seq DESC LIMIT 200`
	rows, err := s.list.QueryContext(ctx, query, owner, string(scope), companionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		it, scanErr := scanCompanionExperience(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (s *Store) SetCompanionExperienceStatus(ctx context.Context, owner, id string, expectedRev uint64, status hub.CompanionExperienceStatus) (result hub.CompanionExperienceItem, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if status != hub.CompanionExpDraft && status != hub.CompanionExpConfirmed && status != hub.CompanionExpArchived {
		return result, errors.New("invalid experience status")
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		existing, err := scanCompanionExperience(tx.QueryRowContext(ctx, `SELECT `+selectCompanionExpCols+` FROM hub_companion_experience WHERE id=? AND owner=?`, id, owner))
		if errors.Is(err, sql.ErrNoRows) {
			return hub.ErrNotFound
		}
		if err != nil {
			return err
		}
		if expectedRev != 0 && existing.Revision != expectedRev {
			return hub.ErrCompanionConflict
		}
		ts := now()
		existing.Status = status
		existing.Revision++
		existing.UpdatedAt = ts
		if status == hub.CompanionExpConfirmed {
			existing.ConfirmedAt = ts
		}
		_, err = tx.ExecContext(ctx, `UPDATE hub_companion_experience SET status=?,revision=?,updated=?,confirmed_at=? WHERE id=? AND owner=?`,
			string(existing.Status), existing.Revision, existing.UpdatedAt, existing.ConfirmedAt, existing.ID, existing.OwnerID,
		)
		result = existing
		return err
	})
	return result, err
}

func (s *Store) SetCompanionExperienceGroupAllowed(ctx context.Context, owner, id string, expectedRev uint64, allowed bool) (result hub.CompanionExperienceItem, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		existing, err := scanCompanionExperience(tx.QueryRowContext(ctx, `SELECT `+selectCompanionExpCols+` FROM hub_companion_experience WHERE id=? AND owner=?`, id, owner))
		if errors.Is(err, sql.ErrNoRows) {
			return hub.ErrNotFound
		}
		if err != nil {
			return err
		}
		if existing.Scope != hub.CompanionScopePersonal {
			return errors.New("only personal experiences can toggle group_allowed")
		}
		if expectedRev != 0 && existing.Revision != expectedRev {
			return hub.ErrCompanionConflict
		}
		existing.GroupAllowed = allowed
		existing.Revision++
		existing.UpdatedAt = now()
		ga := 0
		if allowed {
			ga = 1
		}
		_, err = tx.ExecContext(ctx, `UPDATE hub_companion_experience SET group_allowed=?,revision=?,updated=? WHERE id=? AND owner=?`,
			ga, existing.Revision, existing.UpdatedAt, existing.ID, existing.OwnerID,
		)
		result = existing
		return err
	})
	return result, err
}

func (s *Store) DeleteCompanionExperience(ctx context.Context, owner, id string, expectedRev uint64) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		existing, err := scanCompanionExperience(tx.QueryRowContext(ctx, `SELECT `+selectCompanionExpCols+` FROM hub_companion_experience WHERE id=? AND owner=?`, id, owner))
		if errors.Is(err, sql.ErrNoRows) {
			return hub.ErrNotFound
		}
		if err != nil {
			return err
		}
		if expectedRev != 0 && existing.Revision != expectedRev {
			return hub.ErrCompanionConflict
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM hub_companion_experience WHERE id=? AND owner=?`, id, owner)
		return err
	})
}

func (s *Store) SetGroupSharedSpecLinked(ctx context.Context, owner, groupID, itemID string, linked bool) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		if !linked {
			_, err = tx.ExecContext(ctx, `DELETE FROM hub_companion_group_shared_links WHERE owner=? AND group_id=? AND item_id=?`, owner, groupID, itemID)
			return err
		}
		var scope string
		if err := tx.QueryRowContext(ctx, `SELECT scope FROM hub_companion_experience WHERE id=? AND owner=? AND status<>'archived'`, itemID, owner).Scan(&scope); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return hub.ErrNotFound
			}
			return err
		}
		if scope != string(hub.CompanionScopeShared) {
			return errors.New("only shared specs can be mounted onto a group")
		}
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO hub_companion_group_shared_links(owner,group_id,item_id,created) VALUES(?,?,?,?)`, owner, groupID, itemID, now())
		return err
	})
}

func (s *Store) ListGroupSharedSpecIDs(ctx context.Context, owner, groupID string) (ids []string, err error) {
	defer func() { err = normalizeStoreError(err) }()
	rows, err := s.list.QueryContext(ctx, `SELECT item_id FROM hub_companion_group_shared_links WHERE owner=? AND group_id=? ORDER BY created, item_id LIMIT 64`, owner, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
