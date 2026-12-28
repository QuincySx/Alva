//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/egoist/mygo/ui"
)

// The fixture uses the repository's real references, paging and detail reads.
// Substitute only the displayed commit times to avoid a nine-second sleep.
type waterfallAuditClock struct {
	engine.Inspector
	at map[uint64]time.Time
}

func (w waterfallAuditClock) Page(ctx context.Context, scope engine.InspectionScope, query engine.InspectionQuery) (engine.InspectionPage, error) {
	page, err := w.Inspector.Page(ctx, scope, query)
	for i, entry := range page.Entries {
		if at, ok := w.at[entry.Sequence]; ok {
			page.Entries[i].Time = at
		}
	}
	return page, err
}

func TestWorkspaceTraceWaterfallAudit(t *testing.T) {
	gate := &gatedTraceInspector{}
	seed := newTraceSeedWith(t, gate)
	if err := seed.service.Store.RenameSession(t.Context(), seed.session.ID, "并发保存冲突排查"); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 28, 10, 24, 0, 0, time.Local)
	at := func(ms int) time.Time { return base.Add(time.Duration(ms) * time.Millisecond) }
	times := make(map[uint64]time.Time)
	commit := func(ms int, record abi.SessionRecord) *engine.Reference {
		r := seed.append(t, record)[0]
		times[r.Sequence] = at(ms)
		return traceRef(seed.native, r)
	}
	type tool struct {
		name, args, result string
		start, end         int
		display            engine.ToolDisplay
		failed             bool
	}
	turn := func(id, question, answer string, start, planned, finish int, calls ...tool) {
		t.Helper()
		claim, err := seed.service.Store.BeginTurn(t.Context(), seed.session.ID, question)
		if err != nil {
			t.Fatal(err)
		}
		record := func(ev engine.Event) { seed.record(t, claim.Attempt.ID, ev) }
		record(engine.Event{Kind: engine.SessionStarted, SessionID: seed.native})
		commit(start, abi.SessionRecord{Kind: abi.RecordConversation, Message: traceMessage(wire.RoleUser, question)})
		model := func(request string, from, to int, reply string) {
			commit(from, abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: request}})
			if reply != "" {
				ref := commit(to-20, abi.SessionRecord{Kind: abi.RecordConversation, Message: traceMessage(wire.RoleAssistant, reply)})
				record(engine.Event{Kind: engine.Message, ID: request, Text: reply, Reference: ref})
			}
			commit(to, abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: request, Status: abi.OutcomeSucceeded, Usage: &wire.Usage{InputTokens: 1384, OutputTokens: 96}}})
		}
		model(id+"-plan", start+100, planned, "")
		// Queue the concurrent pair in reverse. The table must sort by the
		// measured start time without changing the inspector's record order.
		for i := len(calls) - 1; i >= 0; i-- {
			call := calls[i]
			args := json.RawMessage(call.args)
			ref := commit(planned+30, abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: id, Call: wire.ToolCall{ID: call.name, Name: call.name, Arguments: args}}})
			record(engine.Event{Kind: engine.ToolStart, ID: call.name, Name: call.name, Input: args, Display: &call.display, Reference: ref})
		}
		last := planned
		for _, call := range calls {
			last = max(last, call.end)
			status := abi.OutcomeSucceeded
			if call.failed {
				status = abi.OutcomeFailed
				code := 1
				call.display.ExitCode = &code
			}
			ref := commit(call.end, abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{
				RunID: id, CallID: call.name, Status: status, StartedAt: at(call.start), EndedAt: at(call.end),
				Result: wire.ToolResult{CallID: call.name, IsError: call.failed, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: call.result}}},
			}})
			record(engine.Event{Kind: engine.ToolEnd, ID: call.name, Name: call.name, Text: call.result, IsError: call.failed, Display: &call.display, Reference: ref})
		}
		model(id+"-reply", last+100, finish, answer)
		record(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded})
		if err := seed.service.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
			t.Fatal(err)
		}
	}
	turn("inspect", "两台设备同时保存同一条笔记时，旧内容为什么会覆盖新内容？", "写入前只检查了笔记 ID，没核对版本号。两个设备都读到第 7 版时，后一次保存会覆盖先写入的内容。", 0, 1280, 3650,
		tool{"read_file", `{"path":"internal/sync/store.go"}`, "func SaveNote(id string, body string) error", 1400, 2100, engine.ToolDisplay{Kind: engine.ToolRead, Path: "internal/sync/store.go"}, false},
		tool{"grep", `{"query":"SaveNote","path":"internal/sync"}`, "store.go:28   store_test.go:48", 1540, 2620, engine.ToolDisplay{Kind: engine.ToolSearch, Path: "internal/sync", Query: "SaveNote"}, false},
	)
	const cmd = "go test ./internal/sync -run TestConcurrentEdits"
	turn("verify", "跑一下并发写入测试，看看能不能复现。", "复现了。第二次保存应该返回版本冲突，实际返回了 nil。失败断言在 store_test.go 第 48 行。", 4200, 5300, 9000,
		tool{"go_test", `{"command":"` + cmd + `"}`, "--- FAIL: TestConcurrentEdits (0.01s)\n    store_test.go:48: expected conflict, got nil", 5400, 7650, engine.ToolDisplay{Kind: engine.ToolCommand, Command: cmd}, true},
	)
	gate.Inspector = waterfallAuditClock{Inspector: gate.Inspector, at: times}
	p, tester := seed.page(t)
	openTraceView(t, tester, p)
	steps := p.trace.steps
	if len(steps) != 9 || steps[0].Turn != 1 || steps[8].Turn != 2 || !steps[2].End.After(steps[3].Start) || steps[7].Status != "failed" || steps[8].End.Sub(steps[0].Start) != 9*time.Second {
		t.Fatalf("unexpected timing or call pairing: %+v", steps)
	}
	if steps[2].Name != "read_file" || steps[3].Name != "grep" || steps[2].First <= steps[3].First || steps[2].End.Sub(steps[3].Start) != 560*time.Millisecond {
		t.Fatal("timeline lost parallel execution order")
	}
	bars := p.trace.waterfall.Bars
	if len(bars) != len(steps) || bars[2].X0 >= bars[3].X0 || bars[2].X1 <= bars[3].X0 || bars[7].X0 != 0.6 || bars[7].X1 != 0.85 {
		t.Fatalf("wrong shared time scale: %+v", bars)
	}
	capture := func(panelWidth int, suffix string) {
		tester.SetSize(840+panelWidth, 880)
		p.workspaceResourceSession().view.Width = float32(panelWidth)
		tester.Move(2, 2)
		for _, dark := range []bool{false, true} {
			tester.SetDark(dark)
			tester.Frame()
			tester.Frame()
			panel, ok := tester.Find("Resource workspace")
			if !ok || panel.W != float32(panelWidth) {
				t.Fatalf("wanted %dpx trace panel, got %+v", panelWidth, panel)
			}
			if list, ok := tester.Find("Trace step list"); !ok || list.H <= 0 {
				t.Fatal("no visible trace list", list)
			}
			mode := "light"
			if dark {
				mode = "dark"
			}
			saveChatScreenshot(t, tester, fmt.Sprintf("waterfall-%d-%s-%s.png", panelWidth, suffix, mode))
		}
	}
	if p.trace.selected != "" {
		t.Fatal("fresh trace already has a selection")
	}
	capture(420, "steps")
	capture(800, "steps")
	// The waterfall itself is a hit target, not only the name column.
	bar, ok := tester.Find("Trace waterfall " + steps[7].ID)
	if !ok || bar.W < 180 {
		t.Fatalf("missing waterfall bar or insufficient space: %+v", bar)
	}
	if !tester.HasText("4.5 s") || !tester.HasText("700 ms") {
		t.Fatal("missing ruler or tool timing", tester.Texts())
	}
	tester.ClickAt(bar.X+bar.W*0.7, bar.Y+bar.H/2)
	settleTrace(t, tester, p)
	if p.trace.selected != steps[7].ID || !strings.Contains(p.trace.detail.Result, "expected conflict") {
		t.Fatal("failed command did not open its retained result")
	}
	capture(800, "failure")
	capture(420, "failure")
	connectionClick(t, tester, "时间轴")
	capture(420, "timeline")
	capture(800, "timeline")
}

