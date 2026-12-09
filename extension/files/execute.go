package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type fileProblem string

func (problem fileProblem) Error() string { return string(problem) }

func (t fileTool) Execute(ctx context.Context, execution abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	if t.workspace == nil || t.guard == nil || t.backend == nil || t.sessionID == "" {
		return wire.ToolResult{}, errors.New("native file capability is unavailable")
	}
	args, err := decodeFile(call, t.kind)
	if err != nil {
		return toolProblem(call, "Invalid file tool arguments")
	}
	if execution.SessionID != t.sessionID || filepath.Clean(execution.Workspace) != t.workspace.Directory() {
		return wire.ToolResult{}, errors.New("file tool session/workspace differs from active execution")
	}
	access := abi.AccessRead
	if !t.IsReadOnly(call) {
		access = abi.AccessWrite
	}
	// Preserve authorization before model-facing input failures. The host also
	// validates its own guard/grant boundary when performing each operation.
	absolute, err := t.guard.CheckPath(ctx, args.Path, access)
	if err != nil {
		return fileFailure(ctx, call, err)
	}
	switch t.kind {
	case "list_directory":
		listing, err := t.workspace.ListDirectory(ctx, absolute, t.guard)
		if errors.Is(err, workspacefs.ErrDirectoryUnavailable) {
			return toolProblem(call, "Directory is unavailable")
		}
		if err != nil {
			return fileFailure(ctx, call, err)
		}
		return toolValue(call, map[string]any{"entries": listing.Entries, "truncated": listing.Truncated, "contents_opened": listing.ContentsOpened})
	case "search_files":
		if args.Query == "" || len(args.Query) > 1024 || !utf8.ValidString(args.Query) {
			return toolProblem(call, "Search requires a nonempty UTF-8 literal query of at most 1024 bytes")
		}
		result, err := t.workspace.Search(ctx, absolute, args.Query, t.guard)
		if err != nil {
			return fileFailure(ctx, call, err)
		}
		return toolValue(call, map[string]any{"matches": result.Matches, "truncated": result.Truncated, "scanned_files": result.ScannedFiles, "scanned_bytes": result.ScannedBytes, "literal": result.Literal})
	case "read_file":
		data, err := t.workspace.ReadFile(ctx, absolute, t.guard)
		if err != nil {
			return fileFailure(ctx, call, err)
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return toolProblem(call, "Binary file not delivered. Use explicit upload/media processing; this tool reads UTF-8 text files.")
		}
		page, err := readPage(data, args.Offset, args.Limit)
		if err != nil {
			return toolProblem(call, err.Error())
		}
		ref, err := t.backend.StoreText(ctx, string(data))
		if err != nil {
			return wire.ToolResult{}, err
		}
		return wire.ToolResult{CallID: call.ID, Content: []wire.ContentBlock{{Kind: wire.ContentReference, Reference: &ref}, {Kind: wire.ContentText, Text: page}}}, nil
	case "write_file", "edit_file":
		if len(args.Content) > 1<<20 || !utf8.ValidString(args.Content) {
			return toolProblem(call, "Write content must be UTF-8 and at most 1 MiB")
		}
		var backup *wire.Reference
		var resulting wire.Reference
		var resultingBytes []byte
		hadPrevious := false
		unchangedPrefix, unchangedSuffix := 0, 0
		written := 0
		firstEditByte := -1
		replacements := 0
		err := t.workspace.Update(ctx, absolute, t.guard, func(previous []byte, exists bool) ([]byte, error) {
			if exists {
				if !utf8.Valid(previous) {
					return nil, fileProblem("Refusing to overwrite a binary file without a byte-preserving backup capability")
				}
				ref, err := t.backend.StoreText(ctx, string(previous))
				if err != nil {
					return nil, err
				}
				backup = &ref
				hadPrevious = true
			}
			content := args.Content
			if t.kind == "edit_file" {
				if !exists || args.Old == "" {
					return nil, fileProblem("Edit requires an existing file and nonempty exact old text")
				}
				old := []byte(args.Old)
				firstEditByte = bytes.Index(previous, old)
				if firstEditByte < 0 || (!args.All && bytes.Contains(previous[firstEditByte+len(old):], old)) {
					return nil, fileProblem("Old text is missing or ambiguous; all=true is required for multiple matches")
				}
				n := 1
				replacements = 1
				if args.All {
					n = -1
					replacements = bytes.Count(previous, old)
				}
				content = strings.Replace(string(previous), args.Old, args.New, n)
				if len(content) > 1<<20 {
					return nil, fileProblem("Edited result exceeds 1 MiB")
				}
			}
			ref, err := t.backend.StoreText(ctx, content)
			if err != nil {
				return nil, err
			}
			resulting = ref
			resultingBytes = []byte(content)
			written = len(resultingBytes)
			if exists {
				unchangedPrefix, unchangedSuffix = diffBounds(previous, resultingBytes)
			}
			return resultingBytes, nil
		})
		var problem fileProblem
		if errors.As(err, &problem) {
			return toolProblem(call, string(problem))
		}
		if err != nil {
			return fileFailure(ctx, call, err)
		}
		receipt := map[string]any{
			"path":             args.Path,
			"written_bytes":    written,
			"resulting_sha256": resulting.SHA256,
			"backup":           backup,
			"atomic_replace":   true,
		}
		if hadPrevious && backup != nil {
			receipt["previous_sha256"] = backup.SHA256
			receipt["unchanged_prefix_bytes"] = unchangedPrefix
			receipt["unchanged_suffix_bytes"] = unchangedSuffix
			receipt["changed_range"] = [2]int{unchangedPrefix, written - unchangedSuffix}
		}
		if firstEditByte >= 0 {
			receipt["first_edit_byte"] = firstEditByte
			receipt["replacements"] = replacements
			if excerpt, span, ok := editExcerpt(resultingBytes, unchangedPrefix, written-unchangedSuffix); ok {
				receipt["verified_range"] = span
				receipt["verified_excerpt"] = excerpt
				if data, err := json.Marshal(receipt); err == nil && len(data) <= maxInlineEditReceiptBytes {
					return wire.ToolResult{CallID: call.ID, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: string(data)}}}, nil
				}
				delete(receipt, "verified_range")
				delete(receipt, "verified_excerpt")
			}
		}
		return toolValue(call, receipt)
	}
	return wire.ToolResult{}, errors.New("unknown native file tool")
}

