package product

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// SubagentState is one panel row's state.
type SubagentState string

const (
	SubagentRunning   SubagentState = "running"
	SubagentWaiting   SubagentState = "waiting" // running, with a request waiting for the user
	SubagentCompleted SubagentState = "completed"
	SubagentFailed    SubagentState = "failed"
	SubagentStopped   SubagentState = "stopped" // cancelled, timed out or stopped
)

// maxSubagentPending bounds the waiting requests one row carries.
const maxSubagentPending = 4

// ErrSubagentNotRunning reports a stop for a sub-agent, or an execution,
// that is no longer running. Nothing was stopped; the caller refreshes.
var ErrSubagentNotRunning = errors.New("sub-agent is not running")

// LiveSubagents is one observation of the running execution's sub-agents,
// read from the execution owner's memory (Subagents). ExecutionID is empty
// when nothing runs; Controllable reports that the engine declared a
// per-child stop. Retained marks an earlier observation kept while its
// engine settles or after exit (Next). It carries display facts without control.
type LiveSubagents struct {
	SessionID, ExecutionID, NativeSessionID string
	Controllable, Retained                  bool
	Runs                                    []engine.ChildRun
	ObservedAt                              time.Time
}

// Next is the observation to keep after observed was read. An engine can
// release its child view before Hub releases the execution identity. Keep the
// last measured values through that empty read and after exit, as display
// facts without live previews or control.
func (l LiveSubagents) Next(observed LiveSubagents) LiveSubagents {
	sameOwner := observed.ExecutionID == l.ExecutionID && observed.NativeSessionID == l.NativeSessionID
	ownerSettling := sameOwner && len(observed.Runs) == 0
	ownerExited := observed.ExecutionID == ""
	if observed.SessionID != l.SessionID || len(l.Runs) == 0 || (!ownerExited && !ownerSettling) {
		return observed
	}
	l.Retained, l.Controllable = true, false
	return l
}

// Subagents observes the session's running execution's sub-agents. It reads
// no history or native records and is cheap enough for the existing
// observation cadence; a session that is not running returns an empty view.
func (t *TurnService) Subagents(ctx context.Context, id string) (LiveSubagents, error) {
	result := LiveSubagents{SessionID: id, ObservedAt: time.Now()}
	view, err := t.service.Runtime.ChildRuns(ctx, id)
	if errors.Is(err, hub.ErrSessionNotRunning) {
		return result, nil
	}
	if err != nil {
		return LiveSubagents{}, err
	}
	result.ExecutionID, result.NativeSessionID, result.Controllable, result.Runs = view.ExecutionID, view.NativeSessionID, view.Controllable, view.Runs
	return result, nil
}

// StopSubagent stops one sub-agent of the execution the caller observed and
// returns after the child ended and was cleaned up. The parent Turn keeps
// running and gets the child's cancelled result like any tool result;
// leaving or switching views never calls this.
func (t *TurnService) StopSubagent(ctx context.Context, id, executionID, childSessionID string) error {
	err := t.service.Runtime.StopChild(ctx, id, executionID, childSessionID)
	if errors.Is(err, hub.ErrSessionNotRunning) || errors.Is(err, engine.ErrSessionNotFound) {
		return errors.Join(ErrSubagentNotRunning, err)
	}
	return err
}

// Subagent is one row of the current Turn's sub-agent panel.
type Subagent struct {
	// Key names the agent call (parent native session + call ID) and stays
	// the same across observations; BlockID is its Message Stream block, ""
	// when the window does not hold it yet.
	Key, BlockID, CallID, ParentNativeID  string
	EngineID, BranchID, TurnID, AttemptID string
	TurnSequence                          uint64
	// ChildSessionID is the child's native session, "" until known.
	ChildSessionID string
	Task           string
	State          SubagentState
	// Activity is the tool the child runs now ("" while it thinks).
	Activity string
	// Usage reports that the token counts were observed.
	Usage                     bool
	InputTokens, OutputTokens uint64
	// StartedAt/EndedAt are zero when unknown; ObservedAt is when the live
	// numbers were read.
	StartedAt, EndedAt, ObservedAt time.Time
	// Live says a running owner reports the child now; CanStop that the
	// engine can stop exactly this child.
	Live, CanStop bool
	// ChildLink is the parent record linking the child, the Inspector hop
	// that opens its trace; 0 when unknown.
	ChildLink uint64
	// Pending are requests the child is waiting on, at most four.
	Pending []Interaction
	// Reply is the reply a live child streams and has not committed yet;
	// ReplyAfter the record sequence of its last committed message before it
	// (see ProjectSubagentConversation). Empty unless Live.
	Reply      string
	ReplyAfter uint64
	// Only a session activity observation with a complete, verified chain
	// from a known branch can offer a jump across turns or versions.
	activityTarget TraceTarget
}

