// INPUT: Injected panel and preview plugins, real workspace tabs, SQLite preferences and MyGo frames
// OUTPUT: Persistence, priority, fallback, cross-window enablement and optional light/dark screenshots
// POS: [L7 Hub UI test] Uses the same launchers, switches and bounded file readers as the native window.
//go:build desktop

package hubdesktop

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func savePluginFrames(t *testing.T, view *ui.Tester, name string) {
	dir := os.Getenv("ALVA_UI_PLUGIN_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		view.SetDark(v.dark)
		view.Frame()
		f, err := os.Create(filepath.Join(dir, name+"-"+v.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(f, view.Image())
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			t.Fatal(err, closeErr)
		}
	}
	view.SetDark(false)
}
func TestRightPanelPluginDurableAndDisabled(t *testing.T) {
	p, session := resourcePageFixture(t)
	var stops, loads, ticks, observes, forgets int
	const kind = "plugin:notes"
	plugin := RightPanelPlugin{ID: "right.notes", Name: "项目笔记", Entries: []RightPanelEntry{{Kind: kind, Title: "项目笔记", Icon: icon.Folder}}, Views: []RightPanelView{{Kind: kind, Icon: "file-text", Load: func(*hub.WorkspaceTab) { loads++ }, Tick: func(*hub.WorkspaceTab) { ticks++ }, Build: func(c *ui.Context, tab *hub.WorkspaceTab) { ui.Text(c, "本次迭代笔记") }}}, Stop: func() { stops++ }, Observe: func() { observes++ }, Forget: func(string) { forgets++ }}
	if err := p.RegisterRightPanelPlugin(plugin); err != nil {
		t.Fatal(err)
	}
	if err := p.RegisterRightPanelPlugin(plugin); err == nil {
		t.Fatal("duplicate")
	}
	view := resourceTester(p, 900, 680)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, view, "Open resource workspace")
	connectionClick(t, view, "项目笔记")
	if !view.HasText("本次迭代笔记") || loads == 0 {
		t.Fatal("plugin was not built")
	}
	p.tickWorkspacePanels()
	p.observeWorkspaceResources()
	if ticks == 0 || observes == 0 {
		t.Fatal("lifecycle hooks missing")
	}
	settleResource(t, p, view, func() bool { s := p.workspaceResourceSession(); return !s.saving })
	restored, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || len(restored.Tabs) != 1 || restored.Tabs[0].Kind != kind {
		t.Fatal(restored, err)
	}
	savePluginFrames(t, view, "panel")
	before := stops
	p.SetRightPanelPluginEnabled(plugin.ID, false)
	view.Frame()
	if !view.HasText("面板插件未启用或未安装") || stops <= before {
		t.Fatal("no fallback or stop")
	}
	if !NewNativePage(p.Service).resourcePanels.unavailable(kind) {
		t.Fatal("another window leaked plugin state")
	}
	connectionClick(t, view, "关闭标签页")
	if forgets == 0 {
		t.Fatal("view not forgotten")
	}
}
func TestCustomRightPreviewPriorityAndRaw(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"example.json": "{\"value\":42}"})
	custom := RightPreviewPlugin{ID: "preview.json", Name: "JSON", Priority: 100, Match: func(x RightPreviewContext) bool { return filepath.Ext(x.Name) == ".json" }, Build: func(c *ui.Context, x RightPreviewContext) (bool, bool) { ui.Text(c, "JSON 预览"); return true, false }}
	if err := p.RegisterRightPreviewPlugin(custom); err != nil {
		t.Fatal(err)
	}
	view := resourceTester(p, 860, 690)
	openWorkspaceFilesForTest(t, p, view)
	settleResource(t, p, view, func() bool { return resourceFilesCount(p) == 1 })
	connectionClick(t, view, "Open resource example.json")
	settleResource(t, p, view, func() bool { return view.HasText("JSON 预览") })
	connectionClick(t, view, "查看源码")
	if view.HasText("JSON 预览") {
		t.Fatal("raw view intercepted")
	}
	connectionClick(t, view, "查看预览")
	if !view.HasText("JSON 预览") {
		t.Fatal("did not restore")
	}
	p.SetRightPreviewPluginEnabled(custom.ID, false)
	view.Frame()
	if view.HasText("JSON 预览") {
		t.Fatal("disabled preview shown")
	}
}
func TestDeclinedPreviewFallsThroughToAudio(t *testing.T) {
	p, view := openWorkspaceMediaFixture(t, map[string]string{"tone.wav": string(workspaceWAVTestData())})
	err := p.RegisterRightPreviewPlugin(RightPreviewPlugin{
		ID: "preview.custom-wav", Name: "WAV", Category: UIPluginMedia, Priority: 100,
		Match: func(x RightPreviewContext) bool { return filepath.Ext(x.Name) == ".wav" },
		Build: func(*ui.Context, RightPreviewContext) (bool, bool) { return false, false },
	})
	if err != nil {
		t.Fatal(err)
	}
	waitWorkspaceMedia(t, p, view, "tone.wav")
	player := p.resources.fileMedia.player
	p.SetRightPreviewPluginEnabled("preview.markdown", false)
	view.Frame()
	if p.resources.fileMedia.player != player {
		t.Fatal("unrelated switch interrupted the media reader")
	}
	if p.resources.fileMedia.player.Playing() {
		t.Fatal("fallback unexpectedly started playback")
	}
}

