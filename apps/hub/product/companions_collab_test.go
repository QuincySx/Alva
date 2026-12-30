package product

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestCompanionTriageRouting(t *testing.T) {
	t.Run("route_none_skips_all_downstream", func(t *testing.T) {
		ctx := t.Context()
		var calls int
		adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
			calls++
			sid := "native-" + req.OwnerID
			_ = emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid})
			_ = emit(engine.Event{Kind: engine.Message, ID: "m", Text: "ALVA_ROUTE=NONE\n直接解决完成，无需唤醒其他专员。"})
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
		}}
		s, first, g, _ := knowledgeServiceFixture(t, adapter)
		spA := saveCompanion(t, s, "spec-a")
		spB := saveCompanion(t, s, "spec-b")
		g.Members = []string{first.ID, spA.ID, spB.ID}
		g.ContextMode, g.ReplyLimit = hub.CompanionContextTriage, 3
		g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
		if err != nil {
			t.Fatal(err)
		}
		done, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "简单问题", nil, true)
		if err != nil || done.Status != "completed" || calls != 1 || !done.RouteSkipped {
			t.Fatalf("expected triage NONE skip: status=%s calls=%d skipped=%v err=%v", done.Status, calls, done.RouteSkipped, err)
		}
		msgs, err := s.Companions.Messages(ctx, g.OwnerID, g.ID, g.ScopeRevision, 10)
		if err != nil || len(msgs) != 2 || strings.Contains(msgs[1].Text, "ALVA_ROUTE=") {
			t.Fatalf("triage control line leaked or wrong count: %+v %v", msgs, err)
		}
	})

	t.Run("route_selected_specialist_only", func(t *testing.T) {
		ctx := t.Context()
		var speakers []string
		adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
			sid := "native-" + req.OwnerID
			_ = emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid})
			reply := "spec-b handled it"
			switch {
			case strings.Contains(req.Prompt, "You are: Planner"):
				speakers = append(speakers, "Planner")
				reply = "ALVA_ROUTE=spec-b\n只路由给 spec-b 处理。"
			case strings.Contains(req.Prompt, "You are: spec-a"):
				speakers = append(speakers, "spec-a")
			case strings.Contains(req.Prompt, "You are: spec-b"):
				speakers = append(speakers, "spec-b")
			}
			_ = emit(engine.Event{Kind: engine.Message, ID: "m", Text: reply})
			return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
		}}
		s, first, g, _ := knowledgeServiceFixture(t, adapter)
		spA := saveCompanion(t, s, "spec-a")
		spB := saveCompanion(t, s, "spec-b")
		g.Members = []string{first.ID, spA.ID, spB.ID}
		g.ContextMode, g.ReplyLimit = hub.CompanionContextTriage, 3
		g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
		if err != nil {
			t.Fatal(err)
		}
		done, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "定向排障", nil, true)
		if err != nil || done.Status != "completed" {
			t.Fatalf("triage selective failed: %+v %v", done, err)
		}
		if strings.Join(speakers, ",") != "Planner,spec-b" {
			t.Fatalf("expected Planner,spec-b only, got %v", speakers)
		}
	})
}

func TestCompanionRefineEvaluatorOptimizerLoop(t *testing.T) {
	ctx := t.Context()
	var authorCalls, revCalls int
	var authorSecondPrompt string
	var reviews []string
	adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
		sid := "native-" + req.OwnerID
		_ = emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid})
		var reply string
		if strings.Contains(req.Prompt, "You are: Planner") {
			authorCalls++
			if authorCalls == 1 {
				reply = "DRAFT-V1: 缺少边界校验"
			} else {
				authorSecondPrompt = req.Prompt
				reply = "DRAFT-V2: 已补齐边界校验与单测"
			}
		} else {
			reviews = append(reviews, req.Prompt)
			revCalls++
			if revCalls == 1 {
				reply = "Verdict: BLOCK\n缺失边界校验，必须补齐。"
			} else {
				reply = "Verdict: PASS\n边界校验和单测已到位。"
			}
		}
		_ = emit(engine.Event{Kind: engine.Message, ID: "m", Text: reply})
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
	}}
	s, author, g, _ := knowledgeServiceFixture(t, adapter)
	reviewer := saveCompanion(t, s, "auditor")
	g.Members = []string{author.ID, reviewer.ID}
	g.ContextMode, g.ReplyLimit = hub.CompanionContextRefine, 2
	g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "实现安全校验", nil, true)
	if err != nil || done.Status != "completed" {
		t.Fatalf("refine loop failed: %+v %v", done, err)
	}
	if done.RevisionCycle != 1 || authorCalls != 2 || revCalls != 2 {
		t.Fatalf("expected 1 revision cycle (2 author + 2 reviewer calls), got cycle=%d author=%d rev=%d", done.RevisionCycle, authorCalls, revCalls)
	}
	for i, review := range reviews {
		if !strings.Contains(review, "Verdict: PASS or Verdict: BLOCK") || !strings.Contains(review, "conflicting values") || !strings.Contains(review, fmt.Sprintf("DRAFT-V%d", i+1)) {
			t.Fatalf("review %d must check the current draft for contradictions", i+1)
		}
	}
	if !strings.Contains(authorSecondPrompt, "缺失边界校验") || !strings.Contains(authorSecondPrompt, "DRAFT-V1") {
		t.Fatalf("revision prompt missing prior draft or BLOCK critique: %s", authorSecondPrompt)
	}
}

