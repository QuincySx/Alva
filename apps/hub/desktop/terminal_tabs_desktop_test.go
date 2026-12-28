//go:build desktop

package hubdesktop

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestQuickLauncherAndPinnedPermission(t *testing.T) {
	p, _ := nativeApprovalPage(t)
	p.pane = ""
	p.projectTranscript()
	tester := workspaceShellTester(p, 1240, 850)
	if _, ok := tester.Find("Quick open tab"); !ok {
		t.Fatal("no launcher")
	}
	panel, ok := tester.Find("Pending approval")
	if !ok {
		t.Fatal("permission not pinned")
	}
	button, ok := tester.Find("允许")
	if !ok || button.Y < panel.Y || button.Y+button.H > panel.Y+panel.H+1 {
		t.Fatal("approval not in footer", button, panel)
	}
	p.chat.ScrollToRow(0)
	tester.Frame()
	if after, _ := tester.Find("允许"); after.Y != button.Y {
		t.Fatal("approval moved")
	}
	row, _ := tester.Find("Workspace shortcuts")
	if _, present := tester.Find("Middle window view"); present {
		t.Fatal("trace tabs must stay in the resource pane during approvals")
	}
	for _, name := range []string{"Workspace shortcut settings", "Current conversation actions"} {
		b, ok := tester.Find(name)
		if !ok || b.Y < row.Y || b.Y+b.H > row.Y+row.H {
			t.Fatal(name, b, row)
		}
	}
	saveGitReviewScreenshot(t, tester, "pinned.png")
}
func TestQuickRealCoreTabs(t *testing.T) {
	if os.Getenv("ALVA_HC_REAL") != "1" {
		t.Skip("requires hc")
	}
	t.Setenv("HOME", t.TempDir())
	prepareModelTerminalRenderer(t)
	s, requests := fixture(t)
	p := NewNativePage(s)
	p.workspace = t.TempDir()
	p.model.Draft = "preserved"
	tester := workspaceShellTester(p, 1440, 900)
	defer func() { p.closeManagedTabs(); p.remoteTasks.Wait() }()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(label, err)
		}
		tester.Frame()
	}
	menu := func(label, action string) {
		t.Helper()
		if label == "Quick open tab" {
			click(label)
			click(action)
			return
		}
		if err := tester.RightClick(label); err != nil {
			t.Fatal(label, err)
		}
		if err := tester.ChooseMenuItem(action); err != nil {
			t.Fatal(action, err)
		}
		tester.Frame()
	}
	wait := func(text string) {
		t.Helper()
		for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); {
			tester.Frame()
			if p.problem != "" {
				t.Fatal(p.problem)
			}
			if g := p.currentGroup(); g != nil && g.active != nil {
				v := g.active.view
				if v.problem != "" {
					t.Fatal(v.problem)
				}
				if v.input != nil && v.screen != nil && tester.Focused("终端画面") && strings.Contains(strings.Join(v.screen.Lines, "\n"), text) {
					return
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("screen timeout", text, tester.Texts())
	}
	click("New workspace terminal")
	wait("")
	run := func(cmd string) { tester.Type(cmd); tester.Key(0, ui.KeyEnter) }
	run("printf 'result-%d\\n' 42")
	wait("result-42")
	saveGitReviewScreenshot(t, tester, "terminal-shortcuts.png")
	tester.Key(ui.Cmd, ui.KeyEqual)
	tester.Frame()
	if p.displayFor(true).size != terminalDefaultSize+1 || p.termDeck.display.size != 0 {
		t.Fatal("terminal zoom leaked into GUI")
	}
	tester.Key(ui.Cmd, ui.Key0)
	tester.Frame()
	click("Show GUI conversation")
	tester.Key(ui.Cmd, ui.KeyD)
	tester.Frame()
	if p.currentGroup().side != 1 {
		t.Fatal("split failed")
	}
	click("Toggle workspace split")
	if p.currentGroup().side != 0 {
		t.Fatal("merge failed")
	}
	wait("result-42")
	click("Workspace shortcut settings")
	saveGitReviewScreenshot(t, tester, "terminal-display.png")
	click("舒适")
	wait("result-42")
	if p.displayPreferences(true).ReadingWidth != "" || p.displayPreferences(true).ReadingMaxWidth() != 820 {
		t.Fatal("terminal width not applied")
	}
	tester.Key(ui.Cmd, ui.KeyT)
	tester.Frame()
	if len(p.currentGroup().tabs) != 2 {
		t.Fatal("new terminal shortcut")
	}

	wait("")
	run("printf 'second-%d\\n' 43")
	wait("second-43")
	tester.Key(ui.Cmd|ui.Shift, ui.KeyBracketLeft)
	tester.Frame()
	wait("result-42")
	click("Close hc-2")
	if !tester.HasText("要结束「终端 2」吗？") || !tester.Focused("取消") {
		t.Fatal("dialog must name the clicked tab, including its number")
	}
	saveGitReviewScreenshot(t, tester, "confirm.png")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.currentGroup().confirm != nil || len(p.currentGroup().tabs) != 2 {
		t.Fatal("escape failed to cancel close")
	}
	wait("second-43")
	click("Close hc-2")
	click("结束终端")
	wait("result-42")
	source, _ := tester.Find("Select hc-1")
	dest, _ := tester.Find("Managed terminal")
	tester.Press(source.X+10, source.Y+12)
	tester.Move(source.X+22, source.Y+13)
	tester.Frame()
	x, y := dest.X+dest.W*.8, dest.Y+100
	tester.Move(x, y)
	tester.Frame()
	tester.Release(x, y)
	tester.Frame()
	if p.currentGroup().side != 1 {
		t.Fatal("drop did not split right", source, dest)
	}
	menu("Select hc-1", "终端在右")
	tester.Frame()
	if _, ok := tester.Find("Split terminal"); ok {
		t.Fatal("unexpected standalone split button")
	}
	if _, ok := tester.Find("Open resource workspace"); !ok {
		t.Fatal("missing resource toggle")
	}
	checkLeadingTabs := func() {
		t.Helper()
		for _, label := range []string{"Select hc-1", "Close hc-1", "Quick open tab"} {
			control, ok := tester.Find(label)
			if !ok || control.Y+control.H/2 != workspaceHeaderInset+workspaceHeaderHeight/2 {
				t.Fatal("uncentered tab control", label, control)
			}
		}
		for _, pair := range [][2]string{{"Workspace ear", "Workspace main surface"}, {"Terminal ear hc-1", "Managed terminal"}} {
			tab, ok := tester.Find(pair[0])
			pane, visible := tester.Find(pair[1])
			if !ok || !visible || tab.X != pane.X || tab.Y != workspaceHeaderInset+tabTop || tab.H != 30 || tab.Y+tab.H > pane.Y {
				t.Fatal("misaligned compact tab", pair, tab, pane)
			}
		}
	}
	checkLeadingTabs()
	p.currentGroup().width = 570
	tester.Frame()
	tester.Frame()
	if got, ok := tester.Find("Terminal column"); !ok || got.W != 570 {
		t.Fatal("saved width", got)
	}
	saveGitReviewScreenshot(t, tester, "split.png")
	if _, ok := tester.Find("Workspace main surface"); !ok {
		t.Fatal("no GUI")
	}
	menu("Select hc-1", "终端在左")
	tester.Frame()
	checkLeadingTabs()
	a, _ := tester.Find("Terminal column")
	b, _ := tester.Find("Workspace main column")
	if a.X >= b.X {
		t.Fatal(a, b)
	}
	menu("Select hc-1", "合并标签页")
	click("Show GUI conversation")
	click("Select hc-1")
	wait("result-42")
	click("Hand off to agent")
	if err := tester.ChooseMenuItem("将当前终端画面附到草稿…"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if p.currentGroup().active != nil || !strings.HasPrefix(p.model.Draft, "preserved") || !strings.Contains(p.model.Draft, "result-42") || len(requests) != 0 {
		t.Fatal("screen not staged as editable draft")
	}
	p.model.Draft = "preserved"
	click("Show workspace terminal")
	wait("result-42")
	click("Close hc-1")
	click("取消")
	wait("result-42")
	click("Close hc-1")
	click("结束终端")
	if p.model.Draft != "preserved" || len(requests) != 0 {
		t.Fatal("changed GUI")
	}
}

func TestQuickGUIIndependentSessions(t *testing.T) {
	s, requests := fixture(t)
	p := NewNativePage(s)
	p.workspace = t.TempDir()
	p.model.Draft = "home draft"
	tester := workspaceShellTester(p, 1320, 820)
	open := func() string {
		t.Helper()
		old := p.selected
		if err := tester.Click("Quick open tab"); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		saveGitReviewScreenshot(t, tester, "launcher.png")
		if err := tester.Click("新建 Alva 对话"); err != nil {
			t.Fatal(err)
		}
		waitWorkspace(t, p, tester, func() bool {
			return !p.busy && p.selected != "" && p.selected != old && p.detail.Session.ID == p.selected
		})
		return p.selected
	}
	first := open()
	second := open()
	if err := tester.Click("GUI " + first); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == first })
	if err := tester.Click("Close GUI " + first); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == second })
	if _, err := s.Store.Detail(t.Context(), first); err != nil || len(requests) != 0 {
		t.Fatal("closed session lost or ran", err)
	}
}

