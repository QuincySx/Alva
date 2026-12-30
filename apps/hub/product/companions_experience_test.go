package product

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestCompanionExperienceScopingAndGroupSharedSpecs(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	ctx := t.Context()
	if s.Companions == nil {
		var err error
		s.Companions, err = NewCompanionService(s.Store.(hub.CompanionStore))
		if err != nil {
			t.Fatal(err)
		}
	}
	if !s.CompanionExperienceEnabled() {
		t.Fatal("expected CompanionExperienceEnabled() == true on sqlite store")
	}

	owner := hub.LocalCompanionOwner
	dev, err := s.Companions.Save(ctx, hub.CompanionProfile{
		OwnerID:          owner,
		Name:             "安全审计者",
		Role:             "聚焦鉴权与注入审查",
		Target:           s.DefaultTarget,
		Enabled:          true,
		PermissionPolicy: hub.PermissionAsk,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	appA, err := s.Companions.SaveGroup(ctx, hub.CompanionGroup{
		OwnerID: owner, Name: "APP A 上架", Members: []string{dev.ID}, ReplyMode: "mentions", ReplyLimit: 3, Enabled: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	appB, err := s.Companions.SaveGroup(ctx, hub.CompanionGroup{
		OwnerID: owner, Name: "APP B 上架", Members: []string{dev.ID}, ReplyMode: "mentions", ReplyLimit: 3, Enabled: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Draft personal experience never injects anywhere.
	if _, err := s.SaveCompanionExperience(ctx, hub.CompanionExperienceItem{
		OwnerID: owner, Scope: hub.CompanionScopePersonal, CompanionID: dev.ID,
		Kind: hub.CompanionKindExperience, Status: hub.CompanionExpDraft, GroupAllowed: true,
		Title: "draft-secret", Content: "DRAFT_SHOULD_NOT_APPEAR",
	}); err != nil {
		t.Fatal(err)
	}
	// 2. Confirmed private-only experience injects into 1:1, never into groups.
	if _, err := s.SaveCompanionExperience(ctx, hub.CompanionExperienceItem{
		OwnerID: owner, Scope: hub.CompanionScopePersonal, CompanionID: dev.ID,
		Kind: hub.CompanionKindSummary, Status: hub.CompanionExpConfirmed, GroupAllowed: false,
		Title: "private-summary", Content: "PRIVATE_ONLY_EXPERIENCE",
	}); err != nil {
		t.Fatal(err)
	}
	// 3. Confirmed group-allowed experience injects into both 1:1 and groups.
	if _, err := s.SaveCompanionExperience(ctx, hub.CompanionExperienceItem{
		OwnerID: owner, Scope: hub.CompanionScopePersonal, CompanionID: dev.ID,
		Kind: hub.CompanionKindExperience, Status: hub.CompanionExpConfirmed, GroupAllowed: true,
		Title: "owasp-checklist", Content: "CHECK_SQL_AND_SSRF",
	}); err != nil {
		t.Fatal(err)
	}

	privBlock := s.buildPrivateExperiencePromptBlock(ctx, owner, dev.ID)
	if strings.Contains(privBlock, "DRAFT_SHOULD_NOT_APPEAR") {
		t.Fatalf("draft experience leaked into 1:1 prompt: %s", privBlock)
	}
	if !strings.Contains(privBlock, "PRIVATE_ONLY_EXPERIENCE") || !strings.Contains(privBlock, "CHECK_SQL_AND_SSRF") {
		t.Fatalf("confirmed personal experience missing from 1:1 prompt: %s", privBlock)
	}

	// 4. Confirmed shared spec injects ONLY into explicitly linked groups.
	iosSpec, err := s.SaveCompanionExperience(ctx, hub.CompanionExperienceItem{
		OwnerID: owner, Scope: hub.CompanionScopeShared, Kind: hub.CompanionKindSpec,
		Status: hub.CompanionExpConfirmed, Title: "iOS 打包规范", Content: "IOS_SIGN_SOP_REF",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetGroupSharedSpecLinked(ctx, owner, appA.ID, iosSpec.ID, true); err != nil {
		t.Fatal(err)
	}

	groupABlock := s.buildGroupSharedAndMemberExpBlock(ctx, owner, appA.ID, dev.ID)
	if strings.Contains(groupABlock, "DRAFT_SHOULD_NOT_APPEAR") || strings.Contains(groupABlock, "PRIVATE_ONLY_EXPERIENCE") {
		t.Fatalf("private/draft experience leaked into APP A group: %s", groupABlock)
	}
	if !strings.Contains(groupABlock, "CHECK_SQL_AND_SSRF") || !strings.Contains(groupABlock, "IOS_SIGN_SOP_REF") {
		t.Fatalf("APP A missing allowed exp or linked shared spec: %s", groupABlock)
	}

	groupBBlock := s.buildGroupSharedAndMemberExpBlock(ctx, owner, appB.ID, dev.ID)
	if strings.Contains(groupBBlock, "IOS_SIGN_SOP_REF") {
		t.Fatalf("unlinked shared spec leaked into APP B group: %s", groupBBlock)
	}
	if !strings.Contains(groupBBlock, "CHECK_SQL_AND_SSRF") {
		t.Fatalf("APP B missing member's group-allowed experience: %s", groupBBlock)
	}

	// 5. CompanionManageTool: read actions work, mutations require approval and add_experience stays draft.
	lead, err := s.Create(ctx, "main-bot", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Turns.Send(ctx, lead.ID, "init", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s, lead.ID)
	leadDetail, err := s.Store.Detail(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(leadDetail)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.OpenWorkspace(lead.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	allowed := false
	approvals := 0
	guard, err := security.NewGuard(lead.Workspace, nil, ws, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(_ context.Context, r security.ApprovalRequest) (security.ApprovalDecision, error) {
		approvals++
		if r.SessionID != branch.NativeSessionID || r.Effect.Kind != abi.EffectUnknown {
			t.Fatalf("unexpected approval request: %+v", r)
		}
		return security.ApprovalDecision{Allowed: allowed, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	tool := &CompanionManageTool{Service: s, ProductID: lead.ID, NativeID: branch.NativeSessionID, Guard: guard}
	execCtx := func(id string) abi.ToolExecutionContext {
		return abi.ToolExecutionContext{SessionID: branch.NativeSessionID, RunID: "exp-test", CallID: id, ActualTool: tool}
	}
	roster, err := tool.Execute(ctx, execCtx("c1"), wire.ToolCall{ID: "c1", Name: "hub_companion", Arguments: json.RawMessage(`{"action":"list_companions"}`)})
	if err != nil {
		t.Fatalf("list_companions should not require approval: %v", err)
	}
	if len(roster.Content) != 1 {
		t.Fatalf("unexpected roster size %d", len(roster.Content))
	}
	got := roster.Content[0].Text
	if !strings.Contains(got, dev.ID) || !strings.Contains(got, dev.Name) || strings.Contains(got, dev.Role) || strings.Contains(got, `"role"`) {
		t.Fatal("the model roster should support assignment without exposing another Bot's instructions")
	}
	if approvals != 0 {
		t.Fatalf("read action requested approval %d times", approvals)
	}
	if _, err := tool.Execute(ctx, execCtx("c2"), wire.ToolCall{ID: "c2", Name: "hub_companion", Arguments: json.RawMessage(`{"action":"create_companion","name":"设计师"}`)}); err == nil {
		t.Fatal("create_companion must fail when approval is denied")
	}

	allowed = true
	res, err := tool.Execute(ctx, execCtx("c3"), wire.ToolCall{
		ID:        "c3",
		Name:      "hub_companion",
		Arguments: json.RawMessage(`{"action":"create_companion","name":"产品经理","role":"整理需求与验收清单"}`),
	})
	if err != nil {
		t.Fatalf("approved create_companion failed: %v", err)
	}
	var created hub.CompanionProfile
	if err := json.Unmarshal([]byte(res.Content[0].Text), &created); err != nil || created.ID == "" {
		t.Fatalf("unexpected create_companion output: %+v (%v)", res.Content, err)
	}
	expRes, err := tool.Execute(ctx, execCtx("c4"), wire.ToolCall{
		ID:        "c4",
		Name:      "hub_companion",
		Arguments: json.RawMessage(`{"action":"add_experience","companion_id":"` + created.ID + `","kind":"summary","title":"评审复盘","content":"先确认核心用户路径再做细节"}`),
	})
	if err != nil {
		t.Fatalf("approved add_experience failed: %v", err)
	}
	var exp hub.CompanionExperienceItem
	if err := json.Unmarshal([]byte(expRes.Content[0].Text), &exp); err != nil || exp.Status != hub.CompanionExpDraft {
		t.Fatalf("tool add_experience must save as draft, got %+v (err=%v)", exp, err)
	}
}
