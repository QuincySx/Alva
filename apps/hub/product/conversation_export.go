// INPUT: Saved product sessions (one by ID or every ordinary one via keyset pages), committed history read forward in 128-entry pages, the shared tool-view fold, the record redaction policy and a path the user chose in a native save dialog
// OUTPUT: ConversationExport/ConversationExportResult and HubService.ExportConversations writing Markdown and/or JSON of product-visible text: user and assistant text, one line per tool call, attachment and Skill names
// POS: [L7 Hub product] Native-only explicit export; streams page by page, never reads reasoning, tool input/output, settings, credentials or native records, and HTTP must never pass a client path to it
package product

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/redaction"
)

// ConversationExport selects what to export. SessionID names one saved
// conversation; empty exports every saved ordinary conversation. At least one
// format is required.
type ConversationExport struct {
	SessionID string
	Markdown  bool
	JSON      bool
}

// ConversationExportResult reports what was really written.
type ConversationExportResult struct {
	Files    []string
	Sessions int
	Messages int // user and assistant messages
	Tools    int // tool-call lines
	Bytes    int64
}

const (
	exportHistoryPage = 128 // the same page the Message Stream reads
	exportSessionPage = 64
	exportMaxSessions = 50000
	// Unfinished replies and tool calls wait for their end; past these bounds
	// the oldest is written as unfinished instead of growing memory.
	exportPendingBytes = 8 << 20
	exportPendingTools = 256
	exportToolRunes    = 200
	exportNote         = "导出内容是对话里可见的文字：你的消息、Alva 的回复、每次工具调用一行摘要和附件名称；不含思考过程、工具原始输入输出、设置或凭据。"
)

// ExportConversations writes the selected conversations to path, the file the
// user chose in the native save dialog (that dialog already confirmed replacing
// it). With both formats, path names the Markdown file and a sibling with the
// same base name and .json is written next to it; a sibling or an added
// extension never replaces an existing file. Files appear only complete: each
// is streamed to a temporary file in the same folder and renamed at the end.
func (s *HubService) ExportConversations(ctx context.Context, request ConversationExport, path string) (ConversationExportResult, error) {
	var result ConversationExportResult
	if !request.Markdown && !request.JSON {
		return result, errors.New("至少选择一种导出格式")
	}
	targets, err := exportTargets(request, path)
	if err != nil {
		return result, err
	}
	sessions, err := s.exportSessions(ctx, request.SessionID)
	if err != nil {
		return result, err
	}
	var sinks []exportSink
	var files []*exportFile
	defer func() {
		for _, f := range files {
			f.discard()
		}
	}()
	for _, target := range targets {
		f, err := createExportFile(target.path, target.replace)
		if err != nil {
			return result, err
		}
		files = append(files, f)
		if target.json {
			sinks = append(sinks, &jsonExport{w: f.w})
		} else {
			sinks = append(sinks, &markdownExport{w: f.w})
		}
	}
	exported := time.Now()
	for _, sink := range sinks {
		if err = sink.begin(exported, len(sessions)); err != nil {
			return result, err
		}
	}
	for _, session := range sessions {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		for _, sink := range sinks {
			if err = sink.session(session); err != nil {
				return result, err
			}
		}
		emit := func(item exportItem) error {
			if item.Role == "tool" {
				result.Tools++
			} else {
				result.Messages++
			}
			for _, sink := range sinks {
				if err := sink.item(item); err != nil {
					return err
				}
			}
			return nil
		}
		if err = s.exportHistory(ctx, session.ID, emit); err != nil {
			return result, err
		}
		for _, sink := range sinks {
			if err = sink.endSession(); err != nil {
				return result, err
			}
		}
		result.Sessions++
	}
	for _, sink := range sinks {
		if err = sink.end(); err != nil {
			return result, err
		}
	}
	for _, f := range files {
		if err = f.commit(); err != nil {
			return result, err
		}
		result.Files = append(result.Files, f.path)
		result.Bytes += f.bytes
	}
	files = nil
	return result, ctx.Err()
}

type exportTarget struct {
	path          string
	json, replace bool
}

