//go:build desktop

package hubdesktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/artideck"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/egoist/mygo/ui"
)

type botTestEngine struct {
	id  string
	run func(ctx context.Context, req engine.Request, emit func(engine.Event) error) error
}

func botNativeID(req engine.Request) string {
	if req.ResumeSession != "" {
		return req.ResumeSession
	}
	return "native-" + req.OwnerID
}

func (e *botTestEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{DurableWaits: true}
}

func (e *botTestEngine) Execute(ctx context.Context, req engine.Request, emit func(engine.Event) error) error {
	if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: botNativeID(req)}); err != nil {
		return err
	}
	if e.run != nil {
		return e.run(ctx, req, emit)
	}
	return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: botNativeID(req)})
}

func (e *botTestEngine) Cancel(context.Context, string) error { return nil }
func (e *botTestEngine) RespondPermission(context.Context, string, string, engine.PermissionDecision) error {
	return nil
}

func settleBotPage(t *testing.T, view *ui.Tester, p *NativePage, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		v := p.botState()
		if !v.loading && !v.acting && !v.publishing && (ready == nil || ready()) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	view.Frame()
	if ready != nil && !ready() {
		v := p.botState()
		t.Fatalf("Alva Bot view did not settle: loaded=%v loading=%v acting=%v publishing=%v problem=%q notice=%q pane=%q selected=%q",
			v.loaded, v.loading, v.acting, v.publishing, v.problem, v.notice, p.pane, p.selected)
	}
}

func saveBotTestPNG(t *testing.T, view *ui.Tester, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	encodeErr := png.Encode(f, view.Image())
	closeErr := f.Close()
	if encodeErr != nil || closeErr != nil {
		t.Fatal(encodeErr, closeErr)
	}
}

func botPageFixture(t *testing.T) (*NativePage, *product.HubService, hub.Session, string) {
	t.Helper()
	ctx := context.Background()
	directory := filepath.Join(t.TempDir(), "private")
	store, err := productstore.Open(ctx, filepath.Join(directory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := session.Open(ctx, filepath.Join(directory, "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	runtime := hub.NewWithWaits(store)
	t.Cleanup(func() { _ = runtime.Close(context.Background()) })
	target := hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	s, err := product.NewHubService(store, runtime, repo, target, directory, true)
	if err != nil {
		t.Fatal(err)
	}
	s.Transcripts = &product.TranscriptService{Store: store}
	s.Traces = product.NewTraceService(store, s)
	if port, ok := s.Store.(hub.WorkspaceViewStore); ok {
		wv, err := product.NewWorkspaceViewsService(port)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = wv.Close(context.Background()) })
		s.WorkspaceViews = wv
	}
	if csStore, ok := s.Store.(hub.CompanionStore); ok {
		cs, err := product.NewCompanionService(csStore)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close(context.Background()) })
		s.Companions = cs
	}
	s.ArtifactFeedback = bootstrap.NewArtideckFeedbackDriver()

	if teams := s.Teams; teams != nil {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = teams.Close(ctx)
		})
	}
	projectDir := t.TempDir()
	lead, err := s.Create(t.Context(), "Alva Bot 总控任务", projectDir)
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.selected = lead.ID
	p.detail, err = s.Store.Detail(t.Context(), lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.acceptWorkspaceNavigationDetail(lead.ID, p.generation)
	p.selectWorkspaceResources(lead.ID)
	return p, s, lead, projectDir
}

