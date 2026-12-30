//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
)

func workerThreadFixture(t *testing.T, s *product.HubService, lead string) (hub.TeamRun, hub.Worker, hub.Worker) {
	t.Helper()
	ctx := t.Context()
	team, err := s.Teams.Store.CreateTeam(ctx, lead)
	if err != nil {
		t.Fatal(err)
	}
	add := func(name string) hub.Worker {
		w, e := s.AddWorker(ctx, lead, team.Team.ID, name, s.DefaultTarget, true)
		if e != nil {
			t.Fatal(e)
		}
		return w
	}
	a, b := add("库存核对"), add("出库复核")
	send := func(from, to, msg string) {
		if _, e := s.Teams.Store.(hub.TeamMailboxStore).PostTeamMessage(ctx, lead, team.Team.ID, from, to, "", msg); e != nil {
			t.Fatal(e)
		}
	}
	send(hub.TeamLead, b.ID, "无关密信")
	send(a.ID, b.ID, "库位 A12 可发 27 箱")
	send(b.ID, a.ID, "已复核，请通知主控。")
	send(a.ID, hub.TeamLead, "核对完毕，可以发货。")
	send(hub.TeamLead, "", "各组按批次出库。")
	return team.Team, a, b
}

func TestSplitChatMemberMailNeverSubmitsWorkerTasks(t *testing.T) {
	p, view, lead, _ := splitObserverFixture(t)
	team, a, b := workerThreadFixture(t, p.Service, lead.ID)
	p.openSessionInSplitChat(hub.Session{ID: a.SessionID, Title: a.Name})
	waitWorkspace(t, p, view, func() bool { return p.splitChat.binding.WorkerID == a.ID })
	view.Advance(time.Second)
	view.Frame()
	if _, ok := view.Find("Worker message"); !ok {
		t.Fatal("no lead-to-worker mailbox")
	}
	waitWorkspace(t, p, view, func() bool { return view.HasText("已复核，请通知主控。") })
	if p.selected != lead.ID || view.HasText("无关密信") || !view.HasText("各组按批次出库。") || !view.HasText("库位 A12 可发 27 箱") || !view.HasText("核对完毕，可以发货。") {
		t.Fatal(view.Texts())
	}
	if _, ok := view.Find("Send split chat"); ok {
		t.Fatal("monitor exposed ordinary submit")
	}
	companionType(t, view, "Worker message", "留 3 箱做抽检")
	if err := view.Click("Send worker note"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return view.HasText("留 3 箱做抽检") })
	check := func() bool {
		snap, err := p.Service.WorkerThread(t.Context(), lead.ID, team.ID, a.ID, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.Page.Messages) != 5 {
			return false
		}
		message := snap.Page.Messages[4]
		return message.FromWorkerID == hub.TeamLead && message.ToWorkerID == a.ID && message.Body == "留 3 箱做抽检" && !snap.Pump.Active && snap.Page.Member.TaskID == "" && !p.Service.Runtime.HasActive()
	}
	if !check() {
		t.Fatal("note missing, misdirected, or started execution")
	}
	saveSessionScreenshot(t, view, "split-thread.png")
	if err := view.Click("Show worker execution"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return p.splitChat.detailLoaded })
	if _, ok := view.Find("Worker message"); ok {
		t.Fatal("writable execution transcript")
	}
	if err := view.Click("Show worker messages"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	companionType(t, view, "Worker message", "A 的私有草稿")
	p.openSessionInSplitChat(hub.Session{ID: b.SessionID, Title: b.Name})
	waitWorkspace(t, p, view, func() bool { return p.splitChat.binding.WorkerID == b.ID && view.HasText("无关密信") })
	if strings.Contains(strings.Join(view.Texts(), " "), "A 的私有草稿") || view.HasText("留 3 箱做抽检") {
		t.Fatal("mixed member state")
	}
	p.openSessionInSplitChat(hub.Session{ID: a.SessionID, Title: a.Name})
	waitWorkspace(t, p, view, func() bool { return p.splitChat.binding.WorkerID == a.ID && view.HasText("留 3 箱做抽检") })
	if p.splitChat.thread.note.body != "A 的私有草稿" {
		t.Fatal("lost recipient draft")
	}
	if !check() {
		t.Fatal("switching tabs replayed a note")
	}
}

