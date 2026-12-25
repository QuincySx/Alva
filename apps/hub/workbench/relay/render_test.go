package relay

import (
	"bytes"
	"compress/gzip"
	"encoding/json/v2"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"strings"
	"testing"
)

func TestRenderCreditResetAndGrid(t *testing.T) {
	var r renderStream
	s := workbench.Screen{Lines: []string{"a", "世界", "z", ""}, Runs: [][]workbench.Run{nil, {{Text: "世界", Width: 4, FG: 23}}, nil, nil}}
	if f := r.next(s, false); f.Base != 0 || f.Seq != 1 || len(f.Screen.Lines) != 4 {
		t.Fatal(f)
	}
	if f := r.next(s, false); f.Base != 0 {
		t.Fatal("legacy viewer received patch")
	}
	r.ack(2, false)
	if r.next(s, false) != nil {
		t.Fatal("unchanged screen sent")
	}
	s.Runs = [][]workbench.Run{nil, {{Text: "世界", Width: 4, FG: 44}}, nil, nil}
	if f := r.next(s, false); f.Base != 2 || len(f.Rows) != 1 || f.Rows[0].Index != 1 || f.Rows[0].Runs[0].FG != 44 {
		t.Fatal(f)
	}
	s.CursorX = 7
	if f := r.next(s, false); f.Base != 3 || len(f.Rows) != 0 || f.Screen.CursorX != 7 {
		t.Fatal(f)
	}
	s.Lines = []string{"a", "世界", "", ""}
	if f := r.next(s, false); len(f.Rows) != 1 || f.Rows[0].Line != "" || !r.blocked() {
		t.Fatal(f)
	}
	r.ack(100, true)
	if !r.blocked() {
		t.Fatal("future ack")
	}
	r.ack(5, true)
	if r.blocked() || r.next(s, true).Base != 0 {
		t.Fatal("resync")
	}
	s.Lines = append(s.Lines, "resized")
	if r.next(s, false).Base != 0 {
		t.Fatal("resize requires full frame")
	}
}
func TestRenderWireSavings(t *testing.T) {
	var r renderStream
	s := workbench.Screen{Lines: make([]string, 48)}
	for i := range s.Lines {
		s.Lines[i] = strings.Repeat("abcd ", 30)
	}
	full := r.next(s, false)
	raw, _ := json.Marshal(full)
	r.ack(1, true)
	zipped, _ := json.Marshal(r.encode(full))
	var box struct {
		Type string
		Data []byte
	}
	if err := json.Unmarshal(zipped, &box, json.MatchCaseInsensitiveNames(true)); err != nil || box.Type != "grid-gzip" {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(box.Data))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var got renderFrame
	if err := json.UnmarshalRead(z, &got); err != nil || len(got.Screen.Lines) != 48 || got.Screen.Lines[1] != s.Lines[1] {
		t.Fatal(err)
	}
	s.Lines = append([]string(nil), s.Lines...)
	s.Lines[9] = "result: 42"
	patch, _ := json.Marshal(r.encode(r.next(s, false)))
	t.Logf("48 rows: full %d bytes, independent gzip envelope %d, one row %d", len(raw), len(zipped), len(patch))
	if len(patch) >= len(raw)/4 || len(zipped) >= len(raw)/4 {
		t.Fatal("lost grid savings")
	}
}
