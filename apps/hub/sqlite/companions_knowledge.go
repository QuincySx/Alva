package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

func companionKnowledgeSchema(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS hub_companion_groups_owner_id ON hub_companion_groups(owner, id)`,
		`CREATE TABLE IF NOT EXISTS hub_companion_group_knowledge(
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			id TEXT NOT NULL UNIQUE,
			owner TEXT NOT NULL,
			group_id TEXT NOT NULL,
			revision INTEGER NOT NULL CHECK(revision >= 1),
			status TEXT NOT NULL CHECK(status IN ('candidate','confirmed','stale','archived')),
			title TEXT NOT NULL CHECK(length(CAST(title AS BLOB)) BETWEEN 1 AND 256),
			content TEXT NOT NULL CHECK(length(CAST(content AS BLOB)) <= 16384),
			source_kind TEXT NOT NULL CHECK(source_kind IN ('note','file','message')),
			source_path TEXT NOT NULL DEFAULT '' CHECK(length(CAST(source_path AS BLOB)) <= 1024),
			source_workspace_sha256 TEXT NOT NULL DEFAULT '' CHECK(length(source_workspace_sha256) IN (0,64)),
			source_message_id TEXT REFERENCES hub_companion_messages(id),
			source_scope_revision INTEGER NOT NULL DEFAULT 0,
			source_sha256 TEXT NOT NULL CHECK(length(source_sha256) = 64),
			source_bytes INTEGER NOT NULL CHECK(source_bytes BETWEEN 0 AND 524288),
			stale_reason TEXT NOT NULL DEFAULT '' CHECK(stale_reason IN ('','source_changed','source_missing','source_denied','workspace_changed')),
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL,
			confirmed_at INTEGER NOT NULL DEFAULT 0,
			CHECK((status = 'stale' AND stale_reason <> '') OR (status <> 'stale' AND stale_reason = '')),
			CHECK((status <> 'confirmed') OR confirmed_at > 0),
			CHECK(
				(source_kind = 'note' AND source_path = '' AND source_workspace_sha256 = '' AND source_message_id IS NULL AND source_scope_revision = 0) OR
				(source_kind = 'file' AND source_path <> '' AND length(source_workspace_sha256) = 64 AND source_message_id IS NULL AND source_scope_revision = 0) OR
				(source_kind = 'message' AND source_path = '' AND source_workspace_sha256 = '' AND source_message_id IS NOT NULL AND source_scope_revision > 0)
			),
			FOREIGN KEY(owner, group_id) REFERENCES hub_companion_groups(owner, id) ON DELETE RESTRICT
		)`,
		`CREATE INDEX IF NOT EXISTS hub_companion_group_knowledge_group_seq ON hub_companion_group_knowledge(owner, group_id, seq DESC)`,
		`CREATE INDEX IF NOT EXISTS hub_companion_group_knowledge_status_seq ON hub_companion_group_knowledge(owner, group_id, status, seq DESC)`,
		`CREATE INDEX IF NOT EXISTS hub_companion_group_knowledge_confirmed_retrieval ON hub_companion_group_knowledge(owner, group_id, confirmed_at DESC, id) WHERE status = 'confirmed'`,
		`CREATE UNIQUE INDEX IF NOT EXISTS hub_companion_group_knowledge_live_file ON hub_companion_group_knowledge(owner, group_id, source_workspace_sha256, source_path) WHERE source_kind = 'file' AND status <> 'archived'`,
		`CREATE UNIQUE INDEX IF NOT EXISTS hub_companion_group_knowledge_live_message ON hub_companion_group_knowledge(owner, group_id, source_message_id) WHERE source_kind = 'message' AND status <> 'archived'`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func validateCompanionKnowledgeSchema(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT seq,id,owner,group_id,revision,status,title,content,source_kind,source_path,source_workspace_sha256,source_message_id,source_scope_revision,source_sha256,source_bytes,stale_reason,created,updated,confirmed_at FROM hub_companion_group_knowledge LIMIT 0`)
	if err != nil {
		return err
	}
	return rows.Close()
}

