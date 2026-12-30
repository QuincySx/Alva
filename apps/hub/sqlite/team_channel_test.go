package sqlite

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestTeamChannelConcurrentRoutingAcrossReopen(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "private")
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()
	lead, team, a, b := teamFixture(t, s)
	other, otherTeam, x, _ := teamFixture(t, s)
	id := team.Team.ID
	for _, bad := range [][4]string{{other.ID, id, x.ID, b.ID}, {lead.ID, id, a.ID, x.ID}, {lead.ID, otherTeam.Team.ID, a.ID, b.ID}} {
		if _, e := s.PostTeamMessage(ctx, bad[0], bad[1], bad[2], bad[3], "", "wrong"); e == nil {
			t.Fatal("cross-team write accepted")
		}
	}
	if _, e := s.PostTeamMessage(ctx, other.ID, otherTeam.Team.ID, x.ID, "", "other", "unrelated"); e != nil {
		t.Fatal(e)
	}
	const lanes = 8
	var wg sync.WaitGroup
	for lane := range lanes {
		wg.Go(func() {
			to := []string{a.ID, b.ID, hub.TeamLead, ""}[lane%4]
			from := b.ID
			if to != a.ID {
				from = a.ID
			}
			for n := range hub.MaxTeamMessagesPerTeam / lanes {
				if _, e := s.PostTeamMessage(ctx, lead.ID, id, from, to, "order", fmt.Sprintf("%d/%d", lane, n)); e != nil {
					t.Errorf("post %d/%d: %v", lane, n, e)
					return
				}
			}
		})
	}
	wg.Wait()
	if _, e := s.PostTeamMessage(ctx, lead.ID, id, a.ID, b.ID, "", "overflow"); e == nil {
		t.Fatal("admitted above mailbox limit")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		session, recipient string
		count              int
	}{{lead.ID, "", 256}, {a.SessionID, a.ID, 128}, {b.SessionID, b.ID, 128}} {
		ch, e := s.TeamChannel(ctx, v.session)
		if e != nil || ch.Team.ID != id {
			t.Fatalf("reopen: %s %v", ch.Team.ID, e)
		}
		var after uint64
		seen := map[string]bool{}
		for {
			batch, e := s.TeamMessages(ctx, lead.ID, id, v.recipient, after, 7)
			if e != nil {
				t.Fatal(e)
			}
			if len(batch) == 0 {
				break
			}
			for _, m := range batch {
				if m.TeamID != id || seen[m.Body] || m.Sequence <= after || v.recipient != "" && m.ToWorkerID != "" && m.ToWorkerID != v.recipient {
					t.Fatalf("leak, duplicate or disorder: %+v", m)
				}
				seen[m.Body] = true
				after = m.Sequence
			}
		}
		if len(seen) != v.count || after != ch.MessageSeq {
			t.Errorf("recipient %q received %d/%d, cursor %d/%d", v.recipient, len(seen), v.count, after, ch.MessageSeq)
		}
	}
	if err := s.EndTeam(ctx, lead.ID, id); err != nil {
		t.Fatal(err)
	}
	next, e := s.CreateTeam(ctx, lead.ID)
	if e != nil {
		t.Fatal(e)
	}
	if ch, e := s.TeamChannel(ctx, lead.ID); e != nil || ch.Team.ID != next.Team.ID || ch.MessageSeq != 0 || len(ch.Members) > 0 {
		t.Fatalf("new team inherited old channel: %+v %v", ch, e)
	}
	if _, e = s.PostTeamMessage(ctx, lead.ID, id, a.ID, b.ID, "", "late"); e == nil {
		t.Fatal("ended team accepted mail")
	}
}
