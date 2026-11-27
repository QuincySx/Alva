// INPUT: Instrumented Hub history, native child inspector and shell owner backed by real product and native repositories.
// OUTPUT: Incremental session observation, retry and late-fact regressions with measured read ranges.
// POS: [L7 Hub product test] Checks that polling refreshes activity without re-reading settled facts.
package product

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/engine/alva"
	"github.com/QuincySx/Alva/platform/storage"
)

type activityHistoryProbe struct {
	ServiceStore
	hub.SessionActivityStore
	cursors []uint64
	records int
	fail    bool
}

func (p *activityHistoryProbe) SessionAgentEvents(ctx context.Context, id string, after uint64, limit int) ([]hub.SessionAgentEvent, error) {
	p.cursors = append(p.cursors, after)
	rows, err := p.SessionActivityStore.SessionAgentEvents(ctx, id, after, limit)
	p.records += len(rows)
	if p.fail {
		return rows, errors.New("activity history unavailable")
	}
	return rows, err
}

func TestSessionActivityObservationKeepsHistoryCursorAcrossVersionAndRetry(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := t.Context()
	c, err := f.s.Create(ctx, "observed history", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.Switch(ctx, c.ID, f.codexT, "external"); err != nil {
		t.Fatal(err)
	}
	original, err := f.store.BeginTurn(ctx, c.ID, "original turn")
	if err != nil {
		t.Fatal(err)
	}
	var events []engine.Event
	for i := range 140 {
		events = append(events, engine.Event{Kind: engine.ToolEnd, ID: fmt.Sprintf("call-%d", i),
			Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, ChildSessionID: fmt.Sprintf("child-%d", i), Status: "completed"}})
	}
	completeActivityTurn(t, f, original, "history-root", events...)
	probe := &activityHistoryProbe{ServiceStore: f.store, SessionActivityStore: f.store}
	f.s.Store = probe
	read := f.s.ObserveSessionActivity(c.ID)

	initial, err := read(ctx)
	if err != nil || len(initial.Agents) != 140 || len(probe.cursors) != 2 || probe.cursors[0] != 0 || probe.records != 141 {
		t.Fatalf("cold activity rows=%d, reads=%v records=%d: %v", len(initial.Agents), probe.cursors, probe.records, err)
	}
	probe.cursors, probe.records = nil, 0
	steady, err := read(ctx)
	if err != nil || len(steady.Agents) != 140 || len(probe.cursors) != 1 || probe.cursors[0] == 0 || probe.records != 0 {
		t.Fatalf("steady activity rows=%d, reads=%v records=%d: %v", len(steady.Agents), probe.cursors, probe.records, err)
	}
	cursor := probe.cursors[0]

	edited, err := f.store.BeginComposerTurn(ctx, c.ID, "", hub.ComposerTurnInput{Prompt: "edited", UserText: "edited", Line: &hub.LineFork{TurnID: original.Turn.ID}})
	if err != nil {
		t.Fatal(err)
	}
	completeActivityTurn(t, f, edited, "edited-root", engine.Event{Kind: engine.ToolEnd, ID: "call-0",
		Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, ChildSessionID: "child-0", Status: "failed"}})
	probe.cursors, probe.fail = nil, true
	failed, err := read(ctx)
	if err != nil || failed.AgentProblem == "" || len(failed.Agents) != 140 {
		t.Fatalf("failed read discarded verified history or consumed the failed page: rows=%d problem=%q err=%v", len(failed.Agents), failed.AgentProblem, err)
	}
	probe.fail, probe.records = false, 0
	recovered, err := read(ctx)
	if err != nil || recovered.AgentProblem != "" || recovered.AgentsReported || len(probe.cursors) != 2 ||
		probe.cursors[0] != cursor || probe.cursors[1] != cursor || probe.records != 2 || len(recovered.Agents) != 141 {
		t.Fatalf("recovered activity rows=%d, reads=%v records=%d problem=%q: %v", len(recovered.Agents), probe.cursors, probe.records, recovered.AgentProblem, err)
	}
	last := recovered.Agents[140]
	if last.BranchID != edited.Branch.ID || last.ParentNativeID != "edited-root" || last.State != SubagentFailed ||
		recovered.Agents[0].BranchID != original.Branch.ID || recovered.Agents[0].ParentNativeID != "history-root" {
		t.Fatalf("edited version changed its own or the previous version's ownership: old=%+v new=%+v", recovered.Agents[0], last)
	}
}

