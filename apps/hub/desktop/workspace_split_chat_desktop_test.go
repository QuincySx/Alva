//go:build desktop

package hubdesktop

import (
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestSplitChatOpensExistingSessionAndSendsIndependently(t *testing.T) {
	app := openDemoApp(t)
	service := app.Service
	left, err := service.Create(t.Context(), "左侧主会话", "")
	if err != nil {
		t.Fatal(err)
	}
	right, err := service.Create(t.Context(), "右侧参考会话", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Submit(t.Context(), left.ID, "left-hello", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Submit(t.Context(), right.ID, "right-hello", nil); err != nil {
		t.Fatal(err)
	}

	p := NewNativePage(service)
	tester := ui.NewTester(p.Build, 1280, 820)
	waitWorkspace(t, p, tester, func() bool {
		ld, err1 := service.Workspace().Detail(t.Context(), left.ID)
		rd, err2 := service.Workspace().Detail(t.Context(), right.ID)
		return err1 == nil && err2 == nil && ld.Session.Status == engine.Succeeded && rd.Session.Status == engine.Succeeded
	})

	p.selectSession(left.ID)
	waitWorkspace(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return p.selected == left.ID && p.detail.Session.ID == left.ID && s != nil && s.loaded
	})

	// Open the second session inside right-pane Split Chat without changing the left session.
	p.openSessionInSplitChat(right)
	waitWorkspace(t, p, tester, func() bool {
		return p.splitChat.sessionID == right.ID && p.splitChat.detailLoaded && len(p.splitChat.blocks) > 0 && tester.HasText("right-hello")
	})
	if p.selected != left.ID {
		t.Fatalf("left session changed to %q, want %q", p.selected, left.ID)
	}
	activeTab := p.workspaceActiveResource()
	if activeTab == nil || activeTab.Kind != splitChatPanelKind || activeTab.URI != splitChatURIPrefix+right.ID {
		t.Fatalf("unexpected split chat tab: %+v", activeTab)
	}

	// Send a follow-up directly from the Split Chat composer.
	p.splitChat.prompt = "split-followup"
	tester.Advance(time.Second)
	tester.Frame()
	saveSessionScreenshot(t, tester, "split-chat-active.png")
	if err := tester.Click("Send split chat"); err != nil {
		t.Fatalf("click Send split chat: %v", err)
	}
	waitWorkspace(t, p, tester, func() bool {
		p.tickWorkspacePanels()
		return tester.HasText("split-followup") && p.splitChat.detail.Session.Status == engine.Succeeded && !p.splitChat.sending
	})
	if p.selected != left.ID {
		t.Fatalf("sending in split chat changed left session to %q", p.selected)
	}
	// Left transcript should not contain the right-pane follow-up.
	leftChunk, err := service.Transcripts.Tail(t.Context(), left.ID)
	if err != nil {
		t.Fatal(err)
	}
	leftWin := product.NewTranscriptWindow(0)
	leftWin.Reset(leftChunk)
	for _, b := range leftWin.Blocks() {
		if strings.Contains(b.Text, "split-followup") {
			t.Fatalf("split chat prompt leaked into left session: %+v", b)
		}
	}
}

func TestSplitChatStartsNewSessionAndPromotesToMain(t *testing.T) {
	app := openDemoApp(t)
	service := app.Service
	left, err := service.Create(t.Context(), "主对话", "")
	if err != nil {
		t.Fatal(err)
	}

	p := NewNativePage(service)
	tester := ui.NewTester(p.Build, 1280, 820)
	p.selectSession(left.ID)
	waitWorkspace(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return p.selected == left.ID && p.detail.Session.ID == left.ID && s != nil && s.loaded
	})

	// Open an empty Split Chat tab and start a brand-new conversation from it.
	p.openWorkspaceResource(hub.WorkspaceTab{
		Kind:     splitChatPanelKind,
		Title:    "分屏对话",
		BranchID: p.detail.Session.ActiveBranchID,
	})
	tester.Frame()
	if !tester.HasText("分屏对话") {
		t.Fatalf("expected split chat empty state, got %v", tester.Texts())
	}

	p.splitChat.prompt = "hello-from-split"
	tester.Advance(time.Second)
	tester.Frame()
	if err := tester.Click("Send split chat"); err != nil {
		t.Fatalf("click Send split chat: %v", err)
	}
	waitWorkspace(t, p, tester, func() bool {
		p.tickWorkspacePanels()
		return p.splitChat.sessionID != "" && p.splitChat.sessionID != left.ID && tester.HasText("hello-from-split") && p.splitChat.detail.Session.Status == engine.Succeeded
	})
	createdID := p.splitChat.sessionID
	if p.selected != left.ID {
		t.Fatalf("left session should remain %q, got %q", left.ID, p.selected)
	}

	// Promote the right-pane conversation into the main left pane.
	if err := tester.Click("Open split chat in main pane"); err != nil {
		t.Fatalf("click promote split chat: %v", err)
	}
	waitWorkspace(t, p, tester, func() bool {
		return p.selected == createdID
	})
}

func TestSelectSessionInsideAlvaBotKeepsRightResourcePaneSuppressed(t *testing.T) {
	app := openDemoApp(t)
	service := app.Service
	s1, err := service.Create(t.Context(), "测试会话", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.setPane("companions")
	p.selectSession(s1.ID)
	if !p.resources.suppressed {
		t.Fatalf("expected resources.suppressed to remain true while on pane %q", p.pane)
	}
	if p.workspaceResourcesVisible() {
		t.Fatal("right resource pane should remain hidden while Alva Bot pane is active")
	}
}
