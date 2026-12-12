package developer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const (
	benchReportVersion    = 1
	benchReportKind       = "agent-bench"
	defaultPreviewLimit   = 2048
	defaultGraderLogLimit = 16 << 10
	defaultPromptLimit    = 32 << 10
)

// BenchReport is the standalone white-box evaluation report for one or more
// Agent tasks, combining per-task process traces with Magpie-compatible
// context scorecards and suite-level aggregation.
type BenchReport struct {
	Version            int               `json:"version"`
	Kind               string            `json:"kind"`
	Mode               string            `json:"mode"` // "plan", "explicit-run", "imported"
	GeneratedAt        string            `json:"generated_at"`
	Model              string            `json:"model,omitempty"`
	Protocol           string            `json:"protocol,omitempty"`
	SystemPromptSHA256 string            `json:"system_prompt_sha256,omitempty"` // Digest of the optional caller-supplied prompt.
	ContextWindow      int               `json:"context_window"`
	Summary            BenchSuiteSummary `json:"summary"`
	Tasks              []BenchTaskResult `json:"tasks"`
}

// BenchSuiteSummary aggregates task outcomes, context scorecards and process
// health diagnostics across all tasks in a BenchReport.
type BenchSuiteSummary struct {
	TotalTasks  int              `json:"total_tasks"`
	Passed      int              `json:"passed"`
	Failed      int              `json:"failed"`
	Errors      int              `json:"errors"`
	Skipped     int              `json:"skipped"`
	DurationMS  int64            `json:"duration_ms"`
	Scorecard   ContextScorecard `json:"scorecard"`
	Diagnostics BenchDiagnostics `json:"diagnostics"`
}

// BenchTaskResult captures one task's complete execution, grading checks,
// white-box request/tool timeline, file changes and Magpie-compatible score.
type BenchTaskResult struct {
	TaskID       string              `json:"task_id"`
	Suite        string              `json:"suite,omitempty"`
	Arm          string              `json:"arm,omitempty"`
	Model        string              `json:"model,omitempty"`
	Trial        int                 `json:"trial"`
	SessionID    string              `json:"session_id,omitempty"`
	Status       string              `json:"status"` // "passed", "failed", "error", "skipped", "pending", "timeout"
	GraderStatus string              `json:"grader_status,omitempty"`
	ChecksPassed int                 `json:"checks_passed"`
	ChecksTotal  int                 `json:"checks_total"`
	Checks       []BenchCheckResult  `json:"checks,omitempty"`
	GraderLog    string              `json:"grader_log,omitempty"`
	DurationMS   int64               `json:"duration_ms"`
	Prompt       string              `json:"prompt,omitempty"`
	Error        string              `json:"error,omitempty"`
	Scorecard    ContextScorecard    `json:"scorecard"`
	Diagnostics  BenchDiagnostics    `json:"diagnostics"`
	Requests     []BenchRequestTrace `json:"requests"`
	FileChanges  []BenchFileChange   `json:"file_changes,omitempty"`
}

// BenchCheckResult records one acceptance or verifier check outcome.
type BenchCheckResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // "passed", "failed", "skipped", "error"
	Finding string `json:"finding,omitempty"`
}

// BenchFileChange records one workspace file created, modified or deleted
// during a task run.
type BenchFileChange struct {
	Path    string `json:"path"`
	Status  string `json:"status"` // "added", "modified", "deleted"
	Bytes   int    `json:"bytes"`
	SHA256  string `json:"sha256,omitempty"`
	Preview string `json:"preview,omitempty"`
}

// BenchPromptBreakdown holds estimated or usage-scaled prompt tokens by part.
type BenchPromptBreakdown struct {
	System  int `json:"system"`
	Tools   int `json:"tools"`
	Files   int `json:"files"`
	Results int `json:"results"`
	Chat    int `json:"chat"`
	MCP     int `json:"mcp,omitempty"`
}

