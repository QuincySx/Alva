package projectfiles

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestInotifyRecords(t *testing.T) {
	event := func(wd, mask, n uint32, name string) []byte {
		p := make([]byte, 16)
		binary.NativeEndian.PutUint32(p, wd)
		binary.NativeEndian.PutUint32(p[4:], mask)
		binary.NativeEndian.PutUint32(p[12:], n)
		return append(p, name...)
	}
	root := event(1, 0, 4, "a\x00\x00\x00")
	wd, _, name, rest, err := nextInotifyEvent(root)
	if err != nil || wd != 1 || string(name) != "a" || len(rest) != 0 {
		t.Fatal(wd, name, rest, err)
	}
	dirty := map[string]bool{}
	parse := func(p []byte) error { return collectInotify(p, map[int]string{1: ".", 2: "sub"}, dirty, 1, 2) }
	p := append(event(99, 2, 0, ""), root...)
	if err := parse(append(p, event(2, 0, 0, "")...)); err != nil || len(dirty) != 2 || !dirty["."] || !dirty["sub"] {
		t.Fatal(dirty, err)
	}
	for _, bad := range [][]byte{root[:15], root[:19], event(1, 0, math.MaxUint32, ""), event(math.MaxUint32, 1, 0, ""), event(1, 2, 0, ""), append(root, 1)} {
		if parse(bad) != ErrChanged {
			t.Fatalf("accepted %x", bad)
		}
	}
}