func TestSessionActivityObservationUsesLateCommittedAttemptBinding(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := t.Context()
	c, err := f.s.Create(ctx, "late binding", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.Switch(ctx, c.ID, f.codexT, "external"); err != nil {
		t.Fatal(err)
	}
	claim, err := f.store.BeginTurn(ctx, c.ID, "spawn before native announcement")
	if err != nil {
		t.Fatal(err)
	}
	tool := engine.Event{Kind: engine.ToolEnd, ID: "call",
		Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, ChildSessionID: "child", Status: "completed"}}
	if err := f.store.Record(ctx, claim.Attempt.ID, tool, false); err != nil {
		t.Fatal(err)
	}
	probe := &activityHistoryProbe{ServiceStore: f.store, SessionActivityStore: f.store}
	f.s.Store = probe
	read := f.s.ObserveSessionActivity(c.ID)
	unbound, err := read(ctx)
	if err != nil || len(unbound.Agents) != 1 || unbound.Agents[0].ParentNativeID != "" {
		t.Fatalf("before the native binding: %+v %v", unbound, err)
	}
	if err := f.store.Record(ctx, claim.Attempt.ID, engine.Event{Kind: engine.SessionStarted, SessionID: "actual-native"}, false); err != nil {
		t.Fatal(err)
	}
	probe.cursors, probe.fail = nil, true
	if failed, err := read(ctx); err != nil || failed.AgentProblem == "" || len(failed.Agents) != 1 || failed.Agents[0].ParentNativeID != "" {
		t.Fatalf("failed rebinding must retain the last verified view: %+v %v", failed, err)
	}
	probe.fail = false
	rebound, err := read(ctx)
	if err != nil || rebound.AgentProblem != "" || len(rebound.Agents) != 1 || rebound.Agents[0].ParentNativeID != "actual-native" {
		t.Fatalf("after the native binding: %+v %v", rebound, err)
	}
	if _, err = read(ctx); err != nil || len(probe.cursors) != 3 || probe.cursors[0] != 0 || probe.cursors[1] != 0 || probe.cursors[2] == 0 {
		t.Fatalf("rebinding and one retry should be the only cold reads: %v %v", probe.cursors, err)
	}
}

type activityFactProbe struct {
	engine.ChildFactInspector
	cursors map[string][]uint64
	facts   int
}

func (p *activityFactProbe) ChildFacts(ctx context.Context, scope engine.InspectionScope, after uint64, limit int) ([]engine.ChildFact, error) {
	p.cursors[scope.NativeID] = append(p.cursors[scope.NativeID], after)
	facts, err := p.ChildFactInspector.ChildFacts(ctx, scope, after, limit)
	p.facts += len(facts)
	return facts, err
}

type activityRepositoryProbe struct {
	storage.Repository
	binds int
}

func (p *activityRepositoryProbe) ParentLink(ctx context.Context, owner, child string) (storage.ChildLink, error) {
	p.binds++
	return p.Repository.ParentLink(ctx, owner, child)
}

func TestSessionActivityObservationReusesSettledLinksAndDiscoversLateDescendants(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := t.Context()
	c, err := f.s.Create(ctx, "observed native activity", "")
	if err != nil {
		t.Fatal(err)
	}
	root, err := f.s.Repository.Create(ctx, c.ID, "observed-root", "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.store.BeginTurn(ctx, c.ID, "spawn")
	if err != nil {
		t.Fatal(err)
	}
	child, intent := activityChild(t, f, c.ID, root, "observed-child", "Child")
	grandchild, _ := activityChild(t, f, c.ID, child, "observed-grandchild", "Grandchild")
	completeActivityTurn(t, f, first, root.ID(),
		engine.Event{Kind: engine.ToolStart, ID: "spawn", Reference: &engine.Reference{SessionID: root.ID(), Sequence: intent},
			Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, Task: "Child"}},
		engine.Event{Kind: engine.ToolEnd, ID: "spawn", Display: &engine.ToolDisplay{Kind: engine.ToolSubagent, ChildSessionID: child.ID(), Status: "completed"}})

	inspector, err := alva.NewRepositoryInspector(f.s.Repository)
	if err != nil {
		t.Fatal(err)
	}
	facts := &activityFactProbe{ChildFactInspector: inspector, cursors: make(map[string][]uint64)}
	descriptor := engine.DescribeRuntime(f.alva)
	// Descriptor.Inspector carries the shared inspection operations as well
	// as this optional child activity port.
	descriptor.Inspector = activityInspectionProbe{Inspector: inspector, ChildFactInspector: facts}
	runtime := hub.New(f.store)
	t.Cleanup(func() { _ = runtime.Close(context.Background()) })
	if err := runtime.RegisterDescriptor("alva", descriptor); err != nil {
		t.Fatal(err)
	}
	binds := &activityRepositoryProbe{Repository: f.s.Repository}
	f.s.Runtime, f.s.Repository = runtime, binds
	read := f.s.ObserveSessionActivity(c.ID)

	cold, err := read(ctx)
	if err != nil || len(cold.Agents) != 2 || !cold.AgentsReported || facts.facts != 2 || binds.binds != 0 {
		t.Fatalf("cold native activity rows=%d, facts=%d binds=%d: %+v %v", len(cold.Agents), facts.facts, binds.binds, cold.AgentProblem, err)
	}
	facts.facts, binds.binds = 0, 0
	facts.cursors = make(map[string][]uint64)
	startShellJobOn(t, f.s, c, grandchild)
	steady, err := read(ctx)
	cursor := facts.cursors[child.ID()]
	if err != nil || facts.facts != 0 || binds.binds != 0 || len(cursor) != 1 || cursor[0] == 0 || len(steady.Processes) != 1 {
		t.Fatalf("steady native activity cursors=%v facts=%d binds=%d processes=%d: %v", facts.cursors, facts.facts, binds.binds, len(steady.Processes), err)
	}

	late, _ := activityChild(t, f, c.ID, grandchild, "observed-late-child", "Late descendant")
	startShellJobOn(t, f.s, c, late)
	updated, err := read(ctx)
	if err != nil || !updated.AgentsReported || facts.facts != 1 || binds.binds != 0 || len(updated.Agents) != 3 || len(updated.Processes) != 2 {
		t.Fatalf("late descendant not picked up once: facts=%d binds=%d rows=%d processes=%d %q: %v",
			facts.facts, binds.binds, len(updated.Agents), len(updated.Processes), updated.AgentProblem, err)
	}
	if got := updated.Agents[2]; got.ChildSessionID != late.ID() || got.ParentNativeID != grandchild.ID() || got.State != SubagentCompleted {
		t.Fatalf("late descendant: %+v", got)
	}
}