// ActivityTarget returns a detached location. The inspector verifies each
// parent and child again before reading a page.
func (s Subagent) ActivityTarget() (TraceTarget, bool) {
	t := s.activityTarget
	if t.SessionID == "" || t.BranchID == "" || t.BranchID != s.BranchID || len(t.Path) == 0 || t.Path[len(t.Path)-1].LinkSequence != s.ChildLink {
		return TraceTarget{}, false
	}
	t.Path = append([]ChildHop(nil), t.Path...)
	return t, true
}

// Tokens is the observed total of input and output tokens.
func (s Subagent) Tokens() uint64 { return s.InputTokens + s.OutputTokens }

// Elapsed is how long the child has run (until now while live, until its
// end or last observation otherwise); false when its start is unknown.
func (s Subagent) Elapsed(now time.Time) (time.Duration, bool) {
	if s.StartedAt.IsZero() {
		return 0, false
	}
	end := s.EndedAt
	if end.IsZero() {
		end = s.ObservedAt
		if s.Live {
			end = now
		}
	}
	if end.Before(s.StartedAt) {
		return 0, true
	}
	return end.Sub(s.StartedAt), true
}

// SubagentPanel is the current Turn's sub-agents in call order.
type SubagentPanel struct {
	SessionID, TurnID, ExecutionID string
	Runs                           []Subagent
}

// Summary is running while any row runs or waits, else failed when any row
// failed, else completed. An empty panel reports "".
func (p SubagentPanel) Summary() SubagentState {
	if len(p.Runs) == 0 {
		return ""
	}
	failed := false
	for _, run := range p.Runs {
		switch run.State {
		case SubagentRunning, SubagentWaiting:
			return SubagentRunning
		case SubagentFailed:
			failed = true
		}
	}
	if failed {
		return SubagentFailed
	}
	return SubagentCompleted
}

// Find returns the row with key.
func (p SubagentPanel) Find(key string) (Subagent, bool) {
	for _, run := range p.Runs {
		if run.Key == key {
			return run, true
		}
	}
	return Subagent{}, false
}

func subagentKey(native, call string) string { return native + "\x00" + call }

// blockSubagentState reads a committed agent call's state: the engine's
// outcome word when it gave one, else the block status.
func blockSubagentState(b Block) SubagentState {
	switch b.Tool.Status {
	case "completed":
		return SubagentCompleted
	case "cancelled", "timed_out":
		return SubagentStopped
	case "failed", "refused":
		return SubagentFailed
	}
	switch b.Status {
	case BlockStatusWaiting:
		return SubagentWaiting
	case BlockStatusCompleted:
		return SubagentCompleted
	case BlockStatusCancelled, BlockStatusInterrupted:
		return SubagentStopped
	case BlockStatusFailed:
		return SubagentFailed
	}
	return SubagentRunning
}

func liveSubagentState(state engine.ChildState) SubagentState {
	switch state {
	case engine.ChildCompleted:
		return SubagentCompleted
	case engine.ChildFailed:
		return SubagentFailed
	case engine.ChildCancelled:
		return SubagentStopped
	}
	return SubagentRunning
}

