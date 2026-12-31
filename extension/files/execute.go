package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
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
	if execution.SessionID != t.sessionID || filepath.Clean(execution.Workspace) != t.workspace.Directory() {
		return wire.ToolResult{}, errors.New("file tool session/workspace differs from active execution")
	}
	if t.kind == "write" {
		return t.executeBatch(ctx, call)
	}
	args, err := decodeFile(call, t.kind)
	if err != nil {
		return toolProblem(call, "Invalid file tool arguments")
	}
	return t.executeOne(ctx, call, args)
}

func (t fileTool) executeOne(ctx context.Context, call wire.ToolCall, args fileArgs) (wire.ToolResult, error) {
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
	case "find_files":
		finder, ok := t.workspace.(fileFinder)
		if !ok {
			return toolProblem(call, "find_files is unavailable for this workspace backend")
		}
		limit := 200
		if args.Limit != nil {
			if *args.Limit < 1 || *args.Limit > 500 {
				return toolProblem(call, "limit must be between 1 and 500")
			}
			limit = *args.Limit
		}
		result, err := finder.FindFiles(ctx, absolute, args.Pattern, limit, t.guard)
		if err != nil {
			if strings.Contains(err.Error(), "glob pattern") {
				return toolProblem(call, err.Error())
			}
			return fileFailure(ctx, call, err)
		}
		return toolValue(call, map[string]any{"paths": result.Paths, "truncated": result.Truncated, "scanned_nodes": result.ScannedNodes})
	case "search_files":
		if args.Query == "" || len(args.Query) > 1024 || !utf8.ValidString(args.Query) {
			return toolProblem(call, "Search requires a nonempty UTF-8 query of at most 1024 bytes")
		}
		var result workspacefs.SearchResult
		var err error
		if adv, ok := t.workspace.(advancedSearcher); ok {
			result, err = adv.SearchWithOptions(ctx, absolute, workspacefs.SearchOptions{Query: args.Query, Regex: args.Regex, Glob: args.Glob}, t.guard)
		} else if args.Regex || args.Glob != "" {
			return toolProblem(call, "regex and glob filters are unavailable for this workspace backend")
		} else {
			result, err = t.workspace.Search(ctx, absolute, args.Query, t.guard)
		}
		if err != nil {
			if strings.Contains(err.Error(), "invalid regex") || strings.Contains(err.Error(), "glob pattern") {
				return toolProblem(call, err.Error())
			}
			return fileFailure(ctx, call, err)
		}
		return toolValue(call, map[string]any{"matches": result.Matches, "truncated": result.Truncated, "scanned_files": result.ScannedFiles, "scanned_bytes": result.ScannedBytes, "literal": result.Literal})
	case "read", "read_file":
		data, err := t.workspace.ReadFile(ctx, absolute, t.guard)
		if err != nil {
			return fileFailure(ctx, call, err)
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return toolProblem(call, "Binary file not delivered. Use explicit upload/media processing; this tool reads UTF-8 text files.")
		}
		hasByteCursor := args.Offset != nil || args.Limit != nil
		hasLineCursor := args.StartLine != nil || args.MaxLines != nil
		if hasByteCursor && hasLineCursor {
			return toolProblem(call, "Use either line pagination (start_line/max_lines) or byte pagination (offset/limit), not both.")
		}
		var page string
		if hasLineCursor {
			startLine := 1
			if args.StartLine != nil {
				startLine = *args.StartLine
			}
			maxLines := maxReadLines
			if args.MaxLines != nil {
				maxLines = *args.MaxLines
			}
			page, err = readLinesPage(data, startLine, maxLines)
		} else {
			var offset int64
			if args.Offset != nil {
				offset = *args.Offset
			}
			page, err = readPage(data, offset, args.Limit)
		}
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
		var specs []editSpec
		if t.kind == "edit_file" {
			if len(args.Edits) > 0 {
				specs = args.Edits
			} else {
				spec := editSpec{}
				if args.Old != nil {
					spec.Old = *args.Old
				}
				if args.New != nil {
					spec.New = *args.New
				}
				if args.All != nil {
					spec.All = *args.All
				}
				specs = []editSpec{spec}
			}
			for _, spec := range specs {
				if !utf8.ValidString(spec.Old) || !utf8.ValidString(spec.New) {
					return toolProblem(call, "Edit text must be valid UTF-8")
				}
			}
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
				if !exists {
					return nil, fileProblem("Edit requires an existing file and nonempty exact old text")
				}
				var editErr error
				content, firstEditByte, replacements, editErr = applyEditSpecs(previous, specs)
				if editErr != nil {
					return nil, editErr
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
			if len(specs) > 1 {
				receipt["edits_applied"] = len(specs)
			}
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
const maxInlineEditReceiptBytes = 2 << 10

type editSpan struct {
	start       int
	end         int
	replacement string
}

// applyEditSpecs locates every edit against the original file bytes before
// applying replacements atomically in one sorted pass. Overlapping or missing
// hunks fail cleanly without mutating the file.
func applyEditSpecs(previous []byte, specs []editSpec) (string, int, int, error) {
	if len(specs) == 0 {
		return "", -1, 0, fileProblem("Edit requires at least one replacement")
	}
	var spans []editSpan
	for idx, spec := range specs {
		if spec.Old == "" {
			return "", -1, 0, fileProblem("Edit requires an existing file and nonempty exact old text")
		}
		old := []byte(spec.Old)
		first := bytes.Index(previous, old)
		if first < 0 {
			return "", -1, 0, fileProblem(fmt.Sprintf("edits[%d]: old text not found. Check the current file and match whitespace exactly.", idx))
		}
		if !spec.All {
			if bytes.Contains(previous[first+len(old):], old) {
				return "", -1, 0, fileProblem(fmt.Sprintf("edits[%d]: old text matched multiple times. Include more context or set all=true.", idx))
			}
			spans = append(spans, editSpan{start: first, end: first + len(old), replacement: spec.New})
			continue
		}
		pos := first
		for pos >= 0 {
			spans = append(spans, editSpan{start: pos, end: pos + len(old), replacement: spec.New})
			next := bytes.Index(previous[pos+len(old):], old)
			if next < 0 {
				break
			}
			pos += len(old) + next
		}
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].start != spans[j].start {
			return spans[i].start < spans[j].start
		}
		return spans[i].end < spans[j].end
	})
	for i := 1; i < len(spans); i++ {
		if spans[i].start < spans[i-1].end {
			return "", -1, 0, fileProblem("Batched edits overlap; merge overlapping changes into a single edit")
		}
	}
	var out strings.Builder
	delta := 0
	for _, sp := range spans {
		delta += len(sp.replacement) - (sp.end - sp.start)
	}
	if len(previous)+delta > 1<<20 {
		return "", -1, 0, fileProblem("Edited result exceeds 1 MiB")
	}
	out.Grow(len(previous) + delta)
	cursor := 0
	for _, sp := range spans {
		out.Write(previous[cursor:sp.start])
		out.WriteString(sp.replacement)
		cursor = sp.end
	}
	out.Write(previous[cursor:])
	return out.String(), spans[0].start, len(spans), nil
}

// IsInlineFileCall preserves bounded edit patches in model history.
// Full file writes follow the usual history limit for tool arguments.
func IsInlineFileCall(call *wire.ToolCall) bool {
	if call == nil || len(call.Arguments) > maxReadBytes {
		return false
	}
	if call.Name != "write" {
		return call.Name == "edit_file" || call.Name == "edit_files"
	}
	// Even one full overwrite in a mixed batch requires the usual history limit.
	changes, err := (fileTool{kind: "write"}).batchChanges(*call)
	if err != nil {
		return false
	}
	for _, change := range changes {
		if change.call.Name != "edit_file" {
			return false
		}
	}
	return true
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
		maxChangedSpan = 1024
		contextLines   = 3
		contextBytes   = 256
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
	if result == nil {
		return false
	}
	if name == "write" || name == "edit_files" || name == "write_files" {
		return len(result.Content) == 1 && result.Content[0].Kind == wire.ContentText && len(result.Content[0].Text) <= maxReadBytes
	}
	if result.IsError {
		return false
	}
	if name == "list_directory" || name == "find_files" {
		return len(result.Content) == 1 && result.Content[0].Kind == wire.ContentText && len(result.Content[0].Text) <= maxInlineDirectoryBytes
	}
	return (name == "read" || name == "read_file") && len(result.Content) == 2 &&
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

func readLinesPage(data []byte, startLine, maxLines int) (string, error) {
	if startLine < 1 {
		return "", errors.New("start_line must be at least 1")
	}
	if maxLines < 1 || maxLines > maxReadLines {
		return "", fmt.Errorf("max_lines must be between 1 and %d", maxReadLines)
	}
	if len(data) == 0 {
		if startLine > 1 {
			return "", errors.New("start_line 2 exceeds empty file (0 lines)")
		}
		return "[lines 0..0 of 0; bytes 0..0 of 0; EOF]\n", nil
	}
	// Compute line start byte offsets (1-based line i starts at lineStarts[i-1]).
	lineStarts := []int{0}
	for i, b := range data {
		if b == '\n' && i+1 < len(data) {
			lineStarts = append(lineStarts, i+1)
		}
	}
	totalLines := len(lineStarts)
	if startLine > totalLines {
		return "", fmt.Errorf("start_line %d exceeds file length (%d lines)", startLine, totalLines)
	}
	startByte := lineStarts[startLine-1]
	endLine := min(totalLines, startLine+maxLines-1)
	var endByte int
	if endLine < totalLines {
		endByte = lineStarts[endLine]
	} else {
		endByte = len(data)
	}
	if endByte-startByte > maxReadBytes {
		limitByte := startByte + maxReadBytes
		// Shrink back to the last complete line fitting within maxReadBytes.
		chosen := startLine - 1
		for l := startLine; l <= endLine; l++ {
			nextEnd := len(data)
			if l < totalLines {
				nextEnd = lineStarts[l]
			}
			if nextEnd > limitByte {
				break
			}
			chosen = l
		}
		if chosen < startLine {
			// A line cursor would skip the rest of this line or repeat it
			// forever at EOF. Continue at a UTF-8 byte boundary instead.
			return readPage(data, int64(startByte), nil)
		}
		endLine = chosen
		endByte = lineStarts[endLine]
	}
	if endByte < len(data) {
		return fmt.Sprintf("[lines %d..%d of %d; bytes %d..%d of %d; next_line=%d]\n%s",
			startLine, endLine, totalLines, startByte, endByte, len(data), endLine+1, data[startByte:endByte]), nil
	}
	return fmt.Sprintf("[lines %d..%d of %d; bytes %d..%d of %d; EOF]\n%s",
		startLine, endLine, totalLines, startByte, endByte, len(data), data[startByte:endByte]), nil
}

// ScriptValue keeps pagination metadata out of string computations. An
// unqualified read must never silently hand a truncated file to a script.
func (t fileTool) ScriptValue(call wire.ToolCall, text string) (any, error) {
	if t.kind != "read" {
		if !wire.ValidJSON([]byte(text)) {
			return nil, errors.New("expected a structured file result")
		}
		return json.RawMessage(text), nil
	}
	header, page, ok := strings.Cut(text, "\n")
	if !ok || !(strings.HasPrefix(header, "[bytes ") || strings.HasPrefix(header, "[lines ")) {
		return nil, errors.New("missing file page metadata")
	}
	if !strings.HasSuffix(header, "; EOF]") {
		args, err := decodeFile(call, t.kind)
		if err != nil || args.Limit == nil && args.MaxLines == nil {
			return nil, errors.New("partial read requires an explicit limit or max_lines")
		}
	}
	return page, nil
}
