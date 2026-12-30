//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/engine/alva"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// fixedHistory serves fixture entries through the product TranscriptService, so
// tests reach the window the same way a reopened page does.
type fixedHistory []hub.HistoryEntry

func (h fixedHistory) History(_ context.Context, _ string, after uint64, limit int) ([]hub.HistoryEntry, error) {
	var page []hub.HistoryEntry
	for _, entry := range h {
		if entry.Sequence > after && len(page) < limit {
			page = append(page, entry)
		}
	}
	return page, nil
}

func (h fixedHistory) HistoryBefore(_ context.Context, _ string, before uint64, limit int) ([]hub.HistoryEntry, error) {
	var page []hub.HistoryEntry
	for i := len(h) - 1; i >= 0 && len(page) < limit; i-- {
		if before == 0 || h[i].Sequence < before {
			page = append([]hub.HistoryEntry{h[i]}, page...)
		}
	}
	return page, nil
}

func replaceTranscript(t *testing.T, p *NativePage, entries ...hub.HistoryEntry) {
	t.Helper()
	chunk, err := (&product.TranscriptService{Store: fixedHistory(entries)}).Tail(t.Context(), p.selected)
	if err != nil {
		t.Fatal(err)
	}
	p.transcript.Reset(chunk)
	p.projectTranscript()
}

func appendTranscript(t *testing.T, p *NativePage, entries ...hub.HistoryEntry) {
	t.Helper()
	chunk, err := (&product.TranscriptService{Store: fixedHistory(entries)}).Newer(t.Context(), p.selected, p.transcript.Last())
	if err != nil {
		t.Fatal(err)
	}
	p.transcript.ApplyNewer(chunk)
	p.projectTranscript()
}

func transcriptFixtureHistory(session, native string, reference *engine.Reference, failed bool) []hub.HistoryEntry {
	return []hub.HistoryEntry{
		{Sequence: 1, SessionID: session, TurnID: "turn", Input: "User paragraph"},
		{Sequence: 2, SessionID: session, AttemptID: "attempt", Event: engine.Event{Kind: engine.ToolEnd, SessionID: native, ID: "tool", Name: "demo_echo", Text: "Original result summary", Reference: reference, IsError: failed}},
		{Sequence: 3, SessionID: session, AttemptID: "attempt", Event: engine.Event{Kind: engine.Message, ID: "reply", Text: "Assistant paragraph"}},
	}
}

type transcriptColdRuntime struct{ engine.Runtime }

func (transcriptColdRuntime) Capabilities() engine.Capabilities { return engine.Capabilities{} }
func (transcriptColdRuntime) Execute(context.Context, engine.Request, func(engine.Event) error) error {
	panic("transcript observation must not execute")
}

type transcriptInspector struct {
	engine.Inspector
	pages, reads atomic.Int32
	failReads    atomic.Int32 // reads that fail before reaching the store
	entered      chan struct{}
	release      <-chan struct{}
	readEntered  chan struct{}
	readRelease  <-chan struct{}
}

func (i *transcriptInspector) Page(ctx context.Context, scope engine.InspectionScope, query engine.InspectionQuery) (engine.InspectionPage, error) {
	i.pages.Add(1)
	if i.entered != nil {
		i.entered <- struct{}{}
		select {
		case <-i.release:
		case <-ctx.Done():
			return engine.InspectionPage{}, ctx.Err()
		}
	}
	return i.Inspector.Page(ctx, scope, query)
}

func (i *transcriptInspector) Read(ctx context.Context, scope engine.InspectionScope, uri string, offset int64) (engine.InspectionText, error) {
	i.reads.Add(1)
	if i.failReads.Load() > 0 {
		i.failReads.Add(-1)
		return engine.InspectionText{}, errors.New("fixture read failure")
	}
	if i.readEntered != nil {
		i.readEntered <- struct{}{}
		select {
		case <-i.readRelease:
		case <-ctx.Done():
			return engine.InspectionText{}, ctx.Err()
		}
	}
	return i.Inspector.Read(ctx, scope, uri, offset)
}

