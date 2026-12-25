package syncwire

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func sample() []Message {
	return []Message{
		{Op: OpAppendText, Text: TextAppend{2, 120, 1, []byte("你好")}},
		{Op: OpToolPatch, Tool: ToolPatch{Block: 3, Mask: HasProgress}},
		{Op: OpToolPatch, Tool: ToolPatch{Block: 3, Mask: HasLabel}},
		{Op: OpToolPatch, Tool: ToolPatch{3, HasProgress | HasLabel, 100, []byte("ok")}},
	}
}

func TestBatch(t *testing.T) {
	m := sample()
	b, err := AppendMessages(nil, m)
	if err != nil || hex.EncodeToString(b) != "01ff040102007800000000000000010006e4bda0e5a5bd020300010002030002000203000364026f6b" {
		t.Fatalf("%x %v", b, err)
	}
	var tmp [MaxMessages]Message
	got, err := DecodeMessages(b, tmp[:])
	if err != nil || len(got) != 4 || got[1].Tool.Mask != HasProgress || got[2].Tool.Mask != HasLabel || string(got[3].Tool.Label) != "ok" {
		t.Fatal(got, err)
	}
	for i := range b {
		if got, e := DecodeMessages(b[:i], tmp[:]); e == nil || got != nil {
			t.Fatal(i)
		}
	}
	if _, err := DecodeMessages(b, tmp[:1:1]); err != ErrScratch {
		t.Fatal(err)
	}
	one, _ := m[0].Text.AppendTo(nil)
	single, _ := AppendMessages(nil, m[:1])
	if !bytes.Equal(one, single) {
		t.Fatal("single layout changed")
	}
	for _, bad := range [][]byte{{1, 255, 1}, {1, 255, 2, 255, 2}, {1, 2, 3, 0, 0}, {1, 2, 3, 0, 4}, {1, 2, 3, 0, 1, 101}, {1, 2, 3, 0, 2, 1, 255}, append(b, 0), make([]byte, MaxFrameBytes+1)} {
		if got, e := DecodeMessages(bad, tmp[:]); e == nil || got != nil {
			t.Fatalf("accepted invalid batch, length %d", len(bad))
		}
	}
	m[0].Text.Text = make([]byte, MaxTextBytes)
	if _, err := AppendMessages(nil, []Message{m[0], m[0], m[0], m[0]}); err != ErrFrame {
		t.Fatal(err)
	}
}

func FuzzMessages(f *testing.F) {
	b, _ := AppendMessages(nil, sample())
	f.Add(b)
	f.Add([]byte{1, 2, 1, 0, 1, 0})
	f.Fuzz(func(t *testing.T, frame []byte) {
		var tmp [MaxMessages]Message
		got, err := DecodeMessages(frame, tmp[:])
		if err != nil {
			return
		}
		b, e := AppendMessages(nil, got)
		if e != nil || !bytes.Equal(frame, b) {
			t.Fatal("round trip")
		}
	})
}

func BenchmarkWire(b *testing.B) {
	for _, n := range []int{1, 4} {
		m := sample()[:n]
		buf, _ := AppendMessages(nil, m)
		name := "single"
		if n == 4 {
			name = "mixed4"
		}
		b.Run(name+"/encode", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(buf)))
			for b.Loop() {
				if _, e := AppendMessages(buf[:0], m); e != nil {
					b.Fatal(e)
				}
			}
		})
		b.Run(name+"/decode", func(b *testing.B) {
			var tmp [MaxMessages]Message
			b.ReportAllocs()
			b.SetBytes(int64(len(buf)))
			for b.Loop() {
				if _, e := DecodeMessages(buf, tmp[:]); e != nil {
					b.Fatal(e)
				}
			}
		})
	}
}

func TestNestedGroups(t *testing.T) {
	group := func(m []Message) Message { return Message{Op: OpGroup, Children: m} }
	nodes := []Message{sample()[0], group([]Message{sample()[1], group(sample())}), sample()[3]}
	b, err := AppendMessages(nil, nodes)
	if err != nil {
		t.Fatal(err)
	}
	var scratch [MaxMessages]Message
	got, err := DecodeMessages(b, scratch[:])
	if err != nil || len(got) != 3 || len(got[1].Children) != 2 || len(got[1].Children[1].Children) != 4 || string(got[2].Tool.Label) != "ok" {
		t.Fatal(got, err)
	}
	again, err := AppendMessages(nil, got)
	if err != nil || !bytes.Equal(again, b) {
		t.Fatal("roundtrip")
	}
	for i := range b {
		if got, e := DecodeMessages(b[:i], scratch[:]); e == nil || got != nil {
			t.Fatal(i)
		}
	}
	if _, e := DecodeMessages(b, scratch[:8:8]); e != ErrScratch {
		t.Fatal(e)
	}
	for _, bad := range [][]byte{{1, 3, 0}, {1, 3, 1, OpAllow}, {1, 3, 1, OpBatch, 2}, {1, 3, 64}} {
		if got, e := DecodeMessages(bad, scratch[:]); e == nil || got != nil {
			t.Fatal(bad)
		}
	}
	deep := sample()
	for range MaxGroupDepth {
		deep = []Message{group(deep)}
	}
	b, err = AppendMessages(nil, deep)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = DecodeMessages(append([]byte{1, 3, 1}, b[1:]...), scratch[:]); err != ErrFrame {
		t.Fatal("depth", err)
	}
	if _, err = AppendMessages(nil, []Message{group(deep)}); err != ErrFrame {
		t.Fatal(err)
	}
	cycle := []Message{{Op: OpGroup}}
	cycle[0].Children = cycle
	if _, err = AppendMessages(nil, cycle); err != ErrFrame {
		t.Fatal(err)
	}
}
