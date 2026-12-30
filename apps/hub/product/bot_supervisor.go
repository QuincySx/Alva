package product

import (
	"context"

	"github.com/QuincySx/Alva/apps/hub"
)

// Rooms belong either to the lead session, or a single live supervisory
// execution. A retry, a new task on the same worker, and an identically
// named manager do not inherit the old questions.
func (t *TeamTool) supervising() bool {
	return t.step != nil && t.step.assignment.Supervise && t.step.assignment.TaskID != ""
}

func (s *HubService) reportRoom(ch hub.TeamChannel, supervisorTask string) (reviewTeam, bool) {
	if supervisorTask == "" {
		return reviewTeam{lead: ch.Team.LeadSessionID, team: ch.Team.ID}, true
	}
	for _, m := range ch.Members {
		if m.TaskID != supervisorTask || !m.Supervise || m.SupervisorTaskID != "" || m.TaskStatus != hub.Running || m.Lifecycle != hub.WorkerActive || m.TurnID == "" || m.EngineID != "alva" {
			continue
		}
		if exec, ok := s.Runtime.ActiveExecution(m.SessionID); ok && exec != "" {
			return reviewTeam{lead: ch.Team.LeadSessionID, team: ch.Team.ID, supervisor: m.SessionID, execution: exec}, true
		}
	}
	return reviewTeam{}, false
}

// Only the tool assembled for this exact manager execution may read or
// answer its room. The full lead view stays inside the service.
func (t *TeamTool) reports(ctx context.Context, ch hub.TeamChannel) (hub.TeamChannel, reviewTeam, error) {
	var zero reviewTeam
	if !t.supervising() || ch.Self == "" || ch.Self == hub.TeamLead || ch.Team.ID != t.workerTeam || ch.Team.Status != "active" {
		return hub.TeamChannel{}, zero, t.closedReview()
	}
	view, err := t.Service.leadChannel(ctx, ch.Team.LeadSessionID)
	if err != nil {
		return hub.TeamChannel{}, zero, err
	}
	if view.Team.ID != ch.Team.ID || view.Team.Status != "active" {
		return hub.TeamChannel{}, zero, t.closedReview()
	}
	key, live := t.Service.reportRoom(view, t.step.assignment.TaskID)
	if !live || key.execution != t.step.execution || key.supervisor != t.ProductID {
		return hub.TeamChannel{}, zero, t.closedReview()
	}
	for _, m := range view.Members {
		if m.ID == ch.Self && m.SessionID == t.ProductID && m.TaskID == t.step.assignment.TaskID {
			return view, key, nil
		}
	}
	return hub.TeamChannel{}, zero, t.closedReview()
}

// A supervisor's digest can expose the current assignment and wait state
// of its own reports only. Peers keep their public roster entries.
func (t *TeamTool) reportIndex(ctx context.Context, ch hub.TeamChannel) (map[string]hub.TeamMember, error) {
	if !t.supervising() {
		return nil, nil
	}
	view, _, err := t.reports(ctx, ch)
	if err != nil {
		return nil, err
	}
	out := make(map[string]hub.TeamMember)
	for _, m := range view.Members {
		if m.SupervisorTaskID == t.step.assignment.TaskID && m.TaskStatus == hub.Running {
			out[m.ID] = m
		}
	}
	return out, nil
}

// An exited manager cannot receive a report, including one still in the
// post-approval registration race. Fail closed without forwarding it.
func (h *botSplitChat) closeReportsLocked(execution string) {
	for key, r := range h.rooms {
		if execution == "" || key.execution != execution {
			continue
		}
		for _, q := range r.pending {
			q.answer <- workerGuidance{Status: "unanswered", Body: "Assigned supervisor ended. Stop dependent work."}
		}
		r.pending = nil
		r.supervisorTask = ""
		r.failedReports = nil
		h.release(key, r)
	}
}
