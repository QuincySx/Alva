//go:build desktop

package kit_test

import (
	"testing"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

func TestNavigationComponentsRenderAndTrigger(t *testing.T) {
	backClicked := 0
	histBack, histForward := 0, 0
	crumbClicked := 0
	actionClicked := 0

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			kit.NavBackButton(c, kit.NavBackProps{
				Text:    "返回工作台",
				Label:   "Back to workspace",
				OnClick: func() { backClicked++ },
			})
			kit.NavHistoryButtons(c, kit.NavHistoryProps{
				CanBack:    true,
				CanForward: true,
				OnBack:     func() { histBack++ },
				OnForward:  func() { histForward++ },
			})
			kit.NavBreadcrumbs(c, "crumbs", []kit.NavCrumb{
				{Key: "root", Text: "插件与工具", Label: "Back to plugins", OnClick: func() { crumbClicked++ }},
				{Key: "leaf", Text: "MCP 服务"},
			})
			kit.ViewHeader(c, kit.ViewHeaderProps{
				Title:   "工作区板",
				Meta:    "4 项",
				Icon:    icon.Folder,
				Divider: true,
				Actions: func() {
					kit.Button(c, "新建任务", kit.ButtonProps{Key: "new", Kind: kit.Primary, OnClick: func() { actionClicked++ }})
				},
			})
		})
	}, 720, 400)
	tester.Frame()

	for _, label := range []string{"Back to workspace", "Navigate back", "Navigate forward", "Back to plugins", "新建任务"} {
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	if backClicked != 1 || histBack != 1 || histForward != 1 || crumbClicked != 1 || actionClicked != 1 {
		t.Fatalf("unexpected click counts: back=%d histBack=%d histFwd=%d crumb=%d action=%d",
			backClicked, histBack, histForward, crumbClicked, actionClicked)
	}
}
