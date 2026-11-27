// INPUT: Synthetic bufio.Readers, io.Readers, cancelled contexts and line limits
// OUTPUT: Bounded ReadFrame cap and ReadStderr observer/limit propagation regressions
// POS: [integration / external protocol] Verifies shared stdio primitives never over-read past configured limits or swallow observer failures
package stdio

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/platform/system/process"
)

func TestReadFrameStrictlyEnforcesLimitWithoutOverAppend(t *testing.T) {
	// Buffer smaller than limit forces bufio.ErrBufferFull across chunks.
	raw := strings.Repeat("x", 120) + "\n"
	data, err := ReadFrame(bufio.NewReaderSize(strings.NewReader(raw), 16), 32, false)
	if !errors.Is(err, ErrFrameLimit) {
		t.Fatalf("expected ErrFrameLimit, got %v", err)
	}
	if len(data) != 32 {
		t.Fatalf("over-read past frame limit: got %d bytes, want 32", len(data))
	}

	stripped, err := ReadFrame(bufio.NewReaderSize(strings.NewReader("0123456789\n"), 16), 10, true)
	if err != nil || string(stripped) != "0123456789" {
		t.Fatalf("exact limit stripped frame failed: %q %v", stripped, err)
	}
	if data, err := ReadFrame(bufio.NewReaderSize(strings.NewReader("0123456789a"), 16), 10, true); !errors.Is(err, ErrFrameLimit) || len(data) != 10 {
		t.Fatalf("unterminated over-limit frame mismatch: %d %v", len(data), err)
	}
	if data, err := ReadFrame(bufio.NewReader(strings.NewReader("{\"ok\":true}\n")), 32, false); err != nil || string(data) != "{\"ok\":true}\n" {
		t.Fatalf("kept newline frame mismatch: %q %v", data, err)
	}
}

func TestReadStderrPropagatesObserverErrorsEvenWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	sentinel := errors.New("journal write failed")
	err := ReadStderr(ctx, strings.NewReader("partial"), 64, "stderr", func(stage string, line process.StreamLine) error {
		if stage != "received_partial" || string(line.Data) != "partial" {
			t.Fatalf("unexpected stage/data: %s %q", stage, line.Data)
		}
		return &ObserverError{Message: "wrapped", Err: sentinel}
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("observer failure lost after cancellation: %v", err)
	}

	err = ReadStderr(ctx, bytes.NewReader(bytes.Repeat([]byte("a"), 65)), 64, "stderr", func(string, process.StreamLine) error { return nil })
	if !errors.Is(err, process.ErrLineLimit) {
		t.Fatalf("line limit lost: %v", err)
	}

	err = ReadStderr(ctx, &failingReader{err: errors.New("broken pipe")}, 64, "stderr", func(string, process.StreamLine) error { return nil })
	if err != nil {
		t.Fatalf("expected pipe error suppressed on canceled context, got %v", err)
	}
}

type failingReader struct{ err error }

func (r *failingReader) Read([]byte) (int, error) { return 0, r.err }