func transcriptPageFixture(t *testing.T, failed, noReference bool) (*NativePage, *transcriptInspector, engine.Reference) {
	t.Helper()
	s, _ := fixture(t)
	session, err := s.Create(t.Context(), "Transcript", "")
	if err != nil {
		t.Fatal(err)
	}
	native := "native-transcript"
	log, err := s.Repository.Create(t.Context(), session.ID, native, "")
	if err != nil {
		t.Fatal(err)
	}
	user := wire.TextMessage(wire.RoleUser, "User paragraph")
	plan := wire.TextMessage(wire.RoleAssistant, "Calling the echo tool")
	status := abi.OutcomeSucceeded
	if failed {
		status = abi.OutcomeFailed
	}
	var records []abi.SessionRecord
	for _, batch := range [][]abi.SessionRecord{
		{{Kind: abi.RecordConversation, Message: &user}, {Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "request"}}},
		{{Kind: abi.RecordConversation, Message: &plan}, {Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: "request", Status: abi.OutcomeSucceeded}},
			{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run", Call: wire.ToolCall{ID: "tool", Name: "demo_echo", Arguments: json.RawMessage(`{"text":"echo"}`)}}}},
		{{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run", CallID: "tool", Status: status, Result: wire.ToolResult{CallID: "tool", IsError: failed, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "exact retained original tool result"}}}}}},
	} {
		for i := range batch {
			batch[i] = abi.BuiltinRecord(batch[i])
		}
		committed, err := log.AppendRecords(t.Context(), batch)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, committed...)
	}
	records = records[len(records)-1:]
	if err = s.Store.BindNative(t.Context(), session.ID, session.ActiveBranchID, native); err != nil {
		t.Fatal(err)
	}
	nativeInspector, err := alva.NewRepositoryInspector(s.Repository)
	if err != nil {
		t.Fatal(err)
	}
	inspector := &transcriptInspector{Inspector: nativeInspector}
	if err = s.Runtime.RegisterDescriptor("alva", engine.Descriptor{Runtime: transcriptColdRuntime{}, Inspector: inspector, Config: engine.ConfigSurface{ProviderProtocol: "native"}}); err != nil {
		t.Fatal(err)
	}
	enableTraceResources(t, s)
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.selected = session.ID
	p.detail, err = s.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The injected history is a finished Turn; a created session has no outcome
	// of its own until one runs (hub.NotStarted), so mirror the finished state.
	p.detail.Session.Status = engine.Succeeded
	reference := engine.Reference{SessionID: native, RecordID: records[0].ID, Sequence: records[0].Sequence}
	var ref *engine.Reference
	if !noReference {
		ref = &reference
	}
	replaceTranscript(t, p, transcriptFixtureHistory(session.ID, native, ref, failed)...)
	p.applyDetail()
	return p, inspector, reference
}

func transcriptPreferences(t *testing.T, p *NativePage) *product.PreferencesService {
	t.Helper()
	store, ok := p.Service.Store.(hub.PreferencesStore)
	if !ok {
		t.Fatal("fixture has no preference store")
	}
	preferences, err := product.NewPreferencesService(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	p.Service.Preferences = preferences
	t.Cleanup(func() { _ = preferences.Close(context.Background()) })
	return preferences
}

// The resource composition fixture reads these committed records through the
// same selectSession/history path as a reopened product session. No runtime runs.
func seedWorkspaceResourceConversation(t *testing.T, app *bootstrap.Application, session hub.Session) {
	t.Helper()
	claim, err := app.Service.Store.BeginTurn(t.Context(), session.ID, "把模型连接和伙伴群聊的流程整理成一份可实现的方案。")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{
		{Kind: engine.SessionStarted, SessionID: "native-workspace-render-fixture"},
		{Kind: engine.Message, ID: "reply", Text: "模型连接、伙伴协作和执行反馈已分好结构，正在补充交互细节。"},
		{Kind: engine.Completed, Outcome: engine.Succeeded},
	} {
		if err := app.Service.Store.Record(t.Context(), claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Service.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
}

// settleTrace waits for the trace page and the selected step's detail.
func settleTrace(t *testing.T, tester *ui.Tester, p *NativePage) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if p.resources.pending == nil && !p.trace.loading && !p.trace.detailBusy && !p.trace.rawBusy && !p.trace.searchBusy {
			tester.Frame()
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("trace view did not settle")
}

func TestWorkspaceTranscriptToolOpensItsTraceStep(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "completed", true: "failed"}[failed], func(t *testing.T) {
			p, inspector, reference := transcriptPageFixture(t, failed, false)
			tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
			if inspector.pages.Load() != 0 || inspector.reads.Load() != 0 || tester.HasText("Original result summary") || strings.Contains(strings.Join(tester.Texts(), "\n"), "Reference:") {
				t.Fatal("collapsed tool read or dumped original evidence", tester.Texts())
			}
			activity, ok := tester.Find("Tool activity attempt/tool")
			if !ok || math.Abs(float64(activity.H-24)) > .01 || activity.W > 960 {
				t.Fatal("tool disclosure lost compact reading geometry", activity)
			}
			for _, label := range []string{"Tool activity icon attempt/tool", "Tool disclosure icon attempt/tool"} {
				icon, ok := tester.Find(label)
				if !ok || math.Abs(float64(icon.W-14)) > .001 || math.Abs(float64(icon.H-14)) > .001 {
					t.Fatal("tool icon does not use compact fourteen pixel geometry", label, icon)
				}
			}
			connectionClick(t, tester, "Tool activity attempt/tool")
			if !tester.HasText("Original result summary") || inspector.pages.Load() != 0 || inspector.reads.Load() != 0 {
				t.Fatal("disclosure lost original summary or read without the record action")
			}
			connectionClick(t, tester, "Inspect tool result attempt/tool")
			settleTrace(t, tester, p)
			step, selected := p.traceSelectedStep()
			want := "succeeded"
			if failed {
				want = "failed"
			}
			if !p.trace.active || p.problem != "" || p.trace.problem != "" || !selected || step.ID != "tool/run/tool" || step.Last != reference.Sequence || step.Status != want {
				t.Fatal("tool block did not switch to the trace and select its step", p.trace.active, p.problem, p.trace.problem, step)
			}
			if p.trace.target.BranchID != p.detail.Session.ActiveBranchID || p.trace.detail.Result != "exact retained original tool result" || inspector.pages.Load() == 0 || inspector.reads.Load() == 0 {
				t.Fatal("trace step detail did not read the tool's own records", p.trace.target, p.trace.detail, inspector.pages.Load(), inspector.reads.Load())
			}
			if !tester.HasText("第 ? 轮 · 窗口内第 3 步") && !tester.HasText("第 ? 轮") || !tester.HasText("调用 demo_echo") {
				t.Fatal("trace view did not render the selected step", tester.Texts())
			}
			// 「完整输出」 lands on the step's preview: the retained result itself.
			if p.trace.tab != "preview" || !tester.HasText("exact retained original tool result") {
				t.Fatal("full output did not open the call's result", p.trace.tab, tester.Texts())
			}
			if p.Service.Runtime.HasActive() || p.transcriptRows[1].Text != "Original result summary" {
				t.Fatal("inspection executed or replaced retained evidence")
			}
		})
	}
}

func TestWorkspaceTranscriptNoReferenceAndStaleBindings(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, true, true)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Tool activity attempt/tool")
	if !tester.HasText("Original result summary") {
		t.Fatal("failure without a reference lost its inspectable summary")
	}
	oldBinding, oldTool := p.transcriptBinding(), p.transcriptTools["attempt/tool"]
	p.generation++
	p.inspectTranscriptTool(oldBinding, "attempt/tool", oldTool)
	tester.Frame()
	// A generation change (Send/Stop) keeps the block's disclosure, but an
	// action captured under the old generation starts no read.
	if p.trace.active || inspector.pages.Load() != 0 || inspector.reads.Load() != 0 || !tester.HasText("Original result summary") {
		t.Fatal("stale observation started a read or a generation change dropped the disclosure")
	}
	connectionClick(t, tester, "Inspect tool result attempt/tool")
	settleTrace(t, tester, p)
	if !p.trace.active || p.trace.window == nil || p.trace.selected != "" || inspector.pages.Load() == 0 || inspector.reads.Load() != 0 || p.transcriptRows[1].Status != view.Failed {
		t.Fatal("missing-reference fallback fabricated a selection or body, or hid failure", p.trace.active, p.trace.selected, inspector.pages.Load(), inspector.reads.Load())
	}
	pages := inspector.pages.Load()
	connectionClick(t, tester, "Collapse resource workspace")
	entries := transcriptFixtureHistory(oldBinding.session, "native-transcript", nil, true)
	for _, change := range []func(){
		func() { p.generation++ },
		func() { p.selected = "other-session" },
		func() { p.detail.Session.ActiveBranchID = "other-branch" },
		func() { replaceTranscript(t, p) },
	} {
		p.selected, p.detail.Session.ActiveBranchID = oldBinding.session, oldBinding.branch
		replaceTranscript(t, p, entries...)
		binding := p.transcriptBinding()
		change()
		p.inspectTranscriptTool(binding, "attempt/tool", oldTool)
	}
	if p.trace.active || inspector.pages.Load() != pages || inspector.reads.Load() != 0 {
		t.Fatal("stale session, branch or removed row targeted a later view")
	}
}

