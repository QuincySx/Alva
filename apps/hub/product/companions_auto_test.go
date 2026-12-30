package product

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// Use the actual round, history and publication paths. Only the model's
// replies are scripted, including a progress message and a streamed header.
func autoGroupFixture(t *testing.T, reply func(int) string) (*HubService, hub.CompanionGroup, *[]string) {
	t.Helper()
	var prompts []string
	adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
		i := len(prompts)
		prompts = append(prompts, req.Prompt)
		sid := "native-" + req.OwnerID
		if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid}); err != nil {
			return err
		}
		output := reply(i)
		if strings.Contains(req.Prompt, companionAutoInstructions) {
			if err := emit(engine.Event{Kind: engine.Message, ID: "progress", Text: "检查中\n"}); err != nil {
				return err
			}
			if rest, ok := strings.CutPrefix(output, "ALVA_"); ok {
				if err := emit(engine.Event{Kind: engine.MessageDelta, ID: "reply", Text: "ALVA_"}); err != nil {
					return err
				}
				output = rest
			}
		}
		if err := emit(engine.Event{Kind: engine.MessageDelta, ID: "reply", Text: output}); err != nil {
			return err
		}
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
	}}
	s, _, g, _ := knowledgeServiceFixture(t, adapter)
	for _, name := range []string{"writer", "reviewer", "editor"} {
		g.Members = append(g.Members, saveCompanion(t, s, name).ID)
	}
	g.ContextMode, g.ReplyMode, g.ReplyLimit = hub.CompanionContextAuto, "mentions", 4
	g, err := s.SaveCompanionGroup(t.Context(), g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return s, g, &prompts
}

func TestCompanionAutoRoutesEachRound(t *testing.T) {
	ctx := t.Context()
	// The same request and speakers can produce a different choice each round.
	var choice string
	s, g, prompts := autoGroupFixture(t, func(i int) string {
		text := fmt.Sprintf("RESULT-%s-%d", choice, i%4)
		if i%4 == 0 {
			return "ALVA_MODE=" + choice + "\r\n" + text
		}
		return text
	})
	for _, tc := range []struct {
		name    string
		mode    hub.CompanionContextMode
		visible []string
	}{
		{"board", hub.CompanionContextBoard, []string{"", "0", "01", "012"}},
		{"history", hub.CompanionContextHistory, []string{"", "0", "01", "012"}},
		{"relay", hub.CompanionContextRelay, []string{"", "0", "1", "2"}},
		{"independent", hub.CompanionContextIndependent, []string{"", "", "", ""}},
		{"critic", hub.CompanionContextCritic, []string{"", "0", "0", "0"}},
		{"lead", hub.CompanionContextLead, []string{"", "0", "0", "012"}},
	} {
		choice = tc.name
		start := len(*prompts)
		r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "核对本次变更", g.Members, true)
		if err != nil || r.Status != "completed" || r.ContextMode != hub.CompanionContextAuto ||
			r.SelectionSource != "model" || r.SelectedMode != tc.mode || len(*prompts)-start != 4 {
			t.Fatalf("%s: %s, choice %q (%s), calls %d: %v", choice, r.Status, r.SelectedMode, r.SelectionSource, len(*prompts)-start, err)
		}
		for i, prompt := range (*prompts)[start:] {
			if strings.Contains(prompt, "ALVA_MODE=") != (i == 0) {
				t.Fatalf("%s member %d: unexpected chooser or leaked control line", choice, i)
			}
			for j := 0; j < 4; j++ {
				seen := strings.Contains(prompt, fmt.Sprintf("RESULT-%s-%d", choice, j))
				if seen != strings.Contains(tc.visible[i], fmt.Sprint(j)) {
					t.Fatalf("%s member %d: saw source %d = %t", choice, i, j, seen)
				}
			}
			if choice != "board" && strings.Contains(prompt, "RESULT-board-0") != (choice == "history" && i > 0) {
				t.Fatalf("%s member %d: wrong prior-round visibility", choice, i)
			}
		}
		messages, err := s.Companions.Messages(ctx, g.OwnerID, g.ID, g.ScopeRevision, 4)
		if err != nil || len(messages) != 4 || messages[0].Text != "检查中\nRESULT-"+choice+"-0" {
			t.Fatalf("%s: incorrect first public reply: %v %v", choice, messages, err)
		}
	}
}