// fileFailure separates what the model can correct from what is a host fault.
// A pure denial, a missing or unreadable path, or an unsupported target becomes
// an error result and the run continues. Anything else (store failures, a
// replacement that may have happened, cancellation) stays an execution error.
func fileFailure(ctx context.Context, call wire.ToolCall, err error) (wire.ToolResult, error) {
	if ctx.Err() != nil {
		return wire.ToolResult{}, err
	}
	if converted := security.Recoverable(err); converted != err {
		var denial *security.DeniedError
		var failed *abi.ToolFailedError
		switch {
		case errors.As(converted, &denial):
			return toolProblem(call, denial.Reason)
		case errors.As(converted, &failed):
			return toolProblem(call, failed.Reason)
		}
	}
	switch {
	case errors.Is(err, workspacefs.ErrSnapshotChanged):
		return toolProblem(call, "The file changed since it was read; read it again and retry.")
	}
	return wire.ToolResult{}, err
}

const maxReadBytes = 100 << 10
const maxReadLines = 5000
const maxInlineDirectoryBytes = 50 << 10
const maxInlineEditReceiptBytes = 4 << 10

// IsInlineFileCall recognizes a bounded write_file or edit_file call whose
// arguments stay inline in model history so the model keeps visibility of its
// own edits without rewriting executable tool arguments into a wrapper object.
func IsInlineFileCall(call *wire.ToolCall) bool {
	return call != nil && (call.Name == "write_file" || call.Name == "edit_file") && len(call.Arguments) <= maxReadBytes
}