type companionKnowledgeScanner interface {
	Scan(dest ...any) error
}

func scanCompanionKnowledgeItem(sc companionKnowledgeScanner) (uint64, hub.CompanionGroupKnowledgeItem, error) {
	var seq uint64
	var item hub.CompanionGroupKnowledgeItem
	var status, sourceKind string
	var msgID sql.NullString
	if err := sc.Scan(
		&seq,
		&item.ID,
		&item.OwnerID,
		&item.GroupID,
		&item.Revision,
		&status,
		&item.Title,
		&item.Content,
		&sourceKind,
		&item.Source.Path,
		&item.Source.WorkspaceSHA256,
		&msgID,
		&item.Source.ScopeRevision,
		&item.Source.SHA256,
		&item.Source.Bytes,
		&item.StaleReason,
		&item.CreatedAt,
		&item.UpdatedAt,
		&item.ConfirmedAt,
	); err != nil {
		return 0, hub.CompanionGroupKnowledgeItem{}, err
	}
	item.Status = hub.CompanionGroupKnowledgeStatus(status)
	item.Source.Kind = hub.CompanionGroupKnowledgeSourceKind(sourceKind)
	if msgID.Valid {
		item.Source.MessageID = msgID.String
	}
	if err := item.Validate(); err != nil {
		return 0, hub.CompanionGroupKnowledgeItem{}, errors.New("companion knowledge item is corrupt")
	}
	return seq, item, nil
}

const companionKnowledgeSelectCols = `seq,id,owner,group_id,revision,status,title,content,source_kind,source_path,source_workspace_sha256,source_message_id,source_scope_revision,source_sha256,source_bytes,stale_reason,created,updated,confirmed_at`

