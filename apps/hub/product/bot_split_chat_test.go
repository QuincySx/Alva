package product

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestBotSplitChatRoleSurfaceAndIdleChecks(t *testing.T) {
	f := newChannelFixture(t)
	lead, member := f.actor(t, hub.Worker{}), f.actor(t, f.a)
	full, limited := string(lead.tool.ParametersSchema()), string(member.tool.ParametersSchema())
	if !strings.Contains(limited, `"check_in"`) || strings.Contains(limited, `"guide"`) || strings.Contains(limited, `"review"`) || !strings.Contains(full, `"review"`) || !strings.Contains(full, `"guide"`) || strings.Contains(full, `"check_in"`) {
		t.Error("missing role-scoped in-progress review")
	}
	for _, tool := range []*TeamTool{lead.tool, {reply: &reviewReply{}}} {
		if !strings.Contains(tool.Description(), guidanceDecisions) {
			t.Fatal("lead must distinguish a change from approval")
		}
	}
	member.call(t, map[string]any{"action": "review", "timeout_ms": 0}, false)
	member.call(t, map[string]any{"action": "guide", "check_id": "q", "decision": "proceed", "body": "own decision"}, false)
	member.call(t, map[string]any{"action": "check_in", "body": "idle", "timeout_ms": 1}, false)
	lead.call(t, map[string]any{"action": "check_in", "body": "cannot be my own worker"}, false)
	lead.call(t, map[string]any{"action": "guide", "check_id": "expired", "decision": "proceed", "body": "wrong"}, false)
	lead.call(t, map[string]any{"action": "review", "team_id": "foreign", "timeout_ms": 0}, false)
	if member.approvals != 0 || lead.approvals != 0 {
		t.Fatal("invalid request reached human consent")
	}
	result := lead.call(t, map[string]any{"action": "review", "timeout_ms": 0}, true)
	if !strings.Contains(result, `"status":"empty"`) || strings.Contains(result, "secret scope") || lead.approvals != 0 {
		t.Error("unexpected review", result)
	}
}