// exportTargets derives the files from the chosen path. Only the exact chosen
// path may replace an existing file; the save dialog asked about that one.
func exportTargets(request ConversationExport, path string) ([]exportTarget, error) {
	if path == "" || !filepath.IsAbs(path) {
		return nil, errors.New("导出位置必须是完整路径")
	}
	path = filepath.Clean(path)
	extension := filepath.Ext(path)
	known := strings.EqualFold(extension, ".md") || strings.EqualFold(extension, ".markdown") || strings.EqualFold(extension, ".json")
	pick := func(json bool, suffix string) exportTarget {
		if !request.Markdown || !request.JSON {
			if extension == "" {
				return exportTarget{path: path + suffix, json: json}
			}
			return exportTarget{path: path, json: json, replace: true}
		}
		base := path
		if known {
			base = strings.TrimSuffix(path, extension)
		}
		target := exportTarget{path: base + suffix, json: json}
		target.replace = target.path == path
		return target
	}
	var targets []exportTarget
	if request.Markdown {
		targets = append(targets, pick(false, ".md"))
	}
	if request.JSON {
		targets = append(targets, pick(true, ".json"))
	}
	for _, target := range targets {
		info, err := os.Stat(filepath.Dir(target.path))
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("导出文件夹不存在：%s", filepath.Dir(target.path))
		}
		if _, err = os.Lstat(target.path); err == nil && !target.replace {
			return nil, fmt.Errorf("%s 已存在，未导出；请换一个文件名", filepath.Base(target.path))
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return targets, nil
}

func (s *HubService) exportSessions(ctx context.Context, id string) ([]hub.Session, error) {
	if id != "" {
		detail, err := s.Store.Detail(ctx, id)
		if err != nil {
			return nil, err
		}
		if detail.Session.ID != id || detail.Session.DeletedAt != 0 {
			return nil, hub.ErrNotFound
		}
		return []hub.Session{detail.Session}, nil
	}
	// Collect the small metadata first so a conversation updated during the
	// export cannot move between keyset pages and be skipped or repeated.
	var sessions []hub.Session
	seen := map[string]bool{}
	cursor := hub.SessionCursor{}
	for {
		page, err := s.Store.PageSessions(ctx, "", cursor, exportSessionPage)
		if err != nil {
			return nil, err
		}
		for _, session := range page.Sessions {
			if !seen[session.ID] && session.DeletedAt == 0 {
				seen[session.ID] = true
				sessions = append(sessions, session)
			}
		}
		if len(sessions) > exportMaxSessions {
			return nil, fmt.Errorf("会话超过 %d 个，请逐个导出", exportMaxSessions)
		}
		if !page.HasMore || len(page.Sessions) == 0 {
			return sessions, nil
		}
		cursor = page.Next
	}
}

// exportHistory reads one conversation forward, one bounded page at a time,
// and hands each finished item to emit; nothing holds the whole history.
func (s *HubService) exportHistory(ctx context.Context, id string, emit func(exportItem) error) error {
	stream := exportStream{emit: emit, replies: map[string]*exportReply{}, tools: map[string]*exportTool{}}
	var after uint64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := s.Store.History(ctx, id, after, exportHistoryPage)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err = stream.apply(entry); err != nil {
				return err
			}
		}
		if len(entries) < exportHistoryPage {
			return stream.flush("")
		}
		after = entries[len(entries)-1].Sequence
	}
}

// exportItem is one exported line of a conversation. It is also the JSON
// shape of a message.
type exportItem struct {
	Role         string   `json:"role"` // user, assistant or tool
	Time         string   `json:"time,omitempty"`
	Turn         uint64   `json:"turn,omitempty"`
	Text         string   `json:"text,omitempty"`
	Interjection bool     `json:"interjection,omitempty"`
	Attachments  []string `json:"attachments,omitempty"`
	Skills       []string `json:"skills,omitempty"`
	Tool         string   `json:"tool,omitempty"`
	Summary      string   `json:"summary,omitempty"`
	Status       string   `json:"status,omitempty"` // tool: completed, failed or unfinished
	// Partial: the reply ended before its final message. Truncated: history
	// keeps only a bounded prefix of this text.
	Partial   bool  `json:"partial,omitempty"`
	Truncated bool  `json:"truncated,omitempty"`
	at        int64 // milliseconds, for Markdown headings
}

type exportReply struct {
	item    exportItem
	text    strings.Builder
	attempt string
}

type exportTool struct {
	item    exportItem
	view    *ToolView
	attempt string
}

type exportStream struct {
	emit       func(exportItem) error
	replies    map[string]*exportReply
	replyOrder []string
	pending    int
	tools      map[string]*exportTool
	toolOrder  []string
}

