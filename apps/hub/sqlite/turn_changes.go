// INPUT: Real product Turn ownership, bounded change evidence and expected revision
// OUTPUT: Atomic optional Turn change reads/CAS in existing Turn JSON, preserving execution fields; a first-and-final "skipped" record appends its timeline notice in the same transaction
// POS: [L7 storage] No filesystem IO, native fact rewrite, schema bridge or automatic undo
package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

func (s *Store) ReadTurnChanges(ctx context.Context, session, turn string) (hub.TurnChanges, error) {
	v, err := read[hub.Turn](ctx, s.db, `SELECT data FROM hub_turns WHERE id=? AND session=?`, turn, session)
	if err != nil {
		return hub.TurnChanges{}, normalizeStoreError(err)
	}
	owner, err := read[hub.Session](ctx, s.db, liveSessionQuery, session)
	if err != nil {
		return hub.TurnChanges{}, normalizeStoreError(err)
	}
	if v.Changes != nil {
		if v.Changes.SessionID != session || v.Changes.TurnID != turn || v.Changes.Workspace != owner.Workspace {
			return hub.TurnChanges{}, errors.New("stored Turn change owner differs")
		}
		return *v.Changes, v.Changes.Validate()
	}
	return hub.TurnChanges{SessionID: session, TurnID: turn, Workspace: owner.Workspace}, normalizeStoreError(err)
}

func (s *Store) SaveTurnChanges(ctx context.Context, next hub.TurnChanges) (hub.TurnChanges, error) {
	if err := next.Validate(); err != nil {
		return hub.TurnChanges{}, err
	}
	err := s.transaction(ctx, func(tx *sql.Tx) error {
		turn, err := read[hub.Turn](ctx, tx, `SELECT data FROM hub_turns WHERE id=? AND session=?`, next.TurnID, next.SessionID)
		if err != nil {
			return err
		}
		owner, err := read[hub.Session](ctx, tx, liveSessionQuery, next.SessionID)
		if err != nil {
			return err
		}
		if owner.Workspace != next.Workspace {
			return errors.New("Turn change workspace differs from its owner")
		}
		var revision uint64
		if turn.Changes != nil {
			revision = turn.Changes.Revision
		}
		if next.Revision != revision {
			return errors.New("Turn change revision changed; reload evidence")
		}
		if revision == ^uint64(0) {
			return errors.New("Turn change revision exhausted")
		}
		if turn.Changes == nil && next.State != "recording" && next.State != "unknown" && next.State != "skipped" {
			return errors.New("Turn evidence must begin with an execution recording")
		}
		if turn.Changes != nil && (next.State == "skipped" || turn.Changes.State == "skipped") {
			return errors.New("a skipped Turn savepoint is final and can only be its first record")
		}
		if turn.Changes != nil && turn.Changes.State == "unknown" && next.State != "unknown" {
			return errors.New("unknown Turn evidence cannot become reversible")
		}
		if next.State == "undone" && (turn.Changes == nil || turn.Changes.State != "undoing") {
			return errors.New("undo completion requires a recorded mutation claim")
		}
		if turn.Changes != nil && turn.Changes.Before != "" && next.Before != turn.Changes.Before {
			return errors.New("original Turn snapshot is immutable")
		}
		if next.State == "undoing" && (turn.Changes == nil || turn.Changes.State != "ready" || hub.BlocksInput(turn.Status) || hub.BlocksInput(owner.Status)) {
			return errors.New("only reviewed idle completed Turn evidence can enter undo")
		}
		if turn.Changes != nil && (turn.Changes.State == "undone" || turn.Changes.State == "undoing") && next.State != "undone" && next.State != "unknown" {
			return errors.New("undo cannot be replayed or reset")
		}
		next.Revision++
		turn.Changes = &next
		if err = writeTurn(ctx, tx, turn); err != nil || next.State != "skipped" {
			return err
		}
		// The Turn runs without a savepoint: say why on that Turn, atomically
		// with the record, so the notice and the refused review agree.
		return timeline(ctx, tx, next.SessionID, next.TurnID, turn.ActiveAttemptID, hub.TimelineEvent{Kind: hub.TimelineTurnChangesSkipped, Text: next.Problem})
	})
	return next, normalizeStoreError(err)
}

func recoverTurnChanges(ctx context.Context, tx *sql.Tx, session string) error {
	_, err := tx.ExecContext(ctx, `UPDATE hub_turns SET data=json_set(data,'$.changes.state','unknown','$.changes.problem','应用在快照或撤销期间退出；结果未知，请检查原件，不自动重试。','$.changes.revision',coalesce(json_extract(data,'$.changes.revision'),0)+1) WHERE (?='' OR session=?) AND json_extract(data,'$.changes.state') IN ('recording','undoing')`, session, session)
	return err
}
