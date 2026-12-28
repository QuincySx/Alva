package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

func botTriggersSchema(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS hub_bot_triggers(
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			id TEXT NOT NULL UNIQUE,
			owner TEXT NOT NULL,
			kind TEXT NOT NULL CHECK(kind IN ('schedule','webhook')),
			target_kind TEXT NOT NULL CHECK(target_kind IN ('companion','group')),
			target_id TEXT NOT NULL,
			title TEXT NOT NULL CHECK(length(CAST(title AS BLOB)) BETWEEN 1 AND 120),
			prompt TEXT NOT NULL CHECK(length(CAST(prompt AS BLOB)) BETWEEN 1 AND 16384),
			interval_minutes INTEGER NOT NULL DEFAULT 0,
			secret_hint TEXT NOT NULL DEFAULT '',
			secret_sha256 TEXT NOT NULL DEFAULT '',
			auth_fingerprint TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
			revision INTEGER NOT NULL CHECK(revision >= 1),
			next_run_at INTEGER NOT NULL DEFAULT 0,
			last_run_at INTEGER NOT NULL DEFAULT 0,
			last_status TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS hub_bot_triggers_owner ON hub_bot_triggers(owner, seq DESC)`,
		`CREATE INDEX IF NOT EXISTS hub_bot_triggers_due ON hub_bot_triggers(enabled, kind, next_run_at)`,
		`CREATE TABLE IF NOT EXISTS hub_bot_webhook_nonces(
			trigger_id TEXT NOT NULL,
			nonce TEXT NOT NULL,
			expires_at INTEGER NOT NULL,
			PRIMARY KEY(trigger_id, nonce)
		)`,
		`CREATE TABLE IF NOT EXISTS hub_bot_event_rules(
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			id TEXT NOT NULL UNIQUE,
			owner TEXT NOT NULL,
			title TEXT NOT NULL CHECK(length(CAST(title AS BLOB)) BETWEEN 1 AND 120),
			source_kind TEXT NOT NULL CHECK(source_kind IN ('companion','group')),
			source_id TEXT NOT NULL,
			match_status TEXT NOT NULL CHECK(match_status IN ('completed','failed','any')),
			target_kind TEXT NOT NULL CHECK(target_kind IN ('companion','group')),
			target_id TEXT NOT NULL,
			prompt TEXT NOT NULL CHECK(length(CAST(prompt AS BLOB)) BETWEEN 1 AND 16384),
			auth_fingerprint TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
			revision INTEGER NOT NULL CHECK(revision >= 1),
			last_run_at INTEGER NOT NULL DEFAULT 0,
			last_status TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			created INTEGER NOT NULL,
			updated INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS hub_bot_event_rules_source ON hub_bot_event_rules(owner, enabled, source_kind, source_id)`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

const botTriggerCols = `id,owner,kind,target_kind,target_id,title,prompt,interval_minutes,secret_hint,secret_sha256,auth_fingerprint,enabled,revision,next_run_at,last_run_at,last_status,last_error,created,updated`

func scanBotTrigger(sc companionKnowledgeScanner) (hub.BotTrigger, error) {
	var t hub.BotTrigger
	var kind, targetKind string
	var enabled int
	if err := sc.Scan(
		&t.ID, &t.OwnerID, &kind, &targetKind, &t.TargetID, &t.Title, &t.Prompt,
		&t.IntervalMinutes, &t.SecretHint, &t.SecretSHA256, &t.AuthFingerprint,
		&enabled, &t.Revision, &t.NextRunAt, &t.LastRunAt, &t.LastStatus, &t.LastError,
		&t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		return t, err
	}
	t.Kind = hub.BotTriggerKind(kind)
	t.TargetKind = hub.BotTriggerTargetKind(targetKind)
	t.Enabled = enabled == 1
	return t, nil
}

func (s *Store) CreateBotTrigger(ctx context.Context, trigger hub.BotTrigger) (result hub.BotTrigger, err error) {
	defer func() { err = normalizeStoreError(err) }()
	trigger.Title = strings.TrimSpace(trigger.Title)
	trigger.Prompt = strings.TrimSpace(trigger.Prompt)
	trigger.TargetID = strings.TrimSpace(trigger.TargetID)
	if err = trigger.Validate(); err != nil {
		return result, err
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_bot_triggers WHERE owner=?`, trigger.OwnerID).Scan(&count); err != nil {
			return err
		}
		if count >= hub.MaxBotTriggersPerOwner {
			return errors.New("bot trigger budget reached (64 per owner)")
		}
		id, err := hub.NewID("trig-")
		if err != nil {
			return err
		}
		ts := now()
		trigger.ID = id
		trigger.Revision = 1
		trigger.Enabled = false
		trigger.NextRunAt = 0
		trigger.LastStatus = "paused"
		trigger.CreatedAt = ts
		trigger.UpdatedAt = ts
		_, err = tx.ExecContext(ctx, `INSERT INTO hub_bot_triggers(`+botTriggerCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			trigger.ID, trigger.OwnerID, string(trigger.Kind), string(trigger.TargetKind), trigger.TargetID,
			trigger.Title, trigger.Prompt, trigger.IntervalMinutes, trigger.SecretHint, trigger.SecretSHA256,
			trigger.AuthFingerprint, 0, trigger.Revision, 0, 0, trigger.LastStatus, "", trigger.CreatedAt, trigger.UpdatedAt,
		)
		result = trigger
		return err
	})
	return result, err
}

