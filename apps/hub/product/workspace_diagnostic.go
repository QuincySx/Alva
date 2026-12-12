package product

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/diagnostics"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// Diagnostic commands retain two text artifacts. They have no shell job or
// inter-stream timestamps. Show the failing stream first on a nonzero exit.
func (s *HubService) workspaceDiagnostic(ctx context.Context, owner, native, callID string, b Block, tab hub.WorkspaceTab) (*WorkspaceCommand, error) {
	var report diagnostics.Report
	if json.Unmarshal([]byte(b.Text), &report) != nil || report.SessionID != native || report.RunID == "" ||
		callID == "" || report.CallID != callID || report.ProfileID == "" || report.ProfileID != b.Tool.Command ||
		!report.Started || !report.Reaped || !report.CapturedComplete || report.Error != "" ||
		b.Tool.ExitCode == nil || *b.Tool.ExitCode != report.ExitCode ||
		!(report.Status == "completed" && report.ExitCode == 0 || report.Status == "nonzero_exit" && report.ExitCode != 0) {
		return nil, hub.ErrNotFound
	}
	streams := []struct {
		name string
		ref  wire.Reference
	}{{"stdout", report.Stdout}, {"stderr", report.Stderr}}
	if report.ExitCode != 0 {
		streams[0], streams[1] = streams[1], streams[0]
	}
	result := &WorkspaceCommand{Command: report.ProfileID, ExitCode: &report.ExitCode, Reaped: true, OutputComplete: true, After: uint64(tab.Offset)}
	for _, stream := range streams {
		if stream.ref.Validate() != nil || stream.ref.SHA256 == "" {
			return nil, hub.ErrNotFound
		}
		info, err := s.Repository.ArtifactMetadata(ctx, owner, native, stream.ref.URI)
		if err != nil {
			return nil, err
		}
		if !info.Text || info.Kind != "diagnostic-"+stream.name || info.Name != report.ProfileID || info.SessionID != native || info.Reference() != stream.ref {
			return nil, hub.ErrNotFound
		}
		result.HighWater += uint64(info.Bytes)
	}
	if tab.HighWater != 0 && tab.HighWater != result.HighWater || result.After > result.HighWater {
		return nil, hub.ErrNotFound
	}
	// The cursor is a byte position across two immutable sources. Never join
	// the last line of one stream with the first line of the other.
	offset := tab.Offset
	for _, stream := range streams {
		if offset >= stream.ref.Bytes {
			offset -= stream.ref.Bytes
			continue
		}
		start := max(offset-1, 0)
		page, err := s.Repository.ReadArtifact(ctx, owner, native, stream.ref.URI, start, 4096)
		if err != nil {
			return nil, err
		}
		if page.Offset != start || len(page.Data) > 4096 || page.Info.Reference() != stream.ref || !page.Info.Text ||
			page.Info.Kind != "diagnostic-"+stream.name || page.Info.Name != report.ProfileID || page.Info.SessionID != native ||
			page.NextOffset != start+int64(len(page.Data)) ||
			page.NextOffset <= offset || page.NextOffset > stream.ref.Bytes || page.Truncated != (page.NextOffset < stream.ref.Bytes) {
			return nil, hub.ErrNotFound
		}
		continued := offset > 0 && page.Data[0] != '\n'
		data := page.Data[offset-start:]
		limited := false
		if page.Truncated {
			if end := bytes.LastIndexByte(data, '\n'); end >= 0 {
				data = data[:end+1]
			} else {
				limited = true // The line also continues onto the next page.
				for range 3 {
					if len(data) == 0 || utf8.Valid(data) {
						break
					}
					data = data[:len(data)-1]
				}
			}
		}
		if len(data) == 0 || !utf8.Valid(data) {
			return nil, hub.ErrNotFound
		}
		// Bound rendered rows and jump targets even for very short lines.
		lines := 0
		for i, b := range data {
			if b == '\n' {
				lines++
				if lines == 64 {
					data = data[:i+1]
					break
				}
			}
		}
		result.Next = result.After + uint64(len(data))
		result.More = result.Next < result.HighWater
		for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
			line = strings.Map(func(r rune) rune {
				if r < ' ' && r != '\t' {
					return '�'
				}
				return r
			}, strings.TrimSuffix(line, "\r"))
			result.Lines = append(result.Lines, WorkspaceOutputLine{Stream: stream.name, Text: line, Continued: continued, Limited: limited})
			continued = false
		}
		break
	}
	return result, nil
}
