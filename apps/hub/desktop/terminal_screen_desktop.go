//go:build desktop

package hubdesktop

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
)

// Measure, draw and position the IME with the same fixed-pitch face.
const terminalFont = "Menlo, " + workspaceCodeFont
const terminalDefaultSize = 14

func (v *terminalView) buildScreen(c *ui.Context, p *NativePage) {
	screen := v.history.visible(v.screen)
	fontSize := float32(workspaceFontBody)
	var limit float32
	if v.owner != nil && v.owner.managed {
		pref := v.owner.displayPreferences()
		fontSize = float32(pref.FontSize)
		limit = pref.ReadingMaxWidth()
	}
	width, height := c.MeasureText(0, ui.Span{Text: "MMMMMMMM", Font: terminalFont, Size: fontSize})
	cell := width / 8
	height = float32(math.Ceil(float64(max(height, fontSize*1.38))))
	viewport := ui.ScrollBoth(c.Key("screen")).Label("终端画面").Grow(1).FillWidth().MinHeight(0)
	if limit > 0 {
		viewport.MaxWidth(limit).AlignSelf(ui.Center)
	}
	r := v.owner
	if r == nil {
		r = p.remote
	}
	ink, paper, cursorInk := c.Theme().Text, c.Theme().Surface, c.Theme().Accent
	managed := r != nil && r.managed
	barCaret := managed && v.input != nil && !v.history.search

	if r != nil && r.local != nil && cell > 0 && height > 0 {
		// The painted bounds include the first layout and live window resizes.
		// Resize coalesces repeated dimensions without waiting on the shell.
		local := r.local
		viewport.Draw(func(_ *ui.Painter, box ui.Rect) {
			local.Resize(int(box.W/cell), int(box.H/height))
		})
	}
	if managed {
		viewport.Cursor(ui.CursorText).HandleInput(func(ev ui.InputEvent) bool {
			if v.pointer(p, c, ev, cell, height) {
				return true
			}
			if v.input != nil {
				return v.handleInput(p, v.input, c.Services(), ev)
			}
			return false
		})
	}
	if v.input != nil {
		if !v.focus && viewport.FocusLeft() {
			v.release()
		} else {
			v.bindScreen(c, p, viewport, cell, height, fontSize)
		}
	}
	viewport.TrackScroll(&v.scroll).Children(func() {
		ui.Column(c).Gap(0).Children(func() {
			for i, line := range screen.Lines {
				if line == "" {
					line = " "
				}
				row := ui.Text(c, line).TextColor(ink).Font(terminalFont).FontSize(fontSize).Height(height).SingleLine()
				if v.input == nil && !managed {
					row.Selectable()
				}
				cursor, cols := -1, 0
				if screen.CursorVisible && screen.CursorY == i {
					cursor, cols = screen.CursorX, screen.CursorX+1
				}
				var runs []workbench.Run
				if i < len(screen.Runs) && len(screen.Runs[i]) > 0 {
					runs = screen.Runs[i]
					last := runs[len(runs)-1]
					cols = max(cols, last.X+last.Width)
					// Retain the native selection and accessible line. The actual
					// glyphs use terminal cell positions, not proportional advances.
					row.TextColor(ui.Transparent)
				}
				if start, end, color := v.history.highlight(i, line, c.Theme().Selection); end > start {
					row.DrawOver(func(q *ui.Painter, b ui.Rect) {
						q.Fill(ui.Rect{X: b.X + float32(start)*cell, Y: b.Y, W: float32(end-start) * cell, H: b.H}, color, 1)
					})
				}
				if cols > 0 {
					row.MinWidth(float32(cols) * cell).Draw(func(p *ui.Painter, bounds ui.Rect) {
						paintTerminalRow(p, bounds, runs, cell, fontSize, cursor, ink, paper, cursorInk, barCaret)
					})
				}
			}
		})
	})
}

// The viewport itself owns focus. A native IME can place its candidate
// window at the remote cursor while composition stays entirely local.
func (v *terminalView) bindScreen(c *ui.Context, p *NativePage, viewport ui.Element, cell, height, fontSize float32) {
	k, services := v.input, c.Services()
	viewport.Focusable().FocusRing(false).Cursor(ui.CursorText)
	if v.owner == nil || !v.owner.managed {
		viewport.HandleInput(func(ev ui.InputEvent) bool {
			return v.handleInput(p, k, services, ev)
		})
	}
	x, y := float32(v.screen.CursorX)*cell, float32(v.screen.CursorY)*height
	if v.focus || v.follow {
		box := viewport.LayoutBounds()
		if v.screen.CursorVisible && box.W >= cell && box.H >= height {
			v.scroll.X = max(0, min(x, max(v.scroll.X, x+cell-box.W)))
			v.scroll.Y = max(0, min(y, max(v.scroll.Y, y+height-box.H)))
		}
		if v.focus {
			viewport.Focus()
		}
		v.focus, v.follow = false, false
	}
	x, y = x-v.scroll.X, y-v.scroll.Y
	caret := ui.Rect{X: x, Y: y, W: 1, H: height}
	if v.preedit != "" {
		span := ui.Span{Text: v.preedit, Font: terminalFont, Size: fontSize, Color: c.Theme().Text}
		prefix := span
		chars := []rune(v.preedit)
		prefix.Text = string(chars[:max(0, min(len(chars), v.preeditCaret))])
		offset, _ := c.MeasureText(0, prefix)
		caret.X += offset
		viewport.DrawOver(func(p *ui.Painter, bounds ui.Rect) {
			w, h := p.MeasureText(0, span)
			box := ui.Rect{X: bounds.X + x, Y: bounds.Y + y, W: w + 1, H: height}
			p.Clip(bounds, 0, func() {
				p.Fill(box, p.Theme().Surface, 0)
				p.RichText(box.X, box.Y+(height-h)/2, 0, span)
				p.Fill(ui.Rect{X: box.X, Y: box.Y + height - 1, W: box.W, H: 1}, p.Theme().Accent, 0)
				p.Fill(ui.Rect{X: box.X + offset, Y: box.Y, W: 1, H: height}, p.Theme().Accent, 0)
			})
		})
	}
	viewport.TextCaret(caret)
}

