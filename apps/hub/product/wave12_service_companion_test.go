package product

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestCompanion1To1DirectSendBlockedAndDisabledReadOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, requests := companionServiceFixture(t)

	p := saveCompanion(t, s, "mira-bot")
	private, err := s.OpenCompanion(ctx, p.OwnerID, p.ID, true)
	if err != nil {
		t.Fatal(err)
	}

	// Enabled 1:1 companion session must reject raw direct Submit / Turns.Send / SubmitComposerDraft.
	if _, err = s.Submit(ctx, private.SessionID, "direct bypass", nil); err == nil {
		t.Fatal("direct Submit bypassed SubmitCompanion on 1:1 companion session")
	}
	if _, err = s.Turns.Send(ctx, private.SessionID, "turns.send bypass", nil); err == nil {
		t.Fatal("Turns.Send bypassed SubmitCompanion on 1:1 companion session")
	}
	if _, err = s.SubmitComposerDraft(ctx, private.SessionID, "composer bypass", nil, nil); err == nil {
		t.Fatal("SubmitComposerDraft bypassed SubmitCompanion on 1:1 companion session")
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("rejected direct 1:1 companion sends triggered execution")
	}

	// Legitimate SubmitCompanion continues to work cleanly.
	if _, err = s.SubmitCompanion(ctx, p.OwnerID, p.ID, "allowed via SubmitCompanion", true); err != nil {
		t.Fatalf("SubmitCompanion failed: %v", err)
	}
	waitIdle(t, s, private.SessionID)
	<-requests

	// Disable profile without deleting: SessionReadOnly must report true and direct admission must return ErrCompanionDisabled.
	p.Enabled = false
	p, err = s.SaveCompanionProfile(ctx, p, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := s.Companions.SessionReadOnly(ctx, private.SessionID)
	if err != nil || !ro {
		t.Fatalf("disabled 1:1 companion SessionReadOnly=%v err=%v, want true", ro, err)
	}
	if _, err = s.Submit(ctx, private.SessionID, "disabled submit", nil); !errors.Is(err, hub.ErrCompanionDisabled) {
		t.Fatalf("expected ErrCompanionDisabled on disabled 1:1 companion Submit, got %v", err)
	}

	// Also verify disabled group reports SessionReadOnly == true.
	p.Enabled = true
	p, err = s.SaveCompanionProfile(ctx, p, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.SaveCompanionGroup(ctx, hub.CompanionGroup{
		OwnerID:    p.OwnerID,
		Name:       "team-group",
		Members:    []string{p.ID},
		ReplyMode:  "all",
		ReplyLimit: 1,
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	round, err := s.RunCompanionGroup(ctx, p.OwnerID, g.ID, g.Revision, "hello group", nil, true)
	if err != nil || round.Status != "completed" {
		t.Fatalf("RunCompanionGroup failed: %+v %v", round, err)
	}
	<-requests
	g.Enabled = false
	g, err = s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	ro, err = s.Companions.SessionReadOnly(ctx, round.Members[0].SessionID)
	if err != nil || !ro {
		t.Fatalf("disabled group member SessionReadOnly=%v err=%v, want true", ro, err)
	}
}

func TestHubServiceSessionLockShardingConcurrentSessions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, requests := fixture(t)

	// Drain requests so concurrent turns finish promptly.
	doneDrain := make(chan struct{})
	go func() {
		defer close(doneDrain)
		for {
			select {
			case <-requests:
			case <-ctx.Done():
				return
			}
		}
	}()

	const n = 16
	sessions := make([]hub.Session, n)
	stripes := make(map[*sync.Mutex]bool)
	for i := 0; i < n; i++ {
		sess, err := s.Create(ctx, fmt.Sprintf("session-%d", i), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		sessions[i] = sess
		stripes[s.sessionLock(sess.ID)] = true
	}
	if len(stripes) < 2 {
		t.Fatalf("expected sessionLock to shard across multiple stripes, got %d", len(stripes))
	}

	var wg sync.WaitGroup
	errCh := make(chan error, n)
	for _, sess := range sessions {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			start, err := s.Turns.Send(ctx, id, "parallel turn", nil)
			if err != nil {
				errCh <- err
				return
			}
			if runErr := <-start.Done; runErr != nil {
				errCh <- runErr
			}
		}(sess.ID)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent sharded Turn admission failed: %v", err)
	}
}
