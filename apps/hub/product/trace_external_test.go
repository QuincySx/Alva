package product

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestExternalTraceAllLocalEngines(t *testing.T) {
	for _, spec := range hub.BuiltinEngineSpecs() {
		t.Run(spec.ID, func(t *testing.T) {
			ctx := t.Context()
			f := newTraceFixture(t)
			route := f.s.DefaultTarget
			route.EngineID = spec.ID
			branch, err := f.s.Store.Switch(ctx, f.session.ID, route, "external")
			if err != nil {
				t.Fatal(err)
			}
			target := TraceTarget{SessionID: f.session.ID, BranchID: branch.ID}
			start, err := f.s.Store.BeginTurn(ctx, f.session.ID, "verify workflow")
			if err != nil {
				t.Fatal(err)
			}
			add := func(e engine.Event) { f.record(t, start.Attempt.ID, e) }
			add(engine.Event{Kind: engine.SessionStarted, SessionID: "external-1"})
			add(engine.Event{Kind: engine.ToolStart, Name: "go test", ID: "a", Input: []byte(`{"key":42}`)})
			add(engine.Event{Kind: engine.ToolStart, Name: "ls", ID: "b"})
			w := NewTraceWindow(0)
			tail, err := f.s.Traces.Tail(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			w.Reset(tail)
			if w.Unsupported() || len(stepsOf(w, TraceStepTool)) != 2 || !stepsOf(w, TraceStepTool)[0].Open {
				t.Fatal("missing in-flight tools", w.Steps())
			}
			add(engine.Event{Kind: engine.ToolEnd, Name: "ls", ID: "b", Text: "ok"})
			add(engine.Event{Kind: engine.ToolEnd, Name: "go test", ID: "a", Text: "expected conflict", IsError: true})
			add(engine.Event{Kind: engine.Message, Text: "结果"})
			add(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, Usage: &engine.Usage{InputTokens: 42, OutputTokens: 3}})
			if err := f.s.Store.FinishTurn(ctx, start.Turn.ID, engine.Succeeded); err != nil {
				t.Fatal(err)
			}
			more, err := f.s.Traces.Newer(ctx, target, w.Cursor())
			if err != nil {
				t.Fatal(err)
			}
			w.ApplyNewer(more)
			tools := stepsOf(w, TraceStepTool)
			if len(tools) != 2 || tools[0].Status != "failed" || tools[0].Open || tools[0].Turn != 1 || tools[1].Status != "succeeded" || !tools[0].Approximate {
				t.Fatal(tools)
			}
			d, err := f.s.Traces.Detail(ctx, target, tools[0])
			if err != nil || d.Result != "expected conflict" || d.Arguments != `{"key":42}` {
				t.Fatal(d, err)
			}
			hit, err := f.s.Traces.Search(ctx, target, "expected conflict", 0, 0)
			if err != nil || len(hit.Hits) != 1 || hit.Hits[0].Sequence != tools[0].Last {
				t.Fatal(hit, err)
			}
			around, err := f.s.Traces.Around(ctx, target, tools[0].Last, TraceHint{})
			if err != nil {
				t.Fatal(err)
			}
			w.Reset(around)
			if step, ok := w.StepAt(tools[0].Last); !ok || step.ID != tools[0].ID {
				t.Fatal(step)
			}
			raw, err := f.s.Traces.Raw(ctx, target, tools[0].Records[1].URI, 0)
			if err != nil || !strings.Contains(raw.Text, "expected conflict") {
				t.Fatal(raw, err)
			}
			executions := stepsOf(w, TraceStepExecutor)
			if len(executions) != 1 || executions[0].Open || executions[0].Status != "succeeded" || len(stepsOf(w, TraceStepInput)) != 1 || len(stepsOf(w, TraceStepEvent)) != 1 || len(stepsOf(w, TraceStepModel)) != 0 {
				t.Fatal(w.Steps())
			}
			detail, err := f.s.Traces.Detail(ctx, target, executions[0])
			if err != nil || detail.Usage == nil || detail.Usage.InputTokens != 42 || detail.Usage.OutputTokens != 3 {
				t.Fatal(detail, err)
			}
			if route.EngineID == "codex" {
				route.EngineID = "claude"
			} else {
				route.EngineID = "codex"
			}
			b, err := f.s.Store.Switch(ctx, f.session.ID, route, "different external branch")
			if err != nil {
				t.Fatal(err)
			}
			target.BranchID = b.ID
			if _, err := f.s.Traces.Raw(ctx, target, tools[0].Records[1].URI, 0); err == nil {
				t.Fatal("cross-branch record")
			}
			if x, err := f.s.Traces.Tail(ctx, target); err != nil || len(x.entries) != 0 {
				t.Fatal("cross-branch leak", err)
			}
			target.BranchID = "missing"
			if _, err := f.s.Traces.Tail(ctx, target); !errors.Is(err, hub.ErrNotFound) {
				t.Fatal(err)
			}
		})
	}
}

