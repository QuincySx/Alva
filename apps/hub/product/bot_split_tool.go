package product

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const invalidGuide = "Nothing sent. Provide all fields together: " + guideShape + ". Choose proceed, revise, resubmit, clarify or escalate. " + guideFields

func (t *TeamTool) closedReview() error {
	// A dedicated wake cannot retarget a late approval to a different
	// worker or turn. A general lead can still inspect its other work.
	if t.reply != nil {
		return errStaleReview
	}
	return reviewProblem(errStaleReview.Error())
}

const invalidReviewRoute = "omit recipient, sender and task IDs for a split chat"

func (a teamArgs) invalidReviewRoute() bool {
	return a.FromWorkerID != "" || a.ToWorkerID != "" || a.Action != "request_check" && a.Action != "guide" && (a.WorkerID != "" || a.TaskID != "")
}

// Invalid or expired guidance should never ask the user to approve an
// impossible action. Execute resolves again after the actual approval.
func (t *TeamTool) prepareGuidance(ctx context.Context, pc abi.ToolPreparationContext, call wire.ToolCall) (abi.ToolPreparation, error) {
	if pc.ActualTool != t || call.Name != t.Name() {
		return abi.ToolPreparation{}, nil
	}
	a, err := parseTeamArgs(call.Arguments)
	if err != nil {
		return rejectedGuidance(call.ID, "This call was not executed: "+shortText(err.Error(), 192)+". Correct only this call. Do not repeat any successful action."), nil
	}
	if t.reply != nil && a.Action != "guide" {
		return rejectedGuidance(call.ID, invalidGuide), nil
	}
	if _, err := a.assignment(); err != nil {
		return rejectedGuidance(call.ID, err.Error()), nil
	}
	if a.Action == "enqueue" || a.Action == "enqueue_review" || a.Action == "resume" {
		if err := a.validateTarget(); err != nil {
			return rejectedGuidance(call.ID, err.Error()), nil
		}
	}
	if a.Action != "guide" {
		return abi.ToolPreparation{}, nil
	}
	_, _, err = t.reviewTarget(ctx, a)
	var problem *abi.ToolFailedError
	if errors.As(err, &problem) {
		return rejectedGuidance(call.ID, problem.Reason), nil
	}
	return abi.ToolPreparation{}, err
}

func rejectedGuidance(id, reason string) abi.ToolPreparation {
	return abi.ToolPreparation{Result: &wire.ToolResult{CallID: id, IsError: true, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: reason}}}}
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
	key := reviewTeam{lead: ch.Team.LeadSessionID, team: ch.Team.ID}
	if key.lead == "" || key.team == "" || ch.Team.Status != "active" || (a.TeamID != "" && a.TeamID != key.team) {
		return zero, "", reviewProblem("this split chat requires the current active team")
	}
	if a.invalidReviewRoute() {
		return zero, "", reviewProblem(invalidReviewRoute)
	}
	var worker string
	var expected reviewOwner
	if a.Action != "check_in" && ch.Self != hub.TeamLead {
		ch, key, err = t.reports(ctx, ch)
		if err != nil {
			return zero, "", err
		}
	} else if a.Action != "check_in" && t.ProductID != key.lead {
		return zero, "", t.closedReview()
	}
	if a.Action == "check_in" {
		if ch.Self == hub.TeamLead || ch.Self == "" || !validBrief(a.Body) || a.CheckID != "" || a.Decision != "" || a.TimeoutMS != nil && *a.TimeoutMS <= 0 {
			return zero, "", reviewProblem("only a running worker may check_in with a 1..512 byte brief and positive timeout")
		}
		if t.step != nil && !t.step.assignment.Accepts(a.Body) {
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
		if a.WorkerID == "" || a.TaskID == "" || !validBrief(a.Body) || a.CheckID != "" || a.Decision != "" || (a.TimeoutMS != nil && *a.TimeoutMS <= 0) {
			return zero, "", reviewProblem("lead request_check requires worker_id and running task_id from digest, a 1..512 byte focus and positive timeout")
		}
		worker = a.WorkerID
	} else {
		if a.Action == "review" {
			return reviewOwner{reviewTeam: key}, "", nil
		}
		switch a.Decision {
		case "proceed", "revise", "resubmit", "clarify", "escalate":
		default:
			return zero, "", reviewProblem(invalidGuide)
		}
		if a.CheckID == "" || !validBrief(a.Body) {
			return zero, "", reviewProblem(invalidGuide)
		}
		var ok bool
		expected, ok = s.Teams.split.owner(key, a.CheckID)
		if !ok {
			return zero, "", t.closedReview()
		}
		// A model may echo the worker ID from review. Treat it as an
		// assertion only. Never use it to choose the reply recipient.
		if a.WorkerID != "" && a.WorkerID != expected.worker || a.TaskID != "" && a.TaskID != expected.task {
			return zero, "", reviewProblem("worker_id or task_id does not match this check; omit them and use the exact check_id")
		}
		worker = expected.worker
	}
	for _, m := range ch.Members {
		if m.ID != worker {
			continue
		}
		assigned, ok := s.reportRoom(ch, m.SupervisorTaskID)
		if !ok {
			// A missing assigned reviewer cannot be repaired by changing the
			// call. Stop this assignment instead of prompting the worker to
			// poll mail or to find an alternate reviewer.
			if a.Action == "check_in" && t.step != nil && m.SessionID == t.ProductID && m.SupervisorTaskID != "" && m.SupervisorTaskID == t.step.assignment.SupervisorTaskID {
				return zero, "", errors.New("指定主管已停止，无法提交简报，当前任务已停止")
			}
			return zero, "", reviewProblem("assigned supervisor is not running; stop dependent work")
		}
		if a.Action == "check_in" {
			key = assigned
		} else if key != assigned {
			return zero, "", t.closedReview()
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
		limit := wait
		if target.supervisor != "" && a.TimeoutMS == nil {
			limit = time.Minute
		}
		reply, err := hub.AwaitTeam(ctx, t.ProductID, func() (workerGuidance, error) {
			return s.Teams.split.checkWithin(ctx, target, name, a.Body, wait, limit, func() {
				if t.supervising() {
					t.step.progress(0)
				}
				if target.supervisor != "" {
					if exec, ok := s.Runtime.ActiveExecution(target.supervisor); !ok || exec != target.reviewTeam.execution {
						s.Teams.split.workerExited(target.reviewTeam.execution)
					}
				} else if s.Delegation != nil {
					s.Delegation.NotifyWorkerUpdate(target.lead, target.worker, "check_in:"+target.worker)
				}
			})
		})
		if err == nil && t.step != nil {
			t.step.resolved(reply)
			if t.supervising() && reply.Status == "answered" {
				t.step.progress(0)
			}
		}
		return reply, err
	}
	if err = s.Teams.split.guide(ctx, target, a.CheckID, a.Decision, strings.TrimSpace(a.Body)); err != nil {
		return nil, err
	}
	if t.reply != nil {
		t.reply.accepted(target.reviewTeam, e, a, name)
	} else if t.step != nil {
		t.step.reported(target, e, a, name)
	}
	return map[string]string{"status": "answered", "check_id": a.CheckID}, nil
}
