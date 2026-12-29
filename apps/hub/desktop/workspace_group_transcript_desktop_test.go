//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func synthesisExample() (hub.CompanionRound, []hub.CompanionMessage) {
	r := hub.CompanionRound{ID: "round", GroupID: "team", GroupRevision: 7, Status: "completed", ContextMode: hub.CompanionContextLead}
	var replies []hub.CompanionMessage
	for _, id := range []string{"lead", "specialist", "final"} {
		m := hub.CompanionConversation{CompanionID: id, SessionID: "s-" + id, Profile: hub.CompanionProfile{Name: id}}
		r.Members = append(r.Members, m)
		replies = append(replies, hub.CompanionMessage{
			ID:          hub.CompanionRoundMessageID(r.ID, r.Members, len(r.Members)-1),
			CompanionID: id, SessionID: m.SessionID, GroupID: r.GroupID, GroupRevision: r.GroupRevision,
			Author: id, Text: "reply " + id, Status: "completed", RoundID: r.ID,
		})
	}
	r.NextMember = len(r.Members)
	return r, replies
}

func TestWorkspaceGroupSummaryRequiresCompleteMatchingSpeakerSequence(t *testing.T) {
	r, replies := synthesisExample()
	for _, mode := range []hub.CompanionContextMode{hub.CompanionContextLead, hub.CompanionContextVote} {
		r.ContextMode = mode
		if !groupHasSynthesis(r, replies) || groupHasSynthesis(r, replies[1:]) {
			t.Fatal("expected only the complete page to have a final reply", mode)
		}
	}
	r.ContextMode, r.SelectionSource, r.SelectedMode = hub.CompanionContextAuto, "model", hub.CompanionContextVote
	if !groupHasSynthesis(r, replies) {
		t.Fatal("auto-selected vote lost the explicit judge")
	}
	for name, mutate := range map[string]func(*hub.CompanionRound, []hub.CompanionMessage){
		"independent": func(r *hub.CompanionRound, _ []hub.CompanionMessage) { r.ContextMode = hub.CompanionContextIndependent },
		"relay":       func(r *hub.CompanionRound, _ []hub.CompanionMessage) { r.ContextMode = hub.CompanionContextRelay },
		"unknown selection": func(r *hub.CompanionRound, _ []hub.CompanionMessage) {
			r.ContextMode = hub.CompanionContextAuto
			r.SelectedMode = hub.CompanionContextLead
		},
		"interrupted":  func(r *hub.CompanionRound, _ []hub.CompanionMessage) { r.Status = "interrupted" },
		"failed":       func(r *hub.CompanionRound, _ []hub.CompanionMessage) { r.Error = "failed" },
		"failed reply": func(_ *hub.CompanionRound, m []hub.CompanionMessage) { m[1].Status = "failed" },
		"empty":        func(_ *hub.CompanionRound, m []hub.CompanionMessage) { m[2].Text = " " },
		"order":        func(_ *hub.CompanionRound, m []hub.CompanionMessage) { m[1], m[0] = m[0], m[1] },
		"revision":     func(_ *hub.CompanionRound, m []hub.CompanionMessage) { m[0].GroupRevision++ },
		"session":      func(_ *hub.CompanionRound, m []hub.CompanionMessage) { m[1].SessionID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			r, replies := synthesisExample()
			mutate(&r, replies)
			if groupHasSynthesis(r, replies) {
				t.Fatal("would hide discussion without a reliable final reply")
			}
		})
	}
}

func TestWorkspaceGroupSummaryRevealsDiscussionAndIndependentAnswers(t *testing.T) {
	p := &NativePage{}
	v := &p.companions
	r, replies := synthesisExample()
	v.kind, v.group.ID = "group", r.GroupID
	v.rounds = []hub.CompanionRound{r}
	v.messages = append([]hub.CompanionMessage{{ID: "user", RoundID: r.ID, Text: "问题"}}, replies...)
	u := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		ui.Column(c).Fill().Children(func() { p.buildGroupTranscript(c, false) })
	}, 740, 720)
	check := func(label string, visible bool) {
		t.Helper()
		u.Frame()
		if _, ok := u.Find(label); ok != visible {
			t.Fatalf("%s visible=%t, want %t", label, ok, visible)
		}
	}
	check("问题", true)
	check("final · 本轮汇总", true)
	check("reply final", true)
	check("reply lead", false)
	check("reply specialist", false)
	companionClick(t, u, "Group round details "+r.ID)
	check("reply lead", true)
	check("reply specialist", true)
	check("Observe group member s-specialist", true)
	check("Group message actions round-specialist", true)
	companionClick(t, u, "Group round details "+r.ID)
	check("reply specialist", false)
	v.rounds[0].ContextMode = hub.CompanionContextIndependent
	check("reply specialist", true)
	check("final · 本轮汇总", false)
	v.rounds[0].ContextMode = hub.CompanionContextLead
	v.group.Deleted = true
	check("reply specialist", true)
	check("Group message actions round-specialist", false)
}
