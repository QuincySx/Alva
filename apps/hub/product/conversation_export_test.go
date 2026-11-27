// INPUT: Real private SQLite product history (a large synthetic session written through BeginTurn/Record/FinishTurn), a History-counting store wrapper, synthetic history entries and temporary data directories
// OUTPUT: F6 export regressions (paged forward reads only, Markdown/JSON content and order, no reasoning/tool input/output/credential markers/attachment paths, all-sessions scope, target rules, cancellation) and storage usage measurement
// POS: [L7 acceptance] No external model, credentials or user data is used
package product

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

type historyCountingStore struct {
	ServiceStore
	mu      sync.Mutex
	calls   int
	maxRead int
	limits  map[int]bool
}

func (c *historyCountingStore) History(ctx context.Context, id string, after uint64, limit int) ([]hub.HistoryEntry, error) {
	entries, err := c.ServiceStore.History(ctx, id, after, limit)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.limits[limit] = true
	c.maxRead = max(c.maxRead, len(entries))
	return entries, err
}

func exportFixture(t *testing.T) (*HubService, string) {
	t.Helper()
	return turnChangesFixture(t, &turnChangesEngine{action: func(context.Context, engine.Request) error { return nil }})
}

// writeExportTurn commits one Turn's history the way the Runtime does.
func writeExportTurn(t *testing.T, s *HubService, id, prompt string, events ...engine.Event) {
	t.Helper()
	claim, err := s.Store.BeginTurn(t.Context(), id, prompt)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if err = s.Store.Record(t.Context(), claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Store.FinishTurn(t.Context(), claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
}

var exportSecrets = []string{"sk-live-SECRET1", "OUTPUT-SECRET-2", "INPUT-SECRET-3", "PRIVATE-REASONING-4", "PRIVATE-BLOCK-5", "ERROR-DETAIL-6"}

func secretTurn(i int) (string, []engine.Event) {
	command := "curl -H 'Authorization: Bearer sk-live-SECRET1' https://example.invalid"
	return fmt.Sprintf("问题 %d", i), []engine.Event{
		{Kind: engine.SessionStarted, SessionID: "native-export"},
		{Kind: engine.ToolStart, ID: "call", Name: "shell", Input: json.RawMessage(`{"api_key":"INPUT-SECRET-3"}`), Display: &engine.ToolDisplay{Kind: engine.ToolCommand, Command: command}},
		{Kind: engine.ToolEnd, ID: "call", Name: "shell", Text: "OUTPUT-SECRET-2"},
		{Kind: engine.ReasoningDelta, ID: "thinking", Text: "PRIVATE-REASONING-4"},
		{Kind: engine.ContentBlock, ID: "block", Name: "reasoning", Text: "PRIVATE-BLOCK-5"},
		{Kind: engine.ToolStart, ID: "read", Name: "read_file", Display: &engine.ToolDisplay{Kind: engine.ToolRead, Path: "README.md"}},
		{Kind: engine.ToolEnd, ID: "read", Name: "read_file", Text: "OUTPUT-SECRET-2", IsError: true},
		{Kind: engine.Error, Text: "ERROR-DETAIL-6", Recoverable: true},
		{Kind: engine.Message, ID: "reply", Text: fmt.Sprintf("回答 %d", i)},
		{Kind: engine.Completed, SessionID: "native-export", Outcome: engine.Succeeded},
	}
}

type exportedJSON struct {
	Format   string `json:"format"`
	Version  int    `json:"version"`
	Sessions []struct {
		Session  exportSessionJSON `json:"session"`
		Messages []exportItem      `json:"messages"`
	} `json:"sessions"`
}

// F6: a long session is exported forward in the Message Stream's 128-entry
// pages, never read whole, and only conversation-visible text leaves.
func TestExportConversationsPagesALargeSessionAndKeepsOnlyVisibleText(t *testing.T) {
	s, root := exportFixture(t)
	session := createChangeSession(t, s, root)
	const turns = 240
	for i := range turns {
		prompt, events := secretTurn(i)
		writeExportTurn(t, s, session.ID, prompt, events...)
	}
	counting := &historyCountingStore{ServiceStore: s.Store, limits: map[int]bool{}}
	s.Store = counting
	out := t.TempDir()
	result, err := s.ExportConversations(t.Context(), ConversationExport{SessionID: session.ID, Markdown: true, JSON: true}, filepath.Join(out, "导出.md"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Sessions != 1 || result.Messages != 2*turns || result.Tools != 2*turns || len(result.Files) != 2 || result.Bytes <= 0 {
		t.Fatalf("result %+v", result)
	}
	entries := turns * 11 // input + ten events
	if counting.maxRead > exportHistoryPage || len(counting.limits) != 1 || !counting.limits[exportHistoryPage] || counting.calls < entries/exportHistoryPage {
		t.Fatalf("history not read in bounded pages: calls=%d max=%d limits=%v", counting.calls, counting.maxRead, counting.limits)
	}
	markdown, err := os.ReadFile(filepath.Join(out, "导出.md"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "导出.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"# Alva 会话导出", "## changes", "### 你 · ", "问题 0", "### Alva · ", "回答 239",
		"- 工具 · shell：[REDACTED]（完成）", "- 工具 · read_file：读取 README.md（失败）", "不含思考过程"} {
		if !strings.Contains(string(markdown), text) {
			t.Fatalf("Markdown misses %q", text)
		}
	}
	for _, secret := range exportSecrets {
		if strings.Contains(string(markdown), secret) || strings.Contains(string(data), secret) {
			t.Fatalf("export leaked %q", secret)
		}
	}
	var doc exportedJSON
	if err = json.Unmarshal(data, &doc); err != nil {
		t.Fatal("JSON export is not one valid document", err)
	}
	if doc.Format != "alva-conversations" || doc.Version != 1 || len(doc.Sessions) != 1 || doc.Sessions[0].Session.ID != session.ID {
		t.Fatalf("JSON header %+v", doc)
	}
	messages := doc.Sessions[0].Messages
	if len(messages) != 4*turns {
		t.Fatalf("%d JSON messages", len(messages))
	}
	first := messages[:4]
	if first[0].Role != "user" || first[0].Text != "问题 0" || first[0].Turn != 1 || first[0].Time == "" ||
		first[1].Role != "tool" || first[1].Tool != "shell" || first[1].Status != "completed" ||
		first[2].Role != "tool" || first[2].Summary != "读取 README.md" || first[2].Status != "failed" ||
		first[3].Role != "assistant" || first[3].Text != "回答 0" || first[3].Partial {
		t.Fatalf("first Turn exported out of order or incomplete: %+v", first)
	}
	if last := messages[len(messages)-1]; last.Text != "回答 239" || last.Turn != turns {
		t.Fatalf("last message %+v", last)
	}
	leftovers, _ := filepath.Glob(filepath.Join(out, ".alva-export-*"))
	if len(leftovers) != 0 {
		t.Fatal("temporary export files left behind", leftovers)
	}
}

func TestExportConversationsScopeTargetsAndCancellation(t *testing.T) {
	s, root := exportFixture(t)
	a := createChangeSession(t, s, root)
	writeExportTurn(t, s, a.ID, "第一个会话的问题", engine.Event{Kind: engine.Message, ID: "m", Text: "第一个回答"}, engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded})
	b, err := s.Create(t.Context(), "第二个会话", root)
	if err != nil {
		t.Fatal(err)
	}
	writeExportTurn(t, s, b.ID, "第二个会话的问题", engine.Event{Kind: engine.Message, ID: "m", Text: "第二个回答"}, engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded})
	gone, err := s.Create(t.Context(), "已删除的会话", root)
	if err != nil {
		t.Fatal(err)
	}
	writeExportTurn(t, s, gone.ID, "不该导出", engine.Event{Kind: engine.Message, ID: "m", Text: "不该导出"}, engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded})
	if err = s.Store.DeleteSession(t.Context(), gone.ID); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	// All sessions, Markdown, a name without extension: ".md" is added.
	result, err := s.ExportConversations(t.Context(), ConversationExport{Markdown: true}, filepath.Join(out, "全部"))
	if err != nil {
		t.Fatal(err)
	}
	all, _ := os.ReadFile(filepath.Join(out, "全部.md"))
	if result.Sessions != 2 || len(result.Files) != 1 || result.Files[0] != filepath.Join(out, "全部.md") ||
		!strings.Contains(string(all), "第一个回答") || !strings.Contains(string(all), "第二个回答") || !strings.Contains(string(all), "共 2 个会话") || strings.Contains(string(all), "不该导出") {
		t.Fatalf("all-sessions export %+v\n%s", result, all)
	}
	// The exact chosen file was confirmed by the save dialog and is replaced.
	chosen := filepath.Join(out, "one.json")
	if err = os.WriteFile(chosen, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ExportConversations(t.Context(), ConversationExport{SessionID: b.ID, JSON: true}, chosen); err != nil {
		t.Fatal(err)
	}
	var doc exportedJSON
	if data, _ := os.ReadFile(chosen); json.Unmarshal(data, &doc) != nil || len(doc.Sessions) != 1 || doc.Sessions[0].Session.Title != "第二个会话" {
		t.Fatalf("chosen file not replaced by the session export: %+v", doc)
	}
	// A derived sibling never replaces an existing file; nothing is written.
	if err = os.WriteFile(filepath.Join(out, "both.json"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ExportConversations(t.Context(), ConversationExport{Markdown: true, JSON: true}, filepath.Join(out, "both.md")); err == nil || !strings.Contains(err.Error(), "both.json 已存在") {
		t.Fatal("existing sibling not refused", err)
	}
	if _, err = os.Stat(filepath.Join(out, "both.md")); !os.IsNotExist(err) {
		t.Fatal("refused export wrote a file")
	}
	if data, _ := os.ReadFile(filepath.Join(out, "both.json")); string(data) != "keep" {
		t.Fatal("existing sibling replaced")
	}
	if _, err = s.ExportConversations(t.Context(), ConversationExport{SessionID: gone.ID, Markdown: true}, filepath.Join(out, "gone.md")); err == nil {
		t.Fatal("deleted session exported")
	}
	if _, err = s.ExportConversations(t.Context(), ConversationExport{SessionID: a.ID}, filepath.Join(out, "none.md")); err == nil {
		t.Fatal("export without a format accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.ExportConversations(ctx, ConversationExport{Markdown: true, JSON: true}, filepath.Join(out, "cancelled.md")); err == nil {
		t.Fatal("cancelled export reported success")
	}
	for _, pattern := range []string{"cancelled.*", ".alva-export-*"} {
		if left, _ := filepath.Glob(filepath.Join(out, pattern)); len(left) != 0 {
			t.Fatal("cancelled export left files", left)
		}
	}
}

func TestExportStreamUnfinishedRepliesInterjectionsAndAttachmentNames(t *testing.T) {
	var items []exportItem
	stream := exportStream{emit: func(item exportItem) error { items = append(items, item); return nil }, replies: map[string]*exportReply{}, tools: map[string]*exportTool{}}
	entries := []hub.HistoryEntry{
		{TurnID: "t1", TurnSequence: 1, Input: "看看这个", Time: 1, InputFiles: []engine.InputFile{{ID: "f", Name: "report.pdf", Path: "/private/secret/report.pdf", URI: "artifact://secret"}}, InputSkills: []engine.InputSkill{{Name: "review", Path: "/private/skills/review"}}},
		{AttemptID: "a1", Event: engine.Event{Kind: engine.MessageDelta, ID: "m", Text: "完成的"}},
		{AttemptID: "a1", Event: engine.Event{Kind: engine.MessageDelta, ID: "m", Text: "增量回复"}},
		{AttemptID: "a1", Event: engine.Event{Kind: engine.Completed, Outcome: engine.Succeeded}},
		{TurnID: "t2", TurnSequence: 2, Input: "再来"},
		{AttemptID: "a2", Event: engine.Event{Kind: engine.ToolStart, ID: "x", Name: "search", Display: &engine.ToolDisplay{Kind: engine.ToolSearch, Query: "TODO\nmore", Path: "src"}}},
		{AttemptID: "a2", Event: engine.Event{Kind: engine.InputDelivered, ID: "q", Text: "顺便看下测试"}},
		{AttemptID: "a2", Event: engine.Event{Kind: engine.MessageDelta, ID: "m", Text: "被停下的回复"}},
		{AttemptID: "a2", Event: engine.Event{Kind: engine.Completed, Outcome: engine.Cancelled}},
	}
	for _, entry := range entries {
		if err := stream.apply(entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.flush(""); err != nil {
		t.Fatal(err)
	}
	if len(items) != 6 {
		t.Fatalf("%d items: %+v", len(items), items)
	}
	if items[0].Role != "user" || strings.Join(items[0].Attachments, ",") != "report.pdf" || strings.Join(items[0].Skills, ",") != "review" {
		t.Fatalf("user item %+v", items[0])
	}
	if items[1].Text != "完成的增量回复" || items[1].Partial {
		t.Fatalf("succeeded delta-only reply %+v", items[1])
	}
	if items[3].Role != "user" || !items[3].Interjection || items[3].Text != "顺便看下测试" {
		t.Fatalf("interjection %+v", items[3])
	}
	if items[4].Text != "被停下的回复" || !items[4].Partial || items[5].Role != "tool" || items[5].Status != "unfinished" || items[5].Summary != "搜索 TODO …（src）" {
		t.Fatalf("cancelled attempt %+v %+v", items[4], items[5])
	}
	var markdown strings.Builder
	sink := &markdownExport{w: &markdown}
	for _, item := range items {
		if err := sink.item(item); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"附件：report.pdf", "技能：review", "### 你（插话）", "（回复未完成）", "- 工具 · search：搜索 TODO …（src）（未完成）"} {
		if !strings.Contains(markdown.String(), want) {
			t.Fatalf("Markdown misses %q:\n%s", want, markdown.String())
		}
	}
	if strings.Contains(markdown.String(), "/private/") || strings.Contains(markdown.String(), "artifact://") {
		t.Fatal("attachment location leaked")
	}
}

func TestMeasureStorageCountsAreasWithoutFollowingLinks(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, size int) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("product/product.sqlite", 100)
	write("native/native.sqlite", 200)
	write("turn-changes/blobs/a", 300)
	write("composer-files/x/original", 400)
	write("engines/codex/state", 500)
	write("managed-workers/w/file", 600)
	write("loose", 50)
	outside := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(outside, make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "engines", "link")); err != nil {
		t.Fatal(err)
	}
	usage, err := MeasureStorage(t.Context(), dir, StorageUsageEntries)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"sessions": 300, "savepoints": 300, "attachments": 400, "engines": 500, "other": 650}
	for _, area := range usage.Areas {
		if area.Bytes != want[area.Key] || area.Title == "" {
			t.Fatalf("area %s = %d, want %d", area.Key, area.Bytes, want[area.Key])
		}
	}
	if usage.Total != 2150 || usage.Partial || len(usage.Areas) != 5 {
		t.Fatalf("usage %+v", usage)
	}
	bounded, err := MeasureStorage(t.Context(), dir, 3)
	if err != nil || !bounded.Partial || bounded.Total > usage.Total {
		t.Fatal("entry budget not enforced", bounded, err)
	}
	if _, err = MeasureStorage(t.Context(), "", 10); err == nil {
		t.Fatal("missing data directory measured")
	}
}
