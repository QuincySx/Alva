package syncwire

import (
	"bytes"
	"encoding/hex"
	"math"
	"testing"
)

func TestVectors(t *testing.T) {
	for v, want := range map[uint64]string{0: "00", 1: "01", 127: "7f", 128: "8001", 252: "fc01", 255: "ff01", 300: "ac02", 16383: "ff7f", 16384: "808001", math.MaxUint64: "ffffffffffffffffff01"} {
		b := AppendNum(nil, v)
		if hex.EncodeToString(b) != want {
			t.Fatalf("%d: %x", v, b)
		}
		r := Reader(append(b, 42))
		if n, ok := r.Num(); !ok || n != v || !bytes.Equal(r, []byte{42}) {
			t.Fatalf("decode %d", v)
		}
	}
}

func TestAppendExample(t *testing.T) {
	a := TextAppend{2, 120, 1, []byte("你好")}
	b, err := a.AppendTo(nil)
	if err != nil || hex.EncodeToString(b) != "010102007800000000000000010006e4bda0e5a5bd" {
		t.Fatalf("%x %v", b, err)
	}
	got, err := DecodeTextAppend(b)
	if err != nil || got.Block != 2 || got.FromExclusive != 120 || got.Span != 1 || string(got.Text) != "你好" {
		t.Fatalf("%+v %v", got, err)
	}
	for i := 0; i < len(b); i++ {
		if _, err := DecodeTextAppend(b[:i]); err != ErrFrame {
			t.Fatal(i, err)
		}
	}
	for _, tc := range []struct {
		data []byte
		want error
	}{
		{[]byte{2, 1}, ErrVersion}, {[]byte{0, 1}, ErrVersion}, {[]byte{1, 2}, ErrOpcode},
		{append(b, 0), ErrFrame}, {append(bytes.Clone(b[:12]), 0, 0, 1, 65), ErrFrame},
		{append(bytes.Clone(b[:14]), 1, 255), ErrFrame},
		{append(bytes.Clone(b[:14]), 0x81, 0, 65), ErrFrame},
		{append(bytes.Clone(b[:14]), 0), ErrFrame},
	} {
		if _, err := DecodeTextAppend(tc.data); err != tc.want {
			t.Fatal(tc, err)
		}
	}
	for _, bad := range []TextAppend{{2, math.MaxUint64, 1, a.Text}, {2, 120, 0, a.Text}, {2, 120, 1, make([]byte, MaxTextBytes+1)}} {
		if dst, err := bad.AppendTo([]byte{42}); err != ErrFrame || !bytes.Equal(dst, []byte{42}) {
			t.Fatal(err)
		}
	}
}
func TestInvalid(t *testing.T) {
	for _, s := range []string{"", "80", "8000", "8100", "808000", "ffffffffffffffffff02", "80808080808080808080"} {
		b, _ := hex.DecodeString(s)
		r := Reader(b)
		if _, ok := r.Num(); ok || len(r) != len(b) {
			t.Fatal(s)
		}
	}
	for _, b := range [][]byte{{2, 1}, {3, 1, 2, 3}, {0x80, 0}, AppendNum(nil, math.MaxUint64)} {
		r := Reader(b)
		if _, ok := r.Bytes(2); ok || len(r) != len(b) {
			t.Fatal(b)
		}
	}
	r := Reader{1, 2}
	for _, w := range []int{-1, 3} {
		if _, ok := r.Fixed(w); ok || len(r) != 2 {
			t.Fatal(w)
		}
		if b, ok := AppendFixed(r, r, w); ok || len(b) != 2 {
			t.Fatal(w)
		}
	}
}
func FuzzTypes(f *testing.F) {
	f.Add([]byte{0})
	f.Add([]byte{1, 42})
	f.Add([]byte{0x80, 1})
	f.Fuzz(func(t *testing.T, b []byte) {
		r := Reader(b)
		if n, ok := r.Num(); ok && !bytes.Equal(AppendNum(nil, n), b[:len(b)-len(r)]) {
			t.Fatal("noncanonical")
		}
		r = Reader(b)
		if v, ok := r.Bytes(16384); ok && (len(v) > 16384 || cap(v) != len(v) || !bytes.Equal(AppendBytes(nil, v), b[:len(b)-len(r)])) {
			t.Fatal("bytes")
		}
	})
}

func TestTextLayout(t *testing.T) {
	for _, n := range []int{1, 127, 128, 16383, 16384} {
		a := TextAppend{0x1234, 0x0102030405060708, 0x5678, bytes.Repeat([]byte("x"), n)}
		b, err := a.AppendTo(nil)
		if err != nil || hex.EncodeToString(b[:14]) != "0101341208070605040302017856" {
			t.Fatalf("prefix %x %v", b, err)
		}
		got, err := DecodeTextAppend(b)
		if err != nil || got.Block != a.Block || got.FromExclusive != a.FromExclusive || got.Span != a.Span || !bytes.Equal(got.Text, a.Text) {
			t.Fatalf("size %d: %v", n, err)
		}
	}
	a := TextAppend{math.MaxUint16, math.MaxUint64 - 1, 1, []byte("x")}
	b, err := a.AppendTo(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeTextAppend(b); err != nil {
		t.Fatal(err)
	}
	b[12] = 2
	if _, err := DecodeTextAppend(b); err != ErrFrame {
		t.Fatal("cursor overflow")
	}
}
func FuzzTextAppend(f *testing.F) {
	b, _ := (TextAppend{2, 120, 1, []byte("你好")}).AppendTo(nil)
	f.Add(b)
	f.Fuzz(func(t *testing.T, b []byte) {
		a, err := DecodeTextAppend(b)
		if err != nil {
			return
		}
		encoded, err := a.AppendTo(nil)
		if err != nil || !bytes.Equal(encoded, b) {
			t.Fatal("noncanonical frame")
		}
	})
}
