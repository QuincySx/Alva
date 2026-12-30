package product

import (
	"context"
	"github.com/QuincySx/Alva/integration/engine"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestCompanionTriageNeverWidensInvalidOrEmptyRoutes(t *testing.T) {
	for _, tc := range []struct {
		label, reply string
		want         int
	}{
		{"unknown", "ALVA_ROUTE=writerz\n发给撰稿人。", 1},
		{"empty", "ALVA_ROUTE=\n无有效人选", 1},
		{"missing", "我可以自己处理。", 1},
		{"none", "ALVA_ROUTE=NONE\n直接答复。", 1},
		{"ordered", "ALVA_ROUTE=editor,writer,EDITOR\n请核对", 3},
		{"partial", "ALVA_ROUTE=reviewer,other\n复核", 2},
		{"han_separator", "ALVA_ROUTE=writer，editor\n核查", 3},
	} {
		t.Run(tc.label, func(t *testing.T) {
			s, g, prompts := autoGroupFixture(t, func(i int) string {
				if i == 0 {
					return tc.reply
				}
				return "已处理"
			})
			g.ContextMode = hub.CompanionContextTriage
			g, err := s.SaveCompanionGroup(t.Context(), g, g.Revision)
			if err != nil {
				t.Fatal(err)
			}
			r, err := s.RunCompanionGroup(t.Context(), g.OwnerID, g.ID, g.Revision, "按需交付", g.Members, true)
			if err != nil || r.Status != "completed" || len(*prompts) != tc.want || len(r.Members) != tc.want || !r.RouteSkipped {
				t.Fatalf("expected %d calls, got %d members=%d status=%q skipped=%v err=%v", tc.want, len(*prompts), len(r.Members), r.Status, r.RouteSkipped, err)
			}
			if tc.label == "ordered" && (r.Members[1].Profile.Name != "writer" || r.Members[2].Profile.Name != "editor") {
				t.Fatal("changed saved ordering")
			}
		})
	}
}

func TestCompanionDynamicPublicationIsIdempotent(t *testing.T) {
	for _, tc := range []struct {
		label, reply string
		mode         hub.CompanionContextMode
		want         int
	}{
		{"handoff", "我已核对。\nALVA_HANDOFF=writer", hub.CompanionContextHandoff, 2},
		{"blackboard", "BB_FACT: 现有 37 箱", hub.CompanionContextBlackboard, 2},
		{"auto_route", "ALVA_MODE=triage\nALVA_ROUTE=writer\n我已核对。", hub.CompanionContextAuto, 2},
		{"auto_skip", "ALVA_MODE=triage\nALVA_ROUTE=NONE\n我已核对。", hub.CompanionContextAuto, 1},
		{"auto_handoff_stop", "ALVA_MODE=handoff\n我已核对。", hub.CompanionContextAuto, 1},
	} {
		for _, failure := range []string{"before", "after"} {
			t.Run(tc.label+"_"+failure, func(t *testing.T) {
				ctx := t.Context()
				s, g, prompts := autoGroupFixture(t, func(i int) string {
					if i == 0 {
						return tc.reply
					}
					return "已收悉"
				})
				if tc.mode != g.ContextMode {
					g.ContextMode = tc.mode
					var e error
					g, e = s.SaveCompanionGroup(ctx, g, g.Revision)
					if e != nil {
						t.Fatal(e)
					}
				}
				n := 3
				if tc.label == "blackboard" {
					n = 2
				}
				s.Companions.store = &companionProgressFailureStore{CompanionStore: s.Companions.store, publishMode: failure}
				r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "按需分配", g.Members[:n], true)
				if err == nil || len(*prompts) != 1 {
					t.Fatal("no interruption", err)
				}
				r, err = s.Companions.Round(ctx, g.OwnerID, r.ID)
				if err != nil {
					t.Fatal(err)
				}
				r, err = s.ContinueCompanionGroup(ctx, g.OwnerID, r.ID, r.Revision, nil, true)
				if err != nil || r.Status != "completed" || len(*prompts) != tc.want || len(r.Members) != tc.want {
					t.Fatalf("recovery calls=%d want %d slots=%d stage=%s status=%s err=%v", len(*prompts), tc.want, len(r.Members), r.Stage, r.Status, err)
				}
				if tc.label == "blackboard" && (r.Blackboard == nil || len(r.Blackboard.Facts) != 2 || r.Blackboard.Version != 2 || r.Blackboard.Facts[0].Slot != 0 || r.Blackboard.Facts[1].Slot != 1) {
					t.Fatalf("board was applied twice %+v", r.Blackboard)
				}
				if tc.label == "auto_route" {
					if !strings.Contains((*prompts)[1], "我已核对。") || strings.Contains((*prompts)[1], "ALVA_ROUTE=") {
						t.Fatal("lost or leaked a routing directive")
					}
				}
			})
		}
	}
}