func companionKnowledgeItemTx(ctx context.Context, q querier, owner, groupID, itemID string) (hub.CompanionGroupKnowledgeItem, error) {
	_, item, err := scanCompanionKnowledgeItem(q.QueryRowContext(ctx,
		`SELECT `+companionKnowledgeSelectCols+` FROM hub_companion_group_knowledge WHERE owner=? AND group_id=? AND id=?`,
		owner, groupID, itemID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return hub.CompanionGroupKnowledgeItem{}, hub.ErrNotFound
	}
	return item, err
}

func markCompanionGroupWorkspaceChangedStale(ctx context.Context, tx *sql.Tx, owner, groupID, newWorkspaceSHA string) error {
	ts := now()
	_, err := tx.ExecContext(ctx, `
		UPDATE hub_companion_group_knowledge
		SET status='stale', stale_reason='workspace_changed', revision=revision+1, updated=?
		WHERE owner=? AND group_id=? AND source_kind='file' AND status IN ('candidate','confirmed','stale')
		  AND source_workspace_sha256 <> ?`,
		ts, owner, groupID, newWorkspaceSHA,
	)
	return err
}

// Record each parallel admission in the same transaction as its Turn.
// The scheduler may disappear before receiving even the first TurnID.
func recordCompanionAdmissionTx(ctx context.Context, tx *sql.Tx, sessionID, branchID, turnID, prompt string, at int64) error {
	c, err := read[hub.CompanionConversation](ctx, tx, `SELECT data FROM hub_companion_conversations WHERE session=?`, sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.GroupID == "" {
		return nil
	}
	var roundID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM hub_companion_rounds WHERE owner=? AND group_id=? AND status='running' LIMIT 1`, c.OwnerID, c.GroupID).Scan(&roundID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	r, err := companionRound(ctx, tx, c.OwnerID, roundID)
	if err != nil {
		return err
	}
	var pending *hub.CompanionAdmission
	for i, a := range r.Parallel {
		if r.Members[a.Slot].SessionID == sessionID {
			pending = &r.Parallel[i]
			break
		}
	}
	knowledge := r.KnowledgeFrozen && len(r.KnowledgeCitations) != 0
	if pending == nil && (!knowledge || r.Stage != "admitting" || r.NextMember >= len(r.Members) || r.Members[r.NextMember].SessionID != sessionID) {
		return nil
	}
	sum := sha256.Sum256([]byte(prompt))
	promptSHA := hex.EncodeToString(sum[:])
	if pending != nil {
		if pending.TurnID != "" || pending.BranchID != branchID || pending.PromptSHA256 != promptSHA {
			return hub.ErrCompanionConflict
		}
		pending.TurnID = turnID
		if !knowledge {
			return writeCompanionRound(ctx, tx, r)
		}
	} else if promptSHA != r.PendingPromptSHA256 {
		return nil
	}
	for _, existing := range r.KnowledgeDeliveries {
		if existing.CompanionID == c.CompanionID && existing.SessionID == sessionID && existing.TurnID == turnID {
			return nil
		}
	}
	r.KnowledgeDeliveries = append(r.KnowledgeDeliveries, hub.CompanionGroupKnowledgeDelivery{
		CompanionID:  c.CompanionID,
		SessionID:    sessionID,
		TurnID:       turnID,
		PromptSHA256: promptSHA,
		DeliveredAt:  at,
	})
	return writeCompanionRound(ctx, tx, r)
}

type companionKnowledgeCursor struct {
	Owner    string `json:"owner"`
	Group    string `json:"group"`
	Status   string `json:"status,omitempty"`
	Search   string `json:"search,omitempty"`
	Sequence uint64 `json:"sequence"`
}

func encodeCompanionKnowledgeCursor(c companionKnowledgeCursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Store) CompanionKnowledgePage(ctx context.Context, owner, groupID string, query hub.CompanionGroupKnowledgeQuery) (out hub.CompanionGroupKnowledgePage, err error) {
	defer func() { err = normalizeStoreError(err) }()
	limit := query.Limit
	if limit == 0 {
		limit = hub.DefaultCompanionKnowledgePageLimit
	}
	if limit < 1 || limit > hub.MaxCompanionKnowledgePageLimit || len(query.Before) > 2048 || len(query.Search) > 256 {
		return out, errors.New("invalid companion knowledge page query")
	}
	if query.Status != "" && !hub.ValidCompanionKnowledgeStatus(query.Status) {
		return out, errors.New("invalid companion knowledge status filter")
	}
	if _, err := companionGroup(ctx, s.db, owner, groupID); err != nil {
		return out, err
	}
	search := strings.ToLower(strings.TrimSpace(query.Search))
	var beforeSeq uint64
	if query.Before != "" {
		b, decErr := base64.RawURLEncoding.DecodeString(query.Before)
		var cur companionKnowledgeCursor
		if decErr != nil || json.Unmarshal(b, &cur) != nil || cur.Owner != owner || cur.Group != groupID || cur.Status != string(query.Status) || cur.Search != search || cur.Sequence == 0 {
			return out, errors.New("invalid or foreign companion knowledge cursor")
		}
		beforeSeq = cur.Sequence
	}

	var rows *sql.Rows
	if search == "" {
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+companionKnowledgeSelectCols+` FROM hub_companion_group_knowledge
			 WHERE owner=? AND group_id=? AND (?='' OR status=?) AND (?=0 OR seq<?)
			 ORDER BY seq DESC LIMIT ?`,
			owner, groupID, string(query.Status), string(query.Status), beforeSeq, beforeSeq, limit+1,
		)
	} else {
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+companionKnowledgeSelectCols+` FROM hub_companion_group_knowledge
			 WHERE owner=? AND group_id=? AND (?='' OR status=?) AND (?=0 OR seq<?)
			 ORDER BY seq DESC`,
			owner, groupID, string(query.Status), string(query.Status), beforeSeq, beforeSeq,
		)
	}
	if err != nil {
		return out, err
	}
	defer rows.Close()

	var lastSeq uint64
	for rows.Next() {
		seq, item, scanErr := scanCompanionKnowledgeItem(rows)
		if scanErr != nil {
			return out, scanErr
		}
		if search != "" {
			if !strings.Contains(strings.ToLower(item.Title), search) &&
				!strings.Contains(strings.ToLower(item.Content), search) &&
				!strings.Contains(strings.ToLower(item.Source.Path), search) {
				continue
			}
		}
		if len(out.Items) == limit {
			out.HasMore = true
			break
		}
		out.Items = append(out.Items, item)
		lastSeq = seq
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if out.HasMore && lastSeq > 0 {
		out.NextBefore = encodeCompanionKnowledgeCursor(companionKnowledgeCursor{
			Owner:    owner,
			Group:    groupID,
			Status:   string(query.Status),
			Search:   search,
			Sequence: lastSeq,
		})
	}
	return out, nil
}

func (s *Store) CompanionKnowledgeItem(ctx context.Context, owner, groupID, itemID string) (out hub.CompanionGroupKnowledgeItem, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if _, err := companionGroup(ctx, s.db, owner, groupID); err != nil {
		return out, err
	}
	return companionKnowledgeItemTx(ctx, s.db, owner, groupID, itemID)
}

func (s *Store) CompanionKnowledgeForRound(ctx context.Context, owner, groupID string, limit int) (out []hub.CompanionGroupKnowledgeItem, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if limit <= 0 || limit > hub.MaxCompanionKnowledgeForRound {
		limit = hub.MaxCompanionKnowledgeForRound
	}
	if _, err := companionGroup(ctx, s.db, owner, groupID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+companionKnowledgeSelectCols+` FROM hub_companion_group_knowledge
		 WHERE owner=? AND group_id=? AND status='confirmed'
		 ORDER BY confirmed_at DESC, id ASC LIMIT ?`,
		owner, groupID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		_, item, scanErr := scanCompanionKnowledgeItem(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) CompanionKnowledgeSourceMessage(ctx context.Context, owner, groupID string, scopeRevision uint64, messageID string) (out hub.CompanionMessage, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if _, err := companionGroup(ctx, s.db, owner, groupID); err != nil {
		return out, err
	}
	m, err := read[hub.CompanionMessage](ctx, s.db,
		`SELECT data FROM hub_companion_messages WHERE owner=? AND group_id=? AND scope_revision=? AND id=?`,
		owner, groupID, scopeRevision, messageID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return out, hub.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if m.ID != messageID || m.GroupID != groupID || m.GroupRevision != scopeRevision {
		return out, errors.New("companion source message is corrupt")
	}
	return m, nil
}

func (s *Store) SaveCompanionKnowledge(ctx context.Context, item hub.CompanionGroupKnowledgeItem, expectedGroupRev, expectedItemRev uint64) (out hub.CompanionGroupKnowledgeItem, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if err = item.Validate(); err != nil {
		return out, err
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		g, e := companionGroup(ctx, tx, item.OwnerID, item.GroupID)
		if e != nil {
			return e
		}
		if g.Deleted {
			return hub.ErrCompanionDisabled
		}
		if g.Revision != expectedGroupRev {
			return hub.ErrCompanionConflict
		}
		var activeRounds int
		if e = tx.QueryRowContext(ctx,
			`SELECT count(*) FROM hub_companion_rounds WHERE group_id=? AND status IN ('running','waiting','interrupted','unknown')`,
			item.GroupID,
		).Scan(&activeRounds); e != nil {
			return e
		}
		if activeRounds > 0 {
			return hub.ErrSessionBusy
		}

		ts := now()
		var msgID sql.NullString
		if item.Source.MessageID != "" {
			msgID = sql.NullString{String: item.Source.MessageID, Valid: true}
		}

		if expectedItemRev == 0 {
			if item.ID != "" {
				return hub.ErrCompanionConflict
			}
			if item.Status != hub.CompanionKnowledgeArchived {
				var activeCount int
				if e = tx.QueryRowContext(ctx,
					`SELECT count(*) FROM hub_companion_group_knowledge WHERE owner=? AND group_id=? AND status<>'archived'`,
					item.OwnerID, item.GroupID,
				).Scan(&activeCount); e != nil {
					return e
				}
				if activeCount >= hub.MaxCompanionKnowledgeActive {
					return errors.New("group knowledge active item budget (512) exhausted")
				}
			}
			if item.Status == hub.CompanionKnowledgeCandidate {
				var candCount int
				if e = tx.QueryRowContext(ctx,
					`SELECT count(*) FROM hub_companion_group_knowledge WHERE owner=? AND group_id=? AND status='candidate'`,
					item.OwnerID, item.GroupID,
				).Scan(&candCount); e != nil {
					return e
				}
				if candCount >= hub.MaxCompanionKnowledgeCandidates {
					return errors.New("group knowledge candidate budget (64) exhausted")
				}
			}
			item.ID, e = hub.NewID("knowledge-")
			if e != nil {
				return e
			}
			item.Revision = 1
			item.CreatedAt = ts
			item.UpdatedAt = ts
			if item.Status == hub.CompanionKnowledgeConfirmed {
				item.ConfirmedAt = ts
			} else {
				item.ConfirmedAt = 0
			}
			_, e = tx.ExecContext(ctx, `
				INSERT INTO hub_companion_group_knowledge(
					id,owner,group_id,revision,status,title,content,
					source_kind,source_path,source_workspace_sha256,source_message_id,source_scope_revision,
					source_sha256,source_bytes,stale_reason,created,updated,confirmed_at
				) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				item.ID, item.OwnerID, item.GroupID, item.Revision, string(item.Status), item.Title, item.Content,
				string(item.Source.Kind), item.Source.Path, item.Source.WorkspaceSHA256, msgID, item.Source.ScopeRevision,
				item.Source.SHA256, item.Source.Bytes, item.StaleReason, item.CreatedAt, item.UpdatedAt, item.ConfirmedAt,
			)
			if e != nil {
				return e
			}
			out = item
			return nil
		}

		// Update existing item with optimistic CAS.
		if item.ID == "" {
			return hub.ErrCompanionConflict
		}
		old, e := companionKnowledgeItemTx(ctx, tx, item.OwnerID, item.GroupID, item.ID)
		if e != nil {
			return e
		}
		if old.Revision != expectedItemRev {
			return hub.ErrCompanionConflict
		}
		if old.Status == hub.CompanionKnowledgeArchived && item.Status != hub.CompanionKnowledgeArchived {
			var activeCount int
			if e = tx.QueryRowContext(ctx,
				`SELECT count(*) FROM hub_companion_group_knowledge WHERE owner=? AND group_id=? AND status<>'archived'`,
				item.OwnerID, item.GroupID,
			).Scan(&activeCount); e != nil {
				return e
			}
			if activeCount >= hub.MaxCompanionKnowledgeActive {
				return errors.New("group knowledge active item budget (512) exhausted")
			}
		}
		if old.Status != hub.CompanionKnowledgeCandidate && item.Status == hub.CompanionKnowledgeCandidate {
			var candCount int
			if e = tx.QueryRowContext(ctx,
				`SELECT count(*) FROM hub_companion_group_knowledge WHERE owner=? AND group_id=? AND status='candidate'`,
				item.OwnerID, item.GroupID,
			).Scan(&candCount); e != nil {
				return e
			}
			if candCount >= hub.MaxCompanionKnowledgeCandidates {
				return errors.New("group knowledge candidate budget (64) exhausted")
			}
		}

		item.Revision = expectedItemRev + 1
		item.CreatedAt = old.CreatedAt
		item.UpdatedAt = ts
		if item.Status == hub.CompanionKnowledgeConfirmed {
			if old.ConfirmedAt > 0 {
				item.ConfirmedAt = old.ConfirmedAt
			} else {
				item.ConfirmedAt = ts
			}
		} else {
			item.ConfirmedAt = old.ConfirmedAt
		}
		res, e := tx.ExecContext(ctx, `
			UPDATE hub_companion_group_knowledge
			SET revision=?,status=?,title=?,content=?,
			    source_kind=?,source_path=?,source_workspace_sha256=?,source_message_id=?,source_scope_revision=?,
			    source_sha256=?,source_bytes=?,stale_reason=?,updated=?,confirmed_at=?
			WHERE owner=? AND group_id=? AND id=? AND revision=?`,
			item.Revision, string(item.Status), item.Title, item.Content,
			string(item.Source.Kind), item.Source.Path, item.Source.WorkspaceSHA256, msgID, item.Source.ScopeRevision,
			item.Source.SHA256, item.Source.Bytes, item.StaleReason, item.UpdatedAt, item.ConfirmedAt,
			item.OwnerID, item.GroupID, item.ID, expectedItemRev,
		)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return hub.ErrCompanionConflict
		}
		out = item
		return nil
	})
	return out, err
}

