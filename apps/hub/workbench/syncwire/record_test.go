package syncwire

import (
	"math"
	"reflect"
	"testing"
)

func TestBusinessRecords(t *testing.T) {
	a := Identity{Turn: 1, Attempt: 1 << 60, Item: 2}
	call := Identity{Turn: 1, Attempt: 1 << 60, Item: 3}
	g := GUI{Type: "facts", Items: []Fact{
		{Seq: 1, Kind: "message_delta", ID: a, Text: "hello", Result: Result{Phase: "commentary"}},
		{Seq: 2, Kind: "message_delta", ID: a, Text: "!"},
		{Seq: 4, Kind: "tool_start", ID: call, Name: "search", Result: Result{Tool: "search", Effect: "read"}},
		{Seq: 5, Kind: "tool_end", ID: call, Name: "search", Result: Result{Failed: true, HasExit: true, Exit: -1, Child: 1, HasChanges: true, Added: 0, Removed: 2}},
		{Seq: 6, Kind: "message", ID: a, Text: "hello!", Result: Result{Phase: "final_answer", Truncated: true}},
		{Seq: 7, Kind: "completed", Result: Result{Outcome: "failed", HasUsage: true, Input: math.MaxUint64, Output: 1}},
	}}
	b, err := EncodeGUI(g)
	if err != nil || b[1] != OpRecords {
		t.Fatal(err)
	}
	got, err := DecodeGUI(b)
	if err != nil || !reflect.DeepEqual(got, g) {
		t.Fatal(got, err)
	}
	for i := range b {
		if _, err := DecodeGUI(b[:i]); err == nil {
			t.Fatal("accepted prefix", i)
		}
	}
	if _, err := EncodeGUI(GUI{Type: "facts", Items: []Fact{{Kind: "message", Result: Result{HasExit: true}}}}); err == nil {
		t.Fatal("unexpected result on text")
	}
}

func FuzzBusinessRecords(f *testing.F) {
	for _, g := range []GUI{
		{Type: "facts", Items: []Fact{{Kind: "message", ID: Identity{Turn: 1, Attempt: 2, Item: 3}, Seq: 1, Text: "hello", Result: Result{Phase: "final_answer"}}}},
		{Type: "facts", Items: []Fact{{Kind: "tool_end", Name: "read", Result: Result{Failed: true, HasExit: true, Exit: -1}}}},
		{Type: "body", Seq: 1, Offset: 4096, Body: "测试", More: true},
	} {
		b, err := EncodeGUI(g)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		g, err := DecodeGUI(b)
		if err != nil {
			return
		}
		raw, err := EncodeGUI(g)
		if err != nil {
			t.Fatalf("decoded invalid record: %v", err)
		}
		again, err := DecodeGUI(raw)
		if err != nil || !reflect.DeepEqual(g, again) {
			t.Fatal("lost business fields")
		}
	})
}

func BenchmarkBusinessRecords(b *testing.B) {
	g := GUI{Type: "facts"}
	for i := range 8 {
		g.Items = append(g.Items, Fact{Kind: "message_delta", Seq: uint64(1001 + i), ID: Identity{Turn: 1, Attempt: 2, Item: 3}, Text: "测试数据"})
	}
	raw, err := EncodeGUI(g)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("reused", func(b *testing.B) {
		buf := make([]byte, 0, len(raw))
		b.ReportAllocs()
		for b.Loop() {
			if _, err := EncodeGUIInto(buf, g); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(len(raw)), "bytes/frame")
	})
	b.Run("encode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := EncodeGUI(g); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(len(raw)), "bytes/frame")
	})
	b.Run("decode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := DecodeGUI(raw); err != nil {
				b.Fatal(err)
			}
		}
	})
}
