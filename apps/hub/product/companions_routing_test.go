package product

import (
	"strings"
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
		{"no_body", "ALVA_ROUTE=reviewer", 1},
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