func TestWorkspaceBotSidebarVisibilityAndNavigation(t *testing.T) {
	p, s, _, _ := botPageFixture(t)
	// Start from Home screen (no selected session) to ensure top-level pane opens cleanly.
	p.selected = ""
	view := workspaceShellTester(p, 1280, 860)

	botNav, botOK := view.Find("Switch to Bot 团队")
	autoNav, autoOK := view.Find("Switch to 自动化值守")
	if !botOK || !autoOK {
		t.Fatalf("expected Alva Bot and Automations nav rows: botOK=%v autoOK=%v", botOK, autoOK)
	}
	if botNav.Y != autoNav.Y || botNav.X+botNav.W > autoNav.X {
		t.Fatalf("team and automation should be peer destinations: bot=%+v auto=%+v", botNav, autoNav)
	}

	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	// First-time entry from Home with zero companions opens the Primary Bot setup view.
	settleBotPage(t, view, p, func() bool {
		return p.pane == "companions" && p.companions.loaded && p.companions.kind == "setup"
	})
	if _, ok := view.Find("Create primary Bot"); !ok {
		t.Fatalf("expected Create primary Bot CTA on first entry: %q", view.Texts())
	}
	// Unified Bot roster still exposes 总控台 and New companion, and clicking 总控台 opens the control center.
	if _, ok := view.Find("总控台"); !ok {
		t.Fatal("expected unified Bot roster to expose 总控台 row")
	}
	if _, ok := view.Find("New companion"); !ok {
		t.Fatal("expected unified Bot roster to expose New companion button")
	}
	if err := view.Click("总控台"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool {
		return p.pane == "companions" && p.companions.kind == "overview" && p.botState().loaded
	})
	header, ok := view.Find("Alva Bot header")
	if !ok || header.H != workspaceBotHeaderHeight {
		t.Fatalf("bot header rect = %+v (ok=%v), want H=%d", header, ok, workspaceBotHeaderHeight)
	}
	if !view.HasText("活跃") || !view.HasText("429 冷却") || !view.HasText("协作执行") || !view.HasText("可委派伙伴与引擎") {
		t.Fatalf("missing core bot control center sections: %q", view.Texts())
	}

	// Nil Teams and Companions ports gracefully hide the unified sidebar nav.
	s.Teams = nil
	s.Companions = nil
	p2 := NewNativePage(s)
	view2 := workspaceShellTester(p2, 1280, 860)
	if _, ok := view2.Find("Switch to Bot 团队"); ok {
		t.Fatal("Alva Bot sidebar row should be hidden when both Teams and Companions ports are nil")
	}
	p2.pane = workspaceBotPane
	view2.Frame()
}

