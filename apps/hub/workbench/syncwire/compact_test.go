package syncwire

import (
	"encoding/hex"
	"math"
	"testing"
)

func TestCompactLayout(t *testing.T) {
	for _, tc := range []struct {
		msg GUI
		hex string
	}{
		{GUI{Type: "state"}, "011500"},
		{GUI{Type: "receipt", Seq: math.MaxUint32, OK: true}, "0116ffffffff01"},
		{GUI{Type: "facts", Items: []Fact{{Seq: 42, Kind: "message_delta", Text: "a"}, {Seq: 43, Kind: "message_delta", Text: "b"}, {Seq: 50, Kind: "completed"}}}, "011403822a000000000000000161020162863200000000000000"},
	} {
		b, e := EncodeGUI(tc.msg)
		if e != nil || hex.EncodeToString(b) != tc.hex {
			t.Fatalf("%x %v", b, e)
		}
		got, e := DecodeGUI(b)
		if e != nil {
			t.Fatal(e)
		}
		for i, f := range tc.msg.Items {
			if f != got.Items[i] {
				t.Fatal(got)
			}
		}
	}
	for i, op := range []string{"submit", "stop", "allow", "deny", "answer"} {
		b, e := EncodeAction(Action{Type: op, Seq: math.MaxUint32})
		if e != nil || b[1] != byte(0x25+i) {
			t.Fatal(op, e)
		}
		a, e := DecodeAction(b)
		if e != nil || a.Seq != math.MaxUint32 || a.Type != op {
			t.Fatal(a, e)
		}
		if _, e = EncodeAction(Action{Type: op, Seq: 1 << 32}); e == nil {
			t.Fatal("wrapped sequence")
		}
	}
}
func TestRejectInvalidSequences(t *testing.T) {
	for _, bad := range []string{
		"01140106", "01140286ffffffffffffffff06", "011402860100000000000000860200000000000000",
		"01150200", "01150800", "011520", "011506", "01160000000001", "0113000000000000000001",
	} {
		b, e := hex.DecodeString(bad)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = DecodeGUI(b); e == nil {
			t.Fatal(bad)
		}
	}
	if _, e := EncodeGUI(GUI{Type: "facts", Items: []Fact{{Kind: "completed", Seq: 1 << 60}, {Kind: "completed", Seq: 0}}}); e == nil {
		t.Fatal("accepted descending history")
	}
	if _, e := DecodeAction([]byte{1, 0x22, 1, 0, 0, 0, 0, 0, 0, 0, 0}); e == nil {
		t.Fatal("old action accepted")
	}
}

func TestSyncControlFrames(t *testing.T) {
	for _, v := range []GUI{{Type: "attached", Resumed: true, Seq: 1, OK: true}, {Type: "checkpoint", From: 128, Through: math.MaxUint64}} {
		b, err := EncodeGUI(v)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeGUI(b)
		if err != nil || got.Type != v.Type || got.Resumed != v.Resumed || got.Seq != v.Seq || got.OK != v.OK || got.From != v.From || got.Through != v.Through {
			t.Fatal(got, err)
		}
		for i := range b {
			if _, err := DecodeGUI(b[:i]); err == nil {
				t.Fatal(i)
			}
		}
	}
	for _, a := range []Action{{Type: "attach", Client: [16]byte{42}, Resume: true, After: math.MaxUint64, Hidden: true}, {Type: "visibility", Hidden: true}} {
		b, err := EncodeAction(a)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeAction(b)
		if err != nil || got.Client != a.Client || got.After != a.After || got.Hidden != a.Hidden || got.Resume != a.Resume {
			t.Fatal(got, err)
		}
		for i := range b {
			if _, err := DecodeAction(b[:i]); err == nil {
				t.Fatal(i)
			}
		}
	}
	b := AppendU64([]byte{Version, OpCheckpoint}, math.MaxUint64)
	if _, err := DecodeGUI(append(b, 1)); err == nil {
		t.Fatal("checkpoint overflow")
	}
	for _, g := range []GUI{
		{Type: "state", Kind: "permission", Questions: []Question{{Text: "wrong parent"}}},
		{Type: "state", Kind: "question", Questions: make([]Question, MaxQuestions+1)},
		{Type: "state", Kind: "question", Questions: []Question{{Options: make([]string, MaxOptions+1)}}},
	} {
		if _, err := EncodeGUI(g); err == nil {
			t.Fatal("unexpected children")
		}
	}
}