func (s *Store) ListBotTriggers(ctx context.Context, owner string) (items []hub.BotTrigger, err error) {
	defer func() { err = normalizeStoreError(err) }()
	rows, err := s.list.QueryContext(ctx, `SELECT `+botTriggerCols+` FROM hub_bot_triggers WHERE owner=? ORDER BY seq DESC LIMIT 64`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		it, scanErr := scanBotTrigger(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (s *Store) BotTrigger(ctx context.Context, owner, id string) (hub.BotTrigger, error) {
	it, err := scanBotTrigger(s.list.QueryRowContext(ctx, `SELECT `+botTriggerCols+` FROM hub_bot_triggers WHERE owner=? AND id=?`, owner, id))
	if errors.Is(err, sql.ErrNoRows) {
		return hub.BotTrigger{}, hub.ErrNotFound
	}
	return it, normalizeStoreError(err)
}

func (s *Store) SetBotTriggerEnabled(ctx context.Context, owner, id string, expectedRev uint64, enabled bool, authFP string, nextRunAt int64) (result hub.BotTrigger, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		cur, err := scanBotTrigger(tx.QueryRowContext(ctx, `SELECT `+botTriggerCols+` FROM hub_bot_triggers WHERE owner=? AND id=?`, owner, id))
		if errors.Is(err, sql.ErrNoRows) {
			return hub.ErrNotFound
		}
		if err != nil {
			return err
		}
		if expectedRev != 0 && cur.Revision != expectedRev {
			return hub.ErrAutomationStale
		}
		cur.Enabled = enabled
		cur.Revision++
		cur.UpdatedAt = now()
		if enabled {
			cur.AuthFingerprint = authFP
			cur.NextRunAt = nextRunAt
			cur.LastStatus = "armed"
			cur.LastError = ""
		} else {
			cur.NextRunAt = 0
			cur.LastStatus = "paused"
		}
		en := 0
		if enabled {
			en = 1
		}
		_, err = tx.ExecContext(ctx, `UPDATE hub_bot_triggers SET enabled=?,revision=?,auth_fingerprint=?,next_run_at=?,last_status=?,last_error=?,updated=? WHERE owner=? AND id=?`,
			en, cur.Revision, cur.AuthFingerprint, cur.NextRunAt, cur.LastStatus, cur.LastError, cur.UpdatedAt, owner, id,
		)
		result = cur
		return err
	})
	return result, err
}

func (s *Store) RecordBotTriggerOutcome(ctx context.Context, owner, id string, at, nextRunAt int64, status, lastErr string, disable bool) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		if disable {
			_, err = tx.ExecContext(ctx, `UPDATE hub_bot_triggers SET enabled=0,next_run_at=0,last_run_at=?,last_status=?,last_error=?,updated=? WHERE owner=? AND id=?`,
				at, status, lastErr, now(), owner, id,
			)
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE hub_bot_triggers SET next_run_at=?,last_run_at=?,last_status=?,last_error=?,updated=? WHERE owner=? AND id=?`,
			nextRunAt, at, status, lastErr, now(), owner, id,
		)
		return err
	})
}

func (s *Store) DeleteBotTrigger(ctx context.Context, owner, id string, expectedRev uint64) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		cur, err := scanBotTrigger(tx.QueryRowContext(ctx, `SELECT `+botTriggerCols+` FROM hub_bot_triggers WHERE owner=? AND id=?`, owner, id))
		if errors.Is(err, sql.ErrNoRows) {
			return hub.ErrNotFound
		}
		if err != nil {
			return err
		}
		if expectedRev != 0 && cur.Revision != expectedRev {
			return hub.ErrAutomationStale
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM hub_bot_webhook_nonces WHERE trigger_id=?`, id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM hub_bot_triggers WHERE owner=? AND id=?`, owner, id)
		return err
	})
}

// RecordWebhookNonce stores a replay-protection nonce if unseen and prunes expired rows.
func (s *Store) RecordWebhookNonce(ctx context.Context, triggerID, nonce string, expiresAt int64) (fresh bool, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if triggerID == "" || nonce == "" || len(nonce) > 128 {
		return false, errors.New("invalid webhook nonce")
	}
	ts := now()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM hub_bot_webhook_nonces WHERE expires_at<?`, ts); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO hub_bot_webhook_nonces(trigger_id,nonce,expires_at) VALUES(?,?,?)`, triggerID, nonce, expiresAt)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		fresh = n == 1
		return err
	})
	return fresh, err
}

// DueBotTriggers returns up to limit enabled schedule triggers whose next_run_at <= at.
func (s *Store) DueBotTriggers(ctx context.Context, at int64, limit int) (items []hub.BotTrigger, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if limit <= 0 || limit > 64 {
		limit = 16
	}
	rows, err := s.list.QueryContext(ctx, `SELECT `+botTriggerCols+` FROM hub_bot_triggers WHERE enabled=1 AND kind='schedule' AND next_run_at>0 AND next_run_at<=? ORDER BY next_run_at ASC, seq ASC LIMIT ?`, at, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		it, scanErr := scanBotTrigger(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// ClaimBotTriggerRun atomically advances revision, next_run_at, and status='running'
// for one due enabled schedule trigger. Returns claimed=false if another tick
// already claimed, paused, or mutated it.
func (s *Store) ClaimBotTriggerRun(ctx context.Context, owner, id string, expectedRev uint64, at, nextRunAt int64) (claimed bool, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		res, execErr := tx.ExecContext(ctx, `UPDATE hub_bot_triggers SET revision=revision+1,next_run_at=?,last_run_at=?,last_status='running',last_error='',updated=? WHERE owner=? AND id=? AND enabled=1 AND kind='schedule' AND revision=? AND next_run_at>0 AND next_run_at<=?`,
			nextRunAt, at, now(), owner, id, expectedRev, at,
		)
		if execErr != nil {
			return execErr
		}
		n, raErr := res.RowsAffected()
		claimed = n == 1
		return raErr
	})
	return claimed, err
}

const botEventRuleCols = `id,owner,title,source_kind,source_id,match_status,target_kind,target_id,prompt,auth_fingerprint,enabled,revision,last_run_at,last_status,last_error,created,updated`

func scanBotEventRule(sc companionKnowledgeScanner) (hub.BotEventRule, error) {
	var r hub.BotEventRule
	var srcKind, tgtKind string
	var enabled int
	if err := sc.Scan(
		&r.ID, &r.OwnerID, &r.Title, &srcKind, &r.SourceID, &r.MatchStatus,
		&tgtKind, &r.TargetID, &r.Prompt, &r.AuthFingerprint, &enabled,
		&r.Revision, &r.LastRunAt, &r.LastStatus, &r.LastError, &r.CreatedAt, &r.UpdatedAt,
	); err != nil {
		return r, err
	}
	r.SourceKind = hub.BotTriggerTargetKind(srcKind)
	r.TargetKind = hub.BotTriggerTargetKind(tgtKind)
	r.Enabled = enabled == 1
	return r, nil
}

func (s *Store) CreateBotEventRule(ctx context.Context, rule hub.BotEventRule) (result hub.BotEventRule, err error) {
	defer func() { err = normalizeStoreError(err) }()
	rule.Title = strings.TrimSpace(rule.Title)
	rule.SourceID = strings.TrimSpace(rule.SourceID)
	rule.TargetID = strings.TrimSpace(rule.TargetID)
	rule.Prompt = strings.TrimSpace(rule.Prompt)
	if rule.MatchStatus == "" {
		rule.MatchStatus = "completed"
	}
	if err = rule.Validate(); err != nil {
		return result, err
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_bot_event_rules WHERE owner=?`, rule.OwnerID).Scan(&count); err != nil {
			return err
		}
		if count >= hub.MaxBotEventRulesPerOwner {
			return errors.New("bot event rule budget reached (64 per owner)")
		}
		id, err := hub.NewID("evrule-")
		if err != nil {
			return err
		}
		ts := now()
		rule.ID = id
		rule.Revision = 1
		rule.Enabled = false
		rule.LastStatus = "paused"
		rule.CreatedAt = ts
		rule.UpdatedAt = ts
		_, err = tx.ExecContext(ctx, `INSERT INTO hub_bot_event_rules(`+botEventRuleCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			rule.ID, rule.OwnerID, rule.Title, string(rule.SourceKind), rule.SourceID, rule.MatchStatus,
			string(rule.TargetKind), rule.TargetID, rule.Prompt, rule.AuthFingerprint, 0,
			rule.Revision, 0, rule.LastStatus, "", rule.CreatedAt, rule.UpdatedAt,
		)
		result = rule
		return err
	})
	return result, err
}

