//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestWorkspaceDeveloperReselectRevealsConversation(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	tab := sidebarFixtureTab("same-tab")
	if _, err := service.ConversationTabs.Save(t.Context(), hub.ConversationTabSet{
		Scope: scope, Tabs: []hub.ConversationTab{tab}, ActiveTabID: tab.ID,
	}, 0); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	tester := workspaceShellTester(p, 1240, 850)
	p.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return p.workspaces.tabID == tab.ID && p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known
	})
	p.model.Draft = "保留同一条未发送草稿"
	p.markWorkspaceDraftEdited()
	generation := p.generation
	for _, tc := range []struct{ pane, id string }{
		{"bot", ""},
		{"automation-index", tab.ID},
	} {
		p.setPane(tc.pane)
		tester.Frame()
		p.openWorkspaceDeveloper(scope, tc.id, false)
		awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && tester.Focused("Message") })
		if p.pane != "" || p.generation != generation ||
			p.model.Draft != "保留同一条未发送草稿" || p.workspaces.tabID != tab.ID {
			t.Fatalf("reselect from %s did not restore the existing conversation: pane=%q focused=%v generation=%d", tc.pane, p.pane, tester.Focused("Message"), p.generation)
		}
	}
}

func TestWorkspaceDeveloperSidebarReturnNeedsNoAsyncReceipt(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	p.ctx = t.Context()
	tester := workspaceShellTester(p, 1136, 744)
	connectionClick(t, tester, "Switch to 编码工作台")
	p.refreshWorkspaceDeveloperRepositories()
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return len(p.workspaces.repositories) == 1 })
	connectionClick(t, tester, p.workspaces.repositories[0].Name)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.navLoading })
	connectionClick(t, tester, "main")
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && p.workspaces.scope == scope })
	connectionClick(t, tester, "新建会话")
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.workspaces.loading && p.workspaceDeveloperTab() != nil && tester.Focused("Message")
	})
	s := &p.workspaces
	epoch, revision := s.epoch, s.tabs.Revision
	connectionClick(t, tester, "Switch to 自动化值守")
	if p.pane != "automation-index" {
		t.Fatal("did not open automation workspace")
	}
	connectionClick(t, tester, "Switch to 编码工作台")
	if s.loading || s.epoch != epoch || p.pane != "" || !tester.Focused("Message") || p.workspaceDeveloperTab() == nil {
		t.Fatalf("returning to coding needs another receipt: loading=%v epoch=%d pane=%q focused=%v", s.loading, s.epoch, p.pane, tester.Focused("Message"))
	}
	// The mounted tree and tab are also still available on the coding
	// board. Either click returns immediately without scheduling a read.
	for _, label := range []string{s.tabs.Tabs[0].Title, "main"} {
		p.setPane("board")
		tester.Frame()
		connectionClick(t, tester, label)
		if s.loading || s.epoch != epoch || p.pane != "" || !tester.Focused("Message") {
			t.Fatalf("click %q needs another receipt: loading=%v epoch=%d pane=%q focused=%v", label, s.loading, s.epoch, p.pane, tester.Focused("Message"))
		}
	}
	tabs, err := service.ConversationTabs.Read(t.Context(), scope)
	if err != nil || tabs.Revision != revision {
		t.Fatal("returning to a mounted conversation rewrote its revision", err, tabs.Revision)
	}
	// A click on the tree while already in chat is still a refresh. It
	// must pick up a selection that was changed in a different window.
	other := sidebarFixtureTab("other-window")
	tabs.Tabs = append(tabs.Tabs, other)
	tabs.ActiveTabID = other.ID
	if _, err := service.ConversationTabs.Save(t.Context(), tabs, revision); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "main")
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !s.loading && s.tabID == other.ID })
}