func stamp(item *exportItem, entry hub.HistoryEntry) {
	item.Turn, item.at = entry.TurnSequence, entry.Time
	if entry.Time > 0 {
		item.Time = time.UnixMilli(entry.Time).Local().Format(time.RFC3339)
	}
}

func (x *exportStream) apply(entry hub.HistoryEntry) error {
	if entry.Timeline != nil {
		return nil // product notices and audit facts are not conversation text
	}
	if entry.Input != "" || len(entry.InputFiles) > 0 {
		// A new Turn: whatever the previous Turns left open ends here.
		if err := x.flush(""); err != nil {
			return err
		}
		item := exportItem{Role: "user", Text: entry.Input}
		for _, file := range entry.InputFiles {
			item.Attachments = append(item.Attachments, oneLine(file.Name, 256))
		}
		for _, skill := range entry.InputSkills {
			item.Skills = append(item.Skills, oneLine(skill.Name, 128))
		}
		stamp(&item, entry)
		return x.emit(item)
	}
	event := entry.Event
	key := entry.AttemptID + "/" + event.ID
	switch event.Kind {
	case engine.InputDelivered:
		item := exportItem{Role: "user", Text: event.Text, Interjection: true}
		stamp(&item, entry)
		return x.emit(item)
	case engine.MessageDelta:
		reply := x.replies[key]
		if reply == nil {
			reply = &exportReply{item: exportItem{Role: "assistant"}, attempt: entry.AttemptID}
			stamp(&reply.item, entry)
			x.replies[key] = reply
			x.replyOrder = append(x.replyOrder, key)
		}
		reply.text.WriteString(event.Text)
		x.pending += len(event.Text)
		for x.pending > exportPendingBytes && len(x.replyOrder) > 0 {
			if err := x.flushReply(x.replyOrder[0], true); err != nil {
				return err
			}
		}
	case engine.Message:
		item := exportItem{Role: "assistant", Text: event.Text, Truncated: event.Truncated}
		if reply := x.replies[key]; reply != nil {
			item.Time, item.Turn, item.at = reply.item.Time, reply.item.Turn, reply.item.at
			x.dropReply(key)
		} else {
			stamp(&item, entry)
		}
		return x.emit(item)
	case engine.ToolStart, engine.ToolEnd:
		tool := x.tools[key]
		if tool == nil {
			tool = &exportTool{item: exportItem{Role: "tool"}, attempt: entry.AttemptID}
			stamp(&tool.item, entry)
			x.tools[key] = tool
			x.toolOrder = append(x.toolOrder, key)
		}
		tool.view = foldToolView(tool.view, event.Name, event)
		if event.Kind == engine.ToolEnd {
			tool.item.Status = "completed"
			if event.IsError {
				tool.item.Status = "failed"
			}
			return x.flushTool(key)
		}
		for len(x.toolOrder) > exportPendingTools {
			if err := x.flushTool(x.toolOrder[0]); err != nil {
				return err
			}
		}
	case engine.Completed:
		// The attempt ended: a reply without its final message is complete
		// only when the attempt succeeded; open tool calls never finished.
		for _, key := range append([]string(nil), x.replyOrder...) {
			if x.replies[key].attempt == entry.AttemptID {
				if err := x.flushReply(key, event.Outcome != engine.Succeeded); err != nil {
					return err
				}
			}
		}
		return x.flush(entry.AttemptID)
	}
	return nil
}

// flush writes every open reply (as partial) and tool call (as unfinished),
// or only those of one attempt when attempt is set.
func (x *exportStream) flush(attempt string) error {
	for _, key := range append([]string(nil), x.replyOrder...) {
		if attempt == "" || x.replies[key].attempt == attempt {
			if err := x.flushReply(key, true); err != nil {
				return err
			}
		}
	}
	for _, key := range append([]string(nil), x.toolOrder...) {
		if attempt == "" || x.tools[key].attempt == attempt {
			if err := x.flushTool(key); err != nil {
				return err
			}
		}
	}
	return nil
}

func (x *exportStream) dropReply(key string) {
	reply := x.replies[key]
	x.pending -= reply.text.Len()
	delete(x.replies, key)
	for i, k := range x.replyOrder {
		if k == key {
			x.replyOrder = append(x.replyOrder[:i], x.replyOrder[i+1:]...)
			break
		}
	}
}

