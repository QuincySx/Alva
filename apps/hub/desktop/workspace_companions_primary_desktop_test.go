//go:build desktop

package hubdesktop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestPrimaryBotSetupDirectSendAndCollapsibleWorkersPanel(t *testing.T) {
	p, s, _, projectDir := botPageFixture(t)
	// Start cleanly from Home with zero selected session and zero companions.
	p.selected = ""
	p.workspace = projectDir
	view := workspaceShellTester(p, 1280, 860)

	// 1. Entering Alva Bot with zero companions opens Primary Bot setup.
	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool {
		return p.pane == "companions" && p.companions.loaded && p.companions.kind == "setup"
	})
	if !view.HasText("创建总助") {
		t.Fatalf("expected 创建总助 title in setup view, got %q", view.Texts())
	}

	// 2. One-click primary Bot creation saves DefaultBotCoordinatorInstructions without starting any model run.
	if err := view.Click("Create primary Bot"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool {
		return !p.companions.busy && p.companions.kind == "profile" && p.companions.profile.ID != ""
	})
	if s.Runtime.HasActive() {
		t.Fatal("creating primary Bot must not start execution")
	}
	if !isCoordinatorCompanion(p.companions.profile) {
		t.Fatalf("created profile should be coordinator: %+v", p.companions.profile)
	}
	if !strings.Contains(p.companions.profile.Role, "hub_team") || !strings.Contains(p.companions.profile.Role, "hub_companion") {
		t.Fatalf("primary Bot missing DefaultBotCoordinatorInstructions: %q", p.companions.profile.Role)
	}
	// Raw English system prompt should not be dumped verbatim onto the welcome surface.
	if view.HasText("Delegate concrete implementation") {
		t.Fatal("welcome view leaked raw coordinator system prompt instead of concise summary")
	}
	// Right-side activity panel stays folded by default ("不看拉倒").
	if _, ok := view.Find("Bot activity right panel"); ok {
		t.Fatal("private Bot right activity panel should default to collapsed")
	}

	// 3. Direct first send auto-opens private conversation and submits in one step.
	if err := view.Click("Approve companion account and billing route"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	companionType(t, view, "Companion message", "帮我并行拆两个任务检查当前仓库")
	if err := view.Click("Send companion message"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool {
		return !p.companions.busy && p.companions.conversation.SessionID != "" && !s.Runtime.HasActive()
	})
	primarySessionID := p.companions.conversation.SessionID
	if primarySessionID == "" {
		t.Fatal("expected primary Bot private session to be opened automatically on first send")
	}

	// 4. Spawn a visible Worker under the primary Bot session and expand the right-side activity panel ("爱看就看").
	ctx := t.Context()
	team, err := s.Teams.Store.CreateTeam(ctx, primarySessionID)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.AddWorker(ctx, primarySessionID, team.Team.ID, "worker-check", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	s.Runtime.Register(s.DefaultTarget.EngineID, &botTestEngine{
		id: s.DefaultTarget.EngineID,
		run: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
			_ = emit(engine.Event{Kind: engine.MessageDelta, Text: "已完成检查", SessionID: botNativeID(req)})
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: botNativeID(req)})
		},
	})
	if _, err := s.Teams.EnqueueWorker(ctx, primarySessionID, team.Team.ID, worker.ID, "核查关键边界条件", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Teams.Resume(ctx, primarySessionID, team.Team.ID, worker.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !s.Teams.Status(worker.ID).Active {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if err := view.Click("Toggle bot activity panel"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool {
		return p.companions.privatePanel.open && p.botState().loaded && len(p.botState().overview.Workers) == 1
	})
	if _, ok := view.Find("Bot activity right panel"); !ok {
		t.Fatal("expected Bot activity right panel to appear after toggle")
	}
	if !view.HasText("worker-check") {
		t.Fatalf("expected worker-check inside right activity panel, got %q", view.Texts())
	}

	// Clicking "查看过程" jumps straight into the Worker session.
	if err := view.Click("Inspect worker worker-check"); err != nil {
		t.Fatal(err)
	}
	settlePage(t, view, p)
	if p.selected != worker.SessionID || p.pane != "" {
		t.Fatalf("after inspecting worker: selected=%q (want %q), pane=%q", p.selected, worker.SessionID, p.pane)
	}
}

func TestPrimaryBotCoordinatorDetection(t *testing.T) {
	p1 := hub.CompanionProfile{Name: "Alva 总助", Role: product.DefaultBotCoordinatorInstructions, Enabled: true}
	p2 := hub.CompanionProfile{Name: "审查伙伴", Role: "审查代码变更", Enabled: true}
	if !isCoordinatorCompanion(p1) {
		t.Fatal("expected Alva 总助 with DefaultBotCoordinatorInstructions to be coordinator")
	}
	if isCoordinatorCompanion(p2) {
		t.Fatal("plain reviewer should not be misclassified as coordinator")
	}
	got, ok := primaryCoordinatorCompanion([]hub.CompanionProfile{p2, p1})
	if !ok || got.Name != p1.Name {
		t.Fatalf("primaryCoordinatorCompanion = (%+v, %v), want %q", got, ok, p1.Name)
	}
}

func TestModelSwitchContextWindowGuardWarnsAndSupportsNewSession(t *testing.T) {
	s, _ := connectionsFixture(t)
	saved, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{
		Name:     "WindowTest",
		Protocol: "openai_chat",
		Auth:     "none",
		Endpoint: "http://127.0.0.1:1/v1/chat/completions",
		Enabled:  true,
		Models: []hub.ConnectionModel{
			{ID: "large-model", Name: "Large 200k", Enabled: true, CatalogContextWindow: 200_000},
			{ID: "small-model", Name: "Small 32k", Enabled: true, CatalogContextWindow: 32_000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var smallTarget hub.Target
	for _, tgt := range s.AvailableTargets() {
		if tgt.ModelID == "small-model" {
			smallTarget = tgt
			break
		}
	}
	if smallTarget.ModelID == "" || saved.ID == "" {
		t.Fatalf("missing small-model target: %+v", s.AvailableTargets())
	}

	session, err := s.Create(t.Context(), "heavy context", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.selected = session.ID
	p.detail, err = s.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	replaceTranscript(t, p, contextHistory(session.ID, contextUsageEntry(session.ID, 4, 45_000, 2_000, 200_000))...)
	tester := workspaceShellTester(p, 1240, 820)

	// Attempting to switch from 47k used into a 32k model triggers the context guard.
	if !p.checkModelSwitchContext(smallTarget, false) {
		t.Fatal("expected model switch guard to trigger for 47k > 32k window")
	}
	tester.Frame()
	if !tester.HasText("目标模型上下文装不下当前会话") {
		t.Fatalf("expected context overflow warning text, got %q", tester.Texts())
	}
	if err := tester.Click("Start new session with selected model"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if p.selected != "" || p.composer.target.ModelID != "small-model" || p.composer.switchGuard.open {
		t.Fatalf("new session action did not bind small-model on fresh draft: selected=%q target=%+v guard=%+v", p.selected, p.composer.target, p.composer.switchGuard)
	}
}

func TestPrivatePanelNeverUsesPreviousLeadForNewBot(t *testing.T) {
	p, s, lead, root := botPageFixture(t)
	ctx := t.Context()
	bot, err := s.SaveCompanionProfile(ctx, hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Name: "刚建的总助", Workspace: root, Enabled: true, Role: "核对库存", Target: s.DefaultTarget, PermissionPolicy: hub.PermissionAsk}, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.pane = "companions"
	v := &p.companions
	v.loaded = true
	v.profiles = []hub.CompanionProfile{bot}
	v.privatePanel.open = true
	p.botState().overview = product.BotOverviewSnapshot{LeadSessionID: lead.ID, Workers: []product.BotWorkerItem{{ID: "previous", Name: "上一组专用", SessionID: "different"}}, PendingInteractions: []product.WorkerPendingInteraction{{WorkerName: "上一组专用", WorkerID: "previous", SessionID: "different"}}}
	p.selectWorkspaceCompanion(bot)
	if id := p.botLeadSessionID(); id != "" {
		t.Errorf("unopened Bot used lead %s", id)
	}
	view := workspaceShellTester(p, 1280, 840)
	if view.HasText("上一组专用") {
		t.Error("leaked worker while loading")
	}
	settleBotPage(t, view, p, func() bool { return !v.busy && !v.privatePanel.loading })
	if p.botState().overview.LeadSessionID != "" || v.conversation.SessionID != "" || p.selected != lead.ID || s.Runtime.HasActive() {
		t.Fatal("opening private panel must not bind an unrelated lead or open a conversation")
	}
}

func TestPrivatePanelScopesSharedWorkspaceAttentionToBotAndTeam(t *testing.T) {
	p, _, lead, _ := botPageFixture(t)
	p.pane = "companions"
	v := &p.companions
	v.kind, v.profile.ID = "profile", "bot"
	v.conversation = hub.CompanionConversation{CompanionID: "bot", SessionID: lead.ID}
	p.botState().overview = product.BotOverviewSnapshot{LeadSessionID: lead.ID, Workers: []product.BotWorkerItem{{ID: "a", SessionID: "member"}}}
	v.privatePanel.attention = hub.AttentionSnapshot{OwnerTurnCount: 3, ProblemCount: 1, Items: []hub.AttentionItem{
		{SessionID: "another", Severity: hub.AttentionOwnerTurn}, {SessionID: "member", Severity: hub.AttentionOwnerTurn}, {SessionID: lead.ID, Severity: hub.AttentionProblem}, {SessionID: "", Severity: hub.AttentionOwnerTurn},
	}}
	got := p.privateAttention()
	if len(got.Items) != 2 || got.Items[0].SessionID != "member" || got.Items[1].SessionID != lead.ID || got.OwnerTurnCount != 1 || got.ProblemCount != 1 {
		t.Fatalf("unscoped items: %+v", got)
	}
	v.profile.ID = "next"
	if p.botLeadSessionID() != "" || len(p.privateAttention().Items) != 0 || len(p.visibleBotOverview().Workers) != 0 {
		t.Fatal("previous bot visible while switching")
	}
}
