//go:build !novt

package ghosttyvt

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func newTerminal(t *testing.T) *Terminal {
	t.Helper()
	v, err := New(32, 5)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(v.Close)
	return v
}

func snapshot(t *testing.T, v *Terminal, input string) Screen {
	t.Helper()
	if err := v.Feed([]byte(input)); err != nil {
		t.Fatal(err)
	}
	s, err := v.Screen()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWasmABI(t *testing.T) {
	v := newTerminal(t)
	lib, err := load()
	if err != nil || len(lib.code.ImportedFunctions()) != 0 || len(lib.code.ImportedMemories()) != 0 {
		t.Fatalf("expected a freestanding module: %v", err)
	}
	ptr := v.call("type_json")
	mem := v.mod.Memory()
	data, ok := mem.Read(ptr, mem.Size()-ptr)
	if !ok || ptr == 0 {
		t.Fatal("missing ABI descriptor")
	}
	data, _, _ = bytes.Cut(data, []byte{0})
	var meta struct {
		Version string `json:"library_version"`
		Types   map[string]struct{ Size int }
	}
	if err := json.Unmarshal(data, &meta); err != nil || meta.Version != "1.1.0" {
		t.Fatalf("unexpected ABI %q: %v", meta.Version, err)
	}
	for name, size := range map[string]int{
		"GhosttyCell": 8, "GhosttyStyle": 16, "GhosttyRenderStateColors": 784, "GhosttyRenderStateCursor": 20,
	} {
		if meta.Types[name].Size != size {
			t.Errorf("unexpected %s size %d", name, meta.Types[name].Size)
		}
	}
}

func TestFragmentedCellsAndAlternateScreen(t *testing.T) {
	v := newTerminal(t)
	snapshot(t, v, "previous\x1bc")
	for _, b := range []byte("\x1b[1;3;4;9;38;2;41;211;152;48;2;25;40;65mAB\x1b[0m中❤️Z") {
		if err := v.Feed([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	s := snapshot(t, v, "")
	runs := s.Runs[0]
	want := Run{Text: "AB", Width: 2, FG: 0x29d398, BG: 0x192841, Bold: true, Italic: true, Underline: true, Strike: true}
	if s.Renderer != "libghostty-vt" || len(runs) != 4 || runs[0] != want || runs[1].X != 2 || runs[1].Width != 2 ||
		runs[2].Text != "❤️" || runs[2].X != 4 || runs[2].Width != 2 || runs[3].X != 6 || s.CursorX != 7 || !s.CursorVisible {
		t.Fatalf("unexpected grid: %+v", s)
	}
	alt := snapshot(t, v, "\x1b[?1049h\x1b[2J\x1b[Halt\x1b[?25l\x1b[?1h\x1b[?2004h")
	if alt.Lines[0] != "alt" || alt.CursorVisible || !alt.ApplicationCursor || s.ApplicationCursor || !alt.BracketedPaste || s.BracketedPaste {
		t.Fatalf("alternate screen: %+v", alt)
	}
	restored := snapshot(t, v, "\x1b[?1049l\x1b[?25h\x1b[3;5Hok\x1b[?1l\x1b[?2004l")
	if restored.ApplicationCursor || restored.BracketedPaste {
		t.Fatal("failed to leave application cursor mode")
	}
	if restored.Lines[0] != "AB中❤️Z" || restored.Lines[2] != "    ok" || restored.CursorY != 2 || !restored.CursorVisible || s.Lines[2] != "" || s.Runs[0][0] != want {
		t.Fatalf("restored screen: %+v, previous: %+v", restored, s)
	}
}

func TestDisplayOnlyAndIsolation(t *testing.T) {
	a, b := newTerminal(t), newTerminal(t)
	s := snapshot(t, a, "safe\x1b]52;c;Zm9v\a\x1b]0;hidden\a\x1b[6n\x1b[8mprivate\x1b[0m")
	if s.Lines[0] != "safe" || len(s.Runs[0]) != 1 || s.Runs[0][0].Text != "safe" {
		t.Fatalf("leaked non-display content: %+v", s)
	}
	if err := a.Resize(1024, 512); err == nil {
		t.Fatal("accepted oversized grid")
	}
	if err := a.Resize(48, 8); err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, a, "\x1b[8;48H!"); len(s.Lines) != 8 || !strings.HasSuffix(s.Lines[7], "!") {
		t.Fatalf("resize failed: %+v", s)
	}
	a.Close()
	a.Close()
	if err := a.Feed([]byte("after close")); err == nil {
		t.Fatal("accepted input after close")
	}
	if s := snapshot(t, b, "other"); s.Lines[0] != "other" || len(s.Lines) != 5 {
		t.Fatalf("shared state: %+v", s)
	}
}
