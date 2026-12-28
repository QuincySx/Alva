package relay

import (
	"bytes"
	"compress/gzip"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
)

// V1 reserves the top two opcode bits for routing. GUI already occupies
// the low Data range. Stream and Frame fragments fit the existing encrypted
// envelope. Only one logical message is written at a time per direction.
const (
	readyData      byte = 0x30
	filesData      byte = 0x31
	controlData    byte = 0x32
	errorData      byte = 0x33
	fileStream     byte = 0
	gridFrame      byte = 0
	compressedGrid byte = 1
)

type payload []byte

func (p *payload) num(n uint64)  { *p = syncwire.AppendNum(*p, n) }
func (p *payload) text(s string) { p.num(uint64(len(s))); *p = append(*p, s...) }
func (p *payload) flags(bits ...bool) {
	var n byte
	for i, b := range bits {
		if b {
			n |= 1 << i
		}
	}
	*p = append(*p, n)
}

func (h host) readyData(manual bool) []byte {
	p := payload{syncwire.Version, readyData}
	p.flags(h.files != nil, h.allowInput, manual)
	id, title := h.target.ID, h.target.Title
	if h.redactTarget {
		id, title = h.label, h.label
	}
	for _, s := range []string{h.device, terminalBackend, id, title} {
		p.text(s)
	}
	return p
}

func (f fileReply) metadata() []byte {
	p := payload{syncwire.Version, filesData}
	p.num(f.Request)
	p.flags(f.More, f.Truncated, f.Binary, f.Unchanged, len(f.body) > 0)
	p.text(f.Revision)
	p.text(f.Problem)
	p.num(uint64(len(f.Rows)))
	for _, r := range f.Rows {
		p.flags(r.Folder)
		p.text(r.Name)
	}
	return p
}

func (p *payload) row(line string, runs []workbench.Run) {
	p.text(line)
	p.num(uint64(len(runs)))
	for _, r := range runs {
		p.num(uint64(r.X))
		p.num(uint64(r.Width))
		*p = syncwire.AppendI32(*p, int32(r.FG))
		*p = syncwire.AppendI32(*p, int32(r.BG))
		p.flags(r.Bold, r.Italic, r.Underline, r.Strike)
		p.text(r.Text)
	}
}

func gridBytes(f *renderFrame, compress bool) (byte, []byte) {
	s := f.Screen
	var p payload
	p.num(f.Base)
	p.text(s.Renderer)
	p.flags(s.CursorVisible, s.ApplicationCursor, s.BracketedPaste)
	if s.CursorVisible {
		p = syncwire.AppendSigned(p, int64(s.CursorX))
		p = syncwire.AppendSigned(p, int64(s.CursorY))
	}
	if f.Base == 0 {
		p.num(uint64(len(s.Lines)))
		for i, line := range s.Lines {
			p.row(line, rowRuns(s, i))
		}
	} else {
		p.num(uint64(len(f.Rows)))
		for _, r := range f.Rows {
			p.num(uint64(r.Index))
			p.row(r.Line, r.Runs)
		}
	}
	return compressBody(p, compress, 2048, gzip.BestSpeed)
}
func compressBody(p []byte, compress bool, threshold, level int) (byte, []byte) {
	if compress && len(p) >= threshold && len(p) <= syncwire.MaxFragmentBody {
		var buf bytes.Buffer
		z, _ := gzip.NewWriterLevel(&buf, level)
		_, _ = z.Write(p)
		_ = z.Close()
		if buf.Len() < len(p) {
			return compressedGrid, buf.Bytes()
		}
	}
	return gridFrame, p
}

// Commands are decoded only in a terminal invitation. There is no host
// selector, filesystem root or generic object in the command schema.
func terminalAction(data []byte) (action, error) {
	var a action
	if len(data) < 2 || len(data) > syncwire.MaxFrameBytes || data[0] != syncwire.Version {
		return a, errWire
	}
	r := syncwire.Reader(data[2:])
	ok := true
	number := func(max uint64) uint64 { v, valid := r.Num(); ok = ok && valid && v <= max; return v }
	str := func(max uint64) string { b, valid := r.Bytes(max); ok = ok && valid && utf8.Valid(b); return string(b) }
	flag := func() bool { v, valid := r.U8(); ok = ok && valid && v < 2; return v == 1 }
	const maxID = 1<<53 - 1
	switch data[1] {
	case 0x34:
		a.Type = "painted"
		a.Seq = number(maxID)
		a.Gzip = flag()
	case 0x35:
		a.Type = "resync"
		a.Seq = number(maxID)
	case 0x36, 0x37:
		a.Type = "list"
		if data[1] == 0x37 {
			a.Type = "preview"
		}
		a.Request = number(maxID)
		a.Offset = int(number(1 << 20))
		a.Path = str(4096)
		a.Revision = str(128)
		ok = ok && a.Request != 0 && (a.Type != "preview" || a.Offset == 0)
	case 0x38:
		a.Type = "control"
	case 0x39:
		a.Type = "release"
	case 0x3a:
		a.Type = "key"
		a.Application = flag()
		a.Key = str(128)
	case 0x3b:
		a.Type = "text"
		a.Text = str(16 << 10)
	case 0x3c:
		a.Type = "paste"
		a.Text = str(64 << 10)
	case 0x3f:
		a.Type = "vtAck"
		a.Seq = number(maxID)
		a.Application = flag()
		a.bracketed = flag()
	case 0x3d:
		a.Type = "visibility"
		a.hidden = flag()
	default:
		return action{}, errWire
	}
	if !ok || len(r) != 0 {
		return action{}, errWire
	}
	return a, nil
}
