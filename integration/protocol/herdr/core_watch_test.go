package herdr

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type coreTestVT struct {
	grids  [][2]int
	data   []byte
	closes int
}

func (v *coreTestVT) open(cols, rows int) (vtScreen, error) {
	return v, v.Resize(cols, rows)
}
func (v *coreTestVT) Resize(cols, rows int) error {
	v.grids = append(v.grids, [2]int{cols, rows})
	v.data = nil
	return nil
}
func (v *coreTestVT) Feed(b []byte) error     { v.data = append(v.data, b...); return nil }
func (v *coreTestVT) Screen() (Screen, error) { return Screen{Lines: []string{string(v.data)}}, nil }
func (v *coreTestVT) Close()                  { v.closes++ }

func coreObserveReply(record string) string {
	hello := strings.Replace(coreHello(true), `"methods":`, `"features":["resize_notifications"],"methods":`, 1)
	return hello + coreFrame(0, 0, coreLine(3, coreRecord)) + coreFrame(0, 0, coreLine(4, `{"channel":8,"resize_notifications":true,"terminal":`+record+`}`))
}

func coreSize(cols, rows uint16) string {
	var b [4]byte
	binary.LittleEndian.PutUint16(b[:], cols)
	binary.LittleEndian.PutUint16(b[2:], rows)
	return coreFrame(8, 3, string(b[:]))
}

func TestCoreStreamReadOnlySplitPaintAndResize(t *testing.T) {
	term := listedCore(t)
	synctest.Test(t, func(t *testing.T) {
		var v coreTestVT
		var sent bytes.Buffer
		first := "\x1b[31m测"
		wire := coreObserveReply(coreRecord) + coreSize(91, 22) + coreFrame(8, 0, "before") + coreSize(132, 43)
		parts := []string{first[:6], first[6:], "试", "\x1b[?90", "01h", "\x1b[6n"}
		for _, piece := range parts {
			wire += coreFrame(8, 0, piece)
		}
		wire += coreFrame(8, 2, `{"reason":"holder_lost"}`) + coreFrame(8, 0, "replacement")
		var seen []string
		err := coreWatchStream(t.Context(), coreRunner(t, wire, &sent), term, func(s Screen) { seen = append(seen, s.Lines...) }, v.open)
		if !errors.Is(err, errCoreChanged) || !slices.Equal(seen, []string{strings.Join(parts, "")}) || v.closes != 1 || !slices.Equal(v.grids, [][2]int{{91, 22}, {132, 43}}) {
			t.Fatalf("watch: %v seen=%q vt=%+v", err, seen, v)
		}
		if !strings.Contains(sent.String(), `"observe":true`) || !strings.Contains(sent.String(), `"resize_notifications":true`) || !strings.Contains(sent.String(), `"history":0`) {
			t.Fatalf("observer did not opt into read-only resize: %q", sent.String())
		}
		// After the final request the observer can only grant credit for consumed DATA.
		if _, err := sent.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			h := sent.Next(9)
			if len(h) != 9 || binary.LittleEndian.Uint32(h) != 0 || h[4] != 0 {
				t.Fatalf("invalid RPC header %x", h)
			}
			sent.Next(int(binary.LittleEndian.Uint32(h[5:])))
		}
		for _, piece := range append([]string{"before"}, parts...) {
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], uint32(len(piece)))
			if got := string(sent.Next(13)); got != coreFrame(8, 1, string(b[:])) {
				t.Fatalf("bad observer credit %x", got)
			}
		}
		if sent.Len() != 0 {
			t.Fatalf("unexpected observer writes %x", sent.Bytes())
		}
	})
}

func TestCoreStreamRejectInvalidTargetOrPacket(t *testing.T) {
	term := listedCore(t)
	header := coreObserveReply(coreRecord)
	for _, tc := range []struct {
		name, wire string
		want       error
	}{
		{"changed", coreObserveReply(strings.Replace(coreRecord, "739", "740", 1)), errCoreChanged},
		{"bad channel", header + coreFrame(9, 3, "abcd"), errCoreReply},
		{"no geometry", header + coreFrame(8, 0, "paint"), errCoreReply},
		{"bad dimensions", header + coreSize(65535, 65535), errCoreReply},
		{"truncated", header + coreSize(91, 22) + coreFrame(8, 0, "abcd")[:10], io.ErrUnexpectedEOF},
		{"resize declined", strings.Replace(header, `"resize_notifications":true`, `"resize_notifications":false`, 1), errCoreUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v coreTestVT
			err := coreWatchStream(t.Context(), coreRunner(t, tc.wire, new(bytes.Buffer)), term, func(Screen) { t.Fatal("invalid stream displayed") }, v.open)
			if !errors.Is(err, tc.want) || len(v.data) > 0 || v.closes != len(v.grids) {
				t.Fatalf("err=%v vt=%+v", err, v)
			}
		})
	}
}

