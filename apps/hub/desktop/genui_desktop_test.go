//go:build desktop

package hubdesktop

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

const sheetReply = "当前工作区的回归结果。\n\n```alva-ui\nv1|review|分支检查\nfact|已通过|128 项\nfact|待处理|2 项\nchoose|分支|main|feat/relay\nask|分析失败原因\nask|重新测试\n```"

func TestGenUIConversation(t *testing.T) {
	p, v := tablePage(t, sheetReply, false, 1240, 880)
	if !v.HasText("分支检查") {
		t.Fatalf("missing sheet: %v", p.model.Messages)
	}
	connectionClick(t, v, "选择分支 · feat/relay")
	saveChartScreenshot(t, v, "actions.png")
	p.model.Draft = "原有草稿"
	connectionClick(t, v, "分析失败原因")
	if p.model.Draft != "原有草稿\n分析失败原因 · 分支：feat/relay" {
		t.Fatal(p.model.Draft)
	}
	binding := p.transcriptBinding()
	p.generation++
	p.stageAction(binding, "stale")
	if p.model.Draft != "原有草稿\n分析失败原因 · 分支：feat/relay" {
		t.Fatal("stale callback")
	}
	p.SetMiddlePluginEnabled("middle.actions", false)
	if p.actionChoice.value != "" || p.transcriptMarkdown.Code["alva-ui"] != nil {
		t.Fatal("disabled")
	}
}

func TestGenUITrailingProseAndSourceToggles(t *testing.T) {
	reply := sheetReply + "\n\n如果你想，我可以直接开始改。"
	p, v := tablePage(t, reply, false, 1240, 880)
	if !v.HasText("分支检查") || !v.HasText("分析失败原因") {
		t.Fatalf("expected alva-ui card with trailing prose to render: %v", v.Texts())
	}
	// Toggle alva-ui card -> source -> card.
	connectionClick(t, v, "Show alva-ui source")
	if !v.HasText("v1|review|分支检查") {
		t.Fatalf("expected raw alva-ui source after toggle: %v", v.Texts())
	}
	connectionClick(t, v, "Show rendered alva-ui card")
	if !v.HasText("分支检查") || v.HasText("v1|review|分支检查") {
		t.Fatalf("expected rendered alva-ui card restored: %v", v.Texts())
	}

	// Toggle full reply Markdown -> raw source -> rendered.
	rowID := p.model.Messages[len(p.model.Messages)-1].ID
	connectionClick(t, v, "Toggle raw markdown "+rowID)
	if !v.HasText("```alva-ui") {
		t.Fatalf("expected raw markdown view for reply: %v", v.Texts())
	}
	connectionClick(t, v, "Toggle raw markdown "+rowID)
	if !v.HasText("分支检查") || v.HasText("```alva-ui") {
		t.Fatalf("expected rendered reply restored: %v", v.Texts())
	}
}
func TestGenUIStaleAndStreaming(t *testing.T) {
	for _, stream := range []bool{true, false} {
		p, v := tablePage(t, sheetReply, stream, 850, 750)
		if stream {
			v.Advance(4 * time.Second)
			v.Frame()
			if !v.HasText("分支检查") || !v.HasText("128 项") || v.HasText("重新测试") {
				t.Fatal("stream must show facts without controls", v.Texts())
			}
		}
		if !stream {
			tab := hub.WorkspaceTab{ID: "tab", Kind: actionPanel, BranchID: p.transcriptBinding().branch, URI: "review"}
			panel := ui.NewTester(func(c *ui.Context) { p.buildActionPanel(c, &tab) }, 320, 520)
			if !panel.HasText("分支检查") {
				t.Fatal("missing panel")
			}
			saveChartScreenshot(t, panel, "panel.png")
			panel.SetDark(true)
			panel.Frame()
			saveChartScreenshot(t, panel, "panel-dark.png")
			tab.URI = "other"
			panel.Frame()
			if panel.HasText("分支检查") {
				t.Fatal("foreign ID")
			}
		}
	}
}

