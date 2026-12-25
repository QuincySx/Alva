package herdr

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func coreControlReply(record string) string {
	return coreHello(true) + coreFrame(0, 0, coreLine(3, coreRecord)) +
		coreFrame(0, 0, coreLine(4, `{"channel":7,"terminal":`+record+`}`))
}

func TestCoreControlOneStream(t *testing.T) {
	term := listedCore(t)
	synctest.Test(t, func(t *testing.T) {
		var sent bytes.Buffer
		r, w := io.Pipe()
		defer w.Close()
		run := func(ctx context.Context, _ []string, use func(io.Reader, io.Writer) error) error {
			defer r.Close()
			return use(io.MultiReader(strings.NewReader(coreControlReply(coreRecord)), r), &sent)
		}
		done := make(chan error, 1)
		input := make(chan []byte, 16)
		ready := make(chan struct{})
		client := &Client{core: true, run: run}
		go func() { done <- client.Control(t.Context(), term, input, func() { close(ready) }) }()
		synctest.Wait()
		select {
		case <-ready:
		default:
			t.Fatal("writable attach did not signal readiness")
		}
		header := sent.String()
		if strings.Count(header, `"terminal.attach"`) != 1 || !strings.Contains(header, `"observe":false`) ||
			!strings.Contains(header, `"cols":91`) || !strings.Contains(header, `"rows":22`) {
			t.Fatalf("bad control request %q", header)
		}

		// Viewer output must flow even across a long idle period. A query
		// inside the paint must never be echoed back as terminal input.
		time.Sleep(time.Minute)
		for _, output := range []string{"hello", "\x1b[6n"} {
			if _, err := io.WriteString(w, coreFrame(7, 0, output)); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		want := header + coreFrame(7, 1, "\x05\x00\x00\x00") + coreFrame(7, 1, "\x04\x00\x00\x00")
		for _, chunk := range []string{"甲"[:1], "甲"[1:], "\x1bOA", "\x01", "\r", "\x00", "\x1b[200~hello\x1b[201~"} {
			input <- []byte(chunk)
			want += coreFrame(7, 0, chunk)
		}
		close(input)
		synctest.Wait()
		if _, err := io.WriteString(w, coreFrame(7, 0, "pending")+coreFrame(7, 2, "")); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil || sent.String() != want+coreFrame(7, 2, "") {
			t.Fatalf("control err=%v written=%q", err, sent.String())
		}
	})
}

func TestCoreControlIdentityAndDisconnect(t *testing.T) {
	term := listedCore(t)
	header := coreControlReply(coreRecord)
	replaced := strings.Replace(coreRecord, "739", "740", 1)
	for _, tc := range []struct {
		name, wire string
		want       error
		queued     bool
	}{
		{"different core", strings.Replace(header, "mac1", "mac2", 1), errCoreChanged, true},
		{"different process", strings.ReplaceAll(header, "739", "740"), errCoreChanged, true},
		{"replaced during attach", coreControlReply(replaced), errCoreChanged, true},
		{"reserved channel", strings.Replace(header, `"channel":7`, `"channel":0`, 1), errCoreChanged, true},
		{"other channel", header + coreFrame(6, 0, "paint"), errCoreReply, false},
		{"unexpected resize", header + coreFrame(7, 3, "abcd"), errCoreReply, false},
		{"peer detached", header + coreFrame(7, 2, ""), errCoreChanged, false},
		{"terminal exited", header + coreFrame(7, 2, `{"reason":"exited"}`), errCoreChanged, false},
		{"disconnect", header, io.EOF, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent bytes.Buffer
			input := make(chan []byte, 1)
			if tc.queued {
				input <- []byte("x")
			}
			ready := 0
			err := coreControl(t.Context(), coreRunner(t, tc.wire, &sent), term, input, func() { ready++ })
			if tc.queued && ready != 0 {
				t.Fatal("invalid attachment granted input")
			}
			if !errors.Is(err, tc.want) || strings.Contains(sent.String(), coreFrame(7, 0, "x")) ||
				strings.Count(sent.String(), `"method":"hello"`) != 1 {
				t.Fatalf("err=%v sent=%q", err, sent.String())
			}
		})
	}
}

type coreWriteFunc func([]byte) (int, error)

func (f coreWriteFunc) Write(b []byte) (int, error) { return f(b) }

func TestCoreControlStopWithQueuedKeys(t *testing.T) {
	term := listedCore(t)
	for _, tc := range []struct {
		name string
		want error
	}{
		{"revoked", context.Canceled},
		{"short write", io.ErrShortWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			input := make(chan []byte, 3)
			for _, key := range []string{"a", "b", "c"} {
				input <- []byte(key)
			}
			close(input)
			writes := 0
			run := func(ctx context.Context, _ []string, use func(io.Reader, io.Writer) error) error {
				r, w := io.Pipe()
				defer r.Close()
				defer w.Close()
				return use(io.MultiReader(strings.NewReader(coreControlReply(coreRecord)), r), coreWriteFunc(func(b []byte) (int, error) {
					if b[0] == 7 {
						writes++
						if string(b) != coreFrame(7, 0, "a") {
							t.Fatalf("unexpected input: %x", b)
						}
						if tc.want == io.ErrShortWrite {
							return len(b) - 1, nil
						}
						cancel()
					}
					return len(b), nil
				}))
			}
			if err := coreControl(ctx, run, term, input, nil); !errors.Is(err, tc.want) || writes != 1 {
				t.Fatalf("err=%v writes=%d", err, writes)
			}
		})
	}
}

func TestCoreControlLostAck(t *testing.T) {
	term := listedCore(t)
	synctest.Test(t, func(t *testing.T) {
		var sent bytes.Buffer
		run := func(ctx context.Context, _ []string, use func(io.Reader, io.Writer) error) error {
			r, w := io.Pipe()
			defer r.Close()
			defer w.Close()
			return use(io.MultiReader(strings.NewReader(coreControlReply(coreRecord)), r), &sent)
		}
		input := make(chan []byte, 1)
		input <- []byte("\r")
		close(input)
		start := time.Now()
		err := coreControl(t.Context(), run, term, input, nil)
		if err == nil || !strings.Contains(err.Error(), "超时") || time.Since(start) != 3*time.Second ||
			strings.Count(sent.String(), coreFrame(7, 0, "\r")) != 1 || !strings.HasSuffix(sent.String(), coreFrame(7, 2, "")) {
			t.Fatalf("lost ack err=%v sent=%q", err, sent.String())
		}
	})
}
