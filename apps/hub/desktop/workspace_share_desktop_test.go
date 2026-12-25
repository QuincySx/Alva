//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
)

type blockingInvitationsPort struct {
	entered chan struct{}
	release chan struct{}
	calls   atomic.Int32
	inv     guishare.Invitation
	err     error
}

func (p *blockingInvitationsPort) OpenWorkspace(context.Context, []string, []string, bool) (guishare.Invitation, error) {
	return p.inv, p.err
}
func (p *blockingInvitationsPort) Open(context.Context, string, bool) (guishare.Invitation, error) {
	return p.inv, p.err
}
func (p *blockingInvitationsPort) Revoke(context.Context, string) error { return p.err }
func (p *blockingInvitationsPort) Current(ctx context.Context) (guishare.Invitation, error) {
	if p.calls.Add(1) == 1 && p.entered != nil {
		close(p.entered)
	}
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return guishare.Invitation{}, ctx.Err()
		}
	}
	return p.inv, p.err
}

func TestWorkspaceShareRefreshHostDoesNotBlockAndRetainsLastGood(t *testing.T) {
	t.Parallel()
	port := &blockingInvitationsPort{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		inv:     guishare.Invitation{ID: "inv-1", Session: "s-1", Link: "http://127.0.0.1:9#tok", Write: true},
	}
	p := &NativePage{client: &desktopapi.Client{Invitations: port}}
	var share workspaceShare
	defer share.close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		share.refreshHost(p)
	}()
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("refreshHost blocked synchronously on api.Current")
	}
	<-port.entered
	// Coalesces duplicate refreshes while one is already in flight.
	share.refreshHost(p)
	if got := port.calls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced Current call, got %d", got)
	}
	close(port.release)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		share.mu.Lock()
		loaded := share.hostLoaded
		cur := share.hostCurrent
		share.mu.Unlock()
		if loaded {
			if cur != port.inv {
				t.Fatalf("cached invitation = %+v, want %+v", cur, port.inv)
			}
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Clear cooldown and verify transient error preserves last-known-good hostCurrent.
	share.mu.Lock()
	share.hostLastRefresh = time.Time{}
	share.mu.Unlock()
	port.entered = nil
	port.release = nil
	port.err = errors.New("rpc unavailable")
	share.refreshHost(p)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		share.mu.Lock()
		hostErr := share.hostErr
		cur := share.hostCurrent
		refreshing := share.hostRefreshing
		share.mu.Unlock()
		if !refreshing && hostErr {
			if cur != port.inv {
				t.Fatalf("transient error zeroed last-known-good invitation: got %+v", cur)
			}
			// Cooldown suppresses back-to-back Current RPCs within hostRefreshCooldown.
			before := port.calls.Load()
			share.refreshHost(p)
			if got := port.calls.Load(); got != before {
				t.Fatalf("cooldown failed: calls grew from %d to %d", before, got)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("refreshHost did not record transient error")
}

func TestWorkspaceShareStaleRefreshCannotOverwriteMutationAndCloseJoinsOps(t *testing.T) {
	t.Parallel()
	port := &blockingInvitationsPort{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		inv:     guishare.Invitation{ID: "stale", Session: "s-1", Link: "http://127.0.0.1:9#stale"},
	}
	p := &NativePage{client: &desktopapi.Client{Invitations: port}}
	var share workspaceShare

	share.refreshHost(p)
	<-port.entered

	opEntered := make(chan struct{})
	opRelease := make(chan struct{})
	fresh := guishare.Invitation{ID: "fresh", Session: "s-1", Link: "http://127.0.0.1:9#fresh", Write: true}
	share.runHostOp(p, func(context.Context) (guishare.Invitation, error) {
		close(opEntered)
		<-opRelease
		return fresh, nil
	}, true)
	<-opEntered

	// Release stale refresh first; it must not overwrite fresh mutation result.
	close(port.release)
	close(opRelease)

	share.close()
	share.mu.Lock()
	got := share.hostCurrent
	refreshing := share.hostRefreshing
	busy := share.busy
	share.mu.Unlock()
	if got != fresh || refreshing || busy {
		t.Fatalf("stale refresh overwrote or close returned early: got=%+v refreshing=%v busy=%v", got, refreshing, busy)
	}
}

func TestWorkspaceShareCloseCancelsPendingHostRefresh(t *testing.T) {
	t.Parallel()
	port := &blockingInvitationsPort{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	p := &NativePage{client: &desktopapi.Client{Invitations: port}}
	var share workspaceShare
	share.refreshHost(p)
	<-port.entered
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		share.close()
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("workspaceShare.close hung waiting on pending api.Current")
	}
}

func TestWorkspaceShareCloseCancelsMutation(t *testing.T) {
	var s workspaceShare
	entered := make(chan struct{})
	s.runHostOp(nil, func(ctx context.Context) (guishare.Invitation, error) {
		close(entered)
		<-ctx.Done()
		return guishare.Invitation{}, ctx.Err()
	}, true)
	<-entered
	done := make(chan struct{})
	go func() { s.close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("mutation did not stop")
	}
}
