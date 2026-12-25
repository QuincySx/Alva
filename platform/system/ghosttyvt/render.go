//go:build !novt

package ghosttyvt

import (
	"encoding/binary"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The offsets and enum values in this file are the wasm32 ABI reported
// by ghostty_type_json() in the pinned 1.1.0 module (render.h / screen.h).
const (
	dataMode           = 37
	modeCursorKeys     = 1
	modeBracketedPaste = 2004
	stateRows          = 4
	stateCursor        = 18
	stateColors        = 19
	rowCells           = 3
	rowRaw             = 5
	cellStyle          = 2
	cellUTF8           = 9
)

var errGrid = errors.New("libghostty-vt 返回了无效的终端画面")

func (t *Terminal) mode(mode uint16) bool {
	mem := t.mod.Memory()
	mem.WriteUint16Le(t.base+inputOffset, mode)
	t.check("terminal_get", t.term, dataMode, t.base+inputOffset)
	value, _ := mem.ReadByte(t.base + inputOffset + 2)
	return value != 0
}

func (t *Terminal) Screen() (Screen, error) {
	if t.err != nil {
		return Screen{}, t.err
	}
	t.check("render_state_update", t.render, t.term)
	mem := t.mod.Memory()
	application, bracketed := t.mode(modeCursorKeys), t.mode(modeBracketedPaste)
	mem.WriteUint32Le(t.base+cursorSlot, 20)
	mem.WriteUint32Le(t.base+colorsSlot, 784)
	t.check("render_state_get", t.render, stateCursor, t.base+cursorSlot)
	t.check("render_state_get", t.render, stateColors, t.base+colorsSlot)
	t.check("render_state_get", t.render, stateRows, t.base+iterSlot)
	if t.err != nil {
		return Screen{}, t.err
	}
	cursor, _ := mem.Read(t.base+cursorSlot, 20)
	s := Screen{Renderer: "libghostty-vt", Lines: make([]string, t.rows), Runs: make([][]Run, t.rows),
		ApplicationCursor: application, BracketedPaste: bracketed,
		CursorVisible: cursor[4] != 0 && cursor[11] != 0, CursorX: int(binary.LittleEndian.Uint16(cursor[6:])), CursorY: int(binary.LittleEndian.Uint16(cursor[8:]))}
	if cursor[10] != 0 && s.CursorX > 0 {
		s.CursorX--
	}
	for y := range t.rows {
		if t.call("render_state_row_iterator_next", t.iter) == 0 {
			return Screen{}, errGrid
		}
		text, runs, err := t.row()
		if err != nil {
			return Screen{}, err
		}
		s.Lines[y], s.Runs[y] = text, runs
	}
	t.check("render_state_clean", t.render)
	return s, t.err
}

// Read a whole row at once. Only styled cells and multi-codepoint
// graphemes require extra calls into the library.
func (t *Terminal) row() (string, []Run, error) {
	t.check("render_state_row_get", t.iter, rowRaw, t.base+cellsView)
	t.check("render_state_row_get", t.iter, rowCells, t.base+cellsSlot)
	if t.err != nil {
		return "", nil, t.err
	}
	m := t.mod.Memory()
	ptr, _ := m.ReadUint32Le(t.base + cellsView)
	count, _ := m.ReadUint32Le(t.base + cellsView + 4)
	if int(count) != t.cols {
		return "", nil, errGrid
	}
	data, ok := m.Read(ptr, 8*count)
	if !ok {
		return "", nil, errGrid
	}
	colors, _ := m.Read(t.base+colorsSlot, 784)
	var line, span strings.Builder
	var runs []Run
	var prev Run
	var lastStyle uint16
	var style Run
	var concealed, merge bool
	flush := func() {
		if span.Len() == 0 {
			return
		}
		prev.Text = span.String()
		runs = append(runs, prev)
		span.Reset()
	}
	for x := range t.cols {
		cell := binary.LittleEndian.Uint64(data[8*x:])
		wide := (cell >> 42) & 3
		if wide >= 2 {
			continue
		} // spacer, including a wrapped double-width character
		w := 1 + int(wide)
		tag := cell & 3
		id := uint16(cell >> 26)
		if x == 0 || id != lastStyle {
			style = Run{FG: -1, BG: -1}
			concealed = false
			if id != 0 {
				t.check("render_state_row_cells_select", t.cells, uint32(x))
				t.check("render_state_row_cells_get", t.cells, cellStyle, t.base+styleSlot)
				if t.err != nil {
					return "", nil, t.err
				}
				raw, _ := m.Read(t.base+styleSlot, 16)
				style, concealed = decodeStyle(raw, colors)
			}
			lastStyle = id
		}
		attr := style
		glyph := " "
		switch tag {
		case 0:
			if r := rune(cell >> 2 & 0x1fffff); r != 0 {
				glyph = string(r)
			}
		case 1:
			var err error
			glyph, err = t.grapheme(x)
			if err != nil {
				return "", nil, err
			}
		case 2:
			attr.BG = rgb(colors[14+3*int(byte(cell>>2)):])
		case 3:
			attr.BG = rgb([]byte{byte(cell >> 2), byte(cell >> 10), byte(cell >> 18)})
		}
		if concealed || strings.IndexFunc(glyph, unsafeGlyph) >= 0 {
			glyph = strings.Repeat(" ", w)
		}
		line.WriteString(glyph)
		ascii := len(glyph) == 1 && w == 1
		if !ascii || !merge || prev.X+prev.Width != x || !sameStyle(attr, prev) {
			flush()
			prev = attr
			prev.X = x
		}
		span.WriteString(glyph)
		prev.Width += w
		merge = ascii
	}
	flush()
	if n := len(runs); n > 0 {
		last := &runs[n-1]
		if last.BG < 0 && !last.Underline && !last.Strike {
			trimmed := strings.TrimRight(last.Text, " ")
			last.Width -= len(last.Text) - len(trimmed)
			last.Text = trimmed
			if trimmed == "" {
				runs = runs[:n-1]
			}
		}
	}
	return strings.TrimRight(line.String(), " "), runs, nil
}

func unsafeGlyph(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }

func sameStyle(a, b Run) bool {
	return a.FG == b.FG && a.BG == b.BG && a.Bold == b.Bold && a.Italic == b.Italic && a.Underline == b.Underline && a.Strike == b.Strike
}

func (t *Terminal) grapheme(x int) (string, error) {
	m := t.mod.Memory()
	m.WriteUint32Le(t.base+clusterSlot, t.base+clusterBytes)
	m.WriteUint32Le(t.base+clusterSlot+4, clusterCap)
	t.check("render_state_row_cells_select", t.cells, uint32(x))
	t.check("render_state_row_cells_get", t.cells, cellUTF8, t.base+clusterSlot)
	if t.err != nil {
		return "", t.err
	}
	length, _ := m.ReadUint32Le(t.base + clusterSlot + 8)
	if length > clusterCap {
		return "", errGrid
	}
	b, ok := m.Read(t.base+clusterBytes, length)
	if !ok || !utf8.Valid(b) {
		return "", errGrid
	}
	return string(b), nil
}

func rgb(b []byte) int { return int(b[0])<<16 | int(b[1])<<8 | int(b[2]) }
func styleColor(b, colors []byte) int {
	switch b[0] {
	case 1:
		return rgb(colors[14+3*int(b[1]):])
	case 2:
		return rgb(b[1:])
	default:
		return -1
	}
}

func decodeStyle(b, colors []byte) (Run, bool) {
	f := binary.LittleEndian.Uint16(b[12:])
	r := Run{FG: styleColor(b, colors), BG: styleColor(b[4:], colors), Bold: f&1 != 0, Italic: f&2 != 0, Strike: f&64 != 0, Underline: f&0x700 != 0}
	if f&16 != 0 {
		if r.FG < 0 {
			r.FG = rgb(colors[7:])
		}
		if r.BG < 0 {
			r.BG = rgb(colors[4:])
		}
		r.FG, r.BG = r.BG, r.FG
	}
	return r, f&32 != 0
}
