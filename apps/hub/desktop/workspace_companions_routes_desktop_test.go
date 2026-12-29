//go:build desktop

package hubdesktop

import (
	"errors"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func TestCompanionDraftUsesNewTaskRouteIncludingUnavailableDefaults(t *testing.T) {
	s := defaultModelFixture(t)
	check := func(target hub.Target, ready bool) {
		t.Helper()
		p := NewNativePage(s)
		p.newWorkspaceCompanion()
		p.ensurePrimaryBotSetupDraft(true)
		for _, got := range []hub.Target{p.companions.profile.Target, p.companions.setup.draft.Target} {
			if hub.RouteKey(got) != hub.RouteKey(target) || p.companionRouteReady(got) != ready {
				t.Fatalf("wrong route %q, expected %q, ready=%v", got.ModelID, target.ModelID, ready)
			}
		}
	}
	check(hub.UnconfiguredTarget(), false)
	first := saveDefaultModelConnection(t, s, "one", "first")
	check(first, true)
	second := saveDefaultModelConnection(t, s, "two", "second")
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), second); err != nil {
		t.Fatal(err)
	}
	check(second, true)
	for _, c := range s.Connections.Snapshot() {
		if c.Name == "two" {
			if err := s.Connections.Delete(t.Context(), c.ID, c.Revision); err != nil {
				t.Fatal(err)
			}
		}
	}
	check(second, false)
}

func TestCompanionGroupRepairKeepsDraftRequiresFreshApproval(t *testing.T) {
	p, view := companionPage(t)
	ctx := t.Context()
	old := hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Name: "策划", Target: hub.UnconfiguredTarget(), Enabled: true}
	if _, err := p.Service.SaveCompanionProfile(ctx, old, 0); !errors.Is(err, product.ErrRouteUnavailable) {
		t.Fatalf("saved missing model: %v", err)
	}
	// Seed the old record in storage, bypassing today's editor and service.
	store := p.Service.Store.(hub.CompanionStore)
	member, err := store.SaveCompanion(ctx, old, 0)
	if err != nil {
		t.Fatal(err)
	}
	other, err := p.Service.SaveCompanionProfile(ctx, hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Name: "设计", Target: p.Service.DefaultTarget, Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	g, err := p.Service.SaveCompanionGroup(ctx, hub.CompanionGroup{OwnerID: hub.LocalCompanionOwner, Name: "发布", Members: []string{other.ID, member.ID}, ReplyLimit: 2, ReplyMode: "mentions", Enabled: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.reloadWorkspaceCompanions()
	waitWorkspace(t, p, view, func() bool { return !p.companions.busy })
	p.selectWorkspaceCompanionGroup(g)
	waitWorkspace(t, p, view, func() bool { return !p.companions.busy })
	companionClick(t, view, "Choose group recipients")
	companionClick(t, view, "Mention companion 设计")
	companionType(t, view, "Companion group message", "讨论海报")
	companionClick(t, view, "Approve group accounts and billing routes")
	if !p.companions.approved {
		t.Fatal("unselected member blocked the group")
	}
	companionClick(t, view, "Choose group recipients")
	companionClick(t, view, "Mention companion 策划")
	for _, label := range []string{"Approve group accounts and billing routes", "Send companion group round"} {
		if e, ok := view.Access(label); !ok || !e.Disabled {
			t.Fatalf("%s must be disabled while selected member lacks a route", label)
		}
	}
	if len(p.companionTargets()) != 1 {
		t.Fatalf("expected one demo route, got %d", len(p.companionTargets()))
	}
	companionClick(t, view, "Set group model for 策划")
	waitWorkspace(t, p, view, func() bool { return !p.companions.busy })
	fixed, err := store.Companion(ctx, member.OwnerID, member.ID)
	if err != nil || !p.companionRouteReady(fixed.Target) || p.companions.approved || p.companions.prompt != "讨论海报" || !p.companions.mentions[member.ID] {
		t.Fatalf("repair lost draft, failed to persist, or approved a route: %v %s", err, p.companions.problem)
	}
	companionClick(t, view, "Approve group accounts and billing routes")
	companionClick(t, view, "Send companion group round")
	waitWorkspace(t, p, view, func() bool { return !p.companions.busy && !p.companions.running })
	if len(p.companions.messages) != 3 || p.companions.prompt != "" {
		t.Fatalf("repair did not unblock group: %s", p.companions.problem)
	}
}

func TestCompanionRecipientDraftDoesNotCarryApprovalOrOverwrite(t *testing.T) {
	v := workspaceCompanionState{}
	a, b := companionDraftKey{profile: "a"}, companionDraftKey{group: "b", scope: 1}
	v.switchDraft(a)
	v.prompt = "私聊"
	v.approved = true
	v.switchDraft(b)
	if v.prompt != "" || v.approved {
		t.Fatal("private draft or approval crossed into group")
	}
	v.prompt = "第一轮"
	v.useStarter("模板")
	v.mentions["a"] = true
	v.switchDraft(companionDraftKey{group: "b", scope: 2})
	if v.prompt != "" || v.mentions["a"] {
		t.Fatal("mentions leaked into another group scope")
	}
	v.switchDraft(a)
	if v.prompt != "私聊" {
		t.Fatal("private draft lost")
	}
	v.switchDraft(b)
	if v.prompt != "第一轮" || !v.mentions["a"] {
		t.Fatal("draft and mentions were not restored")
	}
	v.switchDraft(a)
	v.clearSubmittedPrompt(b, "第一轮")
	if v.prompt != "私聊" {
		t.Fatal("background completion cleared the other recipient's draft")
	}
	v.switchDraft(b)
	if v.prompt != "" {
		t.Fatal("sent message restored as draft")
	}
}

func TestModeStarterCannotOverwriteTypedDraft(t *testing.T) {
	p := NewNativePage(defaultModelFixture(t))
	p.ctx = t.Context()
	view := ui.NewTester(workspaceStaticView(p), 1280, 820)
	waitWorkspace(t, p, view, func() bool { return !p.sessionLoading && !p.busy })
	companionClick(t, view, "Switch to 极简助理")
	const draft = "请帮我整理行程"
	companionType(t, view, "Message", draft)
	if _, ok := view.Find("Assistant starter prompts"); ok || p.model.Draft != draft {
		t.Fatal("a starter can replace an existing draft")
	}
}
