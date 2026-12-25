package guishare

import (
	"bytes"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/QuincySx/Alva/integration/engine"
	"hash/maphash"
	"testing"
)

func TestProjectIdentityAndResult(t *testing.T) {
	v := viewer{seed: maphash.MakeSeed()}
	code := 0
	row := hub.HistoryEntry{Sequence: 1, TurnID: "private-turn", AttemptID: "private-attempt", Event: engine.Event{
		ID: "private-call", Kind: engine.ToolStart, Name: "shell", Text: "private-output", Input: []byte(`{"key":"private-token"}`),
		Display: &engine.ToolDisplay{Kind: engine.ToolCommand, Command: "private-command", Path: "private-path"},
	}}
	first, _ := v.record(row)
	row.Sequence++
	row.Event.Kind = engine.ToolEnd
	row.Event.Display.ExitCode = &code
	last, _ := v.record(row)
	if first.ID != last.ID || last.ID.Item == 0 || !last.Result.HasExit || last.Result.Exit != 0 {
		t.Fatal(last)
	}
	row.AttemptID = "other"
	again, _ := v.record(row)
	if again.ID == first.ID {
		t.Fatal("attempt collision")
	}
	b, err := syncwire.EncodeGUI(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{first, last}})
	if err != nil || bytes.Contains(b, []byte("private")) {
		t.Fatal("leaked raw fields", err)
	}
}

func TestCoalesceAdjacentText(t *testing.T) {
	f := syncwire.Fact{Kind: "message_delta", Text: "你", Seq: 1, ID: syncwire.Identity{Item: 42}}
	page := appendRecord(nil, f)
	f.Seq++
	f.Text = "好"
	page = appendRecord(page, f)
	if len(page) != 1 || page[0].Seq != 2 || page[0].Text != "你好" {
		t.Fatal(page)
	}
	f.Seq++
	f.ID.Item++
	page = appendRecord(page, f)
	f.Seq++
	f.Result.Phase = "final_answer"
	page = appendRecord(page, f)
	f.Seq += 2
	page = appendRecord(page, f)
	if len(page) != 4 {
		t.Fatal(page)
	}
}

func TestDeltaWireBudget(t *testing.T) {
	var raw, merged []syncwire.Fact
	for i := range 8 {
		f := syncwire.Fact{Kind: "message_delta", Text: "测试数据", Seq: uint64(i) + 1001, ID: syncwire.Identity{Turn: 1, Attempt: 2, Item: 3}}
		raw = append(raw, f)
		merged = appendRecord(merged, f)
	}
	size := func(f []syncwire.Fact) int {
		data, err := syncwire.EncodeGUI(syncwire.GUI{Type: "facts", Items: f})
		if err != nil {
			t.Fatal(err)
		}
		return len(data)
	}
	before, after := size(raw), size(merged)
	if after >= before || merged[0].Seq != raw[7].Seq {
		t.Fatal(before, after)
	}
	t.Logf("8 adjacent 12-byte deltas, one facts frame: %d -> %d bytes", before, after)
}
