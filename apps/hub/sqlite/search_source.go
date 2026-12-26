package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

// SearchableMessagesAfter implements hub.MessageSearchSource on the read-only
// s.list pool so an external rebuildable search index can tail final user and
// assistant messages in bounded batches without holding product.sqlite's writer.
func (s *Store) SearchableMessagesAfter(ctx context.Context, afterSeq uint64, maxEvents int) (events []hub.SearchableMessageEvent, examinedTo uint64, total uint64, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if maxEvents < 1 || maxEvents > maxBackfillEvents || afterSeq > math.MaxInt64 {
		return nil, afterSeq, 0, errors.New("bounded message search source batch required")
	}
	var maxSeq int64
	if err = s.list.QueryRowContext(ctx, `SELECT coalesce(max(seq),0) FROM hub_events`).Scan(&maxSeq); err != nil {
		return nil, afterSeq, 0, err
	}
	if maxSeq < 0 {
		maxSeq = 0
	}
	total = uint64(maxSeq)
	from := int64(afterSeq)
	upper := min(maxSeq, from+int64(maxEvents))
	if upper <= from {
		return nil, afterSeq, total, nil
	}
	rows, err := s.list.QueryContext(ctx,
		`SELECT e.seq,e.session,coalesce(e.turn,''),`+messageRole+`,`+messageText+`,coalesce(json_extract(e.data,'$.time'),0)
		FROM hub_events e WHERE e.seq>? AND e.seq<=? AND json_extract(e.data,'$.event.kind') IN ('message','input_delivered','') ORDER BY e.seq`,
		from, upper,
	)
	if err != nil {
		return nil, afterSeq, total, err
	}
	var found []hub.SearchableMessageEvent
	remaining := backfillTextBudget
	for rows.Next() {
		var seq int64
		var sessionID, turnID, role string
		var text sql.NullString
		var at int64
		if err = rows.Scan(&seq, &sessionID, &turnID, &role, &text, &at); err != nil {
			break
		}
		if !text.Valid || strings.TrimSpace(text.String) == "" {
			continue
		}
		if len(found) > 0 && len(text.String) > remaining {
			upper = seq - 1
			break
		}
		found = append(found, hub.SearchableMessageEvent{
			Sequence:  uint64(seq),
			SessionID: sessionID,
			TurnID:    turnID,
			Role:      hub.MessageRole(role),
			Text:      text.String,
			Time:      at,
		})
		remaining -= len(text.String)
		if len(found) == backfillMessageLimit || remaining <= 0 {
			upper = seq
			break
		}
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return nil, afterSeq, total, err
	}
	if len(found) == 0 {
		return nil, uint64(max(upper, 0)), total, nil
	}
	visible := make(map[string]bool)
	events = make([]hub.SearchableMessageEvent, 0, len(found))
	for _, ev := range found {
		ok, seen := visible[ev.SessionID]
		if !seen {
			meta, metaErr := s.searchSession(ctx, ev.SessionID)
			if metaErr != nil {
				return nil, afterSeq, total, metaErr
			}
			ok = meta.ok
			visible[ev.SessionID] = ok
		}
		if !ok {
			continue
		}
		events = append(events, ev)
	}
	return events, uint64(max(upper, 0)), total, nil
}

// SearchSessionMeta implements hub.MessageSearchSource using the read-only s.list pool.
func (s *Store) SearchSessionMeta(ctx context.Context, sessionID string) (meta hub.SearchSessionMeta, err error) {
	defer func() { err = normalizeStoreError(err) }()
	info, err := s.searchSession(ctx, sessionID)
	if err != nil {
		return hub.SearchSessionMeta{}, err
	}
	return hub.SearchSessionMeta{
		Visible:   info.ok,
		Title:     info.title,
		Workspace: info.location,
		Lined:     info.lined,
		Ranges:    info.ranges,
	}, nil
}

var _ hub.MessageSearchSource = (*Store)(nil)
