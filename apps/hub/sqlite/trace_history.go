package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
)

// TraceHistory returns one ordered page within the visible version and the
// attempt's actual execution branch. In particular a fallback attempt can
// belong to a different branch than the input of the same turn.
func (s *Store) TraceHistory(ctx context.Context, sessionID, branchID string, after, through uint64, limit int, backward bool) (page []hub.HistoryEntry, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if limit < 1 || limit > 128 || after > math.MaxInt64 || through > math.MaxInt64 || branchID == "" {
		return nil, errors.New("invalid trace history page")
	}
	err = s.readTransaction(ctx, func(tx *sql.Tx) error {
		session, err := read[hub.Session](ctx, tx, liveSessionQuery, sessionID)
		if err != nil {
			return err
		}
		visible, args, err := versionPredicate(ctx, tx, session, "e.seq", false)
		if err != nil {
			return err
		}
		query := `SELECT e.seq,e.data,t.seq FROM hub_events e
            JOIN hub_attempts a ON a.id=e.attempt AND a.session=e.session AND a.turn=e.turn
            JOIN hub_turns t ON t.id=e.turn AND t.session=e.session
            WHERE e.session=? AND json_extract(a.data,'$.branch_id')=? AND e.seq>?`
		values := []any{sessionID, branchID, after}
		if through != 0 {
			query += " AND e.seq<=?"
			values = append(values, through)
		}
		if visible != "" {
			query += " AND " + visible
			values = append(values, args...)
		}
		// A stream may contain thousands of deltas. Page committed public
		// events, never private reasoning or per-token fragments.
		query += ` AND json_type(e.data,'$.timeline') IS NULL
            AND json_extract(e.data,'$.event.kind') IN
                ('','session_started','message','tool_start','tool_end','input_delivered','error',
                 'completed','permission_request','user_input_requested','interaction_resolved')
            ORDER BY e.seq`
		if backward {
			query += " DESC"
		}
		rows, err := tx.QueryContext(ctx, query+" LIMIT ?", append(values, limit)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		page, err = historyRows(rows)
		if backward {
			slices.Reverse(page)
		}
		return err
	})
	return page, err
}
