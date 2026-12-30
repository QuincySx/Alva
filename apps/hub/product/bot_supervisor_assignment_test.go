package product

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestTeamDispatchKeepsInputsWithTheirRecipient(t *testing.T) {
	f := newChannelFixture(t)
	ctx := t.Context()
	lead := f.actor(t, hub.Worker{})
	c, err := f.s.AddWorker(ctx, f.lead.ID, f.team, "审核", f.s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	lead.call(t, map[string]any{
		"action": "enqueue_review", "team_id": f.team, "worker_id": c.ID,
		"scope": "核对版本", "inputs": "审核规则",
		"reports": []map[string]any{
			{"worker_id": f.a.ID, "scope": "价格表", "inputs": "新单价=21", "checkpoint": "单价"},
			{"worker_id": f.b.ID, "scope": "阈值表", "inputs": "阈值=74", "checkpoint": "阈值"},
		},
	}, true)
	for id, want := range map[string]string{c.ID: "审核规则", f.a.ID: "新单价=21", f.b.ID: "阈值=74"} {
		page, err := f.s.Teams.WorkerTasks(ctx, f.lead.ID, f.team, id, 0, 2)
		if err != nil || len(page.Tasks) != 1 {
			t.Fatalf("expected one queued task: %+v %v", page, err)
		}
		task := page.Tasks[0]
		for _, fact := range []string{"审核规则", "新单价=21", "阈值=74"} {
			if strings.Contains(task.Scope, fact) != (fact == want) || strings.Contains(task.Checkpoint, fact) {
				t.Fatalf("wrong data for %s: %+v", id, task)
			}
		}
	}
}

func TestTeamDispatchScopeAndSchema(t *testing.T) {
	tool := &TeamTool{}
	if !json.Valid(tool.ParametersSchema()) || strings.Count(string(tool.ParametersSchema()), `"inputs"`) != 2 {
		t.Fatal("dispatch schema must expose both task and report inputs")
	}
	for _, inputs := range []string{"", "有效单价=21\n版本 \"B\""} {
		raw, err := json.Marshal(map[string]string{"action": "enqueue", "scope": "核价", "inputs": inputs})
		if err != nil {
			t.Fatal(err)
		}
		args, err := parseTeamArgs(raw)
		if err != nil {
			t.Fatal(err)
		}
		job, err := args.assignment()
		if err != nil {
			t.Fatal(err)
		}
		if inputs == "" {
			if job.Scope != "核价" {
				t.Fatal(job.Scope)
			}
			continue
		}
		if !strings.HasPrefix(job.Scope, "核价\n") || strings.Count(job.Scope, "\n") != 1 || !strings.HasSuffix(job.Scope, `"有效单价=21\n版本 \"B\""`) || job.RequiresReview() || len(job.Claims) != 0 {
			t.Fatal(job)
		}
	}
}

// The SDK may ask about an effect before TeamTool.Execute. Do not ask a
// person to approve an impossible assignment just to teach the model how
// to reference a supervisor. Valid calls still need ordinary consent.
func TestBotSupervisorAssignmentBeforeConsent(t *testing.T) {
	tool := &TeamTool{}
	for _, tc := range []struct{ args, want string }{
		{`{"action":"resume","team_id":"t","worker_id":"w","inputs":"rule"}`, "inputs"},
		{`{"action":"enqueue","team_id":"t","worker_id":"w","scope":" ","inputs":"rule"}`, "scope"},
		{`{"action":"enqueue","team_id":"t","worker_id":"w","scope":"work","inputs":"` + strings.Repeat("值", 700) + `"}`, "inputs"},
		{`{"action":"enqueue","team_id":"t","worker_id":"w","scope":"` + strings.Repeat("x", 16380) + `","inputs":"rule"}`, "scope"},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","reports":[{"worker_id":"w","scope":"","inputs":"rule","checkpoint":"one"}]}`, "scope"},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","supervise":true,"review_count":1,"checkpoint":"review this"}`, "omit claims"},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","supervise":true,"claims":[{"path":"."}]}`, "omit claims"},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","supervisor_task_id":"task-m"}`, "worker checkpoint"},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","supervisor_task_id":"task-m","checkpoint":"one","depends_on":["task-m"]}`, "must be running"},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","checkpoint":"one","review_count":2}`, "only for supervise"},
		{`{"action":"resume","worker_id":"w","team_id":"t","supervise":true}`, "only valid on enqueue"},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","scope":"check","supervise":true,"review_count":1}`, ""},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","scope":"ship","supervisor_task_id":"task-m","checkpoint":"one"}`, ""},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","scope":"ship"}`, ""},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","body":"ship"}`, "scope"},
		{`{"action":"enqueue","worker_id":"w","team_id":"t","scope":"   "}`, "scope"},
		{`{"action":"resume","team_id":"t"}`, "worker_id"},
		{`{"action":"enqueue","team_id":"t","worker_id":"w","scope":"task","checkpoint":"a","checkpoint":"b"}`, "duplicate JSON key"},
		{`{"action":"enqueue","team_id":"t","worker_id":"w","scope":"task","claims":[{"path":".","write":true,"write":false}]}`, "duplicate JSON key"},
		{`{"action":"enqueue","team_id":"t","worker_id":"w","scope":"task","action":"digest"}`, "duplicate JSON key"},
		{`{"action":"enqueue","worker_id":"w","scope":"review","supervise":true}`, "team_id"},
		{`{"action":"resume","team_id":"t","worker_id":"w"}`, ""},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","reports":[{"worker_id":"w","scope":"ship","checkpoint":"one"}]}`, ""},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","reports":[]}`, "reports"},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","review_count":1,"reports":[{"worker_id":"w","scope":"ship","checkpoint":"one"}]}`, ""},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","supervise":true,"review_count":1,"reports":[{"worker_id":"w","scope":"ship","checkpoint":"one"}]}`, ""},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","review_count":2,"reports":[{"worker_id":"w","scope":"ship","checkpoint":"one"}]}`, "review_count"},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","reports":[{"worker_id":"w","scope":"ship"}]}`, "checkpoint"},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","reports":[{"worker_id":"c","scope":"ship","checkpoint":"one"}]}`, "distinct"},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","reports":[{"worker_id":"w","scope":"a","checkpoint":"x"},{"worker_id":"w","scope":"b","checkpoint":"y"}]}`, "distinct"},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","claims":[{"path":"."}],"reports":[{"worker_id":"w","scope":"ship","checkpoint":"one"}]}`, "claims"},
		{`{"action":"enqueue","team_id":"t","worker_id":"w","scope":"ship","reports":[]}`, "enqueue_review"},
		{`{"action":"enqueue_review","team_id":"t","worker_id":"c","scope":"check","reports":[{"worker_id":"w","scope":"ship","checkpoint":"one","checkpoint":"duplicate"}]}`, "duplicate JSON key"},
	} {
		call := wire.ToolCall{ID: "dispatch", Name: "hub_team", Arguments: []byte(tc.args)}
		result, err := tool.prepareGuidance(t.Context(), abi.ToolPreparationContext{ActualTool: tool}, call)
		if err != nil {
			t.Fatal(err)
		}
		a := result.Result
		if tc.want == "" {
			if a != nil {
				t.Errorf("short-circuited valid call %s", tc.args)
			}
		} else if a == nil || !a.IsError || a.CallID != call.ID || len(a.Content) != 1 || !strings.Contains(a.Content[0].Text, tc.want) {
			t.Errorf("invalid assignment passed to approval, expected %q for %.240s", tc.want, tc.args)
		}
	}
}

