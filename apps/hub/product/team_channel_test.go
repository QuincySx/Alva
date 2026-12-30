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

func TestTeamChannelDispatchNeedsOnlyOneDigest(t *testing.T) {
	f := newChannelFixture(t)
	if _, err := f.s.Teams.EnqueueWorker(t.Context(), f.lead.ID, f.team, f.b.ID, "existing work", nil); err != nil {
		t.Fatal(err)
	}
	// Treat an omitted queued field as zero only in the lead's own view.
	// A peer's filtered digest is not an availability check.
	lead := f.digest(t)
	if lead.Team.ID != f.team || len(lead.Workers) != 2 {
		t.Fatal(lead)
	}
	queues := map[string]int{}
	for _, w := range lead.Workers {
		if w.Name == "" || w.Lifecycle == "" {
			t.Fatalf("missing dispatch identity: %+v", w)
		}
		queues[w.ID] = w.Queued
	}
	if len(queues) != 2 || queues[f.a.ID] != 0 || queues[f.b.ID] != 1 {
		t.Fatal(queues)
	}
	peer, err := f.actor(t, f.a).tool.teamDigest(t.Context(), f.s.Teams.Store)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range peer.Workers {
		if w.Queued != 0 || w.QueueHead != 0 || w.QueueTail != 0 || w.Snippet != "" {
			t.Fatal("private queue visible to peer")
		}
	}
	if !strings.Contains(teamLeadInstructions, "one digest") || !strings.Contains(teamLeadInstructions, "omitted queued means zero") {
		t.Error("missing single digest dispatch instructions")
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

func TestTeamChannelWakeIsValidWithFullRosterAndLargeLabels(t *testing.T) {
	f := newChannelFixture(t)
	ctx := t.Context()
	for i := range 14 {
		name := strings.Repeat("&", 36) + string(rune('A'+i))
		w, err := f.s.AddWorker(ctx, f.lead.ID, f.team, name, f.s.DefaultTarget, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.s.Teams.EnqueueWorker(ctx, f.lead.ID, f.team, w.ID, "work", nil); err != nil {
			t.Fatal(err)
		}
	}
	m, err := f.mb.PostTeamMessage(ctx, f.lead.ID, f.team, f.a.ID, hub.TeamLead, "result", "private-body")
	if err != nil {
		t.Fatal(err)
	}
	supervisor := NewDelegationSupervisor(f.s)
	defer supervisor.Close(ctx)
	prompt, err := supervisor.buildAutoWakePrompt(ctx, f.lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, raw, _ := strings.Cut(prompt, "\n")
	var wake struct {
		Workers    []autoWakeWorkerSummary `json:"workers"`
		MessageSeq uint64                  `json:"message_seq"`
	}
	if err = json.Unmarshal([]byte(raw), &wake); err != nil || len(wake.Workers) != 16 || wake.MessageSeq != m.Sequence || len(prompt) > 4096 || strings.Contains(raw, "private-body") {
		t.Fatalf("incomplete wake: %d bytes, %d workers, mail=%d, err=%v", len(prompt), len(wake.Workers), wake.MessageSeq, err)
	}
}
