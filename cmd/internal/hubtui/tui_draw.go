package hubtui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

func tuiLine(text string, skip, cells int) string {
	var out strings.Builder
	g := uniseg.NewGraphemes(strings.ToValidUTF8(text, "\ufffd"))
	for g.Next() {
		r := g.Runes()[0]
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			continue
		}
		w := g.Width()
		if skip > 0 {
			skip -= w
			if skip < 0 && cells > 0 {
				out.WriteByte(' ')
				cells--
			}
			continue
		}
		if cells < w {
			break
		}
		cells -= w
		out.WriteString(g.Str())
	}
	return out.String()
}

// Rebuild only the supported SGR attributes. The remote's original control
// sequences never go to the local tty, even in a full-screen program.
func tuiRun(out *strings.Builder, run workbench.Run, skip, cells int) {
	if run.Bold {
		out.WriteString("\x1b[1m")
	}
	if run.Italic {
		out.WriteString("\x1b[3m")
	}
	if run.Underline {
		out.WriteString("\x1b[4m")
	}
	if run.Strike {
		out.WriteString("\x1b[9m")
	}
	for i, rgb := range [...]int{run.FG, run.BG} {
		if rgb >= 0 && rgb <= 0xffffff {
			fmt.Fprintf(out, "\x1b[%d;2;%d;%d;%dm", 38+10*i, rgb>>16, rgb>>8&255, rgb&255)
		}
	}
	text := tuiLine(run.Text, skip, cells)
	out.WriteString(text)
	// Preserve background cells, including blanks and a cut wide glyph.
	if missing := cells - uniseg.StringWidth(text); missing > 0 {
		out.WriteString(strings.Repeat(" ", missing))
	}
	out.WriteString("\x1b[0m")
}

func tuiScreenRow(out *strings.Builder, frame workbench.Screen, row, y, left, cols int) {
	if row >= len(frame.Runs) || len(frame.Runs[row]) == 0 {
		fmt.Fprintf(out, "\x1b[%d;1H%s", y, tuiLine(frame.Lines[row], left, cols))
		return
	}
	for _, r := range frame.Runs[row] {
		if r.X < 0 || r.Width <= 0 {
			continue
		}
		col, skip := max(0, r.X-left), max(0, left-r.X)
		cells := min(cols-col, r.Width-skip)
		if cells <= 0 {
			continue
		}
		fmt.Fprintf(out, "\x1b[%d;%dH", y, col+1)
		tuiRun(out, r, skip, cells)
	}
}

func tuiHostField(s string, w int) string {
	n := uniseg.StringWidth(s)
	if n > w-4 {
		return "… " + tuiLine(s, n-w+4, w-4) + "▏"
	}
	return "> " + s + "▏"
}

func (u *workbenchTUI) fits(w, h int) bool {
	if w < 30 || h < 8 {
		return false
	}
	if u.page == tuiGrant {
		id := u.targets[u.index].ID
		if tuiLine(id, 0, w-1) != id {
			return false
		}
	}
	return u.page != tuiGrant && u.page != tuiConsent || tuiLine(u.config.Host, 0, w-1) == u.config.Host
}