func TestGenUIBookmarkPersistence(t *testing.T) {
	service := preferenceFixture(t)
	p := NewNativePage(service)
	p.ctx = t.Context()
	session, err := service.Create(t.Context(), "工作区", "")
	if err != nil {
		t.Fatal(err)
	}
	p.selected = session.ID
	p.detail, err = service.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	replaceTranscript(t, p, chartHistory(session.ID, sheetReply, false)...)
	p.applyDetail()
	tab := hub.WorkspaceTab{ID: "tab", Kind: actionPanel, BranchID: p.transcriptBinding().branch, URI: "review"}
	v := ui.NewTester(func(c *ui.Context) { p.drainUpdates(); p.buildActionPanel(c, &tab) }, 360, 620)
	settle := func() {
		for until := time.Now().Add(4 * time.Second); p.uiPluginSettings.saving && time.Now().Before(until); {
			v.Frame()
			time.Sleep(time.Millisecond)
		}
		if p.uiPluginSettings.saving || p.uiPluginSettings.problem != "" {
			t.Fatal("save", p.uiPluginSettings.problem)
		}
	}
	connectionClick(t, v, "收藏操作 · 重新测试")
	settle()
	connectionClick(t, v, "安装为操作面板")
	settle()
	kits := service.Preferences.Snapshot().ActionKits.List()
	if len(kits) != 1 || kits[0].Manifest != "分支检查|分析失败原因|重新测试" {
		t.Fatalf("manifest: %v", kits)
	}
	kit := kits[0]
	reopened := NewNativePage(service)
	if reopened.resourcePanels.unavailable(kit.Kind) {
		t.Fatal("not registered after reopening")
	}
	plugin := p.resourcePanels.view(kit.Kind)
	pluginView := ui.NewTester(func(c *ui.Context) { plugin.build(c, &tab) }, 340, 480)
	connectionClick(t, pluginView, "分析失败原因")
	if p.model.Draft != "分析失败原因" {
		t.Fatal(p.model.Draft)
	}
	p.model.Draft = ""
	p.saveUIPlugin(kit.PluginID, false)
	settle()
	if !p.resourcePanels.unavailable(kit.Kind) {
		t.Fatal("toggle ignored")
	}
	other, err := product.NewPreferencesService(t.Context(), service.Store.(hub.PreferencesStore))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(context.Background())
	if other.Snapshot().ActionKits != service.Preferences.Snapshot().ActionKits || other.Snapshot().DisabledUIPlugins.Enabled(kit.PluginID) {
		t.Fatal("kit did not persist")
	}
	p.changeActionKit(kit, true)
	settle()
	if service.Preferences.Snapshot().ActionKits != "" || !service.Preferences.Snapshot().DisabledUIPlugins.Enabled(kit.PluginID) {
		t.Fatal("remove failed")
	}
	if other.Snapshot().SavedActions != "重新测试" {
		t.Fatal(other.Snapshot().SavedActions)
	}
	tab.URI = "next"
	v.Frame()
	connectionClick(t, v, "重新测试")
	if p.model.Draft != "重新测试" {
		t.Fatal(p.model.Draft)
	}
	connectionClick(t, v, "移除收藏 · 重新测试")
	settle()
	if len(p.savedActions()) != 0 {
		t.Fatal(p.savedActions())
	}
}
func TestGenUIPanelOpen(t *testing.T) {
	p, session := resourcePageFixture(t)
	v := resourceTester(p, 1040, 700)
	settleResource(t, p, v, func() bool { return p.workspaceResourceSession().loaded })
	if p.actionPanelAvailable() {
		t.Fatal("empty launcher entry")
	}
	replaceTranscript(t, p, chartHistory(session.ID, sheetReply, false)...)
	p.applyDetail()
	if !p.actionPanelAvailable() {
		t.Fatal("missing launcher entry")
	}
	conversation := ui.NewTester(workspaceStaticView(p), 1240, 860)
	connectionClick(t, conversation, "在资料栏打开")
	settleResource(t, p, v, func() bool { return !p.workspaceResourceSession().saving && v.HasText("分支检查") })
	saved, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || len(saved.Tabs) != 1 || saved.Tabs[0].URI != "review" {
		t.Fatal(saved, err)
	}
	p.SetRightPanelPluginEnabled("right.actions", false)
	v.Frame()
	if v.HasText("分支检查") {
		t.Fatal("disabled action panel")
	}
}
