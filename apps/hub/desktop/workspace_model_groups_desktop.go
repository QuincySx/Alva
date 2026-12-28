//go:build desktop

package hubdesktop

import (
	"fmt"

	"github.com/QuincySx/Alva/apps/hub/desktop/internal/modelmenu"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// buildModelGroupFilterBar renders a compact, wrapping row of vendor/series
// filter pills ("全部" + each bucket with count). Returns early when fewer than
// two buckets exist so short lists stay uncluttered.
func buildModelGroupFilterBar(c *ui.Context, key, label, selected string, groups modelmenu.Groups, onSelect func(string)) {
	if !groups.Active() {
		return
	}
	t := c.Theme()
	ui.Row(c.Key(key)).Label(label).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		renderChip := func(chipKey, text, value string, count int) {
			active := selected == value
			btn := ui.ButtonBase(c.Key("grp-"+chipKey)).Label(label+": "+text).Role(ui.RoleRadio).Checked(active).
				Height(24).Padding(0, 9).Gap(4).Radius(theme.RadiusPill).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).OnClick(func() { onSelect(value) })
			if active {
				btn.Background(workspacePalette(c).selection).TextColor(t.Accent)
			} else if btn.Hovered() || btn.FocusVisible() {
				btn.Background(workspacePalette(c).hover).TextColor(t.Text)
			} else {
				btn.Background(workspacePalette(c).subtle).TextColor(t.TextMuted)
			}
			btn.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
				if btn.FocusVisible() {
					paintWorkspaceInputStroke(painter, bounds, theme.RadiusPill, t, t.Border, true, false)
					return
				}
				if active {
					painter.Stroke(bounds, t.Accent.Alpha(.35), theme.RadiusPill, 1)
				} else {
					painter.Stroke(bounds, t.Border.Alpha(.7), theme.RadiusPill, 1)
				}
			})
			btn.Children(func() {
				weight := 400
				if active {
					weight = 600
				}
				ui.Text(c, text).FontSize(workspaceFontCaption).FontWeight(weight).LineHeight(1.3).SingleLine()
				if count > 0 {
					countColor := t.TextMuted
					if active {
						countColor = t.Accent.Alpha(.75)
					}
					ui.Text(c, fmt.Sprintf("%d", count)).FontSize(10).LineHeight(1.2).TextColor(countColor).SingleLine()
				}
			})
		}
		renderChip("all", "全部", "", 0)
		for _, bucket := range groups.Buckets {
			renderChip(bucket.Label, bucket.Label, bucket.Label, bucket.Count)
		}
	})
}
