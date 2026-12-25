package syncwire

import (
	"math"
	"unicode/utf8"
)

// V1 wire IDs. 11–13 and 20–24 were used by the first desktop preview.
// Never reinterpret a stale client's action using a different layout.
const (
	OpScopedReady byte = 0x1c
	OpUncertain   byte = 0x1d
	OpReady       byte = 0x17
	OpAttached    byte = 0x18
	OpCheckpoint  byte = 0x19
	OpAttach      byte = 0x2a
	OpVisibility  byte = 0x2b
	OpReadBody    byte = 0x2c
	OpBody        byte = 0x1b
	MaxBodyPage        = 8192
	OpFacts       byte = 0x14
	OpState       byte = 0x15
	OpReceipt     byte = 0x16
	OpSubmit      byte = 0x25
	OpStop        byte = 0x26
	OpAllow       byte = 0x27
	OpDeny        byte = 0x28
	OpAnswer      byte = 0x29

	explicitSequence byte = 0x80
)

// GUI represents the bounded display projection. Never serialize provider or
// tool objects here. Only the fields selected by Type exist on the wire.
type GUI struct {
	Scope                            [16]byte
	Unknown                          bool
	Offset                           uint32
	Body                             string
	More                             bool
	Type                             string
	From, Through                    uint64
	Resumed                          bool
	Title, Target                    string
	Write, OK, Running               bool
	Seq                              uint64
	Items                            []Fact
	Stop, Handle, Kind, Name, Detail string
	Questions                        []Question
}
type Fact struct {
	ID               Identity
	Result           Result
	Seq              uint64
	Kind, Text, Name string
}
type Question struct {
	Text            string
	Options         []string
	Multiple, Other bool
}
type Action struct {
	Offset         uint32
	Client         [16]byte
	Resume, Hidden bool
	After          uint64
	Type           string
	Seq            uint64
	Text, Handle   string
	Answers        []Answer
}
type Answer struct {
	Text    string
	Options []int
}

// Explicit positions are part of the wire contract, independent of Go source order.
var kinds = [...]string{
	0: "input", 1: "message", 2: "message_delta", 3: "error", 4: "tool_start",
	5: "tool_end", 6: "completed", 7: "session_started", 8: "execution_activity",
}
var commands = [...]string{
	OpSubmit - OpSubmit: "submit",
	OpStop - OpSubmit:   "stop",
	OpAllow - OpSubmit:  "allow",
	OpDeny - OpSubmit:   "deny",
	OpAnswer - OpSubmit: "answer",
}

func index(names []string, s string) int {
	for i, n := range names {
		if n == s {
			return i
		}
	}
	return -1
}
func flag(v bool) byte {
	if v {
		return 1
	}
	return 0
}

type writer struct {
	b   []byte
	bad bool
}

func (w *writer) str(s string, limit int) {
	if len(s) > limit || !utf8.ValidString(s) {
		w.bad = true
		return
	}
	w.b = AppendNum(w.b, uint64(len(s)))
	w.b = append(w.b, s...)
}
func (w *writer) finish() ([]byte, error) {
	if w.bad || len(w.b) > MaxFrameBytes {
		return nil, ErrFrame
	}
	return w.b, nil
}

func EncodeGUI(g GUI) ([]byte, error) {
	return EncodeGUIInto(make([]byte, 0, 128), g)
}

