package shell

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/platform/storage"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
)

// JobReceipt verifies the relationship between a committed execute_shell
// result and its tool call. Never accept a job identifier from prompt text.
func JobReceipt(result, callID string) (Status, bool) {
	var receipt struct {
		ID     string `json:"job_id"`
		Status Status `json:"status"`
	}
	if callID == "" || json.Unmarshal([]byte(result), &receipt) != nil || receipt.ID == "" || receipt.ID != receipt.Status.Task.ID ||
		receipt.Status.Task.Kind != agentabi.TaskLocalBash || receipt.Status.Task.ToolUseID != callID {
		return Status{}, false
	}
	return receipt.Status, true
}

const (
	outputPageFrames = 24
	outputFrameBytes = 64 << 10
	outputLineBytes  = 2048
)

// OutputPage is one cold observation of already-redacted stdout and stderr.
// A continuation must reuse HighWater. Next is an opaque artifact cursor.
type OutputPage struct {
	Lines           []OutputLine
	Next, HighWater uint64
	More            bool
}

type OutputLine struct {
	Stream, Text    string
	Binary, Limited bool
}

// ReadOutput reads only the two exact artifact kinds belonging to a known
// job. It works after restart without adopting any process or reading stdin,
// environment, input records or a full session.
func ReadOutput(ctx context.Context, reader storage.ArtifactReader, owner, native, job string, after, highWater uint64) (OutputPage, error) {
	if storage.Missing(reader) || owner == "" || native == "" || job == "" || len(job) > 256 || after > highWater {
		return OutputPage{}, errors.New("owned shell job and valid output cursor required")
	}
	out := OutputPage{HighWater: highWater, Next: after}
	var entries []storage.ArtifactEntry
	for _, kind := range []string{"shell-stdout", "shell-stderr"} {
		page, err := reader.PageArtifacts(ctx, owner, native, kind, job, after, out.HighWater, outputPageFrames)
		if err != nil {
			return OutputPage{}, err
		}
		if out.HighWater != 0 && page.HighWater != out.HighWater {
			return OutputPage{}, errors.New("shell output snapshot changed")
		}
		out.HighWater = page.HighWater
		if out.HighWater == 0 {
			return out, nil
		}
		out.More = out.More || page.HasMore
		for _, entry := range page.Entries {
			if entry.Info.SessionID != native || entry.Info.Kind != kind || entry.Info.Name != job || entry.Sequence <= after || entry.Sequence > out.HighWater {
				return OutputPage{}, errors.New("shell frame outside job output snapshot")
			}
			entries = append(entries, entry)
		}
	}
	// Capture serializes the two streams before retention. Their artifact
	// sequences share the native session's high-water mark.
	slices.SortFunc(entries, func(a, b storage.ArtifactEntry) int { return cmp.Compare(a.Sequence, b.Sequence) })
	if len(entries) > outputPageFrames {
		out.More = true
		entries = entries[:outputPageFrames]
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return OutputPage{}, err
		}
		line, err := readOutputLine(ctx, reader, owner, native, entry.Info)
		if err != nil {
			return OutputPage{}, err
		}
		out.Lines = append(out.Lines, line)
		out.Next = entry.Sequence
	}
	return out, nil
}

func readOutputLine(ctx context.Context, reader storage.ArtifactReader, owner, native string, info storage.ArtifactInfo) (OutputLine, error) {
	line := OutputLine{Stream: strings.TrimPrefix(info.Kind, "shell-")}
	if info.Bytes > outputFrameBytes {
		line.Limited = true
		return line, nil
	}
	actual, data, err := reader.ReadArtifactFull(ctx, owner, native, info.Reference().URI, outputFrameBytes)
	if err != nil {
		return line, err
	}
	var frame struct {
		Text      *string `json:"text"`
		Binary    *string `json:"base64"`
		Truncated bool    `json:"truncated"`
	}
	if actual != info || json.Unmarshal(data, &frame) != nil || (frame.Text == nil) == (frame.Binary == nil) {
		return line, errors.New("invalid shell output frame")
	}
	line.Limited = frame.Truncated
	if frame.Text == nil {
		line.Binary = true
		return line, nil
	}
	text := strings.TrimSuffix(strings.TrimSuffix(*frame.Text, "\n"), "\r")
	text = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' {
			return '�'
		}
		return r
	}, text)
	if len(text) > outputLineBytes {
		text = text[:outputLineBytes]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
		line.Limited = true
	}
	line.Text = text
	return line, nil
}
