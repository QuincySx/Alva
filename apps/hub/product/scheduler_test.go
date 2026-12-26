package product

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestCooldownTrackerRecordPickAndParseRetryAfter(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	now := base
	var clockMu sync.Mutex
	tracker := NewCooldownTrackerWithClock(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	})
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	// ParseRetryAfter clamps delta-seconds and HTTP-date headers to [1s, 120s].
	cases := []struct {
		header string
		want   time.Duration
	}{
		{"", 0},
		{"not-a-header", 0},
		{"0", MinCooldown},
		{"-10", MinCooldown},
		{"7", 7 * time.Second},
		{"999", MaxCooldown},
		{base.Add(-5 * time.Second).Format(http.TimeFormat), MinCooldown},
		{base.Add(15 * time.Second).Format(http.TimeFormat), 15 * time.Second},
		{base.Add(10 * time.Minute).Format(http.TimeFormat), MaxCooldown},
	}
	for _, tc := range cases {
		if got := tracker.ParseRetryAfter(tc.header); got != tc.want {
			t.Errorf("ParseRetryAfter(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}

	// RecordRateLimit clamps <=0 to DefaultCooldown, <1s to 1s, >120s to 120s.
	tracker.RecordRateLimit("conn-a", 0, 0)
	if got := tracker.CooldownRemaining("conn-a", 0); got != DefaultCooldown {
		t.Fatalf("zero retryAfter remaining = %v, want %v", got, DefaultCooldown)
	}
	tracker.RecordRateLimit("conn-a", 1, 200*time.Millisecond)
	if got := tracker.CooldownRemaining("conn-a", 1); got != MinCooldown {
		t.Fatalf("sub-second retryAfter remaining = %v, want %v", got, MinCooldown)
	}
	tracker.RecordRateLimit("conn-a", 2, 10*time.Minute)
	if got := tracker.CooldownRemaining("conn-a", 2); got != MaxCooldown {
		t.Fatalf("excessive retryAfter remaining = %v, want %v", got, MaxCooldown)
	}

	// PickKey picks first non-cooling key; when all are cooling, picks soonest-expiring.
	if got := tracker.PickKey("conn-a", 4, 0); got != 3 {
		t.Fatalf("PickKey with keys 0,1,2 cooling = %d, want 3", got)
	}
	if got := tracker.PickKey("conn-a", 3, 0); got != 1 {
		t.Fatalf("PickKey when all 3 keys cooling = %d, want soonest-expiring key 1", got)
	}
	if got := tracker.PickKey("conn-a", 0, 0); got != -1 {
		t.Fatalf("PickKey(count=0) = %d, want -1", got)
	}

	// Advancing past key 1's 1s cooldown restores key 1 while keys 0 and 2 remain cooling.
	advance(2 * time.Second)
	if tracker.IsCoolingDown("conn-a", 1) {
		t.Fatal("key 1 still cooling after expiry")
	}
	if !tracker.IsCoolingDown("conn-a", 0) || !tracker.IsCoolingDown("conn-a", 2) {
		t.Fatal("keys 0 and 2 expired early")
	}
	if got := tracker.PickKey("conn-a", 3, 0); got != 1 {
		t.Fatalf("PickKey after key 1 expired = %d, want 1", got)
	}

	cooling := tracker.CoolingKeys()
	if len(cooling) != 2 || cooling[0].KeyIndex != 0 || cooling[1].KeyIndex != 2 {
		t.Fatalf("CoolingKeys = %+v, want keys 0 and 2", cooling)
	}
}

func TestAdmissionSchedulerCapsFIFOInteractiveReserveAndCancel(t *testing.T) {
	t.Parallel()
	s := NewAdmissionScheduler(SchedulerConfig{
		MaxGlobal:          4,
		InteractiveReserve: 2,
		PerConnectionLimit: 2,
		PerEngineLimit:     2,
	})

	// Interactive reserve: background jobs can only take MaxGlobal-InteractiveReserve = 2 slots.
	bg1, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c1", EngineID: "alva", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	bg2, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c2", EngineID: "alva", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c3", EngineID: "alva", Background: true, NonBlocking: true}); !errors.Is(err, hub.ErrRuntimeCapacity) {
		t.Fatalf("3rd background job bypassed interactive reserve: %v", err)
	}

	// Interactive turns can still claim the 2 reserved global slots immediately.
	fg1, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c3", EngineID: "codex"})
	if err != nil {
		t.Fatalf("interactive turn blocked by background reserve: %v", err)
	}
	fg2, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c4", EngineID: "codex"})
	if err != nil {
		t.Fatalf("2nd interactive turn blocked by background reserve: %v", err)
	}

	// Now all 4 global slots are active and codex engine cap (2) is full.
	snap := s.Snapshot()
	if snap.ActiveGlobal != 4 || snap.ActiveBackground != 2 || snap.ActiveByEngine["codex"] != 2 || snap.Caps.InteractiveReserve != 2 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// Release is idempotent.
	bg1.Release()
	bg1.Release()
	bg2.Release()
	fg1.Release()
	fg2.Release()
	if after := s.Snapshot(); after.ActiveGlobal != 0 || after.ActiveBackground != 0 || len(after.ActiveByConnection) != 0 || len(after.ActiveByEngine) != 0 {
		t.Fatalf("idempotent release left corrupted counts: %+v", after)
	}

	// Per-connection cap + strict FIFO ordering + no head-of-line blocking for other connections.
	p1, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c1", EngineID: "alva"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c1", EngineID: "alva"})
	if err != nil {
		t.Fatal(err)
	}

	var orderMu sync.Mutex
	var acquiredOrder []int
	w1Done := make(chan *AdmissionPermit, 1)
	w2Done := make(chan *AdmissionPermit, 1)
	go func() {
		p, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c1", EngineID: "alva"})
		if err != nil {
			return
		}
		orderMu.Lock()
		acquiredOrder = append(acquiredOrder, 1)
		orderMu.Unlock()
		w1Done <- p
	}()
	// Wait until waiter 1 is queued so FIFO order is deterministic.
	deadline := time.Now().Add(2 * time.Second)
	for s.Snapshot().Queued < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	go func() {
		p, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c1", EngineID: "alva"})
		if err != nil {
			return
		}
		orderMu.Lock()
		acquiredOrder = append(acquiredOrder, 2)
		orderMu.Unlock()
		w2Done <- p
	}()
	for s.Snapshot().Queued < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	// Independent connection c2 must NOT be head-of-line blocked by c1 waiters.
	other, err := s.Acquire(t.Context(), AdmissionRequest{ConnectionID: "c2", EngineID: "alva", NonBlocking: true})
	if err != nil {
		t.Fatalf("independent connection c2 was head-of-line blocked by c1 waiters: %v", err)
	}
	other.Release()

	// Cancel a 3rd queued waiter and verify zero leaked slots.
	cancelCtx, cancel := context.WithCancel(t.Context())
	w3Err := make(chan error, 1)
	go func() {
		_, err := s.Acquire(cancelCtx, AdmissionRequest{ConnectionID: "c1", EngineID: "alva"})
		w3Err <- err
	}()
	for s.Snapshot().Queued < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-w3Err; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter returned %v, want context.Canceled", err)
	}

	// Release p1 -> waiter 1 must acquire first; release p2 -> waiter 2 acquires next.
	p1.Release()
	wp1 := <-w1Done
	p2.Release()
	wp2 := <-w2Done
	wp1.Release()
	wp2.Release()

	orderMu.Lock()
	if len(acquiredOrder) != 2 || acquiredOrder[0] != 1 || acquiredOrder[1] != 2 {
		t.Fatalf("FIFO waiter order violated: %v", acquiredOrder)
	}
	orderMu.Unlock()

	if final := s.Snapshot(); final.ActiveGlobal != 0 || final.Queued != 0 {
		t.Fatalf("scheduler leaked slots or waiters: %+v", final)
	}
}