func (u *workbenchTUI) draw(w, h int) string {
	var out strings.Builder
	out.WriteString("\x1b[?25l\x1b[0m\x1b[H\x1b[2J")
	if !u.fits(w, h) {
		out.WriteString(tuiLine("请放大窗口 · Esc 返回", 0, w-1))
		return out.String()
	}
	const (
		accent  = "\x1b[1;36m"
		dim     = "\x1b[2m"
		warn    = "\x1b[1;33m"
		barBg   = "\x1b[48;5;236m"
		barDim  = "\x1b[48;5;236m\x1b[2m"
		barWarn = "\x1b[48;5;236m\x1b[1;33m"
		modeOn  = "\x1b[48;5;236m\x1b[1;32m"
		modeOff = "\x1b[48;5;236m\x1b[2m"
	)
	row := func(y int, style, text string) {
		fmt.Fprintf(&out, "\x1b[%d;1H%s%s\x1b[0m", y, style, tuiLine(text, 0, w-1))
	}
	barRow := func(y int, style, text string) {
		line := tuiLine(text, 0, w-1)
		if pad := (w - 1) - uniseg.StringWidth(line); pad > 0 {
			line += strings.Repeat(" ", pad)
		}
		fmt.Fprintf(&out, "\x1b[%d;1H%s%s\x1b[0m", y, style, line)
	}
	pick := func(y int, selected bool, text string) {
		if selected {
			row(y, accent, " › "+text)
		} else {
			row(y, "", "   "+text)
		}
	}
	host := u.config.Host
	if host == "" {
		host = "本机"
	}
	title, hint := "Alva  /  工作台", "↑↓ 选择    ↵ 确认    Esc 返回"
	cursor := ""
	switch u.page {
	case tuiHome:
		pick(3, u.index == 0, "本机")
		pick(4, u.index == 1, "远程 SSH")
		hint = "↑↓ 选择    ↵ 继续    Esc 退出"
	case tuiAddress:
		title = "远程 SSH  /  user@host"
		row(3, "", tuiHostField(u.config.Host, w))
		hint = "↵ 继续    Esc 返回"
	case tuiBackend:
		title = host + "  /  服务"
		pick(3, u.config.Backend == "herdr", "herdr")
		pick(4, u.config.Backend == "hc", "herdr-core  (hc)")
	case tuiConsent, tuiLoading:
		title = "连接  /  " + u.config.Backend
		row(3, "", host)
		if u.config.Backend == "hc" {
			row(4, warn, "连接可能启动 herdr-core")
		}
		hint = "↵ 允许读取终端列表    Esc 返回"
		if u.page == tuiLoading {
			hint = "连接中…    Esc 取消"
		}
	case tuiList:
		title = u.config.Backend + "  /  " + host
		if len(u.targets) == 0 {
			row(3, dim, "没有可用的终端")
		}
		for y, i := 3, max(0, u.index-(h-6)); i < len(u.targets) && y < h-1; y, i = y+1, i+1 {
			t := u.targets[i]
			pick(y, i == u.index, t.ID+"  "+workbench.StatusLabel(t.Status)+"  "+t.Title)
		}
		hint = "↵ 只读打开    r 刷新    Esc 返回"
	case tuiGrant:
		title = "允许控制此终端？  /  " + u.config.Backend
		row(3, "", host)
		row(4, accent, u.targets[u.index].ID)
		row(5, "", u.targets[u.index].Title)
		hint = "↵ 开启输入    Esc 取消"
	case tuiView, tuiWrite, tuiDisconnected:
		frame := u.frame
		mode := "只读"
		hint = "i 开启输入    Esc 返回"
		modeStyle := modeOff
		switch {
		case u.page == tuiWrite:
			mode = "输入"
			modeStyle = modeOn
			hint = "Ctrl+] 恢复只读"
			if u.config.ManualCursor(frame) {
				hint += "   F12 " + workbench.CursorModeLabel(u.applicationCursor)
			}
		case u.page == tuiDisconnected:
			mode = "已断开"
			modeStyle = barWarn
			hint = "Esc 返回"
		case !u.observing:
			hint = "读取首屏…    Esc 返回"
		}
		title = mode + "  /  " + u.targets[u.index].ID + "  /  " + host
		left, end := 0, len(frame.Lines)
		if frame.CursorVisible {
			left = max(0, frame.CursorX-w+2)
			end = frame.CursorY + 1
		} else {
			for end > 0 && strings.TrimSpace(frame.Lines[end-1]) == "" {
				end--
			}
		}
		u.rows = h - 2
		top := max(0, end-u.rows)
		u.scroll = min(u.scroll, top)
		if top > 0 && u.page == tuiView {
			hint += "    ↑↓ / PgUp PgDn 滚动"
		}
		top -= u.scroll
		for y := 2; y < h && y-2+top < len(frame.Lines); y++ {
			tuiScreenRow(&out, frame, y-2+top, y, left, w-1)
		}
		if frame.CursorVisible && u.page != tuiDisconnected && u.scroll == 0 {
			cursor = fmt.Sprintf("\x1b[%d;%dH\x1b[?25h", max(0, frame.CursorY-top)+2, max(0, frame.CursorX-left)+1)
		}
		barRow(1, barBg+accent, title)
		if u.page == tuiWrite || u.page == tuiView || u.page == tuiDisconnected {
			prefix := tuiLine(mode, 0, w-1)
			fmt.Fprintf(&out, "\x1b[1;1H%s%s\x1b[0m", modeStyle, prefix)
		}
		if u.notice != "" {
			barRow(h, barWarn, u.notice+"   "+hint)
		} else {
			barRow(h, barDim, hint)
		}
		out.WriteString(cursor)
		return out.String()
	}
	barRow(1, barBg+accent, title)
	if u.notice != "" {
		row(h-1, warn, u.notice)
	}
	barRow(h, barDim, hint)
	out.WriteString(cursor)
	return out.String()
}
