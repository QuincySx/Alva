//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

func compareTraceStarts(a, b product.TraceStep) int {
	if a.Start.IsZero() != b.Start.IsZero() {
		if a.Start.IsZero() {
			return 1
		}
		return -1
	}
	return a.Start.Compare(b.Start)
}

// The ruler stays above the virtualized list. Rows and ruler always share
// their column sizes and a real-time scale, even with a compressed overview.
type traceColumns struct {
	name, duration float32
	divisions      int
}

func traceColumnWidths(w float32) traceColumns {
	if w <= 0 {
		w = 320
	}
	name := min(232, max(86, w*0.36))
	duration := float32(72)
	if w < 315 {
		duration = 64
	}
	divisions := 2
	if w-name-duration >= 290 {
		divisions = 4
	}
	return traceColumns{name, duration, divisions}
}

func (col traceColumns) durationCell(c *ui.Context, value string, color ui.Color) {
	ui.Row(c).Width(col.duration).Shrink(0).PaddingEnd(12).Justify(ui.End).AlignItems(ui.Center).Children(func() {
		ui.Text(c, value).SingleLine().MinWidth(0).FontSize(workspaceFontCaption).TextColor(color)
	})
}

func traceBarRect(r ui.Rect, bar product.TraceBar) ui.Rect {
	// Keep point events visible, including one exactly on the final tick.
	x0 := min(1, max(0, bar.X0))
	x1 := min(1, max(x0, bar.X1))
	width := min(r.W, max(3, (x1-x0)*r.W))
	return ui.Rect{X: r.X + min(r.W-width, x0*r.W), Y: r.Y + (r.H-8)/2, W: width, H: 8}
}

func (col traceColumns) ruler(c *ui.Context, span time.Duration) {
	muted := c.Theme().TextMuted
	ui.Row(c).Width(col.name).PaddingStart(7).Gap(3).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "请求").FontSize(workspaceFontCaption).TextColor(muted)
		kit.Icon(c, icon.ArrowUp, kit.IconProps{Small: true, Tone: kit.ToneSecondary}).Size(11, 11)
	})
	col.durationCell(c, "耗时", muted)
	axis := ui.Row(c).Label("Trace elapsed axis").Grow(1).MinWidth(0).AlignItems(ui.Center).Justify(ui.SpaceBetween)
	axis.Children(func() {
		label := func(v string) { ui.Text(c, v).SingleLine().FontSize(workspaceFontCaption).TextColor(muted) }
		label("0")
		if span <= 0 {
			return
		}
		label(traceDuration(span))
		// Interior ticks are centered precisely over their grid lines.
		w := axis.Bounds().W
		if w/float32(col.divisions) >= 78 {
			for i := 1; i < col.divisions; i++ {
				ui.Row(c).Absolute().Left(w*float32(i)/float32(col.divisions) - 37).Width(74).Top(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					label(traceDuration(span / time.Duration(col.divisions) * time.Duration(i)))
				})
			}
		}
	})
}

func traceWaterfallInfo(step product.TraceStep, from time.Time) (string, string) {
	title, _ := traceStepPresentation(step)
	status := traceStatusLabel(step.Status)
	if step.Status != "" {
		title += " · " + status
	}
	duration := traceDuration(step.Duration())
	prefix := ""
	if step.Approximate {
		prefix = "≈"
	}
	if step.Open {
		duration = "进行中"
	} else if duration != "" {
		duration = prefix + duration
	}
	tip := title + "\n" + traceStepTitle(step)
	if !step.Start.IsZero() && !from.IsZero() {
		tip += "\n开始 " + prefix + traceElapsedLabel(step.Start.Sub(from))
		if !step.Open && !step.End.IsZero() {
			tip += "  ·  结束 " + prefix + traceElapsedLabel(step.End.Sub(from))
		}
		if duration != "" {
			tip += "  ·  " + duration
		}
		if step.Approximate {
			tip += "\n根据记录提交时间估算"
		}
	}
	if text := strings.TrimSpace(step.Summary); text != "" && text != step.Name && text != "模型调用" {
		tip += "\n" + excerpt(text, 120)
	}
	return duration, tip
}

