package sqlite

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestCompanionParallelAdmissionFrozenWithActualTurn(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "product")
	store, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if store != nil {
			_ = store.Close()
		}
	}()
	owner := hub.LocalCompanionOwner
	ids := []string{}
	for _, name := range []string{"A", "B", "judge"} {
		p := companionProfile(t, store, name)
		ids = append(ids, p.ID)
	}
	g, err := store.SaveCompanionGroup(ctx, hub.CompanionGroup{OwnerID: owner, Name: "admission", Workspace: t.TempDir(), ContextMode: hub.CompanionContextVote, Members: ids, ReplyMode: "all", ReplyLimit: 3, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.BeginCompanionRound(ctx, owner, g.ID, g.Revision, "vote", nil)
	if err != nil {
		t.Fatal(err)
	}
	var pending []hub.CompanionAdmission
	for i, c := range r.Members {
		d, err := store.Detail(ctx, c.SessionID)
		if err != nil {
			t.Fatal(err)
		}
		pending = append(pending, hub.CompanionAdmission{Slot: i, BranchID: d.Session.ActiveBranchID, PromptSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("proposal")))})
	}
	conflict := func(next hub.CompanionRound) {
		t.Helper()
		if _, e := store.SaveCompanionRoundProgress(ctx, owner, next, next.Revision); !errors.Is(e, hub.ErrCompanionConflict) {
			t.Fatalf("accepted invalid progress: %v", e)
		}
	}
	r.Parallel = pending
	conflict(r) // judge is not a candidate
	r.Parallel = pending[:2]
	bad := r
	bad.Parallel = slices.Clone(r.Parallel)
	bad.Parallel[0].TurnID = "invented"
	conflict(bad)
	r, err = store.SaveCompanionRoundProgress(ctx, owner, r, r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	sid := r.Members[0].SessionID
	branch := r.Parallel[0].BranchID
	if _, err = store.BeginTurnOnBranch(ctx, sid, branch, "different"); !errors.Is(err, hub.ErrCompanionConflict) {
		t.Fatalf("wrong prompt admitted: %v", err)
	}
	claim, err := store.BeginTurnOnBranch(ctx, sid, branch, "proposal")
	if err != nil {
		t.Fatal(err)
	}
	conflict(r) // stale progress must not wipe the just-admitted TurnID
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err = store.CompanionRound(ctx, owner, r.ID)
	if err != nil || len(r.Parallel) != 2 || r.Parallel[0].TurnID != claim.Turn.ID || r.Parallel[1].TurnID != "" {
		t.Fatal("cold reopen lost admission", err)
	}
	for _, change := range []func(*hub.CompanionRound){
		func(r *hub.CompanionRound) { r.Parallel = nil },
		func(r *hub.CompanionRound) { r.Parallel[1].BranchID = branch },
		func(r *hub.CompanionRound) { r.Parallel[1].Slot = 0 },
		func(r *hub.CompanionRound) { r.Parallel[0].TurnID = "substitute" },
		func(r *hub.CompanionRound) {
			r.Stage = "executing"
			r.Parallel = r.Parallel[1:]
			r.ActiveTurnID = "other"
		},
	} {
		bad = r
		bad.Parallel = slices.Clone(r.Parallel)
		change(&bad)
		conflict(bad)
	}
}
