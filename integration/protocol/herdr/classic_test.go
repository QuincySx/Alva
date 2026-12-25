package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

var classicFixture = Terminal{ID: "w1:p2", Identity: "term_345abc"}

func TestClassicStableTargetAndUntrustedMetadata(t *testing.T) {
	c := &Client{run: func(ctx context.Context, args []string, use func(io.Reader, io.Writer) error) error {
		if !slices.Equal(args, []string{"api", "snapshot"}) {
			t.Fatal(args)
		}
		return use(strings.NewReader(`{"result":{"snapshot":{"workspaces":[{"workspace_id":"w1","label":"工作区"}],"panes":[{"workspace_id":"w1","pane_id":"w1:p2","terminal_id":"term_345abc","cwd":"/tmp/hello\u001b\u0007","agent_status":"working"}]}}}`), io.Discard)
	}}
	list, err := c.List(t.Context())
	if err != nil || len(list) != 1 || list[0].Title != "工作区 · hello" || list[0].Identity != classicFixture.Identity || list[0].ID != classicFixture.ID {
		t.Fatal(list, err)
	}
	if err := c.Watch(t.Context(), Terminal{ID: "w1:p2"}, func(Screen) {}); err == nil {
		t.Fatal("reusable pane id accepted")
	}
}

func fixtureFrame(seq uint64, paint string) frame {
	return frame{Type: "terminal.frame", Full: seq == 1, Seq: seq, Encoding: "ansi", Width: 12, Height: 3, Bytes: []byte(paint)}
}

func streamFixture(t *testing.T, mode string, input *bytes.Buffer, events ...frame) *Client {
	t.Helper()
	var script bytes.Buffer
	for _, e := range events {
		if err := json.NewEncoder(&script).Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	return &Client{run: func(ctx context.Context, args []string, use func(io.Reader, io.Writer) error) error {
		if slices.Equal(args, []string{"api", "snapshot"}) {
			return use(strings.NewReader(`{"result":{"snapshot":{"layouts":[{"panes":[{"pane_id":"w1:p2","rect":{"width":13,"height":3}}]}],"panes":[{"pane_id":"w1:p2","terminal_id":"term_345abc","scroll":{"viewport_rows":3}}]}}}`), io.Discard)
		}
		if !slices.Equal(args, []string{"terminal", "session", mode, "term_345abc", "--cols", "12", "--rows", "3"}) {
			t.Fatalf("unexpected command: %q", args)
		}
		return use(&script, input)
	}}
}

func TestClassicObserveDifferentialPaint(t *testing.T) {
	var writes bytes.Buffer
	full := fixtureFrame(1, "\x1b[?2026h\x1b[?25l\x1b]8;;\x1b\\\x1b[2J\x1b[1;1H\x1b[0;39;49m中A文\x1b[2;1Htest\x1b[?2026l")
	change := fixtureFrame(2, "\x1b]52;c;private\a\x1b[1;3HB\x1b[2;3H\x1b[K\x1b[?25h")
	c := streamFixture(t, "observe", &writes, full, change, fixtureFrame(4, "corrupt"))
	var screens []Screen
	err := c.Watch(t.Context(), classicFixture, func(s Screen) { screens = append(screens, s) })
	if !errors.Is(err, errFrame) || writes.Len() != 0 || len(screens) != 2 {
		t.Fatal(err, writes.Len(), screens)
	}
	a, b := screens[0], screens[1]
	if a.CursorVisible || !slices.Equal(a.Lines, []string{"中A文", "test", ""}) || !slices.Equal(b.Lines, []string{"中B文", "te", ""}) || !b.CursorVisible || b.CursorX != 2 || b.CursorY != 1 {
		t.Fatal(a, b)
	}
}

func TestClassicRefusesMalformedOrExcessiveFrame(t *testing.T) {
	for _, f := range []frame{fixtureFrame(2, "stale"), fixtureFrame(1, "\x1b[5;1H"), fixtureFrame(1, "\x1b]8;;"), fixtureFrame(1, "\x1b[9"), fixtureFrame(1, "\xff"), {Type: "terminal.frame", Encoding: "ansi", Width: 1 << 25, Height: 100, Full: true, Bytes: []byte("x")}} {
		if _, err := new(repaint).apply(f); err == nil {
			t.Fatal("invalid paint accepted", f)
		}
	}
}

func TestClassicControlRefusesBusyTerminal(t *testing.T) {
	var writes bytes.Buffer
	in := make(chan []byte, 1)
	in <- []byte("must not send")
	c := streamFixture(t, "control", &writes, frame{Type: "terminal.closed", Reason: "busy"})
	if c.Control(t.Context(), classicFixture, in, func() { t.Error("busy terminal granted control") }) == nil || writes.Len() != 0 || len(in) != 1 {
		t.Fatal("control did not wait for the first full frame")
	}
}

// Exercise both halves of the same live stream. The fixture accepts exactly
// one control connection, and can disconnect without acknowledging release.
func TestClassicContinuousControl(t *testing.T) {
	for _, ack := range []bool{true, false} {
		var writes bytes.Buffer
		c := streamFixture(t, "control", &writes)
		stream := c.run
		grants := 0
		ordered := []string{"中", "a", "\x7f", "\t", "\x1b[A", "\r", "\x03"}
		input := make(chan []byte, len(ordered))
		for _, data := range ordered {
			input <- []byte(data)
		}
		close(input)
		c.run = func(ctx context.Context, args []string, use func(io.Reader, io.Writer) error) error {
			if args[0] == "api" {
				return stream(ctx, args, use)
			}
			grants++
			if grants > 1 || !slices.Equal(args, []string{"terminal", "session", "control", "term_345abc", "--cols", "12", "--rows", "3"}) {
				t.Fatal("unexpected control request", args)
			}
			r, remote := io.Pipe()
			requests, w := io.Pipe()
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer remote.Close()
				defer requests.Close()
				enc, dec := json.NewEncoder(remote), json.NewDecoder(requests)
				if err := enc.Encode(fixtureFrame(1, "shell")); err != nil {
					return
				}
				for i, want := range ordered {
					var got frame
					if err := dec.Decode(&got); err != nil || got.Type != "terminal.input" || string(got.Bytes) != want {
						t.Errorf("event %d = %q, expected %q (%v)", i, got.Bytes, want, err)
						return
					}
					if err := enc.Encode(fixtureFrame(uint64(i+2), "echo")); err != nil {
						return
					}
				}
				var release frame
				if err := dec.Decode(&release); err != nil || release.Type != "terminal.release" {
					t.Error("no release", release, err)
					return
				}
				if ack {
					_ = enc.Encode(frame{Type: "terminal.closed", Reason: "detached"})
				}
			}()
			err := use(r, w)
			r.Close()
			w.Close()
			<-done
			return err
		}
		ready := 0
		err := c.Control(t.Context(), classicFixture, input, func() {
			ready++
			if len(input) != len(ordered) {
				t.Error("accepted keys before the first grant")
			}
		})
		if grants != 1 || ready != 1 || (err == nil) != ack {
			t.Fatalf("ack=%v connections=%d ready=%d error=%v", ack, grants, ready, err)
		}
	}
}

