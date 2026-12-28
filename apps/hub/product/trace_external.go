package product

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type traceSource struct {
	native   engine.Inspector
	external *externalTrace
}

// External executors expose product events, not a native model journal.
// Never inspect CLI home directories or reconstruct hidden model requests.
type externalTrace struct {
	store                     hub.TraceHistoryStore
	session, branch, engineID string
}

func isExternalExecutor(id string) bool { return slices.Contains(hub.LocalEngineVendors, id) }

const externalTraceNamespace = "hub.execution"
const externalPageSize = 64

func (s *externalTrace) identity() string { return "hub-trace/" + s.session + "/" + s.branch }
func (s *externalTrace) uri(seq uint64) string {
	return s.identity() + "/" + strconv.FormatUint(seq, 10)
}

func (s *externalTrace) entry(h hub.HistoryEntry) traceEntry {
	ev := h.Event
	e := traceEntry{sequence: h.Sequence, turn: h.TurnSequence, namespace: externalTraceNamespace, kind: string(ev.Kind), runID: h.AttemptID, callID: ev.ID, uri: s.uri(h.Sequence)}
	if h.Time > 0 {
		e.time = time.UnixMilli(h.Time).UTC()
	}
	summary := ev.Text
	switch ev.Kind {
	case "":
		e.kind = "input"
		summary = h.Input
	case engine.SessionStarted, engine.Completed:
		summary = hub.LocalEngineName(s.engineID)
		e.status = string(ev.Outcome)
		if ev.Outcome == engine.Succeeded {
			e.status = "succeeded"
		}
	case engine.ToolStart, engine.ToolEnd:
		summary = ev.Name
		if d := ev.Display; d != nil {
			switch {
			case d.Command != "":
				summary = d.Command
			case d.Kind == engine.ToolRead && d.Path != "":
				summary = "读取 " + d.Path
			case d.Kind == engine.ToolEdit && d.Path != "":
				summary = "编辑 " + d.Path
			case d.Kind == engine.ToolSearch && d.Query != "":
				summary = "搜索 " + d.Query
			}
		}
		if ev.Kind == engine.ToolEnd {
			e.status = "succeeded"
			if ev.IsError {
				e.status = "failed"
			}
		}
	case engine.Error:
		e.status = "failed"
	}
	e.summary, _ = clipText(summary, 256)
	return e
}

func (s *externalTrace) page(ctx context.Context, after, through uint64, backward bool) (TraceChunk, error) {
	chunk := TraceChunk{NativeID: s.identity()}
	rows, err := s.store.TraceHistory(ctx, s.session, s.branch, after, through, externalPageSize+1, backward)
	if err != nil {
		return chunk, err
	}
	if len(rows) > externalPageSize {
		if backward {
			chunk.MoreBefore = true
			rows = rows[1:]
		} else {
			chunk.MoreAfter = true
			rows = rows[:externalPageSize]
		}
	}
	for _, h := range rows {
		chunk.entries = append(chunk.entries, s.entry(h))
		chunk.HighWater = h.Sequence
	}
	return chunk, nil
}

func (s *externalTrace) around(ctx context.Context, seq uint64) (TraceChunk, error) {
	left, err := s.page(ctx, 0, seq, true)
	if err != nil {
		return TraceChunk{}, err
	}
	if left.HighWater != seq {
		return TraceChunk{}, hub.ErrNotFound
	}
	right, err := s.page(ctx, seq, 0, false)
	if err != nil {
		return TraceChunk{}, err
	}
	left.entries = append(left.entries, right.entries...)
	left.MoreAfter = right.MoreAfter
	left.HighWater = max(left.HighWater, right.HighWater)
	return left, nil
}

func (s *externalTrace) search(ctx context.Context, query string, after, high uint64) (TraceSearchPage, error) {
	if high == 0 {
		latest, err := s.store.TraceHistory(ctx, s.session, s.branch, 0, 0, 1, true)
		if err != nil || len(latest) == 0 {
			return TraceSearchPage{}, err
		}
		high = latest[0].Sequence
	}
	rows, err := s.store.TraceHistory(ctx, s.session, s.branch, after, high, traceInspectorPage+1, false)
	if err != nil {
		return TraceSearchPage{}, err
	}
	result := TraceSearchPage{HighWater: high, HasMore: len(rows) > traceInspectorPage}
	for _, h := range rows[:min(len(rows), traceInspectorPage)] {
		result.Next = h.Sequence
		ev := h.Event
		e := s.entry(h)
		if strings.Contains(e.summary, query) || strings.Contains(h.Input, query) || strings.Contains(ev.Name, query) || strings.Contains(ev.Text, query) || strings.Contains(string(ev.Input), query) {
			result.Hits = append(result.Hits, TraceHit{Sequence: h.Sequence, Kind: e.kind, Type: e.kind, Summary: e.summary, Time: e.time})
		}
	}
	return result, nil
}

func (s *externalTrace) read(ctx context.Context, uri string) (hub.HistoryEntry, error) {
	seq, err := strconv.ParseUint(strings.TrimPrefix(uri, s.identity()+"/"), 10, 64)
	if err != nil || seq == 0 || uri != s.uri(seq) {
		return hub.HistoryEntry{}, hub.ErrNotFound
	}
	rows, err := s.store.TraceHistory(ctx, s.session, s.branch, seq-1, seq, 1, false)
	if err != nil {
		return hub.HistoryEntry{}, err
	}
	if len(rows) != 1 || rows[0].Sequence != seq {
		return hub.HistoryEntry{}, hub.ErrNotFound
	}
	return rows[0], nil
}

