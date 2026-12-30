package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

type inboxReply struct {
	items []hub.TeamMessage
	ended bool
	err   error
}

func watchMail(ctx context.Context, s *Store, lead, team, to string, after uint64) <-chan inboxReply {
	out := make(chan inboxReply, 1)
	go func() {
		items, ended, err := s.WaitTeamMessages(ctx, lead, team, to, after, 8, 5*time.Second)
		out <- inboxReply{items, ended, err}
	}()
	return out
}

func awaitReaders(t *testing.T, s *Store, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mail.mu.Lock()
		now := len(s.mail.listeners)
		s.mail.mu.Unlock()
		if now == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("inbox readers = %d want %d", now, n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestTeamReceiveManyWaitersNoMissedCommitOrUnrelatedWake(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "hub"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	lead, team, a, b := teamFixture(t, s)
	other, otherTeam, c, _ := teamFixture(t, s)
	id := team.Team.ID
	var waiting []<-chan inboxReply
	for range 32 {
		waiting = append(waiting, watchMail(ctx, s, lead.ID, id, a.ID, 0))
	}
	awaitReaders(t, s, len(waiting))
	if _, err = s.PostTeamMessage(ctx, other.ID, otherTeam.Team.ID, c.ID, "", "", "外部"); err != nil {
		t.Fatal(err)
	}
	supervisor := watchMail(ctx, s, lead.ID, id, "", 0)
	inbound := watchMail(ctx, s, lead.ID, id, hub.TeamLead, 0)
	private, err := s.PostTeamMessage(ctx, lead.ID, id, hub.TeamLead, b.ID, "", "只给乙的私信")
	if err != nil {
		t.Fatal(err)
	}
	assertRead := func(ch <-chan inboxReply, m hub.TeamMessage) {
		t.Helper()
		select {
		case got := <-ch:
			if got.err != nil || got.ended || len(got.items) != 1 || got.items[0].ID != m.ID {
				t.Fatal(got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("lost commit")
		}
	}
	assertRead(supervisor, private)
	awaitReaders(t, s, len(waiting)+1)
	leadOnly, err := s.PostTeamMessage(ctx, lead.ID, id, b.ID, hub.TeamLead, "", "只给主控")
	if err != nil {
		t.Fatal(err)
	}
	assertRead(inbound, leadOnly)
	awaitReaders(t, s, len(waiting))
	m, err := s.PostTeamMessage(ctx, lead.ID, id, b.ID, a.ID, "", "只给甲")
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range waiting {
		assertRead(ch, m)
	}
	awaitReaders(t, s, 0)
	for range 32 {
		// Race both the registration and first read against a new commit.
		ax := watchMail(ctx, s, lead.ID, id, a.ID, m.Sequence)
		bx := watchMail(ctx, s, lead.ID, id, b.ID, m.Sequence)
		m, err = s.PostTeamMessage(ctx, lead.ID, id, hub.TeamLead, "", "", "广播")
		if err != nil {
			t.Fatal(err)
		}
		assertRead(ax, m)
		assertRead(bx, m)
	}
	awaitReaders(t, s, 0)
	if _, _, err = s.WaitTeamMessages(ctx, lead.ID, id, c.ID, 0, 8, time.Second); err == nil {
		t.Fatal("foreign inbox accepted")
	}
	awaitReaders(t, s, 0)
}

func TestTeamReceiveDetachesOnCancellationEndAndClose(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "hub"))
	if err != nil {
		t.Fatal(err)
	}
	lead, team, a, _ := teamFixture(t, s)
	other, otherTeam, b, _ := teamFixture(t, s)
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	detach := watchMail(cancelCtx, s, lead.ID, team.Team.ID, a.ID, 0)
	ending := watchMail(ctx, s, lead.ID, team.Team.ID, a.ID, 0)
	closing := watchMail(ctx, s, other.ID, otherTeam.Team.ID, b.ID, 0)
	awaitReaders(t, s, 3)
	cancel()
	if resp := <-detach; !errors.Is(resp.err, context.Canceled) {
		t.Fatal(resp)
	}
	awaitReaders(t, s, 2)
	if err = s.EndTeam(ctx, lead.ID, team.Team.ID); err != nil {
		t.Fatal(err)
	}
	if resp := <-ending; resp.err != nil || !resp.ended || len(resp.items) > 0 {
		t.Fatal(resp)
	}
	awaitReaders(t, s, 1)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if resp := <-closing; !errors.Is(resp.err, storage.ErrClosed) {
		t.Fatal(resp)
	}
	awaitReaders(t, s, 0)
	if _, _, err = s.WaitTeamMessages(ctx, lead.ID, team.Team.ID, a.ID, 0, 8, time.Second); !errors.Is(err, storage.ErrClosed) {
		t.Fatal(err)
	}
}
