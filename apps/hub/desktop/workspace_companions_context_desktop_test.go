//go:build desktop

package hubdesktop

import (
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceCompanionContextModes(t *testing.T) {
	p, tester := companionPage(t)
	createCompanionUI(t, p, tester, "复核")
	createCompanionUI(t, p, tester, "研发")
	// Deliberately reverse the roster, as the order can affect every relay.
	first, second := p.companions.profiles[1], p.companions.profiles[0]
	companionClick(t, tester, "New companion group")
	companionType(t, tester, "Companion group name", "发布检查")
	companionClick(t, tester, "Group member "+first.Name)
	companionClick(t, tester, "Group member "+second.Name)
	if !tester.HasText("1. "+first.Name) || !tester.HasText("2. "+second.Name) {
		t.Fatal("editor did not show selection order", tester.Texts())
	}
	if p.companions.groupDraft.ContextMode != hub.CompanionContextAuto || !tester.HasText("AI 自动") {
		t.Fatal("new group should default to AI selection", tester.Texts())
	}
	shots := os.Getenv("ALVA_COMPANION_SHOT_DIR")
	saveCompanionShot(t, tester, shots, "group-context-settings")
	companionClick(t, tester, "选择群协作方式")
	saveCompanionShot(t, tester, shots, "group-context-options")
	companionClick(t, tester, "共享摘要")
	companionClick(t, tester, "Save companion group")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy && p.companions.editor == "" })
	g := p.companions.group
	if g.ContextMode != hub.CompanionContextBoard || !tester.HasText("共享摘要") || !slices.Equal(g.Members, []string{first.ID, second.ID}) {
		t.Fatal("group composer lost its selected mode", g, tester.Texts())
	}
	saveCompanionShot(t, tester, shots, "group-context-chat")

	p = NewNativePage(p.Service)
	tester = ui.NewTester(workspaceStaticView(p), 880, 760)
	p.openWorkspaceCompanions()
	waitWorkspace(t, p, tester, func() bool { return p.companions.loaded && !p.companions.busy })
	companionClick(t, tester, "Open group "+g.Name)
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy })
	companionClick(t, tester, "Edit companion or group")
	if p.companions.groupDraft.ContextMode != hub.CompanionContextBoard || !tester.HasText("共享摘要") {
		t.Fatal("editor lost persisted mode after reopening", p.companions.groupDraft)
	}
	companionClick(t, tester, "选择群协作方式")
	saveCompanionShot(t, tester, shots, "group-context-narrow")
	companionClick(t, tester, "分别作答")
	if p.companions.groupDraft.ContextMode != hub.CompanionContextIndependent {
		t.Fatal("separate replies were not selected")
	}
	companionClick(t, tester, "Cancel companion group")
	if p.companions.group.ContextMode != hub.CompanionContextBoard {
		t.Fatal("cancel applied draft to live group")
	}
	previousMode := g.ContextMode
	for _, option := range []struct {
		label string
		mode  hub.CompanionContextMode
	}{
		{"单步接力", hub.CompanionContextRelay},
		{"分别作答", hub.CompanionContextIndependent},
		{"双盲评审", hub.CompanionContextCritic},
		{"评审闭环", hub.CompanionContextRefine},
		{"主控汇总", hub.CompanionContextLead},
		{"条件分诊", hub.CompanionContextTriage},
		{"并行裁决", hub.CompanionContextVote},
		{"动态交棒", hub.CompanionContextHandoff},
		{"结构化黑板", hub.CompanionContextBlackboard},
		{"群聊", hub.CompanionContextHistory},
		{"AI 自动", hub.CompanionContextAuto},
	} {
		companionClick(t, tester, "Edit companion or group")
		if p.companions.groupDraft.ContextMode != previousMode {
			t.Fatalf("reopening the editor changed %q to %q", previousMode, p.companions.groupDraft.ContextMode)
		}
		companionClick(t, tester, "选择群协作方式")
		idx := -1
		for i, o := range companionContextOptions {
			if o.Value == option.mode {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Fatalf("option %s missing from companionContextOptions", option.label)
		}
		tester.Key(0, ui.KeyHome)
		for step := 0; step < idx; step++ {
			tester.Key(0, ui.KeyDown)
		}
		tester.Key(0, ui.KeyEnter)
		companionClick(t, tester, "Save companion group")
		waitWorkspace(t, p, tester, func() bool { return !p.companions.busy && p.companions.editor == "" })
		saved, err := p.Service.Companions.Group(t.Context(), g.OwnerID, g.ID)
		if err != nil || saved.ContextMode != option.mode || saved.ScopeRevision != g.ScopeRevision ||
			saved.ReplyMode != g.ReplyMode || saved.ReplyLimit != g.ReplyLimit || !slices.Equal(saved.Members, g.Members) {
			t.Fatalf("saving %s changed the roster or reply policy: %+v, error %v", option.label, saved, err)
		}
		previousMode = option.mode
	}
	companionClick(t, tester, "Edit companion or group")
	if p.companions.groupDraft.ContextMode != hub.CompanionContextAuto {
		t.Fatal("reopening the editor lost automatic mode")
	}
	companionClick(t, tester, "Group member "+first.Name)
	companionClick(t, tester, "Group member "+first.Name)
	companionClick(t, tester, "Save companion group")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy && p.companions.editor == "" })
	if reordered := p.companions.group; !slices.Equal(reordered.Members, []string{second.ID, first.ID}) || reordered.ScopeRevision != g.ScopeRevision+1 {
		t.Fatal("reselecting a member should move it to the end and start a new scope", reordered)
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("editing group settings started execution")
	}

	// Render a saved selection without asking a live model to choose a specific mode.
	p.companions.rounds = []hub.CompanionRound{{
		ID: "auto-board", Status: "completed", ContextMode: hub.CompanionContextAuto,
		SelectedMode: hub.CompanionContextBoard, SelectionSource: "model",
		Members: []hub.CompanionConversation{
			{CompanionID: second.ID, Profile: second, SessionID: "second"},
			{CompanionID: first.ID, Profile: first, SessionID: "first"},
		},
	}}
	p.companions.messages = []hub.CompanionMessage{
		{ID: "request", RoundID: "auto-board", Text: "请汇总这次发布的风险。"},
		{ID: "first", RoundID: "auto-board", CompanionID: second.ID, Author: second.Name, Text: "升级测试通过，回滚仍需验证。"},
		{ID: "second", RoundID: "auto-board", CompanionID: first.ID, Author: first.Name, Text: "建议完成回滚演练后再发布。"},
	}
	tester.Frame()
	if !tester.HasText("AI 自动 · 共享摘要") || !tester.HasText("AI 自动") {
		t.Fatal("the selected round mode and group policy should both be visible", tester.Texts())
	}
	saveCompanionShot(t, tester, shots, "group-context-selected")
	companionClick(t, tester, "Group round details auto-board")
	if _, ok := tester.Find("Observe group member second"); !ok {
		t.Fatal("execution details missing")
	}
	saveCompanionShot(t, tester, shots, "group-context-details")
	companionClick(t, tester, "Group round details auto-board")
	companionClick(t, tester, "Choose group recipients")
	companionClick(t, tester, "Mention companion "+second.Name)
	saveCompanionShot(t, tester, shots, "group-context-partial")
	companionClick(t, tester, "Choose group recipients")
	companionClick(t, tester, "Mention companion "+first.Name)
	companionType(t, tester, "Companion group message", "请复核回滚演练结果。")
	companionClick(t, tester, "Group billing details")
	if !tester.HasText("账号与计费路由") {
		t.Fatal("billing details missing")
	}
	saveCompanionShot(t, tester, shots, "group-context-billing")
	companionClick(t, tester, "Group billing details")
	companionClick(t, tester, "Approve group accounts and billing routes")
	if !p.companions.approved || len(p.companions.approvedProfiles) != 2 {
		t.Fatal("approval did not bind selected profiles")
	}
	saveCompanionShot(t, tester, shots, "group-context-approved")
	companionClick(t, tester, "Choose group recipients")
	companionClick(t, tester, "Mention companion "+first.Name)
	if p.companions.approved || len(p.companions.approvedProfiles) != 0 {
		t.Fatal("changed recipients kept old consent")
	}
	companionClick(t, tester, "Approve group accounts and billing routes")
	if len(p.companions.approvedProfiles) != 1 || p.companions.approvedProfiles[0].ID != second.ID {
		t.Fatal("wrong member approved")
	}
	saveCompanionShot(t, tester, shots, "group-context-partial-approved")
	companionClick(t, tester, "协作方式 · AI 自动")
	if p.companions.editor != "group" {
		t.Fatal("composer mode failed to open editor")
	}
	saveCompanionShot(t, tester, shots, "group-context-settings-narrow")
}

