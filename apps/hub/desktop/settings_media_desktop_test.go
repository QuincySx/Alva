//go:build desktop

package hubdesktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestMediaReaderSettingsAndComposerDisclosure(t *testing.T) {
	service, _ := connectionsFixture(t)
	ctx := t.Context()
	save := func(name, proto, endpoint string, models ...hub.ConnectionModel) hub.ModelConnection {
		c, err := service.Connections.Save(ctx, hub.ConnectionUpdate{Name: name, Protocol: proto, Endpoint: endpoint, Auth: "none", Enabled: true, Models: models})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	main := save("日常对话", "openai_chat", "http://127.0.0.1:49120/chat", hub.ConnectionModel{ID: "DeepSeek", Enabled: true})
	images := save("工作账号", "openai_chat", "http://127.0.0.1:49121/v1/chat/completions", hub.ConnectionModel{ID: "Vision", Enabled: true, ImageCapable: true}, hub.ConnectionModel{ID: "Speech", Enabled: true, AudioCapable: true}, hub.ConnectionModel{ID: "disabled", ImageCapable: true})
	movies := save("视频账号", "gemini", "http://127.0.0.1:49122/models/{model}:streamGenerateContent", hub.ConnectionModel{ID: "Video", Enabled: true, VideoCapable: true})
	p := NewNativePage(service)
	p.composer.target = main.Target(main.Models[0])
	tester := workspaceShellTester(p, 1150, 820)
	tester.SetTitleBar(ui.TitleBar{Height: 36, Left: 86})
	tester.Frame()
	dir := os.Getenv("ALVA_MODE_AUDIT_DIR")
	shot := func(name string) {
		t.Helper()
		if dir == "" {
			return
		}
		for _, opt := range []struct {
			w, h  int
			dark  bool
			label string
		}{{1150, 820, false, "light"}, {1150, 820, true, "dark"}, {846, 650, false, "narrow"}, {846, 650, true, "narrow-dark"}} {
			tester.SetSize(opt.w, opt.h)
			tester.SetDark(opt.dark)
			tester.Frame()
			tester.Frame()
			saveBotTestPNG(t, tester, dir, name+"-"+opt.label+".png")
		}
		tester.SetSize(1150, 820)
		tester.SetDark(false)
		tester.Frame()
	}
	p.openMediaSettings()
	awaitSettingsForm(t, tester, p)
	if p.settingsForm.editor.media != (hub.MediaFallback{}) {
		t.Fatal("automatic media choice")
	}
	for _, choice := range []struct{ title, model string }{{"图片识别", "工作账号 · Vision"}, {"音频转写", "工作账号 · Speech"}, {"视频理解", "视频账号 · Video"}} {
		connectionClick(t, tester, choice.title+"托底模型")
		if tester.HasText("日常对话 · DeepSeek") || tester.HasText("工作账号 · disabled") {
			t.Fatal("unsupported model listed")
		}
		connectionClick(t, tester, choice.model)
	}
	settingsClick(t, tester, p, "Save media")
	want := hub.MediaFallback{Image: images.Reader(images.Models[0]), Audio: images.Reader(images.Models[1]), Video: movies.Reader(movies.Models[0])}
	if p.settingsForm.view.Capabilities.MediaFallback != want || p.settingsForm.problem != "" {
		t.Fatal("did not save exact choices", p.settingsForm.view.Capabilities.MediaFallback, p.settingsForm.problem, p.settingsForm.errors)
	}
	shot("media-settings")
	p.showConversation()
	tester.Frame()
	attach := func(pic image.Image) {
		t.Helper()
		var img bytes.Buffer
		if err := png.Encode(&img, pic); err != nil {
			t.Fatal(err)
		}
		file, err := service.CaptureComposerImage(ctx, p.workspaceComposerDraftScope(), img.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		p.retainWorkspaceComposerFiles("", []hub.ComposerFile{file})
		waitWorkspace(t, p, tester, func() bool {
			if p.mediaPreview == nil || p.mediaPreview.loading {
				return false
			}
			for _, sel := range p.composerFiles[""] {
				if entry := p.composerPictures.entries[sel]; entry == nil || entry.thumb == nil {
					return false
				}
			}
			return true
		})
	}
	pic := image.NewRGBA(image.Rect(0, 0, 36, 36))
	for i := range 36 {
		for j := range 36 {
			pic.SetRGBA(i, j, color.RGBA{R: uint8(15 + i*3), G: uint8(102 + j*4), B: 235, A: 255})
		}
	}
	attach(pic)
	p.model.Draft = "读一下这张图"
	label := "图片识别 · 工作账号 · Vision"
	if _, ok := tester.Find(label); !ok {
		t.Fatal("missing pre-send reader account", p.composerMediaRoutes(), p.workspaceComposerTarget())
	}
	if problem := p.workspaceAttachmentProblem(); problem != "" {
		t.Fatal("valid media attachment blocked", problem)
	}
	shot("media-preview")
	second := image.NewRGBA(image.Rect(0, 0, 72, 36))
	for x := range 72 {
		for y := range 36 {
			second.SetRGBA(x, y, color.RGBA{R: 255, G: uint8(105 + x*2), B: uint8(y * 3), A: 255})
		}
	}
	attach(second)
	routes := p.composerMediaRoutes()
	if len(routes) != 1 || routes[0].label != "图片识别 ×2 · 工作账号 · Vision" || !strings.Contains(routes[0].tip, "2 次") {
		t.Fatalf("missing individual request count for two files: %+v", routes)
	}
	p.model.Draft = "对比一下这两张图"
	shot("media-pair")
	p.model.Draft = "读一下这张图"
	connectionClick(t, tester, "移除截图 2")
	waitWorkspace(t, p, tester, func() bool { return p.mediaPreview != nil && !p.mediaPreview.loading && len(p.composerFiles[""]) == 1 })
	if _, ok := tester.Find(label); !ok {
		t.Fatal("removing a file did not refresh the reader count")
	}
	p.composer.target = images.Target(images.Models[0])
	tester.Frame()
	if _, ok := tester.Find(label); ok {
		t.Fatal("capable model still shows a paid reader")
	}
	p.composer.target = main.Target(main.Models[0])
	tester.Frame()
	connectionClick(t, tester, label)
	awaitSettingsForm(t, tester, p)
	if p.pane != "media-settings" || p.model.Draft != "读一下这张图" {
		t.Fatal("reader control lost draft or opened wrong pane", p.pane)
	}
	if _, err := service.Connections.SetEnabled(ctx, images.ID, images.Revision, false); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("需重新选择 · Vision") {
		t.Fatal("stale selection shown as usable")
	}
	if problem := p.workspaceAttachmentProblem(); problem == "" {
		t.Fatal("stale reader allowed a send before re-selection")
	}
	connectionClick(t, tester, "图片识别托底模型")
	connectionClick(t, tester, "关闭")
	settingsClick(t, tester, p, "Save media")
	if p.settingsForm.view.Capabilities.MediaFallback.Image != (hub.MediaReader{}) {
		t.Fatal("could not disable a stale selection")
	}
	p.showConversation()
	waitWorkspace(t, p, tester, func() bool { return p.mediaPreview != nil && !p.mediaPreview.loading })
	if problem := p.workspaceAttachmentProblem(); problem != "" || p.model.Draft != "读一下这张图" {
		t.Fatal("disabled reader blocked a reference or lost draft", problem)
	}
	if _, ok := tester.Find("图片识别 · 选择模型"); !ok {
		t.Fatal("missing reader selection shortcut")
	}
}

func TestMediaInputLabelsMatchRouteAndProtocolOverride(t *testing.T) {
	conn := hub.ModelConnection{Protocol: "openai_chat"}
	m := hub.ConnectionModel{ImageCapable: true, AudioCapable: true, VideoCapable: true}
	for _, tc := range []struct{ protocol, label string }{
		{"", "视觉、音频"},
		{"gemini", "视觉、音频、视频"},
		{"openai_responses", "视觉"},
		{"anthropic", "视觉"},
	} {
		m.Protocol = tc.protocol
		if got := modelInputLabel(conn, m); got != tc.label {
			t.Errorf("%s: %s", tc.protocol, got)
		}
	}
}