func (x *exportStream) flushReply(key string, partial bool) error {
	reply := x.replies[key]
	item := reply.item
	item.Text, item.Partial = reply.text.String(), partial
	x.dropReply(key)
	return x.emit(item)
}

func (x *exportStream) flushTool(key string) error {
	tool := x.tools[key]
	delete(x.tools, key)
	for i, k := range x.toolOrder {
		if k == key {
			x.toolOrder = append(x.toolOrder[:i], x.toolOrder[i+1:]...)
			break
		}
	}
	item := tool.item
	if item.Status == "" {
		item.Status = "unfinished"
	}
	if tool.view != nil {
		item.Tool = oneLine(tool.view.Name, 128)
		item.Summary = exportToolSummary(tool.view.ToolDisplay)
	}
	if item.Tool == "" {
		item.Tool = "工具"
	}
	return x.emit(item)
}

// exportToolSummary is the one line a tool call becomes: what it acted on,
// never its input or output. Known credential markers blank the whole line.
func exportToolSummary(d engine.ToolDisplay) string {
	text := ""
	switch d.Kind {
	case engine.ToolCommand:
		text = "运行 " + exportFirstLine(d.Command)
	case engine.ToolRead:
		text = "读取 " + d.Path
	case engine.ToolEdit:
		text = "修改 " + d.Path
		if d.Files > 1 {
			text += fmt.Sprintf(" 等 %d 个文件", d.Files)
		}
	case engine.ToolSearch:
		text = "搜索 " + exportFirstLine(d.Query)
		if d.Path != "" {
			text += "（" + d.Path + "）"
		}
	case engine.ToolSubagent:
		text = "子 Agent：" + exportFirstLine(d.Task)
	case engine.ToolTodo:
		text = "更新待办"
	}
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return oneLine((*redaction.Redactor)(nil).Text(text), exportToolRunes)
}

func exportFirstLine(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		return text[:i] + " …"
	}
	return text
}

