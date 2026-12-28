//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"github.com/egoist/mygo/ui"
)

func chooseMessageTrace(t *testing.T, p *NativePage, tester *ui.Tester, label string) product.TraceStep {
	t.Helper()
	connectionClick(t, tester, label)
	if err := tester.ChooseMenuItem("在轨迹中查看"); err != nil {
		t.Fatal(err, tester.Menu())
	}
	settleTrace(t, tester, p)
	step, ok := p.traceSelectedStep()
	if !ok || !p.trace.active || p.trace.problem != "" || p.trace.detail.StepID != step.ID || p.trace.tab != "overview" {
		t.Fatal("message jump did not reveal its detail", step, p.trace.problem, p.problem, p.trace.tab)
	}
	if r, ok := tester.Find("Trace step " + step.ID); !ok || r.H <= 0 {
		t.Fatal("selected row not visible", step.ID)
	}
	return step
}

func TestWorkspaceMessageTraceSameTurn(t *testing.T) {
	seed := newTraceSeed(t)
	claim, err := seed.service.Store.BeginTurn(t.Context(), seed.session.ID, "核对结果")
	if err != nil {
		t.Fatal(err)
	}
	id := claim.Attempt.ID
	seed.record(t, id, engine.Event{Kind: engine.SessionStarted, SessionID: seed.native})
	seed.append(t, abi.SessionRecord{Kind: abi.RecordConversation, Message: traceMessage(wire.RoleUser, "核对结果")})
	for _, phase := range []engine.MessagePhase{engine.MessageCommentary, engine.MessageFinalAnswer} {
		request := string(phase)
		records := seed.append(t,
			abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: request}},
			abi.SessionRecord{Kind: abi.RecordConversation, Message: traceMessage(wire.RoleAssistant, "同一段文字")},
			abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: request, Status: abi.OutcomeSucceeded}},
		)
		seed.record(t, id, engine.Event{Kind: engine.Message, ID: request, Phase: phase, Text: "同一段文字", Reference: traceRef(seed.native, records[1])})
	}
	seed.record(t, id, engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded})
	if err := seed.service.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
	p, v := seed.page(t)
	final := id + "/" + string(engine.MessageFinalAnswer)
	note := id + "/" + string(engine.MessageCommentary)
	if step := chooseMessageTrace(t, p, v, "Message actions "+final); step.RequestID != string(engine.MessageFinalAnswer) {
		t.Fatal("wrong reply", step)
	}
	tab := p.workspaceActiveResource().ID
	if step := chooseMessageTrace(t, p, v, "Message actions "+note); step.RequestID != string(engine.MessageCommentary) {
		t.Fatal("wrong commentary", step)
	}
	saveChatScreenshot(t, v, "message-to-trace.png")
	if step := chooseMessageTrace(t, p, v, "User message actions "+claim.Turn.ID+"/input"); step.Kind != product.TraceStepInput || step.Turn != 1 || p.workspaceActiveResource().ID != tab {
		t.Fatal("user message did not reuse the panel and select its input", step)
	}
}

func TestWorkspaceMessageTraceExternal(t *testing.T) {
	for _, name := range []string{"codex", "claude"} {
		t.Run(name, func(t *testing.T) {
			seed := newTraceSeed(t)
			route := seed.service.DefaultTarget
			route.EngineID = name
			branch, err := seed.service.Store.Switch(t.Context(), seed.session.ID, route, name)
			if err != nil {
				t.Fatal(err)
			}
			if err = seed.service.Store.BindNative(t.Context(), seed.session.ID, branch.ID, "cli-session"); err != nil {
				t.Fatal(err)
			}
			claim, err := seed.service.Store.BeginTurn(t.Context(), seed.session.ID, "检查文件")
			if err != nil {
				t.Fatal(err)
			}
			id := claim.Attempt.ID
			seed.record(t, id, engine.Event{Kind: engine.SessionStarted, SessionID: "cli-session"})
			seed.record(t, id, engine.Event{Kind: engine.Message, ID: "reply", Text: "已检查", Reference: &engine.Reference{SessionID: "cli-session", Sequence: 999}})
			seed.record(t, id, engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded})
			if err = seed.service.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
				t.Fatal(err)
			}
			if _, err = seed.service.Store.Switch(t.Context(), seed.session.ID, seed.service.DefaultTarget, "Alva"); err != nil {
				t.Fatal(err)
			}
			p, v := seed.page(t)
			if p.detail.Session.ActiveBranchID == branch.ID {
				t.Fatal("fixture should have switched branches")
			}
			if step := chooseMessageTrace(t, p, v, "Message actions "+id+"/reply"); p.trace.target.BranchID != branch.ID || step.Kind != product.TraceStepEvent || step.First != p.transcriptBlocks[id+"/reply"].History || p.trace.detail.Message != "已检查" {
				t.Fatal("external message did not use history position", step)
			}
			if step := chooseMessageTrace(t, p, v, "User message actions "+claim.Turn.ID+"/input"); step.Kind != product.TraceStepInput || p.trace.detail.Message != "检查文件" {
				t.Fatal("external input did not use history position", step)
			}
		})
	}
}

func TestWorkspaceMessageTraceRejectsMissingRecord(t *testing.T) {
	seed := newTraceSeed(t)
	claim, _ := seed.turn(t, 1, "", false)
	p, v := seed.page(t)
	binding := p.transcriptBinding()
	reply := p.transcriptBlocks[claim.Attempt.ID+"/assistant-1"]
	link, ok := p.messageTraceLink(binding, reply)
	if !ok {
		t.Fatal("missing fixture link")
	}
	stale := binding
	stale.generation++
	if _, ok := p.messageTraceLink(stale, reply); ok {
		t.Fatal("stale menu")
	}
	reply.Ref = nil
	if _, ok := p.messageTraceLink(binding, reply); ok {
		t.Fatal("reply with no reference guessed a call")
	}
	// The model outcome is adjacent to the reply and belongs to the same
	// turn, but it must not pass as an exact message reference.
	p.revealTrace(link.target, link.focus+1, link.hint, false)
	settleTrace(t, v, p)
	if p.trace.selected != "" || p.trace.problem != "未找到这条消息对应的执行记录。" {
		t.Fatal("unrelated record selected", p.trace.selected, p.trace.problem)
	}
	p.revealTrace(link.target, link.focus, link.hint, false)
	settleTrace(t, v, p)
	if p.trace.selected != "model/final-1" || p.trace.problem != "" {
		t.Fatal("valid link did not recover", p.trace.selected, p.trace.problem)
	}
}
