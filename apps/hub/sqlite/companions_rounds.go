package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"reflect"

	"github.com/QuincySx/Alva/apps/hub"
)

func companionRound(ctx context.Context, q querier, owner, id string) (hub.CompanionRound, error) {
	r, err := read[hub.CompanionRound](ctx, q, `SELECT data FROM hub_companion_rounds WHERE owner=? AND id=?`, owner, id)
	if err != nil {
		return r, err
	}
	if r.ID != id || r.OwnerID != owner || !r.ValidContextSelection() || !r.ValidParallelAdmissions() || r.Revision == 0 || r.NextMember < 0 || r.NextMember > len(r.Members) {
		return hub.CompanionRound{}, errors.New("companion round progress is corrupt")
	}
	return r, nil
}
func (s *Store) CompanionRound(ctx context.Context, owner, id string) (out hub.CompanionRound, err error) {
	defer func() { err = normalizeStoreError(err) }()
	return companionRound(ctx, s.db, owner, id)
}
func writeCompanionRound(ctx context.Context, tx *sql.Tx, r hub.CompanionRound) error {
	b, err := body(r)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE hub_companion_rounds SET status=?,data=? WHERE owner=? AND id=?`, r.Status, b, r.OwnerID, r.ID)
	return err
}

// An admission batch is frozen before any model call. Only the next
// recorded slot may move into the normal one-at-a-time publication path.
// The TurnIDs are supplied by BeginComposerTurn, not by progress writes.
func validParallelProgress(a, b hub.CompanionRound) bool {
	if !b.ValidParallelAdmissions() {
		return false
	}
	if reflect.DeepEqual(a.Parallel, b.Parallel) {
		return true
	}
	if len(a.Parallel) == 0 {
		if b.Stage != "ready" || b.Status != "running" || len(b.Parallel) < 2 || b.Parallel[0].Slot != a.NextMember || a.ParallelEnd() != a.NextMember+len(b.Parallel) {
			return false
		}
		for _, pending := range b.Parallel {
			if pending.TurnID != "" {
				return false
			}
		}
		return true
	}
	if a.Stage != "ready" || len(b.Parallel) != len(a.Parallel)-1 || len(b.Parallel) > 0 && !reflect.DeepEqual(a.Parallel[1:], b.Parallel) {
		return false
	}
	first := a.Parallel[0]
	return first.Slot == a.NextMember && b.ActiveBranchID == first.BranchID && b.BeforeTurnID == first.BeforeTurnID &&
		b.PendingPromptSHA256 == first.PromptSHA256 && b.ActiveTurnID == first.TurnID &&
		(first.TurnID != "" && b.Stage == "executing" || first.TurnID == "" && b.Stage == "admitting")
}

func sameCompanionRound(a, b hub.CompanionRound) bool {
	if a.ID != b.ID || a.OwnerID != b.OwnerID || a.GroupID != b.GroupID || a.GroupRevision != b.GroupRevision || a.ContextMode != b.ContextMode || a.Prompt != b.Prompt || a.CreatedAt != b.CreatedAt {
		return false
	}
	if !b.ValidContextSelection() || !validParallelProgress(a, b) || b.Blackboard.Validate() != nil {
		return false
	}
	if len(b.Members) == 0 || len(b.Members) > hub.MaxCompanionRoundSteps || b.RevisionCycle < a.RevisionCycle || b.RevisionCycle > hub.MaxCompanionRefineRevisions {
		return false
	}
	// Freeze the decision with the first successful Turn before publishing
	// its reply. Recovery can never select again or change the recipient set.
	if a.SelectionSource != b.SelectionSource || a.SelectedMode != b.SelectedMode {
		if a.SelectionSource != "" || a.NextMember != 0 || b.Stage != "publishing" || b.Status != "running" ||
			a.ActiveTurnID == "" || a.ActiveTurnID != b.ActiveTurnID || a.ActiveBranchID != b.ActiveBranchID {
			return false
		}
	}
	if !reflect.DeepEqual(a.Members, b.Members) || !reflect.DeepEqual(a.Roster, b.Roster) ||
		a.BaseMembers != b.BaseMembers || a.RevisionCycle != b.RevisionCycle || a.RouteSkipped != b.RouteSkipped {
		if !validDynamicRoundMutation(a, b) {
			return false
		}
	}
	// Blackboard updates are monotonic and only occur when publishing a completed reply.
	if !reflect.DeepEqual(a.Blackboard, b.Blackboard) {
		if b.Stage != "publishing" || b.Status != "running" || a.ActiveTurnID == "" || a.ActiveTurnID != b.ActiveTurnID {
			return false
		}
		if a.Blackboard != nil && (b.Blackboard == nil || b.Blackboard.Version < a.Blackboard.Version) {
			return false
		}
	}
	// Frozen citations are immutable once frozen; initial freeze must occur before member 0 completes.
	if a.KnowledgeFrozen {
		if !b.KnowledgeFrozen || !reflect.DeepEqual(a.KnowledgeCitations, b.KnowledgeCitations) {
			return false
		}
	} else if b.KnowledgeFrozen {
		if a.NextMember != 0 {
			return false
		}
	} else if len(b.KnowledgeCitations) > 0 {
		return false
	}
	// Recorded deliveries are strictly append-only.
	if len(b.KnowledgeDeliveries) < len(a.KnowledgeDeliveries) {
		return false
	}
	for i := range a.KnowledgeDeliveries {
		if a.KnowledgeDeliveries[i] != b.KnowledgeDeliveries[i] {
			return false
		}
	}
	return true
}

// validDynamicRoundMutation checks that any change to Members/Roster/RevisionCycle
// occurs exclusively during the atomic "publishing" commit of an active turn and
// only reuses already-authorized member conversations from the round.
func validDynamicRoundMutation(a, b hub.CompanionRound) bool {
	if b.Stage != "publishing" || b.Status != "running" || a.ActiveTurnID == "" || a.ActiveTurnID != b.ActiveTurnID || a.ActiveBranchID != b.ActiveBranchID {
		return false
	}
	// Already-executed prefix (including current slot a.NextMember) is immutable.
	if len(b.Members) <= a.NextMember || !reflect.DeepEqual(a.Members[:a.NextMember+1], b.Members[:a.NextMember+1]) {
		return false
	}
	allowed := make(map[string]hub.CompanionConversation, len(a.Members)+len(a.Roster))
	for _, m := range a.Members {
		allowed[m.CompanionID+"\x00"+m.SessionID] = m
	}
	for _, m := range a.Roster {
		allowed[m.CompanionID+"\x00"+m.SessionID] = m
	}
	for _, m := range b.Members {
		orig, ok := allowed[m.CompanionID+"\x00"+m.SessionID]
		if !ok || !reflect.DeepEqual(orig, m) {
			return false
		}
	}
	if len(a.Roster) > 0 && !reflect.DeepEqual(a.Roster, b.Roster) {
		return false
	}
	if len(a.Roster) == 0 && len(b.Roster) > 0 {
		// Auto-selecting handoff freezes the original Members as Roster at slot 0.
		if a.NextMember != 0 || !reflect.DeepEqual(a.Members, b.Roster) {
			return false
		}
	}
	mode := b.EffectiveContextMode()
	switch mode {
	case hub.CompanionContextTriage:
		// Triage only trims future members after slot 0.
		return a.NextMember == 0 && len(b.Members) <= len(a.Members) && b.RevisionCycle == 0
	case hub.CompanionContextRefine:
		// Refine may append at most one full base pass per revision cycle.
		if b.RevisionCycle > a.RevisionCycle+1 || b.RevisionCycle > hub.MaxCompanionRefineRevisions {
			return false
		}
		if b.BaseMembers < 0 || b.BaseMembers > len(b.Members) {
			return false
		}
		return true
	case hub.CompanionContextHandoff:
		// Handoff may append at most 1 next speaker (or keep/trim on auto->handoff).
		if len(a.Roster) > 0 && len(b.Members) > len(a.Members)+1 {
			return false
		}
		return len(b.Members) <= hub.MaxCompanionHandoffHops+1
	default:
		return false
	}
}
func (s *Store) SaveCompanionRoundProgress(ctx context.Context, owner string, next hub.CompanionRound, expected uint64) (out hub.CompanionRound, err error) {
	defer func() { err = normalizeStoreError(err) }()
	for _, c := range next.KnowledgeCitations {
		if err = c.Validate(); err != nil {
			return out, err
		}
	}
	for _, d := range next.KnowledgeDeliveries {
		if err = d.Validate(); err != nil {
			return out, err
		}
	}
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		old, e := companionRound(ctx, tx, owner, next.ID)
		if e != nil {
			return e
		}
		if old.Revision != expected || !sameCompanionRound(old, next) || next.NextMember != old.NextMember {
			return hub.ErrCompanionConflict
		}
		if old.Status == "completed" || old.Status == "cancelled" || old.Status == "failed" {
			return hub.ErrCompanionConflict
		}
		switch next.Status {
		case "running", "waiting", "interrupted", "unknown":
		default:
			return errors.New("invalid live round progress")
		}
		switch next.Stage {
		case "ready", "admitting", "executing", "waiting", "publishing", "unknown":
		default:
			return errors.New("invalid round stage")
		}
		next.OwnerID = owner
		next.Revision = expected + 1
		next.EndedAt = 0
		if e = writeCompanionRound(ctx, tx, next); e != nil {
			return e
		}
		out = next
		return nil
	})
	return out, err
}
func (s *Store) PublishCompanionReply(ctx context.Context, owner, id string, expected uint64, message hub.CompanionMessage) (out hub.CompanionRound, err error) {
	defer func() { err = normalizeStoreError(err) }()
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		r, e := companionRound(ctx, tx, owner, id)
		if e != nil {
			return e
		}
		if r.Revision != expected || r.Status != "running" || r.NextMember >= len(r.Members) || r.Stage != "publishing" {
			return hub.ErrCompanionConflict
		}
		c := r.Members[r.NextMember]
		wantID := hub.CompanionRoundMessageID(r.ID, r.Members, r.NextMember)
		if message.ID != wantID || message.RoundID != r.ID || message.CompanionID != c.CompanionID || message.SessionID != c.SessionID || message.TurnID != r.ActiveTurnID || message.GroupID != r.GroupID || message.GroupRevision != r.GroupRevision {
			return hub.ErrCompanionConflict
		}
		if e = appendCompanionMessage(ctx, tx, owner, message); e != nil {
			return e
		}
		r.NextMember++
		r.Revision++
		r.Stage = "ready"
		r.ActiveTurnID = ""
		r.ActiveBranchID = ""
		r.BeforeTurnID = ""
		r.PendingPromptSHA256 = ""
		if e = writeCompanionRound(ctx, tx, r); e != nil {
			return e
		}
		out = r
		return nil
	})
	return out, err
}
