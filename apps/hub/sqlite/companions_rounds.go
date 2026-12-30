package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"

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
	// Only PublishCompanionReply can advance a published decision to
	// another slot. Recovery may rebind the operation, not rewind the plan.
	if a.Stage == "publishing" && (b.Stage != a.Stage || a.ActiveBranchID != b.ActiveBranchID || a.ActiveTurnID != b.ActiveTurnID) {
		return false
	}
	// Freeze the decision with the first successful Turn before publishing
	// its reply. Recovery can never select again or change the recipient set.
	if a.SelectionSource != b.SelectionSource || a.SelectedMode != b.SelectedMode {
		if a.SelectionSource != "" || a.NextMember != 0 || !firstCompanionPublication(a, b) {
			return false
		}
	}
	if !reflect.DeepEqual(a.Members, b.Members) || !reflect.DeepEqual(a.Roster, b.Roster) ||
		a.BaseMembers != b.BaseMembers || a.RevisionCycle != b.RevisionCycle || a.RouteSkipped != b.RouteSkipped {
		if !validDynamicRoundMutation(a, b) {
			return false
		}
	}
	if !reflect.DeepEqual(a.Blackboard, b.Blackboard) && !validBlackboardAppend(a, b) {
		return false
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

func firstCompanionPublication(a, b hub.CompanionRound) bool {
	return a.Stage != "publishing" && b.Stage == "publishing" && b.Status == "running" &&
		a.NextMember >= 0 && a.NextMember < len(a.Members) && a.NextMember == b.NextMember &&
		a.ActiveTurnID != "" && a.ActiveTurnID == b.ActiveTurnID && a.ActiveBranchID == b.ActiveBranchID
}

func validBlackboardAppend(a, b hub.CompanionRound) bool {
	if !firstCompanionPublication(a, b) || b.EffectiveContextMode() != hub.CompanionContextBlackboard || b.Blackboard == nil {
		return false
	}
	before, after := a.Blackboard, b.Blackboard
	if before == nil {
		before = &hub.CompanionBlackboard{}
	}
	appended := false
	valid := func(prev, next []hub.CompanionBlackboardEntry) bool {
		if len(prev) > len(next) || !slices.Equal(prev, next[:len(prev)]) {
			return false
		}
		for _, entry := range next[len(prev):] {
			if entry.Slot != a.NextMember || entry.Author != a.Members[a.NextMember].Profile.Name {
				return false
			}
			appended = true
		}
		return true
	}
	return after.Version == before.Version+1 && valid(before.Facts, after.Facts) && valid(before.Decisions, after.Decisions) &&
		valid(before.Blockers, after.Blockers) && valid(before.Artifacts, after.Artifacts) && appended
}

// Each mode has a single legal way to change a frozen plan. Mere membership
// in the approved set cannot authorize a duplicate or reordered execution.
func validDynamicRoundMutation(a, b hub.CompanionRound) bool {
	if !firstCompanionPublication(a, b) || len(b.Members) <= a.NextMember || a.RouteSkipped {
		return false
	}
	mode := b.EffectiveContextMode()
	if mode != hub.CompanionContextRefine && (a.BaseMembers != b.BaseMembers || a.RevisionCycle != b.RevisionCycle) {
		return false
	}
	switch mode {
	case hub.CompanionContextTriage:
		// Slot zero may retain an ordered subsequence, including no specialists.
		if a.NextMember != 0 || !b.RouteSkipped || len(b.Members) >= len(a.Members) ||
			!reflect.DeepEqual(a.Members[0], b.Members[0]) {
			return false
		}
		roster := a.Roster
		if a.ContextMode == hub.CompanionContextAuto && len(b.Members) == 1 {
			roster = a.Members
		}
		if !reflect.DeepEqual(roster, b.Roster) {
			return false
		}
		next := 1
		for _, m := range a.Members[1:] {
			if next < len(b.Members) && reflect.DeepEqual(m, b.Members[next]) {
				next++
			}
		}
		return next == len(b.Members)
	case hub.CompanionContextHandoff:
		prefix, roster := a.Members, a.Roster
		if len(roster) == 0 && a.ContextMode == hub.CompanionContextAuto && a.NextMember == 0 && len(prefix) > 1 {
			prefix, roster = prefix[:1], prefix
		}
		if len(prefix) != a.NextMember+1 || !reflect.DeepEqual(roster, b.Roster) ||
			!reflect.DeepEqual(prefix, b.Members[:len(prefix)]) || len(b.Members) > hub.MaxCompanionHandoffHops+1 {
			return false
		}
		if len(b.Members) == len(prefix) {
			return b.RouteSkipped == (len(roster) > len(prefix))
		}
		if b.RouteSkipped || len(b.Members) != len(prefix)+1 {
			return false
		}
		next := b.Members[len(prefix)]
		return next.CompanionID != prefix[a.NextMember].CompanionID && slices.ContainsFunc(roster, func(m hub.CompanionConversation) bool { return reflect.DeepEqual(m, next) })
	case hub.CompanionContextRefine:
		base := a.BaseMembers
		if base == 0 {
			base = len(a.Members)
		}
		if base < 2 || base > len(a.Members) || len(a.Members) != base*(a.RevisionCycle+1) ||
			a.NextMember != len(a.Members)-1 || !reflect.DeepEqual(a.Roster, b.Roster) || !reflect.DeepEqual(a.Members, b.Members[:len(a.Members)]) {
			return false
		}
		if b.RouteSkipped {
			return len(b.Members) == len(a.Members) && a.RevisionCycle == b.RevisionCycle && a.BaseMembers == b.BaseMembers
		}
		return b.BaseMembers == base && b.RevisionCycle == a.RevisionCycle+1 &&
			reflect.DeepEqual(a.Members[:base], b.Members[len(a.Members):])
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
		if r.ActiveTurnID == "" || message.Author != c.Profile.Name || message.Status != "completed" || strings.TrimSpace(message.Text) == "" ||
			message.ID != wantID || message.RoundID != r.ID || message.CompanionID != c.CompanionID || message.SessionID != c.SessionID || message.TurnID != r.ActiveTurnID || message.GroupID != r.GroupID || message.GroupRevision != r.GroupRevision {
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