func TestCompanionAmbiguousMemberNamesAndReviewMarkers(t *testing.T) {
	pool := []hub.CompanionConversation{
		{CompanionID: "id-1", Profile: hub.CompanionProfile{Name: "QA"}},
		{CompanionID: "id-2", Profile: hub.CompanionProfile{Name: "qa"}},
		{CompanionID: "id-3", Profile: hub.CompanionProfile{Name: "id-4"}},
		{CompanionID: "id-4", Profile: hub.CompanionProfile{Name: "仓库"}},
	}
	if _, ok := matchAuthorizedMember(pool, " Qa "); ok {
		t.Error("ambiguous name accepted")
	}
	if got, ok := matchAuthorizedMember(pool, "id-4"); !ok || got.CompanionID != "id-4" {
		t.Error("name shadowed exact ID")
	}
	for src, want := range map[string]string{
		"Verdict: PASSIVE": "", "Verdict: BLOCKCHAIN": "", "Verdict: failed": "", "**Verdict: PASS**": "PASS", "Verdict: BLOCK\n补齐数量": "BLOCK",
		"Verdict: PASS\nVerdict: BLOCK": "BLOCK", "> Verdict: BLOCK\nVerdict: PASS": "PASS", "Verdict：BLOCK，缺少库存": "BLOCK",
	} {
		if got := parseRefineVerdict(src); got != want {
			t.Errorf("verdict %q got %q want %q", src, got, want)
		}
	}
}

func TestCompanionTriageSpecialistsCannotPublishOrRepeatRoutes(t *testing.T) {
	s, g, prompts := autoGroupFixture(t, func(i int) string {
		switch i {
		case 0:
			return "ALVA_ROUTE=editor,writer,editor\n122"
		case 1:
			return "ALVA_ROUTE=reviewer\n244"
		default:
			return "ALVA_ROUTE=NONE\n1098"
		}
	})
	g.ContextMode = hub.CompanionContextTriage
	ctx := t.Context()
	g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "按需计算", g.Members, true)
	if err != nil || r.Status != "completed" || len(*prompts) != 3 || len(r.Members) != 3 {
		t.Fatalf("authorized exactly three calls, got %d, status=%s err=%v", len(*prompts), r.Status, err)
	}
	msgs, err := s.roundMemberMessages(ctx, r)
	if err != nil || len(msgs) != 3 {
		t.Fatal("incomplete transcript", len(msgs), err)
	}
	for i, want := range []string{"122", "244", "1098"} {
		if msgs[i].Text != want || msgs[i].CompanionID != []string{g.Members[0], g.Members[1], g.Members[3]}[i] {
			t.Errorf("slot %d got %q, want %q with exact speaker", i, msgs[i].Text, want)
		}
	}
	r.Stage, r.NextMember = "publishing", 1
	if got, err := s.applyRoundPublishDirectives(ctx, &r, "ALVA_ROUTE=reviewer\n244"); err != nil || got != "244" || len(r.Members) != 3 {
		t.Error("recovery must publish the same body without rerouting", got, err)
	}
}

