package product

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

type channelFixture struct {
	requests chan engine.Request
	s        *HubService
	lead     hub.Session
	team     string
	a, b     hub.Worker
	mb       hub.TeamMailboxStore
	tool     *TeamTool
}

func newChannelFixture(t *testing.T) channelFixture {
	t.Helper()
	ctx := t.Context()
	s, requests := fixture(t)
	lead, err := s.Create(ctx, "Lead", "")
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.Teams.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	add := func(name string) hub.Worker {
		w, e := s.AddWorker(ctx, lead.ID, team.Team.ID, name, s.DefaultTarget, true)
		if e != nil {
			t.Fatal(e)
		}
		return w
	}
	return channelFixture{requests, s, lead, team.Team.ID, add("契约"), add("验证"), s.Teams.Store.(hub.TeamMailboxStore), &TeamTool{Service: s, ProductID: lead.ID}}
}

func (f channelFixture) digest(t *testing.T) teamDigestPayload {
	t.Helper()
	d, err := f.tool.teamDigest(t.Context(), f.s.Teams.Store)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (f channelFixture) wait(t *testing.T, after uint64, want string) uint64 {
	t.Helper()
	d, err := f.tool.teamWait(t.Context(), f.s.Teams.Store, after, 0)
	if err != nil || d["status"] != want {
		t.Fatalf("wait(%d) = %v, want %s, err=%v", after, d["status"], want, err)
	}
	seq := d["latest_seq"].(uint64)
	if want == "changed" && seq <= after || want == "timeout" && seq != after {
		t.Fatalf("unexpected cursor %d -> %d (%s)", after, seq, want)
	}
	return seq
}

func TestTeamChannelMailAloneWakesLeadWithoutCopyingBody(t *testing.T) {
	f := newChannelFixture(t)
	ctx := t.Context()
	d := f.digest(t)
	m, err := f.mb.PostTeamMessage(ctx, f.lead.ID, f.team, f.a.ID, f.b.ID, "契约", "PRIVATE-214")
	if err != nil {
		t.Fatal(err)
	}
	seq := f.wait(t, d.LatestSeq, "changed")
	f.wait(t, seq, "timeout")
	raw, _ := json.Marshal(f.digest(t))
	var info struct {
		Mail uint64 `json:"message_seq"`
	}
	if err = json.Unmarshal(raw, &info); err != nil || info.Mail != m.Sequence || strings.Contains(string(raw), "PRIVATE-214") {
		t.Fatalf("digest must point to mail, not contain it: %s", raw)
	}
	if f.s.Teams.Status(f.a.ID).Active || f.s.Teams.Status(f.b.ID).Active {
		t.Fatal("reading mail started a worker")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = f.tool.teamWait(canceled, f.s.Teams.Store, seq, 20000); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait cancellation: %v", err)
	}
}

func TestTeamChannelLeadSeesQueueHeadWhileTailUnchanged(t *testing.T) {
	f := newChannelFixture(t)
	ctx := t.Context()
	queue := func(scope string) hub.WorkerTask {
		task, err := f.s.Teams.EnqueueWorker(ctx, f.lead.ID, f.team, f.a.ID, scope, nil)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	head := queue("check contract")
	queue("second remains queued")
	d := f.digest(t)
	if err := f.s.Teams.CancelQueuedTask(ctx, f.lead.ID, f.team, f.a.ID, head.ID); err != nil {
		t.Fatal(err)
	}
	seq := f.wait(t, d.LatestSeq, "changed")
	f.wait(t, seq, "timeout")
}

func TestTeamChannelRejectsUnknownMailboxRecipient(t *testing.T) {
	f := newChannelFixture(t)
	ctx := t.Context()
	if _, err := f.mb.PostTeamMessage(ctx, f.lead.ID, f.team, f.a.ID, "", "广播", "everyone"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.mb.TeamMessages(ctx, f.lead.ID, f.team, "missing", 0, 32); err == nil || len(got) > 0 {
		t.Fatalf("unknown member received %d messages: %v", len(got), err)
	}
}