func (p *NativePage) buildTraceSteps(c *ui.Context) {
	if p.trace.window.MoreBefore() {
		p.workspaceControlAction(c, "trace-older", "加载更早记录", "", "ghost", p.trace.loading, p.loadEarlierTrace).Label("Load earlier trace")
	}
	steps, layout := p.trace.steps, p.trace.waterfall
	header := ui.Row(c.Key("waterfall-head")).Label("Trace waterfall").Tooltip("按开始时间排列").Height(27).Shrink(0).FillWidth().PaddingEnd(8).AlignItems(ui.Center)
	columns := traceColumnWidths(header.Bounds().W)
	header.Children(func() { columns.ruler(c, layout.To.Sub(layout.From)) })
	kit.Divider(c, false)
	p.trace.built = p.trace.version
	p.trace.list.Key = func(i int) any { return steps[i].ID }
	ui.List(c.Key("trace-step-list"), &p.trace.list, len(steps), func(i int) {
		step, bar := steps[i], layout.Bars[i]
		t, pal := c.Theme(), workspacePalette(c)
		name, glyph := traceStepPresentation(step)
		switch step.Kind {
		case product.TraceStepTool:
			if step.Name != "" {
				name = step.Name
			}
		case product.TraceStepInput:
			if step.Turn != 0 {
				name = fmt.Sprintf("第 %d 轮", step.Turn)
			}
		}
		fg, secondary := t.Text, t.TextMuted
		if step.Status == "failed" || step.Status == "cancelled" {
			glyph, fg, secondary = icon.Warning, t.Danger, t.Danger
		}
		duration, hint := traceWaterfallInfo(step, layout.From)
		selected := p.trace.selected == step.ID
		row := ui.ButtonBase(c.Key("trace-step-" + step.ID)).Label("Trace step " + step.ID).Description(hint).Tooltip(hint).
			AccessSelected(selected).FillWidth().Height(31).PaddingEnd(8).AlignItems(ui.Center).Justify(ui.Start).Radius(5).
			Background(ui.Transparent).OnClick(func() {
			p.trace.tab = "overview"
			p.selectTraceStep(step.ID)
			p.revealTraceStep(step.ID)
		})
		if selected {
			row.Background(kit.MenuSelection(c))
		} else if row.Hovered() || row.FocusVisible() {
			row.Background(pal.hover)
		}
		row.Children(func() {
			ui.Row(c).Width(columns.name).Shrink(0).Padding(0, 4, 0, 7).AlignItems(ui.Center).Gap(6).Children(func() {
				kit.Icon(c, glyph, kit.IconProps{Small: true}).TextColor(secondary)
				ui.Text(c, name).FontSize(workspaceFontBody).TextColor(fg).SingleLine().MinWidth(0)
			})
			columns.durationCell(c, duration, secondary)
			color, grid := traceLaneColor(c, step), t.Border
			ui.Box(c).Label("Trace waterfall " + step.ID).Grow(1).MinWidth(0).Height(31).Draw(func(painter *ui.Painter, r ui.Rect) {
				for n := 0; n <= columns.divisions; n++ {
					x := r.X + float32(n)*r.W/float32(columns.divisions)
					painter.Line(x, r.Y, x, r.Y+r.H, 1, grid)
				}
				if step.Start.IsZero() || r.W < 1 {
					return
				}
				rect := traceBarRect(r, bar)
				if step.Open {
					painter.Stroke(rect, color, 2, 1.5)
				} else {
					painter.Fill(rect, color, 2)
				}
			})
		})
	}).Label("Trace step list").Grow(1).MinHeight(0).FillWidth()
}
