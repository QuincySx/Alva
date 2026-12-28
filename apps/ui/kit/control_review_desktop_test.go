//go:build desktop

package kit

import (
	"os"
	"testing"

	"github.com/QuincySx/Alva/apps/ui/kit/internal/force"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// TestControlReview renders the actual controls side by side. Force scopes
// supply simultaneous interaction states without changing the event handlers.
func TestControlReview(t *testing.T) {
	if os.Getenv("ALVA_KIT_SHOTS") == "" {
		t.Skip("set ALVA_KIT_SHOTS for the visual review")
	}
	if err := theme.RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	type sample struct {
		title    string
		state    force.State
		disabled bool
	}
	columns := []sample{{"默认", force.None, false}, {"悬停", force.Hover, false}, {"键盘焦点", force.Focus, false}, {"按下", force.Pressed, false}, {"禁用", force.None, true}}
	view := func(c *ui.Context) {
		theme.Apply(c, theme.Options{ReduceMotion: true})
		ink := c.Theme()
		ui.Column(c).Fill().Padding(28, 32).Background(ink.Surface).Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Height(32).Children(func() {
				ui.Text(c, "基础控件").FontSize(18).FontWeight(600).Width(128)
				for _, col := range columns {
					ui.Text(c, col.title).FontSize(13).TextColor(ink.TextMuted).Width(156)
				}
			})
			line := func() { ui.Box(c).FillWidth().Height(1).Background(ink.Border.Alpha(.65)) }
			row := func(label string, build func(*ui.Context, bool)) {
				ui.Row(c.Key(label)).Height(36).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).FontSize(13).TextColor(ink.TextMuted).Width(128)
					for _, col := range columns {
						key := c.Key(col.title)
						ui.Column(key).Width(156).Justify(ui.Center).AlignItems(ui.Start).Children(func() {
							force.With(col.state, func() { build(key, col.disabled) })
						})
					}
				})
			}
			line()
			for _, item := range []struct {
				title, label string
				kind         ButtonKind
			}{{"主按钮", "保存更改", Primary}, {"次按钮", "取消", Secondary}, {"文字按钮", "恢复默认", Ghost}} {
				row(item.title, func(c *ui.Context, off bool) { Button(c, item.label, ButtonProps{Kind: item.kind, Disabled: off}) })
			}
			line()
			row("输入框", func(c *ui.Context, off bool) {
				var value string
				Input(c, &value, InputProps{Label: "项目名称", Placeholder: "项目名称", Width: 134, Disabled: off})
			})
			row("下拉选择", func(c *ui.Context, off bool) {
				v := 1
				Select(c, &v, []Option[int]{{Value: 1, Label: "自动选择"}}, SelectProps{Label: "协作方式", Disabled: off}).Width(134)
			})
			line()
			for _, selected := range []bool{false, true} {
				label := "未勾选"
				if selected {
					label = "已勾选"
				}
				row(label, func(c *ui.Context, off bool) {
					v := selected
					Checkbox(c, &v, "启用同步", CheckboxProps{Disabled: off})
				})
			}
			row("单选", func(c *ui.Context, off bool) {
				v := 1
				RadioGroup(c, "保存位置", true, func() { Radio(c, &v, 1, "仅本地", RadioProps{Disabled: off}) })
			})
			row("开关", func(c *ui.Context, off bool) {
				state := force.Current()
				ui.Row(c).Gap(12).Children(func() {
					for _, v := range []bool{false, true} {
						key := "关闭"
						if v {
							key = "开启"
						}
						force.With(state, func() { Switch(c, &v, key, SwitchProps{Key: key, Disabled: off}) })
					}
				})
			})
		})
	}
	for _, dark := range []bool{false, true} {
		tester := ui.NewTester(view, 972, 560)
		tester.SetDark(dark)
		for _, scale := range []float32{1, 2} {
			tester.SetScale(scale)
			tester.Frame()
			kittest.Screenshot(t, tester, "controls-"+darkName(dark)+map[float32]string{1: "", 2: "-2x"}[scale])
		}
	}
}
