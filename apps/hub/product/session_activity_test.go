package product

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func completeActivityTurn(t *testing.T, f *runtimeFixture, claim hub.Claim, native string, events ...engine.Event) {
	t.Helper()
	ctx := t.Context()
	for _, event := range append(append([]engine.Event{{Kind: engine.SessionStarted, SessionID: native}}, events...),
		engine.Event{Kind: engine.Completed, SessionID: native, Outcome: engine.Succeeded, NativeTurn: "native-" + claim.Turn.ID}) {
		if err := f.store.Record(ctx, claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.store.FinishTurn(ctx, claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
}

func activityChild(t *testing.T, f *runtimeFixture, session string, parent storage.Session, child, task string) (storage.Session, uint64) {
	return activityChildWithStop(t, f, session, parent, child, task, false)
}

func activityChildWithStop(t *testing.T, f *runtimeFixture, session string, parent storage.Session, child, task string, stopped bool) (storage.Session, uint64) {
	t.Helper()
	ctx := t.Context()
	input, _ := json.Marshal(map[string]string{"task": task})
	intent := abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "agent-run",
		Call: wire.ToolCall{ID: "spawn", Name: "agent", Arguments: input}}})
	records, err := parent.AppendRecords(ctx, []abi.SessionRecord{intent})
	if err != nil {
		t.Fatal(err)
	}
	creation, err := f.s.Repository.CreateChild(ctx, session, parent.ID(), child, "agent-run", "spawn", child+"-scope")
	if err != nil {
		t.Fatal(err)
	}
	state := abi.OutcomeSucceeded
	if stopped {
		state = abi.OutcomeFailed
		for _, status := range []string{"cancelled", "closed"} {
			payload, _ := json.Marshal(map[string]string{"status": status})
			if _, err := creation.Session.AppendRecords(ctx, []abi.SessionRecord{
				{Kind: abi.RecordExtension, Namespace: "alva.agent", Type: "child_lifecycle", SchemaVersion: 1, Payload: payload},
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	outcome := abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "agent-run", CallID: "spawn",
		Status: state, Result: wire.ToolResult{CallID: "spawn", IsError: stopped}}})
	if _, err = parent.AppendRecords(ctx, []abi.SessionRecord{outcome}); err != nil {
		t.Fatal(err)
	}
	return creation.Session, records[0].Sequence
}

func TestSessionActivityOwnsEarlierVersionsAndCompletedChildrenProcesses(t *testing.T) {
	t.Parallel()
	f := newRuntimeFixture(t)
	ctx := t.Context()
	c, err := f.s.Create(ctx, "selected activity", "")
	if err != nil {
		t.Fatal(err)
	}
	root, err := f.s.Repository.Create(ctx, c.ID, "activity-original-root", "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.store.BeginTurn(ctx, c.ID, "first turn")
	if err != nil {
		t.Fatal(err)
	}
	completeActivityTurn(t, f, first, root.ID())
	second, err := f.store.BeginTurn(ctx, c.ID, "spawn earlier")
	if err != nil {
		t.Fatal(err)
	}
	child, intent := activityChild(t, f, c.ID, root, "activity-child", "Earlier child")
	grandchild, _ := activityChildWithStop(t, f, c.ID, child, "activity-grandchild", "Nested child", true)
	completeActivityTurn(t, f, second, root.ID(),
		engine.Event{Kind: engine.ToolStart, ID: "spawn", Reference: &engine.Reference{SessionID: root.ID(), Sequence: intent},
			Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, Task: "Earlier child"}},
		engine.Event{Kind: engine.ToolEnd, ID: "spawn", Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, ChildSessionID: child.ID(), Status: "completed"}})
	startShellJobOn(t, f.s, c, root)
	startShellJobOn(t, f.s, c, grandchild)

	// Select an edited version that does not show the second Turn or its
	// original branch in the ordinary transcript/Detail.
	edited, err := f.store.BeginComposerTurn(ctx, c.ID, "", hub.ComposerTurnInput{Prompt: "edited", UserText: "edited", Line: &hub.LineFork{TurnID: second.Turn.ID}})
	if err != nil {
		t.Fatal(err)
	}
	editedRoot, err := f.s.Repository.Create(ctx, c.ID, "activity-edited-root", "")
	if err != nil {
		t.Fatal(err)
	}
	completeActivityTurn(t, f, edited, editedRoot.ID())
	startShellJobMode(t, f.s, c, editedRoot, false)
	if jobs := f.s.Shells.List(c.ID, editedRoot.ID()); len(jobs) != 1 || jobs[0].Background {
		t.Fatalf("fixture did not record its foreground command: %+v", jobs)
	}
	nativeOnly, _ := activityChild(t, f, c.ID, editedRoot, "activity-native-only", "Child only in native facts")
	if edited.Branch.ID == second.Branch.ID {
		t.Fatal("fixture must change version branches")
	}

	other, err := f.s.Create(ctx, "unrelated same workspace", c.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	foreign := startShellJob(t, f.s, other)
	view, err := f.s.SessionActivity(ctx, c.ID)
	if err != nil || view.Root != nil || !view.AgentsReported || !view.ProcessesReported || len(view.Agents) != 3 || len(view.Processes) != 2 {
		t.Fatalf("session activity: %+v (%v)", view, err)
	}
	byChild := make(map[string]Subagent)
	for _, agent := range view.Agents {
		byChild[agent.ChildSessionID] = agent
	}
	direct, nested := byChild[child.ID()], byChild[grandchild.ID()]
	for native, depth := range map[string]int{child.ID(): 1, grandchild.ID(): 2, nativeOnly.ID(): 1} {
		row := byChild[native]
		target, ok := row.ActivityTarget()
		if !ok || target.SessionID != c.ID || target.BranchID != row.BranchID || len(target.Path) != depth || target.Turn != row.TurnSequence {
			t.Fatalf("no exact child target for %s: %+v", native, target)
		}
		chunk, err := NewTraceService(f.store, f.s).Tail(ctx, target)
		if err != nil || chunk.NativeID != native {
			t.Fatalf("wrong branch or nested trace for %s: %s %v", native, chunk.NativeID, err)
		}
		if _, err := NewSubagentTranscriptService(f.s).Tail(ctx, target); err != nil {
			t.Fatalf("child conversation not available: %v", err)
		}
		target.SessionID = other.ID
		if _, err := NewSubagentTranscriptService(f.s).Tail(ctx, target); err == nil {
			t.Fatal("child resolved against foreign session")
		}
		target.SessionID = c.ID
		target.Path[0].LinkSequence = 0
		if _, err := NewSubagentTranscriptService(f.s).Tail(ctx, target); err == nil {
			t.Fatal("modified ancestor was accepted")
		}
		if original, _ := row.ActivityTarget(); original.Path[0].LinkSequence == 0 {
			t.Fatal("activity target shared mutable path with its reader")
		}
	}
	if _, ok := (Subagent{BranchID: c.ActiveBranchID, ChildSessionID: "named-only", ChildLink: 3}).ActivityTarget(); ok {
		t.Fatal("unverified display gained an inspection path")
	}
	if direct.ChildSessionID != child.ID() || direct.ParentNativeID != root.ID() || direct.State != SubagentCompleted ||
		nested.ParentNativeID != child.ID() || nested.ChildSessionID != grandchild.ID() || nested.State != SubagentStopped || nested.Task != "Nested child" ||
		nested.TurnSequence != second.Turn.Sequence || nested.BranchID != second.Branch.ID || nested.Key == direct.Key {
		t.Fatalf("historical child identities: %+v", view.Agents)
	}
	if agent := byChild[nativeOnly.ID()]; agent.State != SubagentCompleted || agent.ParentNativeID != editedRoot.ID() ||
		agent.BranchID != edited.Branch.ID || agent.TurnSequence != 0 || agent.TurnID != "" {
		t.Fatalf("native-only link must not invent a Hub Turn: %+v", agent)
	}
	f.s.WorkspaceViews, err = NewWorkspaceViewsService(f.store)
	if err != nil {
		t.Fatal(err)
	}
	defer f.s.WorkspaceViews.Close(ctx)
	for _, process := range view.Processes {
		if process.NativeSessionID == foreign || process.BranchID != second.Branch.ID || !shellJobRunning(process.Job.Status.Task.Status) || !process.Job.Background {
			t.Fatalf("foreign, stale or foreground process: %+v", process)
		}
		if process.NativeSessionID == grandchild.ID() && (process.ChildSessionID != grandchild.ID() || process.ChildTask != "Nested child") {
			t.Fatalf("nested process without native origin: %+v", process)
		}
		if process.NativeSessionID == root.ID() && process.ChildSessionID != "" {
			t.Fatalf("root owner misclassified: %+v", process)
		}
		tab, ok := process.OutputTab()
		if !ok || (tab.ChildPath[1] != 0) != (process.NativeSessionID == grandchild.ID()) {
			t.Fatalf("missing or incorrect process path: %+v", tab)
		}
		tab.ID = "activity"
		page, err := f.s.WorkspaceResource(ctx, c.ID, tab)
		if err != nil || page.Command == nil || !page.Command.Owned || page.Command.JobID != process.Job.Status.Task.ID {
			t.Fatalf("wrong live owner for older version: %+v, %v", page.Command, err)
		}
		if _, err := f.s.WorkspaceResource(ctx, other.ID, tab); err == nil {
			t.Fatal("foreign process owner was accepted")
		}
		wrong := tab
		wrong.BranchID = edited.Branch.ID
		if _, err := f.s.WorkspaceResource(ctx, c.ID, wrong); err == nil {
			t.Fatal("old process resolved to another version")
		}
		if tab.ChildPath[1] != 0 {
			for _, change := range []func(*hub.WorkspaceTab){
				func(tab *hub.WorkspaceTab) { tab.ChildPath[1]++ },
				func(tab *hub.WorkspaceTab) { tab.ChildPath[0] = 0 },
				func(tab *hub.WorkspaceTab) { tab.ChildPath = [8]uint64{} },
				func(tab *hub.WorkspaceTab) { tab.Cursor = 1 },
				func(tab *hub.WorkspaceTab) { tab.Kind = "files" },
			} {
				bad := tab
				change(&bad)
				if _, err := f.s.WorkspaceResource(ctx, c.ID, bad); err == nil {
					t.Fatalf("modified process path was accepted %+v", bad)
				}
			}
		}
	}
	otherView, err := f.s.SessionActivity(ctx, other.ID)
	if err != nil || len(otherView.Agents) != 0 || len(otherView.Processes) != 1 || otherView.Processes[0].NativeSessionID != foreign {
		t.Fatalf("foreign view: %+v (%v)", otherView, err)
	}
}

func TestSessionActivityPagesAgentFactsAndShowsLiveRoot(t *testing.T) {
	t.Parallel()
	f := newRuntimeFixture(t)
	ctx := t.Context()
	external, err := f.s.Create(ctx, "external older turns", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.Switch(ctx, external.ID, f.codexT, "external route"); err != nil {
		t.Fatal(err)
	}
	for turn := range 2 {
		claim, err := f.store.BeginTurn(ctx, external.ID, "older activity")
		if err != nil {
			t.Fatal(err)
		}
		var events []engine.Event
		for i := range 70 {
			call := fmt.Sprintf("same-call-%d", i)
			child := fmt.Sprintf("child-%d-%d", turn, i)
			status := "completed"
			if i == 0 {
				status = "failed"
			}
			events = append(events,
				engine.Event{Kind: engine.ToolStart, ID: call, Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, DetachedChild: true, Task: "External child"}},
				engine.Event{Kind: engine.ToolEnd, ID: call, IsError: i == 0, Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, DetachedChild: true, ChildSessionID: child, Status: status}})
		}
		completeActivityTurn(t, f, claim, "external-original", events...)
	}
	view, err := f.s.SessionActivity(ctx, external.ID)
	if err != nil || len(view.Agents) != 140 || view.AgentsReported || view.ProcessesReported || view.Agents[0].Key == view.Agents[70].Key ||
		view.Agents[0].TurnSequence >= view.Agents[70].TurnSequence || view.Agents[0].State != SubagentFailed || view.Agents[1].State != SubagentCompleted {
		t.Fatalf("history coverage=%t, rows=%d, error=%v", view.AgentsReported, len(view.Agents), err)
	}
	active, execution, native := f.start(t, f.alva, "active task", nil)
	rootView, err := f.s.SessionActivity(ctx, active.ID)
	if err != nil || rootView.Root == nil || rootView.Root.ExecutionID != execution || rootView.Root.NativeSessionID != native ||
		rootView.Root.Title != "active task" || rootView.Root.TurnSequence != 1 || len(rootView.Agents) != 0 {
		t.Fatalf("root activity: %+v (%v)", rootView, err)
	}
}