func TestBotSplitChatAutoWakeContainsOnlyLiveBriefs(t *testing.T) {
	f := newChannelFixture(t)
	// A lead already coordinating a project should receive only the open
	// checks, without another copy of its original team handoff.
	f.actor(t, hub.Worker{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := f.s.ConfigureBotAutoWake(ctx, f.lead.ID, true, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mb.PostTeamMessage(ctx, f.lead.ID, f.team, hub.TeamLead, f.b.ID, "", "PRIVATE-OTHER-412"); err != nil {
		t.Fatal(err)
	}
	split := &f.s.Teams.split
	key := reviewTeam{lead: f.lead.ID, team: f.team}
	address := reviewOwner{key, f.a.ID, f.a.SessionID, "task-1", "turn-1", "attempt-1"}
	done := make(chan workerGuidance, 1)
	go func() {
		answer, _ := split.checkIn(ctx, address, "拣货", "首件样品使用旧面单 AX9，能否批量？", 5*time.Second, func() {
			f.s.Delegation.NotifyWorkerUpdate(f.lead.ID, f.a.ID, "check_in:"+f.a.ID)
		})
		done <- answer
	}()
	req := workerReceive(t, f.requests)
	p, err := split.review(ctx, key, 0)
	if err != nil || len(p.Checks) != 1 {
		t.Fatal(p, err)
	}
	id := p.Checks[0].CheckID
	if req.OwnerID != f.lead.ID || len(req.Prompt) > maxAutoWakePromptBytes || !strings.Contains(req.Prompt, "AX9") || !strings.Contains(req.Prompt, id) || strings.Contains(req.Prompt, "PRIVATE-OTHER-412") || strings.Contains(req.Prompt, f.b.ID) {
		t.Error("expected an in-flight, scoped brief", req.Prompt)
	}
	if err := split.guide(ctx, address, id, "revise", "改用试点模板"); err != nil {
		t.Fatal(err)
	}
	if a := workerReceive(t, done); a.Decision != "revise" || a.Body != "改用试点模板" {
		t.Fatal(a)
	}
	waitIdle(t, f.s, f.lead.ID)
	if state := f.s.Delegation.State(f.lead.ID); state.WakesUsed != 1 || state.Pending {
		t.Fatal(state)
	}
}

func TestBotSplitChatNoExtraWakeAfterAnswer(t *testing.T) {
	f := newChannelFixture(t)
	if err := f.s.ConfigureBotAutoWake(t.Context(), f.lead.ID, true, 2); err != nil {
		t.Fatal(err)
	}
	// An active lead answered before the coalescing timer expired.
	f.s.Delegation.NotifyWorkerUpdate(f.lead.ID, f.a.ID, "check_in:"+f.a.ID)
	select {
	case req := <-f.requests:
		t.Errorf("already resolved question started a paid turn: %s", req.Prompt)
	case <-time.After(200 * time.Millisecond):
	}
	if state := f.s.Delegation.State(f.lead.ID); state.WakesUsed != 0 || state.Pending {
		t.Fatal(state)
	}
}

func TestBotSplitChatStaleGuidanceAndCancellation(t *testing.T) {
	ctx := t.Context()
	key := reviewTeam{lead: "lead", team: "team"}
	var split botSplitChat
	a := reviewOwner{key, "member", "session", "task", "turn", "exec"}
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		_, err := split.checkIn(cancelCtx, a, "一号", "样本", time.Second, nil)
		errCh <- err
	}()
	p, err := split.review(ctx, key, time.Second)
	if err != nil || len(p.Checks) != 1 {
		t.Fatal(p, err)
	}
	id := p.Checks[0].CheckID
	for _, bad := range []reviewOwner{
		{reviewTeam{lead: "other", team: "team"}, "member", "session", "task", "turn", "exec"},
		{key, "peer", "session", "task", "turn", "exec"},
		{key, "member", "session", "task-2", "turn", "exec"},
		{key, "member", "session", "task", "turn-2", "exec"},
		{key, "member", "session", "task", "turn", "exec-2"},
	} {
		if !errors.Is(split.guide(ctx, bad, id, "proceed", "no"), errStaleReview) {
			t.Fatal("wrong recipient", bad)
		}
	}
	cancel()
	if err := workerReceive(t, errCh); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if !errors.Is(split.guide(ctx, a, id, "revise", "late"), errStaleReview) {
		t.Fatal("late answer admitted")
	}
	out, err := split.checkIn(ctx, a, "一号", "待定", time.Millisecond, nil)
	if err != nil || out.Status != "unanswered" || out.Decision != "" || len(split.rooms) != 0 {
		t.Fatal(out, err)
	}
}

func TestBotSupervisorDispatchOnlyAndPendingBriefs(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"dispatch only", "leave source files", "preserve each role", "Do not invent sources", "enqueue_review", "supervisor_task_id", "review_count", "resume reviewer"} {
		if !strings.Contains(teamLeadInstructions, want) {
			t.Errorf("lead is missing %q", want)
		}
	}
	supervisor := &TeamTool{workerTeam: "team", step: &workerReview{assignment: hub.WorkerReview{Supervise: true, TaskID: "task-private"}}}
	open := supervisor.Description()
	if !strings.Contains(open, "review(timeout_ms=20000)") {
		t.Fatal("open-ended supervisors still need a way to wait")
	}
	supervisor.step.batch = &supervisorBatch{}
	batched := supervisor.Description()
	if !strings.Contains(batched, "already supplied") || strings.Contains(batched, "review(timeout_ms=20000)") || strings.Contains(batched, "task-private") || !strings.Contains(batched, guidanceDecisions) {
		t.Error("fixed batches should answer the supplied checks with no extra read")
	}
}
