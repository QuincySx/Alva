package herdr

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// repaint is a decoder for herdr's full and differential terminal.frame
// paints (absolute cursor positions and styled text), not a PTY emulator.
// It never sends replies or forwards escape sequences to the local terminal.
type repaint struct {
	seq              uint64
	cols, rows, x, y int
	visible          bool
	cells            []string
}

const continuation = "\x00"

func (g *repaint) apply(f frame) (Screen, error) {
	if !f.valid() || (!f.Full && (g.seq+1 != f.Seq || g.cols != f.Width || g.rows != f.Height)) {
		return Screen{}, errFrame
	}
	if f.Full {
		*g = repaint{cols: f.Width, rows: f.Height, cells: make([]string, f.Width*f.Height)}
	}
	g.seq = f.Seq
	data := f.Bytes
	for len(data) > 0 {
		if data[0] == 0x1b {
			n := g.escape(data)
			if n == 0 {
				return Screen{}, errFrame
			}
			data = data[n:]
			continue
		}
		cluster, rest, cells, _ := uniseg.FirstGraphemeCluster(data, -1)
		data = rest
		if len(cluster) > 128 || !utf8.Valid(cluster) {
			return Screen{}, errFrame
		}
		r, _ := utf8.DecodeRune(cluster)
		if !unicode.IsControl(r) && !unicode.Is(unicode.Bidi_Control, r) {
			g.put(string(cluster), cells)
		}
	}
	out := Screen{Lines: make([]string, g.rows), CursorVisible: g.visible && g.x < g.cols, CursorX: g.x, CursorY: g.y}
	for i := range out.Lines {
		var line strings.Builder
		for _, s := range g.cells[i*g.cols : (i+1)*g.cols] {
			switch s {
			case "":
				line.WriteByte(' ')
			case continuation:
			default:
				line.WriteString(s)
			}
		}
		out.Lines[i] = strings.TrimRight(line.String(), " ")
	}
	return out, nil
}

// Consume complete control sequences, including OSC 8 hyperlinks. Only grid
// positioning, clearing and cursor visibility are meaningful in a text view.
func (g *repaint) escape(b []byte) int {
	if len(b) < 2 {
		return 0
	}
	switch b[1] {
	case ']', 'P', '_', '^', 'X':
		for i := 2; i < len(b); i++ {
			if b[i] == 7 {
				return i + 1
			}
			if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
				return i + 2
			}
		}
	case '[':
		for i := 2; i < len(b) && i <= 128; i++ {
			if b[i] < 0x40 || b[i] > 0x7e {
				continue
			}
			p := string(b[2:i])
			switch b[i] {
			case 'H', 'f':
				a, c, _ := strings.Cut(p, ";")
				y, _ := strconv.Atoi(a)
				x, _ := strconv.Atoi(c)
				if y < 0 || x < 0 || y > g.rows || x > g.cols {
					return 0
				}
				g.x, g.y = max(x-1, 0), max(y-1, 0)
			case 'J':
				if p == "2" {
					clear(g.cells)
				}
			case 'K':
				if p == "" || p == "0" {
					clear(g.cells[g.y*g.cols+g.x : (g.y+1)*g.cols])
				}
			case 'h', 'l':
				if p == "?25" {
					g.visible = b[i] == 'h'
				}
			}
			return i + 1
		}
	default:
		if bytes.IndexByte([]byte("=>78"), b[1]) >= 0 {
			return 2
		}
	}
	return 0
}

func (g *repaint) put(glyph string, n int) {
	if n <= 0 || g.x >= g.cols {
		return
	}
	row := g.cells[g.y*g.cols : (g.y+1)*g.cols]
	start, end := g.x, min(g.x+n, g.cols)
	// A changed range may start or end in the middle of an old wide glyph.
	for start > 0 && row[start] == continuation {
		start--
	}
	for end < len(row) && row[end] == continuation {
		end++
	}
	clear(row[start:end])
	if g.x+n > g.cols {
		g.x = g.cols
		return
	}
	row[g.x] = glyph
	for i := 1; i < n; i++ {
		row[g.x+i] = continuation
	}
	g.x += n
}