// EncodeGUIInto reuses the caller's buffer for one synchronous write. A
// returned frame remains valid only until the next use of that buffer.
func EncodeGUIInto(buf []byte, g GUI) ([]byte, error) {
	w := writer{b: append(buf[:0], Version, 0)}
	switch g.Type {
	case "body":
		if g.Seq == 0 || uint64(g.Offset)+uint64(len(g.Body)) > math.MaxUint32 || g.More && g.Body == "" {
			return nil, ErrFrame
		}
		w.b[1] = OpBody
		w.b = AppendU64(w.b, g.Seq)
		w.b = AppendU32(w.b, g.Offset)
		w.b = AppendU8(w.b, flag(g.More))
		w.str(g.Body, MaxBodyPage)
	case "attached":
		if g.Seq > math.MaxUint32 || g.Seq == 0 && g.OK {
			return nil, ErrFrame
		}
		w.b[1] = OpAttached
		if g.Unknown {
			if g.Seq == 0 || g.OK {
				return nil, ErrFrame
			}
			w.b[1] = OpUncertain
		}
		w.b = AppendU32(w.b, uint32(g.Seq))
		w.b = AppendU8(w.b, flag(g.Resumed)|flag(g.OK)<<1)
	case "checkpoint":
		if g.From > g.Through {
			return nil, ErrFrame
		}
		w.b[1] = OpCheckpoint
		w.b = AppendU64(w.b, g.From)
		w.b = AppendNum(w.b, g.Through-g.From)
	case "ready":
		w.b[1] = OpReady
		if g.Scope != [16]byte{} {
			if !g.Write {
				return nil, ErrFrame
			}
			w.b[1] = OpScopedReady
			w.b = append(w.b, g.Scope[:]...)
		}
		w.b = append(w.b, flag(g.Write))
		w.str(g.Title, 256)
		w.str(g.Target, 1024)
	case "facts":
		if !validCount(len(g.Items), 1, MaxFacts) {
			return nil, ErrFrame
		}
		w.b[1] = OpFacts
		w.b = append(w.b, byte(len(g.Items)))
		var prev Identity
		for i, f := range g.Items {
			k := index(kinds[:], f.Kind)
			if k < 0 {
				return nil, ErrOpcode
			}
			if i > 0 && f.Seq <= g.Items[i-1].Seq {
				return nil, ErrFrame
			}
			mask := f.attributes(prev)
			if mask != 0 {
				w.b[1] = OpRecords
				k |= int(extra)
			}
			prev = f.ID
			if i == 0 || f.Seq != g.Items[i-1].Seq+1 {
				w.b = AppendU8(w.b, byte(k)|explicitSequence)
				w.b = AppendU64(w.b, f.Seq)
			} else {
				w.b = AppendU8(w.b, byte(k))
			}
			if mask != 0 {
				w.attributes(f, mask)
			}
			switch f.Kind {
			case "tool_start", "tool_end":
				w.str(f.Name, 192)
			case "input", "message", "message_delta", "error", "execution_activity":
				w.str(f.Text, 4100)
			}
		}
	case "state":
		w.b[1] = OpState
		kind := index([]string{"", "permission", "question"}, g.Kind)
		if kind < 0 || !validCount(len(g.Questions), 0, MaxQuestions) || kind != 2 && len(g.Questions) > 0 {
			return nil, ErrFrame
		}
		flags := flag(g.Running) | byte(kind)<<1 | flag(g.Stop != "")<<3 | flag(g.Handle != "")<<4
		w.b = AppendU8(w.b, flags)
		if g.Stop != "" {
			w.str(g.Stop, 64)
		}
		if g.Handle != "" {
			w.str(g.Handle, 64)
		}
		if kind != 0 {
			w.str(g.Name, 160)
			w.str(g.Detail, 1100)
		}
		if kind == 2 {
			w.b = append(w.b, byte(len(g.Questions)))
			for _, q := range g.Questions {
				if !validCount(len(q.Options), 0, MaxOptions) {
					return nil, ErrFrame
				}
				w.b = append(w.b, flag(q.Multiple)|flag(q.Other)<<1)
				w.str(q.Text, 1100)
				w.b = append(w.b, byte(len(q.Options)))
				for _, s := range q.Options {
					w.str(s, 270)
				}
			}
		}
	case "receipt":
		w.b[1] = OpReceipt
		if g.Seq == 0 || g.Seq > math.MaxUint32 {
			return nil, ErrFrame
		}
		w.b = AppendU32(w.b, uint32(g.Seq))
		w.b = append(w.b, flag(g.OK))
	default:
		return nil, ErrOpcode
	}
	return w.finish()
}

type reader struct {
	Reader
	bad bool
}

