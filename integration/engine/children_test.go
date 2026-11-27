// INPUT: strings, testing, time
// OUTPUT: ChildRun validation and BoundChildRuns clipping (task, activity, reply draft)/dropping/newest-window regressions
// POS: [L4.5 engine contract test] Live sub-agent snapshots stay bounded and never carry an invented or inconsistent run
package engine

import (
	"strings"
	"testing"
	"time"
)

func TestChildRunValidationAndBounds(t *testing.T) {
	now := time.Now()
	running := ChildRun{SessionID: "child-1", CallID: "call-1", Task: "find", State: ChildRunning, StartedAt: now}
	if err := running.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]ChildRun{
		"unknown state":       {SessionID: "child", CallID: "call", State: "paused", StartedAt: now},
		"no session":          {CallID: "call", State: ChildRunning, StartedAt: now},
		"no call":             {SessionID: "child", State: ChildRunning, StartedAt: now},
		"no start":            {SessionID: "child", CallID: "call", State: ChildRunning},
		"running with an end": {SessionID: "child", CallID: "call", State: ChildRunning, StartedAt: now, EndedAt: now},
		"ended without end":   {SessionID: "child", CallID: "call", State: ChildCompleted, StartedAt: now},
		"stopped not cancel":  {SessionID: "child", CallID: "call", State: ChildFailed, StartedAt: now, EndedAt: now, Stopped: true},
		"long task":           {SessionID: "child", CallID: "call", Task: strings.Repeat("x", 513), State: ChildRunning, StartedAt: now},
		"long reply":          {SessionID: "child", CallID: "call", Reply: strings.Repeat("x", MaxChildReplyBytes+1), State: ChildRunning, StartedAt: now},
	} {
		if run.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	long := running
	long.Task, long.Activity, long.Reply = strings.Repeat("任", 400), strings.Repeat("x", 300)+"\x00", strings.Repeat("字", 6000)
	invalid := running
	invalid.SessionID = ""
	bounded := BoundChildRuns([]ChildRun{long, invalid})
	if len(bounded) != 1 || len(bounded[0].Task) > 512 || len(bounded[0].Activity) > 128 || len(bounded[0].Reply) > MaxChildReplyBytes || len(bounded[0].Reply) < MaxChildReplyBytes-3 || bounded[0].Validate() != nil {
		t.Fatalf("bounded runs: %+v", bounded)
	}
	many := make([]ChildRun, 40)
	for i := range many {
		many[i] = running
		many[i].CallID = "call-" + strings.Repeat("x", i)
	}
	if kept := BoundChildRuns(many); len(kept) != MaxChildRuns || kept[0].CallID != many[40-MaxChildRuns].CallID {
		t.Fatalf("kept %d runs starting at %q", len(kept), kept[0].CallID)
	}
}
