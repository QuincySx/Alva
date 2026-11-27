// INPUT: concurrentOwner and serialOwner lifecycle helpers
// OUTPUT: Regression tests for admission, cancel-and-join close and per-owner closed errors
// POS: [L7 Hub product test] Pins the shared lifecycle every storage/Git owner service delegates to.
package product

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestConcurrentOwnerCloseCancelsAndJoinsAdmittedCalls(t *testing.T) {
	closedErr := errors.New("owner closed")
	owner := newConcurrentOwner(closedErr)
	ctx, end, err := owner.begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if err = owner.close(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close returned %v before the admitted call ended", err)
	}
	if ctx.Err() == nil {
		t.Fatal("close did not cancel the admitted call")
	}
	if _, _, err = owner.begin(t.Context()); !errors.Is(err, closedErr) {
		t.Fatalf("closed owner admitted a call: %v", err)
	}
	end()
	if err = owner.close(t.Context()); err != nil {
		t.Fatalf("retry close did not join: %v", err)
	}
}

func TestConcurrentOwnerAdmitsMultipleCalls(t *testing.T) {
	owner := newConcurrentOwner(errors.New("closed"))
	_, endA, errA := owner.begin(t.Context())
	_, endB, errB := owner.begin(t.Context())
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	endA()
	endB()
	if err := owner.close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestSerialOwnerQueuesAndCloseJoinsAdmittedCall(t *testing.T) {
	closedErr := errors.New("serial closed")
	owner := newSerialOwner(closedErr)
	first, err := owner.acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	queued := make(chan error, 1)
	go func() {
		_, err := owner.acquire(t.Context())
		queued <- err
	}()
	short, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if err = owner.close(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close returned %v before the admitted call ended", err)
	}
	if first.Err() == nil {
		t.Fatal("close did not cancel the admitted call")
	}
	if err = <-queued; !errors.Is(err, closedErr) {
		t.Fatalf("queued caller got %v, want the owner's closed error", err)
	}
	owner.release()
	if err = owner.close(t.Context()); err != nil {
		t.Fatalf("retry close did not join: %v", err)
	}
}

func TestSerialOwnerRejectsCancelledCallerWithoutHoldingAccess(t *testing.T) {
	owner := newSerialOwner(errors.New("closed"))
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := owner.acquire(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller was admitted: %v", err)
	}
	if _, err := owner.acquire(t.Context()); err != nil {
		t.Fatalf("access token leaked after a cancelled caller: %v", err)
	}
	owner.release()
}
