package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

func teamMailboxSchema(ctx context.Context, tx *sql.Tx) error {
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS hub_team_messages(
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			id TEXT NOT NULL UNIQUE,
			team TEXT NOT NULL,
			from_worker TEXT NOT NULL,
			to_worker TEXT NOT NULL DEFAULT '',
			topic TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL,
			created INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS hub_worker_latest ON hub_worker_tasks(worker,seq)`,
		`CREATE INDEX IF NOT EXISTS hub_team_messages_team_seq ON hub_team_messages(team, seq)`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// PostTeamMessage records a bounded peer-to-peer (or team-wide when toWorker
// is empty) mailbox message inside an active Team.
func (s *Store) PostTeamMessage(ctx context.Context, lead, team, fromWorker, toWorker, topic, msgBody string) (out hub.TeamMessage, err error) {
	defer func() { err = normalizeStoreError(err) }()
	fromWorker = strings.TrimSpace(fromWorker)
	toWorker = strings.TrimSpace(toWorker)
	topic = strings.TrimSpace(topic)
	msgBody = strings.TrimSpace(msgBody)
	if err = hub.ValidateTeamMessage(topic, msgBody); err != nil {
		return out, err
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		t, err := teamRecord(ctx, tx, lead, team)
		if err != nil {
			return err
		}
		if t.Status != "active" {
			return errors.New("team has ended")
		}
		if fromWorker == "" {
			fromWorker = hub.TeamLead
		}
		if fromWorker != hub.TeamLead {
			from, e := workerRecord(ctx, tx, team, fromWorker)
			if e != nil {
				return e
			}
			if from.Lifecycle != hub.WorkerActive {
				return hub.ErrWorkerDormant
			}
		}
		if toWorker != "" && toWorker != hub.TeamLead {
			to, e := workerRecord(ctx, tx, team, toWorker)
			if e != nil {
				return e
			}
			if to.Lifecycle == hub.WorkerArchived {
				return hub.ErrWorkerDormant
			}
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_team_messages WHERE team=?`, team).Scan(&count); err != nil {
			return err
		}
		if count >= hub.MaxTeamMessagesPerTeam {
			return errors.New("team mailbox budget reached (256 messages)")
		}
		id, err := hub.NewID("tmsg-")
		if err != nil {
			return err
		}
		ts := now()
		res, err := tx.ExecContext(ctx, `INSERT INTO hub_team_messages(id,team,from_worker,to_worker,topic,body,created) VALUES(?,?,?,?,?,?,?)`,
			id, team, fromWorker, toWorker, topic, msgBody, ts)
		if err != nil {
			return err
		}
		seq, err := res.LastInsertId()
		if err != nil {
			return err
		}
		out = hub.TeamMessage{
			ID:           id,
			Sequence:     uint64(seq),
			TeamID:       team,
			FromWorkerID: fromWorker,
			ToWorkerID:   toWorker,
			Topic:        topic,
			Body:         msgBody,
			CreatedAt:    ts,
		}
		return nil
	})
	if err == nil {
		s.mail.notify(lead, team, toWorker, out.Sequence)
	}
	return out, err
}

// TeamMessages reads bounded peer mailbox messages after afterSeq for a Team
// (filtered to direct messages for toWorker plus team broadcasts when toWorker != "").
func (s *Store) TeamMessages(ctx context.Context, lead, team, toWorker string, afterSeq uint64, limit int) (items []hub.TeamMessage, err error) {
	items, _, err = s.readTeamMessages(ctx, lead, team, toWorker, afterSeq, limit)
	return items, err
}

func (s *Store) readTeamMessages(ctx context.Context, lead, team, toWorker string, afterSeq uint64, limit int) (items []hub.TeamMessage, ended bool, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if limit <= 0 || limit > 64 {
		limit = 32
	}
	toWorker = strings.TrimSpace(toWorker)
	err = s.readTransaction(ctx, func(tx *sql.Tx) error {
		record, err := teamRecord(ctx, tx, lead, team)
		if err != nil {
			return err
		}
		ended = record.Status != "active"
		var rows *sql.Rows
		if toWorker != "" {
			if toWorker != hub.TeamLead {
				if _, err = workerRecord(ctx, tx, team, toWorker); err != nil {
					return err
				}
			}
			rows, err = tx.QueryContext(ctx,
				`SELECT seq,id,team,from_worker,to_worker,topic,body,created FROM hub_team_messages WHERE team=? AND seq>? AND (to_worker='' OR to_worker=?) ORDER BY seq ASC LIMIT ?`,
				team, afterSeq, toWorker, limit)
		} else {
			rows, err = tx.QueryContext(ctx,
				`SELECT seq,id,team,from_worker,to_worker,topic,body,created FROM hub_team_messages WHERE team=? AND seq>? ORDER BY seq ASC LIMIT ?`,
				team, afterSeq, limit)
		}
		if err != nil {
			return err
		}
		items, err = scanTeamMessages(rows)
		return err
	})
	return items, ended, err
}
func scanTeamMessages(rows *sql.Rows) ([]hub.TeamMessage, error) {
	defer rows.Close()
	var items []hub.TeamMessage
	for rows.Next() {
		var m hub.TeamMessage
		if err := rows.Scan(&m.Sequence, &m.ID, &m.TeamID, &m.FromWorkerID, &m.ToWorkerID, &m.Topic, &m.Body, &m.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, m)
	}
	return items, rows.Err()
}

func (s *Store) TeamThread(ctx context.Context, lead, team, worker string, after, before uint64) (out hub.TeamThreadPage, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if after != 0 && before != 0 {
		return out, errors.New("use one direction for team messages")
	}
	const pageSize = 16
	err = s.readTransaction(ctx, func(tx *sql.Tx) error {
		detail, e := teamDetail(ctx, tx, lead, team)
		if e != nil {
			return e
		}
		out.Team = detail.Team
		out.Names = make(map[string]string, len(detail.Workers))
		for _, w := range detail.Workers {
			out.Names[w.ID] = w.Name
			if w.ID == worker {
				out.Member = hub.TeamMember{ID: w.ID, SessionID: w.SessionID, Name: w.Name, Lifecycle: w.Lifecycle}
			}
		}
		if out.Member.SessionID == "" {
			return hub.ErrNotFound
		}
		if e = readTeamProgress(ctx, tx, &out.Member); e != nil {
			return e
		}
		const selectThread = `SELECT seq,id,team,from_worker,to_worker,topic,body,created FROM hub_team_messages WHERE team=? AND (from_worker=? OR to_worker=? OR to_worker='')`
		var rows *sql.Rows
		switch {
		case after != 0:
			rows, e = tx.QueryContext(ctx, selectThread+" AND seq>? ORDER BY seq LIMIT ?", team, worker, worker, after, pageSize+1)
		case before != 0:
			rows, e = tx.QueryContext(ctx, selectThread+" AND seq<? ORDER BY seq DESC LIMIT ?", team, worker, worker, before, pageSize+1)
		default:
			rows, e = tx.QueryContext(ctx, selectThread+" ORDER BY seq DESC LIMIT ?", team, worker, worker, pageSize+1)
		}
		if e != nil {
			return e
		}
		items, e := scanTeamMessages(rows)
		if e != nil {
			return e
		}
		if len(items) > pageSize {
			out.MoreBefore, out.MoreAfter = after == 0, after != 0
			items = items[:pageSize]
		}
		if after == 0 {
			slices.Reverse(items)
		}
		out.Messages = items
		return nil
	})
	if err != nil {
		return hub.TeamThreadPage{}, err
	}
	return out, nil
}
