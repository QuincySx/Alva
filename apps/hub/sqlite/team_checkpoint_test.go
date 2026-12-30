package sqlite

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestWorkerCheckpointPersistsUntilThisTaskEnds(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "store")
	s, e := Open(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = s.Close() }()
	l, group, sibling, _ := teamFixture(t, s)
	team := group.Team.ID
	w, e := s.AddWorker(ctx, l.ID, team, "audit", target("alva"))
	if e != nil {
		t.Fatal(e)
	}
	a := hub.WorkerAssignment{Scope: "make labels", Checkpoint: "check one anonymous label", BriefPattern: "[A-Z]{2}[0-9]"}
	if _, e = s.EnqueueWorkerAssignment(ctx, l.ID, team, sibling.ID, a, "", ""); e == nil {
		t.Fatal("unsupported engine admitted")
	}
	job, e := s.EnqueueWorkerAssignment(ctx, l.ID, team, w.ID, a, "", "")
	if e != nil || job.RequiredBranchID == "" {
		t.Fatal(job, e)
	}
	next := enqueue(t, s, l.ID, team, w.ID, "ordinary", nil)
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	assert := func(sid, want string) {
		t.Helper()
		focus, err := s.ActiveWorkerReview(ctx, sid)
		if err != nil || focus.Focus != want || !focus.Accepts("BN3") || focus.Accepts("K1360 BN3") != (want == "") {
			t.Fatal(focus, want, err)
		}
	}
	assert(w.SessionID, "")
	c, e := s.ClaimWorkerTask(ctx, l.ID, team, w.ID)
	if e != nil || c.Claim == nil || c.Task.ID != job.ID || !strings.Contains(c.Claim.Turn.Prompt, a.Checkpoint) || !strings.Contains(c.Claim.Turn.Prompt, a.BriefPattern) {
		t.Fatal(c, e)
	}
	for _, hint := range []string{"already available", "check_in alone", "missing evidence"} {
		if !strings.Contains(c.Claim.Turn.Prompt, hint) {
			t.Errorf("missing instruction to avoid repeated reads %q", hint)
		}
	}
	assert(w.SessionID, a.Checkpoint)
	assert(sibling.SessionID, "")
	assert(l.ID, "")
	complete(t, s, *c.Claim, "native-audit")
	assert(w.SessionID, "")
	c, e = s.ClaimWorkerTask(ctx, l.ID, team, w.ID)
	if e != nil || c.Claim == nil || c.Task.ID != next.ID || strings.Contains(c.Claim.Turn.Prompt, a.Checkpoint) {
		t.Fatal(c, e)
	}
	assert(w.SessionID, "")
	complete(t, s, *c.Claim, "native-audit")
}