func TestUIPluginSwitchPersistsAndPropagates(t *testing.T) {
	s := preferenceFixture(t)
	p := NewNativePage(s)
	p.setPane("ui-plugins")
	view, _ := preferenceTester(p)
	if !view.HasText("中间渲染") {
		t.Fatal(view.Texts())
	}
	p.uiPluginSettings.saving = true
	if event := new(mygo.CloseEvent); !p.guardPreferencesClose(event) || !event.DefaultPrevented() {
		t.Fatal("close did not wait for plugin preference write")
	}
	p.uiPluginSettings.saving = false
	connectionClick(t, view, "启用图表")
	for deadline := time.Now().Add(4 * time.Second); p.uiPluginSettings.saving && time.Now().Before(deadline); {
		view.Frame()
		time.Sleep(time.Millisecond)
	}
	if p.transcriptMarkdown.Code["chart"] != nil || s.Preferences.Snapshot().DisabledUIPlugins.Enabled("middle.chart") {
		t.Fatal("switch not committed", p.uiPluginSettings.problem)
	}
	savePluginFrames(t, view, "settings")
	port := s.Store.(hub.PreferencesStore)
	other, err := product.NewPreferencesService(t.Context(), port)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(context.Background())
	if other.Snapshot().DisabledUIPlugins.Enabled("middle.chart") || NewNativePage(s).transcriptMarkdown.Code["chart"] != nil {
		t.Fatal("restart or window restore failed")
	}
}

func TestPluginTranscriptMediaAndChart(t *testing.T) {
	p, session := resourcePageFixture(t)
	art, err := os.ReadFile("../../../tools/package/macos/icon-1024.png")
	if err != nil {
		t.Fatal(err)
	}
	writeResourceFiles(t, session.Workspace, map[string]string{"alva.png": string(art)})
	reply := "```media\n{\"kind\":\"image\",\"path\":\"alva.png\",\"title\":\"Alva 应用图标\",\"alt\":\"Alva 图标预览\"}\n```\n\n" + chartReply(chartFixtures["bar"])
	replaceTranscript(t, p, chartHistory(session.ID, reply, false)...)
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1440, 1080)
	t.Cleanup(p.inlineMedia.reset)
	settleResource(t, p, tester, func() bool {
		for _, e := range p.inlineMedia.cache {
			if e.bitmap != nil {
				return true
			}
		}
		return false
	})
	if !tester.HasText("月销售额") {
		t.Fatal("chart missing")
	}
	savePluginFrames(t, tester, "transcript")
}