func TestWorkspaceTranscriptUnsettledToolTracesOriginalOwnerAfterBranchSwitch(t *testing.T) {
	for _, source := range []string{"event", "start-reference"} {
		t.Run(source, func(t *testing.T) {
			p, inspector, reference := transcriptPageFixture(t, true, true)
			originalBranch := p.detail.Session.ActiveBranchID
			target := p.Service.DefaultTarget
			target.EngineID = "other-engine" // a branch belongs to one engine
			branch, err := p.Service.Store.Switch(t.Context(), p.selected, target, "next branch after cancelled tool")
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Service.Store.BindNative(t.Context(), p.selected, branch.ID, "native-b"); err != nil {
				t.Fatal(err)
			}
			p.detail, err = p.Service.Store.Detail(t.Context(), p.selected)
			if err != nil {
				t.Fatal(err)
			}
			start := engine.Event{Kind: engine.ToolStart, ID: "tool", Name: "demo_echo"}
			if source == "event" {
				start.SessionID = reference.SessionID
			} else {
				start.Reference = &engine.Reference{SessionID: reference.SessionID, RecordID: "tool-start", Sequence: reference.Sequence}
			}
			replaceTranscript(t, p,
				hub.HistoryEntry{Sequence: 1, SessionID: p.selected, AttemptID: "attempt", Event: start},
				hub.HistoryEntry{Sequence: 2, SessionID: p.selected, AttemptID: "attempt", Event: engine.Event{Kind: engine.ToolEnd, ID: "tool", Text: "tool cancelled before settlement", IsError: true}},
			)
			p.applyDetail()
			tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
			connectionClick(t, tester, "Tool activity attempt/tool")
			connectionClick(t, tester, "Inspect tool result attempt/tool")
			settleTrace(t, tester, p)
			tool := p.transcriptTools["attempt/tool"]
			if p.detail.Session.ActiveBranchID != branch.ID || branch.ID == originalBranch || p.trace.target.BranchID != originalBranch || p.problem != "" || p.trace.problem != "" || p.trace.window == nil || p.trace.window.NativeID() != reference.SessionID {
				t.Fatal("unsettled tool trace followed the active branch instead of its native owner", p.problem, p.trace.problem, p.trace.target, p.detail.Session.ActiveBranchID)
			}
			if tool.hasRef || tool.reference != (engine.Reference{}) || p.trace.selected != "" || inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
				t.Fatal("missing result reference fabricated a selection, body read or execution instead of the original branch tail", tool, p.trace.selected, inspector.reads.Load())
			}
		})
	}
}

