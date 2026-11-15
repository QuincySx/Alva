// INPUT: A real private SQLite product store filled with a synthetic multi-session history (replies plus large tool outputs) written before the index
// OUTPUT: Backfill and CJK catch-up throughput, index size against message text, and per-page search latency for trigram, CJK, rare, missing, deep-paged, non-adjacent and scanned queries, with bounded-time assertions
// POS: [L7 Hub product storage test] Performance sanity gate; ALVA_SEARCH_PERF_MESSAGES scales the history for documented numbers
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestMessageSearchStaysBoundedOnALargeSyntheticHistory(t *testing.T) {
	messages := 20000
	if raw := os.Getenv("ALVA_SEARCH_PERF_MESSAGES"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1000 {
			t.Fatal("ALVA_SEARCH_PERF_MESSAGES must be an integer >= 1000")
		}
		messages = value
	}
	s := newStore(t)
	ctx := context.Background()
	const sessions = 40
	words := []string{"部署", "回滚", "网关", "缓存", "数据库", "迁移", "权限", "日志", "kubernetes", "latency", "retry", "timeout", "租户", "索引", "队列", "证书"}
	tool := strings.Repeat("tool output line that is not message text 工具输出 ", 40) // ~2.4 KiB
	started := time.Now()
	var bytes int64
	for index := range sessions {
		session, err := s.CreateSession(ctx, fmt.Sprintf("合成会话 %02d", index), t.TempDir(), target("alva"))
		if err != nil {
			t.Fatal(err)
		}
		claim, err := s.BeginComposerTurn(ctx, session.ID, "", hub.ComposerTurnInput{Prompt: "开始", UserText: "开始"})
		if err != nil {
			t.Fatal(err)
		}
		per := messages / sessions
		for from := 0; from < per; from += 2000 {
			err = s.transaction(ctx, func(tx *sql.Tx) error {
				for i := from; i < min(per, from+2000); i++ {
					n := index*per + i
					text := fmt.Sprintf("第 %d 条：%s 之后检查 %s 和 %s，编号 %d。", n, words[n%len(words)], words[(n/3)%len(words)], words[(n/7)%len(words)], n)
					if n%9973 == 0 {
						text += " 罕见标记 zebra-quartz"
					}
					for _, event := range []engine.Event{
						{Kind: engine.ToolEnd, ID: fmt.Sprint("t", i), Name: "fixture", Text: tool},
						{Kind: engine.Message, ID: fmt.Sprint("m", i), Text: text},
					} {
						data, err := body(hub.HistoryEntry{SessionID: session.ID, TurnID: claim.Turn.ID, AttemptID: claim.Attempt.ID, Time: now(), Event: event})
						if err != nil {
							return err
						}
						bytes += int64(len(data))
						if _, err = tx.Exec(`INSERT INTO hub_events(session,turn,attempt,data) VALUES(?,?,?,?)`, session.ID, claim.Turn.ID, claim.Attempt.ID, data); err != nil {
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
	}
	t.Logf("synthetic history: %d messages + %d tool outputs, %.1f MiB of event rows, written in %v", messages, messages, float64(bytes)/(1<<20), time.Since(started).Round(time.Millisecond))
	// used is the space pages in use take (freed pages excluded), so dropping
	// a table shows up immediately.
	used := func() int64 {
		var count, free, size int64
		if err := s.db.QueryRow(`SELECT (SELECT page_count FROM pragma_page_count()),(SELECT freelist_count FROM pragma_freelist_count()),(SELECT page_size FROM pragma_page_size())`).Scan(&count, &free, &size); err != nil {
			t.Fatal(err)
		}
		return (count - free) * size
	}
	backfillAll := func(stage string) {
		t.Helper()
		started := time.Now()
		batches, slowest := 0, time.Duration(0)
		for {
			batchStarted := time.Now()
			progress, err := s.BackfillMessageIndex(ctx, 2048)
			if err != nil {
				t.Fatal(err)
			}
			batches++
			slowest = max(slowest, time.Since(batchStarted))
			if progress.Done {
				break
			}
		}
		elapsed := time.Since(started)
		t.Logf("%s: %d batches of 2048 sequences in %v (%.0f messages/s), slowest batch %v", stage, batches, elapsed.Round(time.Millisecond), float64(messages)/elapsed.Seconds(), slowest.Round(time.Millisecond))
		if slowest > 3*time.Second {
			t.Fatalf("one %s batch held the write connection for %v", stage, slowest)
		}
	}
	before := used()
	// Backfill as a pre-index database would: bounded batches until done; the
	// trigram pass writes the CJK index alongside.
	backfillAll("backfill (both indexes)")
	both := used()
	if got := indexRows(t, s, ""); got < messages-sessions {
		t.Fatalf("backfill indexed %d of %d messages", got, messages)
	}
	// An upgrade from the trigram-only release: its index is complete, the CJK
	// index starts empty and catches up over the indexed messages.
	dropMessageIndex(t, s.db, cjkIndexTables...)
	trigramOnly := used()
	if err := s.transaction(ctx, func(tx *sql.Tx) error { return messageSearchSchema(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	backfillAll("CJK catch-up after upgrade")
	if got := cjkRows(t, s, ""); got < messages-sessions {
		t.Fatalf("catch-up indexed %d of %d messages", got, messages)
	}
	var text int64
	if err := s.db.QueryRow(`SELECT sum(length(CAST(` + messageText + ` AS BLOB))) FROM hub_message_index m JOIN hub_events e ON e.seq=m.seq`).Scan(&text); err != nil {
		t.Fatal(err)
	}
	trigramSize, cjkSize := trigramOnly-before, used()-trigramOnly
	t.Logf("message text %.1f MiB; trigram index %.1f MiB (%.1fx), CJK index %.1f MiB (%.1fx); both written together %.1f MiB; history %.1f MiB",
		float64(text)/(1<<20), float64(trigramSize)/(1<<20), float64(trigramSize)/float64(text), float64(cjkSize)/(1<<20), float64(cjkSize)/float64(text), float64(both-before)/(1<<20), float64(before)/(1<<20))
	worst, worstName := time.Duration(0), ""
	measure := func(name, query string, pages int) (hits int) {
		t.Helper()
		cursor := hub.MessageSearchCursor{}
		for page := range pages {
			pageStarted := time.Now()
			result, err := s.SearchMessages(ctx, query, cursor, 20)
			elapsed := time.Since(pageStarted)
			if err != nil {
				t.Fatal(err)
			}
			if elapsed > worst {
				worst, worstName = elapsed, fmt.Sprintf("%s page %d", name, page+1)
			}
			hits += len(result.Hits)
			if page == 0 || page == pages-1 || !result.HasMore {
				t.Logf("search %-30s page %d: %2d hits, examined %4d, more %-5v %v", name, page+1, len(result.Hits), result.Examined, result.HasMore, elapsed.Round(10*time.Microsecond))
			}
			if elapsed > time.Second {
				t.Fatalf("search %s page %d took %v", name, page+1, elapsed)
			}
			if !result.HasMore {
				return hits
			}
			cursor = result.Next
		}
		return hits
	}
	if measure("common indexed word", "kubernetes", 1) != 20 {
		t.Fatal("common word did not fill the first page")
	}
	measure("common, 10 pages deep", "数据库 timeout", 10)
	if rare := measure("rare indexed word", "zebra-quartz", 100); rare != (messages-1)/9973+1 {
		t.Fatalf("rare word found %d", rare)
	}
	if measure("missing indexed word", "不存在的词组合", 1) != 0 {
		t.Fatal("missing word matched")
	}
	measure("tool-only text", "tool output line", 1)
	// Short CJK words go through the CJK index over the whole history.
	if measure("two-character word (CJK)", "部署", 1) != 20 {
		t.Fatal("common two-character word did not fill the first page")
	}
	measure("one character (CJK)", "租", 1)
	measure("two words, 10 pages deep (CJK)", "部署 回滚", 10)
	if rare := measure("rare two-character word (CJK)", "罕见", 100); rare != (messages-1)/9973+1 {
		t.Fatalf("rare two-character word found %d", rare)
	}
	if measure("two-character miss (CJK)", "鲸鱼", 3) != 0 {
		t.Fatal("missing two-character word matched")
	}
	// The CJK index's worst case: both characters are in every message but
	// never next to each other, so FTS5 checks positions across the history.
	if measure("common chars never adjacent", "条第", 3) != 0 {
		t.Fatal("non-adjacent characters matched as a phrase")
	}
	// What still scans: short words without a CJK character. The worst case is
	// a miss, where a page spends its whole budget and says where to continue.
	measure("two-letter miss (scan)", "zq", 3)
	t.Logf("worst search page: %v (%s)", worst.Round(10*time.Microsecond), worstName)
}