func diffBounds(before, after []byte) (prefix, suffix int) {
	limit := min(len(before), len(after))
	for prefix < limit && before[prefix] == after[prefix] {
		prefix++
	}
	remBefore := len(before) - prefix
	remAfter := len(after) - prefix
	suffixLimit := min(remBefore, remAfter)
	for suffix < suffixLimit && before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	return prefix, suffix
}

// editExcerpt returns a bounded UTF-8 line-aligned local window around [start, end)
// so localized edits can be verified directly from the receipt without re-reading
// the whole file. Large or widely scattered spans return ok=false.
func editExcerpt(data []byte, start, end int) (string, [2]int, bool) {
	const (
		maxChangedSpan = 2048
		contextLines   = 8
		contextBytes   = 512
	)
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if end > len(data) {
		end = len(data)
	}
	if end-start > maxChangedSpan {
		return "", [2]int{}, false
	}
	winStart := start
	minStart := max(0, start-contextBytes)
	lines := 0
	for winStart > minStart {
		if data[winStart-1] == '\n' {
			lines++
			if lines > contextLines {
				break
			}
		}
		winStart--
	}
	for winStart < start && !utf8.RuneStart(data[winStart]) {
		winStart++
	}
	winEnd := end
	maxEnd := min(len(data), end+contextBytes)
	lines = 0
	for winEnd < maxEnd {
		if data[winEnd] == '\n' {
			winEnd++
			lines++
			if lines >= contextLines {
				break
			}
			continue
		}
		winEnd++
	}
	for winEnd > end && winEnd < len(data) && !utf8.RuneStart(data[winEnd]) {
		winEnd--
	}
	return string(data[winStart:winEnd]), [2]int{winStart, winEnd}, true
}

// IsInlineFileResult recognizes a bounded directory listing or text page.
// The caller supplies the name of the matched invocation.
func IsInlineFileResult(name string, result *wire.ToolResult) bool {
	if result == nil || result.IsError {
		return false
	}
	if name == "list_directory" {
		return len(result.Content) == 1 && result.Content[0].Kind == wire.ContentText && len(result.Content[0].Text) <= maxInlineDirectoryBytes
	}
	return name == "read_file" && len(result.Content) == 2 &&
		result.Content[0].Kind == wire.ContentReference && result.Content[0].Reference != nil &&
		result.Content[1].Kind == wire.ContentText && len(result.Content[1].Text) <= maxReadBytes+128
}

func readPage(data []byte, offset int64, limit *int) (string, error) {
	if offset < 0 || offset > int64(len(data)) || (offset < int64(len(data)) && !utf8.RuneStart(data[offset])) {
		return "", fmt.Errorf("Invalid offset for %d bytes. Use 0, next_offset, or a context_search match offset.", len(data))
	}
	size := maxReadBytes
	if limit != nil {
		if *limit < 1 || *limit > maxReadBytes {
			return "", fmt.Errorf("limit must be between 1 and %d bytes", maxReadBytes)
		}
		size = *limit
	}
	remaining := data[offset:]
	end := min(len(remaining), size)
	lastLine, lines := 0, 0
	for i, ch := range remaining[:end] {
		if ch == '\n' {
			lastLine = i + 1
			lines++
			if lines == maxReadLines {
				end = lastLine
				break
			}
		}
	}
	if end < len(remaining) {
		if lastLine > 0 {
			end = lastLine
		} else {
			for end > 0 && !utf8.RuneStart(remaining[end]) {
				end--
			}
		}
		if end == 0 {
			return "", errors.New("limit does not fit the next UTF-8 character; use at least 4 bytes")
		}
		return fmt.Sprintf("[bytes %d..%d of %d; next_offset=%d]\n%s", offset, offset+int64(end), len(data), offset+int64(end), remaining[:end]), nil
	}
	return fmt.Sprintf("[bytes %d..%d of %d; EOF]\n%s", offset, len(data), len(data), remaining), nil
}