func (s *Store) DeleteCompanionKnowledge(ctx context.Context, owner, groupID, itemID string, expectedGroupRev, expectedItemRev uint64) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	if expectedItemRev == 0 || itemID == "" {
		return hub.ErrCompanionConflict
	}
	return s.transaction(ctx, func(tx *sql.Tx) error {
		g, e := companionGroup(ctx, tx, owner, groupID)
		if e != nil {
			return e
		}
		if g.Deleted {
			return hub.ErrCompanionDisabled
		}
		if g.Revision != expectedGroupRev {
			return hub.ErrCompanionConflict
		}
		var activeRounds int
		if e = tx.QueryRowContext(ctx,
			`SELECT count(*) FROM hub_companion_rounds WHERE group_id=? AND status IN ('running','waiting','interrupted','unknown')`,
			groupID,
		).Scan(&activeRounds); e != nil {
			return e
		}
		if activeRounds > 0 {
			return hub.ErrSessionBusy
		}
		old, e := companionKnowledgeItemTx(ctx, tx, owner, groupID, itemID)
		if e != nil {
			return e
		}
		if old.Revision != expectedItemRev {
			return hub.ErrCompanionConflict
		}
		res, e := tx.ExecContext(ctx,
			`DELETE FROM hub_companion_group_knowledge WHERE owner=? AND group_id=? AND id=? AND revision=?`,
			owner, groupID, itemID, expectedItemRev,
		)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return hub.ErrCompanionConflict
		}
		return nil
	})
}

