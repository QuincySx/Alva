package product

import (
	"context"
	"errors"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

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
		return w.split.review(ctx, room, 20*time.Second)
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
