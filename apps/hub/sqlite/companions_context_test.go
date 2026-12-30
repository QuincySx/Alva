package sqlite

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestCompanionContextModeSurvivesRestart(t *testing.T) {
	ctx, dir := t.Context(), filepath.Join(t.TempDir(), "product")
	store, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if store != nil {
			_ = store.Close()
		}
	})
	member := companionProfile(t, store, "writer")
	g := hub.CompanionGroup{OwnerID: member.OwnerID, Name: "release", Workspace: t.TempDir(), Members: []string{member.ID},
		ReplyMode: "all", ReplyLimit: 1, Enabled: true, ContextMode: "invalid"}
	if _, err = store.SaveCompanionGroup(ctx, g, 0); err == nil {
		t.Fatal("unknown context mode accepted")
	}
	g.ContextMode = hub.CompanionContextBoard
	g, err = store.SaveCompanionGroup(ctx, g, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.BeginCompanionRound(ctx, g.OwnerID, g.ID, g.Revision, "check release", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.CompanionGroup(ctx, g.OwnerID, g.ID)
	if err != nil || saved.ContextMode != hub.CompanionContextBoard {
		t.Fatal(saved, err)
	}
	interrupted, err := store.CompanionRound(ctx, g.OwnerID, r.ID)
	if err != nil || interrupted.Status != "interrupted" || interrupted.ContextMode != saved.ContextMode {
		t.Fatal(interrupted, err)
	}
	saved.ContextMode = hub.CompanionContextRelay
	if _, err = store.SaveCompanionGroup(ctx, saved, saved.Revision); err == nil {
		t.Fatal("interrupted round lost its policy", err)
	}
	if err = store.FinishCompanionRound(ctx, g.OwnerID, r.ID, "cancelled", ""); err != nil {
		t.Fatal(err)
	}
	updated, err := store.SaveCompanionGroup(ctx, saved, saved.Revision)
	if err != nil || updated.ScopeRevision != g.ScopeRevision || updated.ContextMode != hub.CompanionContextRelay {
		t.Fatal(updated, err)
	}
	old, err := store.CompanionRound(ctx, g.OwnerID, r.ID)
	if err != nil || old.ContextMode != hub.CompanionContextBoard {
		t.Fatal("completed round was relabeled", err)
	}
}

func TestCompanionAutoSelectionSurvivesRestart(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		mode         hub.CompanionContextMode
	}{
		{"history", "model", hub.CompanionContextHistory},
		{"board", "model", hub.CompanionContextBoard},
		{"fallback", "fallback", hub.CompanionContextIndependent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, dir := t.Context(), filepath.Join(t.TempDir(), "product")
			store, err := Open(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if store != nil {
					_ = store.Close()
				}
			})
			first := companionProfile(t, store, "writer")
			second := companionProfile(t, store, "reviewer")
			g, err := store.SaveCompanionGroup(ctx, hub.CompanionGroup{
				OwnerID: first.OwnerID, Name: "review", Workspace: t.TempDir(), Members: []string{first.ID, second.ID},
				ReplyMode: "all", ReplyLimit: 2, Enabled: true, ContextMode: hub.CompanionContextAuto,
			}, 0)
			if err != nil {
				t.Fatal(err)
			}
			r, err := store.BeginCompanionRound(ctx, g.OwnerID, g.ID, g.Revision, "check release", nil)
			if err != nil || r.ContextMode != hub.CompanionContextAuto || r.SelectionSource != "" || r.SelectedMode != "" {
				t.Fatalf("expected pending auto round: %+v %v", r, err)
			}
			reject := func(reason string, next hub.CompanionRound) {
				t.Helper()
				if _, err := store.SaveCompanionRoundProgress(ctx, g.OwnerID, next, next.Revision); !errors.Is(err, hub.ErrCompanionConflict) {
					t.Fatalf("%s: expected conflict, got %v", reason, err)
				}
			}
			choice := r
			choice.Stage, choice.SelectionSource, choice.SelectedMode = "publishing", tc.source, tc.mode
			reject("missing active turn", choice)
			member := r.Members[0]
			claim, err := store.BeginTurn(ctx, member.SessionID, r.Prompt)
			if err != nil {
				t.Fatal(err)
			}
			choice.ActiveTurnID = claim.Turn.ID
			reject("turn and selection in the same write", choice)
			r.Stage, r.ActiveBranchID, r.ActiveTurnID = "executing", claim.Branch.ID, claim.Turn.ID
			r, err = store.SaveCompanionRoundProgress(ctx, g.OwnerID, r, r.Revision)
			if err != nil {
				t.Fatal(err)
			}
			choice = r
			choice.SelectionSource, choice.SelectedMode = tc.source, tc.mode
			reject("selection before publishing", choice)
			complete(t, store, claim, "native-writer")
			r.Stage = "publishing"
			reject("publishing without selection", r)
			choice.Stage, choice.ActiveTurnID = "publishing", "another-turn"
			reject("different active turn", choice)
			choice.ActiveTurnID = claim.Turn.ID
			r, err = store.SaveCompanionRoundProgress(ctx, g.OwnerID, choice, choice.Revision)
			if err != nil {
				t.Fatal(err)
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			store, err = Open(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			r, err = store.CompanionRound(ctx, g.OwnerID, r.ID)
			if err != nil || r.Status != "interrupted" || r.Stage != "publishing" || r.ActiveTurnID != claim.Turn.ID ||
				r.ContextMode != hub.CompanionContextAuto || r.SelectionSource != tc.source || r.SelectedMode != tc.mode {
				t.Fatalf("lost frozen selection: %+v %v", r, err)
			}
			r.Status = "running"
			changed := r
			changed.SelectionSource, changed.SelectedMode = "model", hub.CompanionContextRelay
			reject("reselect after restart", changed)
			changed.Stage, changed.SelectionSource, changed.SelectedMode = "executing", "", ""
			reject("reset to pending", changed)
			r, err = store.SaveCompanionRoundProgress(ctx, g.OwnerID, r, r.Revision)
			if err != nil {
				t.Fatal(err)
			}
			reply := hub.CompanionMessage{
				ID: r.ID + "-" + first.ID, RoundID: r.ID, GroupID: g.ID, GroupRevision: g.ScopeRevision,
				CompanionID: first.ID, Author: first.Name, Text: "ready", SessionID: member.SessionID,
				TurnID: claim.Turn.ID, Status: "completed", CreatedAt: r.CreatedAt,
			}
			for label, mutate := range map[string]func(*hub.CompanionMessage){
				"wrong author":  func(m *hub.CompanionMessage) { m.Author = "different member" },
				"blank reply":   func(m *hub.CompanionMessage) { m.Text = " \n " },
				"failed result": func(m *hub.CompanionMessage) { m.Status = "failed" },
				"other turn":    func(m *hub.CompanionMessage) { m.TurnID = "not-original" },
			} {
				bad := reply
				mutate(&bad)
				if _, err := store.PublishCompanionReply(ctx, g.OwnerID, r.ID, r.Revision, bad); !errors.Is(err, hub.ErrCompanionConflict) {
					t.Fatalf("accepted %s: %v", label, err)
				}
			}
			r, err = store.PublishCompanionReply(ctx, g.OwnerID, r.ID, r.Revision, reply)
			if err != nil || r.NextMember != 1 || r.SelectionSource != tc.source || r.SelectedMode != tc.mode {
				t.Fatalf("selection did not reach second member: %+v %v", r, err)
			}
			r.SelectionSource, r.SelectedMode = "model", hub.CompanionContextRelay
			reject("reselect for second member", r)
		})
	}
}
