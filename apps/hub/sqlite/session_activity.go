// INPUT: Committed product tool/settlement facts and attempt routes across a session's own versions
// OUTPUT: SessionAgentEvents using a partial history index, and SessionActivityBranches
// POS: [L7 Hub SQLite] Reads selected-session Agent lifecycle without reading transcript bodies or changing facts.
package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"math"

	"github.com/QuincySx/Alva/apps/hub"
)

const agentHistoryFilter = `(json_extract(e.data,'$.event.kind') IN ('tool_start','tool_end') AND
 (json_extract(e.data,'$.event.display.kind')='subagent' OR json_type(e.data,'$.event.display.child_updates')='array'))
 OR json_extract(e.data,'$.event.kind')='completed'
 OR json_extract(e.data,'$.timeline.kind') IN ('wait_resumed','wait_abandoned')`

// SessionAgentEvents pages activity facts across the selected session's versions.
func (s *Store) SessionAgentEvents(ctx context.Context, id string, after uint64, limit int) (result []hub.SessionAgentEvent, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if limit < 1 || limit > 128 || after >= math.MaxInt64 {
		return nil, errors.New("invalid session agent history page")
	}
	if _, err := read[hub.Session](ctx, s.list, liveSessionQuery, id); err != nil {
		return nil, err
	}
	rows, err := s.list.QueryContext(ctx, `SELECT e.seq,COALESCE(t.seq,0),
 COALESCE(json_extract(a.data,'$.target.engine_id'),''),COALESCE(json_extract(a.data,'$.branch_id'),''),
 json_object('session_id',e.session,'turn_id',e.turn,'attempt_id',e.attempt,'time',json_extract(e.data,'$.time'),
 'event',json_object('kind',json_extract(e.data,'$.event.kind'),'id',json_extract(e.data,'$.event.id'),
 'session_id',COALESCE(json_extract(e.data,'$.event.session_id'),json_extract(a.data,'$.native_session_id')),'display',json_extract(e.data,'$.event.display'),
 'is_error',json(CASE WHEN json_extract(e.data,'$.event.is_error') THEN 'true' ELSE 'false' END),'reference',json_extract(e.data,'$.event.reference'),
 'outcome',json_extract(e.data,'$.event.outcome'),'wait',json_extract(e.data,'$.event.wait')),
 'timeline',CASE WHEN json_extract(e.data,'$.timeline.kind') IS NOT NULL THEN json_object('kind',json_extract(e.data,'$.timeline.kind')) END)
 FROM hub_events e INDEXED BY hub_events_session_activity
 LEFT JOIN hub_turns t ON t.id=e.turn LEFT JOIN hub_attempts a ON a.id=e.attempt
 WHERE e.session=? AND e.seq>? AND (`+agentHistoryFilter+`) ORDER BY e.seq LIMIT ?`, id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry hub.SessionAgentEvent
		var data string
		if err = rows.Scan(&entry.Sequence, &entry.TurnSequence, &entry.EngineID, &entry.BranchID, &data); err == nil {
			err = json.Unmarshal([]byte(data), &entry.HistoryEntry)
		}
		if err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}

// SessionActivityBranches returns the selected session's actual branch identities
// from all versions, including native owners in parked branches.
func (s *Store) SessionActivityBranches(ctx context.Context, id string) (branches []hub.Branch, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if _, err := read[hub.Session](ctx, s.list, liveSessionQuery, id); err != nil {
		return nil, err
	}
	rows, err := s.list.QueryContext(ctx, `SELECT id,COALESCE(json_extract(data,'$.target.engine_id'),''),COALESCE(json_extract(data,'$.native_session_id'),'') FROM hub_branches WHERE session=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		branch := hub.Branch{SessionID: id}
		if err := rows.Scan(&branch.ID, &branch.Target.EngineID, &branch.NativeSessionID); err != nil {
			return nil, err
		}
		branches = append(branches, branch)
	}
	return branches, rows.Err()
}