func TestExternalTracePagingAndInterruptedTool(t *testing.T) {
	ctx := t.Context()
	f := newTraceFixture(t)
	route := f.s.DefaultTarget
	route.EngineID = "codex"
	branch, err := f.s.Store.Switch(ctx, f.session.ID, route, "external")
	if err != nil {
		t.Fatal(err)
	}
	target := TraceTarget{SessionID: f.session.ID, BranchID: branch.ID}
	start, err := f.s.Store.BeginTurn(ctx, f.session.ID, "page")
	if err != nil {
		t.Fatal(err)
	}
	add := func(e engine.Event) { f.record(t, start.Attempt.ID, e) }
	add(engine.Event{Kind: engine.SessionStarted, SessionID: "page"})
	add(engine.Event{Kind: engine.ReasoningDelta, Text: "hidden"})
	add(engine.Event{Kind: engine.ToolStart, ID: "a", Name: "commandExecution", Display: &engine.ToolDisplay{Kind: engine.ToolCommand, Command: "go test ./..."}})
	for i := 0; i < externalPageSize; i++ {
		add(engine.Event{Kind: engine.Message, Text: "reply"})
	}
	add(engine.Event{Kind: engine.Message, Text: strings.Repeat("汉", 2400) + "needle"})
	page, err := f.s.Traces.Search(ctx, target, "needle", 0, 0)
	if err != nil || len(page.Hits) != 0 || !page.HasMore {
		t.Fatal(page, err)
	}
	add(engine.Event{Kind: engine.Message, Text: "needle later"})
	add(engine.Event{Kind: engine.Completed, Outcome: engine.Interrupted})
	for page.HasMore {
		prev := page
		page, err = f.s.Traces.Search(ctx, target, "needle", prev.Next, prev.HighWater)
		if err != nil || page.Next <= prev.Next || page.HighWater != prev.HighWater {
			t.Fatal(page, err)
		}
	}
	if len(page.Hits) != 1 || page.Hits[0].Sequence != page.HighWater {
		t.Fatal(page)
	}
	w := NewTraceWindow(0)
	tail, err := f.s.Traces.Tail(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	w.Reset(tail)
	if !w.MoreBefore() || len(w.Steps()) != externalPageSize {
		t.Fatal(w.Cursor())
	}
	older, err := f.s.Traces.Older(ctx, target, w.Cursor())
	if err != nil {
		t.Fatal(err)
	}
	w.ApplyOlder(older)
	if w.MoreBefore() || len(w.Steps()) != externalPageSize+5 {
		t.Fatal(w.Cursor(), len(w.Steps()))
	}
	tool := stepsOf(w, TraceStepTool)[0]
	if tool.Open || tool.Status != "interrupted" || tool.Name != "go test ./..." || tool.Duration() != 0 {
		t.Fatal(tool)
	}
	if _, err := f.s.Traces.Around(ctx, target, tool.First-1, TraceHint{}); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("reasoning exposed", err)
	}
	step, _ := w.StepAt(page.Hits[0].Sequence)
	var raw strings.Builder
	for off := int64(0); ; {
		p, err := f.s.Traces.Raw(ctx, target, step.Records[0].URI, off)
		if err != nil || p.NextOffset <= off || len(p.Text) > 2048 || !utf8.ValidString(p.Text) {
			t.Fatal(err)
		}
		raw.WriteString(p.Text)
		if !p.Truncated {
			break
		}
		off = p.NextOffset
	}
	if !strings.Contains(raw.String(), strings.Repeat("汉", 2400)+"needle") {
		t.Fatal("incomplete raw pages")
	}
}
