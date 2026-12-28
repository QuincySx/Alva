package product

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestCompanionManageGroupContextModes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, requests := companionServiceFixture(t)
	member := saveCompanion(t, s, "reviewer")
	lead, err := s.Create(ctx, "lead", "")
	if err != nil {
		t.Fatal(err)
	}
	const native = "test-lead"
	if err = s.Store.BindNative(ctx, lead.ID, lead.ActiveBranchID, native); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.OpenWorkspace(lead.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	allow := true
	var approvals []string
	guard, err := security.NewGuard(lead.Workspace, nil, ws, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(_ context.Context, r security.ApprovalRequest) (security.ApprovalDecision, error) {
		approvals = append(approvals, r.Effect.Description)
		return security.ApprovalDecision{Allowed: allow, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	tool := &CompanionManageTool{Service: s, ProductID: lead.ID, NativeID: native, Guard: guard}
	var schema struct {
		Properties map[string]struct{ Enum []string }
		Required   []string
	}
	if err := json.Unmarshal(tool.ParametersSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	modes := schema.Properties["context_mode"].Enum
	if slices.Contains(schema.Required, "context_mode") || !slices.Equal(modes, []string{"auto", "history", "relay", "board", "independent", "critic", "refine", "lead", "triage", "vote", "handoff", "blackboard"}) {
		t.Fatalf("expected optional context modes in schema, got %v with required %v", modes, schema.Required)
	}
	run := func(id, args string) (wire.ToolResult, error) {
		e := abi.ToolExecutionContext{SessionID: native, RunID: "test", CallID: id, ActualTool: tool}
		return tool.Execute(ctx, e, wire.ToolCall{ID: id, Name: tool.Name(), Arguments: json.RawMessage(args)})
	}
	create := func(id, option string) (wire.ToolResult, error) {
		return run(id, fmt.Sprintf(`{"action":"create_group","name":%q,"member_ids":[%q]%s}`, id, member.ID, option))
	}
	for i, raw := range []string{`"unknown"`, `""`, `null`, `true`} {
		if _, err := create(fmt.Sprintf("invalid-%d", i), `,"context_mode":`+raw); err == nil {
			t.Fatalf("invalid context_mode %s accepted", raw)
		}
	}
	if _, err := run("wrong-action", `{"action":"list_groups","context_mode":"relay"}`); err == nil || len(approvals) != 0 {
		t.Fatalf("unexpected approval or ignored mode: %v %v", approvals, err)
	}
	allow = false
	if _, err := create("denied", `,"context_mode":"relay"`); err == nil || len(approvals) != 1 {
		t.Fatal("denied group creation must request approval and stop")
	}
	allow = true
	created := make(map[string]hub.CompanionContextMode)
	var defaultGroup hub.CompanionGroup
	for _, tc := range []struct {
		name, option, label string
		mode                hub.CompanionContextMode
	}{
		{"default", "", "AI 自动", hub.CompanionContextAuto},
		{"auto", `,"context_mode":"auto"`, "AI 自动", hub.CompanionContextAuto},
		{"history", `,"context_mode":"history"`, "群聊", hub.CompanionContextHistory},
		{"relay", `,"context_mode":"relay"`, "单步接力", hub.CompanionContextRelay},
		{"board", `,"context_mode":"board"`, "共享摘要", hub.CompanionContextBoard},
		{"independent", `,"context_mode":"independent"`, "分别作答", hub.CompanionContextIndependent},
		{"critic", `,"context_mode":"critic"`, "双盲评审", hub.CompanionContextCritic},
		{"refine", `,"context_mode":"refine"`, "评审闭环", hub.CompanionContextRefine},
		{"lead", `,"context_mode":"lead"`, "主控汇总", hub.CompanionContextLead},
		{"triage", `,"context_mode":"triage"`, "条件分诊", hub.CompanionContextTriage},
		{"vote", `,"context_mode":"vote"`, "并行裁决", hub.CompanionContextVote},
		{"handoff", `,"context_mode":"handoff"`, "动态交棒", hub.CompanionContextHandoff},
		{"blackboard", `,"context_mode":"blackboard"`, "结构化黑板", hub.CompanionContextBlackboard},
	} {
		result, err := create(tc.name, tc.option)
		if err != nil {
			t.Fatal(err)
		}
		if len(approvals) != len(created)+2 || !strings.Contains(approvals[len(approvals)-1], tc.label) {
			t.Fatalf("%s approval did not reflect mode: %v", tc.name, approvals)
		}
		var group hub.CompanionGroup
		if err := json.Unmarshal([]byte(result.Content[0].Text), &group); err != nil || group.ID == "" || group.ContextMode != tc.mode || group.ReplyMode != "mentions" || group.ReplyLimit != 3 {
			t.Fatalf("unexpected group for %s: %+v %v", tc.name, group, err)
		}
		if info, err := os.Stat(group.Workspace); err != nil || !info.IsDir() || !filepath.IsAbs(group.Workspace) || group.Workspace == lead.Workspace {
			t.Fatalf("expected a dedicated group workspace for %s, got %q (%v)", tc.name, group.Workspace, err)
		}
		if tc.option == "" {
			defaultGroup = group
		}
		created[group.ID] = tc.mode
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("creating a group must not start a round")
	}
	result, err := run("list", `{"action":"list_groups"}`)
	if err != nil || len(approvals) != len(created)+1 {
		t.Fatalf("read-only listing: %v %v", approvals, err)
	}
	var listed struct{ Groups []hub.CompanionGroup }
	if err := json.Unmarshal([]byte(result.Content[0].Text), &listed); err != nil || len(listed.Groups) != len(created) {
		t.Fatalf("unexpected group listing: %+v %v", listed, err)
	}
	for _, g := range listed.Groups {
		if mode, ok := created[g.ID]; !ok || g.ContextMode != mode {
			t.Fatalf("unexpected group in list: %+v", g)
		}
	}
	round, err := s.RunCompanionGroup(ctx, defaultGroup.OwnerID, defaultGroup.ID, defaultGroup.Revision, "review", []string{member.ID}, true)
	if err != nil || round.Status != "completed" || round.ContextMode != hub.CompanionContextAuto {
		t.Fatalf("approved round in tool-created group: %+v %v", round, err)
	}
}