func TestCompanionVoteParallelFanOutAndJudge(t *testing.T) {
	ctx := t.Context()
	var inflight atomic.Int32
	var maxInflight atomic.Int32
	var mu sync.Mutex
	var judgePrompt string
	var candPrompts []string

	adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
		isJudge := strings.Contains(req.Prompt, "You are: judge")
		if !isJudge {
			cur := inflight.Add(1)
			for {
				prev := maxInflight.Load()
				if cur <= prev || maxInflight.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(100 * time.Millisecond)
			inflight.Add(-1)
		}
		sid := "native-" + req.OwnerID
		_ = emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid})
		var reply string
		switch {
		case strings.Contains(req.Prompt, "You are: Planner"):
			mu.Lock()
			candPrompts = append(candPrompts, req.Prompt)
			mu.Unlock()
			reply = "CANDIDATE-ALPHA"
		case strings.Contains(req.Prompt, "You are: cand-b"):
			mu.Lock()
			candPrompts = append(candPrompts, req.Prompt)
			mu.Unlock()
			reply = "CANDIDATE-BETA"
		case strings.Contains(req.Prompt, "You are: cand-c"):
			mu.Lock()
			candPrompts = append(candPrompts, req.Prompt)
			mu.Unlock()
			reply = "CANDIDATE-GAMMA"
		case isJudge:
			mu.Lock()
			judgePrompt = req.Prompt
			mu.Unlock()
			reply = "WINNER: CANDIDATE-BETA"
		}
		_ = emit(engine.Event{Kind: engine.Message, ID: "m", Text: reply})
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
	}}
	s, c1, g, _ := knowledgeServiceFixture(t, adapter)
	c2 := saveCompanion(t, s, "cand-b")
	c3 := saveCompanion(t, s, "cand-c")
	judge := saveCompanion(t, s, "judge")
	g.Members = []string{c1.ID, c2.ID, c3.ID, judge.ID}
	g.ContextMode, g.ReplyLimit = hub.CompanionContextVote, 4
	g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "多模型架构裁决", nil, true)
	if err != nil || done.Status != "completed" {
		t.Fatalf("vote round failed: %+v %v", done, err)
	}
	if maxInflight.Load() < 2 {
		t.Fatalf("expected parallel fan-out across vote candidates (maxInflight >= 2), got %d", maxInflight.Load())
	}
	for i, p := range candPrompts {
		if strings.Contains(p, "CANDIDATE-") {
			t.Fatalf("candidate %d saw sibling answer: %s", i, p)
		}
	}
	for _, want := range []string{"CANDIDATE-ALPHA", "CANDIDATE-BETA", "CANDIDATE-GAMMA"} {
		if !strings.Contains(judgePrompt, want) {
			t.Fatalf("judge prompt missing %s: %s", want, judgePrompt)
		}
	}
}

func TestCompanionDynamicHandoffChain(t *testing.T) {
	ctx := t.Context()
	var speakers []string
	adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
		sid := "native-" + req.OwnerID
		_ = emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid})
		var reply string
		switch {
		case strings.Contains(req.Prompt, "You are: Planner"):
			speakers = append(speakers, "Planner")
			reply = "发现涉及签名安全边界。\nALVA_HANDOFF=Security"
		case strings.Contains(req.Prompt, "You are: Security"):
			speakers = append(speakers, "Security")
			reply = "安全核验通过，交 QA 收口。\nALVA_HANDOFF=QA"
		case strings.Contains(req.Prompt, "You are: QA"):
			speakers = append(speakers, "QA")
			reply = "回归测试全部通过，可交付。"
		case strings.Contains(req.Prompt, "You are: Unused"):
			speakers = append(speakers, "Unused")
			reply = "should not run"
		}
		_ = emit(engine.Event{Kind: engine.Message, ID: "m", Text: reply})
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
	}}
	s, entry, g, _ := knowledgeServiceFixture(t, adapter)
	unused := saveCompanion(t, s, "Unused")
	sec := saveCompanion(t, s, "Security")
	qa := saveCompanion(t, s, "QA")
	g.Members = []string{entry.ID, unused.ID, sec.ID, qa.ID}
	g.ContextMode, g.ReplyLimit = hub.CompanionContextHandoff, 4
	g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "跨模块排障", nil, true)
	if err != nil || done.Status != "completed" {
		t.Fatalf("handoff round failed: %+v %v", done, err)
	}
	if strings.Join(speakers, "->") != "Planner->Security->QA" {
		t.Fatalf("unexpected handoff order: %v", speakers)
	}
}

