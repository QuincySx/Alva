package product

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

var errMissingReport = errors.New("指定成员在提交简报前已退出，核对未完成")

// While the supervisor is parked, successful reads on the assigned
// checkpoint can extend its idle deadline. No file content, argument,
// path, or additional model request reaches the supervisor.
type reportWindow struct {
	deadline, limit time.Time
	idle            time.Duration
	settled         map[string]bool
}
type evidenceRead struct {
	tool  string
	input [32]byte
}

func (w *workerReview) AfterTool(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall, result *wire.ToolResult) error {
	a := w.assignment
	if a.SupervisorTaskID == "" || a.TaskID == "" || w.split == nil || ctx.Err() != nil || e.SessionID != w.native || e.CallID != call.ID ||
		result == nil || result.CallID != call.ID || result.IsError || len(result.Content) == 0 ||
		call.Name == "hub_team" || e.ActualTool == nil || e.ActualTool.Name() != call.Name || !e.ActualTool.IsReadOnly(call) {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.checkpoint || w.blocked != nil || len(w.reads) >= 16 {
		return nil
	}
	read := evidenceRead{call.Name, sha256.Sum256(call.Arguments)}
	if _, ok := w.reads[read]; ok {
		return nil
	}
	if w.reads == nil {
		w.reads = make(map[evidenceRead]struct{})
	}
	w.reads[read] = struct{}{}
	w.split.reportProgress(w.team, a.SupervisorTaskID, a.TaskID)
	return nil
}

func (h *botSplitChat) reportProgress(team, supervisorTask, task string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	for key, room := range h.rooms {
		window := room.collecting
		if window == nil || key.team != team || room.supervisorTask != supervisorTask || window.settled[task] || room.failedReports[task] || !now.Before(window.deadline) {
			continue
		}
		window.deadline = now.Add(window.idle)
		if window.deadline.After(window.limit) {
			window.deadline = window.limit
		}
	}
}

// Only the first model call of a checkpoint can hold its supervisor
// past an idle timeout. Track actual invocation lifetime, not attempts to
// schedule a model, retries, or time spent waiting for user consent.
func (w *workerReview) WrapModel(ctx context.Context, rt abi.RuntimeContext, req abi.ModelRequest, emit func(wire.StreamChunk) error, next abi.ModelFunc) (err error) {
	w.mu.Lock()
	first := w.startReported && !w.firstRequestSeen && w.checkpoint && w.blocked == nil && rt.InvocationSessionID == w.native && ctx.Err() == nil
	if first {
		w.firstRequestSeen = true
	}
	w.mu.Unlock()
	if first {
		if finish := w.split.beginFirstRequest(w.team, w.assignment.SupervisorTaskID, w.assignment.TaskID); finish != nil {
			defer func() { finish(err == nil && ctx.Err() == nil) }()
		}
	}
	return next(ctx, rt, req, emit)
}

func (h *botSplitChat) beginFirstRequest(team, supervisorTask, task string) func(bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, r := range h.rooms {
		if key.team != team || r.supervisorTask != supervisorTask || r.failedReports[task] || r.firstRequests[task] {
			continue
		}
		if r.collecting != nil && (r.collecting.settled[task] || !time.Now().Before(r.collecting.deadline)) {
			continue
		}
		if r.firstRequests == nil {
			r.firstRequests = make(map[string]bool)
		}
		r.firstRequests[task] = true
		return func(success bool) {
			h.mu.Lock()
			defer h.mu.Unlock()
			delete(r.firstRequests, task)
			if h.closed || h.rooms[key] != r || r.supervisorTask != supervisorTask {
				return
			}
			if window := r.collecting; success && window != nil && !r.failedReports[task] && !window.settled[task] {
				window.deadline = time.Now().Add(window.idle)
				if window.deadline.After(window.limit) {
					window.deadline = window.limit
				}
			}
			close(r.changed)
			r.changed = make(chan struct{})
		}
	}
	return nil
}

// Retain only task IDs while a fixed batch is live. The manager may be
// guiding a sibling when a worker ends, so a pulse alone is insufficient.
func (h *botSplitChat) watchReports(key reviewTeam, task string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed && key.execution != "" && task != "" {
		h.room(key).supervisorTask = task
	}
}

func (h *botSplitChat) reportFailed(team, supervisorTask, task string) {
	if supervisorTask == "" || task == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, r := range h.rooms {
		if key.team != team || r.supervisorTask != supervisorTask || r.failedReports[task] {
			continue
		}
		if r.failedReports == nil {
			r.failedReports = make(map[string]bool)
		}
		r.failedReports[task] = true
		close(r.changed)
		r.changed = make(chan struct{})
	}
}

// A delivery failure after a valid decision does not consume a second
// slot. Keep serving other workers until every expected task is accounted for.
func (r *reviewRoom) reportsExhausted(expected int, settled map[string]bool) bool {
	if expected <= len(settled) || len(r.failedReports) == 0 {
		return false
	}
	missing := expected - len(settled)
	for id := range r.failedReports {
		if !settled[id] {
			missing--
		}
	}
	return missing <= 0
}

// A fixed number of assigned tasks lets a supervisor wait before inference
// and finish on a recorded decision. Open-ended coordination keeps the
// ordinary model loop: no implicit end on an intermediate guide.
type supervisorBatch struct {
	room    reviewTeam
	reply   *reviewReply
	settled map[string]bool
	open    map[string]bool
}

func (w *workerReview) awaitingReports() bool {
	return w.batch != nil && len(w.batch.settled) < w.assignment.ReviewCount
}

func (w *workerReview) reportExpired() bool {
	if w.batch != nil {
		for id := range w.batch.open {
			if _, live := w.split.owner(w.batch.room, id); !live {
				return true
			}
		}
	}
	return false
}

// Called on the next worker model boundary, before taking an inference
// step. The page is transient, like request_check, and preserves the
// existing system prompt and tool prefix.
func (w *workerReview) includeReports(ctx context.Context, req *abi.ModelRequest) error {
	if w.reportExpired() {
		return errStaleReview
	}
	room := w.batch.room
	page, err := hub.AwaitTeam(ctx, w.session, func() (reviewPage, error) {
		return w.split.awaitReview(ctx, room, 20*time.Second, w.assignment.ReviewCount, w.batch.settled)
	})
	if err != nil {
		return err
	}
	if len(page.Checks) == 0 {
		return errors.New("未在期限内收到指定成员的简报，核对未完成")
	}
	if w.batch.open == nil {
		w.batch.open = make(map[string]bool)
	}
	for _, q := range page.Checks {
		w.batch.open[q.CheckID] = true
	}
	prompt, err := reviewWakePrompt(page)
	if err != nil {
		return err
	}
	req.Messages = append(req.Messages, wire.TextMessage(wire.RoleSystem, prompt))
	return nil
}

func (w *workerReview) reported(owner reviewOwner, e abi.ToolExecutionContext, a teamArgs, name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.batch == nil || w.batch.room != owner.reviewTeam {
		return
	}
	delete(w.batch.open, a.CheckID)
	switch a.Decision {
	case "proceed", "revise", "escalate":
		w.batch.settled[owner.task] = true
		w.batch.reply.accepted(owner.reviewTeam, e, a, name)
	}
}
