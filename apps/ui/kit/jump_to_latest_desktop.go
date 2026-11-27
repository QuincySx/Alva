// INPUT: Alva palette and spacing, Lucide ArrowUp, MyGo ButtonBase input and focus.
// OUTPUT: JumpToLatest, the neutral floating capsule for returning to the latest messages.
// POS: [L7 Kit] Paints a compact action while its caller owns placement and scrolling.
//go:build desktop

package kit

import (
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/audit"
	"github.com/QuincySx/Alva/apps/ui/kit/internal/force"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const jumpToLatestWidth = 118

// JumpToLatest draws the floating action. Its caller decides when and where to show it.
func JumpToLatest(c *ui.Context, onClick func()) ui.Element {
	const label = "跳到最新消息"
	audit.Named("JumpToLatest", label)
	pl, fs := pal(c), force.Take()
	b := ui.ButtonBase(c).Label(label).Width(jumpToLatestWidth).MaxWidthPercent(100).Height(theme.ControlHeight).
		Padding(0, theme.Space2).Gap(theme.Space2).Radius(theme.RadiusPill).FocusRing(false).
		TextColor(col(pl.Text)).OnClick(onClick)
	fill, border := pl.Hover, pl.Hover
	switch {
	case fs.Pressed(b.Pressed()):
		fill, border = pl.Border, pl.ControlBorder
	case fs.Hovered(b.Hovered()):
		fill, border = pl.Border, pl.Border
	}
	b.Background(col(fill))
	popupShadow(b, pl)
	focused := fs.Focused(b.FocusVisible())
	b.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if focused {
			focusRing(pt, r, theme.RadiusPill, col(fill), col(pl.Accent))
		} else {
			pt.Stroke(r, col(border), theme.RadiusPill, 1)
		}
	})
	b.Children(func() {
		Icon(c, icon.ArrowUp, IconProps{Small: true}).Scale(1, mirror)
		ui.Text(c, label).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).
			LineHeight(theme.LineNormal).SingleLine().MinWidth(0).Shrink(1)
	})
	return b
}
