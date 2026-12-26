package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func (s *Store) SetDurableWaits(ctx context.Context, id string, enabled bool) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		d, e := detail(ctx, tx, id)
		if e != nil {
			return e
		}
		if hub.BlocksInput(d.Session.Status) {
			return errors.New("finish or abandon the active Turn before changing waits")
		}
		settings, e := settings(ctx, tx, id)
		if e != nil {
			return e
		}
		settings.DurableWaits = enabled
		return saveSettings(ctx, tx, settings)
	})
}
func currentTurn(ctx context.Context, tx *sql.Tx, id string) (hub.Turn, error) {
	session, err := read[hub.Session](ctx, tx, liveSessionQuery, id)
	if err != nil {
		return hub.Turn{}, err
	}
	predicate, args, err := versionPredicate(ctx, tx, session, "seq", true)
	if err != nil {
		return hub.Turn{}, err
	}
	filter := ""
	if predicate != "" {
		filter = " AND " + predicate
	}
	return read[hub.Turn](ctx, tx, `SELECT data FROM hub_turns WHERE session=?`+filter+` ORDER BY seq DESC LIMIT 1`, append([]any{id}, args...)...)
}
func branchTurn(ctx context.Context, tx *sql.Tx, id, branch string) (hub.Turn, error) {
	return read[hub.Turn](ctx, tx, `SELECT t.data FROM hub_turns t JOIN hub_attempts a ON a.turn=t.id WHERE t.session=? AND a.session=? AND json_extract(a.data,'$.branch_id')=? ORDER BY t.seq DESC LIMIT 1`, id, id, branch)
}
func (s *Store) BranchTurn(ctx context.Context, id, branch string) (v hub.Turn, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if _, e := detail(ctx, tx, id); e != nil {
			return e
		}
		var e error
		v, e = branchTurn(ctx, tx, id, branch)
		return e
	})
	return
}
func (s *Store) LatestTurnAttempt(ctx context.Context, id string) (turn hub.Turn, attempt hub.Attempt, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		t, e := currentTurn(ctx, tx, id)
		if e != nil {
			return e
		}
		if t.ActiveAttemptID == "" {
			return hub.ErrNotFound
		}
		a, e := read[hub.Attempt](ctx, tx, `SELECT data FROM hub_attempts WHERE id=? AND session=?`, t.ActiveAttemptID, id)
		if e != nil {
			return e
		}
		turn, attempt = t, a
		return nil
	})
	return
}
func (s *Store) BeginWaitResume(ctx context.Context, id, branchID, turnID string, revision uint64) (claim hub.Claim, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if revision == 0 {
		return claim, errors.New("reviewed checkpoint revision required")
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		d, e := detail(ctx, tx, id)
		if e != nil {
			return e
		}
		t, e := currentTurn(ctx, tx, id)
		if e != nil {
			return e
		}
		if d.Session.Status != engine.Waiting || t.ID != turnID || t.Status != engine.Waiting {
			return errors.New("waiting Turn/branch changed before continuation admission")
		}
		previous, e := read[hub.Attempt](ctx, tx, `SELECT data FROM hub_attempts WHERE id=? AND session=?`, t.ActiveAttemptID, id)
		if e != nil {
			return e
		}
		if previous.BranchID != branchID {
			return errors.New("waiting Turn/branch changed before continuation admission")
		}
		b, e := read[hub.Branch](ctx, tx, `SELECT data FROM hub_branches WHERE id=? AND session=?`, branchID, id)
		if e != nil {
			return e
		}
		if previous.Status != engine.Waiting || previous.Wait == nil || previous.Wait.Validate() != nil || revision < previous.Wait.Revision || previous.BranchID != b.ID || previous.NativeSessionID == "" || previous.NativeSessionID != b.NativeSessionID || previous.Target.EngineID != b.Target.EngineID {
			return errors.New("waiting attempt no longer matches its actual native branch")
		}
		settings, e := settings(ctx, tx, id)
		if e != nil {
			return e
		}
		if !settings.DurableWaits {
			return errors.New("durable waits are disabled for this session")
		}
		t.Status, t.EndedAt = hub.Running, 0
		// Continue on the route that reached the checkpoint (a fallback route
		// included), not on whatever the branch's primary route is now.
		b.Target = previous.Target
		a, e := beginAttempt(ctx, tx, d.Session, b, &t)
		if e != nil {
			return e
		}
		d.Session.Status, d.Session.UpdatedAt = hub.Running, now()
		if e = writeSession(ctx, tx, d.Session); e != nil {
			return e
		}
		if e = resumeWorkerTask(ctx, tx, t.ID); e != nil {
			return e
		}
		claim = hub.Claim{Session: d.Session, Branch: b, Turn: t, Attempt: a, WaitRevision: revision}
		return timeline(ctx, tx, id, t.ID, a.ID, hub.TimelineEvent{Kind: hub.TimelineWaitResumed, Text: "Explicit same-Turn continuation from a reviewed native checkpoint; original input/tools are not replayed"})
	})
	return
}
func (s *Store) AbandonWaitingTurn(ctx context.Context, id, branchID, turnID string) (err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.transaction(ctx, func(tx *sql.Tx) error {
		d, e := detail(ctx, tx, id)
		if e != nil {
			return e
		}
		if d.Session.Status == hub.Running {
			return errors.New("abandonment target is no longer the reviewed idle Turn")
		}
		t, e := branchTurn(ctx, tx, id, branchID)
		if e != nil {
			return e
		}
		if t.ID != turnID {
			return errors.New("abandonment target is no longer the reviewed idle Turn")
		}
		if d.Session.Status == engine.Waiting || t.Status == engine.Waiting {
			// A waiting Turn belongs exclusively to its active waiting attempt's
			// branch (which may be a parked cross-engine fallback branch, never
			// the primary branch whose earlier attempt failed).
			latest, latestErr := currentTurn(ctx, tx, id)
			if latestErr != nil || latest.ID != t.ID || latest.ActiveAttemptID == "" {
				return errors.New("abandonment target is no longer the reviewed idle Turn")
			}
			attempt, attemptErr := read[hub.Attempt](ctx, tx, `SELECT data FROM hub_attempts WHERE id=? AND session=?`, latest.ActiveAttemptID, id)
			if attemptErr != nil || attempt.BranchID != branchID {
				return errors.New("abandonment target is no longer the reviewed idle Turn")
			}
		} else if d.Session.ActiveBranchID != branchID {
			// Permit abandoning an interrupted non-waiting Turn on a parked
			// fallback branch only when it is the latest Turn's waiting-checkpoint
			// attempt, without letting an unrelated branch borrow another Turn.
			latest, latestErr := currentTurn(ctx, tx, id)
			if latestErr != nil || latest.ID != t.ID || latest.ActiveAttemptID == "" {
				return errors.New("abandonment target is no longer the reviewed idle Turn")
			}
			attempt, attemptErr := read[hub.Attempt](ctx, tx, `SELECT data FROM hub_attempts WHERE id=? AND session=?`, latest.ActiveAttemptID, id)
			if attemptErr != nil || attempt.BranchID != branchID || attempt.Wait == nil {
				return errors.New("abandonment target is no longer the reviewed idle Turn")
			}
		}
		if t.Status != engine.Waiting {
			return timeline(ctx, tx, id, t.ID, t.ActiveAttemptID, hub.TimelineEvent{Kind: hub.TimelineWaitAbandoned, Text: "Reviewed native checkpoint reset after interrupted execution; prior product outcome and effects are retained, external work was not cancelled"})
		} // Reconcile only the product waiting edge after a native reset.
		t.Status, t.EndedAt = engine.Interrupted, now()
		d.Session.Status, d.Session.UpdatedAt = engine.Interrupted, now()
		if e = writeTurn(ctx, tx, t); e != nil {
			return e
		}
		if e = writeSession(ctx, tx, d.Session); e != nil {
			return e
		}
		if e = settleWorkerTask(ctx, tx, t); e != nil {
			return e
		}
		if e = settleAutomation(ctx, tx, t); e != nil {
			return e
		}
		return timeline(ctx, tx, id, t.ID, t.ActiveAttemptID, hub.TimelineEvent{Kind: hub.TimelineWaitAbandoned, Text: "Reviewed native checkpoint reset; effects were not undone and external work was not cancelled"})
	})
}

var _ hub.WaitStore = (*Store)(nil)
var _ hub.WaitingAttemptStore = (*Store)(nil)
