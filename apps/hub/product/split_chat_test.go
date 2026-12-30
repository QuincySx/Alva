package product

import (
	"errors"
	"fmt"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestSplitChatWorkerThreadHasBothDirectionsAndNoUnrelatedMail(t *testing.T) {
	ctx := t.Context()
	f := newChannelFixture(t)
	s := f.s
	w := f.a
	target, err := s.SplitChatTarget(ctx, f.lead.ID, w.SessionID)
	if err != nil || target.TeamID != f.team || target.WorkerID != w.ID || target.WorkerName != w.Name {
		t.Fatalf("split target %+v %v", target, err)
	}
	if _, err = s.SplitChatTarget(ctx, f.b.SessionID, w.SessionID); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("a peer claimed lead visibility", err)
	}
	if _, err = s.WorkerThread(ctx, f.b.SessionID, f.team, w.ID, 0, 0); err == nil {
		t.Fatal("peer read lead thread")
	}
	for _, id := range []string{"", " ", f.b.ID + " ", "all", hub.TeamLead, "missing"} {
		if _, err = s.PostWorkerNote(ctx, f.lead.ID, f.team, id, "do not broadcast"); err == nil {
			t.Fatalf("unscoped note admitted to %q", id)
		}
	}
	post := func(from, to, body string) {
		if _, e := f.mb.PostTeamMessage(ctx, f.lead.ID, f.team, from, to, "", body); e != nil {
			t.Fatal(e)
		}
	}
	note, err := s.PostWorkerNote(ctx, f.lead.ID, f.team, w.ID, "lead note")
	if err != nil || note.FromWorkerID != hub.TeamLead {
		t.Fatal(note, err)
	}
	post(f.b.ID, hub.TeamLead, "other-private")
	post(f.b.ID, w.ID, "peer task")
	post(w.ID, hub.TeamLead, "report")
	post(w.ID, f.b.ID, "verified")
	post(hub.TeamLead, "", "public")
	get := func(after, before uint64) hub.TeamThreadPage {
		r, e := s.WorkerThread(ctx, f.lead.ID, f.team, w.ID, after, before)
		if e != nil || r.Pump.Active || r.Pending != 0 || r.Page.Member.SessionID != w.SessionID || r.Page.Names[f.b.ID] != f.b.Name {
			t.Fatal(r, e)
		}
		return r.Page
	}
	page := get(0, 0)
	if len(page.Messages) != 5 {
		t.Fatalf("unexpected thread %+v", page)
	}
	for i, want := range []string{"lead note", "peer task", "report", "verified", "public"} {
		if page.Messages[i].Body != want {
			t.Errorf("message %d = %q", i, page.Messages[i].Body)
		}
	}
	cursor := page.Messages[4].Sequence
	for i := range 36 {
		post(w.ID, f.b.ID, fmt.Sprint(i))
	}
	first := get(cursor, 0)
	if len(first.Messages) != 16 || !first.MoreAfter || first.Messages[0].Body != "0" {
		t.Fatal("forward cursor")
	}
	tail := get(0, 0)
	if len(tail.Messages) != 16 || !tail.MoreBefore || tail.Messages[15].Body != "35" {
		t.Fatal("tail cursor")
	}
	older := get(0, tail.Messages[0].Sequence)
	if len(older.Messages) != 16 || !older.MoreBefore || older.Messages[15].Body != "19" {
		t.Fatal("history cursor")
	}
	if s.Runtime.HasActive() || len(f.requests) != 0 {
		t.Fatal("passive mail started an execution")
	}
}

func TestSplitChatStaleProfileCannotCreateOrSubmit(t *testing.T) {
	s, requests := companionServiceFixture(t)
	ctx := t.Context()
	lead, err := s.Create(ctx, "lead", "")
	if err != nil {
		t.Fatal(err)
	}
	old := saveCompanion(t, s, "编码检查")
	current := old
	current.Role = "审核接口"
	current, err = s.SaveCompanionProfile(ctx, current, old.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SubmitCompanion(ctx, old.OwnerID, old.ID, "不要执行", true, old); !errors.Is(err, hub.ErrCompanionConflict) {
		t.Fatal("changed bot accepted", err)
	}
	if _, err = s.Companions.Conversation(ctx, old.OwnerID, old.ID, "", 0); !errors.Is(err, hub.ErrNotFound) || len(requests) != 0 {
		t.Fatal("stale recipient created a session", err)
	}
	c, err := s.OpenCompanion(ctx, current.OwnerID, current.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	target, err := s.SplitChatTarget(ctx, lead.ID, c.SessionID)
	if err != nil || target.GroupID != "" || target.Profile.Revision != current.Revision || target.Profile.ID != current.ID {
		t.Fatalf("wrong bot %+v %v", target, err)
	}
}