func TestWorkspaceTranscriptUnknownToolOwnerNeverGuessesActiveBranch(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, true, true)
	replaceTranscript(t, p, hub.HistoryEntry{Sequence: 1, SessionID: p.selected, AttemptID: "unknown-attempt", Event: engine.Event{Kind: engine.ToolEnd, ID: "tool", Name: "unavailable", Text: "failure without retained owner", IsError: true}})
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Tool activity unknown-attempt/tool")
	connectionClick(t, tester, "Inspect tool result unknown-attempt/tool")
	tester.Frame()
	if p.trace.active || p.problem == "" || p.trace.target.BranchID != "" || inspector.pages.Load() != 0 || inspector.reads.Load() != 0 {
		t.Fatal("unknown tool owner guessed the currently active branch", p.trace.active, p.problem, p.trace.target, inspector.pages.Load(), inspector.reads.Load())
	}
}

func TestWorkspaceTranscriptLateTraceJumpIsDroppedAndReloaded(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	inspector.entered = make(chan struct{}, 1)
	release := make(chan struct{})
	inspector.release = release
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Tool activity attempt/tool")
	connectionClick(t, tester, "Inspect tool result attempt/tool")
	select {
	case <-inspector.entered:
	case <-time.After(time.Second):
		t.Fatal("explicit trace action did not start its metadata read")
	}
	p.generation++
	p.problem = "replacement problem"
	inspector.entered = nil
	close(release)
	// The stale jump result is dropped, never applied: the trace reloads its
	// tail under the new generation and selects nothing.
	settleTrace(t, tester, p)
	if inspector.reads.Load() != 0 || p.trace.window == nil || p.trace.generation != p.generation || p.trace.selected != "" || p.trace.loading || p.problem != "replacement problem" {
		t.Fatal("late trace jump read, selected or filled a later observation", inspector.reads.Load(), p.trace.window != nil, p.trace.selected, p.problem)
	}
}

func TestWorkspaceTranscriptMissingReferenceClearsPreviouslySelectedStep(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Tool activity attempt/tool")
	connectionClick(t, tester, "Inspect tool result attempt/tool")
	settleTrace(t, tester, p)
	if p.trace.selected != "tool/run/tool" || p.trace.detail.Result != "exact retained original tool result" {
		t.Fatal("first tool did not select and read its actual step", p.trace.problem, p.trace.selected, p.trace.detail)
	}
	reads := inspector.reads.Load()
	connectionClick(t, tester, "Collapse resource workspace")
	appendTranscript(t, p, hub.HistoryEntry{Sequence: 4, SessionID: p.selected, AttemptID: "attempt", Event: engine.Event{Kind: engine.ToolEnd, SessionID: "native-transcript", ID: "without-ref", Name: "unavailable", Text: "Original failure without reference", IsError: true}})
	p.applyDetail()
	tester.Frame()
	connectionClick(t, tester, "Tool activity attempt/without-ref")
	connectionClick(t, tester, "Inspect tool result attempt/without-ref")
	settleTrace(t, tester, p)
	if !p.trace.active || p.trace.selected != "" || p.trace.detail.StepID != "" || inspector.reads.Load() != reads || tester.HasText("exact retained original tool result") {
		t.Fatal("missing-reference tool inherited the previous tool's selected step", p.trace.selected, p.trace.detail, inspector.reads.Load())
	}
}

