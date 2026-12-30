package product

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestCompanionHandoffAfterUncertainPublication(t *testing.T) {
	for _, mode := range []hub.CompanionContextMode{hub.CompanionContextRelay, hub.CompanionContextBoard, hub.CompanionContextIndependent} {
		t.Run(string(mode), func(t *testing.T) {
			ctx := t.Context()
			var prompts []string
			adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
				prompts = append(prompts, req.Prompt)
				sid := "native-" + req.OwnerID
				if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid}); err != nil {
					return err
				}
				text := strings.Repeat("原始结果", 900) + fmt.Sprintf("\n交接：阻塞项-%d", len(prompts))
				if err := emit(engine.Event{Kind: engine.Message, ID: "reply", Text: text}); err != nil {
					return err
				}
				return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
			}}
			s, first, g, _ := knowledgeServiceFixture(t, adapter)
			second := saveCompanion(t, s, "second")
			last := saveCompanion(t, s, "last")
			g.Members = []string{first.ID, second.ID, last.ID}
			g.ContextMode, g.ReplyLimit = mode, 3
			g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
			if err != nil {
				t.Fatal(err)
			}
			s.Companions.store = &companionProgressFailureStore{CompanionStore: s.Companions.store, publishMode: "after"}
			r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "核对清单", nil, true)
			if err == nil || len(prompts) != 1 {
				t.Fatal("lost receipt must stop before the next member", err)
			}
			saved, err := s.Companions.Round(ctx, g.OwnerID, r.ID)
			if err != nil || saved.ContextMode != mode || saved.NextMember != 1 {
				t.Fatal("committed handoff was lost", err)
			}
			changed := saved
			changed.ContextMode = hub.CompanionContextHistory
			if _, err = s.Companions.store.SaveCompanionRoundProgress(ctx, g.OwnerID, changed, saved.Revision); !errors.Is(err, hub.ErrCompanionConflict) {
				t.Fatal("mode changed in flight", err)
			}
			done, err := s.ContinueCompanionGroup(ctx, g.OwnerID, saved.ID, saved.Revision, nil, true)
			if err != nil || done.Status != "completed" || len(prompts) != 3 {
				t.Fatal("continuation lost or replayed work", len(prompts), err)
			}
			for i, prompt := range prompts {
				wantHandoff := mode != hub.CompanionContextIndependent && i+1 < len(prompts)
				if strings.Contains(prompt, "short answers in the requested format") != wantHandoff {
					t.Fatal("handoff prompt must preserve terse reply formats", i)
				}
				if strings.Count(prompt, "核对清单") != 1 || strings.Contains(prompt, "原始结果") {
					t.Fatal("unexpected full reply or repeated request", i)
				}
				for n := 1; n <= 3; n++ {
					want := (mode == hub.CompanionContextRelay && n == i) || (mode == hub.CompanionContextBoard && n <= i)
					if strings.Contains(prompt, fmt.Sprintf("阻塞项-%d", n)) != want {
						t.Fatalf("member %d, source %d, want visible=%t", i+1, n, want)
					}
				}
			}
			messages, err := s.Companions.Messages(ctx, g.OwnerID, g.ID, g.ScopeRevision, 8)
			if err != nil || len(messages) != 4 || strings.Count(messages[1].Text, "原始结果") != 900 {
				t.Fatal("original group result was modified", err)
			}
		})
	}
}

func TestCompanionHandoffUTF8AndMissingSummary(t *testing.T) {
	text := "第一行" + strings.Repeat("界😺", 3000) + "最后一行"
	for _, suffix := range []string{"", "\n交接： ", "\nHandoff: " + strings.Repeat("文", 600)} {
		part, kind := compactCompanionReply(text+suffix, boardSummaryBytes, 1092)
		if kind != "excerpt" || len(part) > 1092 || !utf8.ValidString(part) || !strings.HasPrefix(part, "第一行") ||
			!strings.Contains(part, "middle omitted") || !strings.HasSuffix(part, (text + suffix)[len(text+suffix)-12:]) {
			t.Fatal("excerpt lost its boundary or truncation marker")
		}
	}
}

type mismatchedHandoffStore struct {
	hub.CompanionStore
	message hub.CompanionMessage
}

func (s mismatchedHandoffStore) CompanionMessages(context.Context, string, string, uint64, int) ([]hub.CompanionMessage, error) {
	return []hub.CompanionMessage{s.message}, nil
}

