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
	key := reviewTeam{f.lead.ID, f.team}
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
