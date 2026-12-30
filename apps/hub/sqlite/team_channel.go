package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

func (s *Store) WorkerTeamID(ctx context.Context, sessionID string) (string, error) {
	var team string
	err := s.db.QueryRowContext(ctx, `SELECT team FROM hub_workers WHERE session=?`, sessionID).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return team, normalizeStoreError(err)
}

func (s *Store) ActiveWorkerReview(ctx context.Context, sessionID string) (hub.WorkerReview, error) {
	var r hub.WorkerReview
	var a hub.WorkerAssignment
	err := s.db.QueryRowContext(ctx, `SELECT t.id,coalesce(json_extract(t.data,'$.checkpoint'),''),coalesce(json_extract(t.data,'$.brief_pattern'),''),
		coalesce(json_extract(t.data,'$.supervise'),0),coalesce(json_extract(t.data,'$.supervisor_task_id'),''),coalesce(json_extract(t.data,'$.review_count'),0)
		FROM hub_workers w JOIN hub_worker_tasks t ON t.worker=w.id AND t.team=w.team
		WHERE w.session=? AND t.status=? LIMIT 1`, sessionID, hub.Running).Scan(&r.TaskID, &a.Checkpoint, &a.BriefPattern, &a.Supervise, &a.SupervisorTaskID, &r.ReviewCount)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, normalizeStoreError(err)
	}
	r.Supervise, r.SupervisorTaskID = a.Supervise, a.SupervisorTaskID
	r.WorkerCheckpoint, err = hub.ParseWorkerCheckpoint(a.Checkpoint, a.BriefPattern)
	return r, err
}

// TeamChannel reads one consistent, capped view. A member cannot supply a
// different team or peer to widen the mailbox, or load another peer's tasks.
func (s *Store) TeamChannel(ctx context.Context, sessionID string) (out hub.TeamChannel, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.readTransaction(ctx, func(tx *sql.Tx) error {
		if _, e := read[hub.Session](ctx, tx, liveSessionQuery, sessionID); e != nil {
			return e
		}
		var team, lead string
		e := tx.QueryRowContext(ctx, `SELECT w.team,g.lead,w.id FROM hub_workers w JOIN hub_teams g ON g.id=w.team WHERE w.session=?`, sessionID).Scan(&team, &lead, &out.Self)
		if errors.Is(e, sql.ErrNoRows) {
			lead, out.Self = sessionID, hub.TeamLead
			e = tx.QueryRowContext(ctx, `SELECT id FROM hub_teams WHERE lead=? ORDER BY rowid DESC LIMIT 1`, lead).Scan(&team)
		}
		if e != nil {
			return e
		}
		if out.Team, e = teamRecord(ctx, tx, lead, team); e != nil {
			return e
		}
		if out.Self == hub.TeamLead {
			e = tx.QueryRowContext(ctx, `SELECT coalesce(max(seq),0) FROM hub_team_messages WHERE team=?`, team).Scan(&out.MessageSeq)
		} else {
			e = tx.QueryRowContext(ctx, `SELECT coalesce(max(seq),0) FROM hub_team_messages WHERE team=? AND (to_worker='' OR to_worker=?)`, team, out.Self).Scan(&out.MessageSeq)
		}
		if e != nil {
			return e
		}
		rows, e := tx.QueryContext(ctx, `SELECT id,name,state,session FROM hub_workers WHERE team=? ORDER BY id LIMIT 17`, team)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var m hub.TeamMember
			var sid string
			if e = rows.Scan(&m.ID, &m.Name, &m.Lifecycle, &sid); e != nil {
				return e
			}
			if out.Self == hub.TeamLead {
				m.SessionID = sid
			}
			out.Members = append(out.Members, m)
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if len(out.Members) > 16 {
			return errors.New("team exceeds member limit")
		}
		if out.Self != hub.TeamLead {
			return nil
		}
		for i := range out.Members {
			if e = readTeamProgress(ctx, tx, &out.Members[i]); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return hub.TeamChannel{}, err
	}
	return out, nil
}

// Indexed point lookups keep the cost independent of finished history. Only
// short excerpts from the selected task leave the store, never composer input.
func readTeamProgress(ctx context.Context, tx *sql.Tx, m *hub.TeamMember) error {
	return tx.QueryRowContext(ctx, `
 SELECT s.status, json_extract(s.data,'$.workspace'),
        json_extract(b.data,'$.target.engine_id'), json_extract(b.data,'$.target.model_id'),
        coalesce(t.id,''), coalesce(t.seq,0), coalesce(t.status,''), coalesce(t.turn,''),
        CASE WHEN t.status='waiting' THEN coalesce((SELECT json_extract(v.data,'$.active_attempt_id') FROM hub_turns v WHERE v.id=t.turn),'') ELSE '' END,
        coalesce(json_extract(t.data,'$.supervise'),0),coalesce(json_extract(t.data,'$.supervisor_task_id'),''),
        coalesce(substr(json_extract(t.data,'$.scope'),1,160),''),
        coalesce(substr(json_extract(t.data,'$.outcome.summary'),1,160),''),
        q.n, coalesce(q.head,0), coalesce(q.tail,0)
 FROM hub_sessions s JOIN hub_branches b ON b.session=s.id AND b.id=json_extract(s.data,'$.active_branch_id')
 CROSS JOIN (SELECT count(*) n,min(seq) head,max(seq) tail FROM hub_worker_tasks WHERE worker=? AND status='queued') q
 LEFT JOIN hub_worker_tasks t ON t.seq=coalesce(
    (SELECT min(seq) FROM hub_worker_tasks WHERE worker=? AND status='running'),
    (SELECT min(seq) FROM hub_worker_tasks WHERE worker=? AND status='waiting'),
    (SELECT max(seq) FROM hub_worker_tasks WHERE worker=?))
 WHERE s.id=? AND coalesce(json_extract(s.data,'$.deleted_at'),0)=0`, m.ID, m.ID, m.ID, m.ID, m.SessionID).Scan(
		&m.Status, &m.Workspace, &m.EngineID, &m.ModelID, &m.TaskID, &m.TaskSeq, &m.TaskStatus, &m.TurnID, &m.WaitAttemptID, &m.Supervise, &m.SupervisorTaskID, &m.Scope, &m.Summary, &m.Queued, &m.QueueHead, &m.QueueTail)
}
