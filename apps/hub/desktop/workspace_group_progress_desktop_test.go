//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestGroupProgressLinksEveryOriginalCheckpoint(t *testing.T) {
	p, _, g, profiles := companionEditableGroup(t)
	v := &p.companions
	store := p.Service.Store.(hub.CompanionStore)
	r := hub.CompanionRound{ID: "review", GroupID: g.ID, GroupRevision: g.ScopeRevision, Status: "waiting", Stage: "waiting", Revision: 8, ActiveTurnID: "first"}
	for i, profile := range profiles {
		member, err := store.OpenCompanionConversation(t.Context(), g.OwnerID, profile.ID, g.ID, g.ScopeRevision, g.Workspace)
		if err != nil {
			t.Fatal(err)
		}
		member.Profile.Name = []string{"预算复核", "库存复核"}[i]
		r.Members = append(r.Members, member)
	}
	r.Parallel = []hub.CompanionAdmission{{Slot: 1, TurnID: "second"}}
	v.rounds = []hub.CompanionRound{r}
	v.messages = []hub.CompanionMessage{{ID: "question", RoundID: r.ID, Text: "请分别核对本次补货的价格和数量。"}}
	v.roundReviews = map[string]product.CompanionRoundReview{r.ID: {
		Round: r, Wait: &product.WaitView{Status: engine.Waiting, TurnID: "first"},
		Pending: []product.CompanionSlotReview{{Slot: 0, Status: engine.Waiting, Checkpoint: true}, {Slot: 1, Status: engine.Waiting, Checkpoint: true}},
	}}
	v.panel.open = false
	tst := ui.NewTester(workspaceStaticView(p), 846, 650)
	tst.Frame()
	saveSessionScreenshot(t, tst, "group-waits.png")
	if _, ok := tst.Find("Stop companion group round"); ok {
		t.Error("parked group has no active operation to stop")
	}
	if !tst.HasText("已发起 2 / 2 · 已回复 0") {
		t.Fatal("concurrent admissions presented as published replies")
	}
	for _, member := range r.Members {
		if box, ok := tst.Find("Review group checkpoint " + member.SessionID); !ok || box.X+box.W > 846 || box.H <= 0 || box.Y+box.H > 650 {
			t.Fatalf("missing visible checkpoint for %s: %+v", member.Profile.Name, box)
		}
	}
	item := v.roundReviews[r.ID]
	item.Round.Revision--
	v.roundReviews[r.ID] = item
	tst.Frame()
	second := r.Members[1].SessionID
	if _, ok := tst.Find("Review group checkpoint " + second); ok {
		t.Fatal("outdated slot in a different revision matched a wait")
	}
	item.Round = r
	v.roundReviews[r.ID] = item
	tst.SetDark(true)
	tst.Frame()
	saveSessionScreenshot(t, tst, "group-waits-dark.png")
	companionClick(t, tst, "Review group checkpoint "+second)
	waitWorkspace(t, p, tst, func() bool { return p.selected == second && p.pane == "waits" && !p.polling })
	if p.Service.Runtime.HasActive() {
		t.Fatal("reviewing a sibling started a new turn")
	}
}

func TestGroupProgressLabelsRespectAdmissionAndPublication(t *testing.T) {
	r := hub.CompanionRound{ContextMode: hub.CompanionContextTriage, Members: make([]hub.CompanionConversation, 4), Stage: "ready", Parallel: []hub.CompanionAdmission{{Slot: 0, TurnID: "first"}, {Slot: 1}, {Slot: 2, TurnID: "third"}}}
	if label := groupProgressLabel(r); label != "已发起 2 / 4 · 已回复 0" {
		t.Error(label)
	}
	if label := companionRoundModeLabel(r); label != "" {
		t.Error("selection still pending:", label)
	}
	r.Parallel = nil
	r.NextMember = 1
	r.Members = r.Members[:1]
	if label := companionRoundModeLabel(r); label != "条件分诊 · 未转交" {
		t.Error(label)
	}
	r.Members = append(r.Members, hub.CompanionConversation{})
	if label := companionRoundModeLabel(r); label != "条件分诊 · 选中 1 位成员" {
		t.Error(label)
	}
	r.NextMember = 2
	r.ContextMode = hub.CompanionContextHandoff
	if label := companionRoundModeLabel(r); label != "动态交棒 · 已交接 1 次" {
		t.Error(label)
	}
}
