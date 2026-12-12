package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func searchAll(t *testing.T, s *Store, query string, limit int) []hub.MessageHit {
	t.Helper()
	var hits []hub.MessageHit
	cursor := hub.MessageSearchCursor{}
	for range 10000 {
		page, err := s.SearchMessages(context.Background(), query, cursor, limit)
		if err != nil {
			t.Fatal(err)
		}
		if page.Examined > messageSearchScanBudget || len(page.Hits) > limit {
			t.Fatalf("page broke its bounds: examined=%d hits=%d", page.Examined, len(page.Hits))
		}
		hits = append(hits, page.Hits...)
		if !page.HasMore {
			return hits
		}
		if page.Next.Before == 0 || cursor.Before != 0 && page.Next.Before >= cursor.Before {
			t.Fatalf("cursor did not move to older history: %+v after %+v", page.Next, cursor)
		}
		cursor = page.Next
	}
	t.Fatal("paging never ended")
	return nil
}

// bulkReplies commits final replies for one running attempt in a single
// transaction, the same rows Record writes; index runs the same in-transaction
// indexing, otherwise the rows wait for the backfill like pre-index history.
func bulkReplies(t testing.TB, s *Store, claim hub.Claim, texts []string, index bool) {
	t.Helper()
	err := s.transaction(context.Background(), func(tx *sql.Tx) error {
		for i, text := range texts {
			entry := hub.HistoryEntry{SessionID: claim.Session.ID, TurnID: claim.Turn.ID, AttemptID: claim.Attempt.ID, Time: now(), Event: engine.Event{Kind: engine.Message, ID: fmt.Sprint("bulk-", i), Text: text}}
			data, err := body(entry)
			if err != nil {
				return err
			}
			inserted, err := tx.Exec(`INSERT INTO hub_events(session,turn,attempt,data) VALUES(?,?,?,?)`, claim.Session.ID, claim.Turn.ID, claim.Attempt.ID, data)
			if err != nil {
				return err
			}
			if index {
				if err = indexInserted(context.Background(), tx, inserted, claim.Session.ID, claim.Turn.ID, hub.MessageRoleAssistant, text, entry.Time); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// legacyBeginTurn admits a Turn through today's code on a hand-built older
// database. Like legacyCreateSession, it lends the message index for this one
// call and removes it again, so the fixture keeps its older shape.
func legacyBeginTurn(t *testing.T, store *Store, id, prompt string) (hub.Claim, error) {
	t.Helper()
	ctx := t.Context()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = messageSearchSchema(ctx, tx); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	claim, beginErr := store.BeginTurn(ctx, id, prompt)
	dropMessageIndex(t, store.db, messageIndexTables...)
	return claim, beginErr
}

// messageIndexTables are every derived message-search table: the trigram
// index with its metadata and cursor, and the CJK index with its guard rows
// and cursor. cjkIndexTables are only the latter, what a database indexed by
// the trigram-only release lacks.
var (
	cjkIndexTables     = []string{"hub_message_cjk_fts", "hub_message_cjk_rows", "hub_message_cjk_state"}
	messageIndexTables = append([]string{"hub_message_fts", "hub_message_index", "hub_message_index_state"}, cjkIndexTables...)
)

func dropMessageIndex(t testing.TB, db *sql.DB, tables ...string) {
	t.Helper()
	for _, table := range tables {
		if _, err := db.Exec(`DROP TABLE ` + table); err != nil {
			t.Fatal(err)
		}
	}
}

func historyFingerprint(t *testing.T, s *Store) string {
	t.Helper()
	var count, size, sum int64
	if err := s.db.QueryRow(`SELECT count(*),coalesce(sum(length(data)),0),coalesce(sum(seq),0) FROM hub_events`).Scan(&count, &size, &sum); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%d/%d/%d", count, size, sum)
}

func indexRows(t *testing.T, s *Store, session string) int {
	t.Helper()
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM hub_message_index WHERE session=? OR ?=''`, session, session).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestMessageSearchUsesAContentlessFTS5TrigramIndex(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	var definition string
	if err := s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name='hub_message_fts'`).Scan(&definition); err != nil {
		t.Fatal("the message index is not an FTS5 table", err)
	}
	for _, want := range []string{"fts5", "trigram", "content=''", "contentless_delete=1"} {
		if !strings.Contains(definition, want) {
			t.Fatalf("message index definition %q lacks %q", definition, want)
		}
	}
	// The read connection registers the module too, or searches would fail.
	if _, err := s.list.Exec(`SELECT rowid FROM hub_message_fts WHERE hub_message_fts MATCH '"abc"' LIMIT 1`); err != nil {
		t.Fatal("read connection cannot use FTS5", err)
	}
}

func TestMessageSearchIndexesCommittedUserAndAssistantTextInTheSameTransaction(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	session, err := s.CreateSession(ctx, "登录排查", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.BeginComposerTurn(ctx, session.ID, "", hub.ComposerTurnInput{Prompt: "expanded prompt with 隐藏的系统增强", UserText: "登录接口一直超时，怎么办？"})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{
		{Kind: engine.SessionStarted, SessionID: "native-1"},
		{Kind: engine.ContentBlock, ID: "r", Name: "reasoning", Text: "私下推理：网关超时配置可能太短"},
		{Kind: engine.ToolStart, ID: "call", Name: "read_file", Input: []byte(`{"path":"gateway.yaml"}`)},
		{Kind: engine.ToolEnd, ID: "call", Name: "read_file", Text: "工具输出：timeout: 3s 网关超时配置"},
		{Kind: engine.MessageDelta, ID: "m", Text: "检查网关的"},
		{Kind: engine.Message, ID: "m", Text: "检查网关的超时配置。Gateway TIMEOUT is 3s; raise it."},
		{Kind: engine.Completed, SessionID: "native-1", Outcome: engine.Succeeded},
	} {
		if err = s.Record(ctx, claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.FinishTurn(ctx, claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
	// Indexed at commit: no backfill ran.
	if got := indexRows(t, s, session.ID); got != 2 {
		t.Fatalf("index holds %d rows, want the user's words and the final reply only", got)
	}
	hits := searchAll(t, s, "超时", 10)
	if len(hits) != 2 || hits[0].Role != hub.MessageRoleAssistant || hits[1].Role != hub.MessageRoleUser || hits[0].Sequence <= hits[1].Sequence {
		t.Fatalf("short query did not return reply then question, newest first: %+v", hits)
	}
	if hits[1].Snippet != "登录接口一直超时，怎么办？" || len(hits[1].Matches) != 1 || hits[1].Snippet[hits[1].Matches[0].Start:hits[1].Matches[0].End] != "超时" {
		t.Fatalf("user snippet/highlight wrong: %+v", hits[1])
	}
	if hits[0].Title != "登录排查" || hits[0].SessionID != session.ID || hits[0].TurnID != claim.Turn.ID || hits[0].Time == 0 || hits[0].Archived {
		t.Fatalf("hit metadata wrong: %+v", hits[0])
	}
	for _, query := range []string{"网关的超时", "gateway timeout", "GATEWAY", "raise it"} {
		hits = searchAll(t, s, query, 10)
		if len(hits) != 1 || hits[0].Role != hub.MessageRoleAssistant {
			t.Fatalf("%q did not find exactly the final reply: %+v", query, hits)
		}
		for _, span := range hits[0].Matches {
			if span.Start < 0 || span.End > len(hits[0].Snippet) || span.Start >= span.End {
				t.Fatalf("%q highlight out of snippet: %+v", query, hits[0])
			}
		}
	}
	// Reasoning, tool input/output, the expanded prompt and deltas are not message text.
	for _, query := range []string{"私下推理", "工具输出", "gateway.yaml", "隐藏的系统增强", "timeout: 3s"} {
		if hits = searchAll(t, s, query, 10); len(hits) != 0 {
			t.Fatalf("%q matched text that is not a committed user/assistant message: %+v", query, hits)
		}
	}
	// A failing commit leaves neither the event nor its index row.
	second, err := s.BeginComposerTurn(ctx, session.ID, "", hub.ComposerTurnInput{Prompt: "再试一次", UserText: "再试一次"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER fail_attempt BEFORE UPDATE ON hub_attempts BEGIN SELECT RAISE(ABORT,'fixture attempt write failure'); END`); err != nil {
		t.Fatal(err)
	}
	before := indexRows(t, s, "")
	if err = s.Record(ctx, second.Attempt.ID, engine.Event{Kind: engine.Message, ID: "lost", Text: "回滚的独特回复 rollback-marker"}, false); err == nil {
		t.Fatal("fixture failure did not fail the commit")
	}
	if indexRows(t, s, "") != before || len(searchAll(t, s, "rollback-marker", 10)) != 0 {
		t.Fatal("a rolled-back message left an index row")
	}
}

func TestMessageSearchPagesNewestFirstWithoutGapsOrRepeats(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	want := map[uint64]bool{}
	for index := range 3 {
		session, err := s.CreateSession(ctx, fmt.Sprintf("会话 %d", index), t.TempDir(), target("alva"))
		if err != nil {
			t.Fatal(err)
		}
		for turn := range 12 {
			turnReply(t, s, session.ID, hub.ComposerTurnInput{Prompt: fmt.Sprintf("问题 needle %d-%d", index, turn)}, "native", fmt.Sprintf("回答 %d-%d 无关", index, turn))
		}
	}
	entries, err := s.db.Query(`SELECT seq FROM hub_message_index WHERE role='user'`)
	if err != nil {
		t.Fatal(err)
	}
	for entries.Next() {
		var seq uint64
		if err = entries.Scan(&seq); err != nil {
			t.Fatal(err)
		}
		want[seq] = true
	}
	if err = errors.Join(entries.Err(), entries.Close()); err != nil || len(want) != 36 {
		t.Fatal("fixture index", len(want), err)
	}
	for _, query := range []string{"needle", "ne"} { // indexed and scanned paths
		hits := searchAll(t, s, query, 5)
		if len(hits) != 36 {
			t.Fatalf("%q paged %d hits, want 36", query, len(hits))
		}
		seen := map[uint64]bool{}
		for i, hit := range hits {
			if !want[hit.Sequence] || seen[hit.Sequence] || i > 0 && hit.Sequence >= hits[i-1].Sequence {
				t.Fatalf("%q page order/uniqueness broken at %d: %+v", query, i, hit)
			}
			seen[hit.Sequence] = true
		}
	}
	// Short words without a CJK character scan a fixed budget per page: rare
	// matches still page to the end, and a page may honestly come back empty
	// with more to read. Short CJK words go through the CJK index instead.
	session, err := s.CreateSession(ctx, "稀疏", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.BeginComposerTurn(ctx, session.ID, "", hub.ComposerTurnInput{Prompt: "填充", UserText: "填充"})
	if err != nil {
		t.Fatal(err)
	}
	texts := make([]string, 5000)
	for index := range texts {
		texts[index] = fmt.Sprintf("普通回复 %d", index)
		if index%1700 == 0 {
			texts[index] = fmt.Sprintf("稀有词 zq %d", index)
		}
	}
	bulkReplies(t, s, claim, texts, true)
	first, err := s.SearchMessages(ctx, "zq", hub.MessageSearchCursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if first.Examined != messageSearchScanBudget || !first.HasMore {
		t.Fatalf("short-word page did not stop at its scan budget: %+v", first)
	}
	if hits := searchAll(t, s, "zq", 10); len(hits) != 3 {
		t.Fatalf("budgeted scan lost rare matches: %d", len(hits))
	}
	if first, err = s.SearchMessages(ctx, "稀有", hub.MessageSearchCursor{}, 10); err != nil || first.Examined != 3 || first.HasMore || len(first.Hits) != 3 {
		t.Fatalf("a two-character Chinese word did not use the CJK index: %+v %v", first, err)
	}
	if hits := searchAll(t, s, "稀有词", 10); len(hits) != 3 {
		t.Fatalf("indexed lookup lost rare matches: %d", len(hits))
	}
}

func TestMessageSearchHonoursCancellationAndBounds(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	session, err := s.CreateSession(context.Background(), "取消", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	turnReply(t, s, session.ID, hub.ComposerTurnInput{Prompt: "cancel me please"}, "native", "ok")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if page, err := s.SearchMessages(ctx, "cancel", hub.MessageSearchCursor{}, 10); !errors.Is(err, context.Canceled) || len(page.Hits) != 0 {
		t.Fatalf("cancelled search returned %+v %v", page, err)
	}
	for _, bad := range []struct {
		query string
		limit int
	}{{"", 10}, {"   ", 10}, {strings.Repeat("x", 257), 10}, {"a b c d e f g h i", 10}, {"ok", 0}, {"ok", hub.MaxMessageSearchPage + 1}, {"\xff", 10}} {
		if _, err := s.SearchMessages(context.Background(), bad.query, hub.MessageSearchCursor{}, bad.limit); err == nil {
			t.Fatalf("unbounded search accepted: %q limit=%d", bad.query, bad.limit)
		}
	}
}

func TestMessageSearchForgetsSoftDeletedSessionsWithoutTouchingHistory(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	keep, err := s.CreateSession(ctx, "保留", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	gone, err := s.CreateSession(ctx, "删除", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	turnReply(t, s, keep.ID, hub.ComposerTurnInput{Prompt: "shared-term kept"}, "native-k", "reply kept")
	turnReply(t, s, gone.ID, hub.ComposerTurnInput{Prompt: "shared-term gone"}, "native-g", "reply gone")
	history := historyFingerprint(t, s)
	if err = s.DeleteSession(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	if indexRows(t, s, gone.ID) != 0 {
		t.Fatal("soft delete left the session's index rows")
	}
	var fts int
	if err = s.db.QueryRow(`SELECT count(*) FROM hub_message_fts WHERE hub_message_fts MATCH '"gone"'`).Scan(&fts); err != nil || fts != 0 {
		t.Fatal("soft delete left FTS entries", fts, err)
	}
	hits := searchAll(t, s, "shared-term", 10)
	if len(hits) != 1 || hits[0].SessionID != keep.ID {
		t.Fatalf("search still returned the deleted session: %+v", hits)
	}
	if historyFingerprint(t, s) != history {
		t.Fatal("deleting from the index changed history rows")
	}
	// Even an index row an older binary left behind is never a result, and the
	// backfill purges it.
	if _, err = s.db.Exec(`INSERT INTO hub_message_index(seq,session,turn,role,time) SELECT seq,session,coalesce(turn,''),'user',1 FROM hub_events WHERE session=? AND json_extract(data,'$.input')<>'' LIMIT 1`, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO hub_message_fts(rowid,body) SELECT seq,'shared-term gone' FROM hub_message_index WHERE session=?`, gone.ID); err != nil {
		t.Fatal(err)
	}
	if hits = searchAll(t, s, "shared-term", 10); len(hits) != 1 || hits[0].SessionID != keep.ID {
		t.Fatalf("stale index row of a deleted session surfaced: %+v", hits)
	}
	s.messagesPurged.Store(false)
	if _, err = s.BackfillMessageIndex(ctx, 64); err != nil {
		t.Fatal(err)
	}
	if indexRows(t, s, gone.ID) != 0 {
		t.Fatal("backfill did not purge the deleted session's leftover index rows")
	}
}

func TestMessageSearchFollowsTheCurrentVersionLine(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	session, claims := threeTurns(t, s)
	turnReply(t, s, session.ID, hub.ComposerTurnInput{Prompt: "two-edited", Line: &hub.LineFork{TurnID: claims[1].Turn.ID}}, "native-edit", "reply-edited")
	if hits := searchAll(t, s, "reply-two", 10); len(hits) != 0 {
		t.Fatalf("a message the current version hides was a result: %+v", hits)
	}
	if hits := searchAll(t, s, "reply-edited", 10); len(hits) != 1 {
		t.Fatalf("the current version's reply was not found: %+v", hits)
	}
	if hits := searchAll(t, s, "reply-one", 10); len(hits) != 1 {
		t.Fatalf("the shared history before the edit was not found: %+v", hits)
	}
	lines, err := s.Lines(ctx, session.ID)
	if err != nil || len(lines) != 2 {
		t.Fatal(lines, err)
	}
	if err = s.SelectLine(ctx, session.ID, lines[0].ID); err != nil {
		t.Fatal(err)
	}
	if hits := searchAll(t, s, "reply-two", 10); len(hits) != 1 {
		t.Fatalf("switching back did not bring the original reply back: %+v", hits)
	}
	if hits := searchAll(t, s, "reply-edited", 10); len(hits) != 0 {
		t.Fatalf("the now-hidden edit stayed a result: %+v", hits)
	}
}

func TestMessageSearchMarksSessionsOfArchivedConversationTabs(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	ctx := context.Background()
	archived, err := s.CreateSession(ctx, "已关闭的标签", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	open, err := s.CreateSession(ctx, "打开的标签", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	turnReply(t, s, archived.ID, hub.ComposerTurnInput{Prompt: "archived-term one"}, "n1", "ok")
	turnReply(t, s, open.ID, hub.ComposerTurnInput{Prompt: "archived-term two"}, "n2", "ok")
	if _, err = s.db.Exec(`INSERT INTO hub_developer_repositories(id,path,common_dir,created,data) VALUES('repo','/r','/r/.git',1,'{}')`); err != nil {
		t.Fatal(err)
	}
	tabs := fmt.Sprintf(`{"tabs":[{"id":"a","session_id":%q,"title":"x","created_at":1,"archived":true},{"id":"b","session_id":%q,"title":"y","created_at":1}]}`, archived.ID, open.ID)
	if _, err = s.db.Exec(`INSERT INTO hub_conversation_tab_sets(repository,path,revision,data) VALUES('repo','/r',1,?)`, []byte(tabs)); err != nil {
		t.Fatal(err)
	}
	hits := searchAll(t, s, "archived-term", 10)
	if len(hits) != 2 {
		t.Fatalf("archived sessions must stay searchable: %+v", hits)
	}
	for _, hit := range hits {
		if hit.Archived != (hit.SessionID == archived.ID) {
			t.Fatalf("archived mark wrong: %+v", hit)
		}
	}
	marks, err := s.ArchivedSessions(ctx, []string{archived.ID, open.ID, "missing"})
	if err != nil || !marks[archived.ID] || marks[open.ID] || len(marks) != 1 {
		t.Fatal("archived lookup", marks, err)
	}
	if _, err = s.ArchivedSessions(ctx, make([]string, maxArchivedLookup+1)); err == nil {
		t.Fatal("unbounded archived lookup accepted")
	}
}

func TestMessageBackfillYieldsWriterOnDenseHistoryAndResumesBothIndexes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newStore(t)
	session, err := s.CreateSession(ctx, "密集历史", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.BeginComposerTurn(ctx, session.ID, "", hub.ComposerTurnInput{Prompt: "开始", UserText: "开始"})
	if err != nil {
		t.Fatal(err)
	}
	const messages = 550
	want := indexRows(t, s, session.ID) + messages
	if err := s.transaction(ctx, func(tx *sql.Tx) error {
		for i := range messages {
			event := engine.Event{Kind: engine.Message, ID: fmt.Sprint("m", i), Text: fmt.Sprintf("消息 %d", i)}
			data, err := body(hub.HistoryEntry{SessionID: session.ID, TurnID: claim.Turn.ID, AttemptID: claim.Attempt.ID, Time: now(), Event: event})
			if err != nil {
				return err
			}
			if _, err = tx.Exec(`INSERT INTO hub_events(session,turn,attempt,data) VALUES(?,?,?,?)`, session.ID, claim.Turn.ID, claim.Attempt.ID, data); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		var scanned uint64
		for i := range 5 {
			p, err := s.BackfillMessageIndex(ctx, 2048)
			if err != nil || p.Scanned <= scanned || (i == 0 && p.Done) {
				t.Fatalf("dense batch %d did not yield and advance: %+v, %v", i, p, err)
			}
			scanned = p.Scanned
			if p.Done {
				if p.Scanned != p.Total || indexRows(t, s, session.ID) != want || cjkRows(t, s, session.ID) != want {
					t.Fatalf("lost or duplicated an indexed message at %+v", p)
				}
				return
			}
		}
		t.Fatal("index did not catch up")
	}
	check()
	dropMessageIndex(t, s.db, cjkIndexTables...)
	if err := s.transaction(ctx, func(tx *sql.Tx) error { return messageSearchSchema(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestMessageBackfillPausesBeforeExceedingTheTextBudget(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := newStore(t)
	session, err := s.CreateSession(ctx, "大段文本", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	// The history remains after soft deletion. It counts against the
	// in-memory text budget, but must never reach the FTS tables.
	// Each event fits the product's 128 KiB metadata cap. The eleventh
	// message belongs to the next transaction.
	text := strings.Repeat("x", 100<<10)
	for range 11 {
		data, err := body(hub.HistoryEntry{SessionID: session.ID, Event: engine.Event{Kind: engine.Message, Text: text}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.db.ExecContext(ctx, `INSERT INTO hub_events(session,data) VALUES(?,?)`, session.ID, data); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.DeleteSession(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	for _, through := range []uint64{10, 11} {
		p, err := s.BackfillMessageIndex(ctx, 2048)
		if err != nil || p.Scanned != through || p.Done != (through == 11) || indexRows(t, s, session.ID) != 0 {
			t.Fatalf("expected a text boundary after %d: %+v, %v", through, p, err)
		}
	}
}

func TestMessageBackfillIndexesExistingHistoryResumablyWithoutChangingIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.CreateSession(ctx, "旧历史", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := s.CreateSession(ctx, "已删除", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	for turn := range 6 {
		turnReply(t, s, session.ID, hub.ComposerTurnInput{Prompt: fmt.Sprintf("old-question %d", turn)}, "native", fmt.Sprintf("old-answer %d", turn))
	}
	turnReply(t, s, deleted.ID, hub.ComposerTurnInput{Prompt: "old-question deleted"}, "native-d", "old-answer deleted")
	if err = s.DeleteSession(ctx, deleted.ID); err != nil {
		t.Fatal(err)
	}
	// Make this a database written before the index existed.
	dropMessageIndex(t, s.db, messageIndexTables...)
	history := historyFingerprint(t, s)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if hits := searchAll(t, s, "old-question", 10); len(hits) != 0 {
		t.Fatal("index claimed history it had not backfilled", hits)
	}
	progress, err := s.BackfillMessageIndex(ctx, 5)
	if err != nil || progress.Done || progress.Scanned != 5 || progress.Total < 20 {
		t.Fatalf("first bounded batch: %+v %v", progress, err)
	}
	// Resume across a restart from the durable cursor.
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var last uint64
	for range 100 {
		if progress, err = s.BackfillMessageIndex(ctx, 5); err != nil {
			t.Fatal(err)
		}
		if progress.Scanned <= last && !progress.Done {
			t.Fatalf("backfill did not advance: %+v", progress)
		}
		last = progress.Scanned
		if progress.Done {
			break
		}
	}
	if !progress.Done || progress.Scanned != progress.Total {
		t.Fatalf("backfill never finished: %+v", progress)
	}
	if hits := searchAll(t, s, "old-question", 10); len(hits) != 6 {
		t.Fatalf("backfilled questions: %d", len(hits))
	}
	if hits := searchAll(t, s, "old-answer", 10); len(hits) != 6 {
		t.Fatalf("backfilled answers: %d", len(hits))
	}
	if indexRows(t, s, deleted.ID) != 0 {
		t.Fatal("backfill indexed a soft-deleted session")
	}
	// A further pass is a cheap no-op, and new commits index themselves.
	if again, err := s.BackfillMessageIndex(ctx, 5); err != nil || !again.Done || again.Scanned != progress.Scanned {
		t.Fatalf("finished backfill moved: %+v %v", again, err)
	}
	if historyFingerprint(t, s) != history {
		t.Fatal("backfill changed history rows")
	}
	turnReply(t, s, session.ID, hub.ComposerTurnInput{Prompt: "fresh-question"}, "native", "fresh")
	if hits := searchAll(t, s, "fresh-question", 10); len(hits) != 1 {
		t.Fatal("a new commit after backfill was not indexed")
	}
	if _, err = s.BackfillMessageIndex(ctx, 0); err == nil {
		t.Fatal("unbounded backfill batch accepted")
	}
}
