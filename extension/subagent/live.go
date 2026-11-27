// INPUT: context, errors, time, unicode/utf8 and kernel/abi child events.
// OUTPUT: ChildStatus/ChildState live snapshots (with the bounded uncommitted reply draft), Plugin.Children, Plugin.StopChild, ErrChildNotRunning and ErrChildStopped.
// POS: [L4 extension] In-memory live view of this plugin's direct children and a per-child stop that cancels and joins only that child.
package subagent

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// ChildState is a live child's lifecycle as its inline delegation sees it.
type ChildState string

const (
	ChildRunning   ChildState = "running"
	ChildCompleted ChildState = "completed"
	ChildFailed    ChildState = "failed"
	ChildCancelled ChildState = "cancelled"
)

// ChildStatus is one observation of a direct child of the bound run. It is
// in-memory evidence only: it grants nothing and is gone with the plugin.
type ChildStatus struct {
	// SessionID is the child's native session; CallID the parent tool call
	// that started it; LinkSequence the parent record that links the child.
	SessionID, CallID string
	LinkSequence      uint64
	Task              string
	State             ChildState
	// Tool is the tool the child runs right now; empty between tools.
	Tool                      string
	InputTokens, OutputTokens uint64
	StartedAt, EndedAt        time.Time
	// Stopped is set when StopChild ended the child.
	Stopped bool
	// Reply is the reply text the child streams and has not committed yet,
	// a prefix of at most 16 KiB; ReplyAfter is the record sequence of its
	// last committed assistant message (0 when none), which a committed
	// reply with a later sequence supersedes.
	Reply      string
	ReplyAfter uint64
}

// ErrChildNotRunning reports a StopChild for a child this plugin is not
// running (unknown, or already ended).
var ErrChildNotRunning = errors.New("no running child agent with this session")

// ErrChildStopped is the cancellation cause of a child ended by StopChild.
// It unwraps to context.Canceled: the kernel may report the cause in the
// child's error, and a stop is still a pure cancellation of that child.
var ErrChildStopped error = childStopped{}

type childStopped struct{}

func (childStopped) Error() string { return "child agent stopped" }
func (childStopped) Unwrap() error { return context.Canceled }

const (
	maxLiveChildren = 32
	liveTaskBytes   = 512
	liveToolBytes   = 128
	liveReplyBytes  = 16 << 10
)

type liveChild struct {
	status ChildStatus
	stop   context.CancelCauseFunc
	done   chan struct{}
}

func clipLive(text string, limit int) string {
	if len(text) <= limit && utf8.ValidString(text) {
		return text
	}
	text = string([]rune(text)) // replaces invalid bytes
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// trackChild registers a child that is about to run. Only the newest
// maxLiveChildren entries are kept; a running child is never dropped.
func (p *Plugin) trackChild(sessionID, callID, task string, link uint64, stop context.CancelCauseFunc) *liveChild {
	child := &liveChild{status: ChildStatus{SessionID: sessionID, CallID: callID, LinkSequence: link, Task: clipLive(task, liveTaskBytes), State: ChildRunning, StartedAt: time.Now()}, stop: stop, done: make(chan struct{})}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.live = append(p.live, child)
	for len(p.live) > maxLiveChildren {
		dropped := false
		for i, old := range p.live {
			if old.status.State != ChildRunning {
				p.live = append(p.live[:i], p.live[i+1:]...)
				dropped = true
				break
			}
		}
		if !dropped {
			break
		}
	}
	return child
}

// observeChild folds one child event into its live status.
func (p *Plugin) observeChild(child *liveChild, event abi.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch event.Kind {
	case abi.EventToolStarted:
		if event.ToolCall != nil {
			child.status.Tool = clipLive(event.ToolCall.Name, liveToolBytes)
		}
	case abi.EventToolCompleted:
		child.status.Tool = ""
	case abi.EventTextDelta:
		if room := liveReplyBytes - len(child.status.Reply); room > 0 {
			child.status.Reply += clipLive(event.Text, room)
		}
	case abi.EventMessageCommitted:
		// The committed record now holds the reply; the draft starts over.
		child.status.Reply = ""
		if event.Record != nil {
			child.status.ReplyAfter = event.Record.Sequence
		}
	case abi.EventUsage:
		if event.Usage != nil {
			child.status.InputTokens += event.Usage.InputTokens
			child.status.OutputTokens += event.Usage.OutputTokens
		}
	}
}

// endChild records the outcome after the child's run and cleanup and
// releases every StopChild waiting for it.
func (p *Plugin) endChild(child *liveChild, outcome string, stopped bool) {
	p.mu.Lock()
	state := ChildFailed
	switch outcome {
	case "completed":
		state = ChildCompleted
	case "cancelled", "timed_out":
		state = ChildCancelled
	}
	child.status.State, child.status.Tool, child.status.EndedAt, child.status.Stopped = state, "", time.Now(), stopped
	child.status.Reply = ""
	p.mu.Unlock()
	close(child.done)
}

// Children snapshots this plugin's direct children of the bound run, oldest
// first: running ones and those that ended during the run.
func (p *Plugin) Children() []ChildStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	result := make([]ChildStatus, 0, len(p.live))
	for _, child := range p.live {
		result = append(result, child.status)
	}
	return result
}

// StopChild cancels one running direct child and waits until its delegation
// ended: the child's run returned, its resources were closed and its result
// was handed to the parent as a cancelled tool result. The parent run keeps
// going. A ctx that ends first returns its error; the child still ends.
func (p *Plugin) StopChild(ctx context.Context, sessionID string) error {
	p.mu.Lock()
	var target *liveChild
	for _, child := range p.live {
		if child.status.SessionID == sessionID && child.status.State == ChildRunning {
			target = child
			break
		}
	}
	p.mu.Unlock()
	if target == nil {
		return ErrChildNotRunning
	}
	target.stop(ErrChildStopped)
	select {
	case <-target.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