// BenchRequestTrace is the white-box record of a single model API call and the
// tool calls executed immediately after it.
type BenchRequestTrace struct {
	Index                 int                  `json:"index"`
	Status                string               `json:"status"` // "passed", "failed", "error", "canceled"
	Error                 string               `json:"error,omitempty"`
	DurationMS            int64                `json:"duration_ms"`
	TTFTMS                int64                `json:"ttft_ms,omitempty"`
	MessageCount          int                  `json:"message_count,omitempty"`
	ToolDefCount          int                  `json:"tool_def_count,omitempty"`
	InputTokens           int                  `json:"input_tokens"`
	CachedInputTokens     int                  `json:"cached_input_tokens"`
	UncachedInputTokens   int                  `json:"uncached_input_tokens"`
	CacheWriteInputTokens int                  `json:"cache_write_input_tokens,omitempty"`
	OutputTokens          int                  `json:"output_tokens"`
	ReasoningTokens       int                  `json:"reasoning_tokens,omitempty"`
	TotalTokens           int                  `json:"total_tokens"`
	CacheCounted          bool                 `json:"cache_counted"`
	CacheHitRate          float64              `json:"cache_hit_rate"`
	DeltaInputTokens      int                  `json:"delta_input_tokens"`
	CacheDropped          bool                 `json:"cache_dropped,omitempty"`
	Compacted             bool                 `json:"compacted,omitempty"`
	RetainedArgsRewritten int                  `json:"retained_args_rewritten,omitempty"`
	Breakdown             BenchPromptBreakdown `json:"breakdown"`
	ReasoningChars        int                  `json:"reasoning_chars,omitempty"`
	ReasoningPreview      string               `json:"reasoning_preview,omitempty"`
	AssistantChars        int                  `json:"assistant_chars,omitempty"`
	AssistantPreview      string               `json:"assistant_preview,omitempty"`
	ToolCalls             []BenchToolCallTrace `json:"tool_calls,omitempty"`
}

// BenchToolCallTrace is the white-box record of one tool execution.
type BenchToolCallTrace struct {
	CallID          string `json:"call_id,omitempty"`
	Name            string `json:"name"`
	Status          string `json:"status"` // "passed", "failed", "error", "canceled"
	IsError         bool   `json:"is_error,omitempty"`
	DurationMS      int64  `json:"duration_ms"`
	ArgsBytes       int    `json:"args_bytes"`
	ArgsPreview     string `json:"args_preview,omitempty"`
	ResultBytes     int    `json:"result_bytes"`
	ResultPreview   string `json:"result_preview,omitempty"`
	Path            string `json:"path,omitempty"`
	Offset          int64  `json:"offset,omitempty"`
	Limit           int64  `json:"limit,omitempty"`
	ReadBytes       int64  `json:"read_bytes,omitempty"`
	PreviousSHA256  string `json:"previous_sha256,omitempty"`
	ResultingSHA256 string `json:"resulting_sha256,omitempty"`
	ChangedRange    string `json:"changed_range,omitempty"`
	Replacements    int    `json:"replacements,omitempty"`
	RereadOverlap   bool   `json:"reread_overlap,omitempty"`
	RereadReason    string `json:"reread_reason,omitempty"`
	SchemaError     bool   `json:"schema_error,omitempty"`
}