func TestWorkspaceShortcutRow(t *testing.T) {
	s, _ := fixture(t)
	session, err := s.Create(t.Context(), "快捷栏会话", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.selected = session.ID
	p.detail, err = s.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	tester := workspaceShellTester(p, 1320, 820)
	row, ok := tester.Find("Workspace shortcuts")
	if !ok {
		t.Fatal("no shortcuts")
	}
	var right float32
	for _, name := range []string{"New workspace terminal", "Toggle workspace split", "Workspace shortcut settings", "Current conversation actions"} {
		b, ok := tester.Find(name)
		if !ok || b.X < right || b.Y < row.Y || b.Y+b.H > row.Y+row.H {
			t.Fatal(name, b, row)
		}
		right = b.X + b.W
	}
	if row.X+row.W-right > 16 {
		t.Fatal("not right aligned")
	}
	saveGitReviewScreenshot(t, tester, "gui.png")
	connectionClick(t, tester, "Workspace shortcut settings")
	if _, ok := tester.Find("显示设置"); !ok || p.isWorkspaceSettings() {
		t.Fatal("expected local display menu")
	}
	saveGitReviewScreenshot(t, tester, "display.png")
	connectionClick(t, tester, "增大字体大小")
	if p.displayPreferences(false).FontSize != p.readingPreferences().FontSize+1 {
		t.Fatal("zoom")
	}
	connectionClick(t, tester, "全宽")
	if p.workspaceConversationWidth() != 0 {
		t.Fatal("width")
	}
	tester.Key(ui.Cmd, ui.Key0)
	tester.Frame()
	if p.termDeck.display.size != 0 {
		t.Fatal("zoom reset")
	}
	connectionClick(t, tester, "Current conversation actions")
	if err := tester.ChooseMenuItem("交接给智能体"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tester.Find("交接给智能体"); !ok {
		t.Fatal("handoff picker", tester.Texts())
	}
	saveGitReviewScreenshot(t, tester, "handoff.png")
}
