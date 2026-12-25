//go:build desktop

package kit

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func TestIconButtonTooltipShowsOnHoverRestAndKeyboardFocus(t *testing.T) {
	tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		IconButton(c, icon.Copy, "复制全文", IconButtonProps{Tooltip: "复制整条回复", Key: "copy"})
	}), 320, 160)
	r, _ := tester.Find("复制全文")
	tester.Move(r.X+r.W/2, r.Y+r.H/2)
	if tester.HasText("复制整条回复") {
		t.Fatal("tip appeared before the pointer rested")
	}
	tester.Advance(700 * time.Millisecond)
	if !tester.HasText("复制整条回复") {
		t.Fatal("tip did not appear after the pointer rested")
	}
	tester.Key(0, ui.KeyEscape)
	if tester.HasText("复制整条回复") {
		t.Fatal("Escape did not hide the tip")
	}
	tester.Move(0, 0)
	tester.Key(0, ui.KeyTab)
	if !tester.HasText("复制整条回复") {
		t.Fatal("tip did not appear at once on keyboard focus")
	}
}

func TestTooltipDefaultsToTheLabelAndPaintsTheDesignTip(t *testing.T) {
	tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		IconButton(c, icon.Trash, "删除会话", IconButtonProps{Key: "trash"})
	}), 320, 160)
	tester.Key(0, ui.KeyTab)
	if !tester.HasText("删除会话") {
		t.Fatal("tip missing")
	}
	// The tip's body is the surface role with a border; sample the page canvas vs the tip surface through its text box.
	var tip ui.Rect
	for _, s := range tester.Texts() {
		if s == "删除会话" {
			if rect, ok := tester.Find(s); ok {
				tip = rect
			}
		}
	}
	if tip.W == 0 {
		t.Fatal("could not locate the tip text")
	}
	if got := kittest.PixelAt(tester, 320, tip.X-theme.Space1, tip.Y+tip.H/2); !kittest.Within(got, theme.UI(theme.Light.Surface), 3) {
		t.Fatalf("tip is not the surface color: %v", got)
	}
}

func TestTooltipWithEmptyTextAttachesNothing(t *testing.T) {
	tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		a := ui.ButtonBase(c.Key("a")).Label("锚点")
		if Tooltip(c, a, "").Valid() {
			t.Error("an empty tooltip produced a tip")
		}
	}), 200, 100)
	_ = tester
}

func TestTooltipKeepsAdjacentTabStopsStable(t *testing.T) {
	for _, kind := range []string{"plain", "rich"} {
		t.Run(kind, func(t *testing.T) {
			tester := ui.NewTester(func(c *ui.Context) {
				ui.Row(c).Fill().Justify(ui.Center).AlignItems(ui.Center).Gap(48).Children(func() {
					for _, key := range []string{"first", "second"} {
						anchor := ui.Button(c.Key(key), "操作")
						if kind == "plain" {
							Tooltip(c, anchor, "查看详情")
						} else {
							RichTooltip(c, anchor, RichTooltipProps{Title: "查看详情"})
						}
					}
					// Like Direct's session list, this sibling has no explicit key.
					ui.Column(c).Children(func() { ui.Button(c.Key("next"), "下一项") })
				})
			}, 640, 200)
			tester.Key(0, ui.KeyTab)
			first, ok := tester.Find("查看详情")
			tester.Key(0, ui.KeyTab)
			second, moved := tester.Find("查看详情")
			if !ok || !moved || second.X <= first.X {
				t.Fatal("shared tooltip text did not follow its anchor", first, second)
			}
			tester.Key(0, ui.KeyTab)
			if !tester.Focused("下一项") || tester.HasText("查看详情") {
				t.Fatal("hiding the tooltip stole focus from the next control")
			}
			tester.Key(ui.Shift, ui.KeyTab)
			if back, ok := tester.Find("查看详情"); !ok || back != second {
				t.Fatal("reverse Tab did not return to the same anchor", back, second)
			}
		})
	}
}

func TestFieldHelpAppearsOnFocusAndErrorsStayVisible(t *testing.T) {
	value := ""
	tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		Field(c, FieldProps{Title: "地址", Hint: "使用服务提供的完整 URL", Error: "地址无效", Key: "field"}, func() {
			Input(c, &value, InputProps{Key: "input"})
		})
	}), 500, 260)
	if tester.HasText("使用服务提供的完整 URL") || !tester.HasText("地址无效") {
		t.Fatal("only the active validation error should be shown by default")
	}
	tester.Key(0, ui.KeyTab)
	if !tester.Focused("地址的说明") || !tester.HasText("使用服务提供的完整 URL") {
		t.Fatal("keyboard focus did not expose field help")
	}
	tester.Key(0, ui.KeyEscape)
	if tester.HasText("使用服务提供的完整 URL") || !tester.HasText("地址无效") {
		t.Fatal("dismissing help changed visibility of the validation error")
	}
}

func TestRichTooltipRendersStructuredTitleBadgeShortcutAndMeta(t *testing.T) {
	tester := ui.NewTester(func(c *ui.Context) {
		kittest.Centered(func(c *ui.Context) {
			ui.Column(c).Padding(160, 0, 0, 0).AlignItems(ui.Center).Children(func() {
				btn := Button(c, "DeepSeek V4.1 Flash", ButtonProps{Key: "model-btn"})
				RichTooltip(c, btn, RichTooltipProps{
					Title:    "DeepSeek V4.1 Flash 1214",
					Badge:    "高",
					Shortcut: "⌘K",
					Subtitle: "deepseek-v4.1-flash",
					Meta: []TooltipMeta{
						{Label: "来源", Value: "OpenCode Go"},
						{Label: "执行器", Value: "Alva"},
						{Label: "协议", Value: "OpenAI Chat Completions"},
					},
				})
			})
		})(c)
	}, 440, 280)
	tester.Key(0, ui.KeyTab)
	for _, want := range []string{"DeepSeek V4.1 Flash 1214", "高", "⌘K", "deepseek-v4.1-flash", "来源", "OpenCode Go", "执行器", "Alva"} {
		if !tester.HasText(want) {
			t.Fatalf("rich tooltip missing %q: %q", want, tester.Texts())
		}
	}
	if dir := os.Getenv("ALVA_RICH_TIP_SHOT_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0700)
		save := func(name string) {
			f, err := os.Create(filepath.Join(dir, name))
			if err == nil {
				_ = png.Encode(f, tester.Image())
				_ = f.Close()
			}
		}
		save("rich-tooltip-light.png")
		tester.SetDark(true)
		tester.Frame()
		save("rich-tooltip-dark.png")
	}
}
