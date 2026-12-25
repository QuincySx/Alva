package relay

import (
	"bytes"
	"compress/gzip"
	"encoding/json/v2"
	"slices"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

// One stream per viewer. Keep the last sent grid, not a queue of diffs.
// Acknowledgements are cumulative and cover frames actually painted.
type renderStream struct {
	seq, painted uint64
	previous     workbench.Screen
	gzip         bool
}
type renderRow struct {
	Index int
	Line  string
	Runs  []workbench.Run
}
type renderFrame struct {
	Type   string           `json:"type"`
	Seq    uint64           `json:"seq"`
	Base   uint64           `json:"base,omitempty"`
	Screen workbench.Screen `json:"screen"`
	Rows   []renderRow      `json:"rows,omitempty"`
}

func (r *renderStream) ack(seq uint64, compressed bool) {
	if seq > r.painted && seq <= r.seq {
		r.painted = seq
		r.gzip = compressed
	}
}
func (r *renderStream) blocked() bool { return r.painted != 0 && r.seq-r.painted >= 3 }
func rowRuns(s workbench.Screen, i int) []workbench.Run {
	if i < len(s.Runs) {
		return s.Runs[i]
	}
	return nil
}

func (r *renderStream) next(s workbench.Screen, reset bool) *renderFrame {
	f := &renderFrame{Type: "screen", Seq: r.seq + 1, Screen: s}
	old := r.previous
	// Legacy viewers never acknowledge and always get full snapshots.
	if !reset && r.painted != 0 && len(s.Lines) == len(old.Lines) && len(s.Runs) == len(old.Runs) && old.Renderer == s.Renderer {
		for i, line := range s.Lines {
			runs := rowRuns(s, i)
			if line != old.Lines[i] || !slices.Equal(runs, rowRuns(old, i)) {
				f.Rows = append(f.Rows, renderRow{i, line, runs})
			}
		}
		if len(f.Rows) == 0 && s.CursorVisible == old.CursorVisible && s.CursorX == old.CursorX && s.CursorY == old.CursorY && s.ApplicationCursor == old.ApplicationCursor && s.BracketedPaste == old.BracketedPaste {
			return nil
		}
		if 4*len(f.Rows) < 3*len(s.Lines) {
			f.Base = r.seq
			f.Screen.Lines, f.Screen.Runs = nil, nil
		} else {
			f.Rows = nil
		}
	}
	r.previous = s
	r.seq = f.Seq
	return f
}

// Compress individual large messages before the existing encrypted envelope.
// Never share a compression dictionary with keyboard, files or another frame.
func (r *renderStream) encode(f *renderFrame) any {
	if !r.gzip {
		return f
	}
	raw, err := json.Marshal(f)
	if err != nil || len(raw) < 2048 || len(raw) > 2<<20 {
		return f
	}
	var buf bytes.Buffer
	z, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	_, _ = z.Write(raw)
	_ = z.Close()
	if buf.Len()*4/3+64 >= len(raw) {
		return f
	}
	return struct {
		Type string `json:"type"`
		Data []byte `json:"data"`
	}{"grid-gzip", buf.Bytes()}
}
