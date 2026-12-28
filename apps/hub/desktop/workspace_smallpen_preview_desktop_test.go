//go:build desktop

package hubdesktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/smallpen"
)

func TestSmallPenComponentPreviewAndReset(t *testing.T) {
	p, session := smallpenPageFixture(t, "")
	if _, err := smallpen.InitStarter(session.Workspace, "design"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(session.Workspace, "design.smallpen/components/Button.html")
	before := smallpenHashFile(t, file)
	fake := &fakeHTMLPreviews{height: 100}
	p.html.open = fake.open
	view := resourceTester(p, 398, 700)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })
	click := func(label string) { connectionClick(t, view, label); view.Frame() }
	click("Open resource workspace")
	click("设计稿")
	settleResource(t, p, view, func() bool { return view.HasText("01 首页") })
	click("组件")
	waitForDoc := func(title, content string) {
		t.Helper()
		settleResource(t, p, view, func() bool {
			if _, ok := view.Find("Plugin HTML live " + title); !ok {
				return false
			}
			fake.mu.Lock()
			defer fake.mu.Unlock()
			return len(fake.documents) > 0 && strings.Contains(fake.documents[len(fake.documents)-1], content)
		})
	}
	waitForDoc("Button", "bg-accent")
	if dir := os.Getenv("ALVA_SMALLPEN_SHOTS"); dir != "" {
		saveWave9PNG(t, view, dir, "controls.png")
	}
	canvas, _ := view.Find("Plugin HTML live Button")
	param, ok := view.Find("组件参数 Kind")
	if !ok || param.W < 64 || param.Y+param.H > canvas.Y || canvas.H < 96 {
		t.Fatalf("controls=%+v canvas=%+v", param, canvas)
	}
	click("组件参数 Kind")
	click("Secondary")
	waitForDoc("Button", "bg-subtle border border-border")
	click("深色预览")
	waitForDoc("Button", `<html lang="zh-CN" data-appearance="dark"`)
	click("重置组件参数")
	waitForDoc("Button", "bg-accent")
	click("Card")
	waitForDoc("Card", "卡片正文内容")
	if _, ok := view.Find("组件参数 Kind"); ok {
		t.Fatal("old component fields survived selection")
	}
	click("结构")
	settleResource(t, p, view, func() bool { fake.mu.Lock(); defer fake.mu.Unlock(); return fake.alive == 0 })
	click("预览")
	waitForDoc("Card", "卡片正文内容")
	click("页面")
	if !view.HasText("HTML") {
		t.Fatal("page lost its mode switch")
	}
	click("HTML")
	waitForDoc("01 首页", "首页")
	click("令牌")
	settleResource(t, p, view, func() bool { fake.mu.Lock(); defer fake.mu.Unlock(); return fake.alive == 0 })
	if smallpenHashFile(t, file) != before {
		t.Fatal("preview mutated the design")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.maxAlive != 1 {
		t.Fatalf("%d concurrent preview surfaces", fake.maxAlive)
	}
}
