package product

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

type wakeChannelProbe struct {
	hub.TeamStore
	channel  hub.TeamChannelStore
	once     sync.Once
	observed func()
}

func (p *wakeChannelProbe) TeamChannel(ctx context.Context, id string) (hub.TeamChannel, error) {
	result, err := p.channel.TeamChannel(ctx, id)
	p.once.Do(p.observed)
	return result, err
}

func TestBotSplitChatSettledPeerDuringReviewLookup(t *testing.T) {
	f := newChannelFixture(t)
	d := f.s.Delegation
	d.ConfigureAutoWake(f.lead.ID, AutoWakePolicy{Enabled: true, MaxWakes: 2})
	store := f.s.Teams.Store
	f.s.Teams.Store = &wakeChannelProbe{TeamStore: store, channel: store.(hub.TeamChannelStore), observed: func() {
		// The old check has already been answered. A different worker exits
		// after reading the roster but before releasing the scheduled wake.
		d.NotifyWorkerUpdate(f.lead.ID, f.b.ID, "worker_exit:"+f.b.ID)
	}}
	d.NotifyWorkerUpdate(f.lead.ID, f.a.ID, "check_in:"+f.a.ID)
	assertBotDigest(t, f, 1)
}

func TestBotSplitChatRetainsSettlementThroughBrief(t *testing.T) {
	f := newChannelFixture(t)
	d := f.s.Delegation
	d.ConfigureAutoWake(f.lead.ID, AutoWakePolicy{Enabled: true, MaxWakes: 2})
	key := reviewTeam{lead: f.lead.ID, team: f.team}
	owner := reviewOwner{key, f.a.ID, f.a.SessionID, "task", "turn", "exec"}
	split := &f.s.Teams.split
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := split.checkIn(ctx, owner, "design", "first draft", 3*time.Second, func() {
			d.NotifyWorkerUpdate(f.lead.ID, f.b.ID, "worker_exit:"+f.b.ID)
			d.NotifyWorkerUpdate(f.lead.ID, f.a.ID, "check_in:"+f.a.ID)
		})
		done <- err
	}()
	first := workerReceive(t, f.requests)
	if !strings.Contains(first.Prompt, "[Split Chat:") || strings.Contains(first.Prompt, "auto-wake digest") {
		t.Fatal(first.Prompt)
	}
	page, err := split.review(ctx, key, 0)
	if err != nil || len(page.Checks) != 1 {
		t.Fatal(page, err)
	}
	if err = split.guide(ctx, owner, page.Checks[0].CheckID, "proceed", "ok"); err != nil {
		t.Fatal(err)
	}
	if err = workerReceive(t, done); err != nil {
		t.Fatal(err)
	}
	assertBotDigest(t, f, 2)
}