func TestWorkspaceTraceParallelTimeline(t *testing.T) {
	seed := newTraceSeed(t)
	seed.turn(t, 2, "", false)
	p, tester := seed.page(t)
	openTraceView(t, tester, p)
	connectionClick(t, tester, "时间轴")
	var tools []product.TraceBar
	for _, bar := range p.trace.layout.Bars {
		if bar.Lane == product.TraceLaneTool {
			tools = append(tools, bar)
		}
	}
	if len(tools) != 2 || tools[0].X0 != tools[1].X0 || tools[0].X1 != tools[1].X1 {
		t.Fatalf("need two simultaneous tools, got %v", tools)
	}
	for i, bar := range tools {
		area, ok := tester.Find("Trace timeline")
		if !ok {
			t.Fatal("missing timeline")
		}
		want := p.trace.steps[bar.Step].ID
		tester.ClickAt(area.X+(bar.X0+bar.X1)*area.W/2, area.Y+area.H*(2.25+float32(i)*0.5)/3)
		settleTrace(t, tester, p)
		if p.trace.selected != want {
			t.Fatalf("parallel tool %d: selected %q, want %q", i, p.trace.selected, want)
		}
	}
}

func TestTraceTrackHitBounds(t *testing.T) {
	const lane = product.TraceLaneTool
	bars := []product.TraceBar{
		{Lane: lane, X0: 0, X1: 0.4},
		{Lane: lane, X0: 0.1, X1: 0.5},
		{Lane: lane, X0: 0.2, X1: 0.6},
		{Lane: lane, X0: 0.3, X1: 0.7},
		{Lane: lane, X0: 0.4, X1: 0.6},
		{Lane: lane, X0: 1, X1: 1},
	}
	tracks := packTraceTracks(bars)
	r := ui.Rect{W: 800, H: 90}
	if tracks.count[lane] != 3 || tracks.row[4] != 0 {
		t.Fatal("did not reuse the finished track", tracks)
	}
	for _, check := range []struct {
		x, y           float32
		selected, want int
	}{
		{280, 85, -1, 2}, {280, 85, 2, 3}, {280, 85, 3, 2},
		{799, 65, -1, 5}, {780, 65, -1, -1}, {280, 45, -1, -1},
	} {
		if got := tracks.hit(bars, r, check.x, check.y, check.selected); got != check.want {
			t.Fatalf("hit %+v got %d", check, got)
		}
	}
}