func TestWorkspaceBotOverviewAndPendingApprovalJump(t *testing.T) {
	p, s, lead, projectDir := botPageFixture(t)
	ctx := t.Context()

	sched := product.NewAdmissionScheduler(product.SchedulerConfig{
		MaxGlobal:          64,
		InteractiveReserve: 2,
		PerConnectionLimit: 4,
		PerEngineLimit:     4,
	})
	s.SetScheduler(sched)
	t.Cleanup(func() { s.SetScheduler(nil) })
	permit, err := sched.Acquire(ctx, product.AdmissionRequest{ConnectionID: "conn-1", EngineID: "codex", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(permit.Release)
	sched.Cooldown().RecordRateLimit("conn-1", 0, 30*time.Second)

	if _, err := s.SaveCompanionProfile(ctx, hub.CompanionProfile{
		OwnerID:   hub.LocalCompanionOwner,
		Name:      "架构审查伙伴",
		Role:      "负责接口设计与回归审查",
		Enabled:   true,
		Workspace: projectDir,
		Target:    s.DefaultTarget,
	}, 0); err != nil {
		t.Fatal(err)
	}

	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	wWaiting, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "worker-audit", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	wDone, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "worker-tests", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}

	// Drive wWaiting into durable Waiting state and wDone into Succeeded via a deterministic engine.
	s.Runtime.Register(s.DefaultTarget.EngineID, &botTestEngine{
		id: s.DefaultTarget.EngineID,
		run: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
			if strings.Contains(req.Prompt, "等待用户审批") {
				return emit(engine.Event{
					Kind:      engine.Completed,
					Outcome:   engine.Waiting,
					SessionID: botNativeID(req),
					Wait:      &engine.WaitCheckpoint{Revision: 1, Requests: 1, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()},
				})
			}
			_ = emit(engine.Event{Kind: engine.MessageDelta, Text: "已完成单元测试与回归核查", SessionID: botNativeID(req)})
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: botNativeID(req)})
		},
	})

	if _, err := s.Teams.EnqueueWorker(ctx, lead.ID, team.Team.ID, wWaiting.ID, "检查敏感配置并等待用户审批", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Teams.Resume(ctx, lead.ID, team.Team.ID, wWaiting.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Teams.EnqueueWorker(ctx, lead.ID, team.Team.ID, wDone.ID, "执行全量回归测试", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Teams.Resume(ctx, lead.ID, team.Team.ID, wDone.ID); err != nil {
		t.Fatal(err)
	}

	// Wait for both worker pumps to finish their deterministic runs.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		pending, pErr := s.TeamPendingInteractions(ctx, lead.ID)
		if pErr == nil && len(pending) == 1 && !s.Teams.Status(wDone.ID).Active && !s.Teams.Status(wWaiting.ID).Active {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	view := workspaceShellTester(p, 1280, 860)
	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool {
		return p.botState().loaded && len(p.botState().overview.PendingInteractions) == 1 && len(p.botState().overview.Workers) == 2
	})

	for _, want := range []string{"待我处理 1", "1/64", "429 冷却", "codex", "等待 · 需要确认", "worker-audit", "worker-tests", "架构审查伙伴", "前往处理"} {
		if !view.HasText(want) {
			t.Fatalf("missing expected BotOverview text %q in %q", want, view.Texts())
		}
	}

	// Clicking 前往处理 jumps straight to the waiting Worker's session.
	if err := view.Click("前往处理"); err != nil {
		t.Fatal(err)
	}
	settlePage(t, view, p)
	if p.selected != wWaiting.SessionID || p.pane != "" {
		t.Fatalf("after 前往处理: selected=%q (want %q), pane=%q (want empty)", p.selected, wWaiting.SessionID, p.pane)
	}
}

func TestWorkspaceBotAutoWakeToggle(t *testing.T) {
	p, s, lead, _ := botPageFixture(t)
	view := workspaceShellTester(p, 1280, 860)

	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.botState().loaded })

	if s.Delegation.State(lead.ID).Enabled {
		t.Fatal("auto-wake should default to disabled")
	}
	for _, tc := range []struct {
		label               string
		enabled, checksOnly bool
	}{
		{"仅成员提问", true, true}, {"提问和进度", true, false}, {"不自动唤醒", false, false},
	} {
		if err := view.Click("主控自动唤醒"); err != nil {
			t.Fatal(err)
		}
		if err := view.Click(tc.label); err != nil {
			t.Fatal(err)
		}
		settleBotPage(t, view, p, func() bool {
			state := p.botState().overview.AutoWake
			return state.Enabled == tc.enabled && state.ChecksOnly == tc.checksOnly
		})
		state := s.Delegation.State(lead.ID)
		if state.Enabled != tc.enabled || state.ChecksOnly != tc.checksOnly || state.WakesUsed != 0 {
			t.Fatalf("%s: %+v", tc.label, state)
		}
	}

}

func TestWorkspaceBotStopAll(t *testing.T) {
	p, s, lead, _ := botPageFixture(t)
	ctx := t.Context()

	started := make(chan struct{}, 1)
	var stopOnce sync.Once
	cancelled := make(chan struct{})
	s.Runtime.Register(s.DefaultTarget.EngineID, &botTestEngine{
		id: s.DefaultTarget.EngineID,
		run: func(runCtx context.Context, req engine.Request, emit func(engine.Event) error) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-runCtx.Done()
			stopOnce.Do(func() { close(cancelled) })
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Cancelled, SessionID: botNativeID(req)})
		},
	})

	if _, err := s.Submit(ctx, lead.ID, "长时协调任务", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("lead turn did not start")
	}

	view := workspaceShellTester(p, 1280, 860)
	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.botState().loaded && p.botState().overview.LeadActive })

	if !view.HasText("运行中") {
		t.Fatalf("expected 运行中 badge while Lead active: %q", view.Texts())
	}
	if err := view.Click("全部停止"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("全部停止 did not cancel active Lead execution")
	}
	settleBotPage(t, view, p, func() bool { return !p.botState().overview.LeadActive })
	if s.Runtime.HasActive() {
		t.Fatal("runtime still has active execution after 全部停止")
	}
}