type activityInspectionProbe struct {
	engine.Inspector
	engine.ChildFactInspector
}

type activityChildFactsFunc func(context.Context, engine.InspectionScope, uint64, int) ([]engine.ChildFact, error)

func (f activityChildFactsFunc) ChildFacts(ctx context.Context, scope engine.InspectionScope, after uint64, limit int) ([]engine.ChildFact, error) {
	return f(ctx, scope, after, limit)
}

func TestSessionActivityObservationRefreshesUnsettledNativeFact(t *testing.T) {
	fact := engine.ChildFact{Child: engine.InspectionChild{ParentID: "parent", ChildID: "child",
		Link: engine.InspectionRecordReference{SessionID: "parent", RecordID: "link", Sequence: 5}},
		Intent: 4, CallID: "spawn", State: engine.ChildRunning}
	var reads []uint64
	fail := false
	inspector := activityChildFactsFunc(func(_ context.Context, scope engine.InspectionScope, after uint64, _ int) ([]engine.ChildFact, error) {
		if scope.OwnerID != "owner" || scope.NativeID != "parent" {
			t.Fatalf("bad scope: %+v", scope)
		}
		reads = append(reads, after)
		if after >= fact.Child.Link.Sequence {
			return nil, nil
		}
		if fail {
			return []engine.ChildFact{fact}, errors.New("unavailable")
		}
		return []engine.ChildFact{fact}, nil
	})
	var cache sessionActivityNative
	read := func() (engine.ChildFact, error) {
		poll := sessionActivityChildRead{cache: &cache, owner: "owner", inspector: inspector}
		state, err := poll.facts(t.Context(), "parent")
		if len(state.facts) != 1 {
			t.Fatalf("facts: %+v", state.facts)
		}
		return state.facts[0], err
	}
	if got, err := read(); err != nil || got.State != engine.ChildRunning || got.Settled {
		t.Fatalf("initial state: %+v %v", got, err)
	}
	fact.State, fact.Settled, fail = engine.ChildCancelled, true, true
	if got, err := read(); err == nil || got.State != engine.ChildRunning || got.Settled {
		t.Fatalf("failed refresh incorrectly replaced known state: %+v %v", got, err)
	}
	fail = false
	if got, err := read(); err != nil || got.State != engine.ChildCancelled || !got.Settled {
		t.Fatalf("late outcome was not read on retry: %+v %v", got, err)
	}
	if got, err := read(); err != nil || !got.Settled || !slices.Equal(reads, []uint64{0, 4, 5, 4, 5, 5}) {
		t.Fatalf("settled fact should stop being re-read: %+v %v %v", got, reads, err)
	}
}

func TestSessionActivityObservationAlwaysRefreshesLiveOwner(t *testing.T) {
	f := newRuntimeFixture(t)
	c, execution, native := f.start(t, f.codex, "live activity", &f.codexT)
	read := f.s.ObserveSessionActivity(c.ID)
	before, err := read(t.Context())
	if err != nil || before.Root == nil || before.Root.ExecutionID != execution || len(before.Agents) != 0 {
		t.Fatalf("initial live observation: %+v %v", before, err)
	}
	f.codex.mu.Lock()
	f.codex.children[native] = []engine.ChildRun{{CallID: "live-call", SessionID: "live-child", Task: "Work", State: engine.ChildRunning, StartedAt: time.Now()}}
	f.codex.mu.Unlock()
	during, err := read(t.Context())
	if err != nil || len(during.Agents) != 1 || !during.Agents[0].Live || during.Agents[0].State != SubagentRunning {
		t.Fatalf("updated live observation: %+v %v", during, err)
	}
	f.codex.mu.Lock()
	f.codex.children[native][0].State, f.codex.children[native][0].EndedAt = engine.ChildCompleted, time.Now()
	f.codex.mu.Unlock()
	after, err := read(t.Context())
	if err != nil || len(after.Agents) != 1 || after.Agents[0].State != SubagentCompleted || during.Agents[0].State != SubagentRunning {
		t.Fatalf("live completion or snapshot isolation: %+v %v", after, err)
	}
}
