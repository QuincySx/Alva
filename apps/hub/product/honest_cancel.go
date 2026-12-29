package product

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// CancelOutcome honestly distinguishes verified termination from uncertain
// remote/process state or logical abandonment (never faking completion).
type CancelOutcome string

const (
	CancelOutcomeStopped     CancelOutcome = "stopped"
	CancelOutcomeStopUnknown CancelOutcome = "stop_unknown"
	CancelOutcomeAbandoned   CancelOutcome = "abandoned"
)

// MaxConsecutiveStartFailures trips the dispatch circuit breaker after 3 failures.
const MaxConsecutiveStartFailures = 3

// WorkerFenceState tracks physical/logical fencing, failure circuit-breaking,
// and residual resources for one supervised dispatch.
type WorkerFenceState struct {
	DispatchID        string        `json:"dispatchId"`
	Generation        uint64        `json:"generation"`
	FailureCount      int           `json:"failureCount"`
	CircuitBroken     bool          `json:"circuitBroken"`
	Outcome           CancelOutcome `json:"outcome,omitempty"`
	FencedAt          time.Time     `json:"fencedAt,omitempty"`
	ResidualResources []string      `json:"residualResources,omitempty"`
	Warning           string        `json:"warning,omitempty"`
}

// MutationReceipt records idempotent command results keyed by (caller, requestID).
type MutationReceipt struct {
	RequestID string
	Method    string
	AppliedAt time.Time
	Result    any
}

// HonestCancelCoordinator enforces honest stop vs abandon semantics, 3-failure
// circuit breaking, and idempotent mutation receipts.
type HonestCancelCoordinator struct {
	mu       sync.Mutex
	fences   map[string]*WorkerFenceState
	receipts map[string]MutationReceipt
}

func NewHonestCancelCoordinator() *HonestCancelCoordinator {
	return &HonestCancelCoordinator{
		fences:   make(map[string]*WorkerFenceState),
		receipts: make(map[string]MutationReceipt),
	}
}

// RecordStartFailure increments consecutive start failures and trips the circuit
// breaker once MaxConsecutiveStartFailures (3) is reached.
func (c *HonestCancelCoordinator) RecordStartFailure(dispatchID string) WorkerFenceState {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.ensureLocked(dispatchID)
	st.FailureCount++
	if st.FailureCount >= MaxConsecutiveStartFailures {
		st.CircuitBroken = true
	}
	return *st
}

// CanStart reports whether a dispatch is allowed to start (false when circuit-broken or fenced).
func (c *HonestCancelCoordinator) CanStart(dispatchID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.fences[dispatchID]
	if st == nil {
		return nil
	}
	if st.CircuitBroken {
		return fmt.Errorf("dispatch %q is circuit_broken after %d consecutive failures; requires explicit human reset", dispatchID, st.FailureCount)
	}
	if st.Outcome == CancelOutcomeAbandoned {
		return fmt.Errorf("dispatch %q was abandoned and fenced", dispatchID)
	}
	return nil
}

// Stop attempts physical termination via stopFn. If stopFn cannot prove the
// physical process stopped, Stop returns CancelOutcomeStopUnknown (never faking
// Cancelled/Stopped) while still advancing the logical fence generation.
func (c *HonestCancelCoordinator) Stop(dispatchID string, stopFn func() error) (WorkerFenceState, error) {
	c.mu.Lock()
	st := c.ensureLocked(dispatchID)
	if st.Outcome == CancelOutcomeAbandoned {
		snap := *st
		c.mu.Unlock()
		return snap, errors.New("cannot stop an already abandoned dispatch")
	}
	c.mu.Unlock()

	err := stopFn()

	c.mu.Lock()
	defer c.mu.Unlock()
	st = c.ensureLocked(dispatchID)
	st.Generation++
	st.FencedAt = time.Now().UTC()
	if err != nil {
		st.Outcome = CancelOutcomeStopUnknown
		st.Warning = fmt.Sprintf("physical stop unverified: %v", err)
		return *st, err
	}
	st.Outcome = CancelOutcomeStopped
	st.Warning = ""
	return *st, nil
}

// Abandon advances the logical fence immediately (revoking completion/mailbox
// authority) WITHOUT claiming the physical process stopped, and records
// residual resources for manual inspection.
func (c *HonestCancelCoordinator) Abandon(dispatchID string, residuals []string) WorkerFenceState {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.ensureLocked(dispatchID)
	st.Generation++
	st.Outcome = CancelOutcomeAbandoned
	st.FencedAt = time.Now().UTC()
	st.ResidualResources = append([]string(nil), residuals...)
	st.Warning = "logical fence advanced; physical process was not confirmed stopped"
	return *st
}

// ExecuteIdempotent runs fn at most once for (method, requestID) and replays
// the stored MutationReceipt on duplicate calls.
func (c *HonestCancelCoordinator) ExecuteIdempotent(method, requestID string, fn func() (any, error)) (any, bool, error) {
	key := method + "\x00" + requestID
	c.mu.Lock()
	if rec, ok := c.receipts[key]; ok {
		c.mu.Unlock()
		return rec.Result, true, nil
	}
	c.mu.Unlock()

	res, err := fn()
	if err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	c.receipts[key] = MutationReceipt{RequestID: requestID, Method: method, AppliedAt: time.Now().UTC(), Result: res}
	c.mu.Unlock()
	return res, false, nil
}

func (c *HonestCancelCoordinator) ensureLocked(dispatchID string) *WorkerFenceState {
	st := c.fences[dispatchID]
	if st == nil {
		st = &WorkerFenceState{DispatchID: dispatchID}
		c.fences[dispatchID] = st
	}
	return st
}
