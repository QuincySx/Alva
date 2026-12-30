package product

import (
	"context"
	"time"

	"github.com/QuincySx/Alva/platform/storage"
)

// An active lead can request a checkpoint at the worker's next model
// boundary. No user message, mailbox entry or replacement task is created.
// A worker which finishes before that boundary returns no evidence.
type reviewRequest struct {
	owner    reviewOwner
	focus    string
	ctx      context.Context
	deadline time.Time
	done     chan struct{}
	result   reviewPage
}

func (h *botSplitChat) request(ctx context.Context, owner reviewOwner, focus string, wait time.Duration, active func() bool) (reviewPage, error) {
	if err := ctx.Err(); err != nil {
		return reviewPage{}, err
	}
	if owner.execution == "" || !validBrief(focus) || wait <= 0 {
		return reviewPage{}, reviewProblem("request_check needs a running task, a short focus and positive timeout")
	}
	q := &reviewRequest{owner: owner, focus: focus, ctx: ctx, deadline: time.Now().Add(wait), done: make(chan struct{})}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return reviewPage{}, storage.ErrClosed
	}
	if r := h.rooms[owner.reviewTeam]; r != nil {
		for _, p := range r.pending {
			if p.owner == owner && p.visible() {
				h.mu.Unlock()
				return reviewPage{Status: "pending", Checks: []workerBrief{p.brief}}, nil
			}
		}
	}
	if h.queries == nil {
		h.queries = make(map[string]*reviewRequest)
	}
	if h.queries[owner.execution] != nil {
		h.mu.Unlock()
		return reviewPage{}, reviewProblem("this execution already has a pending request_check")
	}
	h.queries[owner.execution] = q
	h.mu.Unlock()

	// Exit can win the race between the post-approval check and registration.
	if !active() {
		h.workerExited(owner.execution)
	}
	timer := time.NewTimer(time.Until(q.deadline))
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	case <-q.done:
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.queries[owner.execution] == q {
		delete(h.queries, owner.execution)
	}
	if err := ctx.Err(); err != nil {
		return reviewPage{}, err
	}
	if h.closed {
		return reviewPage{}, storage.ErrClosed
	}
	if q.result.Status == "" {
		return reviewPage{Status: "timeout"}, nil
	}
	return q.result, nil
}

func (h *botSplitChat) nextQuestion(team, session, execution string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	q := h.queries[execution]
	if q == nil || q.owner.team != team || q.owner.session != session || q.ctx.Err() != nil || !time.Now().Before(q.deadline) {
		return ""
	}
	return q.focus
}

func (h *botSplitChat) workerExited(execution string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closeReportsLocked(execution)
	if q := h.queries[execution]; q != nil {
		q.result = reviewPage{Status: "ended"}
		delete(h.queries, execution)
		close(q.done)
	}
}

// Called under the split-chat lock at the same instant the worker starts
// waiting. The lead receives the matching brief directly in request_check.
func (h *botSplitChat) publishAnswer(check *liveReview) {
	q := h.queries[check.owner.execution]
	if q == nil || q.owner != check.owner || q.ctx.Err() != nil || !time.Now().Before(q.deadline) {
		return
	}
	q.result = reviewPage{Status: "pending", Checks: []workerBrief{check.brief}}
	delete(h.queries, check.owner.execution)
	close(q.done)
}
