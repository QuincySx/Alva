package guishare

import (
	"context"
	"hash/maphash"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/QuincySx/Alva/integration/engine"
)

type textSource struct {
	historyFixture
	text, line string
	reads      int
}

func (s *textSource) Detail(context.Context, string) (hub.Detail, error) {
	return hub.Detail{Session: hub.Session{ActiveLineID: s.line}}, nil
}
func (s *textSource) History(context.Context, string, uint64, int) ([]hub.HistoryEntry, error) {
	s.reads++
	return []hub.HistoryEntry{{Sequence: 7, Event: engine.Event{Kind: engine.Message, Text: s.text}}}, nil
}
func TestBodyBoundaries(t *testing.T) {
	s := &textSource{text: strings.Repeat("中文🦀", 2200)}
	var g syncwire.GUI
	v := viewer{service: s, seed: maphash.MakeSeed(), cursor: 7, send: func(m syncwire.GUI) bool {
		b, e := syncwire.EncodeGUI(m)
		if e != nil {
			t.Fatal(e)
		}
		g, e = syncwire.DecodeGUI(b)
		if e != nil {
			t.Fatal(e)
		}
		return true
	}}
	var c attachment
	ask := syncwire.Action{Type: "read_body", Seq: 7}
	if !v.readBody(t.Context(), &c, ask) || g.Body != "" || s.reads != 0 {
		t.Fatal("read unadvertised row")
	}
	rows, _ := s.History(t.Context(), "", 6, 1)
	f, _ := v.record(rows[0])
	v.send(syncwire.GUI{Type: "facts", Items: []syncwire.Fact{f}})
	if int(g.Items[0].Result.TotalBytes) != len(s.text) {
		t.Fatal("wrong byte count")
	}
	c.offer(7)
	body := strings.TrimSuffix(f.Text, "…")
	for len(body) < len(s.text) {
		ask.Offset = uint32(len(body))
		b, e := syncwire.EncodeAction(ask)
		if e != nil {
			t.Fatal(e)
		}
		a, e := syncwire.DecodeAction(b)
		if e != nil || a.Offset != ask.Offset {
			t.Fatal(e)
		}
		if !v.readBody(t.Context(), &c, a) || g.Body == "" || len(g.Body) > 8192 || !utf8.ValidString(g.Body) {
			t.Fatal("bad page")
		}
		body += g.Body
		if g.More != (len(body) < len(s.text)) {
			t.Fatal("wrong end")
		}
	}
	if body != s.text {
		t.Fatal("incorrect reconstruction")
	}
	s.line = "different"
	if v.readBody(t.Context(), &c, ask) {
		t.Fatal("crossed line")
	}
}
