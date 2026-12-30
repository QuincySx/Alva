package sqlite

import (
	"github.com/QuincySx/Alva/apps/hub"
	"path/filepath"
	"strings"
	"testing"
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
	a := hub.WorkerAssignment{Scope: "make labels", Checkpoint: "check one anonymous label"}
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
		focus, err := s.ActiveWorkerCheckpoint(ctx, sid)
		if err != nil || focus != want {
			t.Fatal(focus, want, err)
		}
	}
	assert(w.SessionID, "")
	c, e := s.ClaimWorkerTask(ctx, l.ID, team, w.ID)
	if e != nil || c.Claim == nil || c.Task.ID != job.ID || !strings.Contains(c.Claim.Turn.Prompt, a.Checkpoint) {
		t.Fatal(c, e)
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
