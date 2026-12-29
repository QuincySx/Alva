//go:build desktop

package hubdesktop

import (
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceConversationTabsFitAndSwitch(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	first, second, long := sidebarFixtureTab("first"), sidebarFixtureTab("second"), sidebarFixtureTab("long")
	first.Title, second.Title, long.Title = "新会话 1", "新会话 2", "检查工作区新建会话时的标题栏和关闭按钮"
	_, err := service.ConversationTabs.Save(t.Context(), hub.ConversationTabSet{
		Scope: scope, Tabs: []hub.ConversationTab{first, second, long}, ActiveTabID: second.ID,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.openWorkspaceDeveloper(scope, "", false)
	width := float32(196)
	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.drainUpdates()
		p.applyPreferences(c)
		workspaceShell(c).Children(func() {
			ui.Column(c).Width(width).Gap(workspaceHeaderGap).Children(func() {
				workspaceColumnToolbar(c, "header", "Workspace header", 0, 0, func() {
					p.buildWorkspaceConversationTabs(c)
					p.quickButton(c, false)
				})
				workspaceMainSurface(c, "main", "Conversation")
			})
		})
	}, 208, 110)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.tabID == second.ID })
	checkTab := func(tab hub.ConversationTab, active bool) ui.Rect {
		t.Helper()
		strip, _ := tester.Find("Conversation tabs")
		choose, ok := tester.Access("Select conversation " + tab.ID)
		closeBox, closeOK := tester.Find("Archive conversation " + tab.ID)
		r := choose.Bounds
		if !ok || !closeOK || choose.Role != ui.RoleTab || choose.Selected != active {
			t.Errorf("conversation %s missing or incorrect selection: %v %v %v", tab.ID, ok, closeOK, choose.Selected)
		}
		if r.H != 28 || r.W < 24 || r.X < strip.X || r.X+r.W > closeBox.X ||
			closeBox.W != 24 || closeBox.H != 28 || closeBox.X+closeBox.W > strip.X+strip.W {
			t.Errorf("conversation %s does not fit strip %+v: select=%+v close=%+v", tab.ID, strip, r, closeBox)
		}
		want := ""
		if tab.ID == long.ID {
			want = long.Title
		}
		if choose.Description != want {
			t.Errorf("conversation %s tooltip %q, want %q", tab.ID, choose.Description, want)
		}
		return r
	}
	strip, _ := tester.Find("Conversation tabs")
	tester.Move(strip.X+32, strip.Y+15)
	tester.Advance(time.Second)
	tester.Frame()
	saveChatScreenshot(t, tester, "tabs-narrow.png")
	checkTab(second, true)
	if _, ok := tester.Find("Select conversation first"); ok {
		t.Error("inactive tab pushed current tab off screen")
	}
	tester.Move(0, 0)
	width = 540
	tester.SetSize(552, 110)
	tester.Frame()
	saveChatScreenshot(t, tester, "tabs-wide.png")
	a, b, c := checkTab(first, false), checkTab(second, true), checkTab(long, false)
	if !(a.X < b.X && b.X < c.X) {
		t.Fatal("changed tab order", a, b, c)
	}
	tester.SetDark(true)
	tester.Frame()
	saveChatScreenshot(t, tester, "tabs-wide-dark.png")
	tester.SetDark(false)
	// A neighboring pane can consume space without resizing the window.
	width = 330
	tester.Frame()
	checkTab(first, false)
	checkTab(second, true)
	if _, ok := tester.Find("Select conversation long"); ok {
		t.Error("partially visible third tab after pane resize")
	}
	width = 132
	tester.Frame()
	if _, ok := tester.Find("Select conversation second"); ok {
		t.Error("partial tab beside history control")
	}
	if _, ok := tester.Find("Find worktree conversation"); !ok {
		t.Error("history unavailable when no tab fits")
	}
	width = 196
	tester.SetSize(392, 234)
	for _, locked := range []*bool{&p.busy, &p.workspaces.loading} {
		*locked = true
		tester.Frame()
		for _, label := range []string{"Select conversation second", "Archive conversation second", "Find worktree conversation"} {
			if control, ok := tester.Access(label); !ok || !control.Disabled {
				t.Errorf("%s must stay disabled while loading or busy", label)
			}
		}
		*locked = false
	}
	tester.Frame()
	if err := tester.Click("Find worktree conversation"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	saveChatScreenshot(t, tester, "tabs-menu.png")
	if entry, ok := tester.Access("Restore conversation first"); !ok || entry.Description != "" {
		t.Error("history must show the hidden short title without a duplicate tooltip")
	}
	if err := tester.Click("Restore conversation long"); err != nil {
		t.Fatal(err)
	}
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.busy && p.workspaces.tabID == long.ID })
	tester.SetSize(208, 110)
	tester.Move(strip.X+32, strip.Y+15)
	tester.Advance(time.Second)
	tester.Frame()
	saveChatScreenshot(t, tester, "tabs-long.png")
	checkTab(long, true)
}

func TestWorkspaceConversationTabsWithTerminals(t *testing.T) {
	if !localTerminalSupported {
		t.Skip("local terminal unavailable")
	}
	requireTerminalCore(t)
	t.Setenv("HOME", t.TempDir())
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	first, second := sidebarFixtureTab("first"), sidebarFixtureTab("second")
	first.Title, second.Title = "新会话 1", "新会话 2"
	if _, err := service.ConversationTabs.Save(t.Context(), hub.ConversationTabSet{
		Scope: scope, Tabs: []hub.ConversationTab{first, second}, ActiveTabID: second.ID,
	}, 0); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	t.Cleanup(func() { p.closeManagedTabs(); p.remoteTasks.Wait() })
	p.openWorkspaceDeveloper(scope, "", false)
	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.drainUpdates()
		p.applyPreferences(c)
		workspaceShell(c).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(workspaceHeaderGap).Children(func() {
				p.buildWorkspaceHeader(c, false, false)
				workspaceMainSurface(c, "main", "Conversation")
			})
		})
	}, 720, 110)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.tabID == second.ID })
	for range 2 {
		p.launchTerminalIn(scope.Path, workbench.CLILaunch{})
		p.showDeckChat()
	}
	tester.Frame()
	if _, ok := tester.Find("Select hc-2"); !ok {
		t.Fatal("full terminal tabs missing", p.problem)
	}
	tester.SetSize(360, 110)
	tab, ok := tester.Access("Select conversation second")
	closeBox, closeOK := tester.Find("Archive conversation second")
	if !ok || !tab.Selected || !closeOK || closeBox.W != 24 || closeBox.X < tab.Bounds.X+tab.Bounds.W {
		t.Fatal("terminal tabs squeezed the active conversation", tab, closeBox)
	}
	saveChatScreenshot(t, tester, "tabs-with-terminals.png")
	if err := tester.Click("Terminal list"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("终端 2"); err != nil {
		t.Fatal(err)
	}
	if r := activeTestTab(p); r == nil || r.tabKey != "hc-2" {
		t.Fatal("overflow menu did not switch to the requested terminal")
	}
}
