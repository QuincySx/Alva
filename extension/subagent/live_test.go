// INPUT: context, encoding/json, errors, sync, testing, time, kernel/abi and llm/wire.
// OUTPUT: Live child snapshots (tool, usage, outcome, bounded reply draft) and per-child StopChild cancel+join regressions.
// POS: [L4 extension] Proves StopChild ends only the named child, waits for its cleanup and hands the parent a recoverable stopped receipt.
package subagent

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func waitChildren(t *testing.T, p *Plugin, ready func([]ChildStatus) bool) []ChildStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if children := p.Children(); ready(children) {
			return children
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("children never became ready: %+v", p.Children())
	return nil
}

func TestStopChildCancelsOnlyThatChildAndJoinsItsCleanup(t *testing.T) {
	release := make(chan struct{})
	var closedMu sync.Mutex
	closed := map[string]bool{}
	p, _, execution := setup(t, func(ctx context.Context, input []wire.Message, emit func(abi.Event) error) error {
		task := input[0].Content[0].Text
		if err := emit(abi.Event{Kind: abi.EventUsage, Usage: &wire.Usage{InputTokens: 100, OutputTokens: 7}}); err != nil {
			return err
		}
		if err := emit(abi.Event{Kind: abi.EventToolStarted, ToolCall: &wire.ToolCall{ID: "t-" + task, Name: "search_" + task}}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return nil
		}
	}, nil)
	// Each child records its own cleanup; StopChild must return only after it.
	factory := p.config.Factory
	p.config.Factory = ChildFactoryFunc(func(ctx context.Context, request ChildRequest) (Child, error) {
		child, err := factory.Prepare(ctx, request)
		id := request.Scope.SessionID()
		child.Close = func(context.Context) error {
			time.Sleep(20 * time.Millisecond)
			closedMu.Lock()
			closed[id] = true
			closedMu.Unlock()
			return nil
		}
		return child, err
	})
	type outcome struct {
		result wire.ToolResult
		err    error
	}
	results := map[string]chan outcome{"a": make(chan outcome, 1), "b": make(chan outcome, 1)}
	for _, name := range []string{"a", "b"} {
		run := execution
		run.CallID = "call-" + name
		go func() {
			result, err := p.Tool().Execute(context.Background(), run, wire.ToolCall{ID: run.CallID, Name: "agent", Arguments: json.RawMessage(`{"task":"` + name + `"}`)})
			results[name] <- outcome{result, err}
		}()
	}
	children := waitChildren(t, p, func(c []ChildStatus) bool {
		return len(c) == 2 && c[0].Tool != "" && c[1].Tool != ""
	})
	byCall := map[string]ChildStatus{}
	for _, child := range children {
		byCall[child.CallID] = child
		if child.State != ChildRunning || child.SessionID == "" || child.LinkSequence != 1 || child.InputTokens != 100 || child.OutputTokens != 7 || child.StartedAt.IsZero() || !child.EndedAt.IsZero() {
			t.Fatalf("live child status: %+v", child)
		}
	}
	a, b := byCall["call-a"], byCall["call-b"]
	if a.Task != "a" || a.Tool != "search_a" || b.Tool != "search_b" {
		t.Fatalf("task/tool not observed: %+v %+v", a, b)
	}
	if err := p.StopChild(context.Background(), a.SessionID); err != nil {
		t.Fatal(err)
	}
	closedMu.Lock()
	cleaned := closed[a.SessionID]
	closedMu.Unlock()
	if !cleaned {
		t.Fatal("StopChild returned before the child's cleanup ran")
	}
	var stoppedA outcome
	select {
	case stoppedA = <-results["a"]:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("StopChild returned before the parent received the child's result")
	}
	if stoppedA.err != nil || !stoppedA.result.IsError {
		t.Fatalf("stopped child must be a recoverable error result for the parent: %+v %v", stoppedA.result, stoppedA.err)
	}
	var receipt map[string]any
	if err := json.Unmarshal([]byte(stoppedA.result.Content[0].Text), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt["outcome"] != "cancelled" || receipt["stopped"] != true || receipt["failure"] == "" {
		t.Fatalf("stopped receipt: %v", receipt)
	}
	select {
	case got := <-results["b"]:
		t.Fatal("stopping one child ended its sibling", got)
	default:
	}
	for _, child := range p.Children() {
		switch child.CallID {
		case "call-a":
			if child.State != ChildCancelled || !child.Stopped || child.EndedAt.IsZero() || child.Tool != "" {
				t.Fatalf("stopped child status: %+v", child)
			}
		case "call-b":
			if child.State != ChildRunning || child.Stopped {
				t.Fatalf("sibling status changed: %+v", child)
			}
		}
	}
	if err := p.StopChild(context.Background(), a.SessionID); !errors.Is(err, ErrChildNotRunning) {
		t.Fatal("stopping an ended child again", err)
	}
	if err := p.StopChild(context.Background(), "unknown"); !errors.Is(err, ErrChildNotRunning) {
		t.Fatal("stopping an unknown child", err)
	}
	close(release)
	finished := <-results["b"]
	if finished.err != nil || finished.result.IsError {
		t.Fatalf("sibling did not complete: %+v %v", finished.result, finished.err)
	}
	for _, child := range p.Children() {
		if child.CallID == "call-b" && (child.State != ChildCompleted || child.Stopped) {
			t.Fatalf("sibling final status: %+v", child)
		}
	}
}

func TestStopChildWaitIsBoundedByItsContext(t *testing.T) {
	release := make(chan struct{})
	p, _, execution := setup(t, func(ctx context.Context, _ []wire.Message, _ func(abi.Event) error) error {
		<-ctx.Done()
		<-release // the child takes its time to finish after the stop
		return ctx.Err()
	}, nil)
	done := make(chan error, 1)
	go func() {
		_, err := execute(t, p, execution, `{"task":"slow"}`)
		done <- err
	}()
	children := waitChildren(t, p, func(c []ChildStatus) bool { return len(c) == 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := p.StopChild(ctx, children[0].SessionID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("a bounded wait must report its own deadline", err)
	}
	if p.Children()[0].State != ChildRunning {
		t.Fatal("child reported ended before it actually exited")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if child := p.Children()[0]; child.State != ChildCancelled || !child.Stopped {
		t.Fatalf("child after exit: %+v", child)
	}
}

func TestObserveChildKeepsOnlyTheUncommittedReplyDraft(t *testing.T) {
	p := &Plugin{}
	child := p.trackChild("child", "call", "task", 3, func(error) {})
	p.observeChild(child, abi.Event{Kind: abi.EventTextDelta, Text: "Hel"})
	p.observeChild(child, abi.Event{Kind: abi.EventTextDelta, Text: "lo"})
	if got := p.Children()[0]; got.Reply != "Hello" || got.ReplyAfter != 0 {
		t.Fatalf("draft: %+v", got)
	}
	p.observeChild(child, abi.Event{Kind: abi.EventMessageCommitted, Record: &abi.RecordReference{SessionID: "child", Sequence: 9}})
	if got := p.Children()[0]; got.Reply != "" || got.ReplyAfter != 9 {
		t.Fatalf("committed reply kept its draft: %+v", got)
	}
	for range 40 {
		p.observeChild(child, abi.Event{Kind: abi.EventTextDelta, Text: string(make([]byte, 1024))})
	}
	if got := p.Children()[0]; len(got.Reply) != liveReplyBytes {
		t.Fatalf("draft not bounded: %d bytes", len(got.Reply))
	}
	p.endChild(child, "completed", false)
	if got := p.Children()[0]; got.Reply != "" || got.ReplyAfter != 9 || got.State != ChildCompleted {
		t.Fatalf("ended child kept a draft: %+v", got)
	}
}