func TestWorkspaceBotQuickDispatchStagesDraft(t *testing.T) {
	p, s, _, projectDir := botPageFixture(t)
	if _, err := s.SaveCompanionProfile(t.Context(), hub.CompanionProfile{
		OwnerID:   hub.LocalCompanionOwner,
		Name:      "前端视觉伙伴",
		Role:      "负责桌面端视觉细节与暗黑模式检查",
		Enabled:   true,
		Workspace: projectDir,
		Target:    s.DefaultTarget,
	}, 0); err != nil {
		t.Fatal(err)
	}

	view := workspaceShellTester(p, 1280, 860)
	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.botState().loaded && len(p.botState().overview.Companions) == 1 })

	if err := view.Click("快速派单"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if p.pane != "" {
		t.Fatalf("快速派单 should return to composer pane, got %q", p.pane)
	}
	if !strings.Contains(p.model.Draft, "hub_team") || !strings.Contains(p.model.Draft, "前端视觉伙伴") {
		t.Fatalf("staged draft missing expected dispatch prompt: %q", p.model.Draft)
	}
	if s.Runtime.HasActive() {
		t.Fatal("快速派单 must only stage draft, never auto-send")
	}
}

func TestWorkspaceBotPublishReportOpensArtideckFixedWidth(t *testing.T) {
	p, _, _, projectDir := botPageFixture(t)
	view := workspaceShellTester(p, 1280, 860)

	// Load workspace resources and set a custom split width to verify zero width drift.
	p.openWorkspaceResources()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if rs := p.workspaceResourceSession(); rs != nil && rs.loaded {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	rs := p.workspaceResourceSession()
	if rs == nil || !rs.loaded {
		t.Fatal("workspace resource session did not load")
	}
	rs.view.Width = 420

	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.botState().loaded })

	if err := view.Click("发布进度"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.botState().notice == "已发布到协作工件" })

	artifact, err := artideck.Read(projectDir, "alva-bot-status")
	if err != nil {
		t.Fatalf("artideck.Read(alva-bot-status): %v", err)
	}
	if artifact.Kind != artideck.KindReport || artifact.Title != "Alva Bot 协作进度" || len(artifact.Metrics) < 4 {
		t.Fatalf("published artifact unexpected: %+v", artifact)
	}
	if rs.view.Width != 420 {
		t.Fatalf("publishing report mutated right-pane width: got %v, want 420", rs.view.Width)
	}
	foundArtideck := false
	for _, tab := range rs.view.Tabs {
		if tab.Kind == workspaceArtideckViewKind {
			foundArtideck = true
			break
		}
	}
	if !foundArtideck || rs.view.Collapsed || p.resources.suppressed {
		t.Fatalf("expected 协作工件 right tab open and visible: tabs=%+v collapsed=%v suppressed=%v", rs.view.Tabs, rs.view.Collapsed, p.resources.suppressed)
	}
}

