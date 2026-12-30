package product

import (
	"context"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func (t *TeamTool) closedReview() error {
	// A dedicated wake cannot retarget a late approval to a different
	// worker or turn. A general lead can still inspect its other work.
	if t.reply != nil {
		return errStaleReview
	}
	return reviewProblem(errStaleReview.Error())
}

// No caller-supplied task or recipient may redirect guidance. Resolve both
// sides again after an approval, which can outlast the Worker or its task.
func (t *TeamTool) reviewTarget(ctx context.Context, a teamArgs) (reviewOwner, string, error) {
	s := t.Service
	var zero reviewOwner
	ch, err := t.channelDigest(ctx, s.Teams.Store)
	if err != nil {
		return zero, "", err
	}
	key := reviewTeam{ch.Team.LeadSessionID, ch.Team.ID}
	if key.lead == "" || key.team == "" || ch.Team.Status != "active" || (a.TeamID != "" && a.TeamID != key.team) {
		return zero, "", reviewProblem("this split chat requires the current active team")
	}
	if a.FromWorkerID != "" || a.ToWorkerID != "" || a.Action != "request_check" && (a.WorkerID != "" || a.TaskID != "") {
		return zero, "", reviewProblem("omit recipient, sender and task IDs for a split chat")
	}
	var worker string
	var expected reviewOwner
	if a.Action == "check_in" {
		if ch.Self == hub.TeamLead || ch.Self == "" || !validBrief(a.Body) || a.CheckID != "" || a.Decision != "" || a.TimeoutMS != nil && *a.TimeoutMS <= 0 {
			return zero, "", reviewProblem("only a running worker may check_in with a 1..512 byte brief and positive timeout")
		}
		if t.step != nil && !t.step.constraint.Accepts(a.Body) {
			return zero, "", reviewProblem(mismatchBrief)
		}
		worker = ch.Self
		ch, err = s.leadChannel(ctx, key.lead)
		if err != nil {
			return zero, "", err
		}
		if ch.Team.ID != key.team || ch.Team.Status != "active" {
			return zero, "", t.closedReview()
		}
	} else if a.Action == "request_check" {
		if ch.Self != hub.TeamLead || t.ProductID != key.lead || a.WorkerID == "" || a.TaskID == "" || !validBrief(a.Body) || a.CheckID != "" || a.Decision != "" || (a.TimeoutMS != nil && *a.TimeoutMS <= 0) {
			return zero, "", reviewProblem("lead request_check requires worker_id and running task_id from digest, a 1..512 byte focus and positive timeout")
		}
		worker = a.WorkerID
	} else {
		if ch.Self != hub.TeamLead || t.ProductID != key.lead {
			return zero, "", reviewProblem("only this team's lead can review or guide")
		}
		if a.Action == "review" {
			return reviewOwner{reviewTeam: key}, "", nil
		}
		switch a.Decision {
		case "proceed", "revise", "resubmit", "clarify", "escalate":
		default:
			return zero, "", reviewProblem("guide decision must be proceed, revise, resubmit, clarify or escalate")
		}
		if a.CheckID == "" || !validBrief(a.Body) {
			return zero, "", reviewProblem("guide requires check_id and a 1..512 byte reply")
		}
		var ok bool
		expected, ok = s.Teams.split.owner(key, a.CheckID)
		if !ok {
			return zero, "", t.closedReview()
		}
		worker = expected.worker
	}
	for _, m := range ch.Members {
		if m.ID != worker {
			continue
		}
		exec, active := s.Runtime.ActiveExecution(m.SessionID)
		o := reviewOwner{key, m.ID, m.SessionID, m.TaskID, m.TurnID, exec}
		if !active || exec == "" || m.Lifecycle != hub.WorkerActive || m.TaskStatus != hub.Running || m.TaskID == "" || m.TurnID == "" ||
			(a.Action == "request_check" && (a.TaskID != m.TaskID || m.EngineID != "alva")) ||
			(a.Action == "check_in" && m.SessionID != t.ProductID) || (a.Action == "guide" && expected != o) {
			break
		}
		return o, m.Name, nil
	}
	return zero, "", t.closedReview()
}

func (t *TeamTool) executeReview(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall, a teamArgs) (any, error) {
	before, _, err := t.reviewTarget(ctx, a)
	if err != nil {
		return nil, err
	}
	if err = t.Guard.Authorize(ctx, e, call, t.DescribeEffect(call)); err != nil {
		return nil, err
	}
	s := t.Service
	wait := 20 * time.Second
	if a.TimeoutMS != nil {
		wait = time.Duration(max(0, min(20000, *a.TimeoutMS))) * time.Millisecond
	}
	if a.Action == "review" {
		if a.TimeoutMS == nil {
			wait = 0
		}
		if wait == 0 {
			return s.Teams.split.review(ctx, before.reviewTeam, 0)
		}
		return hub.AwaitTeam(ctx, t.ProductID, func() (reviewPage, error) { return s.Teams.split.review(ctx, before.reviewTeam, wait) })
	}
	target, name, err := t.reviewTarget(ctx, a)
	if err != nil {
		return nil, err
	}
	if target != before {
		return nil, t.closedReview()
	}
	if a.Action == "request_check" {
		return hub.AwaitTeam(ctx, t.ProductID, func() (reviewPage, error) {
			return s.Teams.split.request(ctx, target, strings.TrimSpace(a.Body), wait, func() bool {
				execution, active := s.Runtime.ActiveExecution(target.session)
				return active && execution == target.execution
			})
		})
	}
	if a.Action == "check_in" {
		reply, err := hub.AwaitTeam(ctx, t.ProductID, func() (workerGuidance, error) {
			return s.Teams.split.checkIn(ctx, target, name, a.Body, wait, func() {
				if s.Delegation != nil {
					s.Delegation.NotifyWorkerUpdate(target.lead, target.worker, "check_in:"+target.worker)
				}
			})
		})
		if err == nil && t.step != nil {
			t.step.resolved(reply)
		}
		return reply, err
	}
	if err = s.Teams.split.guide(ctx, target, a.CheckID, a.Decision, strings.TrimSpace(a.Body)); err != nil {
		return nil, err
	}
	if t.reply != nil {
		t.reply.accepted(target.reviewTeam, e, a, name)
	}
	return map[string]string{"status": "answered", "check_id": a.CheckID}, nil
}
