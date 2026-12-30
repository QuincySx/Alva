package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/interaction"
	"github.com/QuincySx/Alva/integration/engine"
)

// Two unrelated decisions park at the same time as a third member finishes.
// After each reopen the original answers and every other sibling must survive.
func TestCompanionParallelWaitsReopenInSlotOrder(t *testing.T) {
	t.Run("continue", func(t *testing.T) { parallelWaits(t, false, false) })
	t.Run("abandon", func(t *testing.T) { parallelWaits(t, true, false) })
	t.Run("stop", func(t *testing.T) { parallelWaits(t, true, true) })
}

func parallelWaits(t *testing.T, abandon, stop bool) {
	ctx := t.Context()
	names := []string{"askOne", "askTwo", "finished", "judge"}
	var calls [4]atomic.Int32
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&raw); err != nil {
			http.Error(w, "bad request", 400)
			return
		}
		request := string(raw)
		for i, name := range names {
			if !strings.Contains(request, "You are: "+name+"]") {
				continue
			}
			n := calls[i].Add(1)
			if !strings.Contains(request, "BATCH-POLICY-82") {
				t.Errorf("%s missing frozen knowledge", name)
			}
			if i < 2 && n == 1 {
				waitReply(w, "ask_human", `{"header":"Review","question":"Approve `+name+`?"}`, "")
				return
			}
			if stop && i == 2 && n == 1 {
				select {
				case <-r.Context().Done():
				case <-time.After(30 * time.Second):
					t.Error("worker request not cancelled")
				}
				close(stopped)
				return
			}
			if i == 3 {
				for _, member := range names[:3] {
					if strings.Count(request, "reply-"+member) != 1 {
						t.Errorf("judge missing or duplicated %s", member)
					}
				}
			}
			waitReply(w, "", "", "reply-"+name)
			return
		}
		t.Error("could not identify speaker")
		waitReply(w, "", "", "unknown")
	}))
	defer server.Close()
	cfg := waitConfig(t, server.URL)
	cfg.OpenStores = LocalStores
	var app *Application
	open := func() {
		t.Helper()
		if app != nil {
			closeApp(t, app)
		}
		a, err := Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		app = a
	}
	open()
	defer func() { closeApp(t, app) }()
	ids := []string{}
	owner := hub.LocalCompanionOwner
	for _, name := range names {
		p, err := app.Service.SaveCompanionProfile(ctx, hub.CompanionProfile{OwnerID: owner, Name: name, Enabled: true, Target: app.Targets[0]}, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	g, err := app.Service.SaveCompanionGroup(ctx, hub.CompanionGroup{OwnerID: owner, Name: "parallel", ContextMode: hub.CompanionContextVote, Members: ids, ReplyMode: "all", ReplyLimit: 4, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.Service.Companions.AddKnowledgeNote(ctx, owner, g.ID, "批次标准", "BATCH-POLICY-82", g.Revision); err != nil {
		t.Fatal(err)
	}
	store := app.Store.(hub.CompanionStore)
	for _, id := range ids[:2] {
		c, err := store.OpenCompanionConversation(ctx, owner, id, g.ID, g.Revision, g.Workspace)
		if err != nil {
			t.Fatal(err)
		}
		if err = app.Service.SetToolEnabled(ctx, c.SessionID, "interaction", true, false); err != nil {
			t.Fatal(err)
		}
		if err = app.Service.EnableDurableWaits(ctx, c.SessionID, true); err != nil {
			t.Fatal(err)
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var r hub.CompanionRound
	if stop {
		done := make(chan struct{})
		var ended hub.CompanionRound
		var runErr error
		go func() {
			defer close(done)
			ended, runErr = app.Service.RunCompanionGroup(runCtx, owner, g.ID, g.Revision, "核对批次标准再投票", nil, true)
		}()
		deadline := time.Now().Add(20 * time.Second)
		for {
			if time.Now().After(deadline) {
				cancel()
				<-done
				t.Fatal("no simultaneous checkpoints", runErr)
			}
			rounds, e := app.Service.Companions.Rounds(ctx, owner, g.ID, g.ScopeRevision, 1)
			if e == nil && calls[2].Load() == 1 && len(rounds) == 1 && len(rounds[0].Parallel) == 3 {
				r = rounds[0]
				if !app.Runtime.SessionActive(r.Members[0].SessionID) && !app.Runtime.SessionActive(r.Members[1].SessionID) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		active, checkErr := app.Service.ReviewCompanionRound(ctx, owner, r.ID)
		if checkErr != nil || !active.InFlight || len(active.Pending) != 3 {
			t.Errorf("live operation not visible: %+v %v", active.Pending, checkErr)
		}
		err = app.Service.StopCompanionGroup(ctx, owner, g.ID, r.ID, r.Revision, r.OperationID)
		if err != nil {
			cancel()
		}
		<-done
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Fatal("missing cancellation", err)
		}
		if err != nil || !errors.Is(runErr, context.Canceled) || app.Runtime.SessionActive(r.Members[2].SessionID) {
			t.Fatal("did not join execution", err, runErr)
		}
		r = ended
		if r.Status != "interrupted" || len(r.Parallel) != 3 || r.EndedAt != 0 {
			t.Fatalf("stop buried two live checkpoints: status=%s receipts=%d", r.Status, len(r.Parallel))
		}
	} else {
		r, err = app.Service.RunCompanionGroup(runCtx, owner, g.ID, g.Revision, "核对批次标准再投票", nil, true)
	}
	if err != nil || !stop && (r.Status != "waiting" || len(r.Parallel) != 2) || len(r.KnowledgeDeliveries) != 3 {
		t.Fatalf("first wait %s at %d pending=%d deliveries=%d err=%v", r.Status, r.NextMember, len(r.Parallel), len(r.KnowledgeDeliveries), err)
	}
	turns := []string{r.ActiveTurnID, r.Parallel[0].TurnID, r.Parallel[1].TurnID}
	if stop {
		turns = []string{r.Parallel[0].TurnID, r.Parallel[1].TurnID, r.Parallel[2].TurnID}
	}
	open()
	review, err := app.Service.ReviewCompanionRound(ctx, owner, r.ID)
	if err != nil || review.InFlight || len(review.Pending) != 3 || review.Wait == nil || review.Wait.TurnID != turns[0] {
		t.Fatalf("review did not locate original waits: %+v, %v", review.Pending, err)
	}
	for i, slot := range review.Pending {
		if slot.Slot != i || slot.Checkpoint != (i < 2) || i < 2 && slot.Status != engine.Waiting ||
			i == 2 && !stop && slot.Status != engine.Succeeded || i == 2 && stop && slot.Status == engine.Succeeded {
			t.Fatalf("wrong member state %d: %+v", i, slot)
		}
	}
	if abandon {
		for i := range 2 {
			sid := r.Members[i].SessionID
			view, err := app.Service.Waits(ctx, sid)
			if err != nil || view.TurnID != turns[i] {
				t.Fatal("missing original checkpoint", i, err)
			}
			if err = app.Service.AbandonWait(ctx, sid, waitTarget(view)); err != nil {
				t.Fatal(err)
			}
			updated, err := app.Service.ReviewCompanionRound(ctx, owner, r.ID)
			if err != nil || len(updated.Pending) != 3 || updated.Pending[0].Checkpoint || updated.Pending[1].Checkpoint != (i == 0) {
				t.Fatalf("stale pending list after abandon %d: %+v %v", i, updated.Pending, err)
			}
			closed, err := app.Service.TerminateCompanionGroup(ctx, owner, r.ID, r.Revision, true)
			if i == 0 && err == nil {
				t.Fatal("a sibling is still waiting but the group was terminated")
			}
			if i == 1 && (err != nil || closed.Status != "cancelled") {
				t.Fatal("termination failed after both checkpoints were released", err)
			}
		}
		for i, n := range []int32{1, 1, 1, 0} {
			if calls[i].Load() != n {
				t.Error("termination replayed work", i)
			}
		}
		return
	}
	for i := range 2 {
		if r.NextMember != i || r.ActiveTurnID != turns[i] || turns[i] == "" || r.Status != "waiting" {
			t.Fatalf("lost original wait %d", i)
		}
		open()
		review, err := app.Service.ReviewCompanionRound(ctx, owner, r.ID)
		if err != nil || review.Wait == nil || review.Wait.TurnID != turns[i] || len(review.Wait.Snapshot.State.Requests) != 1 {
			t.Fatalf("wrong checkpoint %d: %v", i, err)
		}
		text := "confirmed-" + names[i]
		answer, _ := json.Marshal(interaction.Answer{Text: &text})
		resolveFirst(t, app, r.Members[i].SessionID, *review.Wait, string(answer))
		if calls[i].Load() != 1 || calls[2].Load() != 1 || calls[3].Load() != 0 {
			t.Fatal("reopen or approval started a model")
		}
		review, err = app.Service.ReviewCompanionRound(ctx, owner, r.ID)
		if err != nil || review.Wait == nil || !review.Wait.CanResume {
			t.Fatal("cannot resume after decision", err)
		}
		target := waitTarget(*review.Wait)
		r, err = app.Service.ContinueCompanionGroup(ctx, owner, r.ID, review.Round.Revision, &target, true)
		if err != nil {
			t.Fatal(err)
		}
	}
	if r.Status != "completed" || r.NextMember != 4 || len(r.Parallel) != 0 || len(r.KnowledgeDeliveries) != 4 {
		t.Fatalf("end %s at %d pending=%d deliveries=%d", r.Status, r.NextMember, len(r.Parallel), len(r.KnowledgeDeliveries))
	}
	open()
	ms, err := app.Service.Companions.Messages(ctx, owner, g.ID, g.ScopeRevision, 10)
	if err != nil || len(ms) != 5 {
		t.Fatal("missing messages", len(ms), err)
	}
	for i, n := range []int32{2, 2, 1, 1} {
		if calls[i].Load() != n || ms[i+1].Text != "reply-"+names[i] || i < 3 && ms[i+1].TurnID != turns[i] {
			t.Errorf("slot %d: %q calls=%d want=%d", i, ms[i+1].Text, calls[i].Load(), n)
		}
	}
}