func TestWorkspaceBotScreenshots(t *testing.T) {
	dir := os.Getenv("ALVA_BOT_SHOT_DIR")
	if dir == "" {
		t.Skip("set ALVA_BOT_SHOT_DIR to capture Alva Bot light/dark screenshots")
	}
	p, s, lead, projectDir := botPageFixture(t)
	ctx := t.Context()

	sched := product.NewAdmissionScheduler(product.SchedulerConfig{
		MaxGlobal:          64,
		InteractiveReserve: 2,
		PerConnectionLimit: 4,
		PerEngineLimit:     4,
	})
	s.SetScheduler(sched)
	t.Cleanup(func() { s.SetScheduler(nil) })
	p1, _ := sched.Acquire(ctx, product.AdmissionRequest{ConnectionID: "c1", EngineID: "codex", Background: true})
	p2, _ := sched.Acquire(ctx, product.AdmissionRequest{ConnectionID: "c2", EngineID: "claude", Background: false})
	t.Cleanup(func() { p1.Release(); p2.Release() })
	sched.Cooldown().RecordRateLimit("c1", 0, 45*time.Second)

	_, _ = s.SaveCompanionProfile(ctx, hub.CompanionProfile{
		OwnerID: hub.LocalCompanionOwner, Name: "代码审查伙伴", Role: "架构与并发竞态审查",
		Enabled: true, Workspace: projectDir, Target: s.DefaultTarget,
	}, 0)
	team, _ := s.Teams.Store.CreateTeam(ctx, lead.ID)
	w1, _ := s.AddWorker(ctx, lead.ID, team.Team.ID, "worker-backend", s.DefaultTarget, true)
	w2, _ := s.AddWorker(ctx, lead.ID, team.Team.ID, "worker-ui", s.DefaultTarget, true)
	s.Runtime.Register(s.DefaultTarget.EngineID, &botTestEngine{
		id: s.DefaultTarget.EngineID,
		run: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
			if strings.Contains(req.Prompt, "审批") {
				return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Waiting, SessionID: botNativeID(req),
					Wait: &engine.WaitCheckpoint{Revision: 1, Requests: 1, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}})
			}
			_ = emit(engine.Event{Kind: engine.MessageDelta, Text: "已完成 UI 暗黑主题与回归测试", SessionID: botNativeID(req)})
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: botNativeID(req)})
		},
	})
	_, _ = s.Teams.EnqueueWorker(ctx, lead.ID, team.Team.ID, w1.ID, "迁移配置并请求审批", nil)
	_ = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w1.ID)
	_, _ = s.Teams.EnqueueWorker(ctx, lead.ID, team.Team.ID, w2.ID, "验证暗黑主题回归", nil)
	_ = s.Teams.Resume(ctx, lead.ID, team.Team.ID, w2.ID)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if pending, _ := s.TeamPendingInteractions(ctx, lead.ID); len(pending) == 1 && !s.Teams.Status(w2.ID).Active {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	view := workspaceShellTester(p, 1280, 860)
	_ = view.Click("Switch to Bot 团队")
	settleBotPage(t, view, p, func() bool { return p.botState().loaded && len(p.botState().overview.Workers) == 2 })

	view.SetDark(false)
	view.Frame()
	saveBotTestPNG(t, view, dir, "bot-overview-light.png")

	view.SetDark(true)
	view.Frame()
	saveBotTestPNG(t, view, dir, "bot-overview-dark.png")

	// Also capture the 触发器 view with populated schedule + route-changed rows & one-time secret banner.
	p.openWorkspaceBotTriggers()
	settleTriggers(t, view, p, func() bool { return p.botTriggerState().loaded })
	ts := p.botTriggerState()
	ts.createdTitle = "CI 安全扫描"
	ts.createdSecret = "a1b2c3d4e5f60718293a4b5c6d7e8f90"
	ts.items = []hub.BotTrigger{
		{ID: "t1", Kind: hub.BotTriggerSchedule, TargetKind: hub.BotTriggerTargetCompanion, TargetID: "c1", Title: "每日上架检查", IntervalMinutes: 60, Enabled: true, LastStatus: "dispatched"},
		{ID: "t2", Kind: hub.BotTriggerWebhook, TargetKind: hub.BotTriggerTargetGroup, TargetID: "g1", Title: "CI 安全扫描", SecretHint: "a1b2c3…8f90", Enabled: false, LastStatus: "route_changed", LastError: "目标路由或群成员已变更，请确认后重新启用"},
	}
	view.SetDark(false)
	view.Frame()
	saveBotTestPNG(t, view, dir, "bot-triggers-light.png")

	view.SetDark(true)
	view.Frame()
	saveBotTestPNG(t, view, dir, "bot-triggers-dark.png")

	// Capture 触发器 create form with zero targets (verifies placeholder hint).
	p.companions.profiles = nil
	p.companions.groups = nil
	ts.items = nil
	ts.createdSecret = ""
	ts.adding = true
	ts.targetID = ""
	view.Frame()
	saveBotTestPNG(t, view, dir, "bot-trigger-form-empty-dark.png")

	// Capture 公共规范 view (verifies aligned 52px header + Accent button).
	p.openWorkspaceSharedSpecs()
	view.SetDark(false)
	view.Frame()
	saveBotTestPNG(t, view, dir, "bot-shared-specs-light.png")
	view.SetDark(true)
	view.Frame()
	saveBotTestPNG(t, view, dir, "bot-shared-specs-dark.png")

	// Capture 自动化 view (empty + populated).
	p.setPane("automation-index")
	p.workspaceAutomationIndex.loading = false
	p.workspaceAutomationIndex.problem = ""
	p.workspaceAutomationIndex.items = nil
	view.SetDark(false)
	view.Frame()
	saveBotTestPNG(t, view, dir, "automations-empty-light.png")
	view.SetDark(true)
	view.Frame()
	saveBotTestPNG(t, view, dir, "automations-empty-dark.png")
	p.workspaceAutomationIndex.items = []hub.Automation{
		{ID: "a1", SessionID: lead.ID, Title: "每日依赖安全巡检", IntervalMinutes: 1440, Enabled: true, NextRunAt: time.Now().Add(2 * time.Hour).UnixMilli()},
		{ID: "a2", SessionID: lead.ID, Title: "每周发布检查清单", IntervalMinutes: 10080, Enabled: false},
	}
	view.Frame()
	saveBotTestPNG(t, view, dir, "automations-populated-dark.png")
}