func TestSplitChatWorkerMailOlderAndNewer(t *testing.T) {
	p, view, lead, _ := splitObserverFixture(t)
	team, a, b := workerThreadFixture(t, p.Service, lead.ID)
	store := p.Service.Teams.Store.(hub.TeamMailboxStore)
	post := func(i int) {
		if _, err := store.PostTeamMessage(t.Context(), lead.ID, team.ID, b.ID, a.ID, "", fmt.Sprintf("复核 %03d", i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 60; i++ {
		post(i)
	}
	p.openSessionInSplitChat(hub.Session{ID: a.SessionID, Title: a.Name})
	waitWorkspace(t, p, view, func() bool { return p.splitChat.binding.WorkerID == a.ID })
	view.Advance(time.Second)
	view.Frame()
	if _, ok := view.Find("Worker message"); !ok {
		t.Fatal("member mailbox not mounted")
	}
	waitWorkspace(t, p, view, func() bool { return view.HasText("复核 060") })
	if view.HasText("复核 044") {
		t.Fatal("unbounded tail")
	}
	for i := 61; i <= 98; i++ {
		post(i)
	}
	waitWorkspace(t, p, view, func() bool { return view.HasText("复核 098") })
	if p.selected != lead.ID || view.HasText("无关密信") {
		t.Fatal("unrelated conversation visible")
	}
	v := p.splitChat.thread
	if len(v.items) != workerThreadLimit || !v.moreBefore {
		t.Fatalf("unbounded view %d", len(v.items))
	}
	for i := 1; i < len(v.items); i++ {
		if v.items[i-1].Sequence >= v.items[i].Sequence {
			t.Fatal("unordered/duplicate catch-up")
		}
	}
	v.scroll.Y = 0
	view.Frame()
	if err := view.Click("Load older worker messages"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return v.browsing && v.cancel == nil })
	prev := v.newest()
	post(99)
	v.next = time.Time{}
	waitWorkspace(t, p, view, func() bool { return v.unseen && v.cancel == nil })
	if prev != v.newest() || prev >= 99 || len(v.items) > workerThreadLimit {
		t.Fatal("history moved while browsing")
	}
	if err := view.Click("Show latest worker messages"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return !v.browsing && !v.unseen && view.HasText("复核 099") })
	if len(v.items) != 16 {
		t.Fatal("latest failed to resume bounded view")
	}
}

func TestSplitChatWorkerEntryFromTeam(t *testing.T) {
	p, view, lead, _ := splitObserverFixture(t)
	_, a, _ := workerThreadFixture(t, p.Service, lead.ID)
	p.openTeam()
	waitWorkspace(t, p, view, func() bool { return p.pane == "team" && !p.paneBusy && len(p.team.Workers) == 2 })
	view.Advance(time.Second)
	view.Frame()
	if err := view.Click(a.Name + " · " + string(a.Lifecycle)); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return p.teamWorker == a.ID && !p.paneBusy })
	view.Advance(time.Second)
	view.Frame()
	saveSessionScreenshot(t, view, "split-trigger.png")
	if err := view.Click("Monitor worker in split chat"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return p.pane == "" && p.splitChat.thread != nil && p.splitChat.thread.writable() })
	if p.selected != lead.ID || p.splitChat.thread.addr.worker != a.ID || p.splitChat.window != nil {
		t.Fatal("lost lead or loaded an execution timeline for a mailbox")
	}
}