func TestCompanionAutoMentionsAndManualOverride(t *testing.T) {
	ctx := t.Context()
	s, g, prompts := autoGroupFixture(t, func(i int) string {
		if i == 0 {
			return "ALVA_MODE=lead\nonly-two"
		}
		return "ALVA_MODE=history\npeer-reply"
	})
	run := func(ids ...string) hub.CompanionRound {
		t.Helper()
		r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "请核对", ids, true)
		if err != nil || r.Status != "completed" || len(r.Members) != len(ids) {
			t.Fatalf("unexpected round: %s %v", r.Status, err)
		}
		return r
	}
	r := run(g.Members[3], g.Members[1])
	if r.Members[0].CompanionID != g.Members[1] || r.SelectedMode != hub.CompanionContextIndependent ||
		r.SelectionSource != "fallback" || len(*prompts) != 2 || strings.Contains((*prompts)[1], "only-two") {
		t.Fatal("invalid lead choice changed participation or forwarded a result")
	}
	messages, err := s.Companions.Messages(ctx, g.OwnerID, g.ID, g.ScopeRevision, 2)
	if err != nil || len(messages) != 2 || messages[0].Text != "检查中\nonly-two" || messages[1].Text != "ALVA_MODE=history\npeer-reply" {
		t.Fatal("only the chooser's reserved header should be consumed", messages, err)
	}
	r = run(g.Members[2])
	if r.SelectionSource != "solo" || len(*prompts) != 3 || strings.Contains((*prompts)[2], "ALVA_MODE=") {
		t.Fatal("a single speaker should not be asked to choose")
	}
	g.ContextMode = hub.CompanionContextIndependent
	g, err = s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	r = run(g.Members[:2]...)
	if r.ContextMode != g.ContextMode || r.SelectionSource != "" || len(*prompts) != 5 ||
		strings.Contains((*prompts)[3], "ALVA_MODE=") || strings.Contains((*prompts)[4], "peer-reply") {
		t.Fatal("the model overrode a manual setting")
	}
}

func TestCompanionAutoPublicationRecovery(t *testing.T) {
	for _, failure := range []string{"before", "after"} {
		t.Run(failure, func(t *testing.T) {
			ctx := t.Context()
			s, g, prompts := autoGroupFixture(t, func(i int) string {
				if i == 0 {
					return "ALVA_MODE=relay\nFIRST-RESULT"
				}
				return "done"
			})
			if _, err := s.Companions.AddKnowledgeNote(ctx, g.OwnerID, g.ID, "发布检查清单", "FROZEN-RELEASE-CHECK", g.Revision); err != nil {
				t.Fatal(err)
			}
			s.Companions.store = struct {
				*companionProgressFailureStore
				hub.CompanionKnowledgeStore
			}{&companionProgressFailureStore{CompanionStore: s.Companions.store, publishMode: failure}, s.Companions.store.(hub.CompanionKnowledgeStore)}
			r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "请核对发布检查清单", g.Members[:2], true)
			if err == nil || len(*prompts) != 1 {
				t.Fatal("expected publication interruption")
			}
			r, err = s.Companions.Round(ctx, g.OwnerID, r.ID)
			if err != nil || r.SelectionSource != "model" || r.SelectedMode != hub.CompanionContextRelay {
				t.Fatal("choice was not persisted before publication", err)
			}
			r, err = s.ContinueCompanionGroup(ctx, g.OwnerID, r.ID, r.Revision, nil, true)
			if err != nil || r.Status != "completed" || len(*prompts) != 2 || strings.Count((*prompts)[1], "FIRST-RESULT") != 1 {
				t.Fatal("resume lost the choice or repeated work", err)
			}
			if len(r.KnowledgeDeliveries) != 2 || !strings.Contains((*prompts)[1], "FROZEN-RELEASE-CHECK") {
				t.Fatal("continuation lost frozen group knowledge", len(r.KnowledgeDeliveries))
			}
		})
	}
}

