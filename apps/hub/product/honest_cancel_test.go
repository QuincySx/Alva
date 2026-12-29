package product

import (
	"errors"
	"testing"
)

func TestHonestCancelCircuitBreakerStopUnknownAbandonAndIdempotency(t *testing.T) {
	coord := NewHonestCancelCoordinator()

	// 3 consecutive start failures trip circuit breaker.
	for i := 0; i < 3; i++ {
		coord.RecordStartFailure("d-1")
	}
	if err := coord.CanStart("d-1"); err == nil {
		t.Fatal("expected circuit breaker to block d-1 after 3 failures")
	}

	// Unverified stop reports stop_unknown (never faking stopped).
	st, err := coord.Stop("d-2", func() error { return errors.New("ssh unreachable") })
	if err == nil || st.Outcome != CancelOutcomeStopUnknown || st.Generation != 1 {
		t.Fatalf("expected stop_unknown with generation=1, got st=%+v err=%v", st, err)
	}

	// Abandon fences logically, keeps residuals, and refuses subsequent Stop.
	ab := coord.Abandon("d-3", []string{"worktree:/tmp/wt-3", "pid:9912"})
	if ab.Outcome != CancelOutcomeAbandoned || len(ab.ResidualResources) != 2 {
		t.Fatalf("unexpected abandon state: %+v", ab)
	}
	if _, err := coord.Stop("d-3", func() error { return nil }); err == nil {
		t.Fatal("expected Stop on abandoned dispatch to fail")
	}

	// Idempotent receipt prevents duplicate side effects.
	calls := 0
	r1, replayed1, err := coord.ExecuteIdempotent("create", "req-1", func() (any, error) {
		calls++
		return "created-id", nil
	})
	if err != nil || replayed1 || r1 != "created-id" {
		t.Fatalf("first call failed: r=%v replayed=%v err=%v", r1, replayed1, err)
	}
	r2, replayed2, err := coord.ExecuteIdempotent("create", "req-1", func() (any, error) {
		calls++
		return "duplicate", nil
	})
	if err != nil || !replayed2 || r2 != "created-id" || calls != 1 {
		t.Fatalf("idempotent replay failed: r=%v replayed=%v calls=%d err=%v", r2, replayed2, calls, err)
	}
}
