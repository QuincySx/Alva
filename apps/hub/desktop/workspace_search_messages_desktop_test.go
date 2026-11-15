// INPUT: Real product store history written without a model, the shared SearchService, a title-read gate and native headless frames.
// OUTPUT: Debounced one-read typing, titles-before-messages order, highlighted snippets, archived marks, load-more, empty state, Esc cancel, the open-at-message jump and short Chinese words found beyond the newest messages without a "search earlier" step.
// POS: [L7 Hub UI testing] Proves the dialog reads bounded pages only and lands on the matched message through the transcript Around window.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// saveSearchScreenshot writes a frame only when ALVA_F4_SCREENSHOT_DIR is set.
func saveSearchScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_F4_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

// writeSearchTurn commits one Turn's user words and reply straight through the
// product store, as a finished conversation leaves them; no model runs.
func writeSearchTurn(t *testing.T, service *product.HubService, session, question, answer string) {
	t.Helper()
	ctx := context.Background()
	claim, err := service.Store.BeginTurn(ctx, session, question)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{
		{Kind: engine.SessionStarted, SessionID: "native-" + session},
		{Kind: engine.Message, ID: "reply", Text: answer},
		{Kind: engine.Completed, SessionID: "native-" + session, Outcome: engine.Succeeded},
	} {
		if err = service.Store.Record(ctx, claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = service.Store.FinishTurn(ctx, claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
}

// archivedSearchStore marks chosen sessions archived so the dialog's mark can
// be seen without building a developer worktree; the real lookup is covered
// by the SQLite tests.
type archivedSearchStore struct {
	hub.MessageSearchStore
	archived map[string]bool
}

func (s archivedSearchStore) SearchMessages(ctx context.Context, query string, cursor hub.MessageSearchCursor, limit int) (hub.MessageSearchPage, error) {
	page, err := s.MessageSearchStore.SearchMessages(ctx, query, cursor, limit)
	for i := range page.Hits {
		page.Hits[i].Archived = s.archived[page.Hits[i].SessionID]
	}
	return page, err
}

func (s archivedSearchStore) ArchivedSessions(_ context.Context, ids []string) (map[string]bool, error) {
	result := map[string]bool{}
	for _, id := range ids {
		if s.archived[id] {
			result[id] = true
		}
	}
	return result, nil
}

// progressSearchStore reports one unfinished backfill batch, then holds the
// background owner until Close, so the dialog's progress line is observable.
type progressSearchStore struct{ hub.MessageSearchStore }

func (s progressSearchStore) BackfillMessageIndex(ctx context.Context, _ int) (hub.MessageIndexProgress, error) {
	select {
	case <-ctx.Done():
		return hub.MessageIndexProgress{}, ctx.Err()
	default:
	}
	return hub.MessageIndexProgress{Scanned: 4200, Total: 10000}, nil
}

type messageSearchFixture struct {
	service      *product.HubService
	long, titled hub.Session
	hitText      string
}

func newMessageSearchFixture(t *testing.T) messageSearchFixture {
	t.Helper()
	service, _ := fixture(t)
	long, err := service.Create(t.Context(), "登录问题排查", "")
	if err != nil {
		t.Fatal(err)
	}
	titled, err := service.Create(t.Context(), "租户迁移计划", "")
	if err != nil {
		t.Fatal(err)
	}
	f := messageSearchFixture{service: service, long: long, titled: titled, hitText: "早先确认：缓存键必须包含租户编号，否则会串数据。"}
	for turn := range 60 {
		answer := fmt.Sprintf("第 %d 轮的普通回答", turn)
		if turn == 12 {
			answer = f.hitText
		}
		writeSearchTurn(t, service, long.ID, fmt.Sprintf("第 %d 个问题", turn), answer)
	}
	writeSearchTurn(t, service, titled.ID, "迁移时租户配额怎么处理？", "按租户逐个迁移，配额先冻结。")
	return f
}

func searchAndWait(t *testing.T, p *NativePage, tester *ui.Tester, query string) {
	t.Helper()
	typeWorkspaceSearchQuery(t, p, tester, query)
	waitWorkspaceSearch(t, tester, func() bool { return !p.search.loading && p.search.submitted == query })
}

func TestWorkspaceSearchFindsMessagesAfterTypingStopsAndJumpsToTheMessage(t *testing.T) {
	f := newMessageSearchFixture(t)
	messages, ok := f.service.Store.(hub.MessageSearchStore)
	if !ok {
		t.Fatal("product store has no message search")
	}
	search, err := product.NewSearchService(archivedSearchStore{MessageSearchStore: messages, archived: map[string]bool{f.titled.ID: true}})
	if err != nil {
		t.Fatal(err)
	}
	f.service.Search = search
	p, tester, store := workspaceSearchPage(t, f.service, 1240, 850)
	if err := tester.Click("Search saved sessions"); err != nil {
		t.Fatal(err)
	}
	waitWorkspaceSearch(t, tester, func() bool { return p.search.open && !p.search.loading })
	// Two keystrokes inside the typing pause make exactly one read.
	if err := tester.Click("Find saved session or message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("租")
	tester.Frame()
	time.Sleep(workspaceSearchDebounce / 3)
	tester.Type("户")
	tester.Frame()
	if p.search.query != "租户" || p.search.submitted == "租户" || store.countQuery("租户") != 0 {
		t.Fatalf("typing read before the pause: %+v %s", p.search, store.seenReports())
	}
	if _, ok := tester.Find("Saved session search not submitted"); !ok {
		t.Fatalf("pending text has no truthful state: %q", tester.Texts())
	}
	waitWorkspaceSearch(t, tester, func() bool { return !p.search.loading && p.search.submitted == "租户" })
	for range 20 { // a late timer must not read again
		tester.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if store.countQuery("租户") != 1 || store.countQuery("租") != 0 {
		t.Fatalf("debounced typing made the wrong reads: %s", store.seenReports())
	}
	// Titles first, then messages; archived marked, matches highlighted.
	titleBox, ok := tester.Find("Session title " + f.titled.ID)
	if !ok {
		t.Fatalf("title match missing: %q", tester.Texts())
	}
	if len(p.search.messages.hits) != 3 {
		t.Fatalf("message hits: %+v", p.search.messages.hits)
	}
	var target hub.MessageHit
	for _, hit := range p.search.messages.hits {
		if hit.SessionID == f.long.ID {
			target = hit
		}
	}
	if target.Sequence == 0 || !strings.Contains(target.Snippet, "租户编号") || len(target.Matches) == 0 {
		t.Fatalf("long-session hit: %+v", target)
	}
	key := fmt.Sprintf("%s-%d", target.SessionID, target.Sequence)
	if _, ok := tester.Find("Message results"); !ok {
		t.Fatal("message section has no heading")
	}
	firstMessage, ok := tester.Find("Open message result " + fmt.Sprintf("%s-%d", p.search.messages.hits[0].SessionID, p.search.messages.hits[0].Sequence))
	if !ok || firstMessage.Y <= titleBox.Y {
		t.Fatalf("message results are not after title results: title=%+v message=%+v", titleBox, firstMessage)
	}
	if _, ok := tester.Find("Message snippet " + key); !ok {
		t.Fatal("snippet not rendered")
	}
	if _, ok := tester.Find("Archived session"); !ok {
		t.Fatal("archived session carries no mark")
	}
	saveSearchScreenshot(t, tester, "01-results.png")
	// Selecting the hit opens its session around the message, not at the tail.
	workspaceSearchClick(t, tester, "Open message result "+key)
	waitWorkspace(t, p, tester, func() bool {
		return !p.search.open && p.selected == f.long.ID && !p.polling && !p.chat.Busy && len(p.transcriptRows) > 0
	})
	landed := false
	for _, block := range p.transcriptBlocks {
		landed = landed || block.History == target.Sequence && block.Text == f.hitText
	}
	if !landed || !p.transcript.MoreAfter() || p.thread.aroundSequence != 0 || p.pendingAround != 0 {
		t.Fatalf("jump did not open the window around the hit: landed=%v moreAfter=%v around=%d pending=%d", landed, p.transcript.MoreAfter(), p.thread.aroundSequence, p.pendingAround)
	}
	for range 4 {
		tester.Frame()
	}
	if !tester.HasText(f.hitText) {
		t.Fatalf("the matched message is not on screen after the jump")
	}
	saveSearchScreenshot(t, tester, "03-jumped.png")
	if f.service.Runtime.HasActive() {
		t.Fatal("searching or jumping executed a model")
	}
}

func TestWorkspaceSearchEmptyStateLoadMoreAndEscapeCancelsTheTypingPause(t *testing.T) {
	service, _ := fixture(t)
	session, err := service.Create(t.Context(), "大量命中", "")
	if err != nil {
		t.Fatal(err)
	}
	for turn := range 26 {
		writeSearchTurn(t, service, session.ID, fmt.Sprintf("关键字 needle 第 %d 次", turn), "好的")
	}
	messages := service.Store.(hub.MessageSearchStore)
	search, err := product.NewSearchService(progressSearchStore{MessageSearchStore: messages})
	if err != nil {
		t.Fatal(err)
	}
	if err = search.StartIndexing(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = search.Close(context.Background()) })
	service.Search = search
	p, tester, store := workspaceSearchPage(t, service, 1240, 850)
	if err := tester.Click("Search saved sessions"); err != nil {
		t.Fatal(err)
	}
	waitWorkspaceSearch(t, tester, func() bool { return p.search.open && !p.search.loading })
	searchAndWait(t, p, tester, "needle")
	if len(p.search.messages.hits) != workspaceSearchMessagePage || !p.search.messages.hasMore {
		t.Fatalf("first message page: %d more=%v", len(p.search.messages.hits), p.search.messages.hasMore)
	}
	waitWorkspaceSearch(t, tester, func() bool { _, ok := tester.Find("Message index progress"); return ok })
	if progress, problem := search.Progress(); problem != "" || progress.Scanned*100/progress.Total != 42 {
		t.Fatalf("index progress the dialog reads: %+v %q", progress, problem)
	}
	saveSearchScreenshot(t, tester, "04-progress.png")
	workspaceSearchClick(t, tester, "Load more message results")
	waitWorkspaceSearch(t, tester, func() bool { return !p.search.messages.loading && len(p.search.messages.hits) == 26 })
	seen := map[uint64]bool{}
	for _, hit := range p.search.messages.hits {
		if seen[hit.Sequence] {
			t.Fatal("load more repeated a hit", hit)
		}
		seen[hit.Sequence] = true
	}
	if p.search.messages.hasMore {
		t.Fatal("the last message page still offers more")
	}
	searchAndWait(t, p, tester, "完全不存在的词")
	if _, ok := tester.Find("Saved session search empty"); !ok || !tester.HasText("没有找到") {
		t.Fatalf("empty result has no 没有找到 state: %q", tester.Texts())
	}
	saveSearchScreenshot(t, tester, "02-empty.png")
	// Escape inside the typing pause closes and no read follows.
	typed := "escape-pending"
	if err := tester.Click("Find saved session or message"); err != nil {
		t.Fatal(err)
	}
	tester.Command("selectAll")
	tester.Type(typed)
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.search.open || p.search.debounce != nil {
		t.Fatalf("Escape left the dialog or its timer: %+v", p.search)
	}
	time.Sleep(workspaceSearchDebounce + 100*time.Millisecond)
	for range 10 {
		tester.Frame()
	}
	if store.countQuery(typed) != 0 {
		t.Fatalf("a closed dialog still searched: %s", store.seenReports())
	}
	if service.Runtime.HasActive() {
		t.Fatal("searching executed a model")
	}
}

// TestWorkspaceSearchFindsShortChineseWordsWithoutSearchingEarlierMessages is
// F4b: a two-character (or one-character) Chinese word whose only matches sit
// behind more newer messages than one scan page reads comes back on the first
// page, so the dialog never asks to "search earlier messages" for it. A short
// latin word still scans and keeps that step.
func TestWorkspaceSearchFindsShortChineseWordsWithoutSearchingEarlierMessages(t *testing.T) {
	service, _ := fixture(t)
	ctx := context.Background()
	session, err := service.Create(t.Context(), "长期运维记录", "")
	if err != nil {
		t.Fatal(err)
	}
	writeSearchTurn(t, service, session.ID, "很早以前：生产环境怎么部署？", "先在预发布环境部署，租户逐个切换。")
	// More newer messages than one scan page (2048) reads, none with the words.
	claim, err := service.Store.BeginTurn(ctx, session.ID, "日常记录")
	if err != nil {
		t.Fatal(err)
	}
	events := []engine.Event{{Kind: engine.SessionStarted, SessionID: "native-" + session.ID}}
	for i := range 2100 {
		events = append(events, engine.Event{Kind: engine.Message, ID: fmt.Sprint("filler-", i), Text: fmt.Sprintf("第 %d 条日常记录 zz", i)})
	}
	events = append(events, engine.Event{Kind: engine.Completed, SessionID: "native-" + session.ID, Outcome: engine.Succeeded})
	for _, event := range events {
		if err = service.Store.Record(ctx, claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err = service.Store.FinishTurn(ctx, claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
	search, err := product.NewSearchService(service.Store.(hub.MessageSearchStore))
	if err != nil {
		t.Fatal(err)
	}
	service.Search = search
	p, tester, _ := workspaceSearchPage(t, service, 1240, 850)
	if err := tester.Click("Search saved sessions"); err != nil {
		t.Fatal(err)
	}
	waitWorkspaceSearch(t, tester, func() bool { return p.search.open && !p.search.loading })
	const earlier = "最近的消息里没有找到，继续搜索更早的消息"
	for query, want := range map[string]int{"部署": 2, "租": 1, "部署 租户": 1} {
		searchAndWait(t, p, tester, query)
		m := p.search.messages
		if !m.read || len(m.hits) != want || m.hasMore {
			t.Fatalf("%q: hits=%d more=%v examined=%d, want %d hits on one page", query, len(m.hits), m.hasMore, m.examined, want)
		}
		for _, hit := range m.hits {
			if hit.SessionID != session.ID || len(hit.Matches) == 0 {
				t.Fatalf("%q hit: %+v", query, hit)
			}
		}
		for range 2 {
			tester.Frame()
		}
		if tester.HasText(earlier) {
			t.Fatalf("%q still offers to search earlier messages", query)
		}
		if _, ok := tester.Find("Load more message results"); ok {
			t.Fatalf("%q offers more results after the index answered in full", query)
		}
		if query == "部署" {
			if _, ok := tester.Find("Message results"); !ok {
				t.Fatal("message section has no heading")
			}
			saveSearchScreenshot(t, tester, "f4b-01-short-chinese-word.png")
		}
	}
	// The bounded scan remains for short words without a CJK character.
	searchAndWait(t, p, tester, "zq")
	for range 2 {
		tester.Frame()
	}
	if m := p.search.messages; len(m.hits) != 0 || !m.hasMore || !tester.HasText(earlier) {
		t.Fatalf("a short latin miss should keep the search-earlier step: hits=%d more=%v", len(m.hits), m.hasMore)
	}
	saveSearchScreenshot(t, tester, "f4b-02-short-latin-still-scans.png")
	if service.Runtime.HasActive() {
		t.Fatal("searching executed a model")
	}
}