func TestWorkspaceBotTaskReviewers(t *testing.T) {
	p, s, lead, _ := botPageFixture(t)
	ctx := t.Context()
	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	enqueue := func(name string, a hub.WorkerAssignment) string {
		w, e := s.AddWorker(ctx, lead.ID, team.Team.ID, name, s.DefaultTarget, true)
		if e != nil {
			t.Fatal(e)
		}
		job, e := s.EnqueueWorkerAssignment(ctx, lead.ID, team.Team.ID, w.ID, a)
		if e != nil {
			t.Fatal(e)
		}
		return job.ID
	}
	tech := enqueue("CTO", hub.WorkerAssignment{Scope: "核对构建配额", Supervise: true, ReviewCount: 2})
	budget := enqueue("CFO", hub.WorkerAssignment{Scope: "核对本期单价", Supervise: true, ReviewCount: 1})
	enqueue("构建员", hub.WorkerAssignment{Scope: "按获准配额生成清单", Checkpoint: "交一张样例", SupervisorTaskID: tech})
	enqueue("核价员", hub.WorkerAssignment{Scope: "核实采购价格", Checkpoint: "交一张样例", SupervisorTaskID: budget})
	enqueue("监控员", hub.WorkerAssignment{Scope: "生成监控规则", Checkpoint: "交一张样例", SupervisorTaskID: tech})
	view := workspaceShellTester(p, 1360, 924)
	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.botState().loaded && len(p.visibleBotOverview().Workers) == 5 })
	view.Advance(time.Second)
	view.Frame()
	saveSessionScreenshot(t, view, "bot-supervisors.png")
	if botHeaderStatus(p.visibleBotOverview()) != "待启动" || botOverviewIsActive(p.visibleBotOverview()) {
		t.Error("not yet started tasks were shown as running or idle")
	}
	for _, want := range []string{"主管 · 2 人", "主管 · 1 人", "汇报给 CTO", "汇报给 CFO", "待启动"} {
		if !view.HasText(want) {
			t.Errorf("missing review assignment %q", want)
		}
	}
	for _, id := range []string{tech, budget} {
		if strings.Contains(strings.Join(view.Texts(), "/"), id) {
			t.Fatal("displayed internal task id")
		}
	}
	for _, pair := range [][2]string{{"CTO", "构建员"}, {"CTO", "监控员"}, {"CFO", "核价员"}} {
		parent, ok := view.Find("Worker " + pair[0])
		child, found := view.Find("Worker " + pair[1])
		if !ok || !found || child.Y <= parent.Y {
			t.Errorf("wrong parent for %v: %+v/%+v", pair, parent, child)
		}
	}
	if s.Runtime.SessionActive(lead.ID) || s.Delegation.State(lead.ID).WakesUsed != 0 {
		t.Fatal("opening a roster must not start a run")
	}
}