func TestWorkspaceTranscriptLateDetailReadCannotRefillClearedSelection(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	inspector.readEntered = make(chan struct{}, 1)
	release := make(chan struct{})
	inspector.readRelease = release
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	connectionClick(t, tester, "Tool activity attempt/tool")
	connectionClick(t, tester, "Inspect tool result attempt/tool")
	deadline := time.Now().Add(time.Second)
	entered := false
	for !entered && time.Now().Before(deadline) {
		tester.Frame()
		select {
		case <-inspector.readEntered:
			entered = true
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if !entered {
		close(release)
		t.Fatal("explicit action never reached the owned detail read")
	}
	inspector.readEntered = nil
	p.clearTraceSelection()
	p.trace.problem = "replacement problem"
	close(release)
	settleTrace(t, tester, p)
	if p.trace.selected != "" || p.trace.detail.StepID != "" || p.trace.problem != "replacement problem" {
		t.Fatal("late detail read refilled a cleared or replaced step selection", p.trace.selected, p.trace.detail, p.trace.problem)
	}
}

func TestWorkspaceTranscriptCompanionReadingWidth(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	p.pane = "companions"
	tester := ui.NewTester(p.chat.BuildMessages, 1400, 960)
	history, visible := tester.Find("Message history")
	content, found := tester.Find("Message content attempt/reply")
	if !visible || !found || content.W != 760 || content.X != history.X+(history.W-content.W)/2 {
		t.Fatal("companion reply lost its centered reading column", history, content)
	}
}

func TestWorkspaceTranscriptCanonicalMessagesInBothAppearances(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, width := range []int{960, 1440} {
			t.Run(fmt.Sprintf("%t/%d", dark, width), func(t *testing.T) {
				p, _, _ := transcriptPageFixture(t, false, false)
				preferences := transcriptPreferences(t, p)
				size := 16
				if _, err := preferences.Update(t.Context(), hub.PreferenceUpdate{ExpectedRevision: preferences.Snapshot().Revision, FontSize: &size}); err != nil {
					t.Fatal(err)
				}
				tester := ui.NewTester(workspaceStaticView(p), width, 960)
				tester.SetDark(dark)
				find := func(label string) ui.Rect {
					t.Helper()
					r, ok := tester.Find(label)
					if !ok {
						t.Fatal("missing", label)
					}
					return r
				}
				near := func(a, b float32) {
					t.Helper()
					if math.Abs(float64(a-b)) > .02 {
						t.Fatal("geometry differs", a, b)
					}
				}
				paper, composer := find("Workspace main surface"), find("Task composer")
				turn, bubble, user := find("User turn turn/input"), find("User message turn/input"), find("User paragraph")
				assistant, content, tool := find("Assistant paragraph"), find("Message content attempt/reply"), find("Tool activity attempt/tool")
				w := min(paper.W-48, float32(820))
				left := paper.X + (paper.W-w)/2
				for _, r := range []ui.Rect{turn, content, composer} {
					near(r.X, left)
					near(r.W, w)
				}
				near(tool.X, left)
				if tool.W <= 0 || tool.W > w+.02 {
					t.Fatal("tool disclosure escaped reading column", tool, w)
				}
				near(bubble.X+bubble.W, turn.X+turn.W)
				near(user.X, bubble.X+13)
				near(user.Y, bubble.Y+7)
				near(bubble.H, user.H+14)
				if bubble.W >= 560 {
					t.Fatal("short bubble did not hug", bubble)
				}
				near(user.H, 16*1.62)
				near(assistant.H, 16*1.62)
				for _, label := range []string{"Message avatar attempt/reply", "Message header attempt/reply", "Message author attempt/reply", "Message model attempt/reply"} {
					if _, ok := tester.Find(label); ok {
						t.Fatal("repeated identity gutter", label)
					}
				}
				header, transcript, history := find("Workspace header"), find("Conversation transcript"), find("Message history")
				shortcuts := find("Workspace shortcuts")
				if shortcuts.Y < header.Y || shortcuts.Y+shortcuts.H > header.Y+header.H {
					t.Fatal("shortcuts should live inline inside the single workspace header", shortcuts, header)
				}
				near(transcript.Y, header.Y+header.H+workspaceHeaderGap)
				near(history.Y, transcript.Y+4)
				near(turn.Y, history.Y)
				near(turn.H, bubble.H)
				near(tool.Y, turn.Y+turn.H+10)
				near(content.Y, tool.Y+tool.H+10)
				region := find("Workspace composer region")
				near(region.Y, transcript.Y+transcript.H+12)
				near(composer.Y, region.Y)
				if _, shown := tester.Find("Composer status"); shown {
					t.Fatal("settled completion repeats above the next draft")
				}
				pl := theme.Light
				if dark {
					pl = theme.Dark
				}
				want := theme.UI(pl.Subtle).Mix(theme.UI(pl.Text), .034)
				got := tester.Image().RGBAAt(int(bubble.X+20), int(bubble.Y+3))
				if got.R != want.R || got.G != want.G || got.B != want.B {
					t.Fatal("subtle fill", got, want)
				}
				renderDensityReview(t, tester, fmt.Sprintf("chat-%t-%d.png", dark, width))
			})
		}
	}
}

func TestWorkspaceTranscriptSavedEngineIdentityNeverUsesComposerTarget(t *testing.T) {
	for _, target := range []hub.Target{
		{EngineID: "codex", ModelID: "engine-default", ProviderID: "engine-default", AccountSource: "fixture", BillingRoute: "fixture"},
		{EngineID: "pi", ModelID: "saved-pi-model", ProviderID: "saved-provider", AccountSource: "fixture", BillingRoute: "fixture"},
		{EngineID: "alva-saved", ModelID: "saved-alva-model", ProviderID: "saved-provider", AccountSource: "fixture", BillingRoute: "fixture"},
		{EngineID: strings.Repeat("engine", 25), ModelID: strings.Repeat("saved-model", 20), ProviderID: "saved-provider", AccountSource: "fixture", BillingRoute: "fixture"},
	} {
		t.Run(target.EngineID, func(t *testing.T) {
			p, inspector, _ := transcriptPageFixture(t, false, false)
			branch, err := p.Service.Store.Switch(t.Context(), p.selected, target, "saved reply fixture")
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Service.Store.BindNative(t.Context(), p.selected, branch.ID, "saved-native"); err != nil {
				t.Fatal(err)
			}
			if _, err := p.Service.Store.Switch(t.Context(), p.selected, p.Service.DefaultTarget, "next-turn fixture branch"); err != nil {
				t.Fatal(err)
			}
			p.detail, err = p.Service.Store.Detail(t.Context(), p.selected)
			if err != nil {
				t.Fatal(err)
			}
			p.composer.target = hub.Target{EngineID: "claude", ModelID: "unrelated-next-model"}
			replaceTranscript(t, p,
				hub.HistoryEntry{Sequence: 1, SessionID: p.selected, AttemptID: "saved-attempt", Event: engine.Event{Kind: engine.SessionStarted, SessionID: "saved-native"}},
				hub.HistoryEntry{Sequence: 2, SessionID: p.selected, AttemptID: "saved-attempt", Event: engine.Event{Kind: engine.Message, ID: "reply", Text: "Actual saved response"}},
			)
			p.applyDetail()
			tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
			author, model := p.transcriptAuthor(p.transcriptRows[0])
			wantAuthor := map[string]string{"codex": "Codex", "pi": "Pi", "alva": "Alva"}[target.EngineID]
			if wantAuthor == "" {
				wantAuthor = target.EngineID
			}
			if author != wantAuthor || model != strings.ReplaceAll(target.ModelID, "engine-default", "") || tester.HasText("unrelated-next-model") || tester.HasText("engine-default") {
				t.Fatal("reply identity came from next-turn target or a fabricated CLI model", author, model, tester.Texts())
			}
			for _, label := range []string{"Message model saved-attempt/reply", "Message author saved-attempt/reply", "Message avatar saved-attempt/reply"} {
				if _, ok := tester.Find(label); ok {
					t.Fatal("permanent identity", label)
				}
			}
			content, _ := tester.Find("Message content saved-attempt/reply")
			actions, _ := tester.Find("Message actions saved-attempt/reply")
			if math.Abs(float64(actions.W-24)) > .02 || math.Abs(float64(actions.H-24)) > .02 || actions.X < content.X || actions.X+actions.W > content.X+content.W+.01 {
				t.Fatal("message action outside content", content, actions)
			}
			connectionClick(t, tester, "Message actions saved-attempt/reply")
			modelLine := "来源：" + wantAuthor
			if model != "" {
				modelLine = "模型：" + model + " · " + wantAuthor
			}
			want := []string{"复制纯文本", "-", modelLine}
			if strings.Join(tester.Menu(), "\n") != strings.Join(want, "\n") {
				t.Fatal("recorded origin missing", tester.Menu(), want)
			}
			tester.CloseMenu()

			replaceTranscript(t, p, hub.HistoryEntry{Sequence: 3, SessionID: p.selected, AttemptID: "unknown-attempt", Event: engine.Event{Kind: engine.Message, ID: "reply", Text: "No retained origin"}})
			p.applyDetail()
			tester.Frame()
			connectionClick(t, tester, "Message actions unknown-attempt/reply")
			if got := tester.Menu(); len(got) != 1 || got[0] != "复制纯文本" {
				t.Fatal("unknown origin fabricated", got)
			}
			tester.CloseMenu()
			if inspector.pages.Load() != 0 || inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
				t.Fatal("presentation executed or read evidence")
			}

		})
	}
}

