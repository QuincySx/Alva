// INPUT: Committed history, current version ranges and explicitly requested navigation identities.
// OUTPUT: Bounded sidebar status and reply sequence projections, including unarchived worktree tabs.
// POS: [L7 SQLite adapter] Projects sidebar metadata on the read connection and saves exact read receipts on the writer.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
)

func (s *Store) NavigationAttentionBaseline(ctx context.Context) (seq uint64, err error) {
	defer func() { err = normalizeStoreError(err) }()
	// Existing installations start with their existing history read exactly once.
	// Later launches keep that origin, including replies received while closed.
	if _, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO hub_navigation_read_origin(id,seq)
		SELECT 1,coalesce(max(seq),0) FROM hub_events`); err != nil {
		return 0, err
	}
	err = s.list.QueryRowContext(ctx, `SELECT seq FROM hub_navigation_read_origin WHERE id=1`).Scan(&seq)
	return seq, err
}

// MarkNavigationRepliesRead only records existing final message events. A
// reply can disappear between rendering and acknowledgment when history changes.
func (s *Store) MarkNavigationRepliesRead(ctx context.Context, sequences []uint64) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	if len(sequences) == 0 {
		return nil
	}
	if len(sequences) > 512 {
		return errors.New("too many sidebar read receipts")
	}
	for _, seq := range sequences {
		if seq == 0 || seq > math.MaxInt64 {
			return errors.New("invalid sidebar reply sequence")
		}
	}
	data, err := json.Marshal(sequences)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO hub_navigation_reply_reads(seq)
		SELECT seq FROM hub_events WHERE seq IN (SELECT value FROM json_each(?))
		AND json_extract(data,'$.event.kind')='message'
		AND coalesce(json_extract(data,'$.event.phase'),'')<>'commentary'
		AND (trim(coalesce(json_extract(data,'$.event.text'),''))<>'' OR json_extract(data,'$.event.reference') IS NOT NULL)
		ON CONFLICT(seq) DO NOTHING`, string(data))
	return err
}

func (s *Store) NavigationAttention(ctx context.Context, query hub.NavigationAttentionQuery) (out hub.NavigationAttentionSnapshot, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if err := query.Validate(); err != nil {
		return out, err
	}
	tx, err := s.list.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out.Worktrees, err = navigationAttentionWorktrees(ctx, tx, query.Scopes)
	if err != nil {
		return hub.NavigationAttentionSnapshot{}, err
	}
	ids := slices.Clone(query.Sessions)
	for _, worktree := range out.Worktrees {
		ids = append(ids, worktree.Sessions...)
	}
	if len(ids) != 0 {
		out.Sessions, err = navigationSessionActivities(ctx, tx, ids, query.After)
		if err != nil {
			return hub.NavigationAttentionSnapshot{}, err
		}
	}
	return out, tx.Commit()
}

func navigationAttentionWorktrees(ctx context.Context, tx *sql.Tx, scopes []hub.WorktreeScope) ([]hub.NavigationWorktreeActivity, error) {
	if len(scopes) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(scopes)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT ts.repository,ts.path,coalesce(session.id,'')
		FROM (SELECT DISTINCT value FROM json_each(?)) scope JOIN hub_conversation_tab_sets ts
			ON ts.path=json_extract(scope.value,'$.path') AND ts.repository=json_extract(scope.value,'$.repository_id')
		JOIN json_each(ts.data,'$.tabs') tab
		LEFT JOIN hub_sessions session ON session.id=json_extract(tab.value,'$.session_id')
		WHERE coalesce(json_extract(tab.value,'$.archived'),0)=0
		AND (coalesce(json_extract(tab.value,'$.session_id'),'')='' OR
			(session.id IS NOT NULL AND coalesce(json_extract(session.data,'$.deleted_at'),0)=0))`, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := make(map[hub.WorktreeScope]int, len(scopes))
	var worktrees []hub.NavigationWorktreeActivity
	for _, scope := range scopes {
		if _, exists := index[scope]; !exists {
			index[scope] = len(worktrees)
			worktrees = append(worktrees, hub.NavigationWorktreeActivity{Scope: scope})
		}
	}
	for rows.Next() {
		var scope hub.WorktreeScope
		var session string
		if err := rows.Scan(&scope.RepositoryID, &scope.Path, &session); err != nil {
			return nil, err
		}
		i := index[scope]
		worktrees[i].Tabs++
		if session != "" {
			worktrees[i].Sessions = append(worktrees[i].Sessions, session)
		}
	}
	return worktrees, rows.Err()
}

func navigationSessionActivities(ctx context.Context, tx *sql.Tx, ids []string, after uint64) ([]hub.NavigationSessionActivity, error) {
	data, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	// The (session,seq) history index bounds each reply lookup to history
	// committed after startup. Line segment endpoints are the same inclusive
	// bounds used by History and HistoryBefore.
	rows, err := tx.QueryContext(ctx, `SELECT session.id,session.status,session.updated,
		coalesce(CASE WHEN session.status IN ('running','waiting') THEN (
			SELECT CASE WHEN turn.status=session.status THEN json_extract(turn.data,'$.active_attempt_id') END
			FROM hub_turns turn WHERE turn.session=session.id ORDER BY turn.seq DESC LIMIT 1
		) END,''),coalesce((
		SELECT CASE WHEN seen.seq IS NULL THEN e.seq ELSE 0 END FROM hub_events e
		LEFT JOIN hub_navigation_reply_reads seen ON seen.seq=e.seq
		WHERE e.session=session.id AND e.seq>? AND json_extract(e.data,'$.event.kind')='message'
			AND coalesce(json_extract(e.data,'$.event.phase'),'')<>'commentary'
			AND (trim(coalesce(json_extract(e.data,'$.event.text'),''))<>'' OR json_extract(e.data,'$.event.reference') IS NOT NULL)
			AND (coalesce(json_extract(session.data,'$.active_line_id'),'')='' OR EXISTS(
				SELECT 1 FROM json_each(line.data,'$.segments') seg
				WHERE e.seq>=json_extract(seg.value,'$.from_seq')
				AND (coalesce(json_extract(seg.value,'$.closed'),0)=0 OR e.seq<=json_extract(seg.value,'$.to_seq'))))
		ORDER BY e.seq DESC LIMIT 1),0)
		FROM (SELECT DISTINCT value FROM json_each(?)) ids
		JOIN hub_sessions session ON session.id=ids.value
		LEFT JOIN hub_lines line ON line.session=session.id AND line.id=json_extract(session.data,'$.active_line_id')
		WHERE coalesce(json_extract(session.data,'$.deleted_at'),0)=0`, after, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var activities []hub.NavigationSessionActivity
	for rows.Next() {
		var item hub.NavigationSessionActivity
		if err := rows.Scan(&item.ID, &item.Status, &item.UpdatedAt, &item.AttemptID, &item.Reply); err != nil {
			return nil, err
		}
		activities = append(activities, item)
	}
	return activities, rows.Err()
}