func (s *externalTrace) raw(ctx context.Context, uri string, offset int64) (agentcontext.TextPage, error) {
	h, err := s.read(ctx, uri)
	if err != nil {
		return agentcontext.TextPage{}, err
	}
	// Omit resumption state and attachment handles from the public record.
	h.Event.Wait = nil
	h.Event.Reference = nil
	h.InputFiles = nil
	h.InputSkills = nil
	body, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return agentcontext.TextPage{}, err
	}
	size := int64(len(body))
	if offset < 0 || offset > size || offset < size && !utf8.RuneStart(body[offset]) {
		return agentcontext.TextPage{}, errors.New("invalid trace offset")
	}
	end := min(size, offset+2048)
	for end < size && !utf8.RuneStart(body[end]) {
		end--
	}
	return agentcontext.TextPage{URI: uri, Text: string(body[offset:end]), Offset: offset, NextOffset: end, TotalBytes: size, Truncated: end < size}, nil
}

func (s *externalTrace) detail(ctx context.Context, step TraceStep) (TraceDetail, error) {
	d := TraceDetail{StepID: step.ID, NativeID: s.identity()}
	if len(step.Records) > 2 {
		return d, hub.ErrNotFound
	}
	for _, record := range step.Records {
		if record.URI != s.uri(record.Sequence) {
			return d, hub.ErrNotFound
		}
		h, err := s.read(ctx, record.URI)
		if err != nil {
			return d, err
		}
		ev := h.Event
		text, truncated := clipText(ev.Text, traceBodyBytes)
		d.Truncated = d.Truncated || truncated || ev.Truncated
		switch ev.Kind {
		case "":
			d.Message, truncated = clipText(h.Input, traceBodyBytes)
		case engine.ToolStart, engine.PermissionRequest:
			args := ev.Input
			if len(args) == 0 && ev.Display != nil {
				args, _ = json.MarshalIndent(ev.Display, "", "  ")
			}
			d.Arguments, truncated = clipText(string(args), traceBodyBytes)
			d.Message = text
		case engine.ToolEnd:
			d.Result = text
		case engine.Error:
			d.Error = text
		case engine.Completed:
			if u := ev.Usage; u != nil {
				d.Usage = &wire.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CachedInputTokens: u.CachedInputTokens, CacheWriteInputTokens: u.CacheWriteInputTokens}
			}
			d.Message = text
		default:
			d.Message = text
		}
		d.Truncated = d.Truncated || truncated
	}
	return d, nil
}

// Pair only within the same attempt. A page can begin with a completion
// whose start is outside the window. Keep it as a point until Older arrives.
func externalSteps(entries []traceEntry) []TraceStep {
	type key struct {
		attempt, call string
		kind          TraceStepKind
	}
	active := map[key]int{}
	steps := make([]TraceStep, 0, len(entries))
	for _, e := range entries {
		step := TraceStep{ID: "event/" + strconv.FormatUint(e.sequence, 10), Kind: TraceStepEvent, Turn: e.turn, RunID: e.runID, First: e.sequence, Last: e.sequence, Start: e.time, End: e.time, Summary: e.summary, Status: e.status}
		role := "message"
		switch engine.Kind(e.kind) {
		case "input":
			step.Kind = TraceStepInput
			step.Name = "user"
			role = "input"
		case engine.ToolStart, engine.ToolEnd:
			step.Kind = TraceStepTool
			step.Name = e.summary
			step.CallID = e.callID
		case engine.SessionStarted, engine.Completed:
			step.Kind = TraceStepExecutor
			step.Name = e.summary + " 执行"
		case engine.Message:
			step.Name = "助手回复"
		case engine.InputDelivered:
			step.Name = "补充输入"
		case engine.Error:
			step.Name = "执行错误"
		case engine.PermissionRequest:
			step.Name = "权限请求"
		case engine.UserInputRequested:
			step.Name = "追问"
		case engine.InteractionResolved:
			step.Name = "已响应"
		default:
			continue
		}
		if step.Kind == TraceStepTool || step.Kind == TraceStepExecutor {
			step.Approximate = true
			k := key{step.RunID, step.CallID, step.Kind}
			if e.kind == string(engine.ToolStart) || e.kind == string(engine.SessionStarted) {
				active[k] = len(steps)
				step.Open = true
				step.Status = "running"
				step.End = time.Time{}
				role = "intent"
			} else {
				role = "outcome"
				// Process termination can leave a tool without a receipt.
				// Show the interruption without assigning it an invented end.
				if step.Kind == TraceStepExecutor {
					for pending, i := range active {
						if pending.attempt == step.RunID && pending.kind == TraceStepTool {
							steps[i].Open = false
							steps[i].Status = "interrupted"
							delete(active, pending)
						}
					}
				}
				if i, ok := active[k]; ok {
					delete(active, k)
					start := &steps[i]
					start.Open = false
					start.End = e.time
					start.Status = e.status
					start.Last = e.sequence
					start.Records = append(start.Records, e.record(role))
					continue
				}
			}
		}
		step.Records = []TraceRecord{e.record(role)}
		steps = append(steps, step)
	}
	return steps
}

func (step TraceStep) matchesExternalMessage(kind BlockKind) bool {
	if step.Kind == TraceStepInput {
		return kind == BlockKindUser
	}
	record, ok := step.Record("message")
	return ok && step.Kind == TraceStepEvent &&
		(kind == BlockKindUser && engine.Kind(record.Kind) == engine.InputDelivered ||
			kind == BlockKindReply && engine.Kind(record.Kind) == engine.Message)
}
