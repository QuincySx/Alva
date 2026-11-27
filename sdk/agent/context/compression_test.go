// INPUT: context, encoding/json, strings, testing, kernel/abi, llm/wire
// OUTPUT: Exact working projection summary and critical protocol-group retention regressions
// POS: [L3 capability library] Prevents compression from summarizing unrelated store indices or orphaning protected tool evidence.
package agentcontext

import (
	"context"
	"encoding/json"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
	"strings"
	"testing"
)

func TestSummaryUsesExactDetachedWorkingRange(t *testing.T) {
	store := NewStore(1000, 1000, nil, SummarizerFunc(func(_ context.Context, entries []abi.ContextEntry, _ []string) (string, error) {
		if len(entries) != 1 || entries[0].Message.Text() != "projected" {
			t.Fatal("summarized wrong store entries", entries)
		}
		return "correct", nil
	}))
	unrelated := wire.TextMessage(wire.RoleUser, "unrelated store text")
	unrelated.ID = "stored"
	_ = store.InjectMessage("agent", abi.RuntimeInject, unrelated)
	projected := wire.TextMessage(wire.RoleUser, "projected")
	projected.ID = "projected"
	messages := []wire.Message{projected}
	err := (DefaultApply{Summarizer: SummarizerFunc(store.SummarizeEntries)}).ApplyCompressions(context.Background(), []abi.CompressAction{{Kind: abi.CompressSummary, Range: abi.MessageRange{From: abi.MessageSelector{Kind: abi.FromStart}, To: abi.MessageSelector{Kind: abi.ToEnd}}}}, &messages, store, "agent")
	if err != nil || len(messages) != 1 || !strings.Contains(messages[0].Text(), "correct") {
		t.Fatal(messages, err)
	}
}
func TestCriticalToolGroupSurvivesWindowAndPriorityCompression(t *testing.T) {
	call := wire.ToolCall{ID: "call", Name: "tool", Arguments: json.RawMessage(`{}`)}
	result := wire.ToolResult{CallID: "call", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "result"}}}
	messages := []wire.Message{{ID: "call-message", Role: wire.RoleAssistant, Content: []wire.ContentBlock{{Kind: wire.ContentToolCall, ToolCall: &call}}}, {ID: "result-message", Role: wire.RoleTool, Content: []wire.ContentBlock{{Kind: wire.ContentToolResult, ToolResult: &result}}}, wire.TextMessage(wire.RoleUser, "recent")}
	messages[2].ID = "recent"
	for _, action := range []abi.CompressAction{{Kind: abi.CompressWindow, KeepRecent: 1}, {Kind: abi.CompressPriority, Priority: abi.Low}} {
		store := NewStore(1000, 1000, nil, nil)
		for _, message := range messages {
			_ = store.InjectMessage("agent", abi.RuntimeInject, message)
			_ = store.TagPriority("agent", message.ID, abi.Low)
		}
		_ = store.TagPriority("agent", "call-message", abi.Critical)
		working := wire.CloneMessages(messages)
		if err := (DefaultApply{}).ApplyCompressions(context.Background(), []abi.CompressAction{action}, &working, store, "agent"); err != nil {
			t.Fatal(err)
		}
		if len(working) < 2 || working[0].Content[0].ToolCall == nil || working[1].Content[0].ToolResult == nil {
			t.Fatal("critical tool protocol orphaned", working)
		}
	}
}

type fixedTokenCounter int

func (c fixedTokenCounter) CountTokens(string) int { return int(c) }
func (fixedTokenCounter) ContextWindow() int       { return 1024 }

func TestCompressToolResultDoesNotMutateCallerContentSlice(t *testing.T) {
	origBlocks := []wire.ContentBlock{{Kind: wire.ContentToolResult, ToolResult: &wire.ToolResult{CallID: "c1", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "original"}}}}}
	origMsg := wire.Message{ID: "m1", Role: wire.RoleTool, Content: origBlocks}
	working := []wire.Message{origMsg}
	store := NewStore(1000, 1000, nil, nil)
	if err := (DefaultApply{}).ApplyCompressions(context.Background(), []abi.CompressAction{{Kind: abi.CompressToolResult, MessageID: "m1", Summary: "short"}}, &working, store, "agent"); err != nil {
		t.Fatal(err)
	}
	if working[0].Content[0].ToolResult.Content[0].Text != "short" {
		t.Fatal("working tool result not replaced")
	}
	if origBlocks[0].ToolResult.Content[0].Text != "original" {
		t.Fatal("CompressToolResult mutated caller Content slice")
	}
}

func TestDefaultSystemUsesWindowWhenBudgetZeroAndStoreChecksNegativeCounter(t *testing.T) {
	system := DefaultSystem(0, 512)
	if system.BudgetTokens != 512 || system.Handle.Budget("s").BudgetTokens != 512 {
		t.Fatalf("expected window fallback budget 512, got system=%d handle=%d", system.BudgetTokens, system.Handle.Budget("s").BudgetTokens)
	}
	store := NewStore(1000, 1000, fixedTokenCounter(-1), nil)
	if err := store.InjectMessage("a", abi.RuntimeInject, wire.TextMessage(wire.RoleUser, "hi")); err == nil {
		t.Fatal("expected negative token counter to return error")
	}
}
