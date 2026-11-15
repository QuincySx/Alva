// INPUT: A real private SQLite product store filled with a synthetic multi-session history (replies plus large tool outputs) written before the index
// OUTPUT: Backfill throughput and per-page search latency for indexed, short-word, rare, missing and deep-paged queries, with bounded-time assertions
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
	pages := func() int64 {
		var count, size int64
		if err := s.db.QueryRow(`SELECT (SELECT page_count FROM pragma_page_count()),(SELECT page_size FROM pragma_page_size())`).Scan(&count, &size); err != nil {
			t.Fatal(err)
		}
		return count * size
	}
	before := pages()
	// Backfill as a pre-index database would: bounded batches until done.
	started = time.Now()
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
	backfill := time.Since(started)
	t.Logf("backfill: %d batches of 2048 sequences in %v (%.0f messages/s), slowest batch %v", batches, backfill.Round(time.Millisecond), float64(messages)/backfill.Seconds(), slowest.Round(time.Millisecond))
	t.Logf("database grew by %.1f MiB for the message index (%.1f MiB before)", float64(pages()-before)/(1<<20), float64(before)/(1<<20))
	if slowest > 3*time.Second {
		t.Fatalf("one backfill batch held the write connection for %v", slowest)
	}
	if got := indexRows(t, s, ""); got < messages-sessions {
		t.Fatalf("backfill indexed %d of %d messages", got, messages)
	}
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
			hits += len(result.Hits)
			if page == 0 || page == pages-1 || !result.HasMore {
				t.Logf("search %-22s page %d: %2d hits, examined %4d, %v", name, page+1, len(result.Hits), result.Examined, elapsed.Round(10*time.Microsecond))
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
	measure("two-character word (scan)", "部署", 1)
	measure("tool-only text", "tool output line", 1)
	// The scan path's worst case: no newest message matches, so a page spends
	// its whole budget and says where to continue.
	measure("two-character miss (scan)", "鲸鱼", 3)
}
