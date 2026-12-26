package product

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/apps/hub/sqlite/searchindex"
	"github.com/QuincySx/Alva/integration/engine"
)

func searchStore(t *testing.T) *productstore.Store {
	t.Helper()
	store, err := productstore.Open(context.Background(), filepath.Join(t.TempDir(), "private", "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func searchTurn(t *testing.T, store *productstore.Store, session, question, answer string) {
	t.Helper()
	ctx := context.Background()
	claim, err := store.BeginComposerTurn(ctx, session, "", hub.ComposerTurnInput{Prompt: question, UserText: question})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{
		{Kind: engine.SessionStarted, SessionID: "native-" + session},
		{Kind: engine.ToolStart, ID: "call", Name: "fixture_tool"},
		{Kind: engine.ToolEnd, ID: "call", Name: "fixture_tool", Text: "tool output " + question},
		{Kind: engine.Message, ID: "reply", Text: answer},
		{Kind: engine.Completed, SessionID: "native-" + session, Outcome: engine.Succeeded},
	} {
		if err = store.Record(ctx, claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.FinishTurn(ctx, claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
}

// gatedBackfill holds the first backfill batch until released, so a test can
// prove opening never waits for the index and Close waits for the real batch.
type gatedBackfill struct {
	hub.MessageSearchStore
	entered, release chan struct{}
	calls            atomic.Int32
}

func (g *gatedBackfill) BackfillMessageIndex(ctx context.Context, maxEvents int) (hub.MessageIndexProgress, error) {
	if g.calls.Add(1) == 1 {
		close(g.entered)
		<-g.release // a real transaction in flight finishes; cancellation lands after it
	}
	return g.MessageSearchStore.BackfillMessageIndex(ctx, maxEvents)
}

func TestSearchServiceStartsTheBackfillWithoutWaitingAndClosesAfterTheRealBatch(t *testing.T) {
	t.Parallel()
	store := searchStore(t)
	gate := &gatedBackfill{MessageSearchStore: store, entered: make(chan struct{}), release: make(chan struct{})}
	search, err := NewSearchService(gate)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err = search.StartIndexing(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("starting the index waited %v for the backfill", elapsed)
	}
	if err = search.StartIndexing(); err != nil {
		t.Fatal("a second start must be a no-op", err)
	}
	<-gate.entered
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err = search.Close(short); err == nil {
		t.Fatal("Close returned while a backfill batch was still running")
	}
	close(gate.release)
	if err = search.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = search.StartIndexing(); err == nil {
		t.Fatal("a closed search service restarted its backfill")
	}
	if calls := gate.calls.Load(); calls < 1 || calls > 2 {
		t.Fatalf("backfill kept running after Close: %d calls", calls)
	}
}

func TestSearchServiceBackfillReportsProgressUntilDone(t *testing.T) {
	t.Parallel()
	store := searchStore(t)
	session, err := store.CreateSession(context.Background(), "进度", t.TempDir(), hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"})
	if err != nil {
		t.Fatal(err)
	}
	searchTurn(t, store, session.ID, "progress question", "progress answer")
	search, err := NewSearchService(store)
	if err != nil {
		t.Fatal(err)
	}
	if err = search.StartIndexing(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		progress, problem := search.Progress()
		if problem != "" {
			t.Fatal(problem)
		}
		if progress.Done && progress.Total > 0 && progress.Scanned == progress.Total {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("backfill never reported done: %+v", progress)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err = search.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestSearchServiceFindsMessagesAndOpensThemAroundTheirSequenceInALongSession(t *testing.T) {
	t.Parallel()
	store := searchStore(t)
	ctx := context.Background()
	target := hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	session, err := store.CreateSession(ctx, "长会话", t.TempDir(), target)
	if err != nil {
		t.Fatal(err)
	}
	for turn := range 220 {
		answer := fmt.Sprintf("普通回答 %d", turn)
		if turn == 100 {
			answer = "中段的独特结论：缓存键必须包含租户编号"
		}
		searchTurn(t, store, session.ID, fmt.Sprintf("第 %d 个问题", turn), answer)
	}
	search, err := NewSearchService(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = search.FindMessages(ctx, "", hub.MessageSearchCursor{}, 10); !errors.Is(err, hub.ErrMessageQuery) {
		t.Fatal("empty query reached the store", err)
	}
	page, err := search.FindMessages(ctx, "租户编号", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) != 1 || page.HasMore {
		t.Fatalf("search page: %+v %v", page, err)
	}
	hit := page.Hits[0]
	if hit.SessionID != session.ID || hit.Role != hub.MessageRoleAssistant || hit.Title != "长会话" {
		t.Fatalf("hit metadata: %+v", hit)
	}
	if got := hit.Snippet[hit.Matches[0].Start:hit.Matches[0].End]; got != "租户编号" {
		t.Fatalf("highlight %q in %q", got, hit.Snippet)
	}
	// Tool output is not message text.
	if page, err = search.FindMessages(ctx, "tool output", hub.MessageSearchCursor{}, 10); err != nil || len(page.Hits) != 0 {
		t.Fatalf("tool output was searchable: %+v %v", page, err)
	}
	transcripts := &TranscriptService{Store: store}
	inWindow := func(chunk TranscriptChunk) bool {
		window := NewTranscriptWindow(64 << 20)
		window.Reset(chunk)
		for _, block := range window.Blocks() {
			if block.History == hit.Sequence && block.Kind == BlockKindReply && block.Text == "中段的独特结论：缓存键必须包含租户编号" {
				return true
			}
		}
		return false
	}
	tail, err := transcripts.Tail(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if inWindow(tail) {
		t.Fatal("fixture too short: the early hit is already in the tail window")
	}
	around, err := transcripts.Around(ctx, session.ID, hit.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	if !inWindow(around) {
		t.Fatal("opening around the hit's sequence did not show the matched message")
	}
	if around.First == 0 || around.First > hit.Sequence || around.Last < hit.Sequence || !around.More || !around.MoreAfter {
		t.Fatalf("around window is not a bounded slice of the long session: first=%d last=%d hit=%d", around.First, around.Last, hit.Sequence)
	}
}

func TestSearchServiceOverDedicatedSearchIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := searchStore(t)
	idx, err := searchindex.Open(ctx, filepath.Join(t.TempDir(), "search"), store)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idx.Close() }()

	target := hub.Target{EngineID: "alva", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	sess, err := store.CreateSession(ctx, "独立检索库", t.TempDir(), target)
	if err != nil {
		t.Fatal(err)
	}
	searchTurn(t, store, sess.ID, "独立检索库测试问题", "独立 search/index.sqlite 成功命中")

	search, err := NewSearchService(idx)
	if err != nil {
		t.Fatal(err)
	}
	if err = search.StartIndexing(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = search.Close(context.Background()) }()

	page, err := search.FindMessages(ctx, "index.sqlite 命中", hub.MessageSearchCursor{}, 10)
	if err != nil || len(page.Hits) != 1 || page.Hits[0].SessionID != sess.ID || page.Hits[0].Title != "独立检索库" {
		t.Fatalf("dedicated searchindex query failed: %+v err=%v", page, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		progress, problem := search.Progress()
		if problem != "" {
			t.Fatal(problem)
		}
		if progress.Done && progress.Total > 0 && progress.Scanned == progress.Total {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("dedicated searchindex backfill never finished: %+v", progress)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