func TestWorkspaceDeveloperRevealsChatWithoutClosingTerminal(t *testing.T) {
	if !localTerminalSupported {
		t.Skip("local terminal unavailable")
	}
	requireTerminalCore(t)
	prepareModelTerminalRenderer(t)
	t.Setenv("HOME", t.TempDir())
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	bound := createWorkspaceDeveloperSession(t, service, scope, "bound")
	p := NewNativePage(service)
	p.ctx = t.Context()
	t.Cleanup(func() { p.closeManagedTabs(); p.remoteTasks.Wait() })
	tester := workspaceShellTester(p, 1240, 850)
	p.workspace = scope.Path
	p.openLocalTerminal()
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.Focused("终端画面") })
	g := p.currentGroup()
	terminal := g.active
	p.setPane("bot")
	tester.Frame()
	p.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.workspaces.loading && p.detail.Session.ID == bound.Session.ID && tester.Focused("Message")
	})
	if g.active != nil || len(g.tabs) != 1 || g.tabs[0] != terminal {
		t.Fatal("opening the worktree from bot must show chat, keeping the terminal tab")
	}
	g.selectTab(terminal)
	tester.Frame()
	p.openWorkspaceDeveloper(scope, "bound", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return !p.workspaces.loading && tester.Focused("Message") })
	if g.active != nil {
		t.Fatal("reselecting a conversation must leave a full-width terminal")
	}
	g.selectTab(terminal)
	g.side = 1
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.Focused("终端画面") })
	p.openWorkspaceDeveloper(scope, "", false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.workspaces.loading && tester.Focused("Message") && terminal.view.input == nil
	})
	if g.active != terminal || g.side != 1 {
		t.Fatal("reselecting chat must preserve the terminal split")
	}
}

func TestWorkspaceDeveloperNewConversationInWorktree(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	bound := createWorkspaceDeveloperSession(t, service, scope, "existing")
	p := NewNativePage(service)
	p.ctx = t.Context()
	tester := workspaceShellTester(p, 1240, 850)
	connectionClick(t, tester, "Switch to 编码工作台")
	p.workspace = t.TempDir()
	p.model.Draft = "project home"
	p.acceptWorkspaceHomePermission(hub.PermissionAuto)
	p.markWorkspaceDraftEdited()
	p.setPane("bot")
	generation := p.generation
	p.newConversationInWorktree(scope)
	p.newConversationInWorktree(scope) // ignore a repeated click during the read
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.workspaces.loading && p.workspaces.scope == scope && p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known && tester.Focused("Message")
	})
	first := p.workspaces.tabID
	check := func(wantTabs int) {
		t.Helper()
		set, err := service.ConversationTabs.Read(t.Context(), scope)
		if err != nil || len(set.Tabs) != wantTabs || set.Tabs[0].SessionID != bound.Session.ID || set.ActiveTabID != p.workspaces.tabID {
			t.Fatal("changed existing conversation or appended to the wrong worktree", set, err)
		}
		if p.workspace != scope.Path || p.pane != "" || !p.sidebarTabsOpen(scope) || p.selected != "" || p.model.Draft != "" ||
			p.workspacePermissionPolicy() != hub.PermissionAsk || service.Runtime.HasActive() {
			t.Fatal("new conversation did not start in an isolated blank draft")
		}
	}
	check(2)
	if p.generation != generation+1 {
		t.Fatal("navigated through the previous session")
	}
	p.model.Draft = "first tab"
	p.markWorkspaceDraftEdited()
	p.setPane("automation-index")
	p.newConversationInWorktree(scope)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.busy && p.workspaces.tabID != first && tester.Focused("Message")
	})
	check(3)
	p.openWorkspaceDeveloper(scope, first, false)
	awaitWorkspaceDeveloper(t, p, tester, func() bool {
		return !p.workspaces.loading && p.model.Draft == "first tab"
	})
	p.startWorkspaceTask()
	awaitWorkspaceDeveloper(t, p, tester, func() bool { return p.model.Draft == "project home" })
	if p.workspacePermissionPolicy() != hub.PermissionAuto {
		t.Fatal("ordinary home lost its policy")
	}
}
