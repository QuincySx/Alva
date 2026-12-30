package sqlite

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestCompanionPublishingChangesOnlyTheAuthorizedSuffixOnce(t *testing.T) {
	member := func(name string) hub.CompanionConversation {
		return hub.CompanionConversation{CompanionID: name, SessionID: "s-" + name, Profile: hub.CompanionProfile{Name: name}}
	}
	a, b, c, d := member("A"), member("B"), member("C"), member("D")
	all := []hub.CompanionConversation{a, b, c, d}
	base := hub.CompanionRound{Stage: "executing", Status: "running", ActiveBranchID: "branch", ActiveTurnID: "original", Members: all}
	check := func(name string, src, dst hub.CompanionRound, valid bool) {
		t.Helper()
		dst.Stage = "publishing"
		if got := sameCompanionRound(src, dst); got != valid {
			t.Errorf("%s validity=%v, want %v", name, got, valid)
		}
	}
	base.ContextMode = hub.CompanionContextTriage
	route := base
	route.Members = []hub.CompanionConversation{a, b, d}
	route.RouteSkipped = true
	check("ordered subset", base, route, true)
	for name, list := range map[string][]hub.CompanionConversation{
		"duplicate": {a, b, b}, "reordered": {a, d, b}, "self": {a, a}, "expanded": {a, b, d, d},
	} {
		bad := route
		bad.Members = list
		check(name, base, bad, false)
	}
	changed := route
	changed.BaseMembers = 3
	check("invented base", base, changed, false)
	changed = route
	changed.RouteSkipped = false
	check("hidden trim", base, changed, false)
	committed := base
	committed.Stage = "publishing"
	check("second dispatch", committed, route, false)
	if sameCompanionRound(committed, base) {
		t.Error("publication rewound to executing")
	}
	check("resume identical decision", committed, committed, true)
	src := base
	src.ContextMode = hub.CompanionContextAuto
	dst := src
	dst.SelectedMode, dst.SelectionSource = hub.CompanionContextHandoff, "model"
	dst.Roster, dst.Members = all, []hub.CompanionConversation{a, c}
	check("auto handoff", src, dst, true)
	dst.Members = []hub.CompanionConversation{a, c, d}
	check("auto handoff bypassed speaker", src, dst, false)
	src = base
	src.ContextMode = hub.CompanionContextHandoff
	src.Roster = all
	src.Members = []hub.CompanionConversation{a, b}
	src.NextMember = 1
	for _, next := range []hub.CompanionConversation{a, b, c, d} {
		dst = src
		dst.Members = []hub.CompanionConversation{a, b, next}
		check("next handoff "+next.CompanionID, src, dst, next.CompanionID != "B")
	}
	src.NextMember = 0
	check("premature handoff", src, dst, false)
	src = base
	src.ContextMode = hub.CompanionContextRefine
	src.NextMember = len(all) - 1
	dst = src
	dst.RevisionCycle, dst.BaseMembers = 1, 4
	dst.Members = append([]hub.CompanionConversation{a, b, c, d}, all...)
	check("exact next pass", src, dst, true)
	changed = dst
	changed.Members = dst.Members[:6]
	check("partial additional pass", src, changed, false)
	changed = dst
	changed.Members = []hub.CompanionConversation{a, b, c, d, a, b, b, b}
	check("repeat reviewer instead of roster", src, changed, false)
	src.NextMember = 1
	dst.NextMember = 1
	check("early second pass", src, dst, false)
	src = base
	src.ContextMode = hub.CompanionContextBlackboard
	src.NextMember = 1
	entry := hub.CompanionBlackboardEntry{Slot: 0, Author: "A", Text: "first"}
	src.Blackboard = &hub.CompanionBlackboard{Version: 1, Facts: []hub.CompanionBlackboardEntry{entry}}
	dst = src
	dst.Blackboard = src.Blackboard.Clone()
	dst.Blackboard.Version++
	dst.Blackboard.Facts = append(dst.Blackboard.Facts, hub.CompanionBlackboardEntry{Slot: 1, Author: "B", Text: "second"})
	check("append", src, dst, true)
	for name, mutate := range map[string]func(*hub.CompanionBlackboard){
		"replace":      func(bb *hub.CompanionBlackboard) { bb.Facts[0].Text = "overwrite" },
		"erase":        func(bb *hub.CompanionBlackboard) { bb.Facts = bb.Facts[1:] },
		"impersonate":  func(bb *hub.CompanionBlackboard) { bb.Facts[1].Author = "A" },
		"wrong slot":   func(bb *hub.CompanionBlackboard) { bb.Facts[1].Slot = 0 },
		"version skip": func(bb *hub.CompanionBlackboard) { bb.Version++ },
	} {
		changed = dst
		changed.Blackboard = dst.Blackboard.Clone()
		mutate(changed.Blackboard)
		check(name, src, changed, false)
	}
	src.Stage = "publishing"
	check("replay board", src, dst, false)
}
