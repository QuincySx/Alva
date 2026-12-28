//go:build desktop

package panels

import (
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// Chip renders a compact, quiet status/type badge matching
// Alva's neutral surface system.
func Chip(c *ui.Context, key, label string, bg, fg ui.Color) ui.Element {
	return ui.Row(c.Key(key)).Padding(2, 6).Radius(theme.RadiusSmall).Shrink(0).Background(bg).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(theme.FontSizeCaption).LineHeight(1.25).TextColor(fg).SingleLine()
	})
}
func RouteStatusLabel(routed string) string {
	switch routed {
	case "waiter":
		return "已唤醒等待方"
	case "interject":
		return "已插入当前轮"
	case "queued":
		return "已加入队列"
	case "turn":
		return "已开启新对话"
	case "published_but_unsent":
		return "已保存（待审批）"
	default:
		return "已提交"
	}
}
func ToneColor(pl theme.Palette, tone string) ui.Color {
	switch tone {
	case "accent":
		return theme.UI(pl.Accent)
	case "success", "pass":
		return theme.UI(pl.Success)
	case "warning", "warn":
		return theme.UI(pl.Warning)
	case "danger", "fail":
		return theme.UI(pl.Danger)
	default:
		return theme.UI(pl.Secondary)
	}
}

func CheckStatusChip(pl theme.Palette, status string) (string, ui.Color, ui.Color) {
	switch status {
	case "pass":
		return "通过", theme.UI(pl.SuccessBg), theme.UI(pl.Success)
	case "warn":
		return "警告", theme.UI(pl.WarningBg), theme.UI(pl.Warning)
	case "fail":
		return "失败", theme.UI(pl.DangerBg), theme.UI(pl.Danger)
	default:
		return status, theme.UI(pl.Subtle), theme.UI(pl.Secondary)
	}
}

func ParseHexColor(raw string) (ui.Color, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(s) != 6 {
		return ui.Color{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return ui.Color{}, false
	}
	return ui.RGB(uint8(v>>16), uint8((v>>8)&0xff), uint8(v&0xff)), true
}