func (r *reader) u8(max byte) byte {
	b, ok := r.Fixed(1)
	if !ok || b[0] > max {
		r.bad = true
		return 0
	}
	return b[0]
}
func (r *reader) actionSeq() uint64 {
	v, ok := r.U32()
	if !ok || v == 0 {
		r.bad = true
	}
	return uint64(v)
}
func (r *reader) u64() uint64 {
	v, ok := r.U64()
	if !ok {
		r.bad = true
		return 0
	}
	return v
}
func (r *reader) str(max uint64) string {
	b, ok := r.Bytes(max)
	if !ok || !utf8.Valid(b) {
		r.bad = true
		return ""
	}
	return string(b)
}
func DecodeGUI(b []byte) (GUI, error) {
	var g GUI
	if len(b) < 2 || len(b) > MaxFrameBytes {
		return g, ErrFrame
	}
	if b[0] != Version {
		return g, ErrVersion
	}
	r := reader{Reader: Reader(b[2:])}
	switch b[1] {
	case OpBody:
		g.Type = "body"
		g.Seq = r.u64()
		off, ok := r.U32()
		g.Offset = off
		g.More = r.u8(1) != 0
		g.Body = r.str(MaxBodyPage)
		if !ok || g.Seq == 0 || uint64(g.Offset)+uint64(len(g.Body)) > math.MaxUint32 || g.More && g.Body == "" {
			return GUI{}, ErrFrame
		}
	case OpAttached, OpUncertain:
		g.Unknown = b[1] == OpUncertain
		g.Type = "attached"
		seq, ok := r.U32()
		flags := r.u8(3)
		if !ok || seq == 0 && flags&2 != 0 || g.Unknown && (seq == 0 || flags&2 != 0) {
			return GUI{}, ErrFrame
		}
		g.Seq = uint64(seq)
		g.Resumed = flags&1 != 0
		g.OK = flags&2 != 0
	case OpCheckpoint:
		g.Type = "checkpoint"
		g.From = r.u64()
		span, ok := r.Num()
		if !ok || span > math.MaxUint64-g.From {
			return GUI{}, ErrFrame
		}
		g.Through = g.From + span
	case OpReady, OpScopedReady:
		if b[1] == OpScopedReady {
			if len(r.Reader) < 17 || r.Reader[16] != 1 {
				return GUI{}, ErrFrame
			}
			copy(g.Scope[:], r.Reader[:16])
			if g.Scope == [16]byte{} {
				return GUI{}, ErrFrame
			}
			r.Reader = r.Reader[16:]
		}
		g.Type = "ready"
		g.Write = r.u8(1) != 0
		g.Title = r.str(256)
		g.Target = r.str(1024)
	case OpFacts, OpRecords:
		g.Type = "facts"
		n := r.u8(MaxFacts)
		if n == 0 {
			return GUI{}, ErrFrame
		}
		g.Items = make([]Fact, 0, n)
		var prev Identity
		var last uint64
		for i := range n {
			tag := r.u8(255)
			k := tag &^ explicitSequence
			if b[1] == OpRecords {
				k &^= extra
			}
			if int(k) >= len(kinds) || i > 0 && last == math.MaxUint64 {
				return GUI{}, ErrFrame
			}
			seq := last + 1
			if tag&explicitSequence != 0 {
				seq = r.u64()
				if i > 0 && seq <= last+1 {
					return GUI{}, ErrFrame
				}
			} else if i == 0 {
				return GUI{}, ErrFrame
			}
			last = seq
			f := Fact{Kind: kinds[k], Seq: seq, ID: prev}
			if tag&extra != 0 {
				r.attributes(&f)
			}
			prev = f.ID
			switch f.Kind {
			case "tool_start", "tool_end":
				f.Name = r.str(192)
			case "input", "message", "message_delta", "error", "execution_activity":
				f.Text = r.str(4100)
			}
			g.Items = append(g.Items, f)
		}
	case OpState:
		g.Type = "state"
		flags := r.u8(31)
		kind := (flags >> 1) & 3
		if kind == 3 {
			return GUI{}, ErrFrame
		}
		g.Running = flags&1 != 0
		g.Kind = []string{"", "permission", "question"}[kind]
		if flags&8 != 0 {
			g.Stop = r.str(64)
			if g.Stop == "" {
				return GUI{}, ErrFrame
			}
		}
		if flags&16 != 0 {
			g.Handle = r.str(64)
			if g.Handle == "" {
				return GUI{}, ErrFrame
			}
		}
		if g.Kind != "" {
			g.Name = r.str(160)
			g.Detail = r.str(1100)
		}
		if g.Kind == "question" {
			for range r.u8(MaxQuestions) {
				flags := r.u8(3)
				q := Question{Multiple: flags&1 != 0, Other: flags&2 != 0, Text: r.str(1100)}
				for range r.u8(MaxOptions) {
					q.Options = append(q.Options, r.str(270))
				}
				g.Questions = append(g.Questions, q)
			}
		}
	case OpReceipt:
		g.Type = "receipt"
		g.Seq = r.actionSeq()
		g.OK = r.u8(1) != 0
	default:
		return GUI{}, ErrOpcode
	}
	if r.bad || len(r.Reader) != 0 {
		return GUI{}, ErrFrame
	}
	return g, nil
}