func TestSessionActivityUpdatesKnownDetachedChildrenWithoutCreatingRows(t *testing.T) {
	t.Parallel()
	f := newRuntimeFixture(t)
	ctx := t.Context()
	session, err := f.s.Create(ctx, "Codex receipts", "")
	if err != nil {
		t.Fatal(err)
	}
	target := f.codexT
	target.EngineID = "thread-runtime"
	if _, err = f.store.Switch(ctx, session.ID, target, "external route"); err != nil {
		t.Fatal(err)
	}
	claim, err := f.store.BeginTurn(ctx, session.ID, "delegate")
	if err != nil {
		t.Fatal(err)
	}
	completeActivityTurn(t, f, claim, "codex-root",
		engine.Event{Kind: engine.ToolStart, ID: "spawn-first", Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, DetachedChild: true, Task: "first"}},
		engine.Event{Kind: engine.ToolEnd, ID: "spawn-first", Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, DetachedChild: true, ChildSessionID: "first", Status: "running"}},
		engine.Event{Kind: engine.ToolEnd, ID: "spawn-second", Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, DetachedChild: true, ChildSessionID: "second", Status: "running"}},
		engine.Event{Kind: engine.ToolEnd, ID: "spawn-unconfirmed", Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, DetachedChild: true, Task: "Unconfirmed spawn"}},
		engine.Event{Kind: engine.ToolEnd, ID: "wait", Display: &engine.ToolDisplay{Kind: engine.ToolOther, ChildUpdates: []engine.ChildStatusUpdate{
			{SessionID: "first", State: engine.ChildCompleted}, {SessionID: "second", State: engine.ChildFailed}, {SessionID: "unrelated", State: engine.ChildCompleted},
		}}},
		engine.Event{Kind: engine.ToolEnd, ID: "close", Display: &engine.ToolDisplay{Kind: engine.ToolOther, ChildUpdates: []engine.ChildStatusUpdate{
			{SessionID: "second", State: engine.ChildCancelled},
		}}})
	view, err := f.s.SessionActivity(ctx, session.ID)
	if err != nil || len(view.Agents) != 3 || view.Agents[0].ChildSessionID != "first" || view.Agents[0].State != SubagentCompleted ||
		view.Agents[1].ChildSessionID != "second" || view.Agents[1].State != SubagentStopped || view.Agents[2].ChildSessionID != "" || view.Agents[2].State != "" {
		t.Fatalf("incoherent Codex agent facts: %+v (%v)", view, err)
	}
}