func (s *Store) ListBotEventRules(ctx context.Context, owner string) (items []hub.BotEventRule, err error) {
	defer func() { err = normalizeStoreError(err) }()
	rows, err := s.list.QueryContext(ctx, `SELECT `+botEventRuleCols+` FROM hub_bot_event_rules WHERE owner=? ORDER BY seq DESC LIMIT 64`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		it, scanErr := scanBotEventRule(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (s *Store) MatchingBotEventRules(ctx context.Context, owner string, sourceKind hub.BotTriggerTargetKind, sourceID, status string) (items []hub.BotEventRule, err error) {
	defer func() { err = normalizeStoreError(err) }()
	rows, err := s.list.QueryContext(ctx, `SELECT `+botEventRuleCols+` FROM hub_bot_event_rules WHERE owner=? AND enabled=1 AND source_kind=? AND source_id=? AND (match_status='any' OR match_status=?) ORDER BY seq ASC LIMIT 16`,
		owner, string(sourceKind), sourceID, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		it, scanErr := scanBotEventRule(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (s *Store) SetBotEventRuleEnabled(ctx context.Context, owner, id string, expectedRev uint64, enabled bool, authFP string) (out hub.BotEventRule, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		cur, scanErr := scanBotEventRule(tx.QueryRowContext(ctx, `SELECT `+botEventRuleCols+` FROM hub_bot_event_rules WHERE owner=? AND id=?`, owner, id))
		if scanErr != nil {
			return scanErr
		}
		if cur.Revision != expectedRev {
			return hub.ErrCompanionConflict
		}
		en := 0
		status := "paused"
		if enabled {
			en = 1
			status = "armed"
		}
		ts := now()
		_, execErr := tx.ExecContext(ctx, `UPDATE hub_bot_event_rules SET enabled=?,auth_fingerprint=?,revision=revision+1,last_status=?,last_error='',updated=? WHERE owner=? AND id=? AND revision=?`,
			en, authFP, status, ts, owner, id, expectedRev)
		if execErr != nil {
			return execErr
		}
		out, scanErr = scanBotEventRule(tx.QueryRowContext(ctx, `SELECT `+botEventRuleCols+` FROM hub_bot_event_rules WHERE owner=? AND id=?`, owner, id))
		return scanErr
	})
	return out, err
}

func (s *Store) RecordBotEventRuleOutcome(ctx context.Context, owner, id string, at int64, status, lastErr string, disable bool) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		if disable {
			_, e := tx.ExecContext(ctx, `UPDATE hub_bot_event_rules SET enabled=0,last_run_at=?,last_status=?,last_error=?,updated=? WHERE owner=? AND id=?`,
				at, status, lastErr, now(), owner, id)
			return e
		}
		_, e := tx.ExecContext(ctx, `UPDATE hub_bot_event_rules SET last_run_at=?,last_status=?,last_error=?,updated=? WHERE owner=? AND id=?`,
			at, status, lastErr, now(), owner, id)
		return e
	})
}

func (s *Store) DeleteBotEventRule(ctx context.Context, owner, id string, expectedRev uint64) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		res, execErr := tx.ExecContext(ctx, `DELETE FROM hub_bot_event_rules WHERE owner=? AND id=? AND revision=?`, owner, id, expectedRev)
		if execErr != nil {
			return execErr
		}
		n, raErr := res.RowsAffected()
		if raErr != nil {
			return raErr
		}
		if n == 0 {
			return hub.ErrCompanionConflict
		}
		return nil
	})
}
