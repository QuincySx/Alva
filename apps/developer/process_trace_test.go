package developer

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type stubBenchModel struct {
	turns []func(abi.ModelRequest, func(wire.StreamChunk) error) error
	calls int
}

func (m *stubBenchModel) Stream(_ context.Context, req abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	idx := m.calls
	m.calls++
	return m.turns[idx](req, emit)
}

func uint64Ptr(v uint64) *uint64 { return &v }

func TestProcessRecorderDetectsRereadCacheDropAndRetainedArgs(t *testing.T) {
	model := &stubBenchModel{
		turns: []func(abi.ModelRequest, func(wire.StreamChunk) error) error{
			func(_ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				_ = emit(wire.StreamChunk{Kind: wire.ChunkReasoning, Text: "plan read"})
				_ = emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "reading file"})
				_ = emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{
					InputTokens:       4000,
					CachedInputTokens: uint64Ptr(3600),
					OutputTokens:      120,
					ReasoningTokens:   50,
					TotalTokens:       4120,
				}})
				return nil
			},
			func(_ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				_ = emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "second read"})
				_ = emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{
					InputTokens:       5200,
					CachedInputTokens: uint64Ptr(0), // cache drop!
					OutputTokens:      80,
					TotalTokens:       5280,
				}})
				return nil
			},
			func(_ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				_ = emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "post-edit read"})
				_ = emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{
					InputTokens:       5800,
					CachedInputTokens: uint64Ptr(5000),
					OutputTokens:      60,
					TotalTokens:       5860,
				}})
				return nil
			},
		},
	}

	rec := NewProcessRecorder(model, 10, 5*time.Second)

	// Request 1: read_file foo.go [0..1000)
	req1 := abi.ModelRequest{
		Messages: []wire.Message{
			wire.TextMessage(wire.RoleSystem, "system prompt"),
			wire.TextMessage(wire.RoleUser, "inspect foo.go"),
		},
		Tools: []wire.ToolDefinition{{Name: "read_file", Description: "read file"}},
	}
	if err := rec.Stream(context.Background(), req1, func(wire.StreamChunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	call1 := wire.ToolCall{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"foo.go","offset":0,"limit":1000}`)}
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolStarted, ToolCall: &call1})
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolCompleted, ToolCall: &call1, ToolResult: &wire.ToolResult{
		CallID:  "c1",
		Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: `{"path":"foo.go","offset":0,"bytes":1000,"sha256":"aaa"}`}},
	}})

	// Request 2: includes a retained-arg rewrite AND rereads foo.go [200..800) unchanged -> REREAD + CACHE DROP
	req2 := abi.ModelRequest{
		Messages: append(req1.Messages, wire.Message{
			Role: wire.RoleAssistant,
			Content: []wire.ContentBlock{{
				Kind: wire.ContentToolCall,
				ToolCall: &wire.ToolCall{
					ID:        "old1",
					Name:      "write_file",
					Arguments: json.RawMessage(`{"alva_retained_arguments":{"uri":"ref://1"}}`),
				},
			}},
		}),
		Tools: req1.Tools,
	}
	if err := rec.Stream(context.Background(), req2, func(wire.StreamChunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	call2 := wire.ToolCall{ID: "c2", Name: "read_file", Arguments: json.RawMessage(`{"path":"foo.go","offset":200,"limit":600}`)}
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolStarted, ToolCall: &call2})
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolCompleted, ToolCall: &call2, ToolResult: &wire.ToolResult{
		CallID:  "c2",
		Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: `{"path":"foo.go","offset":200,"bytes":600,"sha256":"aaa"}`}},
	}})
	// Now edit foo.go (version advances)
	call3 := wire.ToolCall{ID: "c3", Name: "edit_file", Arguments: json.RawMessage(`{"path":"foo.go","old_text":"a","new_text":"b"}`)}
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolStarted, ToolCall: &call3})
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolCompleted, ToolCall: &call3, ToolResult: &wire.ToolResult{
		CallID:  "c3",
		Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: `{"path":"foo.go","previous_sha256":"aaa","resulting_sha256":"bbb","changed_range":"10..11","replacements":1}`}},
	}})

	// Request 3: reads foo.go [0..1000) AFTER edit -> NOT a reread!
	if err := rec.Stream(context.Background(), req1, func(wire.StreamChunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	call4 := wire.ToolCall{ID: "c4", Name: "read_file", Arguments: json.RawMessage(`{"path":"foo.go","offset":0,"limit":1000}`)}
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolStarted, ToolCall: &call4})
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolCompleted, ToolCall: &call4, ToolResult: &wire.ToolResult{
		CallID:  "c4",
		Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: `{"path":"foo.go","offset":0,"bytes":1000,"sha256":"bbb"}`}},
	}})

	reqs := rec.Requests()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(reqs))
	}
	if reqs[0].ReasoningPreview != "plan read" || reqs[0].AssistantPreview != "reading file" {
		t.Fatalf("unexpected previews on req 1: %+v", reqs[0])
	}
	if !reqs[1].CacheDropped {
		t.Fatalf("expected CacheDropped=true on req 2")
	}
	if reqs[1].RetainedArgsRewritten != 1 {
		t.Fatalf("expected RetainedArgsRewritten=1 on req 2, got %d", reqs[1].RetainedArgsRewritten)
	}
	if !reqs[1].ToolCalls[0].RereadOverlap {
		t.Fatalf("expected RereadOverlap=true on unchanged reread")
	}
	if reqs[1].ToolCalls[1].PreviousSHA256 != "aaa" || reqs[1].ToolCalls[1].ResultingSHA256 != "bbb" || reqs[1].ToolCalls[1].Replacements != 1 {
		t.Fatalf("expected edit receipt metadata, got %+v", reqs[1].ToolCalls[1])
	}
	if reqs[2].ToolCalls[0].RereadOverlap {
		t.Fatalf("read after edit must NOT be flagged as reread: %+v", reqs[2].ToolCalls[0])
	}

	diag := ComputeBenchDiagnostics(reqs)
	if diag.CacheDrops != 1 || diag.RereadCount != 1 || diag.RetainedRewrites != 1 || diag.ToolCalls != 4 {
		t.Fatalf("unexpected diagnostics: %+v", diag)
	}
}

func TestProcessRecorderDoesNotFlagDisjointReadFilePaginationAsReread(t *testing.T) {
	model := &stubBenchModel{
		turns: []func(abi.ModelRequest, func(wire.StreamChunk) error) error{
			func(_ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				_ = emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{InputTokens: 2000, OutputTokens: 50, TotalTokens: 2050}})
				return nil
			},
		},
	}
	rec := NewProcessRecorder(model, 5, 5*time.Second)
	_ = rec.Stream(context.Background(), abi.ModelRequest{}, func(wire.StreamChunk) error { return nil })

	ref := &wire.Reference{URI: "memory-ref://s/abc", SHA256: "deadbeef", Bytes: 18618}
	p1 := wire.ToolCall{ID: "p1", Name: "read_file", Arguments: json.RawMessage(`{"path":"diff.js","offset":0}`)}
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolStarted, ToolCall: &p1})
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolCompleted, ToolResult: &wire.ToolResult{
		CallID: "p1",
		Content: []wire.ContentBlock{
			{Kind: wire.ContentReference, Reference: ref},
			{Kind: wire.ContentText, Text: "[bytes 0..5740 of 18618; next_offset=5740]\nchunk1"},
		},
	}})

	p2 := wire.ToolCall{ID: "p2", Name: "read_file", Arguments: json.RawMessage(`{"path":"diff.js","offset":5740}`)}
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolStarted, ToolCall: &p2})
	_ = rec.OnEvent(abi.Event{Kind: abi.EventToolCompleted, ToolResult: &wire.ToolResult{
		CallID: "p2",
		Content: []wire.ContentBlock{
			{Kind: wire.ContentReference, Reference: ref},
			{Kind: wire.ContentText, Text: "[bytes 5740..10916 of 18618; next_offset=10916]\nchunk2"},
		},
	}})

	reqs := rec.Requests()
	if reqs[0].ToolCalls[1].RereadOverlap {
		t.Fatalf("disjoint pagination page must not be flagged as reread: %+v", reqs[0].ToolCalls[1])
	}
	if reqs[0].ToolCalls[1].Offset != 5740 || reqs[0].ToolCalls[1].ReadBytes != 5176 {
		t.Fatalf("expected parsed page span [5740..10916) (5176B), got offset=%d bytes=%d", reqs[0].ToolCalls[1].Offset, reqs[0].ToolCalls[1].ReadBytes)
	}
}

func TestPartialBatchTracksOnlyAppliedFiles(t *testing.T) {
	rec := NewProcessRecorder(nil, 2, time.Second)
	rec.requests = []BenchRequestTrace{{Index: 1}}
	rec.activeReqIdx = 0
	call := wire.ToolCall{ID: "batch", Name: "edit_files"}
	if err := rec.OnEvent(abi.Event{Kind: abi.EventToolStarted, ToolCall: &call}); err != nil {
		t.Fatal(err)
	}
	raw := `{"files":[{"path":"one","status":"applied","receipt":{"resulting_sha256":"updated"}},{"path":"two","status":"failed"},{"path":"three","status":"skipped"}]}`
	result := wire.ToolResult{CallID: call.ID, IsError: true, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: raw}}}
	if err := rec.OnEvent(abi.Event{Kind: abi.EventToolCompleted, ToolResult: &result}); err != nil {
		t.Fatal(err)
	}
	state := rec.fileStates[normalizeTrackedPath("one")]
	if len(rec.fileStates) != 1 || state == nil || state.sha256 != "updated" || len(rec.requests[0].ToolCalls) != 1 {
		t.Fatal("batch must count once and update only applied files", rec.fileStates)
	}
}