func applyLiveSubagent(row *Subagent, run engine.ChildRun, live LiveSubagents) {
	current := live.ExecutionID != "" && !live.Retained
	row.ChildSessionID, row.ChildLink, row.Activity = run.SessionID, run.LinkSequence, run.Activity
	row.Usage, row.InputTokens, row.OutputTokens = true, run.InputTokens, run.OutputTokens
	row.StartedAt, row.EndedAt, row.ObservedAt = run.StartedAt, run.EndedAt, live.ObservedAt
	row.Live = current
	row.CanStop = current && live.Controllable && run.State == engine.ChildRunning
	row.Reply, row.ReplyAfter = "", run.ReplyAfter
	if current {
		row.Reply = run.Reply
	}
	if row.Task == "" {
		row.Task = run.Task
	}
	// A child the owner saw end is exact; a retained "running" snapshot
	// from before the end yields to the block's committed outcome.
	if state := liveSubagentState(run.State); state != SubagentRunning || current || row.State == "" {
		row.State = state
	}
	if !current {
		row.Activity = ""
	}
}

// ProjectSubagents builds the current Turn's panel from the Message Stream
// blocks the caller holds, one live observation and the pending requests it
// already read. While an execution runs, the current Turn is the one its
// blocks belong to (a Turn whose blocks are not in the window yet shows only
// the live rows); otherwise it is the newest Turn in the window. Rows follow
// the agent calls' order, live children without a block yet come last; a
// retained observation only adds numbers to rows that have a block. It
// performs no I/O and compares only display kinds.
func ProjectSubagents(blocks []Block, live LiveSubagents, pending []Interaction) SubagentPanel {
	panel := SubagentPanel{SessionID: live.SessionID}
	current := live.ExecutionID != "" && !live.Retained
	if current {
		panel.ExecutionID = live.ExecutionID
		for _, b := range blocks {
			if b.AttemptID == live.ExecutionID && b.TurnID != "" {
				panel.TurnID = b.TurnID
				break
			}
		}
	} else {
		for i := len(blocks) - 1; i >= 0; i-- {
			if blocks[i].TurnID != "" {
				panel.TurnID = blocks[i].TurnID
				break
			}
		}
	}
	runs := make(map[string]engine.ChildRun, len(live.Runs))
	for _, run := range live.Runs {
		runs[subagentKey(live.NativeSessionID, run.CallID)] = run
	}
	seen := map[string]bool{}
	if panel.TurnID != "" {
		for _, b := range blocks {
			if b.Kind != BlockKindTool || b.Tool == nil || b.Tool.Kind != engine.ToolSubagent || b.TurnID != panel.TurnID {
				continue
			}
			if panel.SessionID == "" {
				panel.SessionID = b.SessionID
			}
			call := strings.TrimPrefix(b.ID, b.AttemptID+"/")
			row := Subagent{Key: subagentKey(b.NativeSessionID, call), BlockID: b.ID, CallID: call, ParentNativeID: b.NativeSessionID,
				ChildSessionID: b.Tool.ChildSessionID, Task: firstSubagentLine(b.Tool.Task), State: blockSubagentState(b)}
			if run, ok := runs[row.Key]; ok && !seen[row.Key] {
				applyLiveSubagent(&row, run, live)
				seen[row.Key] = true
			}
			panel.Runs = append(panel.Runs, row)
		}
	}
	if current {
		for _, run := range live.Runs {
			key := subagentKey(live.NativeSessionID, run.CallID)
			if seen[key] {
				continue
			}
			row := Subagent{Key: key, CallID: run.CallID, ParentNativeID: live.NativeSessionID, Task: firstSubagentLine(run.Task)}
			applyLiveSubagent(&row, run, live)
			panel.Runs = append(panel.Runs, row)
		}
	}
	if len(panel.Runs) > engine.MaxChildRuns {
		panel.Runs = panel.Runs[len(panel.Runs)-engine.MaxChildRuns:]
	}
	for i := range panel.Runs {
		row := &panel.Runs[i]
		if row.ChildSessionID == "" {
			continue
		}
		for _, item := range pending {
			if item.NativeSessionID == row.ChildSessionID && len(row.Pending) < maxSubagentPending {
				row.Pending = append(row.Pending, item)
			}
		}
		if len(row.Pending) > 0 && row.State == SubagentRunning {
			row.State = SubagentWaiting
		}
	}
	return panel
}

func firstSubagentLine(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = strings.TrimSpace(text[:i])
	}
	return text
}
