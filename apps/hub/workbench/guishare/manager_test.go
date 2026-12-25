package guishare

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
)

type stubRemoteCommandStore struct {
	hub.RemoteCommandStore
}

func TestSlotLifecycleAndNonBlockingCurrent(t *testing.T) {
	t.Parallel()
	var slot Slot
	if got := slot.Current(); got != (Invitation{}) {
		t.Fatalf("zero Slot.Current() = %+v, want empty", got)
	}

	// Open blocks on announce, while Current stays lock-free and non-blocking.
	entered := make(chan struct{})
	release := make(chan struct{})
	openDone := make(chan error, 1)
	go func() {
		_, err := slot.Open(context.Background(), context.Background(), nil, "s1", false, 5*time.Second, func(ctx context.Context, announce func(string) error) error {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
			if err := announce("http://127.0.0.1:1#tok"); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		})
		openDone <- err
	}()
	<-entered
	curDone := make(chan Invitation, 1)
	go func() { curDone <- slot.Current() }()
	select {
	case inv := <-curDone:
		if inv != (Invitation{}) {
			t.Fatalf("pending Open leaked invitation %+v", inv)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Slot.Current() blocked behind active Open")
	}
	close(release)
	if err := <-openDone; err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	inv := slot.Current()
	if inv.ID == "" || inv.Session != "s1" || inv.Link != "http://127.0.0.1:1#tok" {
		t.Fatalf("unexpected active invitation: %+v", inv)
	}
	if _, err := slot.Open(context.Background(), context.Background(), nil, "s2", false, time.Second, func(context.Context, func(string) error) error {
		return nil
	}); !errors.Is(err, ErrInvitationActive) {
		t.Fatalf("second Open = %v, want ErrInvitationActive", err)
	}
	if err := slot.Revoke("wrong"); !errors.Is(err, ErrInvitationChanged) {
		t.Fatalf("Revoke(wrong) = %v, want ErrInvitationChanged", err)
	}
	if slot.RevokeSession("s2") {
		t.Fatal("RevokeSession(s2) matched s1")
	}
	if !slot.RevokeSession("s1") {
		t.Fatal("RevokeSession(s1) did not revoke active slot")
	}
	if got := slot.Current(); got != (Invitation{}) {
		t.Fatalf("Current after RevokeSession = %+v, want empty", got)
	}

	// Closing abort wakes Open before Close runs (no deadlock).
	abort := make(chan struct{})
	aborted := make(chan error, 1)
	abortEntered := make(chan struct{})
	go func() {
		_, err := slot.Open(context.Background(), context.Background(), abort, "s3", false, 5*time.Second, func(ctx context.Context, _ func(string) error) error {
			close(abortEntered)
			<-ctx.Done()
			return ctx.Err()
		})
		aborted <- err
	}()
	<-abortEntered
	close(abort)
	slot.Close()
	if err := <-aborted; !errors.Is(err, ErrInvitationAborted) {
		t.Fatalf("aborted Open = %v, want ErrInvitationAborted", err)
	}

	// StartAsync replaces and clears Current when the run ends.
	ready := make(chan string, 1)
	finished := make(chan error, 1)
	stopAsync := make(chan struct{})
	slot.StartAsync(context.Background(), "s4", true, func(ctx context.Context, announce func(string) error) error {
		_ = announce("http://127.0.0.1:2#async")
		select {
		case <-stopAsync:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}, func(link string) { ready <- link }, func(err error, current bool) {
		if !current {
			t.Errorf("expected active StartAsync generation")
		}
		finished <- err
	})
	if got := <-ready; got != "http://127.0.0.1:2#async" {
		t.Fatalf("StartAsync ready = %q", got)
	}
	if cur := slot.Current(); cur.Session != "s4" || !cur.Write || cur.Link != "http://127.0.0.1:2#async" {
		t.Fatalf("StartAsync Current = %+v", cur)
	}
	close(stopAsync)
	if err := <-finished; err != nil {
		t.Fatalf("StartAsync done err = %v", err)
	}
	if cur := slot.Current(); cur != (Invitation{}) {
		t.Fatalf("StartAsync Current after exit = %+v, want empty", cur)
	}
}

func TestSlotTimeoutAndEarlyFailure(t *testing.T) {
	t.Parallel()
	var slot Slot
	if _, err := slot.Open(context.Background(), context.Background(), nil, "fail", false, time.Second, func(context.Context, func(string) error) error {
		return errors.New("boom")
	}); !errors.Is(err, ErrInvitationFailed) {
		t.Fatalf("early failure = %v, want ErrInvitationFailed", err)
	}
	if _, err := slot.Open(context.Background(), context.Background(), nil, "slow", false, 30*time.Millisecond, func(ctx context.Context, _ func(string) error) error {
		<-ctx.Done()
		return ctx.Err()
	}); !errors.Is(err, ErrInvitationTimeout) {
		t.Fatalf("timeout = %v, want ErrInvitationTimeout", err)
	}
}

func TestResolveCommandStorePrefersExplicit(t *testing.T) {
	t.Parallel()
	explicit := &stubRemoteCommandStore{}
	got, err := resolveCommandStore(explicit, nil)
	if err != nil || got != explicit {
		t.Fatalf("expected explicit command store, got=%v err=%v", got, err)
	}
	if _, err := resolveCommandStore(nil, nil); err == nil {
		t.Fatal("expected error when no command store is available")
	}
}

func TestSlotOpenDoesNotResurrectExitedInvitation(t *testing.T) {
	t.Parallel()
	for i := 0; i < 200; i++ {
		var slot Slot
		_, err := slot.Open(context.Background(), context.Background(), nil, "ephemeral", false, time.Second, func(ctx context.Context, announce func(string) error) error {
			return announce("http://127.0.0.1:1#exit-now")
		})
		if err == nil {
			// If Open won the race before defer ran, the goroutine exits right
			// after and Current must clear cleanly.
			deadline := time.Now().Add(time.Second)
			for slot.Current() != (Invitation{}) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
		} else if !errors.Is(err, ErrInvitationFailed) {
			t.Fatalf("iteration %d: unexpected err %v", i, err)
		}
		if cur := slot.Current(); cur != (Invitation{}) {
			t.Fatalf("iteration %d: zombie invitation persisted after exit: %+v", i, cur)
		}
	}
}

func TestStartAsyncReportsStaleGeneration(t *testing.T) {
	t.Parallel()
	var slot Slot
	stopFirst := make(chan struct{})
	firstEntered := make(chan struct{})
	firstDone := make(chan bool, 1)
	slot.StartAsync(context.Background(), "first", false, func(ctx context.Context, _ func(string) error) error {
		close(firstEntered)
		<-ctx.Done()
		<-stopFirst
		return errors.New("stale failure")
	}, nil, func(_ error, current bool) {
		firstDone <- current
	})
	<-firstEntered

	stopSecond := make(chan struct{})
	secondDone := make(chan bool, 1)
	go func() {
		slot.StartAsync(context.Background(), "second", false, func(ctx context.Context, _ func(string) error) error {
			<-stopSecond
			return nil
		}, nil, func(_ error, current bool) {
			secondDone <- current
		})
	}()
	time.Sleep(20 * time.Millisecond)
	close(stopFirst)
	if isCurrent := <-firstDone; isCurrent {
		t.Fatal("replaced StartAsync reported current=true")
	}
	close(stopSecond)
	if isCurrent := <-secondDone; !isCurrent {
		t.Fatal("active StartAsync reported current=false")
	}
}

func TestWorkspaceLabels(t *testing.T) {
	tabs := []relay.Tab{{Label: "private session", Conversation: func(context.Context, <-chan relay.GUIAction, func(syncwire.GUI) bool) {}}, {Label: "private window"}}
	labelWorkspace(tabs)
	if tabs[0].Label != "对话 1" || tabs[1].Label != "终端 2" {
		t.Fatal(tabs)
	}
}

func TestCancelBeforeInvitationPublication(t *testing.T) {
	var s Slot
	defer s.Close()
	for _, pre := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		if pre {
			cancel()
		}
		var started bool
		_, err := s.Open(ctx, t.Context(), nil, "session", true, time.Second, func(share context.Context, announce func(string) error) error {
			started = true
			// Hold publication until the opening request is gone.
			s.stateMu.Lock()
			_ = announce("local")
			cancel()
			s.stateMu.Unlock()
			<-share.Done()
			return share.Err()
		})
		cancel()
		if !errors.Is(err, context.Canceled) || s.Current().ID != "" || started == pre {
			t.Fatal(pre, err, started, s.Current())
		}
	}
}
func TestNaturalExitReleasesContext(t *testing.T) {
	var s Slot
	defer s.Close()
	var child context.Context
	release := make(chan struct{})
	_, err := s.Open(t.Context(), t.Context(), nil, "test", false, time.Second, func(ctx context.Context, announce func(string) error) error {
		child = ctx
		_ = announce("local")
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	close(release)
	<-done
	if child.Err() == nil || s.Current().ID != "" {
		t.Fatal("retained finished share")
	}
}