func TestPrivatePanelReadsWorkerThreadWithoutLeavingBot(t *testing.T) {
	p, s, _, root := botPageFixture(t)
	ctx := t.Context()
	bot, err := s.SaveCompanionProfile(ctx, hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Name: "出库总助", Role: "核对发货", Enabled: true, Workspace: root, Target: s.DefaultTarget, PermissionPolicy: hub.PermissionAsk}, 0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.OpenCompanion(ctx, bot.OwnerID, bot.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	team, a, b := workerThreadFixture(t, s, c.SessionID)
	v := &p.companions
	v.loaded = true
	v.profiles = []hub.CompanionProfile{bot}
	p.setPane("companions")
	p.selectWorkspaceCompanion(bot)
	view := workspaceShellTester(p, 1330, 858)
	settleBotPage(t, view, p, func() bool { return !v.busy && p.selected == c.SessionID && !p.busy })
	if err := view.Click("Toggle bot activity panel"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return !v.privatePanel.loading && len(p.visibleBotOverview().Workers) == 2 })
	view.Advance(time.Second)
	view.Frame()
	if err := view.Click("Message worker " + a.Name); err != nil {
		t.Fatal(err)
	}
	thread := func() bool { return v.privatePanel.thread != nil && v.privatePanel.thread.writable() }
	settleBotPage(t, view, p, thread)
	if view.HasText("无关密信") || !view.HasText("已复核，请通知主控。") {
		t.Fatal(view.Texts())
	}
	companionType(t, view, "Worker message", "请保留单据")
	if err := view.Click("Send worker note"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return thread() && len(v.privatePanel.thread.items) == 5 })
	if p.selected != c.SessionID || v.profile.ID != bot.ID || p.pane != "companions" || s.Runtime.HasActive() {
		t.Fatal("lead changed after posting")
	}
	view.Advance(time.Second)
	view.Frame()
	view.Move(2, 2)
	view.Advance(time.Second)
	view.Frame()
	saveSessionScreenshot(t, view, "private-thread.png")
	main, mok := view.Find("Send companion message")
	side, sok := view.Find("Send worker note")
	if !mok || !sok || main.H != side.H || main.W != side.W || main.Y-side.Y > 1 || side.Y-main.Y > 1 {
		t.Errorf("Bot and worker send actions main=%+v side=%+v", main, side)
	}
	view.SetSize(846, 650)
	view.Frame()
	saveSessionScreenshot(t, view, "private-thread-narrow.png")
	threadPane, _ := view.Find("Worker thread")
	if more, ok := view.Find("More companion actions"); !ok || more.X+more.W > threadPane.X {
		t.Errorf("toolbar crosses divider %+v %+v", more, threadPane)
	}
	if name, ok := view.Find("Current companion name"); !ok || name.W < 72 {
		t.Errorf("bot name squeezed %+v", name)
	}
	if scroll := v.privatePanel.thread.scroll; scroll.MaxY-scroll.Y > 1 {
		t.Errorf("lost bottom on resize %+v", scroll)
	}
	if main, ok := view.Find("Send companion message"); ok && main.X+main.W >= threadPane.X {
		t.Errorf("private send action behind member pane %+v %+v", main, threadPane)
	}
	if right, ok := view.Find("Send worker note"); !ok || right.X+right.W > 846 || right.Y+right.H > 650 {
		t.Fatalf("member action off-screen %+v", right)
	}
	view.SetSize(706, 610)
	view.Frame()
	if _, ok := view.Find("Companion message"); ok {
		t.Fatal("split detail too narrow to use")
	}
	if btn, ok := view.Find("Close bot activity panel"); !ok || btn.X+btn.W > 706 {
		t.Fatal("compact mail cannot be dismissed")
	}
	view.SetSize(1330, 858)
	view.Frame()
	if err := view.Click("Return to worker list"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return v.privatePanel.thread == nil })
	if err := view.Click("Message worker " + b.Name); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, thread)
	if view.HasText("请保留单据") || !view.HasText("无关密信") {
		t.Fatal("other worker's mail visible")
	}
	if err := view.Click("Close bot activity panel"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if v.privatePanel.thread != nil || v.privatePanel.open {
		t.Fatal("hidden observer retained")
	}
	tally, err := s.WorkerThread(ctx, c.SessionID, team.ID, a.ID, 0, 0)
	if err != nil || len(tally.Page.Messages) != 5 {
		t.Fatal("worker notes were lost", err)
	}
}

func TestSplitChatWorkerWaitingNoteDoesNotResolveOrResume(t *testing.T) {
	p, s, lead, _ := botPageFixture(t)
	ctx := t.Context()
	team, a, _ := workerThreadFixture(t, s, lead.ID)
	s.Runtime.Register(s.DefaultTarget.EngineID, &botTestEngine{id: s.DefaultTarget.EngineID, run: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Waiting, SessionID: botNativeID(req), Wait: &engine.WaitCheckpoint{Revision: 1, Requests: 1, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}})
	}})
	if _, err := s.Teams.EnqueueWorker(ctx, lead.ID, team.ID, a.ID, "请确认仓库操作", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Teams.Resume(ctx, lead.ID, team.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	view := workspaceShellTester(p, 1240, 820)
	waitWorkspace(t, p, view, func() bool {
		r := p.workspaceResourceSession()
		return !s.Teams.Status(a.ID).Active && r != nil && r.loaded
	})
	p.openSessionInSplitChat(hub.Session{ID: a.SessionID, Title: a.Name})
	waitWorkspace(t, p, view, func() bool {
		_, ok := view.Find("Resolve worker request")
		return ok && p.splitChat.thread != nil && p.splitChat.thread.writable()
	})
	view.Advance(time.Second)
	view.Frame()
	companionType(t, view, "Worker message", "等主控审批")
	if err := view.Click("Send worker note"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return len(p.splitChat.thread.items) == 5 })
	view.Move(2, 2)
	view.Frame()
	saveSessionScreenshot(t, view, "split-waiting.png")
	if err := view.Click("Resolve worker request"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return p.selected == a.SessionID && p.detail.Session.ID == a.SessionID && !p.busy })
	items, err := s.TeamPendingInteractions(ctx, lead.ID)
	if err != nil || len(items) != 1 || items[0].WorkerID != a.ID || p.detail.Session.Status != engine.Waiting || s.Runtime.HasActive() {
		t.Fatalf("note or navigation handled wait %+v %v", items, err)
	}
}