func TestCompanionTypedBlackboard(t *testing.T) {
	ctx := t.Context()
	var prompts []string
	adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
		prompts = append(prompts, req.Prompt)
		sid := "native-" + req.OwnerID
		_ = emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid})
		var reply string
		switch len(prompts) {
		case 1:
			reply = "初步分析完毕。\nBB_FACT: 重现路径在 USB 枚举\nBB_BLOCKER: 缺真机日志"
		case 2:
			reply = "给出方案。\nBB_DECISION: 在 SDK 层统一 errorCode\nBB_ARTIFACT: sdk/usb.ts#L42"
		default:
			reply = "汇总完成。\nBB_DECISION: 已具备提 PR 条件"
		}
		_ = emit(engine.Event{Kind: engine.Message, ID: "m", Text: reply})
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
	}}
	s, m1, g, _ := knowledgeServiceFixture(t, adapter)
	m2 := saveCompanion(t, s, "architect")
	m3 := saveCompanion(t, s, "lead")
	g.Members = []string{m1.ID, m2.ID, m3.ID}
	g.ContextMode, g.ReplyLimit = hub.CompanionContextBlackboard, 3
	g, err := s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	done, err := s.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "黑板协作测试", nil, true)
	if err != nil || done.Status != "completed" {
		t.Fatalf("blackboard round failed: %+v %v", done, err)
	}
	if done.Blackboard == nil || done.Blackboard.Version != 3 || len(done.Blackboard.Facts) != 1 || len(done.Blackboard.Decisions) != 2 || len(done.Blackboard.Blockers) != 1 || len(done.Blackboard.Artifacts) != 1 {
		t.Fatalf("unexpected blackboard state: %+v", done.Blackboard)
	}
	if !strings.Contains(prompts[1], "Typed Blackboard v1") || !strings.Contains(prompts[1], "重现路径在 USB 枚举") || strings.Contains(prompts[1], "初步分析完毕") {
		t.Fatalf("member 2 should see typed blackboard v1 without raw chat prose: %s", prompts[1])
	}
	if !strings.Contains(prompts[2], "Typed Blackboard v2") || !strings.Contains(prompts[2], "sdk/usb.ts#L42") {
		t.Fatalf("member 3 missing typed blackboard v2 artifacts: %s", prompts[2])
	}
}

