//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceProcessExpandAllFromConversationMenu(t *testing.T) {
	p, inspector, _ := transcriptPageFixture(t, false, false)
	a, b, ref := processTool("a"), processTool("b"), processTool("ref")
	ref.Tool.Body = product.ToolBodyReference
	note := product.Block{ID: "note", TurnID: a.TurnID, AttemptID: a.AttemptID, Kind: product.BlockKindReply, Phase: engine.MessageCommentary, Text: "检查写入条件"}
	other := processTool("next")
	other.TurnID, other.AttemptID = "other", "other"
	rows := projectProcessFixture(p, []product.Block{note, a, b, ref, other})
	tester := ui.NewTester(workspaceStaticView(p), 1240, 1020)
	choose := func(text string) {
		t.Helper()
		if err := workspaceTestMenu(tester, text); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	if !tester.HasText(note.Text) || tester.HasText(a.Text) {
		t.Fatal("process opened by default")
	}
	choose("展开全部执行过程")
	if !tester.HasText(note.Text) || !tester.HasText(a.Text) || !tester.HasText(b.Text) || !tester.HasText(other.Text) {
		t.Fatal("missing expanded inline content", tester.Texts())
	}
	if _, found := tester.Find("Tool activity ref"); !found || p.toolBlocks.expanded[ref.ID] || len(p.toolBlocks.bodies) > 0 {
		t.Fatal("a referenced result must remain on demand")
	}
	connectionClick(t, tester, "Tool activity a")
	if tester.HasText(a.Text) || !tester.HasText(b.Text) {
		t.Fatal("individual collapse affected siblings")
	}
	connectionClick(t, tester, "Toggle execution process "+rows[1].ID)
	if !tester.HasText(note.Text) || tester.HasText(b.Text) || !tester.HasText(other.Text) {
		t.Fatal("process override affected siblings")
	}
	choose("收起全部执行过程")
	if !tester.HasText(note.Text) || tester.HasText(other.Text) || inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
		t.Fatal("collapse left content visible or executed work")
	}
	choose("展开全部执行过程")
	if !tester.HasText(a.Text) {
		t.Fatal("expand all retained a stale override")
	}
	p.detail.Session.ActiveBranchID = "another-branch"
	if p.syncWorkspaceProcess().expandAll {
		t.Fatal("expansion leaked across branches")
	}
}

func TestWorkspaceComposerAttachmentHoverStaysLocal(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	const width = 760
	tester := composerTester(p, width)
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Move(0, 0)
		card, cardOK := tester.Find("Task composer")
		add, addOK := tester.Find("Add attachments")
		if !cardOK || !addOK {
			t.Fatal("missing composer or attachment button")
		}
		// The upper stroke and a point clear of the plus glyph.
		x, y := card.X+card.W/2, card.Y+.5
		bx, by := add.X+3, add.Y+add.H/2
		border := kittest.PixelAt(tester, width, x, y)
		idle := kittest.PixelAt(tester, width, bx, by)
		tester.Move(add.X+add.W/2, by)
		if got := kittest.PixelAt(tester, width, bx, by); got == idle {
			t.Errorf("dark=%v: attachment button lost hover feedback", dark)
		}
		if got := kittest.PixelAt(tester, width, x, y); got != border {
			t.Errorf("dark=%v: attachment hover changed composer outline from %v to %v", dark, border, got)
		}
	}
}

func TestWorkspaceProcessSingleReadSummary(t *testing.T) {
	user := product.Block{ID: "input", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindUser, Text: "检查入口"}
	note := product.Block{ID: "note", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageCommentary, Text: "先读一下代码。"}
	read := processCall("read", engine.ToolDisplay{Kind: engine.ToolRead, Path: "cmd/main.go"}, product.BlockStatusCompleted, "package main", product.TimeSpan{Start: 2_000, End: 2_400})
	read.AttemptSpan = product.TimeSpan{Start: 1_000, End: 9_000}
	second := read
	second.ID = "second"
	failed := read
	failed.Status = product.BlockStatusFailed
	failedAttempt := read
	failedAttempt.AttemptStatus = product.BlockStatusFailed
	const label = "已读取 cmd/main.go"
	for _, tc := range []struct {
		name   string
		blocks []product.Block
		want   string
	}{
		{"single", []product.Block{user, note, read}, label},
		{"multiple", []product.Block{user, read, second}, "读取文件 2 次"},
		{"failed read", []product.Block{user, failed}, "1 次调用 · 1 次失败"},
		{"failed attempt", []product.Block{user, failedAttempt}, "执行失败 · 8s · 1 次调用"},
		{"partial", []product.Block{read}, "本页 1 次调用"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _, _ := transcriptPageFixture(t, false, false)
			projectProcessFixture(p, tc.blocks)
			tester := processTester(p)
			if !tester.HasText(tc.want) || tester.HasText(label) != (tc.want == label) || tester.HasText(read.Text) {
				t.Fatalf("unexpected collapsed process: %v", tester.Texts())
			}
			if tc.want == label && !tester.HasText("本轮 8s") {
				t.Fatalf("missing attempt duration: %v", tester.Texts())
			}
		})
	}
}

func TestWorkspaceToolOutputStaysWithOwner(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	read := processCall("read", engine.ToolDisplay{Kind: engine.ToolRead, Path: "internal/sync/store.go"}, product.BlockStatusCompleted, "func SaveNote() {}", product.TimeSpan{})
	cmd := processCall("test", engine.ToolDisplay{Kind: engine.ToolCommand, Command: "go test ./internal/sync"}, product.BlockStatusFailed, "FAIL", product.TimeSpan{})
	projectProcessFixture(p, []product.Block{read, cmd})
	p.setProcessExpansion(true)
	tester := processTester(p)
	find := func(label string) ui.Rect {
		t.Helper()
		r, ok := tester.Find(label)
		if !ok {
			t.Fatal("missing", label)
		}
		return r
	}
	first, second := find("Tool activity read"), find("Tool activity test")
	body := find("Tool output read")
	inside, between := body.Y-first.Y-first.H, second.Y-body.Y-body.H
	if inside < 0 || inside > 4 || between < inside+6 {
		t.Errorf("output is ambiguous: same call %.1f, next call %.1f", inside, between)
	}
	if title := find("读取 internal/sync/store.go"); body.X != title.X {
		t.Errorf("output should align to the call text: body %.1f title %.1f", body.X, title.X)
	}
	connectionClick(t, tester, "Tool activity read")
	if gap := find("Tool activity test").Y - first.Y - first.H; gap < 0 || gap > 4 {
		t.Fatal("collapsed tools should remain compact", gap)
	}
}