func TestWorkspaceTranscriptStreamingCopyAndErrorStayInReplyColumn(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	replaceTranscript(t, p,
		hub.HistoryEntry{Sequence: 1, SessionID: p.selected, TurnID: "turn", Input: strings.Repeat("长消息 mixed text ", 90)},
		hub.HistoryEntry{Sequence: 2, SessionID: p.selected, AttemptID: "attempt", Event: engine.Event{Kind: engine.SessionStarted, SessionID: "native-transcript"}},
		hub.HistoryEntry{Sequence: 3, SessionID: p.selected, AttemptID: "attempt", Event: engine.Event{Kind: engine.MessageDelta, ID: "reply", Text: "Streaming paragraph"}},
	)
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 960, 1200)
	avatar, avatarOK := tester.Find("Message content attempt/reply")
	if !avatarOK {
		t.Fatal("streaming reply has no content column")
	}
	appendTranscript(t, p, hub.HistoryEntry{Sequence: 4, SessionID: p.selected, AttemptID: "attempt", Event: engine.Event{Kind: engine.MessageDelta, ID: "reply", Text: " continued"}})
	p.applyDetail()
	tester.Frame()
	updated, ok := tester.Find("Message content attempt/reply")
	if !ok || updated.X != avatar.X {
		t.Fatal("stream append replaced its keyed reply column", avatar, updated)
	}
	connectionClick(t, tester, "Copy message attempt/reply")
	if tester.Clipboard() != "Streaming paragraph continued" {
		t.Fatal("copy did not use the current retained reply content", tester.Clipboard())
	}
	connectionClick(t, tester, "Message actions attempt/reply")
	if err := tester.ChooseMenuItem("复制纯文本"); err != nil {
		t.Fatal(err)
	}
	appendTranscript(t, p, hub.HistoryEntry{Sequence: 5, SessionID: p.selected, AttemptID: "attempt", Event: engine.Event{Kind: engine.Error, Text: "Actual engine error"}})
	p.applyDetail()
	tester.Frame()
	errorBody, found := tester.Find("Actual engine error")
	if !found || errorBody.X != updated.X || inspector.pages.Load() != 0 || inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
		t.Fatal("error lost reply-column geometry or presentation performed I/O", errorBody, updated)
	}
}

func TestWorkspaceTranscriptRendererRetainsSharedMarkdownOptions(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	theme := &markdown.Theme{FontSize: 29, LineHeight: 1.2}
	calls := 0
	options := &markdown.Options{Theme: theme, Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"fixture": func(c *ui.Context, block *markdown.CodeBlockView) {
		calls++
		ui.Text(c, "Registered module result")
	}}}
	render := newWorkspaceTranscriptRenderer(p, options)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			render(c, view.Message{ID: "module", Role: "Alva", Text: "```fixture\nactual\n```", Status: view.Completed})
		})
	}, 760, 400)
	if !tester.HasText("Registered module result") || calls == 0 || options.Theme != theme || theme.FontSize != 29 || theme.LineHeight != 1.2 {
		t.Fatal("Hub presentation replaced shared Markdown modules or mutated caller options")
	}
}