func TestCoreStreamCancelWhileIdle(t *testing.T) {
	term := listedCore(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var sent bytes.Buffer
		run := func(ctx context.Context, _ []string, use func(io.Reader, io.Writer) error) error {
			start := coreObserveReply(coreRecord) + coreSize(100, 30) + coreFrame(8, 0, "idle")
			r, w := io.Pipe()
			defer r.Close()
			defer w.Close()
			return use(io.MultiReader(strings.NewReader(start), r), &sent)
		}
		var v coreTestVT
		err := coreWatchStream(ctx, run, term, func(s Screen) {
			if s.Lines[0] != "idle" {
				t.Fatal(s)
			}
			time.Sleep(time.Minute)
			cancel()
		}, v.open)
		if !errors.Is(err, context.Canceled) || v.closes != 1 || !strings.HasSuffix(sent.String(), coreFrame(8, 2, "")) {
			t.Fatalf("cancel: %v closed=%d sent=%x", err, v.closes, sent.Bytes())
		}
	})
}

func TestCoreWatchTextFallback(t *testing.T) {
	term := listedCore(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var sent bytes.Buffer
	attempts := 0
	run := func(ctx context.Context, _ []string, use func(io.Reader, io.Writer) error) error {
		attempts++
		if vtEnabled() && attempts == 1 {
			return use(strings.NewReader(coreHello(true)), &sent)
		}
		reply := coreHello(false) + coreLine(3, coreRecord) + coreLine(4, `{"text":"fallback"}`) + coreLine(5, coreRecord)
		return use(strings.NewReader(reply), &sent)
	}
	err := coreWatch(ctx, run, term, func(s Screen) {
		if s.Lines[0] != "fallback" {
			t.Fatal(s)
		}
		cancel()
	})
	if !errors.Is(err, context.Canceled) || strings.Contains(sent.String(), `"terminal.attach"`) || attempts > 2 {
		t.Fatalf("fallback: %v, %q", err, sent.String())
	}
}

// Exercise the same VT implementation as the desktop and terminal views. The
// IPC fixture splits both an SGR escape and a UTF-8 cell across DATA records.
func TestCoreWatchVT(t *testing.T) {
	if !vtEnabled() {
		t.Skip("novt build")
	}
	term := listedCore(t)
	wire := coreObserveReply(coreRecord) + coreSize(32, 4)
	paint := "\x18\x1b[?1049h\x1b[2J\x1b[H\x1b[36m测试\x1b[0m\x1b[2;3HOK\x1b[?25h\x1b[?9001l"
	for i := 0; i < len(paint); i++ {
		wire += coreFrame(8, 0, paint[i:i+1])
	}
	wire += coreFrame(8, 2, `{"reason":"exited"}`)
	var s Screen
	err := coreWatch(t.Context(), coreRunner(t, wire, new(bytes.Buffer)), term, func(screen Screen) { s = screen })
	if !errors.Is(err, errCoreChanged) || s.Renderer != "libghostty-vt" || len(s.Lines) != 4 || s.Lines[0] != "测试" || s.Lines[1] != "  OK" || !s.CursorVisible || s.CursorX != 4 || s.CursorY != 1 {
		t.Fatalf("paint: %+v err: %v", s, err)
	}
	if len(s.Runs) == 0 || len(s.Runs[0]) == 0 || s.Runs[0][0].Width != 2 || s.Runs[0][0].FG < 0 {
		t.Fatalf("color/width: %+v", s.Runs)
	}
}

func TestVTObserverPreservesPackets(t *testing.T) {
	term := listedCore(t)
	var sent bytes.Buffer
	data := "\x1b[31m终"
	wire := coreObserveReply(coreRecord) + coreSize(80, 24) + coreFrame(8, 0, data[:6]) + coreFrame(8, 0, data[6:]) + coreSize(99, 36) + coreFrame(8, 0, "after") + coreFrame(8, 2, "")
	c := &Client{core: true, run: coreRunner(t, wire, &sent)}
	var events []VTEvent
	err := c.WatchVT(t.Context(), term, func(e VTEvent) error { events = append(events, e); return nil })
	if !errors.Is(err, errCoreChanged) || len(events) != 5 || events[0].Cols != 80 || events[0].Rows != 24 || string(events[1].Data)+string(events[2].Data) != data || events[3].Cols != 99 || events[3].Rows != 36 || string(events[4].Data) != "after" {
		t.Fatal(events, err)
	}
}