func TestCompanionHandoffRejectsUnrelatedResult(t *testing.T) {
	g := hub.CompanionGroup{ID: "g", OwnerID: "me", ContextMode: hub.CompanionContextRelay}
	a := hub.CompanionConversation{CompanionID: "a", SessionID: "original"}
	b := hub.CompanionConversation{CompanionID: "b", SessionID: "other"}
	r := hub.CompanionRound{ID: "r", OwnerID: "me", GroupID: "g", GroupRevision: 1, Members: []hub.CompanionConversation{a, b},
		NextMember: 1, ContextMode: g.ContextMode}
	for _, change := range []func(*hub.CompanionMessage){
		func(m *hub.CompanionMessage) { m.RoundID = "previous" },
		func(m *hub.CompanionMessage) { m.SessionID = "other" },
		func(m *hub.CompanionMessage) { m.Status = "failed" },
		func(m *hub.CompanionMessage) { m.CompanionID = "b" },
	} {
		m := hub.CompanionMessage{ID: "r-a", RoundID: "r", GroupID: "g", GroupRevision: 1, CompanionID: "a", SessionID: "original",
			TurnID: "t", Author: "a", Text: "wrong", Status: "completed"}
		change(&m)
		s := &HubService{Companions: &CompanionService{store: mismatchedHandoffStore{message: m}}}
		if prompt, err := s.groupContext(t.Context(), g, r, b, ""); err == nil || prompt != "" {
			t.Fatal("unrelated message accepted", m)
		}
	}
}

type reversedRelayStore struct{ hub.CompanionStore }

func (s reversedRelayStore) BeginCompanionRound(ctx context.Context, owner, group string, revision uint64, prompt string, members []string) (hub.CompanionRound, error) {
	r, err := s.CompanionStore.BeginCompanionRound(ctx, owner, group, revision, prompt, members)
	if err == nil {
		r.Members[0], r.Members[1] = r.Members[1], r.Members[0]
	}
	return r, err
}

