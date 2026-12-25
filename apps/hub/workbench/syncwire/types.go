// Package syncwire defines the binary primitives for workspace synchronization.
// Field types and order belong to the opcode's schema. No tags are emitted.
package syncwire

import "encoding/binary"

// AppendNum emits the shortest unsigned base-128 representation.
func AppendNum(dst []byte, v uint64) []byte {
	return binary.AppendUvarint(dst, v)
}

func AppendBytes(dst, value []byte) []byte {
	return append(AppendNum(dst, uint64(len(value))), value...)
}

// AppendFixed checks the schema width before writing anything.
func AppendFixed(dst, value []byte, width int) ([]byte, bool) {
	if len(value) != width {
		return dst, false
	}
	return append(dst, value...), true
}

// Reader consumes one bounded frame. Failed reads leave the cursor unchanged.
// Returned slices borrow the frame until its buffer is reused.
type Reader []byte

func (r *Reader) Num() (uint64, bool) {
	v, n := binary.Uvarint(*r)
	if n <= 0 || (n > 1 && (*r)[n-1] == 0) {
		return 0, false
	}
	*r = (*r)[n:]
	return v, true
}

func (r *Reader) Fixed(width int) ([]byte, bool) {
	if width < 0 || width > len(*r) {
		return nil, false
	}
	v := (*r)[:width:width]
	*r = (*r)[width:]
	return v, true
}

// Bytes enforces the field limit and available length before narrowing to int.
func (r *Reader) Bytes(limit uint64) ([]byte, bool) {
	tmp := *r
	n, ok := tmp.Num()
	if !ok || n > limit || n > uint64(len(tmp)) {
		return nil, false
	}
	*r = tmp
	return r.Fixed(int(n))
}

// Fixed-width integers always use little endian, independent of host word size.
func AppendU8(b []byte, v uint8) []byte   { return append(b, v) }
func AppendU16(b []byte, v uint16) []byte { return binary.LittleEndian.AppendUint16(b, v) }
func AppendU32(b []byte, v uint32) []byte { return binary.LittleEndian.AppendUint32(b, v) }
func AppendU64(b []byte, v uint64) []byte { return binary.LittleEndian.AppendUint64(b, v) }
func AppendI8(b []byte, v int8) []byte    { return AppendU8(b, uint8(v)) }
func AppendI16(b []byte, v int16) []byte  { return AppendU16(b, uint16(v)) }
func AppendI32(b []byte, v int32) []byte  { return AppendU32(b, uint32(v)) }
func AppendI64(b []byte, v int64) []byte  { return AppendU64(b, uint64(v)) }

// AppendSigned uses ZigZag followed by the same canonical Num encoding.
func AppendSigned(b []byte, v int64) []byte { return binary.AppendVarint(b, v) }

func (r *Reader) U8() (uint8, bool) {
	b, ok := r.Fixed(1)
	if !ok {
		return 0, false
	}
	return b[0], true
}
func (r *Reader) U16() (uint16, bool) {
	b, ok := r.Fixed(2)
	if !ok {
		return 0, false
	}
	return binary.LittleEndian.Uint16(b), true
}
func (r *Reader) U32() (uint32, bool) {
	b, ok := r.Fixed(4)
	if !ok {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b), true
}
func (r *Reader) U64() (uint64, bool) {
	b, ok := r.Fixed(8)
	if !ok {
		return 0, false
	}
	return binary.LittleEndian.Uint64(b), true
}
func (r *Reader) I8() (int8, bool)      { v, ok := r.U8(); return int8(v), ok }
func (r *Reader) I16() (int16, bool)    { v, ok := r.U16(); return int16(v), ok }
func (r *Reader) I32() (int32, bool)    { v, ok := r.U32(); return int32(v), ok }
func (r *Reader) I64() (int64, bool)    { v, ok := r.U64(); return int64(v), ok }
func (r *Reader) Signed() (int64, bool) { v, ok := r.Num(); return int64(v>>1) ^ -int64(v&1), ok }

// V1 arrays have a one-byte count. The parent schema narrows this bound.
const (
	MaxFacts     = 32
	MaxQuestions = 4
	MaxOptions   = 16
)

func validCount(n, minimum, maximum int) bool { return n >= minimum && n <= maximum && n <= 255 }
