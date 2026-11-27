// INPUT: testing, time, engine ChildRun/ToolDisplay and product Blocks/Interactions
// OUTPUT: ProjectSubagents current-Turn selection, live merge, waiting requests, retained observations, summary and elapsed regressions
// POS: [L7 Hub product test] The sub-agent panel is a pure merge of the stream's agent-call blocks and one owner observation
package product

import (
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/engine"
)

func agentBlock(attempt, turn, call, task, status string, blockStatus BlockStatus, child string) Block {
	return Block{ID: attempt + "/" + call, Kind: BlockKindTool, SessionID: "s", TurnID: turn, AttemptID: attempt, NativeSessionID: "parent", Status: blockStatus,
		Tool: &ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolSubagent, Task: task, Status: status, ChildSessionID: child}}}
}

func TestProjectSubagentsUsesTheLatestTurnWithoutALiveOwner(t *testing.T) {
	blocks := []Block{
		{ID: "u1", Kind: BlockKindUser, TurnID: "t1"},
		agentBlock("a1", "t1", "old", "earlier turn", "completed", BlockStatusCompleted, "c-old"),
		{ID: "u2", Kind: BlockKindUser, TurnID: "t2"},
		agentBlock("a2", "t2", "x", "搜索代码\n第二行", "completed", BlockStatusCompleted, "c-x"),
		agentBlock("a2", "t2", "y", "写测试", "cancelled", BlockStatusFailed, "c-y"),
		agentBlock("a2", "t2", "z", "external", "", BlockStatusFailed, ""),
		{ID: "a2/cmd", Kind: BlockKindTool, TurnID: "t2", AttemptID: "a2", Tool: &ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolCommand}}},
	}
	panel := ProjectSubagents(blocks, LiveSubagents{SessionID: "s"}, nil)
	if panel.TurnID != "t2" || len(panel.Runs) != 3 {
		t.Fatalf("panel: %+v", panel)
	}
	want := []struct {
		task  string
		state SubagentState
	}{{"搜索代码", SubagentCompleted}, {"写测试", SubagentStopped}, {"external", SubagentFailed}}
	for i, w := range want {
		row := panel.Runs[i]
		if row.Task != w.task || row.State != w.state || row.CanStop || row.Live || row.Usage || row.BlockID == "" {
			t.Fatalf("row %d: %+v", i, row)
		}
		if _, ok := row.Elapsed(time.Now()); ok {
			t.Fatal("block-only rows have no known start")
		}
	}
	if panel.Summary() != SubagentFailed {
		t.Fatal("summary", panel.Summary())
	}
	if (SubagentPanel{}).Summary() != "" {
		t.Fatal("empty panel summary")
	}
}

func TestProjectSubagentsMergesTheRunningOwnersChildren(t *testing.T) {
	start := time.Now().Add(-90 * time.Second)
	blocks := []Block{
		{ID: "u1", Kind: BlockKindUser, TurnID: "t1"},
		agentBlock("a1", "t1", "spawn", "previous", "completed", BlockStatusCompleted, "c-prev"),
		{ID: "u2", Kind: BlockKindUser, TurnID: "t2", AttemptID: "a2"},
		agentBlock("a2", "t2", "spawn", "调查失败", "", BlockStatusRunning, ""),
	}
	live := LiveSubagents{SessionID: "s", ExecutionID: "a2", NativeSessionID: "parent", Controllable: true, ObservedAt: time.Now(), Runs: []engine.ChildRun{
		{SessionID: "c-1", CallID: "spawn", LinkSequence: 7, Task: "调查失败", State: engine.ChildRunning, Activity: "read_file", InputTokens: 120000, OutputTokens: 18000, StartedAt: start},
		{SessionID: "c-2", CallID: "late", Task: "block not in window yet", State: engine.ChildCompleted, StartedAt: start, EndedAt: start.Add(time.Minute)},
	}}
	pending := []Interaction{{NativeSessionID: "c-1", View: InteractionView{Kind: InteractionKindPermission, State: InteractionWaiting}}, {NativeSessionID: "parent"}}
	panel := ProjectSubagents(blocks, live, pending)
	if panel.TurnID != "t2" || panel.ExecutionID != "a2" || len(panel.Runs) != 2 {
		t.Fatalf("panel: %+v", panel)
	}
	first, second := panel.Runs[0], panel.Runs[1]
	if first.BlockID != "a2/spawn" || first.ChildSessionID != "c-1" || first.ChildLink != 7 || first.Activity != "read_file" || first.Tokens() != 138000 || !first.CanStop || !first.Live {
		t.Fatalf("merged row: %+v", first)
	}
	if first.State != SubagentWaiting || len(first.Pending) != 1 {
		t.Fatalf("waiting request not surfaced: %+v", first)
	}
	if elapsed, ok := first.Elapsed(start.Add(221 * time.Second)); !ok || elapsed != 221*time.Second {
		t.Fatal("live elapsed", elapsed, ok)
	}
	if second.BlockID != "" || second.State != SubagentCompleted || second.CanStop || second.Task != "block not in window yet" {
		t.Fatalf("live-only row: %+v", second)
	}
	if elapsed, _ := second.Elapsed(time.Now()); elapsed != time.Minute {
		t.Fatal("ended elapsed", elapsed)
	}
	if panel.Summary() != SubagentRunning {
		t.Fatal("summary", panel.Summary())
	}
	// A new Turn whose blocks the window does not hold yet shows only live
	// rows, never the previous Turn's calls under the new owner.
	early := ProjectSubagents(blocks[:2], live, nil)
	if len(early.Runs) != 2 || early.Runs[0].BlockID != "" || early.Runs[0].Task != "调查失败" {
		t.Fatalf("early panel: %+v", early)
	}
	// An undeclared engine's children are listed but cannot be stopped.
	live.Controllable = false
	if ProjectSubagents(blocks, live, nil).Runs[0].CanStop {
		t.Fatal("stop offered without the engine's per-child control")
	}
}