func terminalRGB(rgb int, fallback ui.Color) ui.Color {
	if rgb < 0 {
		return fallback
	}
	return ui.RGB(uint8(rgb>>16), uint8(rgb>>8), uint8(rgb))
}

// Terminal themes often specify just one side of a color pair. Adjust that
// foreground for the actual surface, keeping explicit foreground/background
// pairs as-is (including deliberately concealed text).
func terminalInk(fg, bg ui.Color) ui.Color {
	luminance := func(c ui.Color) float64 {
		linear := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= .04045 {
				return s / 12.92
			}
			return math.Pow((s+.055)/1.055, 2.4)
		}
		return .2126*linear(c.R) + .7152*linear(c.G) + .0722*linear(c.B)
	}
	bgL := luminance(bg)
	edge := ui.RGB(0, 0, 0)
	if bgL < .18 {
		edge = ui.RGB(255, 255, 255)
	}
	for i := 0; i < 4; i++ {
		ink := fg.Mix(edge, float32(i)/4)
		l := luminance(ink)
		if max(l, bgL)+.05 >= 4.5*(min(l, bgL)+.05) {
			return ink
		}
	}
	return edge
}

func paintTerminalRow(p *ui.Painter, row ui.Rect, runs []workbench.Run, cell, fontSize float32, cursor int, ink, paper, cursorInk ui.Color, barCaret bool) {
	visible := p.Visible()
	cursorBG := paper
	for _, run := range runs {
		box := ui.Rect{X: row.X + float32(run.X)*cell, Y: row.Y, W: float32(run.Width) * cell, H: row.H}
		if box.W <= 0 || box.X+box.W <= visible.X || box.X >= visible.X+visible.W {
			continue
		}
		fg, bg := terminalRGB(run.FG, ink), terminalRGB(run.BG, paper)
		if run.BG >= 0 {
			p.Fill(box, bg, 0)
		}
		if run.X <= cursor && cursor < run.X+run.Width {
			cursorBG = bg
		}
		if (run.FG < 0) != (run.BG < 0) {
			fg = terminalInk(fg, bg)
		}
		if strings.Trim(run.Text, " ") != "" {
			span := ui.Span{Text: run.Text, Font: terminalFont, Size: fontSize, Color: fg, Italic: run.Italic, Features: "liga=0,calt=0"}
			if run.Bold {
				span.Weight = 700
			}
			w, h := p.MeasureText(0, span)
			y := box.Y + (box.H-h)/2
			// A fallback emoji font can draw wider than the assigned cells.
			// Keep its grapheme intact, without moving the next run.
			p.Clip(box, 0, func() {
				if w > box.W {
					p.Transform(ui.Scaling(box.W/w, 1), box.X, y, func() { p.RichText(box.X, y, 0, span) })
				} else {
					// ASCII runs can end in padding that MeasureText ignores.
					// Center only individual non-ASCII glyphs in their cells.
					x := box.X
					if run.Text[0] >= utf8.RuneSelf {
						x += (box.W - w) / 2
					}
					p.RichText(x, y, 0, span)
				}
			})
		}
		if run.Underline {
			p.Fill(ui.Rect{X: box.X, Y: box.Y + box.H - 3, W: box.W, H: 1}, fg, 0)
		}
		if run.Strike {
			p.Fill(ui.Rect{X: box.X, Y: box.Y + float32(int(box.H)/2), W: box.W, H: 1}, fg, 0)
		}
	}
	if cursor >= 0 {
		x := row.X + float32(cursor)*cell
		if barCaret {
			p.Fill(ui.Rect{X: x, Y: row.Y + 1, W: 2, H: row.H - 2}, terminalInk(cursorInk, cursorBG), 0)
		} else {
			p.Fill(ui.Rect{X: x, Y: row.Y + row.H - 2, W: cell, H: 2}, terminalInk(cursorInk, cursorBG).Alpha(.62), 0)
		}
	}
}
