package product

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

type parallelProgressFault struct {
	hub.CompanionStore
	point string
	slot  int
	fired bool
}

func (f *parallelProgressFault) SaveCompanionRoundProgress(ctx context.Context, owner string, next hub.CompanionRound, expected uint64) (hub.CompanionRound, error) {
	if !f.fired && f.point == "executing" && next.Stage == "executing" && next.NextMember == f.slot {
		f.fired = true
		return hub.CompanionRound{}, errors.New("lost progress after starting workers")
	}
	return f.CompanionStore.SaveCompanionRoundProgress(ctx, owner, next, expected)
}
func (f *parallelProgressFault) PublishCompanionReply(ctx context.Context, owner, id string, expected uint64, msg hub.CompanionMessage) (hub.CompanionRound, error) {
	if !f.fired && f.point != "executing" {
		r, err := f.CompanionStore.CompanionRound(ctx, owner, id)
		if err != nil {
			return r, err
		}
		if r.NextMember == f.slot {
			f.fired = true
			if f.point == "after" {
				if _, err = f.CompanionStore.PublishCompanionReply(ctx, owner, id, expected, msg); err != nil {
					return r, err
				}
			}
			return hub.CompanionRound{}, errors.New("publication receipt lost")
		}
	}
	return f.CompanionStore.PublishCompanionReply(ctx, owner, id, expected, msg)
}

func TestCompanionParallelSurvivesProgressLossWithoutReplayingSiblings(t *testing.T) {
	for _, tc := range []struct {
		mode       hub.CompanionContextMode
		start, end int
	}{
		{hub.CompanionContextVote, 0, 3},
		{hub.CompanionContextCritic, 1, 4},
		{hub.CompanionContextRefine, 1, 4},
		{hub.CompanionContextLead, 1, 3},
	} {
		for _, point := range []string{"executing", "before", "after"} {
			for slot := tc.start; slot < tc.end; slot++ {
				t.Run(fmt.Sprintf("%s/%s/%d", tc.mode, point, slot), func(t *testing.T) {
					var mu sync.Mutex
					calls := make(map[string]int)
					adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
						_, after, _ := strings.Cut(req.Prompt, "You are: ")
						name, _, _ := strings.Cut(after, "]")
						mu.Lock()
						calls[name]++
						n := calls[name]
						mu.Unlock()
						sid := "native-" + req.OwnerID
						if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid}); err != nil {
							return err
						}
						if err := emit(engine.Event{Kind: engine.Message, ID: "reply", Text: fmt.Sprintf("%s-%d\nVerdict: PASS", name, n)}); err != nil {
							return err
						}
						return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
					}}
					s, _, g, _ := knowledgeServiceFixture(t, adapter)
					for _, name := range []string{"B", "C", "D"} {
						g.Members = append(g.Members, saveCompanion(t, s, name).ID)
					}
					g.ContextMode, g.ReplyLimit = tc.mode, 4
					ctx := t.Context()
					g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
					if err != nil {
						t.Fatal(err)
					}
					f := &parallelProgressFault{CompanionStore: s.Companions.store, slot: slot, point: point}
					s.Companions.store = f
					r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "逐位核对", nil, true)
					if err == nil || !f.fired {
						t.Fatalf("no simulated interruption %v", err)
					}
					r, err = s.Companions.Round(ctx, g.OwnerID, r.ID)
					if err != nil {
						t.Fatal(err)
					}
					r, err = s.ContinueCompanionGroup(ctx, g.OwnerID, r.ID, r.Revision, nil, true)
					if err != nil || r.Status != "completed" {
						t.Fatalf("recovery status=%s err=%v", r.Status, err)
					}
					msgs, err := s.roundMemberMessages(ctx, r)
					if err != nil || len(msgs) != 4 {
						t.Fatalf("published %d messages %v", len(msgs), err)
					}
					mu.Lock()
					defer mu.Unlock()
					for i, m := range msgs {
						if m.CompanionID != g.Members[i] || calls[m.Author] != 1 || m.Text != m.Author+"-1\nVerdict: PASS" {
							t.Fatalf("speaker %d (%s) published %q, physical runs %v", i, m.Author, m.Text, calls)
						}
					}
				})
			}
		}
	}
}
