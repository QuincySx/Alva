//go:build desktop

package hubdesktop

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

func splitObserverFixture(t *testing.T) (*NativePage, *ui.Tester, hub.Session, hub.Session) {
	t.Helper()
	service := openDemoApp(t).Service
	create := func(name string) hub.Session {
		sess, err := service.Create(t.Context(), name, "")
		if err != nil {
			t.Fatal(err)
		}
		return sess
	}
	left, right := create("主控"), create("观察对象")
	p := NewNativePage(service)
	tester := ui.NewTester(p.Build, 1280, 820)
	p.selectSession(left.ID)
	waitWorkspace(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return p.selected == left.ID && p.detail.Session.ID == left.ID && s != nil && s.loaded
	})
	return p, tester, left, right
}

func TestSplitChatIdleObserverSeesExternalTurn(t *testing.T) {
	p, tester, left, right := splitObserverFixture(t)
	p.openSessionInSplitChat(right)
	waitWorkspace(t, p, tester, func() bool {
		return p.splitChat.sessionID == right.ID && p.splitChat.detailLoaded && !p.splitChat.polling && !p.splitChat.follow
	})
	p.splitChat.prompt = "未发送的评价"
	if _, err := p.Service.Submit(t.Context(), right.ID, "观察新进度-27", nil); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool {
		return tester.HasText("观察新进度-27") && p.splitChat.detail.Session.Status == engine.Succeeded
	})
	if p.selected != left.ID || p.splitChat.prompt != "未发送的评价" {
		t.Fatal("observer changed lead or draft")
	}
}

func TestSplitChatNewDraftStaysWithItsOwnMainSession(t *testing.T) {
	p, tester, left, right := splitObserverFixture(t)
	open := func() {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: splitChatPanelKind, Title: "分屏对话", BranchID: p.detail.Session.ActiveBranchID})
		tester.Frame()
	}
	switchTo := func(id string) {
		p.selectSession(id)
		waitWorkspace(t, p, tester, func() bool {
			s := p.workspaceResourceSession()
			return p.selected == id && p.detail.Session.ID == id && s != nil && s.loaded
		})
	}
	open()
	p.splitChat.prompt = " 甲的评审草稿\n"
	p.splitChat.targetKey = "draft-route-A"
	switchTo(right.ID)
	open()
	if p.splitChat.prompt != "" || p.splitChat.targetKey != "" {
		t.Errorf("second lead inherited draft %q, route %q", p.splitChat.prompt, p.splitChat.targetKey)
	}
	p.splitChat.prompt = "乙的草稿"
	switchTo(left.ID)
	open()
	if p.splitChat.prompt != " 甲的评审草稿\n" || p.splitChat.targetKey != "draft-route-A" {
		t.Fatalf("lost first draft %q, route %q", p.splitChat.prompt, p.splitChat.targetKey)
	}
}

func TestSplitChatNoFallbackWhenExplicitRouteDisappears(t *testing.T) {
	p, _, _, _ := splitObserverFixture(t)
	p.splitChat.targetKey = "retired-route"
	if target := p.splitChatSelectedTarget(); !hub.IsUnconfiguredTarget(target) {
		t.Fatalf("silently rerouted: %#v", target)
	}
}