func TestWorkspaceTranscriptBodyFollowsSavedGeneralSizeAndSystemScale(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	preferences := transcriptPreferences(t, p)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	assertBodySize := func(size float32) {
		t.Helper()
		for _, label := range []string{"User paragraph", "Assistant paragraph"} {
			body, ok := tester.Find(label)
			if !ok || math.Abs(float64(body.H-size*1.62)) > .01 {
				t.Fatal("actual transcript did not consume saved body size and system scale", size, label, body)
			}
		}
	}
	assertBodySize(14)
	openPreferencePage(t, p, tester)
	choosePreference(t, tester, "Body size", "16")
	connectionClick(t, tester, "Save preferences")
	settlePreferences(t, p, tester)
	if preferences.Snapshot().FontSize != 16 {
		t.Fatal("General did not save the selected body size")
	}
	connectionClick(t, tester, "Back to workspace")
	assertBodySize(16)
	tester.SetPreferences(ui.Preferences{TextScale: 1.5})
	assertBodySize(24)
	if inspector.pages.Load() != 0 || inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
		t.Fatal("body preference presentation read evidence or started execution")
	}
}

func TestWorkspaceSentFilesStayWithTheirUserMessage(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	entries := transcriptFixtureHistory(p.selected, "native-transcript", nil, false)
	long := strings.Repeat("参考图", 36) + ".png"
	entries[0].InputFiles = []engine.InputFile{
		{Name: long, MediaType: "image/png", Path: "/private/path-secret", URI: "composer://secret"},
		{Name: "样本.wav", MediaType: "audio/wav", Bytes: 4096},
	}
	replaceTranscript(t, p, entries...)
	for _, width := range []int{320, 800} {
		tester := ui.NewTester(func(c *ui.Context) {
			p.applyPreferences(c)
			ui.Column(c).Fill().Children(func() {
				p.buildWorkspaceUserTurn(c, view.Message{ID: "turn/input", Role: "You", Text: entries[0].Input})
				p.buildWorkspaceUserTurn(c, view.Message{ID: "followup/input", Role: "You", Text: "追问"})
			})
		}, width, 620)
		tester.Frame()
		first, ok := tester.Find("User turn turn/input")
		if !ok || !tester.HasText("样本.wav") || !tester.HasText(long) {
			t.Fatal("sent attachment names missing", tester.Texts())
		}
		for _, name := range []string{long, "样本.wav"} {
			box, ok := tester.Find(name)
			if !ok || box.W < 12 || box.X < first.X || box.X+box.W > first.X+first.W+1 || box.Y+box.H > first.Y+first.H+1 {
				t.Fatalf("sent file outside prompt at %d: %v %v", width, box, first)
			}
		}
		text := strings.Join(tester.Texts(), " ")
		if strings.Contains(text, "secret") || strings.Count(text, "样本.wav") != 1 || inspector.reads.Load() != 0 {
			t.Fatal("attachments duplicated, read or exposed private paths", text)
		}
	}
}

func TestWorkspaceUserBubbleHugsAndWrapsRealContent(t *testing.T) {
	for _, width := range []int{320, 800} {
		for _, text := range []string{"好", strings.Repeat("很长的消息 mixed text ", 300), strings.Repeat("VeryLongUnbrokenIdentifier0123456789", 256)} {
			p, _, _ := transcriptPageFixture(t, false, false)
			tester := ui.NewTester(func(c *ui.Context) {
				p.applyPreferences(c)
				ui.Scroll(c).Fill().Children(func() {
					ui.Column(c).FillWidth().Shrink(0).Children(func() {
						p.buildWorkspaceUserTurn(c, view.Message{ID: "measured", Role: "You", Text: text})
					})
				})
			}, width, 900)
			turn, _ := tester.Find("User turn measured")
			bubble, ok := tester.Find("User message measured")
			if !ok {
				t.Fatal("bubble missing")
			}
			body, ok := tester.Find(text)
			if !ok {
				t.Fatal("body missing")
			}
			if math.Abs(float64(body.X-bubble.X-13)) > .02 || math.Abs(float64(body.Y-bubble.Y-7)) > .02 || text == "好" && math.Abs(float64(bubble.H-body.H-14)) > .02 {
				t.Fatal("asymmetric bubble padding", body, bubble)
			}
			if text == "好" {
				if bubble.W >= 100 {
					t.Fatal("short text stretches", bubble)
				}
			} else {
				if math.Abs(float64(bubble.W-min(turn.W, 560))) > .02 || body.H <= 2*14*1.62 {
					t.Fatal("long text does not wrap/cap", width, bubble, body)
				}
				// Tester.Find returns viewport-clipped bounds. Check bottom padding at
				// the actual scroll end instead of comparing clipped top-frame heights.
				tester.Scroll(float32(width)/2, 450, 0, 1e6)
				tester.Frame()
				endBubble, shown := tester.Find("User message measured")
				endBody, bodyShown := tester.Find(text)
				if !shown || !bodyShown || math.Abs(float64(endBubble.Y+endBubble.H-endBody.Y-endBody.H-7)) > .03 {
					t.Fatal("wrapped content lost bottom padding", endBubble, endBody)
				}
			}
		}
	}
}