func TestCompanionAutoBadOrMissingChoice(t *testing.T) {
	for _, input := range []string{"", "ok", "ALVA_MODE=history", "ALVA_MODE=auto\nok", "ALVA_MODE=\nok", "ALVA_MODE=invalid\nok", "ok\nALVA_MODE=history\nmore"} {
		r := hub.CompanionRound{ContextMode: hub.CompanionContextAuto, Members: make([]hub.CompanionConversation, 3)}
		choice, _ := splitAutoHeader(input)
		if err := acceptAutoChoice(&r, choice); err != nil || r.SelectionSource != "fallback" || r.SelectedMode != hub.CompanionContextIndependent {
			t.Fatal("unsafe fallback for", input, err)
		}
		if err := acceptAutoChoice(&r, "history"); err == nil {
			t.Fatal("allowed a different decision on reconciliation")
		}
	}
}

func TestCompanionAutoOnlyFinalContributionSelects(t *testing.T) {
	s := &HubService{}
	entry := func(kind engine.Kind, text string) hub.HistoryEntry {
		return hub.HistoryEntry{TurnID: "turn", AttemptID: "active", Event: engine.Event{Kind: kind, ID: "m", Text: text}}
	}
	proposal := entry(engine.MessageDelta, "ALVA_MODE=history\nworking")
	earlier, progress, partial := proposal, proposal, proposal
	earlier.AttemptID = "previous"
	progress.Event.Phase = engine.MessageCommentary
	partial.Event.Phase = engine.MessagePartialAnswer
	for _, entries := range [][]hub.HistoryEntry{
		{earlier}, {progress}, {partial},
		{proposal, entry(engine.ToolStart, ""), entry(engine.ToolEnd, ""), entry(engine.ContentBlock, "refusal")},
		{proposal, entry(engine.ToolStart, ""), entry(engine.ToolEnd, ""), entry(engine.MessageDelta, "continuing with same ID")},
		{proposal, entry(engine.Message, "committed reply without mode")},
	} {
		r := hub.CompanionRound{ContextMode: hub.CompanionContextAuto, ActiveTurnID: "turn", Members: make([]hub.CompanionConversation, 2)}
		text, err := s.companionReplyText(t.Context(), entries, &r, "active")
		if err != nil || r.SelectionSource != "fallback" || r.SelectedMode != hub.CompanionContextIndependent || strings.Contains(text, "ALVA_MODE=") {
			t.Fatal("a draft, earlier attempt or progress message selected a mode", r.SelectionSource, text, err)
		}
	}
	r := hub.CompanionRound{ContextMode: hub.CompanionContextAuto, ActiveTurnID: "turn", Members: make([]hub.CompanionConversation, 2)}
	body := strings.Repeat("x", 32<<10)
	full := entry(engine.Message, "ALVA_MODE=board\n"+body)
	text, err := s.companionReplyText(t.Context(), []hub.HistoryEntry{proposal, full}, &r, "active")
	if err != nil || text != body || r.SelectionSource != "model" || r.SelectedMode != hub.CompanionContextBoard {
		t.Fatal("the header consumed reply budget or the draft overrode committed text", len(text), err)
	}
	full.Event.Text += "x"
	if _, err = s.companionReplyText(t.Context(), []hub.HistoryEntry{full}, &r, "active"); err == nil {
		t.Fatal("oversize contribution was accepted")
	}
}
