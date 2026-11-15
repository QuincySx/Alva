// INPUT: Committed-style typed blocks, actual shared native disclosures and bounded headless frames.
// OUTPUT: Process chronology, conservative phases, four-layer interaction, stable paging and view-cache regressions.
// POS: [L7 Hub UI tests] No model, OS window, user data or actual execution is started by process inspection.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"strings"
	"testing"
)

func processTool(id string) product.Block {
	return product.Block{ID: id, TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindTool, Name: "fixture", Text: "Original output " + id, Status: product.BlockStatusCompleted, AttemptStatus: product.BlockStatusCompleted, Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolOther}, Name: "fixture", Body: product.ToolBodyText, Jump: product.ToolJumpTrace}}
}
func projectProcessFixture(p *NativePage, blocks []product.Block) []view.Message {
	p.transcriptBlocks = map[string]product.Block{}
	p.transcriptTools = map[string]transcriptTool{}
	rows := make([]view.Message, 0, len(blocks))
	for i, b := range blocks {
		b.SessionID = p.selected
		b.History = uint64(i + 1)
		p.transcriptBlocks[b.ID] = b
		rows = append(rows, transcriptRow(b))
		if b.Kind == product.BlockKindTool {
			p.transcriptTools[b.ID] = transcriptToolOf(b)
		}
	}
	rows = p.projectWorkspaceProcessRows(rows)
	p.transcriptRows = rows
	p.model.Messages = rows
	return rows
}
func TestWorkspaceProcessPreservesRequiredMessageBoundaries(t *testing.T) {
	for _, middle := range []product.Block{
		{ID: "question", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindInteraction, Status: product.BlockStatusWaiting},
		{ID: "partial", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessagePartialAnswer, Text: "Visible partial"},
		{ID: "unknown", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Text: "Visible unknown phase"},
	} {
		p, _, _ := transcriptPageFixture(t, false, false)
		rows := projectProcessFixture(p, []product.Block{processTool("a"), middle, processTool("b")})
		if len(rows) != 3 || rows[0].Role != "Work trace" || rows[1].ID != middle.ID || rows[2].Role != "Work trace" || rows[0].ID == rows[2].ID {
			t.Fatal("required content reordered", rows)
		}
		if got := p.process.groups[rows[0].ID].entries; len(got) != 1 || got[0] != "a" {
			t.Fatal(got)
		}
		if got := p.process.groups[rows[2].ID].entries; len(got) != 1 || got[0] != "b" {
			t.Fatal(got)
		}
	}
}
func TestWorkspaceProcessFourLayersRetainDetailAndPublicNotes(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	failed := processTool("failed")
	failed.Status = product.BlockStatusFailed
	note := product.Block{ID: "note", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageCommentary, Text: "Public progress note", Truncated: true, AttemptStatus: product.BlockStatusCompleted}
	final := product.Block{ID: "answer", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageFinalAnswer, Text: "Always visible final answer", AttemptStatus: product.BlockStatusCompleted}
	projectProcessFixture(p, []product.Block{failed, note, processTool("second"), final})
	processID := p.transcriptRows[0].ID
	tester := ui.NewTester(func(c *ui.Context) {
		p.applyPreferences(c)
		ui.Column(c).Fill().Children(func() {
			for _, row := range p.model.Messages {
				p.chat.RenderMessage(c.Key(row.ID), row)
			}
		})
	}, 900, 900)
	if !tester.HasText(final.Text) || tester.HasText(note.Text) {
		t.Fatal("default disclosure hides final or shows notes", tester.Texts())
	}
	if _, ok := tester.Find("Tool activity failed"); ok {
		t.Fatal("tool visible before parent disclosure")
	}
	connectionClick(t, tester, "Toggle execution process "+processID)
	if !tester.HasText(note.Text) || !tester.HasText("已完成") {
		t.Fatal("public note or successful owner status lost", tester.Texts())
	}
	if _, ok := tester.Find("Message truncated note"); !ok {
		t.Fatal("commentary lost truncation warning")
	}
	if _, ok := tester.Find("Message actions note"); !ok {
		t.Fatal("commentary lost recorded-source/copy menu")
	}
	connectionClick(t, tester, "Toggle process tools "+processID+" failed")
	if _, ok := tester.Find("Tool activity failed"); !ok {
		t.Fatal("tools did not expand")
	}
	if tester.HasText("Original output failed") {
		t.Fatal("opening group expanded individual result")
	}
	connectionClick(t, tester, "Tool activity failed")
	if !tester.HasText("Original output failed") {
		t.Fatal("individual result did not open", tester.Texts())
	}
	connectionClick(t, tester, "Toggle execution process "+processID)
	if tester.HasText("Original output failed") {
		t.Fatal("closed parent leaked detail")
	}
	connectionClick(t, tester, "Toggle execution process "+processID)
	if !tester.HasText("Original output failed") {
		t.Fatal("parent close discarded child selection")
	}
	if inspector.pages.Load() != 0 || inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
		t.Fatal("view disclosure read/executed outside explicit result path")
	}
}
func TestWorkspaceProcessHistoryPrependKeepsRecordAnchorAndScope(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	var blocks []product.Block
	for i := 0; i < 96; i++ {
		blocks = append(blocks, processTool(fmt.Sprintf("call-%03d", i)))
	}
	rows := projectProcessFixture(p, blocks)
	id := rows[0].ID
	state := p.syncWorkspaceProcess()
	state.remember(id)
	state.expanded[id] = true
	state.anchors[id] = "call-032"
	child := id + "/tools/call-032"
	state.remember(child)
	state.tools[child] = true
	var older []product.Block
	for i := 32; i > 0; i-- {
		older = append(older, processTool(fmt.Sprintf("earlier-%03d", i)))
	}
	rows = projectProcessFixture(p, append(older, blocks...))
	if rows[0].ID != id || p.process.anchors[id] != "call-032" || workspaceProcessStart(p.process.groups[id].entries, p.process.anchors[id]) != 64 || !p.process.tools[child] {
		t.Fatal("prepending displaced page or child", p.process)
	}
	p.generation++
	projectProcessFixture(p, append(append(older, blocks...), processTool("new-call")))
	if p.process.anchors[id] != "call-032" || !p.process.tools[child] {
		t.Fatal("stream/generation reset reading state")
	}
	p.detail.Session.ActiveBranchID = "other-branch"
	p.syncWorkspaceProcess()
	if len(p.process.expanded) != 0 || len(p.process.tools) != 0 || len(p.process.anchors) != 0 {
		t.Fatal("branch leaked disclosure state")
	}
}
func TestWorkspaceProcessBoundsRootAndNestedFlags(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	s := p.syncWorkspaceProcess()
	for i := 0; i < 1000; i++ {
		s.remember("root")
		s.expanded["root"] = true
		key := fmt.Sprintf("root/tools/%d", i)
		s.remember(key)
		s.tools[key] = true
	}
	if len(s.remembered) > 256 || len(s.expanded)+len(s.tools) > 256 || !s.expanded["root"] {
		t.Fatal("unbounded disclosure keys", len(s.remembered), len(s.tools))
	}
}
func TestWorkspaceProcessNeverPublishesPrivateReasoning(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	secret := strings.Repeat("Private reasoning ", 3)
	rows := projectProcessFixture(p, []product.Block{{ID: "private", Kind: product.BlockKindReasoning, Text: secret}, processTool("tool"), {ID: "final", Kind: product.BlockKindReply, Text: "Public answer"}})
	for _, row := range rows {
		if row.ID == "private" || strings.Contains(row.Text, secret) {
			t.Fatal("private content in public process", rows)
		}
	}
	if p.transcriptBlocks["private"].Text != secret {
		t.Fatal("presentation deleted underlying fact")
	}
}