func TestAdmissionSchedulerConcurrentStressRaceSafe(t *testing.T) {
	t.Parallel()
	s := NewAdmissionScheduler(SchedulerConfig{
		MaxGlobal:          6,
		InteractiveReserve: 2,
		PerConnectionLimit: 3,
		PerEngineLimit:     3,
	})
	var maxConn atomic.Int32
	var curConn atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if id%6 == 5 {
				// Short timeout to exercise ctx.Done() race with Release.
				ctx, cancel = context.WithTimeout(t.Context(), 2*time.Millisecond)
				defer cancel()
			}
			conn := "conn-shared"
			if id%4 == 0 {
				conn = "conn-other"
			}
			engineID := "alva"
			if id%3 == 0 {
				engineID = "codex"
			}
			permit, err := s.Acquire(ctx, AdmissionRequest{
				ConnectionID: conn,
				EngineID:     engineID,
				Background:   id%2 == 0,
			})
			if err != nil {
				return
			}
			if conn == "conn-shared" {
				n := curConn.Add(1)
				for {
					prev := maxConn.Load()
					if n <= prev || maxConn.CompareAndSwap(prev, n) {
						break
					}
				}
				time.Sleep(2 * time.Millisecond)
				curConn.Add(-1)
			} else {
				time.Sleep(2 * time.Millisecond)
			}
			permit.Release()
		}(i)
	}
	wg.Wait()
	if got := maxConn.Load(); got > 3 {
		t.Fatalf("per-connection concurrency limit exceeded: max=%d want <=3", got)
	}
	if snap := s.Snapshot(); snap.ActiveGlobal != 0 || snap.Queued != 0 || len(snap.ActiveByConnection) != 0 || len(snap.ActiveByEngine) != 0 {
		t.Fatalf("post-stress scheduler state not drained: %+v", snap)
	}
}