func TestCompanionRoutingRejectsEmptyOrConflictingInstructions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      hub.CompanionContextMode
		raw, body string
	}{
		{"empty triage", hub.CompanionContextTriage, "ALVA_ROUTE=reviewer", ""},
		{"empty handoff", hub.CompanionContextHandoff, "ALVA_HANDOFF=reviewer", ""},
		{"empty auto", hub.CompanionContextAuto, "ALVA_MODE=history", ""},
		{"auto route only", hub.CompanionContextAuto, "ALVA_MODE=triage\nALVA_ROUTE=reviewer", ""},
		{"ambiguous handoff", hub.CompanionContextHandoff, "ALVA_HANDOFF=writer\n请核对\nALVA_HANDOFF=reviewer", "请核对"},
		{"duplicate handoff", hub.CompanionContextHandoff, "请核对\nALVA_HANDOFF=writer\nALVA_HANDOFF=writer", "请核对"},
		{"ambiguous triage", hub.CompanionContextTriage, "ALVA_ROUTE=reviewer\nALVA_ROUTE=writer\n待复核", "待复核"},
		{"conflicting stop", hub.CompanionContextTriage, "ALVA_ROUTE=NONE,reviewer\n不转交", "不转交"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, g, prompts := autoGroupFixture(t, func(i int) string {
				if i == 0 {
					return tc.raw
				}
				return "unexpected execution"
			})
			ctx := t.Context()
			g.ContextMode = tc.mode
			g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
			if err != nil {
				t.Fatal(err)
			}
			r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "核对库存", g.Members, true)
			if len(*prompts) != 1 {
				t.Errorf("conflicting or empty directive caused %d executions", len(*prompts))
			}
			rows, readErr := s.roundMemberMessages(ctx, r)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.body == "" {
				if err == nil || r.Status != "failed" || len(rows) != 0 || r.EndedAt == 0 {
					t.Fatalf("expected explicit failure without publishing a control line: status=%s replies=%d err=%v", r.Status, len(rows), err)
				}
				saved, e := s.Companions.Round(ctx, g.OwnerID, r.ID)
				if e != nil || saved.Status != "failed" || saved.Revision != r.Revision {
					t.Fatal("missing terminal failure", e)
				}
			} else if err != nil || len(rows) != 1 || rows[0].Text != tc.body || r.Status != "completed" {
				t.Errorf("reserved lines leaked or changed the plan: status=%s replies=%d err=%v", r.Status, len(rows), err)
			}
		})
	}
}

func TestCompanionReviewOnlyFinalVerdictsCanScheduleAnotherPass(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block bool
		want  int32
	}{{"pass", false, 3}, {"block once", true, 6}} {
		t.Run(tc.name, func(t *testing.T) {
			var calls, checks atomic.Int32
			adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
				calls.Add(1)
				sid := "native-" + req.OwnerID
				if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid}); err != nil {
					return err
				}
				final := "Verdict: PASS\n复核通过。"
				switch {
				case strings.Contains(req.Prompt, "You are: Planner]"):
					final = "方案。"
				case strings.Contains(req.Prompt, "You are: auditor]"):
					if err := emit(engine.Event{Kind: engine.Message, ID: "draft", Phase: engine.MessageCommentary, Text: "Verdict: BLOCK\n核实库存中。\n"}); err != nil {
						return err
					}
					if checks.Add(1) == 1 && tc.block {
						final = "Verdict: BLOCK\n请补充数量。"
					}
				}
				if err := emit(engine.Event{Kind: engine.Message, ID: "final", Text: final}); err != nil {
					return err
				}
				return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
			}}
			s, author, g, _ := knowledgeServiceFixture(t, adapter)
			g.Members = []string{author.ID, saveCompanion(t, s, "auditor").ID, saveCompanion(t, s, "reviewer").ID}
			g.ContextMode, g.ReplyLimit = hub.CompanionContextRefine, 3
			ctx := t.Context()
			g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
			if err != nil {
				t.Fatal(err)
			}
			r, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "检查库存方案", nil, true)
			if err != nil || r.Status != "completed" || calls.Load() != tc.want || r.RevisionCycle != int(tc.want/3)-1 {
				t.Errorf("calls=%d want=%d cycles=%d err=%v", calls.Load(), tc.want, r.RevisionCycle, err)
			}
			replies, err := s.roundMemberMessages(ctx, r)
			if err != nil || len(replies) < 3 || strings.Contains(replies[1].Text, "核实库存中") {
				t.Fatal("review draft reached the next reviewer", err)
			}
		})
	}
}