func EncodeAction(a Action) ([]byte, error) {
	if a.Type == "read_body" {
		if a.Seq == 0 {
			return nil, ErrFrame
		}
		return AppendU32(AppendU64([]byte{Version, OpReadBody}, a.Seq), a.Offset), nil
	}
	if a.Type == "visibility" {
		return []byte{Version, OpVisibility, flag(a.Hidden)}, nil
	}
	if a.Type == "attach" {
		if a.Client == [16]byte{} || !a.Resume && a.After != 0 {
			return nil, ErrFrame
		}
		b := append([]byte{Version, OpAttach, flag(a.Resume) | flag(a.Hidden)<<1}, a.Client[:]...)
		if a.Resume {
			b = AppendU64(b, a.After)
		}
		return b, nil
	}
	k := index(commands[:], a.Type)
	if k < 0 {
		return nil, ErrOpcode
	}
	if a.Seq == 0 || a.Seq > math.MaxUint32 || !validCount(len(a.Answers), 0, MaxQuestions) || a.Type != "answer" && len(a.Answers) > 0 {
		return nil, ErrFrame
	}
	w := writer{b: AppendU32([]byte{Version, OpSubmit + byte(k)}, uint32(a.Seq))}
	if a.Type == "submit" {
		w.str(a.Text, MaxTextBytes)
	} else {
		w.str(a.Handle, 64)
	}
	if a.Type == "answer" {
		w.b = append(w.b, byte(len(a.Answers)))
		for _, x := range a.Answers {
			w.str(x.Text, MaxTextBytes)
			var mask uint16
			for _, i := range x.Options {
				if i < 0 || i >= MaxOptions || mask&(1<<i) != 0 {
					return nil, ErrFrame
				}
				mask |= 1 << i
			}
			w.b = AppendU16(w.b, mask)
		}
	}
	return w.finish()
}
func DecodeAction(b []byte) (Action, error) {
	var a Action
	if len(b) < 2 || len(b) > MaxFrameBytes {
		return a, ErrFrame
	}
	if b[0] != Version {
		return a, ErrVersion
	}
	if b[1] == OpReadBody {
		r := Reader(b[2:])
		seq, _ := r.U64()
		offset, ok := r.U32()
		if !ok || seq == 0 || len(r) != 0 {
			return Action{}, ErrFrame
		}
		return Action{Type: "read_body", Seq: seq, Offset: offset}, nil
	}
	if b[1] == OpVisibility {
		if len(b) != 3 || b[2] > 1 {
			return a, ErrFrame
		}
		return Action{Type: "visibility", Hidden: b[2] == 1}, nil
	}
	if b[1] == OpAttach {
		if len(b) < 19 || b[2] > 3 {
			return a, ErrFrame
		}
		a.Type = "attach"
		a.Resume = b[2]&1 != 0
		a.Hidden = b[2]&2 != 0
		copy(a.Client[:], b[3:19])
		r := Reader(b[19:])
		if a.Resume {
			v, ok := r.U64()
			if !ok {
				return Action{}, ErrFrame
			}
			a.After = v
		}
		if len(r) != 0 || a.Client == [16]byte{} {
			return Action{}, ErrFrame
		}
		return a, nil
	}
	if b[1] < OpSubmit || b[1] > OpAnswer {
		return a, ErrOpcode
	}
	r := reader{Reader: Reader(b[2:])}
	a.Type = commands[b[1]-OpSubmit]
	a.Seq = r.actionSeq()
	if a.Type == "submit" {
		a.Text = r.str(MaxTextBytes)
	} else {
		a.Handle = r.str(64)
	}
	if a.Type == "answer" {
		for range r.u8(MaxQuestions) {
			x := Answer{Text: r.str(MaxTextBytes)}
			mask, ok := r.U16()
			if !ok {
				return Action{}, ErrFrame
			}

			for i := range MaxOptions {
				if mask&(1<<i) != 0 {
					x.Options = append(x.Options, i)
				}
			}
			a.Answers = append(a.Answers, x)
		}
	}
	if a.Seq == 0 || r.bad || len(r.Reader) != 0 {
		return Action{}, ErrFrame
	}
	return a, nil
}