func TestBotIncompleteGuideBeforeConsent(t *testing.T) {
	prompt, err := reviewWakePrompt(reviewPage{Checks: []workerBrief{{CheckID: "current", Body: "sample"}}})
	if err != nil || !strings.Contains(prompt, guideShape) || !strings.Contains(prompt, `"check_id":"current"`) {
		t.Fatalf("incomplete guide shape in wake: %s, %v", prompt, err)
	}
	f := newChannelFixture(t)
	tool := f.actor(t, hub.Worker{}).tool
	for _, args := range []string{
		`{"action":"guide","body":"ready"}`,
		`{"action":"guide","body":"D=70","timeout_ms":0}`,
		`{"action":"guide","check_id":"q","body":"ready"}`,
		`{"action":"guide","decision":"proceed","body":"ready"}`,
		`{"action":"guide","check_id":"q","decision":"fixed","body":"ready"}`,
		`{"action":"guide","check_id":"q","decision":"revise","body":" "}`,
	} {
		call := wire.ToolCall{ID: "incomplete", Name: "hub_team", Arguments: []byte(args)}
		prep, err := tool.prepareGuidance(t.Context(), abi.ToolPreparationContext{ActualTool: tool}, call)
		if err != nil || prep.Result == nil || !prep.Result.IsError || prep.Result.CallID != call.ID {
			t.Fatalf("unexpected approval for %s: %+v %v", args, prep.Result, err)
		}
		msg := prep.Result.Content[0].Text
		for _, want := range []string{`"check_id"`, `"decision"`, `"body"`, "proceed", "revise", "Omit worker_id, task_id and timeout_ms"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: incomplete correction %s", args, msg)
				break
			}
		}
	}
}