func TestInputAndSSHScope(t *testing.T) {
	c := &Client{run: func(context.Context, []string, func(io.Reader, io.Writer) error) error {
		t.Fatal("unexpected execution")
		return nil
	}}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if c.Control(t.Context(), classicFixture, nil, nil) == nil || !errors.Is(c.Control(cancelled, classicFixture, make(chan []byte), nil), context.Canceled) {
		t.Fatal("accepted an absent or revoked input stream")
	}
	for _, h := range []string{"-O", "-V", "user@", "a@@b", " user", "host\n", "host -p 42", "abc;echo", "user@-flag", "user@abc:22"} {
		if _, err := New("hc", h); err == nil {
			t.Errorf("accepted host %q", h)
		}
	}
	if _, err := New("other", ""); err == nil {
		t.Fatal("accepted arbitrary executable")
	}
	for _, h := range []string{"local-01", "dev@studio", "dev@::1", "10.0.0.2"} {
		args, err := sshArgs(h, "hc", []string{"connect"})
		if err != nil || !slices.Equal(args[len(args)-4:], []string{"--", h, "hc", "connect"}) || !slices.Contains(args, "-oStrictHostKeyChecking=yes") || !slices.Contains(args, "-oBatchMode=yes") {
			t.Error(h, args, err)
		}
	}
	if _, err := sshArgs("dev", "herdr", []string{"terminal", "session", "control", "term_abc;more"}); err == nil {
		t.Fatal("unsafe remote argument")
	}
}

func TestClassicEmojiCellPositions(t *testing.T) {
	for _, glyph := range []string{"❤️", "🏳️‍🌈", "🇨🇳", "👩‍💻"} {
		frame, err := new(repaint).apply(fixtureFrame(1, "\x1b[1;1H"+glyph+"\x1b[1;3HX"))
		if err != nil || frame.Lines[0] != glyph+"X" {
			t.Errorf("unexpected paint %q %v", frame.Lines, err)
		}
	}
}

func TestClassicControlRequiresCurrentSizeAndIdentity(t *testing.T) {
	var snap classicSnapshot
	if err := json.Unmarshal([]byte(`{"layouts":[{"panes":[{"pane_id":"w1:p2","rect":{"width":83,"height":26}}]}],"panes":[{"pane_id":"w1:p2","terminal_id":"term_345abc","scroll":{"viewport_rows":40}}]}`), &snap); err != nil {
		t.Fatal(err)
	}
	if _, err := snap.streamArgs(classicFixture, "control"); err == nil {
		t.Fatal("layout and actual viewport disagree")
	}
	snap.Panes[0].Scroll.Rows = 24
	args, err := snap.streamArgs(classicFixture, "control")
	if err != nil || !slices.Equal(args, []string{"terminal", "session", "control", "term_345abc", "--cols", "80", "--rows", "24"}) {
		t.Fatal(args, err)
	}
	if _, err := sshArgs("dev@studio", "herdr", args); err != nil {
		t.Fatal(err)
	}
	snap.Panes[0].Target = "term_replaced"
	if _, err := snap.streamArgs(classicFixture, "control"); err == nil {
		t.Fatal("reused pane accepted")
	}
}

func TestClassicWriterCancelsStalledTransport(t *testing.T) {
	for _, empty := range []bool{false, true} {
		ctx, cancel := context.WithCancelCause(t.Context())
		r, w := io.Pipe()
		stop := context.AfterFunc(ctx, func() { r.Close() })
		input := make(chan []byte, 2)
		if !empty {
			input <- []byte("x")
			input <- []byte("\r")
		}
		close(input)
		err := writeClassic(ctx, cancel, w, input, make(chan struct{}), 20*time.Millisecond)
		w.Close()
		stop()
		cause := context.Cause(ctx)
		cancel(nil)
		if err == nil || cause == nil || !strings.Contains(cause.Error(), "超时") || !empty && len(input) != 1 {
			t.Fatalf("stalled transport received more keys: %v, %v, queue %d", err, cause, len(input))
		}
	}
}
