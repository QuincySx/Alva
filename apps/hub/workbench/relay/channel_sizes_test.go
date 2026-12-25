//go:build relaybrowser

package relay

import (
	"encoding/json/v2"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"strings"
	"testing"
)

func TestChannelSizes(t *testing.T) {
	var r renderStream
	s := workbench.Screen{Lines: make([]string, 48)}
	for i := range s.Lines {
		s.Lines[i] = strings.Repeat("abcd ", 30)
	}
	size := func(name string, f *renderFrame) {
		old, e := json.Marshal(r.encode(f))
		if e != nil {
			t.Fatal(e)
		}
		op, b := gridBytes(f, r.gzip)
		n := 0
		if !syncwire.WriteBody(syncwire.Frame, op, f.Seq, b, func(chunk []byte) bool { n += len(chunk); return true }) {
			t.Fatal("invalid")
		}
		if n >= len(old) {
			t.Errorf("%s grew to %d from %d", name, n, len(old))
		}
		t.Log(name, "old", len(old), "new", n)
	}
	full := r.next(s, false)
	size("cold", full)
	r.ack(1, true)
	size("gzip", full)
	s.Lines = append([]string(nil), s.Lines...)
	s.Lines[9] = "result: 42"
	size("row", r.next(s, false))
}
func BenchmarkChannelRow(b *testing.B) {
	var r renderStream
	s := workbench.Screen{Lines: make([]string, 48)}
	for i := range s.Lines {
		s.Lines[i] = strings.Repeat("abcd ", 30)
	}
	r.next(s, false)
	r.ack(1, true)
	s.Lines = append([]string(nil), s.Lines...)
	s.Lines[9] = "result: 42"
	f := r.next(s, false)
	b.Run("legacy", func(b *testing.B) {
		for b.Loop() {
			raw, err := json.Marshal(r.encode(f))
			if err != nil || len(raw) == 0 {
				b.Fatal(err)
			}
		}
	})
	b.Run("binary", func(b *testing.B) {
		for b.Loop() {
			op, data := gridBytes(f, true)
			if !syncwire.WriteBody(syncwire.Frame, op, f.Seq, data, func(p []byte) bool { return len(p) > 0 }) {
				b.Fatal("length")
			}
		}
	})
}