func TestWorkspaceCommittedReadingPreferencesReachPeerChat(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	preferences := transcriptPreferences(t, p)
	entries := transcriptFixtureHistory(p.selected, "native-transcript", nil, false)
	entries[2].Event.Text = "First reading paragraph\n\nSecond reading paragraph"
	replaceTranscript(t, p, entries...)
	p.applyDetail()
	peer := NewNativePage(p.Service)
	peer.selected = p.selected
	peer.detail = p.detail
	replaceTranscript(t, peer, entries...)
	peer.applyDetail()
	a := ui.NewTester(workspaceStaticView(p), 1440, 960)
	b := ui.NewTester(workspaceStaticView(peer), 1440, 960)
	assertReading := func(tester *ui.Tester, size, leading, gap, turn float32) {
		t.Helper()
		tester.Frame()
		first, ok1 := tester.Find("First reading paragraph")
		second, ok2 := tester.Find("Second reading paragraph")
		if !ok1 || !ok2 || math.Abs(float64(first.H-size*leading)) > .02 || math.Abs(float64(second.Y-first.Y-first.H-gap)) > .02 {
			t.Fatal("shared reading metrics", first, second, size, leading, gap)
		}
	}
	assertReading(b, 14, 1.62, 10, 28)
	openPreferencePage(t, p, a)
	choosePreference(t, a, "Body size", "16")
	choosePreference(t, a, "Reading spacing", "relaxed")
	if preferences.Snapshot().FontSize != 14 || preferences.Snapshot().ReadingSpacing != "" {
		t.Fatal("draft changed committed style")
	}
	assertReading(b, 14, 1.62, 10, 28)
	connectionClick(t, a, "Save preferences")
	settlePreferences(t, p, a)
	assertReading(b, 16, 1.75, 14, 36)
	if peer.chat.MessageGap != 14 {
		t.Fatal("peer within-turn gap did not update", peer.chat.MessageGap)
	}
	b.SetPreferences(ui.Preferences{TextScale: 1.5})
	assertReading(b, 24, 1.75, 14, 36)
	if preferences.Snapshot().FontSize != 16 || preferences.Snapshot().ReadingSpacing != "relaxed" {
		t.Fatal("system scale changed saved preference")
	}
	connectionClick(t, a, "Restore default preferences")
	assertReading(b, 24, 1.75, 14, 36)
	connectionClick(t, a, "Save preferences")
	settlePreferences(t, p, a)
	b.SetPreferences(ui.Preferences{})
	assertReading(b, 14, 1.62, 10, 28)
	if p.Service.Runtime.HasActive() {
		t.Fatal("appearance started execution")
	}
}

func TestWorkspaceReadingWidthModesCenterConversationAndComposer(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	preferences := transcriptPreferences(t, p)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	near := func(a, b float32) {
		t.Helper()
		if math.Abs(float64(a-b)) > .02 {
			t.Fatalf("geometry differs: got %v, want %v", a, b)
		}
	}
	for _, tc := range []struct {
		mode string
		want float32
	}{
		{"narrow", 760},
		{"", 820},
		{"wide", 960},
		{"full", 0},
	} {
		mode := tc.mode
		if _, err := preferences.Update(t.Context(), hub.PreferenceUpdate{ExpectedRevision: preferences.Snapshot().Revision, ReadingWidth: &mode}); err != nil {
			t.Fatal(tc.mode, err)
		}
		tester.Frame()
		paper, okPaper := tester.Find("Workspace main surface")
		composer, okComp := tester.Find("Task composer")
		content, okContent := tester.Find("Message content attempt/reply")
		turn, okTurn := tester.Find("User turn turn/input")
		if !okPaper || !okComp || !okContent || !okTurn {
			t.Fatal("missing conversation elements", okPaper, okComp, okContent, okTurn)
		}
		wantW := paper.W - 48
		if tc.want > 0 && tc.want < wantW {
			wantW = tc.want
		}
		wantX := paper.X + (paper.W-wantW)/2
		for _, r := range []ui.Rect{turn, content, composer} {
			near(r.W, wantW)
			near(r.X, wantX)
		}
	}
}

func TestWorkspaceCopyHelpersPlainTextCodeAndQA(t *testing.T) {
	md := "## 标题\n\n请看 **关键点** 和 [文档](https://example.com) 以及 `code`。\n\n```go\nfmt.Println(\"hi\")\n```\n"
	plain := stripMarkdownToPlainText(md)
	if strings.Contains(plain, "##") || strings.Contains(plain, "**") || strings.Contains(plain, "```") || !strings.Contains(plain, "关键点") || !strings.Contains(plain, "文档") || !strings.Contains(plain, `fmt.Println("hi")`) {
		t.Fatalf("unexpected plain text: %q", plain)
	}
	blocks := extractMarkdownCodeBlocks(md)
	if len(blocks) != 1 || blocks[0] != `fmt.Println("hi")` {
		t.Fatalf("unexpected code blocks: %#v", blocks)
	}
	qa := formatTurnQA("第一行\n第二行", "回复正文")
	if qa != "> 第一行\n> 第二行\n\n回复正文" {
		t.Fatalf("unexpected turn QA: %q", qa)
	}
}