// BenchDiagnostics summarizes white-box health counters across requests.
type BenchDiagnostics struct {
	TotalRequests       int   `json:"total_requests"`
	FailedRequests      int   `json:"failed_requests"`
	ToolCalls           int   `json:"tool_calls"`
	ToolErrors          int   `json:"tool_errors"`
	InputTokens         int64 `json:"input_tokens"`
	CachedInputTokens   int64 `json:"cached_input_tokens"`
	UncachedInputTokens int64 `json:"uncached_input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	ReasoningTokens     int64 `json:"reasoning_tokens"`
	TotalTokens         int64 `json:"total_tokens"`
	CacheDrops          int   `json:"cache_drops"`
	Compactions         int   `json:"compactions"`
	RereadCount         int   `json:"reread_count"`
	ContextReadCount    int   `json:"context_read_count"`
	SchemaErrors        int   `json:"schema_errors"`
	RetainedRewrites    int   `json:"retained_rewrites"`
}

type readInterval struct {
	reqIndex int
	start    int64
	end      int64
}

type fileReadState struct {
	version   int
	sha256    string
	intervals []readInterval
}

type activeToolState struct {
	reqIndex  int
	toolIndex int
	startedAt time.Time
}

// ProcessRecorder wraps an abi.LanguageModel and observes abi.Events to record
// a complete white-box per-request and per-tool execution trace for one task.
type ProcessRecorder struct {
	mu           sync.Mutex
	model        abi.LanguageModel
	maxCalls     int
	perCallLimit time.Duration
	previewLimit int

	requests     []BenchRequestTrace
	activeReqIdx int
	activeTools  map[string]activeToolState
	fileStates   map[string]*fileReadState
	callToolName map[string]string
}

// NewProcessRecorder constructs a recorder wrapping model with an optional
// per-task request cap and per-call timeout.
func NewProcessRecorder(model abi.LanguageModel, maxCalls int, perCallTimeout time.Duration) *ProcessRecorder {
	return &ProcessRecorder{
		model:        model,
		maxCalls:     maxCalls,
		perCallLimit: perCallTimeout,
		previewLimit: defaultPreviewLimit,
		activeReqIdx: -1,
		activeTools:  map[string]activeToolState{},
		fileStates:   map[string]*fileReadState{},
		callToolName: map[string]string{},
	}
}

// Stream implements abi.LanguageModel while capturing full white-box request
// breakdown, token usage, cache hit/drop transitions, TTFT, and output previews.
func (r *ProcessRecorder) Stream(ctx context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	if r.maxCalls > 0 && len(r.requests) >= r.maxCalls {
		r.mu.Unlock()
		return errReleaseTaskBudget
	}
	index := len(r.requests) + 1
	breakdown, retained := estimatePromptBreakdown(request, r.callToolName)
	trace := BenchRequestTrace{
		Index:                 index,
		Status:                "running",
		MessageCount:          len(request.Messages),
		ToolDefCount:          len(request.Tools),
		RetainedArgsRewritten: retained,
		Breakdown:             breakdown,
	}
	r.requests = append(r.requests, trace)
	reqPos := len(r.requests) - 1
	r.activeReqIdx = reqPos
	r.mu.Unlock()

	callCtx := ctx
	var stop context.CancelFunc
	if r.perCallLimit > 0 {
		callCtx, stop = context.WithTimeout(ctx, r.perCallLimit)
		defer stop()
	}

	started := time.Now()
	var (
		firstChunkAt time.Time
		textBuf      strings.Builder
		reasonBuf    strings.Builder
		lastUsage    *wire.Usage
	)

	err := r.model.Stream(callCtx, request, func(chunk wire.StreamChunk) error {
		if callErr := callCtx.Err(); callErr != nil {
			return callErr
		}
		if firstChunkAt.IsZero() && (chunk.Text != "" || chunk.ToolCall != nil || chunk.ContentBlock != nil) {
			firstChunkAt = time.Now()
		}
		switch chunk.Kind {
		case wire.ChunkReasoning:
			reasonBuf.WriteString(chunk.Text)
		case wire.ChunkText:
			textBuf.WriteString(chunk.Text)
		case wire.ChunkContentBlock:
			if chunk.ContentBlock != nil {
				if chunk.ContentBlock.Kind == wire.ContentReasoning && chunk.ContentBlock.Reasoning != nil {
					reasonBuf.WriteString(chunk.ContentBlock.Reasoning.Text)
				} else if chunk.ContentBlock.Kind == wire.ContentText {
					textBuf.WriteString(chunk.ContentBlock.Text)
				}
			}
		default:
			if chunk.Text != "" {
				textBuf.WriteString(chunk.Text)
			}
		}
		if chunk.Usage != nil {
			u := wire.CloneUsage(*chunk.Usage)
			lastUsage = &u
		}
		return emit(chunk)
	})
	callErr := errors.Join(err, callCtx.Err())
	durationMS := time.Since(started).Milliseconds()
	var ttftMS int64
	if !firstChunkAt.IsZero() {
		ttftMS = firstChunkAt.Sub(started).Milliseconds()
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	t := &r.requests[reqPos]
	t.DurationMS = durationMS
	t.TTFTMS = ttftMS
	t.AssistantChars = textBuf.Len()
	t.AssistantPreview = truncateUTF8(textBuf.String(), r.previewLimit)
	t.ReasoningChars = reasonBuf.Len()
	t.ReasoningPreview = truncateUTF8(reasonBuf.String(), r.previewLimit)
	if lastUsage != nil {
		applyUsageToRequestTrace(t, *lastUsage)
	}
	if callErr != nil {
		switch {
		case errors.Is(callErr, context.Canceled):
			t.Status = "canceled"
		default:
			t.Status = "error"
		}
		t.Error = truncateUTF8(callErr.Error(), 512)
	} else {
		t.Status = "passed"
	}
	r.annotateTransitionsLocked(reqPos)
	return callErr
}

// OnEvent observes Agent runtime events to attach tool execution telemetry,
// receipts, SHA256 transitions and reread/schema diagnostics to each request.
func (r *ProcessRecorder) OnEvent(event abi.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	switch event.Kind {
	case abi.EventUsage:
		if r.activeReqIdx >= 0 && event.Usage != nil {
			applyUsageToRequestTrace(&r.requests[r.activeReqIdx], *event.Usage)
			r.annotateTransitionsLocked(r.activeReqIdx)
		}
	case abi.EventMessageCommitted:
		if r.activeReqIdx >= 0 && event.Message != nil {
			t := &r.requests[r.activeReqIdx]
			if t.AssistantChars == 0 {
				text := event.Message.Text()
				t.AssistantChars = len(text)
				t.AssistantPreview = truncateUTF8(text, r.previewLimit)
			}
			for _, block := range event.Message.Content {
				if block.Kind == wire.ContentToolCall && block.ToolCall != nil && block.ToolCall.ID != "" {
					r.callToolName[block.ToolCall.ID] = block.ToolCall.Name
				}
			}
		}
	case abi.EventToolStarted:
		if r.activeReqIdx < 0 || event.ToolCall == nil {
			return nil
		}
		call := *event.ToolCall
		if call.ID != "" {
			r.callToolName[call.ID] = call.Name
		}
		argsRaw := string(call.Arguments)
		entry := BenchToolCallTrace{
			CallID:      call.ID,
			Name:        call.Name,
			Status:      "running",
			ArgsBytes:   len(call.Arguments),
			ArgsPreview: truncateUTF8(argsRaw, r.previewLimit),
		}
		extractToolArgMetadata(&entry, call.Name, call.Arguments)
		req := &r.requests[r.activeReqIdx]
		req.ToolCalls = append(req.ToolCalls, entry)
		r.activeTools[call.ID] = activeToolState{
			reqIndex:  r.activeReqIdx,
			toolIndex: len(req.ToolCalls) - 1,
			startedAt: time.Now(),
		}
	case abi.EventToolCompleted:
		var callID string
		if event.ToolResult != nil && event.ToolResult.CallID != "" {
			callID = event.ToolResult.CallID
		} else if event.ToolCall != nil {
			callID = event.ToolCall.ID
		}
		if callID == "" {
			return nil
		}
		state, ok := r.activeTools[callID]
		if !ok {
			return nil
		}
		delete(r.activeTools, callID)
		entry := &r.requests[state.reqIndex].ToolCalls[state.toolIndex]
		entry.DurationMS = time.Since(state.startedAt).Milliseconds()
		if event.ToolResult != nil {
			entry.IsError = event.ToolResult.IsError
			raw := toolResultText(event.ToolResult.Content)
			entry.ResultBytes = len(raw)
			entry.ResultPreview = truncateUTF8(raw, r.previewLimit)
			if event.ToolResult.IsError {
				entry.Status = "failed"
				entry.SchemaError = looksLikeSchemaError(raw)
			} else {
				entry.Status = "passed"
			}
			if entry.Name == "write" || entry.Name == "edit_files" || entry.Name == "write_files" {
				// A failed batch can still have an applied prefix.
				var batch struct {
					Files []struct {
						Path    string
						Status  string
						Receipt struct {
							SHA256 string `json:"resulting_sha256"`
						}
					}
				}
				if json.Unmarshal([]byte(raw), &batch) == nil {
					for _, file := range batch.Files {
						if file.Status == "applied" {
							r.trackFileWriteLocked(file.Path, file.Receipt.SHA256)
						}
					}
				}
			} else {
				extractToolReceiptMetadata(entry, entry.Name, raw)
			}
			for _, block := range event.ToolResult.Content {
				if block.Kind == wire.ContentReference && block.Reference != nil {
					if entry.ResultingSHA256 == "" {
						entry.ResultingSHA256 = block.Reference.SHA256
					}
					if entry.ReadBytes == 0 && block.Reference.Bytes > 0 && (isWorkspaceRead(entry.Name) || entry.Name == "context_read") {
						entry.ReadBytes = block.Reference.Bytes
					}
				}
			}
		} else {
			entry.Status = "passed"
		}
		r.trackFileAccessLocked(state.reqIndex+1, entry)
	}
	return nil
}

// Requests returns a detached copy of all recorded request traces.
func (r *ProcessRecorder) Requests() []BenchRequestTrace {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]BenchRequestTrace, len(r.requests))
	for i, req := range r.requests {
		req.ToolCalls = append([]BenchToolCallTrace(nil), req.ToolCalls...)
		out[i] = req
	}
	return out
}

func (r *ProcessRecorder) annotateTransitionsLocked(pos int) {
	curr := &r.requests[pos]
	if pos == 0 {
		curr.DeltaInputTokens = curr.InputTokens
		curr.CacheDropped = false
		curr.Compacted = false
		return
	}
	prev := r.requests[pos-1]
	if prev.InputTokens > 0 && curr.InputTokens > 0 {
		curr.DeltaInputTokens = curr.InputTokens - prev.InputTokens
		curr.Compacted = IsCompaction(prev.InputTokens, curr.InputTokens)
		if curr.CacheCounted && prev.CacheCounted && prev.CachedInputTokens > 0 && curr.InputTokens >= 2000 {
			if curr.CachedInputTokens == 0 || (curr.CachedInputTokens < prev.CachedInputTokens*85/100 && (prev.CacheHitRate-curr.CacheHitRate) >= 0.25) {
				curr.CacheDropped = true
			} else {
				curr.CacheDropped = false
			}
		}
	}
}

func (r *ProcessRecorder) trackFileWriteLocked(path, sha256 string) {
	key := normalizeTrackedPath(path)
	if key == "" {
		return
	}
	st := r.fileStates[key]
	if st == nil {
		st = &fileReadState{}
		r.fileStates[key] = st
	}
	st.version++
	if sha256 != "" {
		st.sha256 = sha256
	}
	st.intervals = nil
}

func (r *ProcessRecorder) trackFileAccessLocked(reqNum int, entry *BenchToolCallTrace) {
	if entry.IsError {
		return
	}
	switch entry.Name {
	case "write_file", "edit_file":
		r.trackFileWriteLocked(entry.Path, entry.ResultingSHA256)
	case "read", "read_file", "context_read":
		key := normalizeTrackedPath(entry.Path)
		if key == "" {
			return
		}
		st := r.fileStates[key]
		if st == nil {
			st = &fileReadState{version: 1}
			r.fileStates[key] = st
		}
		if entry.ResultingSHA256 != "" && st.sha256 != "" && st.sha256 != entry.ResultingSHA256 {
			// File changed externally between reads; reset tracked intervals.
			st.version++
			st.sha256 = entry.ResultingSHA256
			st.intervals = nil
		} else if entry.ResultingSHA256 != "" && st.sha256 == "" {
			st.sha256 = entry.ResultingSHA256
		}
		start := max(int64(0), entry.Offset)
		length := entry.ReadBytes
		if length <= 0 {
			length = max(int64(entry.ResultBytes), 1)
		}
		end := start + length
		for _, prev := range st.intervals {
			if start < prev.end && prev.start < end {
				entry.RereadOverlap = true
				entry.RereadReason = fmt.Sprintf("overlaps req #%d [%d..%d) on unchanged %s", prev.reqIndex, prev.start, prev.end, key)
				break
			}
		}
		st.intervals = append(st.intervals, readInterval{reqIndex: reqNum, start: start, end: end})
	}
}

func applyUsageToRequestTrace(t *BenchRequestTrace, usage wire.Usage) {
	t.InputTokens = int(usage.InputTokens)
	t.OutputTokens = int(usage.OutputTokens)
	t.ReasoningTokens = int(usage.ReasoningTokens)
	if usage.TotalTokens > 0 {
		t.TotalTokens = int(usage.TotalTokens)
	} else {
		t.TotalTokens = t.InputTokens + t.OutputTokens
	}
	if usage.CachedInputTokens != nil {
		t.CacheCounted = true
		cached := min(int(*usage.CachedInputTokens), t.InputTokens)
		t.CachedInputTokens = max(0, cached)
		t.UncachedInputTokens = max(0, t.InputTokens-t.CachedInputTokens)
		if t.InputTokens > 0 {
			t.CacheHitRate = float64(t.CachedInputTokens) / float64(t.InputTokens)
		}
	} else {
		t.UncachedInputTokens = t.InputTokens
	}
	if usage.CacheWriteInputTokens != nil {
		t.CacheWriteInputTokens = int(*usage.CacheWriteInputTokens)
	}
	// Scale estimated prompt breakdown proportionally to actual input tokens so
	// part shares remain faithful to provider-reported prompt size.
	scaleBreakdownToInput(&t.Breakdown, t.InputTokens)
}

func scaleBreakdownToInput(b *BenchPromptBreakdown, actualInput int) {
	if actualInput <= 0 {
		return
	}
	raw := b.System + b.Tools + b.Files + b.Results + b.Chat
	if raw <= 0 {
		b.Chat = actualInput
		return
	}
	ratio := float64(actualInput) / float64(raw)
	b.System = int(float64(b.System)*ratio + 0.5)
	b.Tools = int(float64(b.Tools)*ratio + 0.5)
	b.Files = int(float64(b.Files)*ratio + 0.5)
	b.Results = int(float64(b.Results)*ratio + 0.5)
	b.MCP = int(float64(b.MCP)*ratio + 0.5)
	b.Chat = max(0, actualInput-b.System-b.Tools-b.Files-b.Results)
}

func estimatePromptBreakdown(req abi.ModelRequest, knownCallNames map[string]string) (BenchPromptBreakdown, int) {
	var b BenchPromptBreakdown
	retained := 0

	// Tool definitions
	for _, tool := range req.Tools {
		tokens := approxTokens(len(tool.Name) + len(tool.Description) + len(tool.Parameters) + 24)
		b.Tools += tokens
		if strings.HasPrefix(tool.Name, "mcp_") || strings.Contains(tool.Name, "__") {
			b.MCP += tokens
		}
	}

	callNames := make(map[string]string, len(knownCallNames))
	for k, v := range knownCallNames {
		callNames[k] = v
	}

	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			switch block.Kind {
			case wire.ContentText:
				toks := approxTokens(len(block.Text))
				if msg.Role == wire.RoleSystem {
					b.System += toks
				} else {
					b.Chat += toks
				}
			case wire.ContentReasoning:
				if block.Reasoning != nil {
					b.Chat += approxTokens(len(block.Reasoning.Text) + len(block.Reasoning.RedactedData))
				}
			case wire.ContentToolCall:
				if block.ToolCall != nil {
					if block.ToolCall.ID != "" {
						callNames[block.ToolCall.ID] = block.ToolCall.Name
					}
					if strings.Contains(string(block.ToolCall.Arguments), "alva_retained_arguments") {
						retained++
					}
					b.Chat += approxTokens(len(block.ToolCall.Name) + len(block.ToolCall.Arguments) + 16)
				}
			case wire.ContentToolResult:
				if block.ToolResult != nil {
					raw := toolResultText(block.ToolResult.Content)
					toks := approxTokens(len(raw) + 16)
					name := callNames[block.ToolResult.CallID]
					if isFileReadTool(name) {
						b.Files += toks
					} else {
						b.Results += toks
					}
				}
			}
		}
	}
	return b, retained
}

func toolResultText(blocks []wire.ContentBlock) string {
	if len(blocks) == 0 {
		return ""
	}
	if len(blocks) == 1 && blocks[0].Kind == wire.ContentText {
		return blocks[0].Text
	}
	var b strings.Builder
	for i, block := range blocks {
		if i > 0 {
			b.WriteByte('\n')
		}
		switch block.Kind {
		case wire.ContentText:
			b.WriteString(block.Text)
		case wire.ContentReference:
			if block.Reference != nil {
				fmt.Fprintf(&b, "[ref %s %dB]", block.Reference.URI, block.Reference.Bytes)
			}
		case wire.ContentReasoning:
			if block.Reasoning != nil {
				b.WriteString(block.Reasoning.Text)
			}
		default:
			if data, err := json.Marshal(block); err == nil {
				b.Write(data)
			}
		}
	}
	return b.String()
}

func isWorkspaceRead(name string) bool { return name == "read" || name == "read_file" }

func isFileReadTool(name string) bool {
	switch name {
	case "read_file", "list_directory", "search_files", "context_read", "read", "grep", "glob":
		return true
	default:
		return false
	}
}

func approxTokens(bytes int) int {
	if bytes <= 0 {
		return 0
	}
	return (bytes + 3) / 4
}

func extractToolArgMetadata(entry *BenchToolCallTrace, name string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		return
	}
	if p, ok := payload["path"].(string); ok && p != "" {
		entry.Path = p
	} else if u, ok := payload["uri"].(string); ok && u != "" {
		entry.Path = u
	}
	if off, ok := jsonInt64(payload["offset"]); ok {
		entry.Offset = off
	}
	if lim, ok := jsonInt64(payload["limit"]); ok {
		entry.Limit = lim
	}
	if isWorkspaceRead(name) && entry.Offset == 0 {
		if start, ok := jsonInt64(payload["start_byte"]); ok {
			entry.Offset = start
		}
	}
}

var reReadPageHeader = regexp.MustCompile(`bytes (\d+)\.\.(\d+) of \d+`)

func extractToolReceiptMetadata(entry *BenchToolCallTrace, name, raw string) {
	if raw == "" {
		return
	}
	if isWorkspaceRead(name) {
		if m := reReadPageHeader.FindStringSubmatch(raw); m != nil {
			start, err1 := strconv.ParseInt(m[1], 10, 64)
			end, err2 := strconv.ParseInt(m[2], 10, 64)
			if err1 == nil && err2 == nil && end >= start {
				entry.Offset = start
				entry.ReadBytes = end - start
			}
		}
	}
	var payload map[string]any
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return
	}
	if p, ok := payload["path"].(string); ok && p != "" && entry.Path == "" {
		entry.Path = p
	}
	if u, ok := payload["uri"].(string); ok && u != "" && entry.Path == "" {
		entry.Path = u
	}
	if s, ok := payload["previous_sha256"].(string); ok {
		entry.PreviousSHA256 = s
	}
	if s, ok := payload["resulting_sha256"].(string); ok {
		entry.ResultingSHA256 = s
	} else if s, ok := payload["sha256"].(string); ok {
		entry.ResultingSHA256 = s
	}
	if cr, ok := payload["changed_range"].(string); ok {
		entry.ChangedRange = cr
	} else if arr, ok := payload["changed_range"].([]any); ok && len(arr) == 2 {
		if s, ok1 := jsonInt64(arr[0]); ok1 {
			if e, ok2 := jsonInt64(arr[1]); ok2 {
				entry.ChangedRange = fmt.Sprintf("%d..%d", s, e)
			}
		}
	}
	if rep, ok := jsonInt64(payload["replacements"]); ok {
		entry.Replacements = int(rep)
	}
	if b, ok := jsonInt64(payload["bytes"]); ok && (isWorkspaceRead(name) || name == "context_read") {
		entry.ReadBytes = b
	} else if content, ok := payload["content"].(string); ok && (isWorkspaceRead(name) || name == "context_read") {
		entry.ReadBytes = int64(len(content))
	} else if text, ok := payload["text"].(string); ok && name == "context_read" {
		entry.ReadBytes = int64(len(text))
	}
	if off, ok := jsonInt64(payload["offset"]); ok && entry.Offset == 0 {
		entry.Offset = off
	}
}

func jsonInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

func looksLikeSchemaError(raw string) bool {
	lower := strings.ToLower(raw)
	for _, needle := range []string{
		"unknown field",
		"additionalproperties",
		"missing required",
		"required property",
		"invalid arguments",
		"invalid tool arguments",
		"schema",
		"unknown tool",
		"unrecognized tool",
		"alva_retained_arguments",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func normalizeTrackedPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if strings.Contains(p, "://") {
		return p
	}
	return filepath.ToSlash(filepath.Clean(p))
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// SamplesFromRequestTraces converts recorded white-box request traces into
// ContextSamples for Magpie-compatible scoring.
func SamplesFromRequestTraces(requests []BenchRequestTrace) []ContextSample {
	samples := make([]ContextSample, 0, len(requests))
	for _, req := range requests {
		parts := map[string]int{}
		if req.Breakdown.System > 0 {
			parts["system"] = req.Breakdown.System
		}
		if req.Breakdown.Tools > 0 {
			parts["tools"] = req.Breakdown.Tools
		}
		if req.Breakdown.Files > 0 {
			parts["files"] = req.Breakdown.Files
		}
		if req.Breakdown.Results > 0 {
			parts["results"] = req.Breakdown.Results
		}
		if req.Breakdown.Chat > 0 {
			parts["chat"] = req.Breakdown.Chat
		}
		samples = append(samples, ContextSample{
			InputTokens:        req.InputTokens,
			CachedInputTokens:  req.CachedInputTokens,
			CacheCounted:       req.CacheCounted,
			BaselineTokens:     req.Breakdown.System + req.Breakdown.Tools,
			MCPTokens:          req.Breakdown.MCP,
			PartTokens:         parts,
			Failed:             req.Status == "error" || req.Status == "failed",
			Canceled:           req.Status == "canceled",
			HasToolDefinitions: req.ToolDefCount > 0,
		})
	}
	return samples
}

// ComputeBenchDiagnostics aggregates process diagnostics over a request trace.
func ComputeBenchDiagnostics(requests []BenchRequestTrace) BenchDiagnostics {
	var d BenchDiagnostics
	for _, req := range requests {
		d.TotalRequests++
		if req.Status == "error" || req.Status == "failed" {
			d.FailedRequests++
		}
		d.InputTokens += int64(req.InputTokens)
		d.CachedInputTokens += int64(req.CachedInputTokens)
		d.UncachedInputTokens += int64(req.UncachedInputTokens)
		d.OutputTokens += int64(req.OutputTokens)
		d.ReasoningTokens += int64(req.ReasoningTokens)
		d.TotalTokens += int64(req.TotalTokens)
		if req.CacheDropped {
			d.CacheDrops++
		}
		if req.Compacted {
			d.Compactions++
		}
		d.RetainedRewrites += req.RetainedArgsRewritten
		for _, tc := range req.ToolCalls {
			d.ToolCalls++
			if tc.IsError || tc.Status == "failed" || tc.Status == "error" {
				d.ToolErrors++
			}
			if tc.RereadOverlap {
				d.RereadCount++
			}
			if tc.Name == "context_read" {
				d.ContextReadCount++
			}
			if tc.SchemaError {
				d.SchemaErrors++
			}
		}
	}
	return d
}

// FinalizeBenchReport computes per-task scorecards, diagnostics, and the
// aggregated suite summary.
func FinalizeBenchReport(report *BenchReport) {
	if report.Version == 0 {
		report.Version = benchReportVersion
	}
	if report.Kind == "" {
		report.Kind = benchReportKind
	}
	if report.ContextWindow <= 0 {
		report.ContextWindow = DefaultContextWindow
	}
	var (
		sessions [][]ContextSample
		summary  BenchSuiteSummary
	)
	summary.TotalTasks = len(report.Tasks)
	for i := range report.Tasks {
		task := &report.Tasks[i]
		samples := SamplesFromRequestTraces(task.Requests)
		task.Scorecard = ScoreContext(samples, report.ContextWindow)
		task.Diagnostics = ComputeBenchDiagnostics(task.Requests)
		if len(samples) > 0 {
			sessions = append(sessions, samples)
		}
		summary.DurationMS += task.DurationMS
		switch task.Status {
		case "passed":
			summary.Passed++
		case "failed", "modified-protected-files":
			summary.Failed++
		case "skipped", "pending":
			summary.Skipped++
		default:
			summary.Errors++
		}
		addDiagnostics(&summary.Diagnostics, task.Diagnostics)
	}
	summary.Scorecard = ScoreContextSessions(sessions, report.ContextWindow)
	report.Summary = summary
}

func addDiagnostics(dst *BenchDiagnostics, src BenchDiagnostics) {
	dst.TotalRequests += src.TotalRequests
	dst.FailedRequests += src.FailedRequests
	dst.ToolCalls += src.ToolCalls
	dst.ToolErrors += src.ToolErrors
	dst.InputTokens += src.InputTokens
	dst.CachedInputTokens += src.CachedInputTokens
	dst.UncachedInputTokens += src.UncachedInputTokens
	dst.OutputTokens += src.OutputTokens
	dst.ReasoningTokens += src.ReasoningTokens
	dst.TotalTokens += src.TotalTokens
	dst.CacheDrops += src.CacheDrops
	dst.Compactions += src.Compactions
	dst.RereadCount += src.RereadCount
	dst.ContextReadCount += src.ContextReadCount
	dst.SchemaErrors += src.SchemaErrors
	dst.RetainedRewrites += src.RetainedRewrites
}