func TestSplitChatClosingObserverLeavesPhysicalOwnerAlive(t *testing.T) {
	ctx := t.Context()
	service, _ := fixture(t)
	views, err := product.NewWorkspaceViewsService(service.Store.(hub.WorkspaceViewStore))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = views.Close(context.Background()) })
	service.WorkspaceViews = views
	g := &gatedEngine{gate: make(chan struct{}, 2), started: make(chan string, 2)}
	if err = service.Runtime.Register("alva", g); err != nil {
		t.Fatal(err)
	}
	left, err := service.Create(ctx, "主控", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	tester := ui.NewTester(p.Build, 1280, 820)
	p.selectSession(left.ID)
	waitWorkspace(t, p, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	right, err := p.Service.Create(ctx, "不间断的右侧任务", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.openSessionInSplitChat(right)
	waitWorkspace(t, p, tester, func() bool { return p.splitChat.detailLoaded })
	p.splitChat.prompt = "keep-the-owner"
	p.sendSplitChat(p.workspaceActiveResource())
	waitWorkspace(t, p, tester, func() bool {
		return p.splitChat.liveID != "" && p.splitChat.detail.Session.Status == hub.Running && !p.splitChat.sending
	})
	execID := p.splitChat.liveID
	// A late stop for a previous Turn must not retarget the replacement.
	p.splitChat.liveID = "already-finished"
	p.stopSplitChatExecution()
	waitWorkspace(t, p, tester, func() bool { return !p.splitChat.stopping && !p.splitChat.polling })
	if active, ok := p.Service.Turns.Active(right.ID); !ok || active != execID {
		t.Fatal("stale stop cancelled the new owner")
	}
	p.pollSplitChat()
	p.closeWorkspaceResource(p.splitChat.tabID)
	tester.Frame()
	if p.splitChat.tabID != "" || p.splitChat.cancel != nil || p.splitChat.polling || p.selected != left.ID {
		t.Fatal("observer did not detach cleanly")
	}
	if active, ok := p.Service.Turns.Active(right.ID); !ok || active != execID {
		t.Fatal("closing tab stopped a live execution")
	}
	g.gate <- struct{}{}
	waitWorkspace(t, p, tester, func() bool { _, ok := p.Service.Turns.Active(right.ID); return !ok })
	p.openSessionInSplitChat(right)
	waitWorkspace(t, p, tester, func() bool {
		return p.splitChat.detailLoaded && p.splitChat.detail.Session.Status == engine.Succeeded && tester.HasText("answer to keep-the-owner")
	})
	if p.selected != left.ID || len(g.started) != 1 {
		t.Fatal("reattaching moved the lead or replayed the worker")
	}
}

func TestSplitChatLateReadCannotReplaceNewerSelection(t *testing.T) {
	p, tester, left, right := splitObserverFixture(t)
	other, err := p.Service.Create(t.Context(), "切换后的会话", "")
	if err != nil {
		t.Fatal(err)
	}
	p.openSessionInSplitChat(right)
	tab := p.workspaceActiveResource()
	for range 16 {
		p.selectSplitChatSession(tab, other.ID, other.Title)
		p.splitChat.prompt = "目标乙"
		p.selectSplitChatSession(tab, right.ID, right.Title)
		p.splitChat.prompt = "目标甲"
	}
	p.selectSplitChatSession(tab, other.ID, other.Title)
	waitWorkspace(t, p, tester, func() bool { return p.splitChat.detailLoaded })
	if p.selected != left.ID || p.splitChat.detail.Session.ID != other.ID || p.splitChat.prompt != "目标乙" || tab.URI != splitChatURIPrefix+other.ID {
		t.Fatal("stale observation took over")
	}
	// A foreground failure must survive a successful observer poll.
	p.splitChat.problem = "提交失败"
	p.pollSplitChat()
	waitWorkspace(t, p, tester, func() bool { return !p.splitChat.polling })
	if p.splitChat.problem != "提交失败" {
		t.Fatal("background refresh erased operation error")
	}
}

func TestSplitChatCatchesUpAfterBurstAndRespectsManualHistory(t *testing.T) {
	p, tester, _, right := splitObserverFixture(t)
	p.openSessionInSplitChat(right)
	v := &p.splitChat
	waitWorkspace(t, p, tester, func() bool { return v.detailLoaded })
	submit := func(prompt string) {
		if _, err := p.Service.Submit(t.Context(), right.ID, prompt, nil); err != nil {
			t.Fatal(err)
		}
		waitWorkspace(t, p, tester, func() bool { _, ok := p.Service.Turns.Active(right.ID); return !ok })
	}
	submit("积压页-42")
	// The previous read hit the bounded forward page limit.
	v.window.ApplyNewer(product.TranscriptChunk{More: true})
	v.follow = true
	waitWorkspace(t, p, tester, func() bool { return !v.window.MoreAfter() && tester.HasText("积压页-42") })
	first := v.window.Last()
	v.window.ApplyNewer(product.TranscriptChunk{More: true})
	v.paused = true
	submit("后到的消息-75")
	p.refreshSplitChat(false)
	waitWorkspace(t, p, tester, func() bool { return !v.polling })
	if v.window.Last() != first || !v.paused || tester.HasText("后到的消息-75") {
		t.Fatal("reading older history jumped unexpectedly")
	}
	tester.Advance(time.Second)
	tester.Frame()
	saveSessionScreenshot(t, tester, "split-chat-return.png")
	if err := tester.Click("Show latest split chat messages"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !v.paused && v.window.Last() > first && tester.HasText("后到的消息-75") })
}

func TestSplitChatDelayedFirstTurnKeepsDraftAndBindingOnCorrectTab(t *testing.T) {
	p, tester, left, right := splitObserverFixture(t)
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: splitChatPanelKind, Title: "分屏对话", BranchID: p.detail.Session.ActiveBranchID})
	p.splitChat.prompt = "原样保留这条消息 "
	key := p.splitChat.draftKey()
	p.selectSession(right.ID)
	waitWorkspace(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return s != nil && s.loaded && p.detail.Session.ID == right.ID
	})
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: splitChatPanelKind, Title: "分屏对话", BranchID: p.detail.Session.ActiveBranchID})
	p.splitChat.prompt = "第二个主会话"
	created, err := p.Service.Create(t.Context(), "已创建的目标", "")
	if err != nil {
		t.Fatal(err)
	}
	p.finishSplitChatSend(key, "原样保留这条消息", created.ID, hub.ErrSessionBusy)
	if p.splitChat.prompt != "第二个主会话" || p.splitChat.sessionID != "" || p.splitChat.problem != "" {
		t.Fatal("late receipt changed the current composer")
	}
	p.selectSession(left.ID)
	waitWorkspace(t, p, tester, func() bool { return p.splitChat.detailLoaded && p.splitChat.sessionID == created.ID })
	if p.splitChat.prompt != "原样保留这条消息 " || p.splitChat.problem == "" {
		t.Fatal("retry lost its original target or draft")
	}
}
