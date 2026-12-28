//go:build desktop

package hubdesktop

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/webreader"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceConversationMoreMenuTrimmed(t *testing.T) {
	p, _, _, _ := botPageFixture(t)
	view := workspaceShellTester(p, 1280, 860)
	if err := view.Click("Current conversation actions"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	items := view.Menu()
	for _, removed := range []string{"对话", "执行过程", "协作", "自动化"} {
		for _, it := range items {
			if it == removed {
				t.Fatalf("redundant item %q must be removed from more menu: %q", removed, items)
			}
		}
	}
	if err := view.ChooseMenuItem("路由与故障切换"); err != nil {
		t.Fatalf("expected 路由与故障切换 in more menu: %v", err)
	}
	view.Frame()
	if p.pane != "routing" {
		t.Fatalf("expected pane=routing, got %q", p.pane)
	}
}

func TestWorkspaceBrowserElementPickerCitesAndAsks(t *testing.T) {
	p, _, lead, _ := botPageFixture(t)
	p.resources.suppressed = false
	tab := hub.WorkspaceTab{ID: "browser-1", Kind: "browser", Title: "浏览器", BranchID: p.detail.Session.ActiveBranchID}
	p.webReader.session = lead.ID
	p.webReader.tab = tab.ID
	p.webReader.address = "https://example.com/docs"
	p.webReader.history = []webreader.Document{
		{
			Title:   "示例文档",
			Address: "https://example.com/docs",
			Text:    "第一段核心说明，用于验证浏览器元素拾取。\n\n第二段补充细节。",
			Links:   []webreader.Link{{Title: "API 参考", Address: "https://example.com/api"}},
		},
	}
	p.webReader.index = 0

	view := ui.NewTester(func(c *ui.Context) {
		p.buildWorkspaceBrowser(c, &tab)
	}, 1040, 680)
	view.Frame()

	// Toggle Chrome-style inspect mode.
	if err := view.Click("拾取页面元素"); err != nil {
		t.Fatalf("inspect toggle click failed: %v", err)
	}
	view.Frame()
	if !p.webReader.inspecting {
		t.Fatal("expected inspecting mode enabled")
	}
	// Pick the first paragraph element.
	if err := view.Click("拾取元素 p"); err != nil {
		t.Fatalf("pick paragraph failed: %v", err)
	}
	view.Frame()
	if p.webReader.picked == nil || p.webReader.picked.Tag != "p" || !strings.Contains(p.webReader.picked.Selector, "p:nth-of-type(1)") {
		t.Fatalf("unexpected picked element: %+v", p.webReader.picked)
	}
	if dir := os.Getenv("ALVA_INSPECT_SHOT_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		if f, err := os.Create(filepath.Join(dir, "browser-picker-light.png")); err == nil {
			_ = png.Encode(f, view.Image())
			_ = f.Close()
		}
		view.SetDark(true)
		view.Frame()
		if f, err := os.Create(filepath.Join(dir, "browser-picker-dark.png")); err == nil {
			_ = png.Encode(f, view.Image())
			_ = f.Close()
		}
		view.SetDark(false)
		view.Frame()
	}

	// Click 问这块 -> stages structured web citation into Composer draft without auto-sending.
	if err := view.Click("问选中元素"); err != nil {
		t.Fatalf("click 问选中元素 failed: %v", err)
	}
	view.Frame()
	if !strings.Contains(p.model.Draft, "[网页引用] 示例文档") || !strings.Contains(p.model.Draft, "main > p:nth-of-type(1)") || !strings.Contains(p.model.Draft, "第一段核心说明") {
		t.Fatalf("draft missing structured browser citation: %q", p.model.Draft)
	}
	if p.webReader.inspecting || p.webReader.picked != nil {
		t.Fatal("expected inspect mode cleared after citing element")
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("问这块 must stage draft, never auto-send")
	}
}
