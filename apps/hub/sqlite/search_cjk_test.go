// INPUT: Real private SQLite product stores with Chinese/Japanese/Korean history, filler beyond the scan budget, soft deletes, orphan rows and a trigram-only database
// OUTPUT: CJK normalization (including a no-miss property check), whole-history short-word lookup, phrase adjacency, mixed and punctuated words, deletion and resumable catch-up regressions
// POS: [L7 Hub product storage test] Proves one- and two-character CJK words find matches older than the scan budget without changing history rows
package sqlite

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

// cjkMatches lists the rowids the CJK index itself returns for an FTS5
// expression, before any search filter.
func cjkMatches(t *testing.T, s *Store, match string) []uint64 {
	t.Helper()
	rows, err := s.db.Query(`SELECT rowid FROM hub_message_cjk_fts WHERE hub_message_cjk_fts MATCH ? ORDER BY rowid`, match)
	if err != nil {
		t.Fatal(err)
	}
	var seqs []uint64
	for rows.Next() {
		var seq uint64
		if err = rows.Scan(&seq); err != nil {
			t.Fatal(err)
		}
		seqs = append(seqs, seq)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return seqs
}

// cjkRows counts the CJK guard rows of one session's history (all sessions
// for ""), found through hub_events so purged metadata does not hide them.
func cjkRows(t *testing.T, s *Store, session string) int {
	t.Helper()
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM hub_message_cjk_rows r JOIN hub_events e ON e.seq=r.seq WHERE e.session=? OR ?=''`, session, session).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func cjkCursor(t *testing.T, s *Store) (trigram, cjk int64) {
	t.Helper()
	if err := s.db.QueryRow(`SELECT (SELECT scanned FROM hub_message_index_state),(SELECT scanned FROM hub_message_cjk_state)`).Scan(&trigram, &cjk); err != nil {
		t.Fatal(err)
	}
	return trigram, cjk
}

func hitSequences(hits []hub.MessageHit) []uint64 {
	seqs := make([]uint64, 0, len(hits))
	for _, hit := range hits {
		seqs = append(seqs, hit.Sequence)
	}
	return seqs
}

func TestCJKIndexTextNormalizesMessagesAndWordsAlike(t *testing.T) {
	for text, want := range map[string]string{
		"部署":              "部 署",
		"部署 k8s，回滚。":      "部 署 x 回 滚",
		"  hello, world ": "",
		"部…署":             "部 x 署",
		"x部署y":            "部 署",
		"サーバーを再起動":        "サ ー バ ー を 再 起 動",
		"서버 재시작":          "서 버 x 재 시 작",
		"ㄅㄆ":              "ㄅ ㄆ",
		"\xff部\x00署":      "部 x 署",
		"":                "",
	} {
		if got := cjkIndexText(text); got != want {
			t.Errorf("cjkIndexText(%q) = %q, want %q", text, got, want)
		}
	}
	for term, want := range map[string]string{"go": "", "，": "", "12": "", "部署k8s回滚": `"部 署 x 回 滚"`, "租": `"租"`} {
		if got := cjkPhrase(term); got != want {
			t.Errorf("cjkPhrase(%q) = %q, want %q", term, got, want)
		}
	}
	// No miss: whenever a word occurs in a text (as MatchMessage decides), the
	// word's phrase is a run of consecutive tokens of the text's body.
	alphabet := []rune("部署回滚租户aBk81 ，…-ーサ")
	random := rand.New(rand.NewPCG(4, 2))
	checked := 0
	for range 20000 {
		text := make([]rune, 4+random.IntN(24))
		for i := range text {
			text[i] = alphabet[random.IntN(len(alphabet))]
		}
		from := random.IntN(len(text))
		to := from + 1 + random.IntN(min(6, len(text)-from))
		word := strings.Map(func(r rune) rune {
			if random.IntN(2) == 0 {
				return []rune(strings.ToUpper(string(r)))[0]
			}
			return r
		}, string(text[from:to]))
		if strings.TrimSpace(word) == "" || strings.ContainsAny(word, " ") || !hub.MatchMessage(string(text), []string{word}) {
			continue
		}
		body := cjkIndexText(word)
		if body == "" {
			continue
		}
		checked++
		if !strings.Contains(" "+cjkIndexText(string(text))+" ", " "+body+" ") {
			t.Fatalf("word %q occurs in %q but its phrase %q is not in the body %q", word, string(text), body, cjkIndexText(string(text)))
		}
	}
	if checked < 5000 {
		t.Fatalf("property check exercised only %d words", checked)
	}
}

func TestMessageSearchFindsShortCJKWordsOlderThanTheScanBudget(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	var definition string
	if err := s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name='hub_message_cjk_fts'`).Scan(&definition); err != nil {
		t.Fatal("the CJK index is not an FTS5 table", err)
	}
	for _, want := range []string{"fts5", "content=''", "contentless_delete=1", "tokenize='ascii'"} {
		if !strings.Contains(definition, want) {
			t.Fatalf("CJK index definition %q lacks %q", definition, want)
		}
	}
	if _, err := s.list.Exec(`SELECT rowid FROM hub_message_cjk_fts WHERE hub_message_cjk_fts MATCH '"部"' LIMIT 1`); err != nil {
		t.Fatal("read connection cannot use the CJK index", err)
	}
	session, err := s.CreateSession(ctx, "很久以前", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	claim := turnReply(t, s, session.ID, hub.ComposerTurnInput{Prompt: "早期的部署结论：租户隔离，记号 zq"}, "native", "回滚完成")
	texts := make([]string, messageSearchScanBudget+1000)
	for index := range texts {
		texts[index] = fmt.Sprintf("普通回复 %d 号", index) // 回 never next to 滚
	}
	filler, err := s.BeginComposerTurn(ctx, session.ID, "", hub.ComposerTurnInput{Prompt: "填充", UserText: "填充"})
	if err != nil {
		t.Fatal(err)
	}
	bulkReplies(t, s, filler, texts, true)
	var newer int
	if err = s.db.QueryRow(`SELECT count(*) FROM hub_message_index WHERE seq>(SELECT max(seq) FROM hub_message_index WHERE turn=?)`, claim.Turn.ID).Scan(&newer); err != nil || newer <= messageSearchScanBudget {
		t.Fatalf("fixture: only %d newer messages: %v", newer, err)
	}
	for query, role := range map[string]hub.MessageRole{"部署": hub.MessageRoleUser, "租": hub.MessageRoleUser, "回滚": hub.MessageRoleAssistant, "部署 租户": hub.MessageRoleUser, "回滚 完成": hub.MessageRoleAssistant} {
		page, err := s.SearchMessages(ctx, query, hub.MessageSearchCursor{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		// One page, straight from the index: no scan of the newer filler.
		if len(page.Hits) != 1 || page.HasMore || page.Examined != 1 || page.Hits[0].Role != role || page.Hits[0].TurnID != claim.Turn.ID {
			t.Fatalf("%q did not find the old message through the CJK index: %+v", query, page)
		}
		if len(page.Hits[0].Matches) == 0 {
			t.Fatalf("%q hit has no highlight: %+v", query, page.Hits[0])
		}
	}
	// Short words without a CJK character keep the bounded scan of the newest
	// messages: the only remaining case that needs "search earlier messages".
	for _, query := range []string{"zq", "，"} {
		page, err := s.SearchMessages(ctx, query, hub.MessageSearchCursor{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Hits) != 0 || !page.HasMore || page.Examined != messageSearchScanBudget {
			t.Fatalf("%q should still scan a bounded budget per page: %+v", query, page)
		}
		if hits := searchAll(t, s, query, 10); len(hits) != 1 || hits[0].TurnID != claim.Turn.ID {
			t.Fatalf("%q scan lost the old message: %+v", query, hits)
		}
	}
	if hits := searchAll(t, s, "鲸鱼", 10); len(hits) != 0 {
		t.Fatalf("absent word matched: %+v", hits)
	}
}

func TestCJKPhraseRequiresAdjacentCharacters(t *testing.T) {
	s := newStore(t)
	session, err := s.CreateSession(context.Background(), "相邻", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.BeginComposerTurn(context.Background(), session.ID, "", hub.ComposerTurnInput{Prompt: "开始", UserText: "开始"})
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{"部署完成", "部门署名", "部…署", "部 署", "部，署", "署部", "部\n署"}
	bulkReplies(t, s, claim, texts, true)
	seqs := map[string]uint64{}
	rows, err := s.db.Query(`SELECT seq,json_extract(e.data,'$.event.text') FROM hub_events e WHERE json_extract(e.data,'$.event.kind')='message'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var seq uint64
		var text string
		if err = rows.Scan(&seq, &text); err != nil {
			t.Fatal(err)
		}
		seqs[text] = seq
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil || len(seqs) != len(texts) {
		t.Fatal("fixture", seqs, err)
	}
	// The index itself honours adjacency: characters apart, or separated by
	// punctuation or whitespace, are not the phrase.
	if got := cjkMatches(t, s, cjkPhrase("部署")); !slices.Equal(got, []uint64{seqs["部署完成"]}) {
		t.Fatalf("index phrase 部署 matched %v, want only %d", got, seqs["部署完成"])
	}
	if hits := searchAll(t, s, "部署", 10); !slices.Equal(hitSequences(hits), []uint64{seqs["部署完成"]}) {
		t.Fatalf("search 部署: %+v", hits)
	}
	// A word with punctuation inside: the index narrows to "部, gap, 署" and the
	// final check keeps only the exact text.
	want := []uint64{seqs["部\n署"], seqs["部，署"], seqs["部 署"], seqs["部…署"]}
	slices.Sort(want)
	if got := cjkMatches(t, s, cjkPhrase("部，署")); !slices.Equal(got, want) {
		t.Fatalf("index phrase 部，署 matched %v, want %v", got, want)
	}
	if hits := searchAll(t, s, "部，署", 10); !slices.Equal(hitSequences(hits), []uint64{seqs["部，署"]}) {
		t.Fatalf("search 部，署: %+v", hits)
	}
	if hits := searchAll(t, s, "署部", 10); !slices.Equal(hitSequences(hits), []uint64{seqs["署部"]}) {
		t.Fatalf("search 署部: %+v", hits)
	}
}

func TestMessageSearchMixesCJKAndLatinWords(t *testing.T) {
	s := newStore(t)
	session, err := s.CreateSession(context.Background(), "混合", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.BeginComposerTurn(context.Background(), session.ID, "", hub.ComposerTurnInput{Prompt: "开始", UserText: "开始"})
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{"用 kubectl 部署 服务", "部署k8s集群", "k8s部署脚本", "OpenAPI网关配置", "API网关超时。", "网关apis列表"}
	bulkReplies(t, s, claim, texts, true)
	snippets := func(query string) []string {
		var got []string
		for _, hit := range searchAll(t, s, query, 10) {
			got = append(got, hit.Snippet)
		}
		slices.Sort(got)
		return got
	}
	for query, want := range map[string][]string{
		"部署 kubectl": {"用 kubectl 部署 服务"},         // one trigram word, one CJK word
		"部署 服务":      {"用 kubectl 部署 服务"},         // two CJK words
		"部署k8s":      {"部署k8s集群"},                 // latin after the CJK run
		"k8s部署":      {"k8s部署脚本"},                 // latin before it
		"api网关":      {"API网关超时。", "OpenAPI网关配置"}, // a latin word's tail, any case
		"网关API":      {"网关apis列表"},                // a latin word's head
		"网关api 超时":   nil,                         // every word must match
		"k8s":        {"k8s部署脚本", "部署k8s集群"},
		"超时。":        {"API网关超时。"},
		"部署 GO":      nil,
	} {
		if got := snippets(query); !slices.Equal(got, want) {
			t.Fatalf("%q matched %q, want %q", query, got, want)
		}
	}
}

func TestCJKIndexForgetsDeletedSessionsAndSkipsOrphanRows(t *testing.T) {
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
	turnReply(t, s, keep.ID, hub.ComposerTurnInput{Prompt: "保留的部署"}, "native-k", "好")
	turnReply(t, s, gone.ID, hub.ComposerTurnInput{Prompt: "删除的部署"}, "native-g", "坏")
	if cjkRows(t, s, gone.ID) != 2 {
		t.Fatal("fixture: the session's words and reply are not in the CJK index")
	}
	history := historyFingerprint(t, s)
	if err = s.DeleteSession(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	if cjkRows(t, s, gone.ID) != 0 || len(cjkMatches(t, s, `"坏"`)) != 0 || len(cjkMatches(t, s, cjkPhrase("删除"))) != 0 {
		t.Fatal("soft delete left CJK index rows")
	}
	if hits := searchAll(t, s, "部署", 10); len(hits) != 1 || hits[0].SessionID != keep.ID {
		t.Fatalf("search returned the deleted session: %+v", hits)
	}
	// A leftover a bounded delete or an older binary left behind is never a
	// result, and the backfill purges it from both indexes.
	var seq int64
	if err = s.db.QueryRow(`SELECT seq FROM hub_events WHERE session=? AND json_extract(data,'$.input')<>''`, gone.ID).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO hub_message_index(seq,session,turn,role,time) SELECT seq,session,coalesce(turn,''),'user',1 FROM hub_events WHERE seq=?`,
		`INSERT INTO hub_message_fts(rowid,body) VALUES(?,'删除的部署')`,
		`INSERT INTO hub_message_cjk_rows(seq) VALUES(?)`,
		`INSERT INTO hub_message_cjk_fts(rowid,body) VALUES(?,'删 除 的 部 署')`,
	} {
		if _, err = s.db.Exec(statement, seq); err != nil {
			t.Fatal(err)
		}
	}
	if hits := searchAll(t, s, "部署", 10); len(hits) != 1 || hits[0].SessionID != keep.ID {
		t.Fatalf("leftover row of a deleted session surfaced: %+v", hits)
	}
	s.messagesPurged.Store(false)
	if _, err = s.BackfillMessageIndex(ctx, 64); err != nil {
		t.Fatal(err)
	}
	if cjkRows(t, s, gone.ID) != 0 || indexRows(t, s, gone.ID) != 0 || len(cjkMatches(t, s, cjkPhrase("删除"))) != 0 {
		t.Fatal("backfill did not purge the leftover from both indexes")
	}
	// A CJK row without metadata (an older binary purged only the trigram
	// side) is invisible to searches.
	if _, err = s.db.Exec(`INSERT INTO hub_message_cjk_fts(rowid,body) VALUES(?,'删 除 的 部 署')`, seq); err != nil {
		t.Fatal(err)
	}
	if hits := searchAll(t, s, "部署", 10); len(hits) != 1 || hits[0].SessionID != keep.ID {
		t.Fatalf("orphan CJK row surfaced: %+v", hits)
	}
	if historyFingerprint(t, s) != history {
		t.Fatal("deleting from the CJK index changed history rows")
	}
}

func TestCJKIndexCatchesUpOnATrigramOnlyDatabaseResumably(t *testing.T) {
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
		turnReply(t, s, session.ID, hub.ComposerTurnInput{Prompt: fmt.Sprintf("旧问题 部署 %d", turn)}, "native", fmt.Sprintf("旧回答 回滚 %d", turn))
	}
	turnReply(t, s, deleted.ID, hub.ComposerTurnInput{Prompt: "已删除的部署"}, "native-d", "已删除的回滚")
	if err = s.DeleteSession(ctx, deleted.ID); err != nil {
		t.Fatal(err)
	}
	// Indexed by the trigram-only release: its backfill is done, the CJK
	// index does not exist yet.
	for {
		progress, err := s.BackfillMessageIndex(ctx, 64)
		if err != nil {
			t.Fatal(err)
		}
		if progress.Done {
			break
		}
	}
	dropMessageIndex(t, s.db, cjkIndexTables...)
	history := historyFingerprint(t, s)
	var trigramRows string
	if err = s.db.QueryRow(`SELECT count(*)||'/'||sum(seq) FROM hub_message_index`).Scan(&trigramRows); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	trigram, cjk := cjkCursor(t, s)
	if cjk != 0 || trigram == 0 {
		t.Fatalf("fresh CJK cursor %d behind trigram cursor %d expected", cjk, trigram)
	}
	if hits := searchAll(t, s, "部署", 10); len(hits) != 0 {
		t.Fatal("CJK index claimed history it had not caught up on", hits)
	}
	if hits := searchAll(t, s, "旧问题", 10); len(hits) != 6 {
		t.Fatalf("the trigram index stopped answering meanwhile: %d", len(hits))
	}
	progress, err := s.BackfillMessageIndex(ctx, 5)
	if err != nil || progress.Done || progress.Scanned != 5 || progress.Total != uint64(trigram) {
		t.Fatalf("first catch-up batch: %+v %v", progress, err)
	}
	if after, cjk := cjkCursor(t, s); after != trigram || cjk != 5 {
		t.Fatalf("catch-up moved the trigram cursor %d→%d or CJK cursor to %d", trigram, after, cjk)
	}
	// Resume across a restart from the durable cursor.
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	last := progress.Scanned
	for range 100 {
		if progress, err = s.BackfillMessageIndex(ctx, 5); err != nil {
			t.Fatal(err)
		}
		if progress.Scanned <= last && !progress.Done {
			t.Fatalf("catch-up did not advance: %+v", progress)
		}
		last = progress.Scanned
		if progress.Done {
			break
		}
	}
	if !progress.Done || progress.Scanned != progress.Total {
		t.Fatalf("catch-up never finished: %+v", progress)
	}
	if hits := searchAll(t, s, "部署", 10); len(hits) != 6 {
		t.Fatalf("caught-up questions: %d", len(hits))
	}
	if hits := searchAll(t, s, "回滚", 10); len(hits) != 6 {
		t.Fatalf("caught-up answers: %d", len(hits))
	}
	if cjkRows(t, s, deleted.ID) != 0 {
		t.Fatal("catch-up indexed a soft-deleted session")
	}
	var after string
	if err = s.db.QueryRow(`SELECT count(*)||'/'||sum(seq) FROM hub_message_index`).Scan(&after); err != nil || after != trigramRows {
		t.Fatalf("catch-up rewrote the trigram index metadata: %s → %s %v", trigramRows, after, err)
	}
	if historyFingerprint(t, s) != history {
		t.Fatal("catch-up changed history rows")
	}
	// A message an older binary committed (trigram rows only) is picked up by
	// the next trigram pass, which moves the CJK cursor with it.
	newest := turnReply(t, s, session.ID, hub.ComposerTurnInput{Prompt: "较新的租户问题"}, "native", "较新的回答")
	for _, statement := range []string{
		`DELETE FROM hub_message_cjk_fts WHERE rowid IN (SELECT seq FROM hub_message_index WHERE turn=?)`,
		`DELETE FROM hub_message_cjk_rows WHERE seq IN (SELECT seq FROM hub_message_index WHERE turn=?)`,
	} {
		if _, err = s.db.Exec(statement, newest.Turn.ID); err != nil {
			t.Fatal(err)
		}
	}
	if hits := searchAll(t, s, "租户", 10); len(hits) != 0 {
		t.Fatal("fixture: the older binary's message is already in the CJK index")
	}
	for range 100 {
		if progress, err = s.BackfillMessageIndex(ctx, 5); err != nil {
			t.Fatal(err)
		}
		if progress.Done {
			break
		}
	}
	if hits := searchAll(t, s, "租户", 10); len(hits) != 1 {
		t.Fatalf("the trigram pass did not add an older binary's message to the CJK index: %+v", hits)
	}
	if trigram, cjk := cjkCursor(t, s); trigram != cjk || uint64(cjk) != progress.Total {
		t.Fatalf("cursors after the trigram pass: trigram=%d cjk=%d total=%d", trigram, cjk, progress.Total)
	}
	// Running it again is a cheap no-op that rewrites nothing.
	before := cjkRows(t, s, "")
	if again, err := s.BackfillMessageIndex(ctx, 5); err != nil || !again.Done || cjkRows(t, s, "") != before {
		t.Fatalf("finished backfill moved: %+v %v", again, err)
	}
}