func assertBotDigest(t *testing.T, f channelFixture, count int) {
	t.Helper()
	select {
	case req := <-f.requests:
		if !strings.Contains(req.Prompt, "auto-wake digest") || strings.Contains(req.Prompt, "first draft") {
			t.Fatal("expected a separate outcome", req.Prompt)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("peer settlement dropped", f.s.Delegation.State(f.lead.ID))
	}
	waitIdle(t, f.s, f.lead.ID)
	if st := f.s.Delegation.State(f.lead.ID); st.WakesUsed != count || st.Pending {
		t.Fatal(st)
	}
}

func TestBotChecksOnlyCoalescesWithoutSettlementCharges(t *testing.T) {
	f := newChannelFixture(t)
	ctx := t.Context()
	lead := f.lead.ID
	d := f.s.Delegation
	if err := f.s.ConfigureBotWakePolicy(ctx, lead, AutoWakePolicy{Enabled: true, ChecksOnly: true, MaxWakes: 2}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 32; i++ {
		d.NotifyWorkerUpdate(lead, f.a.ID, "worker_exit:"+f.a.ID)
	}
	st := d.State(lead)
	if !st.ChecksOnly || !st.Enabled || st.Pending || st.WakesUsed != 0 {
		t.Fatal(st)
	}
	split := &f.s.Teams.split
	key := reviewTeam{lead: lead, team: f.team}
	owner := reviewOwner{key, f.a.ID, f.a.SessionID, "t", "turn", "exec"}
	result := make(chan workerGuidance, 1)
	go func() {
		r, _ := split.checkIn(ctx, owner, "picker", "uncertain", time.Second, func() {
			d.NotifyWorkerUpdate(lead, f.a.ID, "check_in:"+f.a.ID)
			d.NotifyWorkerUpdate(lead, f.b.ID, "worker_exit:"+f.b.ID)
		})
		result <- r
	}()
	req := workerReceive(t, f.requests)
	page, e := split.review(ctx, key, 0)
	if e != nil || len(page.Checks) != 1 || !strings.Contains(req.Prompt, "uncertain") {
		t.Fatal(e, page)
	}
	if e = split.guide(ctx, owner, page.Checks[0].CheckID, "revise", "use rule 37"); e != nil {
		t.Fatal(e)
	}
	if r := workerReceive(t, result); r.Decision != "revise" {
		t.Fatal(r)
	}
	waitIdle(t, f.s, lead)
	d.NotifyWorkerUpdate(lead, f.a.ID, "worker_exit:"+f.a.ID)
	if st = d.State(lead); st.Pending || st.WakesUsed != 1 {
		t.Fatal(st)
	}
	if e = f.s.ConfigureBotAutoWake(ctx, lead, true, 2); e != nil {
		t.Fatal(e)
	}
	d.NotifyWorkerUpdate(lead, f.a.ID, "worker_exit:"+f.a.ID)
	assertBotDigest(t, f, 2)
}

func TestBotSplitChatDoesNotWakeTwiceForReportedTurn(t *testing.T) {
	f := newChannelFixture(t)
	f.actor(t, f.a)
	latest, err := f.s.Store.LatestTurn(t.Context(), f.a.SessionID)
	if err != nil || latest.ID == "" {
		t.Fatal(err, latest)
	}
	d := f.s.Delegation
	d.ConfigureAutoWake(f.lead.ID, AutoWakePolicy{Enabled: true, MaxWakes: 3})
	d.NotifyWorkerUpdate(f.lead.ID, f.b.ID, "worker_exit:"+f.b.ID)
	assertBotDigest(t, f, 1)
	// The roster for B's wake already included A's completed turn. A delayed
	// callback after admission should not spend another wake or obstruct a user.
	d.HandleSessionExit(hub.ExecutionExit{SessionID: f.a.SessionID, TurnID: latest.ID})
	if st := d.State(f.lead.ID); st.Pending || st.WakesUsed != 1 {
		t.Fatal("duplicate notification", st)
	}
	// A subsequent, independently requested digest must still be delivered.
	d.NotifyWorkerUpdate(f.lead.ID, f.a.ID, "explicit update")
	assertBotDigest(t, f, 2)
}

func TestBotSplitChatWaitingDoesNotMaskResumedAttempt(t *testing.T) {
	f := newChannelFixture(t)
	d := f.s.Delegation
	d.ConfigureAutoWake(f.lead.ID, AutoWakePolicy{Enabled: true, MaxWakes: 2})
	waiting := workerExit{"same", "before"}
	d.mu.Lock()
	d.leads[f.lead.ID].reported = map[string]workerExit{f.a.ID: waiting}
	d.mu.Unlock()
	notify := func(e workerExit) { d.notifyWorker(f.lead.ID, f.a.ID, "worker_exit:"+f.a.ID, e) }
	notify(waiting)
	if d.State(f.lead.ID).Pending {
		t.Fatal("duplicate waiting event")
	}
	notify(workerExit{"same", "resumed"})
	assertBotDigest(t, f, 1)
}
