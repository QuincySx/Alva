//go:build desktop

package hubdesktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/ailoom"
	"github.com/QuincySx/Alva/apps/artideck"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/smallpen"
	"github.com/egoist/mygo/ui"
)

func saveWave9PNG(t *testing.T, view *ui.Tester, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	encodeErr := png.Encode(f, view.Image())
	closeErr := f.Close()
	if encodeErr != nil || closeErr != nil {
		t.Fatal(encodeErr, closeErr)
	}
}

func TestWave9PluginScreenshots(t *testing.T) {
	dir := os.Getenv("ALVA_WAVE9_SHOT_DIR")
	if dir == "" {
		t.Skip("set ALVA_WAVE9_SHOT_DIR to capture Wave 9 plugin screenshots")
	}
	p, session := ailoomPageFixture(t)
	root := session.Workspace
	if _, err := ailoom.Init(root); err != nil {
		t.Fatal(err)
	}
	if _, err := ailoom.Write(root, ".ailoom/notes/arch.md", "三层插件架构", "纯标准库 CLI/MCP、跨 Agent SKILL 清单、Alva 原生右侧面板。\n\n- 严格遵循 ADR 0013\n- 自动打开不改变分栏宽度"); err != nil {
		t.Fatal(err)
	}
	if err := ailoom.SetPinned(root, ".ailoom/notes/arch.md", true); err != nil {
		t.Fatal(err)
	}
	if _, err := ailoom.Write(root, ".ailoom/notes/release.md", "发布清单", "检查 go vet、架构边界、6 分片桌面测试与实机预览。"); err != nil {
		t.Fatal(err)
	}
	if _, err := smallpen.InitStarter(root, "demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := smallpen.AddReview(root, "demo.smallpen", "page", "pages/home.html", "收紧顶部内边距至 6px", "PM"); err != nil {
		t.Fatal(err)
	}
	if _, err := artideck.InitDemo(root); err != nil {
		t.Fatal(err)
	}

	view := resourceTester(p, 1100, 760)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession() != nil && p.workspaceResourceSession().loaded })
	branch := p.transcriptBinding().branch

	for _, item := range []struct {
		kind, title, shot string
		settle            func() bool
	}{
		{workspaceAiloomViewKind, workspaceAiloomPanelName, "wave9-ailoom", func() bool { return view.HasText("三层插件架构") && view.HasText("引用到对话") }},
		{workspaceSmallPenViewKind, workspaceSmallPenPanelName, "wave9-smallpen", func() bool { return view.HasText("结构大纲") || view.HasText("01 首页") }},
		{workspaceArtideckViewKind, workspaceArtideckPanelName, "wave9-artideck", func() bool { return view.HasText("提交反馈") && view.HasText("工作台视觉方案") }},
	} {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: item.kind, Title: item.title, BranchID: branch})
		settled := false
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			view.Frame()
			if item.settle() {
				settled = true
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if !settled {
			t.Fatalf("%s panel failed to settle; visible texts: %v", item.shot, view.Texts())
		}
		for _, mode := range []struct {
			suffix string
			dark   bool
		}{{"-light.png", false}, {"-dark.png", true}} {
			view.SetDark(mode.dark)
			view.Frame()
			view.Frame()
			saveWave9PNG(t, view, dir, item.shot+mode.suffix)
		}
		view.SetDark(false)
		if item.shot == "wave9-smallpen" {
			_ = view.Click("令牌")
			for i := 0; i < 6; i++ {
				view.Frame()
			}
			saveWave9PNG(t, view, dir, "wave9-smallpen-tokens-light.png")
		}
		if item.shot == "wave9-artideck" {
			_ = view.Click("工作台视觉方案")
			for i := 0; i < 6; i++ {
				view.Frame()
			}
			saveWave9PNG(t, view, dir, "wave9-artideck-artboard-light.png")
		}
	}
}