func TestProjectSubagentsRetainsTheLastObservationWithoutControl(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	running := LiveSubagents{SessionID: "s", ExecutionID: "a2", NativeSessionID: "parent", Controllable: true, ObservedAt: start.Add(30 * time.Second), Runs: []engine.ChildRun{
		{SessionID: "c-1", CallID: "spawn", State: engine.ChildRunning, InputTokens: 10, OutputTokens: 5, StartedAt: start},
		{SessionID: "c-2", CallID: "orphan", State: engine.ChildRunning, StartedAt: start},
	}}
	// Adapter cleanup can remove the child view while the Hub execution
	// still settles. Empty reads through both transitions preserve facts.
	settling := running.Next(LiveSubagents{SessionID: "s", ExecutionID: "a2", NativeSessionID: "parent", Controllable: true, ObservedAt: time.Now()})
	if !settling.Retained || settling.Controllable || len(settling.Runs) != 2 {
		t.Fatalf("settling read lost or exposed the child observation: %+v", settling)
	}
	kept := settling.Next(LiveSubagents{SessionID: "s", ObservedAt: time.Now()})
	if !kept.Retained || kept.Controllable || len(kept.Runs) != 2 {
		t.Fatalf("observation not retained: %+v", kept)
	}
	if other := running.Next(LiveSubagents{SessionID: "other"}); other.Retained || other.SessionID != "other" {
		t.Fatal("another session kept this session's observation")
	}
	if next := kept.Next(LiveSubagents{SessionID: "s", ExecutionID: "a3"}); next.Retained || next.ExecutionID != "a3" {
		t.Fatal("a new owner did not replace the retained observation")
	}
	if next := kept.Next(LiveSubagents{SessionID: "s", ExecutionID: "a2", NativeSessionID: "fallback"}); next.Retained || len(next.Runs) != 0 {
		t.Fatal("a replacement native owner kept the previous owner's children")
	}
	blocks := []Block{{ID: "u", Kind: BlockKindUser, TurnID: "t2"}, agentBlock("a2", "t2", "spawn", "task", "completed", BlockStatusCompleted, "c-1")}
	panel := ProjectSubagents(blocks, kept, nil)
	if len(panel.Runs) != 1 {
		t.Fatalf("retained observation added rows without blocks: %+v", panel.Runs)
	}
	row := panel.Runs[0]
	if row.State != SubagentCompleted || row.CanStop || row.Live || row.Tokens() != 15 || row.Activity != "" {
		t.Fatalf("retained row: %+v", row)
	}
	if elapsed, ok := row.Elapsed(time.Now()); !ok || elapsed != 30*time.Second {
		t.Fatal("retained elapsed must end at the last observation", elapsed)
	}
}
