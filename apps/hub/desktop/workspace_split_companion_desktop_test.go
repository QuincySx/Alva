//go:build desktop

package hubdesktop

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func prepareSplitBot(t *testing.T) (*NativePage, *ui.Tester, hub.CompanionProfile, *hub.WorkspaceTab) {
	t.Helper()
	p, tester, _, _ := splitObserverFixture(t)
	profile, err := p.Service.SaveCompanionProfile(t.Context(), hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Name: "交付核对", Role: "只核查订单和库存", Target: p.Service.DefaultTarget, Enabled: true, PermissionPolicy: hub.PermissionAsk}, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: splitChatPanelKind, Title: "分屏对话", BranchID: p.detail.Session.ActiveBranchID})
	waitWorkspace(t, p, tester, func() bool { return len(p.splitChat.companions) == 1 })
	tester.Advance(time.Second)
	tester.Frame()
	if err = tester.Click("Open Bot in split chat: " + profile.Name); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.splitChat.loading })
	return p, tester, profile, p.workspaceActiveResource()
}

func TestSplitChatStartsPrivateBotWithScopedApproval(t *testing.T) {
	p, tester, bot, tab := prepareSplitBot(t)
	left := p.selected
	lookup := func() (hub.CompanionConversation, error) {
		return p.Service.Companions.Conversation(t.Context(), bot.OwnerID, bot.ID, "", 0)
	}
	if _, err := lookup(); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("selecting bot created a session")
	}
	p.splitChat.prompt = "订单 730 已核对"
	p.sendSplitChat(tab)
	if p.splitChat.sending {
		t.Fatal("unapproved Bot prompt became an ordinary send")
	}
	tester.Frame()
	saveSessionScreenshot(t, tester, "split-bot-ready.png")
	main, okMain := tester.Find("Send")
	side, okSide := tester.Find("Send split chat")
	if !okMain || !okSide || main.H != side.H || main.W != side.W || main.Y-side.Y > 1 || side.Y-main.Y > 1 {
		t.Errorf("uneven split actions main=%+v side=%+v", main, side)
	}
	if err := tester.Click("Approve split bot account and billing route"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Send split chat"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool {
		return !p.splitChat.sending && p.splitChat.detailLoaded && p.splitChat.detail.Session.Status == engine.Succeeded && tester.HasText("订单 730 已核对")
	})
	c, err := lookup()
	if err != nil || c.SessionID != p.splitChat.sessionID || p.selected != left || c.GroupID != "" {
		t.Fatalf("wrong destination %+v %v", c, err)
	}
	if strings.Contains(strings.Join(tester.Texts(), "\n"), "Explicit companion Profile") {
		t.Fatal("raw companion preamble exposed")
	}
	saveSessionScreenshot(t, tester, "split-bot-answer.png")
	p.selectSplitChatSession(tab, "", "")
	p.selectSplitChatSession(tab, c.SessionID, bot.Name)
	waitWorkspace(t, p, tester, func() bool { return p.splitChat.detailLoaded })
	p.splitChat.prompt = "再次核查"
	p.sendSplitChat(tab)
	if p.splitChat.sending {
		t.Fatal("restored session lost bot identity or retained approval")
	}
	if err = tester.Click("Open split chat in main pane"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool {
		return p.pane == "companions" && p.companions.profile.ID == bot.ID && p.companions.conversation.SessionID == c.SessionID
	})
}

func TestSplitChatRefusesBotChangedAfterReview(t *testing.T) {
	p, tester, bot, tab := prepareSplitBot(t)
	if err := tester.Click("Approve split bot account and billing route"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	bot.Role = "需要重新确认的新角色"
	if _, err := p.Service.SaveCompanionProfile(t.Context(), bot, bot.Revision); err != nil {
		t.Fatal(err)
	}
	p.splitChat.prompt = "不要发送"
	p.sendSplitChat(tab)
	waitWorkspace(t, p, tester, func() bool { return !p.splitChat.sending && p.splitChat.problem != "" })
	if p.splitChat.prompt != "不要发送" || p.Service.Runtime.HasActive() {
		t.Fatal("changed Bot sent work or lost the draft")
	}
	if _, err := p.Service.Companions.Conversation(t.Context(), bot.OwnerID, bot.ID, "", 0); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("changed bot left an orphan session", err)
	}
}
