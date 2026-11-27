// INPUT: context, errors, time, unicode/utf8
// OUTPUT: ChildRun/ChildState live sub-agent snapshot (with the uncommitted reply draft), BoundChildRuns, optional ChildController and its bounds
// POS: [L4.5 engine contract] Optional live view and per-child stop of a running execution's native sub-agents; observation grants nothing
package engine

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"
)

// ChildState is a live sub-agent's lifecycle.
type ChildState string

const (
	ChildRunning   ChildState = "running"
	ChildCompleted ChildState = "completed"
	ChildFailed    ChildState = "failed"
	ChildCancelled ChildState = "cancelled"
)

// Live sub-agent bounds: at most MaxChildRuns per snapshot, task and
// activity text clipped UTF-8 safely.
const (
	MaxChildRuns      = 32
	childTaskBytes    = 512
	childActivityByte = 128
	// MaxChildReplyBytes bounds a child's uncommitted reply draft.
	MaxChildReplyBytes = 16 << 10
)

// ChildRun is one observation of a native sub-agent a running execution
// started. It is presentation and routing evidence only: it grants no access
// to the child's records (the Inspector's typed child path does that) and
// does not outlive the execution.
type ChildRun struct {
	// SessionID is the child's native session; CallID the parent tool call
	// that started it; LinkSequence the parent's native record that links
	// the child (an Inspector Child hop), 0 when not yet committed.
	SessionID    string     `json:"session_id"`
	CallID       string     `json:"call_id"`
	LinkSequence uint64     `json:"link_sequence,omitempty"`
	Task         string     `json:"task,omitempty"`
	State        ChildState `json:"state"`
	// Activity is the tool the child runs right now; empty while it thinks.
	Activity     string    `json:"activity,omitempty"`
	InputTokens  uint64    `json:"input_tokens"`
	OutputTokens uint64    `json:"output_tokens"`
	StartedAt    time.Time `json:"started_at"`
	EndedAt      time.Time `json:"ended_at,omitzero"`
	// Stopped is set when StopChild ended the child.
	Stopped bool `json:"stopped,omitempty"`
	// Reply is the reply the child is streaming and has not committed yet (a
	// bounded prefix, empty between replies). ReplyAfter is the native record
	// sequence of the child's last committed assistant message before it, 0
	// when none: a committed reply with a later sequence supersedes Reply.
	Reply      string `json:"reply,omitempty"`
	ReplyAfter uint64 `json:"reply_after,omitempty"`
}

// Validate rejects a run without identities or with an unknown state.
func (r ChildRun) Validate() error {
	switch r.State {
	case ChildRunning, ChildCompleted, ChildFailed, ChildCancelled:
	default:
		return errors.New("unknown child run state")
	}
	if !nativeID(r.SessionID) || r.CallID == "" || len(r.CallID) > 256 || !utf8.ValidString(r.CallID) || r.StartedAt.IsZero() {
		return errors.New("child run requires native session, call and start identities")
	}
	if len(r.Task) > childTaskBytes || len(r.Activity) > childActivityByte || len(r.Reply) > MaxChildReplyBytes || !utf8.ValidString(r.Task) || !utf8.ValidString(r.Activity) || !utf8.ValidString(r.Reply) {
		return errors.New("child run text exceeds its bounds")
	}
	if (r.State == ChildRunning) != r.EndedAt.IsZero() || r.Stopped && r.State != ChildCancelled {
		return errors.New("child run end does not match its state")
	}
	return nil
}

// BoundChildRuns clips text fields, keeps the newest MaxChildRuns valid runs
// and drops the rest; it never invents a run.
func BoundChildRuns(runs []ChildRun) []ChildRun {
	result := make([]ChildRun, 0, min(len(runs), MaxChildRuns))
	for _, run := range runs {
		run.Task, run.Activity, run.Reply = clip(run.Task, childTaskBytes), clip(run.Activity, childActivityByte), clip(run.Reply, MaxChildReplyBytes)
		if run.Validate() == nil {
			result = append(result, run)
		}
	}
	if len(result) > MaxChildRuns {
		result = result[len(result)-MaxChildRuns:]
	}
	return result
}

// ChildController is implemented by a Runtime whose Capabilities report
// ChildControl. Children snapshots the sub-agents of the running execution of
// a native session from the owner's memory, without reading records.
// StopChild cancels one running child and returns only after the child's run
// and cleanup ended and the parent received its cancelled tool result; the
// parent execution keeps running. ErrSessionNotFound reports no running
// execution or no running child with that identity; a ctx that ends first
// returns its error while the child still ends.
type ChildController interface {
	Children(ctx context.Context, nativeSessionID string) ([]ChildRun, error)
	StopChild(ctx context.Context, nativeSessionID, childSessionID string) error
}