func TestPrivateBotTaskReviewers(t *testing.T) {
	p, s, _, root := botPageFixture(t)
	ctx := t.Context()
	bot, e := s.SaveCompanionProfile(ctx, hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Name: "项目总助", Role: "调度和确认进度", Enabled: true, Workspace: root, Target: s.DefaultTarget, PermissionPolicy: hub.PermissionAsk}, 0)
	if e != nil {
		t.Fatal(e)
	}
	binding, e := s.OpenCompanion(ctx, bot.OwnerID, bot.ID, true)
	if e != nil {
		t.Fatal(e)
	}
	lead := binding.SessionID
	team, a, b := workerThreadFixture(t, s, lead)
	manager, e := s.EnqueueWorkerAssignment(ctx, lead, team.ID, b.ID, hub.WorkerAssignment{Scope: "核对本组出库数量", Supervise: true, ReviewCount: 1})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.EnqueueWorkerAssignment(ctx, lead, team.ID, a.ID, hub.WorkerAssignment{Scope: "按核准数量准备出库清单", SupervisorTaskID: manager.ID, Checkpoint: "首条样例"}); e != nil {
		t.Fatal(e)
	}
	v := &p.companions
	v.loaded = true
	v.profiles = []hub.CompanionProfile{bot}
	p.setPane("companions")
	p.selectWorkspaceCompanion(bot)
	view := workspaceShellTester(p, 1300, 818)
	settleBotPage(t, view, p, func() bool { return !v.busy && p.selected == lead && !p.busy })
	if e = view.Click("Toggle bot activity panel"); e != nil {
		t.Fatal(e)
	}
	settleBotPage(t, view, p, func() bool { return !v.privatePanel.loading && len(p.visibleBotOverview().Workers) == 2 })
	for _, width := range []int{1300, 846} {
		view.SetSize(width, 760)
		view.Advance(time.Second)
		view.Frame()
		name := "bot-review-team.png"
		if width == 846 {
			name = "bot-review-team-narrow.png"
		}
		saveSessionScreenshot(t, view, name)
		if !view.HasText("主管 · 1 人") || !view.HasText("汇报给 "+b.Name) {
			t.Errorf("no reporting relationship in width %d", width)
		}
		manager, ok := view.Find("Message worker " + b.Name)
		worker, found := view.Find("Message worker " + a.Name)
		if !ok || !found || manager.Y >= worker.Y || manager.X != worker.X {
			t.Errorf("private worker controls unaligned: %+v / %+v", manager, worker)
		}
	}
	if e = view.Click("Message worker " + a.Name); e != nil {
		t.Fatal(e)
	}
	settleBotPage(t, view, p, func() bool { return v.privatePanel.thread != nil && v.privatePanel.thread.writable() })
	if v.privatePanel.thread.addr.worker != a.ID || p.selected != lead || s.Runtime.HasActive() {
		t.Fatal("grouping changed worker identity or started a run")
	}
}

func TestReviewAssignmentRowsDoNotReparentOldTasks(t *testing.T) {
	workers := []product.BotWorkerItem{
		{ID: "old", SupervisorTaskID: "prior", Name: "旧审单"},
		{ID: "report", SupervisorTaskID: "current", Name: "新审单"},
		{ID: "regular", Name: "其他任务"},
		{ID: "manager", TaskID: "current", Name: "财务", Supervise: true},
		{ID: "same-name", TaskID: "another", Name: "财务", Supervise: true},
	}
	rows := reviewAssignmentRows(workers)
	if len(rows) != len(workers) || rows[0].ID != "old" || rows[0].child || strings.Contains(rows[0].review, "财务") || rows[1].ID != "regular" || rows[1].review != "" || rows[2].ID != "manager" || rows[3].ID != "report" || !rows[3].child || rows[4].ID != "same-name" || rows[4].review != "主管" || workers[1].ID != "report" {
		t.Errorf("unexpected review hierarchy %+v", rows)
	}
}
