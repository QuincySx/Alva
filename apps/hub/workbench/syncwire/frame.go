package syncwire

import (
	"errors"
	"math"
	"unicode/utf8"
)

const (
	Version      byte = 1
	OpAppendText byte = 1
	MaxTextBytes      = 16 << 10
	textFields        = 2 + 8 + 2 // block, cursor, span
)

var (
	ErrScratch = errors.New("syncwire: insufficient message buffer")
	ErrVersion = errors.New("syncwire: unsupported version")
	ErrOpcode  = errors.New("syncwire: unexpected opcode")
	ErrFrame   = errors.New("syncwire: malformed frame")
)

// TextAppend advances a bound block from FromExclusive by Span events.
// Decoded Text borrows the input buffer.
type TextAppend struct {
	Block         uint16
	FromExclusive uint64
	Span          uint16
	Text          []byte
}

func (a TextAppend) valid() bool {
	return a.Span > 0 && a.FromExclusive <= math.MaxUint64-uint64(a.Span) &&
		len(a.Text) > 0 && len(a.Text) <= MaxTextBytes && utf8.Valid(a.Text)
}

func (a TextAppend) AppendTo(dst []byte) ([]byte, error) {
	if !a.valid() {
		return dst, ErrFrame
	}
	return a.appendBody(append(dst, Version, OpAppendText)), nil
}

func (a TextAppend) appendBody(dst []byte) []byte {
	dst = AppendU16(dst, a.Block)
	dst = AppendU64(dst, a.FromExclusive)
	dst = AppendU16(dst, a.Span)
	return AppendBytes(dst, a.Text)
}

func DecodeTextAppend(frame []byte) (TextAppend, error) {
	if len(frame) < 2 {
		return TextAppend{}, ErrFrame
	}
	if frame[0] != Version {
		return TextAppend{}, ErrVersion
	}
	if frame[1] != OpAppendText {
		return TextAppend{}, ErrOpcode
	}
	r := Reader(frame[2:])
	a, ok := readText(&r)
	if !ok || len(r) != 0 {
		return TextAppend{}, ErrFrame
	}
	return a, nil
}

func readText(r *Reader) (TextAppend, bool) {
	block, b := r.U16()
	from, f := r.U64()
	span, s := r.U16()
	text, t := r.Bytes(MaxTextBytes)
	a := TextAppend{block, from, span, text}
	return a, b && f && s && t && a.valid()
}
