//go:build desktop

package hubdesktop

import (
	"github.com/egoist/mygo/ui"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTerminalRangeAndHistory(t *testing.T) {
	lines := []string{"a中文🙂z", "hello again"}
	r := terminalRange{terminalPoint{1, 5}, terminalPoint{0, 1}}
	if s := r.text(lines); s != "中文🙂z\nhello" {
		t.Fatal(s)
	}
	if s := terminalWord(lines[1], terminalPoint{0, 3}).text(lines[1:]); s != "hello" {
		t.Fatal(s)
	}
	h := terminalHistory{lines: lines, query: "中", rows: 1, search: true}
	h.find()
	if len(h.matches) != 1 || h.matches[0].text(lines) != "中" || h.top() != 0 {
		t.Fatal(h)
	}
}
func TestTerminalPanesReal(t *testing.T) {
	if os.Getenv("ALVA_HC_REAL") != "1" {
		t.Skip("requires hc")
	}
	prepareModelTerminalRenderer(t)
	s, _ := fixture(t)
	p := NewNativePage(s)
	p.ctx = t.Context()
	p.workspace = t.TempDir()
	t.Setenv("HOME", p.workspace)
	tester := workspaceShellTester(p, 1440, 900)
	defer func() { p.closeManagedTabs(); p.remoteTasks.Wait() }()
	await := func(f func() bool) {
		t.Helper()
		for until := time.Now().Add(9 * time.Second); time.Now().Before(until); {
			tester.Frame()
			if f() {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timeout: %s %v", p.problem, tester.Texts())
	}
	key := func(m ui.Modifiers, k ui.Key) { tester.Key(m, k); tester.Frame() }
	run := func(cmd string) { tester.Type(cmd); tester.Key(0, ui.KeyEnter) }
	connectionClick(t, tester, "New workspace terminal")
	g := p.currentGroup()
	first := g.active
	await(func() bool { return first.view.input != nil && tester.Focused("终端画面") })
	run("for i in {1..3000}; do printf 'item-%04d\\n' $i; done")
	await(func() bool { return terminalHas(p, "item-3000") })
	box, _ := tester.Find("终端画面")
	tester.Wheel(box.X+30, box.Y+15, 0, -180)
	await(func() bool { return first.view.history.offset > 0 && len(first.view.history.lines) >= 3000 })
	key(ui.Cmd, ui.KeyF)
	await(func() bool { return tester.Focused("搜索终端") })
	if tester.HasText("0/0") || tester.HasText("无匹配") {
		t.Fatal("empty search reported a result")
	}
	tester.Type("item-012")
	tester.Frame()
	h := &first.view.history
	if len(h.matches) != 10 {
		t.Fatal("expected ten rows", len(h.matches))
	}
	key(0, ui.KeyUp)
	if h.index != 8 {
		t.Fatal("previous match", h.index)
	}
	key(0, ui.KeyDown)
	if h.index != 9 {
		t.Fatal("next match", h.index)
	}
	tester.Type("3")
	tester.Frame()
	await(func() bool { return tester.HasText("item-0123") || tester.HasText("1/1") })
	if len(first.view.history.matches) != 1 {
		t.Fatal("bad matches", len(first.view.history.matches))
	}
	saveGitReviewScreenshot(t, tester, "search.png")
	tester.Type("notfound")
	tester.Frame()
	await(func() bool { return tester.HasText("无匹配") })
	key(0, ui.KeyEscape)
	await(func() bool { return tester.Focused("终端画面") })
	key(ui.Cmd, ui.KeyD)
	second := g.active
	await(func() bool { return second != first && second.view.input != nil && first.view.input == nil })
	run("printf 'second-%d\\n' 42")
	await(func() bool { return terminalHas(p, "second-42") })
	left, _ := tester.Find("Terminal pane " + first.tabKey)
	right, _ := tester.Find("Terminal pane " + second.tabKey)
	if left.W < 200 || right.X <= left.X {
		t.Fatal(left, right)
	}
	saveGitReviewScreenshot(t, tester, "pair.png")
	tester.ClickAt(left.X+45, left.Y+60)
	await(func() bool { return g.active == first && first.view.input != nil && second.view.input == nil })
	run("clear; printf 'selectme\\nnextline\\n'")
	await(func() bool { return first.view.screen.Lines[0] == "selectme" })
	target, _ := tester.Find("终端画面")
	tester.Press(target.X+1, target.Y+5)
	tester.Move(target.X+70, target.Y+5)
	tester.Frame()
	tester.Release(target.X+70, target.Y+5)
	tester.Frame()
	key(ui.Cmd, ui.KeyC)
	if !strings.Contains(tester.Clipboard(), "selectme") {
		t.Fatal("selection", tester.Clipboard(), first.view.history.selection)
	}
	saveGitReviewScreenshot(t, tester, "selection.png")
	key(0, ui.KeyEscape)
	rec := p.workspaceRecord()
	g.panes = nil
	p.restoreSelection(rec)
	if len(g.displayed()) != 2 || g.active != first {
		t.Fatal("pane recovery")
	}
	key(ui.Cmd|ui.Shift, ui.KeyD)
	await(func() bool { return len(g.panes) == 3 && g.active.view.input != nil })
	saveGitReviewScreenshot(t, tester, "stack.png")
}
