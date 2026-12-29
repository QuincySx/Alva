//go:build desktop

package blocks

import (
	"github.com/egoist/mygo/ui"
)

// SourceCapsuleProps configures a clean, minimal two-segment capsule pill
// switching left/right between a rich rendered view and its raw source.
type SourceCapsuleProps struct {
	Key          string
	RenderedText string
	SourceText   string
	RenderedName string // accessible label for left segment (defaults to RenderedText)
	SourceName   string // accessible label for right segment (defaults to SourceText)
	ShowingRaw   bool
	OnSelect     func(showRaw bool)
}

// SourceCapsule renders a crisp left/right segmented capsule (`[ 视图 | 源码 ]`).
func SourceCapsule(c *ui.Context, props SourceCapsuleProps) ui.Element {
	t := c.Theme()
	leftText := props.RenderedText
	if leftText == "" {
		leftText = "视图"
	}
	rightText := props.SourceText
	if rightText == "" {
		rightText = "源码"
	}
	leftLabel := props.RenderedName
	if leftLabel == "" {
		leftLabel = leftText
	}
	rightLabel := props.SourceName
	if rightLabel == "" {
		rightLabel = rightText
	}

	trackBg := t.SurfaceHover.Alpha(0.75)
	trackBorder := t.Border.Alpha(0.65)
	activeBorder := t.Border.Alpha(0.8)

	row := ui.Row(c.Key(props.Key)).Padding(2, 2).Gap(2).Radius(999).
		Background(trackBg).AlignItems(ui.Center).Shrink(0).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Stroke(r, trackBorder, 999, 1)
		})
	row.Children(func() {
		segment := func(segKey, text, accessLabel string, active bool, showRaw bool) {
			btn := ui.ButtonBase(c.Key(segKey)).Label(accessLabel).
				Height(22).Padding(0, 9).Radius(999).
				AlignItems(ui.Center).Justify(ui.Center).Selected(active).
				OnClick(func() {
					if props.OnSelect != nil && props.ShowingRaw != showRaw {
						props.OnSelect(showRaw)
					}
				})
			if active {
				btn.Background(t.Surface).DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Stroke(r, activeBorder, 999, 1)
				})
			} else if btn.Hovered() || btn.FocusVisible() {
				btn.Background(t.Surface.Alpha(0.5))
			}
			btn.Children(func() {
				fg := t.TextMuted
				weight := 400
				if active {
					fg = t.Text
					weight = 600
				}
				ui.Text(c, text).FontSize(11).FontWeight(weight).TextColor(fg).SingleLine()
			})
		}
		segment("rendered", leftText, leftLabel, !props.ShowingRaw, false)
		segment("source", rightText, rightLabel, props.ShowingRaw, true)
	})
	return row
}