func TestWorkspaceBotMonitorDoesNotReplaceSelectedLead(t *testing.T) {
	p, s, lead, _ := botPageFixture(t)
	_, a, _ := workerThreadFixture(t, s, lead.ID)
	view := workspaceShellTester(p, 1350, 820)
	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.pane == "companions" && !p.companions.busy && p.companions.loaded })
	if err := view.Click("总控台"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.companions.kind == "overview" && len(p.visibleBotOverview().Workers) == 2 })
	view.Advance(time.Second)
	view.Frame()
	if err := view.Click("Monitor worker " + a.Name); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, view, func() bool { return view.HasText("已复核，请通知主控。") })
	if p.selected != lead.ID || p.pane != "companions" || p.companions.kind != "overview" || p.activeMode().ID != hub.ModeIDTeam {
		t.Fatalf("monitor lost the control center: %q %q", p.pane, p.selected)
	}
	view.Move(2, 2)
	view.Advance(time.Second)
	view.Frame()
	saveSessionScreenshot(t, view, "overview-thread.png")
	if err := view.Click("Return to worker list"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if _, ok := view.Find("Worker message"); ok || !view.HasText("协作执行") {
		t.Fatal("monitor not closed")
	}
}

func TestSplitChatShowsWhyMemberHasNotStarted(t *testing.T) {
	p, view, lead, _ := splitObserverFixture(t)
	team, a, b := workerThreadFixture(t, p.Service, lead.ID)
	ctx, teams := t.Context(), p.Service.Teams
	if _, err := teams.EnqueueWorker(ctx, lead.ID, team.ID, a.ID, "预留出库单", nil); err != nil {
		t.Fatal(err)
	}
	if claim, err := teams.Store.ClaimWorkerTask(ctx, lead.ID, team.ID, a.ID); err != nil || claim.Claim == nil {
		t.Fatal("reserve", err)
	}
	if _, err := teams.EnqueueWorker(ctx, lead.ID, team.ID, b.ID, "核对出库单", nil); err != nil {
		t.Fatal(err)
	}
	if err := teams.Resume(ctx, lead.ID, team.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := teams.Stop(context.Background(), lead.ID, team.ID, b.ID); err != nil {
			t.Error(err)
		}
	}()
	p.openSessionInSplitChat(hub.Session{ID: b.SessionID, Title: b.Name})
	waitWorkspace(t, p, view, func() bool {
		return p.splitChat.thread != nil && p.splitChat.thread.snapshot.Pump.BlockedOn == hub.WorkerBlockResources
	})
	view.Advance(time.Second)
	view.Frame()
	if !view.HasText("等待资源") {
		t.Fatal(view.Texts())
	}
	saveSessionScreenshot(t, view, "split-blocked.png")
	overview := product.BotOverviewSnapshot{Workers: []product.BotWorkerItem{{PumpActive: true, BlockedOn: hub.WorkerBlockDependency}}}
	if text, _ := botWorkerStatusBadge(overview.Workers[0]); text != "等待前置任务" || botHeaderStatus(overview) != "排队中" || !botOverviewIsActive(overview) {
		t.Fatal(text, botHeaderStatus(overview))
	}
	overview.Workers = append(overview.Workers, product.BotWorkerItem{PumpActive: true})
	if botHeaderStatus(overview) != "运行中" {
		t.Fatal(botHeaderStatus(overview))
	}
}

func TestBotCheckProgressBetweenLiveMembers(t *testing.T) {
	for state, want := range map[string]string{
		"check_requested": "主控已提问", "check_in": "待主控答复",
		"supervisor_requested": "主管已提问", "supervisor_check": "待主管答复",
		"": "运行中",
	} {
		item := product.BotWorkerItem{PumpActive: true, TaskStatus: hub.Running, WaitState: state}
		if got, _ := botWorkerStatusBadge(item); got != want {
			t.Errorf("status %q displayed as %q, want %q", state, got, want)
		}
	}
}
