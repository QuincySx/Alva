package searchindex

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	productsqlite "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/integration/engine"
)

func addTurn(t *testing.T, store *productsqlite.Store, sessionID, question, answer string) {
	t.Helper()
	ctx := t.Context()
	claim, err := store.BeginComposerTurn(ctx, sessionID, "", hub.ComposerTurnInput{Prompt: question, UserText: question})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []engine.Event{
		{Kind: engine.SessionStarted, SessionID: "native-" + sessionID},
		{Kind: engine.MessageDelta, ID: "reply", Text: "streaming delta " + answer},
		{Kind: engine.ToolStart, ID: "t1", Name: "bash"},
		{Kind: engine.ToolEnd, ID: "t1", Name: "bash", Text: "secret tool output never indexed"},
		{Kind: engine.Message, ID: "reply", Text: answer},
		{Kind: engine.Completed, SessionID: "native-" + sessionID, Outcome: engine.Succeeded},
	} {
		if err := store.Record(ctx, claim.Attempt.ID, ev, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.FinishTurn(ctx, claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
}

func TestSearchIndexTailCatchUpCJKRebuildAndLazyDeletePurge(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := t.TempDir()
	store, err := productsqlite.Open(ctx, filepath.Join(dataDir, "product"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	target := hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	sessA, err := store.CreateSession(ctx, "网关排查", t.TempDir(), target)
	if err != nil {
		t.Fatal(err)
	}
	sessB, err := store.CreateSession(ctx, "待删除会话", t.TempDir(), target)
	if err != nil {
		t.Fatal(err)
	}
	addTurn(t, store, sessA.ID, "部署 k8s 集群", "网关超时需要调整为 15s，支持回滚策略")
	addTurn(t, store, sessB.ID, "临时测试消息", "即将删除的回滚记录")

	searchDir := filepath.Join(dataDir, "search")
	idx, err := Open(ctx, searchDir, store)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idx.Close() }()

	// Dedicated index.sqlite exists without any exclusive .lock file.
	if _, err := os.Stat(filepath.Join(searchDir, "index.sqlite")); err != nil {
		t.Fatalf("index.sqlite missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(searchDir, "index.sqlite.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("index.sqlite must not hold an exclusive .lock file (stat err=%v)", err)
	}

	// Instant read-your-writes without calling BackfillMessageIndex first.
	// 2-char CJK word ("部署") must match via CJK index.
	page, err := idx.SearchMessages(ctx, "部署", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) != 1 || page.Hits[0].SessionID != sessA.ID || page.Hits[0].Role != hub.MessageRoleUser {
		t.Fatalf("CJK 2-char search mismatch: %+v err=%v", page, err)
	}
	// Trigram multi-term search (case-insensitive latin + CJK).
	page, err = idx.SearchMessages(ctx, "15S 回滚", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) != 1 || page.Hits[0].SessionID != sessA.ID {
		t.Fatalf("multi-term search mismatch: %+v err=%v", page, err)
	}
	// Short latin scan (<3 runes, no CJK) works cleanly.
	page, err = idx.SearchMessages(ctx, "k8", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) != 1 || page.Hits[0].SessionID != sessA.ID {
		t.Fatalf("short-latin scan mismatch: %+v err=%v", page, err)
	}
	// Tool output and deltas must never be indexed.
	page, err = idx.SearchMessages(ctx, "never indexed", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) != 0 {
		t.Fatalf("tool output leaked into search index: %+v err=%v", page, err)
	}

	// Soft-deleting sessB hides its hits and lazily purges its rows from index.sqlite.
	if err := store.DeleteSession(ctx, sessB.ID); err != nil {
		t.Fatal(err)
	}
	page, err = idx.SearchMessages(ctx, "回滚", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) != 1 || page.Hits[0].SessionID != sessA.ID {
		t.Fatalf("soft-deleted session appeared in search: %+v err=%v", page, err)
	}
	var remaining int
	if err := idx.db.QueryRowContext(ctx, `SELECT count(*) FROM search_messages WHERE session=?`, sessB.ID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("lazy purge left %d rows for soft-deleted session", remaining)
	}

	// Complete rebuildability: close, delete search directory, reopen, and verify hits return.
	if err := idx.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(searchDir); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := Open(ctx, searchDir, store)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rebuilt.Close() }()
	progress, err := rebuilt.BackfillMessageIndex(ctx, 2048)
	if err != nil || !progress.Done || progress.Total == 0 {
		t.Fatalf("rebuild backfill failed: %+v err=%v", progress, err)
	}
	page, err = rebuilt.SearchMessages(ctx, "回滚策略", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) != 1 || page.Hits[0].SessionID != sessA.ID {
		t.Fatalf("rebuilt search index missed hit: %+v err=%v", page, err)
	}
}
