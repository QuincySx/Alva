package syncwire

import (
	"bytes"
	"encoding/json/v2"
	"math"
	"reflect"
	"testing"
)

func TestIntegerWidths(t *testing.T) {
	b := AppendI8(nil, -1)
	b = AppendI16(b, math.MinInt16)
	b = AppendI32(b, math.MinInt32)
	b = AppendI64(b, math.MinInt64)
	if len(b) != 15 || b[2] != 128 || b[6] != 128 || b[14] != 128 {
		t.Fatal(b)
	}
	r := Reader(b)
	x, a := r.I8()
	y, c := r.I16()
	z, d := r.I32()
	w, e := r.I64()
	if !a || !c || !d || !e || x != -1 || y != math.MinInt16 || z != math.MinInt32 || w != math.MinInt64 || len(r) != 0 {
		t.Fatal("fixed signed")
	}
	for _, v := range []int64{math.MinInt64, -65, -1, 0, 1, 63, 64, math.MaxInt64} {
		r := Reader(AppendSigned(nil, v))
		if n, ok := r.Signed(); !ok || n != v || len(r) != 0 {
			t.Fatal(v)
		}
	}
}
func TestGUIWire(t *testing.T) {
	for _, g := range []GUI{
		{Type: "ready", Scope: [16]byte{1}, Write: true},
		{Type: "attached", Unknown: true, Seq: 1},
		{Type: "ready", Write: true, Title: "你好", Target: "codex"},
		{Type: "facts", Items: []Fact{{Seq: 1, Kind: "message_delta", Text: "你好"}, {Seq: math.MaxUint64, Kind: "tool_start", Name: "shell"}}},
		{Type: "state", Running: true, Kind: "question", Handle: "h", Questions: []Question{{Text: "位置", Options: []string{"a", "b"}, Multiple: true, Other: true}}},
		{Type: "state", Kind: "permission", Detail: "file", Name: "write"},
		{Type: "receipt", Seq: 3, OK: true},
	} {
		b, e := EncodeGUI(g)
		if e != nil {
			t.Fatal(e)
		}
		v, e := DecodeGUI(b)
		if e != nil || !reflect.DeepEqual(v, g) {
			t.Fatal(g, v, e)
		}
		for i := range b {
			if _, e := DecodeGUI(b[:i]); e == nil {
				t.Fatal(i)
			}
		}
		if _, e := DecodeGUI(append(b, 0)); e == nil {
			t.Fatal("trailing bytes")
		}
	}
	b, e := EncodeGUI(GUI{Type: "facts", Items: []Fact{{Kind: "tool_end", Name: "read", Text: `{"private":"secret"}`}}})
	if e != nil || bytes.Contains(b, []byte("secret")) {
		t.Fatal("raw tool output leaked")
	}
	for _, a := range []Action{
		{Type: "submit", Seq: 1, Text: `{"user":"literal text"}`}, {Type: "stop", Seq: 2, Handle: "s"}, {Type: "allow", Seq: 3, Handle: "h"}, {Type: "deny", Seq: 4, Handle: "h"},
		{Type: "answer", Seq: 5, Handle: "h", Answers: []Answer{{Text: "其他", Options: []int{0, 7, 15}}}},
	} {
		b, e := EncodeAction(a)
		if e != nil {
			t.Fatal(e)
		}
		v, e := DecodeAction(b)
		if e != nil || !reflect.DeepEqual(a, v) {
			t.Fatal(a, v, e)
		}
		for i := range b {
			if _, e := DecodeAction(b[:i]); e == nil {
				t.Fatal(i)
			}
		}
	}
	if _, e := DecodeAction([]byte(`{"type":"allow","seq":1}`)); e == nil {
		t.Fatal("accepted JSON")
	}
}

// Compare identical fact batches and owned, decoded strings. No network or AEAD.
func BenchmarkGUIFacts(b *testing.B) {
	type oldFact struct {
		Seq  uint64 `json:"seq"`
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	type oldFrame struct {
		Type  string    `json:"type"`
		Items []oldFact `json:"items"`
	}
	g := GUI{Type: "facts"}
	j := oldFrame{Type: "facts"}
	for i := uint64(1001); i <= 1008; i++ {
		g.Items = append(g.Items, Fact{Seq: i, Kind: "message_delta", Text: "测试数据"})
		j.Items = append(j.Items, oldFact{i, "message_delta", "测试数据"})
	}
	raw, _ := EncodeGUI(g)
	old, _ := json.Marshal(j)
	b.Run("binary-encode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, e := EncodeGUI(g); e != nil {
				b.Fatal(e)
			}
		}
		b.ReportMetric(float64(len(raw)), "bytes/frame")
	})
	b.Run("json-encode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, e := json.Marshal(j); e != nil {
				b.Fatal(e)
			}
		}
		b.ReportMetric(float64(len(old)), "bytes/frame")
	})
	b.Run("binary-decode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, e := DecodeGUI(raw); e != nil {
				b.Fatal(e)
			}
		}
	})
	b.Run("json-decode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var v oldFrame
			if e := json.Unmarshal(old, &v); e != nil {
				b.Fatal(e)
			}
		}
	})
}
