package syncwire

import (
	"bytes"
	"testing"
)

func TestBodyFragments(t *testing.T) {
	for _, lane := range []Channel{Stream, Frame} {
		for _, n := range []int{1, 65531, 65532, 65536, MaxFragmentBody} {
			raw := bytes.Repeat([]byte{0, 255, '{', '}'}, n/4+1)[:n]
			var got []byte
			ok := WriteBody(lane, 3, 16384, raw, func(b []byte) bool {
				if len(b) > MaxFrameBytes || b[0] != Version || b[1]&^continuation != byte(lane)|3 {
					t.Fatal(len(b), b[:2])
				}
				r := Reader(b[2:])
				id, ok := r.Num()
				if !ok || id != 16384 || len(r) == 0 {
					t.Fatal(id)
				}
				got = append(got, r...)
				if (b[1]&continuation != 0) != (len(got) < n) {
					t.Fatal("fragment boundary")
				}
				return true
			})
			if !ok || !bytes.Equal(got, raw) {
				t.Fatal(lane, n)
			}
		}
	}
	calls := 0
	stop := func([]byte) bool { calls++; return false }
	if WriteBody(Data, 0, 1, []byte{1}, stop) || WriteBody(Stream, 32, 1, []byte{1}, stop) || WriteBody(Frame, 0, 0, []byte{1}, stop) || WriteBody(Frame, 0, 1, make([]byte, MaxFragmentBody+1), stop) || calls != 0 {
		t.Fatal("invalid header")
	}
	if WriteBody(Stream, 0, 1, make([]byte, 65536), stop) || calls != 1 {
		t.Fatal("write retried")
	}
}
