package product

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestBotSupervisorSeparateRoomsAndStop(t *testing.T) {
	var split botSplitChat
	defer split.close()
	ctx := t.Context()
	root := reviewTeam{lead: "chief", team: "launch"}
	tech, finance := root, root
	tech.supervisor, tech.execution = "cto", "exec-1"
	finance.supervisor, finance.execution = "cfo", "exec-2"
	ask := func(room reviewTeam, worker string) (reviewOwner, workerBrief, <-chan workerGuidance) {
		addr := reviewOwner{room, worker, "session" + worker, "task" + worker, "turn" + worker, "exec" + worker}
		result := make(chan workerGuidance, 1)
		go func() { a, _ := split.checkIn(ctx, addr, worker, "private-"+worker, time.Minute, nil); result <- a }()
		page, err := split.review(ctx, room, time.Second)
		if err != nil || len(page.Checks) != 1 || page.Checks[0].Body != "private-"+worker {
			t.Fatal(err, page)
		}
		return addr, page.Checks[0], result
	}
	dev, q1, a := ask(tech, "dev")
	book, q2, b := ask(finance, "book")
	if page, err := split.review(ctx, root, 0); err != nil || len(page.Checks) != 0 {
		t.Fatal("lead received raw info", err, page)
	}
	spoof := dev
	spoof.reviewTeam = finance
	for _, wrong := range []reviewOwner{book, spoof} {
		if _, ok := split.owner(wrong.reviewTeam, q1.CheckID); ok {
			t.Fatal("peer could see another team's question")
		}
		if err := split.guide(ctx, wrong, q1.CheckID, "proceed", "spoof"); !errors.Is(err, errStaleReview) {
			t.Fatal("reply crossed rooms", err)
		}
	}
	split.workerExited("exec-1")
	if r := workerReceive(t, a); r.Status != "unanswered" || r.Decision != "" {
		t.Fatal("implicitly approved on stop", r)
	}
	if err := split.guide(ctx, dev, q1.CheckID, "proceed", "late"); !errors.Is(err, errStaleReview) {
		t.Fatal("late guidance", err)
	}
	if err := split.guide(ctx, book, q2.CheckID, "revise", "local"); err != nil {
		t.Fatal(err)
	}
	if r := workerReceive(t, b); r.Status != "answered" || r.Body != "local" || r.CheckpointComplete {
		t.Fatal(r)
	}
	if len(split.rooms) != 0 {
		t.Fatal("dormant rooms")
	}
}

func TestBotSupervisorCommunicationOnly(t *testing.T) {
	w := &workerReview{native: "n", assignment: hub.WorkerReview{TaskID: "task-cto", Supervise: true}}
	tool := &TeamTool{workerTeam: "team", step: w}
	schema := string(tool.ParametersSchema())
	for _, action := range []string{"guide", "review", "request_check", "check_in", "messages", "send_message"} {
		if !strings.Contains(schema, `"`+action+`"`) {
			t.Fatal(action)
		}
	}
	if strings.Contains(schema, "enqueue") || strings.Contains(schema, "resume") {
		t.Fatal("unbounded delegation")
	}
	req := &abi.ModelRequest{Tools: []wire.ToolDefinition{{Name: "write"}, {Name: "hub_team"}}}
	if err := w.BeforeModel(t.Context(), abi.RuntimeContext{InvocationSessionID: "n"}, req); err != nil || len(req.Tools) != 1 || req.Tools[0].Name != "hub_team" {
		t.Fatal(err, req.Tools)
	}
	bad := wire.ToolCall{ID: "b", Name: "write"}
	if _, err := w.PrepareTool(t.Context(), abi.ToolPreparationContext{}, bad); err == nil {
		t.Fatal("prepared project mutation")
	}
	if err := w.BeforeTool(t.Context(), abi.ToolExecutionContext{}, bad); err == nil {
		t.Fatal("allowed transformed project mutation")
	}
}

func TestBotSupervisorTerminalDecisionIsPerReport(t *testing.T) {
	ctx := t.Context()
	for _, decision := range []string{"revise", "proceed", "resubmit", "clarify"} {
		t.Run(decision, func(t *testing.T) {
			var split botSplitChat
			defer split.close()
			key := reviewTeam{lead: "lead", team: "team", supervisor: "cto", execution: "mgr"}
			split.watchReports(key, "task-cto")
			owner := reviewOwner{key, "dev", "worker", "task-dev", "turn", "exec"}
			result := make(chan workerGuidance, 1)
			go func() { v, _ := split.checkIn(ctx, owner, "dev", "sample", time.Second, nil); result <- v }()
			page, err := split.review(ctx, key, time.Second)
			if err != nil || len(page.Checks) != 1 {
				t.Fatal(page, err)
			}
			if err = split.guide(ctx, owner, page.Checks[0].CheckID, decision, "guidance"); err != nil {
				t.Fatal(err)
			}
			reply := workerReceive(t, result)
			done := decision == "revise" || decision == "proceed"
			if reply.CheckpointComplete != done {
				t.Fatal(reply)
			}
			w := workerReview{checkpoint: true, assignment: hub.WorkerReview{SupervisorTaskID: "task-cto", TaskID: "task-dev"}}
			w.resolved(reply)
			c := wire.ToolCall{ID: "try-again", Name: "hub_team", Arguments: []byte(`{"action":"check_in","body":"second"}`)}
			for i := 0; i < 3; i++ {
				pre, e := w.PrepareTool(ctx, abi.ToolPreparationContext{ActualTool: &TeamTool{}}, c)
				if e != nil || (pre.Result != nil) != done {
					t.Fatal(pre, e)
				}
				if (w.BeforeTool(ctx, abi.ToolExecutionContext{ActualTool: &TeamTool{}}, c) != nil) != done {
					t.Error("transformed check escaped the gate")
				}
				if (w.blocked != nil) != (done && i == 2) {
					t.Error("incorrect retry stop")
				}
				if done && i == 0 {
					if e = w.AfterModel(ctx, abi.RuntimeContext{}, &wire.Message{}); e != nil {
						t.Error("failed to allow delivery", e)
					}
					w.requireCheck = true
					if w.redundantCheck(c) {
						t.Error("explicit question cannot be ignored")
					}
					w.requireCheck = false
				}
			}
		})
	}
}