func TestTeamTaskDAGAndPeerMailbox(t *testing.T) {
	ctx := t.Context()
	store, err := productstore.Open(ctx, filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ws := t.TempDir()
	lead, err := store.CreateSession(ctx, "lead", ws, hub.Target{EngineID: "alva", ModelID: "m", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"})
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	target := hub.Target{EngineID: "alva", ModelID: "m", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	wA, err := store.AddWorker(ctx, lead.ID, team.Team.ID, "backend", target)
	if err != nil {
		t.Fatal(err)
	}
	wB, err := store.AddWorker(ctx, lead.ID, team.Team.ID, "frontend", target)
	if err != nil {
		t.Fatal(err)
	}
	taskA, err := store.EnqueueWorker(ctx, lead.ID, team.Team.ID, wA.ID, "update API contract", []hub.ResourceClaim{{Path: "api", Write: true}})
	if err != nil {
		t.Fatal(err)
	}
	taskB, err := store.EnqueueWorkerWithDeps(ctx, lead.ID, team.Team.ID, wB.ID, "update UI types", []hub.ResourceClaim{{Path: "ui", Write: true}}, []string{taskA.ID}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(taskB.DependsOn) != 1 || taskB.DependsOn[0] != taskA.ID {
		t.Fatalf("expected dependency persisted: %+v", taskB)
	}
	// While taskA is still queued, taskB MUST be blocked by taskA.
	claimB, err := store.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, wB.ID)
	if err != nil {
		t.Fatal(err)
	}
	if claimB.Claim != nil || len(claimB.BlockedBy) != 1 || claimB.BlockedBy[0] != taskA.ID {
		t.Fatalf("expected taskB blocked by %s, got %+v", taskA.ID, claimB)
	}
	// Peer mailbox: backend notifies frontend + broadcasts team note.
	m1, err := store.PostTeamMessage(ctx, lead.ID, team.Team.ID, wA.ID, wB.ID, "api-change", "GET /v2/users returns display_name")
	if err != nil {
		t.Fatal(err)
	}
	m2, err := store.PostTeamMessage(ctx, lead.ID, team.Team.ID, wA.ID, "", "release", "Schema frozen")
	if err != nil {
		t.Fatal(err)
	}
	msgsB, err := store.TeamMessages(ctx, lead.ID, team.Team.ID, wB.ID, 0, 16)
	if err != nil || len(msgsB) != 2 || msgsB[0].ID != m1.ID || msgsB[1].ID != m2.ID {
		t.Fatalf("unexpected mailbox for wB: %+v %v", msgsB, err)
	}
	msgsA, err := store.TeamMessages(ctx, lead.ID, team.Team.ID, wA.ID, 0, 16)
	if err != nil || len(msgsA) != 1 || msgsA[0].ID != m2.ID {
		t.Fatalf("wA should only see broadcast message, got %+v %v", msgsA, err)
	}
}

func TestBotEventRuleStigmergyChaining(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	var downstreamPrompt string
	var runs int
	adapter := &delegationTestAdapter{onStart: func(_ context.Context, req engine.Request, emit func(engine.Event) error) error {
		mu.Lock()
		runs++
		if strings.Contains(req.Prompt, "下游审计") {
			downstreamPrompt = req.Prompt
		}
		mu.Unlock()
		sid := "native-" + req.OwnerID
		_ = emit(engine.Event{Kind: engine.SessionStarted, SessionID: sid})
		_ = emit(engine.Event{Kind: engine.Message, ID: "m", Text: "UPSTREAM-EVIDENCE-42"})
		return emit(engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded, SessionID: sid})
	}}
	s, m1, g1, _ := knowledgeServiceFixture(t, adapter)
	if claimStore, ok := s.Store.(hub.BotTriggerClaimStore); ok {
		s.BotTriggers = newBotTriggerCoordinator(s, claimStore)
		t.Cleanup(func() { _ = s.BotTriggers.Close(context.Background()) })
	}
	m2 := saveCompanion(t, s, "security-bot")
	rule, err := s.CreateBotEventRule(ctx, hub.BotEventRule{
		OwnerID:     hub.LocalCompanionOwner,
		Title:       "Group1 -> SecurityBot",
		SourceKind:  hub.BotTriggerTargetGroup,
		SourceID:    g1.ID,
		MatchStatus: "completed",
		TargetKind:  hub.BotTriggerTargetCompanion,
		TargetID:    m2.ID,
		Prompt:      "下游审计：检查上游交付结果。",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Disabled by default: running g1 should NOT fire m2.
	if _, err := s.SetBotEventRuleEnabled(ctx, hub.LocalCompanionOwner, rule.ID, rule.Revision, true, false); err == nil {
		t.Fatal("enabling event rule without approval must fail")
	}
	rule, err = s.SetBotEventRuleEnabled(ctx, hub.LocalCompanionOwner, rule.ID, rule.Revision, true, true)
	if err != nil || !rule.Enabled {
		t.Fatalf("failed to arm event rule: %+v %v", rule, err)
	}
	done, err := s.RunCompanionGroup(ctx, g1.OwnerID, g1.ID, g1.Revision, "上游检查", nil, true)
	if err != nil || done.Status != "completed" {
		t.Fatalf("upstream group failed: %+v %v", done, err)
	}
	mu.Lock()
	gotRuns, gotPrompt := runs, downstreamPrompt
	mu.Unlock()
	if gotRuns != 2 {
		t.Fatalf("expected upstream + chained downstream run (2), got %d", gotRuns)
	}
	if !strings.Contains(gotPrompt, "UPSTREAM-EVIDENCE-42") || !strings.Contains(strings.ToLower(gotPrompt), "untrusted") {
		t.Fatalf("downstream prompt missing fenced upstream summary: %s", gotPrompt)
	}
	// Depth guard: at MaxBotEventChainDepth, OnSourceEvent must refuse further chaining.
	deepCtx := context.WithValue(ctx, botEventChainDepthKey{}, hub.MaxBotEventChainDepth)
	if fired := s.BotTriggers.OnSourceEvent(deepCtx, hub.LocalCompanionOwner, hub.BotTriggerTargetGroup, g1.ID, "completed", "loop"); fired != 0 {
		t.Fatalf("expected depth guard to stop chaining, fired=%d", fired)
	}
	_ = fmt.Sprint(m1.ID)
}
