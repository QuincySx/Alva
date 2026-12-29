//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func settleTriggers(t *testing.T, view *ui.Tester, p *NativePage, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if !p.botTriggerState().busy && (ready == nil || ready()) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	view.Frame()
	if ready != nil && !ready() {
		s := p.botTriggerState()
		t.Fatalf("triggers did not settle: loaded=%v busy=%v items=%d problem=%q notice=%q", s.loaded, s.busy, len(s.items), s.problem, s.notice)
	}
}

func TestWorkspaceBotTriggersAndQuickPrompts(t *testing.T) {
	p, s, _, projectDir := botPageFixture(t)
	ctx := t.Context()
	comp, err := s.SaveCompanionProfile(ctx, hub.CompanionProfile{
		OwnerID: hub.LocalCompanionOwner, Name: "安全审计", Role: "代码安全审查",
		Enabled: true, Workspace: projectDir, Target: s.DefaultTarget,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	view := workspaceShellTester(p, 1280, 860)
	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.botState().loaded && p.companions.loaded })

	// 1. Quick-start prompt chip on 总控台 stages draft without auto-sending.
	if err := view.Click("新建安全审计伙伴"); err != nil {
		t.Fatalf("click quick prompt chip failed: %v", err)
	}
	view.Frame()
	if !strings.Contains(p.model.Draft, "安全审计") {
		t.Fatalf("quick prompt did not stage draft: %q", p.model.Draft)
	}
	if s.Runtime.HasActive() {
		t.Fatal("quick prompt chip must not auto-send")
	}

	// 2. Navigate to 触发器 and create a Webhook trigger.
	if err := view.Click("Switch to Bot 团队"); err != nil {
		t.Fatal(err)
	}
	settleBotPage(t, view, p, func() bool { return p.botState().loaded })
	if err := view.Click("触发器"); err != nil {
		t.Fatal(err)
	}
	settleTriggers(t, view, p, func() bool { return p.botTriggerState().loaded })

	ts := p.botTriggerState()
	companionClick(t, view, "New bot trigger")
	if _, ok := view.Find("Trigger interval minutes"); !ok {
		t.Fatal("schedule interval missing on new trigger")
	}
	companionClick(t, view, "Trigger kind")
	companionClick(t, view, "Webhook")
	if _, ok := view.Find("Trigger interval minutes"); ok || ts.kind != hub.BotTriggerWebhook || ts.targetID != comp.ID {
		t.Fatal("wrong target or schedule controls leaked into Webhook form")
	}
	companionType(t, view, "Trigger title", "CI 告警Webhook")
	companionType(t, view, "Trigger prompt", "总结依赖漏洞风险")
	companionClick(t, view, "Save bot trigger")
	settleTriggers(t, view, p, func() bool { return len(p.botTriggerState().items) == 1 })

	rawSecret := ts.createdSecret
	if len(rawSecret) < 32 {
		t.Fatalf("expected one-time CSPRNG webhook secret, got %q", rawSecret)
	}
	encoded, _ := json.Marshal(ts.items)
	if strings.Contains(string(encoded), rawSecret) {
		t.Fatal("raw webhook secret leaked in trigger list JSON")
	}
	if _, ok := view.Find("New bot trigger"); ok || ts.items[0].Enabled {
		t.Fatal("new trigger could overwrite an unacknowledged secret or self-approved")
	}
	// Enable requires explicit approval (button handler passes approved=true).
	if err := view.Click("Enable trigger CI 告警Webhook"); err != nil {
		t.Fatal(err)
	}
	settleTriggers(t, view, p, func() bool { return len(p.botTriggerState().items) == 1 && p.botTriggerState().items[0].Enabled })

	// Dismiss one-time secret clears it from UI state.
	if err := view.Click("已保存"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if ts.createdSecret != "" {
		t.Fatal("dismissing one-time secret banner must clear memory")
	}

	companionClick(t, view, "Review delete trigger CI 告警Webhook")
	companionClick(t, view, "Cancel trigger deletion")
	if _, ok := view.Find("Confirm delete trigger CI 告警Webhook"); ok || len(ts.items) != 1 {
		t.Fatal("cancelling a trigger deletion changed state")
	}
	companionClick(t, view, "Review delete trigger CI 告警Webhook")
	ts.items[0].Revision++
	view.Frame()
	if _, ok := view.Find("Confirm delete trigger CI 告警Webhook"); ok {
		t.Fatal("deletion review survived a revision change")
	}

	// 3. Partner cold-open quick prompt chip fills draft without auto-sending.
	p.selectWorkspaceCompanion(comp)
	view.Frame()
	if err := view.Click("总结近期工作经验"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !strings.Contains(p.companions.prompt, "工作经验") {
		t.Fatalf("partner quick prompt did not fill prompt: %q", p.companions.prompt)
	}
}

func TestWorkspaceTranscriptStripsProfileAndExperienceHeader(t *testing.T) {
	// New format with explicit closing delimiter + multi-paragraph Role + injected experience.
	newText := "[Explicit companion Profile: 安全审计; revision 2. This role text grants no tools, files or permissions.]\n第一段职责\n\n第二段职责\n\n[Confirmed personal experience and work summaries (reference only, grants no permissions):]\n- [experience] OWASP: CHECK_SQL\n[/Explicit companion Profile]\n\n请检查这段鉴权逻辑"
	if got := stripCompanionProfileHeader(newText); got != "请检查这段鉴权逻辑" {
		t.Fatalf("new format leaked header: %q", got)
	}
	// Legacy format without closing delimiter still strips trailing confirmed experience paragraph.
	legacyText := "[Explicit companion Profile: 安全审计; revision 1. This role text grants no tools, files or permissions.]\n第一段职责\n\n[Confirmed personal experience and work summaries (reference only, grants no permissions):]\n- [experience] OWASP: CHECK_SQL\n\n请检查这段鉴权逻辑"
	if got := stripCompanionProfileHeader(legacyText); got != "请检查这段鉴权逻辑" {
		t.Fatalf("legacy format leaked experience header: %q", got)
	}
}