func TestWorkspaceCompanionRoundModeLabel(t *testing.T) {
	for _, tc := range []struct {
		source string
		mode   hub.CompanionContextMode
		want   string
	}{
		{"", hub.CompanionContextHistory, "AI 自动 · 未选择"},
		{"model", hub.CompanionContextHistory, "AI 自动 · 群聊"},
		{"model", hub.CompanionContextLead, "AI 自动 · 主控汇总"},
		{"fallback", hub.CompanionContextIndependent, "AI 自动 · 分别作答（备用）"},
		{"solo", hub.CompanionContextIndependent, "AI 自动 · 单人作答"},
	} {
		r := hub.CompanionRound{ContextMode: hub.CompanionContextAuto, SelectionSource: tc.source, SelectedMode: tc.mode}
		if got := companionRoundModeLabel(r); got != tc.want {
			t.Errorf("source %q mode %q: got %q, want %q", tc.source, tc.mode, got, tc.want)
		}
	}
	if got := companionRoundModeLabel(hub.CompanionRound{}); got != "" {
		t.Fatalf("legacy manual round has an AI selection label: %q", got)
	}
}

func TestWorkspaceCompanionGroupMissingMemberRequiresExplicitRemoval(t *testing.T) {
	p, tester, g, profiles := companionEditableGroup(t)
	removed := profiles[1]
	if err := p.Service.Companions.Delete(t.Context(), removed.OwnerID, removed.ID, removed.Revision); err != nil {
		t.Fatal(err)
	}
	p.reloadWorkspaceCompanions()
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy })
	companionClick(t, tester, "Edit companion or group")
	order := slices.Index(g.Members, removed.ID) + 1
	if !tester.HasText(fmt.Sprintf("%d. %s · 已删除", order, removed.Name)) {
		t.Fatal("archived member was hidden", tester.Texts())
	}
	companionSelect(t, tester, "选择群协作方式", "单步接力")
	companionClick(t, tester, "Save companion group")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy })
	if p.companions.editor != "group" || p.companions.problem == "" || !slices.Equal(p.companions.groupDraft.Members, g.Members) {
		t.Fatal("changing modes silently removed a missing member", p.companions.groupDraft)
	}
	// Some stores cannot supply the archive. A stable position identifies
	// the missing member even when its display name is unavailable.
	p.companions.archive = hub.CompanionArchive{}
	tester.Frame()
	companionClick(t, tester, fmt.Sprintf("Group member 原第 %d 位 · 不可用", order))
	companionClick(t, tester, "Save companion group")
	waitWorkspace(t, p, tester, func() bool { return !p.companions.busy && p.companions.editor == "" })
	saved := p.companions.group
	if !slices.Equal(saved.Members, []string{profiles[0].ID}) || saved.ScopeRevision != g.ScopeRevision+1 || saved.ContextMode != hub.CompanionContextRelay {
		t.Fatal("explicit removal lost the group draft", saved)
	}
}