// oneLine removes control characters and bounds text to limit runes.
func oneLine(text string, limit int) string {
	var b strings.Builder
	count := 0
	for _, r := range text {
		if r == utf8.RuneError || r < 0x20 || r == 0x7f || r == ' ' || r == ' ' {
			r = ' '
		}
		if count == limit {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

type exportSink interface {
	begin(time.Time, int) error
	session(hub.Session) error
	item(exportItem) error
	endSession() error
	end() error
}

func localTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04")
}

type markdownExport struct {
	w        io.Writer
	listOpen bool
}

func (m *markdownExport) write(parts ...string) error {
	for _, part := range parts {
		if _, err := io.WriteString(m.w, part); err != nil {
			return err
		}
	}
	return nil
}

func (m *markdownExport) begin(at time.Time, sessions int) error {
	return m.write("# Alva 会话导出\n\n", fmt.Sprintf("导出时间：%s · 共 %d 个会话\n\n", at.Format("2006-01-02 15:04"), sessions), "> ", exportNote, "\n\n")
}

func (m *markdownExport) session(s hub.Session) error {
	title := oneLine(s.Title, 200)
	if title == "" {
		title = "新任务"
	}
	lines := []string{"---\n\n## ", title, "\n\n"}
	if s.Workspace != "" {
		lines = append(lines, "- 目录：", oneLine(s.Workspace, 1024), "\n")
	}
	lines = append(lines, "- 创建：", localTime(s.CreatedAt), " · 最近更新：", localTime(s.UpdatedAt), "\n- 会话 ID：", s.ID, "\n\n")
	m.listOpen = false
	return m.write(lines...)
}

func (m *markdownExport) item(item exportItem) error {
	if item.Role == "tool" {
		line := "- 工具 · " + item.Tool
		if item.Summary != "" {
			line += "：" + item.Summary
		}
		status := map[string]string{"completed": "完成", "failed": "失败"}[item.Status]
		if status == "" {
			status = "未完成"
		}
		m.listOpen = true
		return m.write(line, "（", status, "）\n")
	}
	if m.listOpen {
		m.listOpen = false
		if err := m.write("\n"); err != nil {
			return err
		}
	}
	who := "Alva"
	if item.Role == "user" {
		who = "你"
		if item.Interjection {
			who = "你（插话）"
		}
	}
	heading := "### " + who
	if when := localTime(item.at); when != "" {
		heading += " · " + when
	}
	parts := []string{heading, "\n\n"}
	if text := strings.TrimRight(item.Text, "\n"); text != "" {
		parts = append(parts, text, "\n\n")
	}
	if len(item.Attachments) > 0 {
		parts = append(parts, "附件：", strings.Join(item.Attachments, "、"), "\n\n")
	}
	if len(item.Skills) > 0 {
		parts = append(parts, "技能：", strings.Join(item.Skills, "、"), "\n\n")
	}
	if item.Truncated {
		parts = append(parts, "（正文过长，记录里只保存了开头部分）\n\n")
	}
	if item.Partial {
		parts = append(parts, "（回复未完成）\n\n")
	}
	return m.write(parts...)
}

func (m *markdownExport) endSession() error {
	if m.listOpen {
		m.listOpen = false
		return m.write("\n")
	}
	return nil
}

func (m *markdownExport) end() error { return nil }

// jsonExport streams one JSON document:
// {"format":"alva-conversations","version":1,...,"sessions":[{"session":{...},"messages":[...]}]}
type jsonExport struct {
	w                       io.Writer
	firstSession, firstItem bool
}

type exportSessionJSON struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Workspace string `json:"workspace,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func marshalExport(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}

func (j *jsonExport) write(parts ...[]byte) error {
	for _, part := range parts {
		if _, err := j.w.Write(part); err != nil {
			return err
		}
	}
	return nil
}

func (j *jsonExport) begin(at time.Time, _ int) error {
	header, err := marshalExport(struct {
		Format     string `json:"format"`
		Version    int    `json:"version"`
		ExportedAt string `json:"exported_at"`
		Note       string `json:"note"`
	}{"alva-conversations", 1, at.Format(time.RFC3339), exportNote})
	if err != nil {
		return err
	}
	j.firstSession = true
	return j.write(header[:len(header)-1], []byte(",\"sessions\":["))
}

func (j *jsonExport) session(s hub.Session) error {
	value := exportSessionJSON{ID: s.ID, Title: s.Title, Workspace: s.Workspace}
	if s.CreatedAt > 0 {
		value.CreatedAt = time.UnixMilli(s.CreatedAt).Local().Format(time.RFC3339)
	}
	if s.UpdatedAt > 0 {
		value.UpdatedAt = time.UnixMilli(s.UpdatedAt).Local().Format(time.RFC3339)
	}
	data, err := marshalExport(value)
	if err != nil {
		return err
	}
	separator := []byte(",\n")
	if j.firstSession {
		separator = []byte("\n")
	}
	j.firstSession, j.firstItem = false, true
	return j.write(separator, []byte("{\"session\":"), data, []byte(",\"messages\":["))
}

func (j *jsonExport) item(item exportItem) error {
	data, err := marshalExport(item)
	if err != nil {
		return err
	}
	separator := []byte(",\n")
	if j.firstItem {
		separator = []byte("\n")
	}
	j.firstItem = false
	return j.write(separator, data)
}

func (j *jsonExport) endSession() error {
	return j.write([]byte("\n]}"))
}

func (j *jsonExport) end() error {
	return j.write([]byte("\n]}\n"))
}

// exportFile streams to a private temporary file beside its target and
// publishes it only on commit.
type exportFile struct {
	path, temp string
	replace    bool
	file       *os.File
	w          *bufio.Writer
	counter    *countingWriter
	bytes      int64
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func createExportFile(path string, replace bool) (*exportFile, error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".alva-export-*.tmp")
	if err != nil {
		return nil, err
	}
	counter := &countingWriter{w: file}
	return &exportFile{path: path, temp: file.Name(), replace: replace, file: file, counter: counter, w: bufio.NewWriterSize(counter, 64<<10)}, nil
}

func (f *exportFile) commit() error {
	err := errors.Join(f.w.Flush(), f.file.Sync(), f.file.Close())
	f.file = nil
	if err != nil {
		return err
	}
	f.bytes = f.counter.n
	if f.replace {
		err = os.Rename(f.temp, f.path)
	} else if err = os.Link(f.temp, f.path); err == nil {
		// Link refuses an existing name, so a sibling never replaces a file
		// that appeared after the check.
		err = os.Remove(f.temp)
	}
	if err != nil {
		return err
	}
	f.temp = ""
	return nil
}

func (f *exportFile) discard() {
	if f.file != nil {
		_ = f.file.Close()
		f.file = nil
	}
	if f.temp != "" {
		_ = os.Remove(f.temp)
		f.temp = ""
	}
}
