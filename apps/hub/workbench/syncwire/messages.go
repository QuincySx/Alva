package syncwire

import (
	"unicode/utf8"
)

const (
	OpToolPatch   byte = 2
	OpGroup       byte = 3
	MaxGroupDepth      = 4
	OpBatch       byte = 0xff
	MaxMessages        = 64
	MaxFrameBytes      = 64 << 10
	MaxLabelBytes      = 256

	HasProgress byte = 1
	HasLabel    byte = 2
)

// ToolPatch concerns display only. Missing fields retain their previous values.
// A present zero progress resets the meter. A present empty label clears it.
type ToolPatch struct {
	Block    uint16
	Mask     byte
	Progress byte
	Label    []byte
}

func (p ToolPatch) valid() bool {
	return p.Mask != 0 && p.Mask & ^(HasProgress|HasLabel) == 0 &&
		p.Progress <= 100 && (p.Mask&HasProgress != 0 || p.Progress == 0) &&
		len(p.Label) <= MaxLabelBytes && (p.Mask&HasLabel != 0 || len(p.Label) == 0) && utf8.Valid(p.Label)
}

func (p ToolPatch) appendBody(dst []byte) []byte {
	dst = AppendU16(dst, p.Block)
	dst = append(dst, p.Mask)
	if p.Mask&HasProgress != 0 {
		dst = append(dst, p.Progress)
	}
	if p.Mask&HasLabel != 0 {
		dst = AppendBytes(dst, p.Label)
	}
	return dst
}

func readPatch(r *Reader) (ToolPatch, bool) {
	block, b := r.U16()
	mask, m := r.U8()
	if !b || !m {
		return ToolPatch{}, false
	}
	p := ToolPatch{Block: block, Mask: mask}
	var ok bool
	if p.Mask&HasProgress != 0 {
		b, ok := r.Fixed(1)
		if !ok {
			return ToolPatch{}, false
		}
		p.Progress = b[0]
	}
	if p.Mask&HasLabel != 0 {
		p.Label, ok = r.Bytes(MaxLabelBytes)
		if !ok {
			return ToolPatch{}, false
		}
	}
	return p, p.valid()
}

// Message selects one payload by Op. Only the selected field is used.
type Message struct {
	Op       byte
	Text     TextAppend
	Tool     ToolPatch
	Children []Message
}

// Only display operations may be nested. A group preserves boundaries inside
// a batch, while the batch header itself is legal only at the root.
func appendLevel(out []byte, items []Message, depth int, left *int, limit int) ([]byte, error) {
	if depth > MaxGroupDepth || len(items) < 1 || len(items) > *left {
		return nil, ErrFrame
	}
	*left -= len(items)
	for i := range items {
		m := &items[i]
		if m.Op != OpGroup && len(m.Children) != 0 {
			return nil, ErrFrame
		}
		out = AppendU8(out, m.Op)
		switch m.Op {
		case OpAppendText:
			if !m.Text.valid() {
				return nil, ErrFrame
			}
			out = m.Text.appendBody(out)
		case OpToolPatch:
			if !m.Tool.valid() {
				return nil, ErrFrame
			}
			out = m.Tool.appendBody(out)
		case OpGroup:
			if !validCount(len(m.Children), 1, MaxMessages) {
				return nil, ErrFrame
			}
			out = AppendU8(out, byte(len(m.Children)))
			var err error
			out, err = appendLevel(out, m.Children, depth+1, left, limit)
			if err != nil {
				return nil, err
			}
		default:
			return nil, ErrOpcode
		}
		if len(out) > limit {
			return nil, ErrFrame
		}
	}
	return out, nil
}

// AppendMessages emits a single operation or an ordered batch. Inputs must
// not overlap the writable tail of dst. Discard tail bytes on error.
func AppendMessages(dst []byte, messages []Message) ([]byte, error) {
	if !validCount(len(messages), 1, MaxMessages) {
		return dst, ErrFrame
	}
	out := AppendU8(dst, Version)
	if len(messages) > 1 {
		out = append(out, OpBatch, byte(len(messages)))
	}
	left := MaxMessages
	out, err := appendLevel(out, messages, 0, &left, len(dst)+MaxFrameBytes)
	if err != nil {
		return dst, err
	}
	return out, nil
}

type treeReader struct {
	Reader
	free []Message
	left int
}

func (r *treeReader) level(n, depth int) ([]Message, error) {
	if depth > MaxGroupDepth || !validCount(n, 1, r.left) {
		return nil, ErrFrame
	}
	if n > len(r.free) {
		return nil, ErrScratch
	}
	out := r.free[:n:n]
	r.free = r.free[n:]
	r.left -= n
	for i := range out {
		op, ok := r.U8()
		if !ok {
			return nil, ErrFrame
		}
		m := Message{Op: op}
		switch op {
		case OpAppendText:
			m.Text, ok = readText(&r.Reader)
		case OpToolPatch:
			m.Tool, ok = readPatch(&r.Reader)
		case OpGroup:
			count, exists := r.U8()
			if !exists {
				return nil, ErrFrame
			}
			var err error
			m.Children, err = r.level(int(count), depth+1)
			if err != nil {
				return nil, err
			}
		default:
			return nil, ErrOpcode
		}
		if !ok {
			return nil, ErrFrame
		}
		out[i] = m
	}
	return out, nil
}

// DecodeMessages uses caller-owned scratch for every level. Only the returned
// tree is valid; do not apply a partial batch or retain it across buffer reuse.
func DecodeMessages(frame []byte, scratch []Message) ([]Message, error) {
	if len(frame) < 2 || len(frame) > MaxFrameBytes {
		return nil, ErrFrame
	}
	if frame[0] != Version {
		return nil, ErrVersion
	}
	r := treeReader{Reader: Reader(frame[1:]), free: scratch[:cap(scratch)], left: MaxMessages}
	n := 1
	if frame[1] == OpBatch {
		if len(frame) < 3 || frame[2] < 2 {
			return nil, ErrFrame
		}
		n = int(frame[2])
		r.Reader = r.Reader[2:]
	}
	out, err := r.level(n, 0)
	if err != nil {
		return nil, err
	}
	if len(r.Reader) != 0 {
		return nil, ErrFrame
	}
	return out, nil
}