func TestCompanionHandoffRejectsReorderedAdmission(t *testing.T) {
	s, requests := companionServiceFixture(t)
	a := saveCompanion(t, s, "a")
	b := saveCompanion(t, s, "b")
	g, err := s.SaveCompanionGroup(t.Context(), hub.CompanionGroup{OwnerID: a.OwnerID, Name: "relay",
		ContextMode: hub.CompanionContextRelay, Members: []string{a.ID, b.ID}, Enabled: true, ReplyMode: "mentions", ReplyLimit: 2}, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.Companions.store = reversedRelayStore{s.Companions.store}
	if _, err = s.RunCompanionGroup(t.Context(), a.OwnerID, g.ID, g.Revision, "must not run", []string{b.ID, a.ID}, true); err == nil || len(requests) != 0 {
		t.Fatal("unexpected order was accepted", err)
	}
}

func TestCompanionCriticAndLeadIsolation(t *testing.T) {
	t.Run("critic_double_blind_three_members", func(t *testing.T) {
		ctx := t.Context()
		var mu sync.Mutex
		promptsByRole := map[string]string{}
		adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
			slot := 0
			switch {
			case strings.Contains(req.Prompt, "You are: reviewer-a"):
				slot = 1
			case strings.Contains(req.Prompt, "You are: reviewer-b"):
				slot = 2
			}
			mu.Lock()
			promptsByRole[fmt.Sprintf("slot-%d", slot)] = req.Prompt
			mu.Unlock()
			sid := "native-" + req.OwnerID
			if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid}); err != nil {
				return err
			}
			reply := fmt.Sprintf("OUTPUT-SLOT-%d", slot)
			if err := emit(engine.Event{Kind: engine.Message, ID: "reply", Text: reply}); err != nil {
				return err
			}
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
		}}
		s, first, g, _ := knowledgeServiceFixture(t, adapter)
		second := saveCompanion(t, s, "reviewer-a")
		third := saveCompanion(t, s, "reviewer-b")
		g.Members = []string{first.ID, second.ID, third.ID}
		g.ContextMode, g.ReplyLimit = hub.CompanionContextCritic, 3
		g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
		if err != nil {
			t.Fatal(err)
		}
		done, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "审查方案", nil, true)
		if err != nil || done.Status != "completed" || len(promptsByRole) != 3 {
			t.Fatalf("critic round failed: status=%s len=%d err=%v", done.Status, len(promptsByRole), err)
		}
		if strings.Contains(promptsByRole["slot-0"], "OUTPUT-SLOT-") {
			t.Fatalf("author slot 0 saw peer output: %s", promptsByRole["slot-0"])
		}
		if !strings.Contains(promptsByRole["slot-1"], "OUTPUT-SLOT-0") || !strings.Contains(promptsByRole["slot-1"], "Verdict: PASS or Verdict: BLOCK") {
			t.Fatalf("reviewer 1 missing author candidate or verdict directive: %s", promptsByRole["slot-1"])
		}
		if !strings.Contains(promptsByRole["slot-2"], "OUTPUT-SLOT-0") || strings.Contains(promptsByRole["slot-2"], "OUTPUT-SLOT-1") {
			t.Fatalf("reviewer 2 leaked sibling critique or lost author candidate: %s", promptsByRole["slot-2"])
		}
	})

	t.Run("lead_hub_and_spoke_four_members", func(t *testing.T) {
		ctx := t.Context()
		var mu sync.Mutex
		promptsByRole := map[string]string{}
		adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
			slot := 0
			switch {
			case strings.Contains(req.Prompt, "You are: spec-1"):
				slot = 1
			case strings.Contains(req.Prompt, "You are: spec-2"):
				slot = 2
			case strings.Contains(req.Prompt, "You are: synthesizer"):
				slot = 3
			}
			mu.Lock()
			promptsByRole[fmt.Sprintf("slot-%d", slot)] = req.Prompt
			mu.Unlock()
			sid := "native-" + req.OwnerID
			if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid}); err != nil {
				return err
			}
			reply := fmt.Sprintf("LEAD-MSG-SLOT-%d", slot)
			if err := emit(engine.Event{Kind: engine.Message, ID: "reply", Text: reply}); err != nil {
				return err
			}
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
		}}
		s, lead, g, _ := knowledgeServiceFixture(t, adapter)
		sp1 := saveCompanion(t, s, "spec-1")
		sp2 := saveCompanion(t, s, "spec-2")
		synth := saveCompanion(t, s, "synthesizer")
		g.Members = []string{lead.ID, sp1.ID, sp2.ID, synth.ID}
		g.ContextMode, g.ReplyLimit = hub.CompanionContextLead, 4
		g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
		if err != nil {
			t.Fatal(err)
		}
		done, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "拆解任务", nil, true)
		if err != nil || done.Status != "completed" || len(promptsByRole) != 4 {
			t.Fatalf("lead round failed: status=%s len=%d err=%v", done.Status, len(promptsByRole), err)
		}
		if strings.Contains(promptsByRole["slot-0"], "LEAD-MSG-SLOT-") {
			t.Fatalf("lead brief slot 0 saw peer output: %s", promptsByRole["slot-0"])
		}
		if !strings.Contains(promptsByRole["slot-1"], "LEAD-MSG-SLOT-0") {
			t.Fatalf("specialist 1 missing lead brief: %s", promptsByRole["slot-1"])
		}
		if !strings.Contains(promptsByRole["slot-2"], "LEAD-MSG-SLOT-0") || strings.Contains(promptsByRole["slot-2"], "LEAD-MSG-SLOT-1") {
			t.Fatalf("specialist 2 leaked sibling specialist output: %s", promptsByRole["slot-2"])
		}
		for slot := 0; slot < 3; slot++ {
			if !strings.Contains(promptsByRole["slot-3"], fmt.Sprintf("LEAD-MSG-SLOT-%d", slot)) {
				t.Fatalf("synthesizer missing slot %d output: %s", slot, promptsByRole["slot-3"])
			}
		}
	})

	t.Run("critic_and_lead_reject_unrelated_slot0", func(t *testing.T) {
		for _, mode := range []hub.CompanionContextMode{hub.CompanionContextCritic, hub.CompanionContextLead} {
			g := hub.CompanionGroup{ID: "g", OwnerID: "me", ContextMode: mode}
			a := hub.CompanionConversation{CompanionID: "a", SessionID: "original"}
			b := hub.CompanionConversation{CompanionID: "b", SessionID: "other"}
			r := hub.CompanionRound{ID: "r", OwnerID: "me", GroupID: "g", GroupRevision: 1, Members: []hub.CompanionConversation{a, b},
				NextMember: 1, ContextMode: mode}
			bad := hub.CompanionMessage{ID: "r-a", RoundID: "previous", GroupID: "g", GroupRevision: 1, CompanionID: "a", SessionID: "original",
				TurnID: "t", Author: "a", Text: "wrong", Status: "completed"}
			s := &HubService{Companions: &CompanionService{store: mismatchedHandoffStore{message: bad}}}
			if prompt, err := s.groupContext(t.Context(), g, r, b, ""); err == nil || prompt != "" {
				t.Fatalf("%s accepted unrelated slot-0 message", mode)
			}
		}
	})
}
