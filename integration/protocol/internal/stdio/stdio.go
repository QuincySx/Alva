// INPUT: bufio.Reader, io.Reader, context, frame byte bounds and platform/system/process line streams
// OUTPUT: ErrFrameLimit, ObserverError, ReadFrame, StderrStage and ReadStderr
// POS: [integration / external protocol] Shared bounded stdio framing and stderr observation for owned protocol subprocesses
package stdio

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/QuincySx/Alva/platform/system/process"
)

// ErrFrameLimit reports that a stdio frame exceeded its configured byte cap.
var ErrFrameLimit = errors.New("stdio frame limit exceeded")

// ObserverError wraps an observer callback failure without exposing private
// storage paths or raw payloads through Error(); trusted callers unwrap Err.
type ObserverError struct {
	Message string
	Err     error
}

func (e *ObserverError) Error() string {
	if e != nil && e.Message != "" {
		return e.Message
	}
	return "protocol observer failed; interaction stopped"
}

func (e *ObserverError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ReadFrame reads a single '\n'-delimited frame without buffering more than
// limit bytes in the returned slice (excluding '\n' when stripNewline is true).
func ReadFrame(reader *bufio.Reader, limit int, stripNewline bool) ([]byte, error) {
	if limit < 1 {
		return nil, ErrFrameLimit
	}
	maxTotal := limit
	if stripNewline {
		maxTotal = limit + 1
	}
	var frame []byte
	for {
		part, err := reader.ReadSlice('\n')
		remaining := maxTotal - len(frame)
		if len(part) > remaining {
			if capLimit := limit - len(frame); capLimit > 0 {
				frame = append(frame, part[:min(len(part), capLimit)]...)
			}
			return frame, ErrFrameLimit
		}
		frame = append(frame, part...)
		if err == nil {
			if stripNewline {
				return bytes.TrimSuffix(frame, []byte{'\n'}), nil
			}
			return frame, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(frame) > limit {
			return frame[:limit], ErrFrameLimit
		}
		return frame, err
	}
}

// StderrStage returns the observation stage name for a streamed stderr line.
func StderrStage(line process.StreamLine) string {
	if line.Truncated {
		return "received_truncated"
	}
	if !line.Complete {
		return "received_partial"
	}
	return "received"
}

// ReadStderr forwards bounded lines from source to handle and propagates
// line-limit or observer failures explicitly unless ctx is already canceled.
func ReadStderr(ctx context.Context, source io.Reader, limit int, prefix string, handle func(stage string, line process.StreamLine) error) error {
	var callbackErr error
	err := process.ReadLines(source, limit, func(line process.StreamLine) error {
		if herr := handle(StderrStage(line), line); herr != nil {
			callbackErr = herr
			return herr
		}
		return nil
	})
	if err == nil {
		return nil
	}
	if callbackErr != nil || errors.Is(err, process.ErrLineLimit) {
		return err
	}
	if ctx.Err() == nil {
		return fmt.Errorf("%s: %w", prefix, err)
	}
	return nil
}
