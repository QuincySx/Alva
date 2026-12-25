//go:build desktop

package hubdesktop

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/rivo/uniseg"
)

type terminalPoint struct{ row, col int }
type terminalRange struct{ a, b terminalPoint }
type terminalHistory struct {
	lines                        []string
	offset, rows                 int
	fraction                     float32
	loading, search, focus, drag bool
	query, problem               string
	matches                      []terminalRange
	index                        int
	selection                    terminalRange
	frozen                       *workbench.Screen
}

func (h *terminalHistory) top() int { return max(0, len(h.lines)-h.rows-h.offset) }
func (h *terminalHistory) scroll(n int) {
	h.offset = max(0, h.offset+n)
	if !h.loading {
		h.offset = min(h.offset, max(0, len(h.lines)-h.rows))
	}
	if h.offset == 0 && !h.search && !h.loading {
		*h = terminalHistory{}
	}
}
func (v *terminalView) loadHistory(p *NativePage) {
	r := v.owner
	h := &v.history
	if h.loading || h.lines != nil || v.screen == nil {
		return
	}
	h.rows = max(1, len(v.screen.Lines))
	h.frozen = nil
	h.selection = terminalRange{}
	h.loading = true
	v.readEpoch++
	epoch := v.readEpoch
	v.operations.Add(1)
	p.remoteTasks.Go(func() {
		defer v.operations.Done()
		lines, err := r.local.Scrollback(v.ctx)
		p.dispatch(func() {
			if r.view != v || !h.loading || v.readEpoch != epoch {
				return
			}
			h.loading = false
			if err != nil || len(lines) == 0 {
				if err != nil && v.ctx.Err() == nil {
					h.problem = err.Error()
				}
				lines = v.screen.Lines
			}
			h.lines = lines
			h.offset = min(h.offset, max(0, len(lines)-h.rows))
			h.find()
		})
	})
}
func (v *terminalView) startSearch(p *NativePage) {
	h := &v.history
	h.search, h.focus = true, true
	h.frozen = nil
	h.selection = terminalRange{}
	v.release()
	v.loadHistory(p)
}
func (v *terminalView) endHistory() {
	v.history = terminalHistory{}
	v.owner.takeFocus = true
	v.follow = true
}
func (h *terminalHistory) find() {
	h.matches = nil
	h.index = 0
	if h.query == "" {
		return
	}
	needle := strings.ToLower(h.query)
	for i, line := range h.lines {
		if len(line) > 65536 {
			continue
		}
		lower := strings.ToLower(line)
		pos, col := 0, 0
		for pos < len(lower) {
			n := strings.Index(lower[pos:], needle)
			if n < 0 {
				break
			}
			col += uniseg.StringWidth(lower[pos : pos+n])
			end := col + uniseg.StringWidth(needle)
			h.matches = append(h.matches, terminalRange{terminalPoint{i, col}, terminalPoint{i, end}})
			if len(h.matches) >= 50000 {
				break
			}
			pos += n + len(needle)
			col = end
		}
		if len(h.matches) >= 50000 {
			break
		}
	}
	h.move(-1)
}
func (h *terminalHistory) move(step int) {
	h.frozen = nil
	h.selection = terminalRange{}
	if n := len(h.matches); n > 0 {
		h.index = (h.index + step + n) % n
		row := h.matches[h.index].a.row
		h.offset = min(max(0, len(h.lines)-h.rows), max(0, len(h.lines)-row-h.rows/2))
	}
}
func (h *terminalHistory) visible(live *workbench.Screen) *workbench.Screen {
	if h.frozen != nil {
		return h.frozen
	}
	if h.lines == nil || (!h.search && h.offset == 0) {
		return live
	}
	top := h.top()
	return &workbench.Screen{Lines: h.lines[top:min(len(h.lines), top+h.rows)]}
}
func (h *terminalHistory) buildBar(c *ui.Context, v *terminalView) {
	if !h.search && h.offset == 0 && h.problem == "" && !h.loading {
		return
	}
	terminalToolbar(c, "history-bar").Height(theme.ControlHeight).Children(func() {
		if h.search {
			input := ui.TextInputBase(c.Key("find"), &h.query).Background(c.Theme().SurfaceHover).TextColor(c.Theme().Text).FontSize(theme.FontSizeBody).Radius(theme.RadiusCtrl).Padding(0, theme.Space2).MaxWidth(300).Label("搜索终端").Placeholder("搜索终端").MinWidth(0).Grow(1).Height(theme.ControlIcon).OnChange(h.find).OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter || k.Key == ui.KeyUp || k.Key == ui.KeyDown {
					if k.Key == ui.KeyUp || k.Mods&ui.Shift != 0 {
						h.move(-1)
					} else {
						h.move(1)
					}
					return true
				}
				if k.Key == ui.KeyEscape {
					v.endHistory()
					return true
				}
				return false
			})
			if h.focus {
				input.Focus()
				h.focus = false
			}
			n := len(h.matches)
			status := ""
			switch {
			case h.loading:
				status = "读取中…"
			case h.query == "":
			case n == 0:
				status = "无匹配"
			default:
				status = fmt.Sprintf("%d/%d", h.index+1, n)
			}
			if h.problem != "" {
				ui.Text(c, "仅当前屏幕").Tooltip(h.problem).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().MinWidth(0).Shrink(1)
			}
			ui.Text(c, status).Role(ui.RoleStatus).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().Shrink(0)
			for _, it := range []struct {
				label string
				glyph icon.Name
				delta int
			}{{"上一个匹配", icon.ChevronLeft, -1}, {"下一个匹配", icon.ChevronRight, 1}} {
				tip := it.label + "  Enter"
				if it.delta < 0 {
					tip = it.label + "  ⇧Enter"
				}
				kit.IconButton(c, it.glyph, it.label, kit.IconButtonProps{Key: it.label, Tooltip: tip, Disabled: n < 2, OnClick: func() { h.move(it.delta) }}).AlignSelf(ui.Center).KeepFocus()
			}
		} else {
			title := fmt.Sprintf("历史记录 · ↑ %d", h.offset)
			if h.loading {
				title = "读取历史…"
			} else if h.problem != "" {
				title = h.problem
			}
			ui.Text(c, title).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine()
			ui.Spacer(c)
		}
		kit.IconButton(c, icon.Close, "回到实时终端", kit.IconButtonProps{Key: "live", Tooltip: "回到实时终端  Esc", OnClick: v.endHistory}).AlignSelf(ui.Center)
	})
}
func (r terminalRange) ordered() (terminalPoint, terminalPoint) {
	a, b := r.a, r.b
	if a.row > b.row || a.row == b.row && a.col > b.col {
		return b, a
	}
	return a, b
}
func (r terminalRange) text(lines []string) string {
	a, b := r.ordered()
	if a == b || a.row < 0 || b.row >= len(lines) {
		return ""
	}
	var out strings.Builder
	for i := a.row; i <= b.row; i++ {
		if i > a.row {
			out.WriteByte('\n')
		}
		g := uniseg.NewGraphemes(lines[i])
		x := 0
		for g.Next() {
			end := x + g.Width()
			if i == b.row && x >= b.col {
				break
			}
			if i != a.row || end > a.col {
				out.WriteString(g.Str())
			}
			x = end
		}
	}
	return out.String()
}
func terminalWord(line string, point terminalPoint) terminalRange {
	r := terminalRange{point, point}
	g := uniseg.NewGraphemes(line)
	x, start := 0, 0
	for g.Next() {
		end := x + g.Width()
		if strings.IndexFunc(g.Str(), unicode.IsSpace) >= 0 {
			if x > point.col {
				break
			}
			start = end
		} else if start <= point.col && end > point.col {
			r.a.col = start
			r.b.col = end
		}
		x = end
	}
	return r
}
func (v *terminalView) pointer(p *NativePage, c *ui.Context, ev ui.InputEvent, cell, height float32) bool {
	h := &v.history
	r := v.owner
	if r == nil || !r.managed || cell <= 0 || height <= 0 {
		return false
	}
	g := p.currentGroup()
	if g == nil || g.confirm != nil {
		return false
	}
	if ev.Kind == ui.InputScroll && ev.DY != 0 {
		h.frozen = nil
		h.selection = terminalRange{}
		if ev.DY > 0 && h.offset == 0 && !h.search {
			return false
		}
		v.loadHistory(p)
		h.fraction -= ev.DY / height
		delta := int(h.fraction)
		if !ev.Precise && delta == 0 {
			delta = int(math.Copysign(1, float64(h.fraction)))
		}
		if ev.Precise {
			h.fraction -= float32(delta)
		} else {
			h.fraction = 0
		}
		h.scroll(delta)
		return true
	}
	if ev.Kind != ui.InputPointerDown && ev.Kind != ui.InputPointerMove && ev.Kind != ui.InputPointerUp {
		return false
	}
	if ev.Button != 0 && !h.drag {
		return false
	}
	screen := h.visible(v.screen)
	if len(screen.Lines) == 0 {
		return false
	}
	row := min(len(screen.Lines)-1, max(0, int((ev.Y+v.scroll.Y)/height)))
	col := max(0, int((ev.X+v.scroll.X)/cell))
	point := terminalPoint{row, col}
	switch ev.Kind {
	case ui.InputPointerDown:
		if g.active != r {
			g.selectTab(r)
		}
		if !h.search {
			r.takeFocus = true
		}
		h.frozen = screen
		h.selection = terminalRange{point, point}
		h.drag = ev.Clicks < 2
		if ev.Clicks == 2 {
			h.selection = terminalWord(screen.Lines[row], point)
		}
		if ev.Clicks >= 3 {
			h.selection = terminalRange{terminalPoint{row, 0}, terminalPoint{row, uniseg.StringWidth(screen.Lines[row])}}
		}
	case ui.InputPointerMove, ui.InputPointerUp:
		if !h.drag {
			return false
		}
		h.selection.b = point
		if ev.Kind == ui.InputPointerUp {
			h.drag = false
			if ev.Canceled || h.selection.a == point {
				h.frozen = nil
				h.selection = terminalRange{}
			}
		}
	}
	return true
}
func (h *terminalHistory) highlight(row int, line string, selection ui.Color) (int, int, ui.Color) {
	if h.frozen != nil && h.selection.a != h.selection.b {
		a, b := h.selection.ordered()
		if row >= a.row && row <= b.row {
			start, end := 0, uniseg.StringWidth(line)
			if row == a.row {
				start = a.col
			}
			if row == b.row {
				end = b.col
			}
			return start, end, selection
		}
	}
	if h.search && len(h.matches) > 0 {
		m := h.matches[h.index]
		if m.a.row == row+h.top() {
			return m.a.col, m.b.col, ui.RGB(255, 197, 85).Alpha(.43)
		}
	}
	return 0, 0, ui.Transparent
}