// MarkCompanionKnowledgeStale is a dedicated system-only transition allowed even
// while a group round is active; it cannot confirm items or alter title/content/source.
func (s *Store) MarkCompanionKnowledgeStale(ctx context.Context, owner, groupID, itemID string, expectedItemRev uint64, reason string) (out hub.CompanionGroupKnowledgeItem, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if expectedItemRev == 0 || itemID == "" || !hub.ValidCompanionKnowledgeStaleReason(reason) {
		return out, errors.New("invalid stale knowledge transition")
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		old, e := companionKnowledgeItemTx(ctx, tx, owner, groupID, itemID)
		if e != nil {
			return e
		}
		if old.Revision != expectedItemRev {
			return hub.ErrCompanionConflict
		}
		if old.Status == hub.CompanionKnowledgeArchived {
			return hub.ErrCompanionConflict
		}
		ts := now()
		next := old
		next.Status = hub.CompanionKnowledgeStale
		next.StaleReason = reason
		next.Revision = expectedItemRev + 1
		next.UpdatedAt = ts
		res, e := tx.ExecContext(ctx, `
			UPDATE hub_companion_group_knowledge
			SET status='stale', stale_reason=?, revision=?, updated=?
			WHERE owner=? AND group_id=? AND id=? AND revision=?`,
			reason, next.Revision, ts, owner, groupID, itemID, expectedItemRev,
		)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return hub.ErrCompanionConflict
		}
		out = next
		return nil
	})
	return out, err
}
