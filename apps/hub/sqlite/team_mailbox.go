package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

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
	if msgBody == "" || len(msgBody) > hub.MaxTeamMessageBodyBytes || !utf8.ValidString(msgBody) || strings.ContainsRune(msgBody, 0) {
		return out, errors.New("team message body requires 1..4096 UTF-8 bytes")
	}
	if len(topic) > 120 || !utf8.ValidString(topic) || strings.ContainsAny(topic, "\x00\r\n") {
		return out, errors.New("team message topic must be <=120 single-line UTF-8 bytes")
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		t, err := teamRecord(ctx, tx, lead, team)
		if err != nil {
			return err
		}
		if t.Status != "active" {
			return errors.New("team has ended")
		}
		if fromWorker != "" && fromWorker != hub.TeamLead {
			if _, err = workerRecord(ctx, tx, team, fromWorker); err != nil {
				return err
			}
		} else {
			fromWorker = hub.TeamLead
		}
		if toWorker != "" && toWorker != hub.TeamLead {
			if _, err = workerRecord(ctx, tx, team, toWorker); err != nil {
				return err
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
	return out, err
}

// TeamMessages reads bounded peer mailbox messages after afterSeq for a Team
// (filtered to direct messages for toWorker plus team broadcasts when toWorker != "").
func (s *Store) TeamMessages(ctx context.Context, lead, team, toWorker string, afterSeq uint64, limit int) (items []hub.TeamMessage, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if limit <= 0 || limit > 64 {
		limit = 32
	}
	toWorker = strings.TrimSpace(toWorker)
	err = s.readTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := teamRecord(ctx, tx, lead, team); err != nil {
			return err
		}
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
		defer rows.Close()
		for rows.Next() {
			var m hub.TeamMessage
			if err = rows.Scan(&m.Sequence, &m.ID, &m.TeamID, &m.FromWorkerID, &m.ToWorkerID, &m.Topic, &m.Body, &m.CreatedAt); err != nil {
				return err
			}
			items = append(items, m)
		}
		return rows.Err()
	})
	return items, err
}
