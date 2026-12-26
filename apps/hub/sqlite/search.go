package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
)

// Message index layout. hub_message_index holds one row per indexed message
// (its product history sequence, session, Turn, role and time); the FTS5 table
// is contentless, so the text itself stays only in hub_events and every snippet
// is cut from there. Trigram tokens give case-insensitive substring matches,
// Chinese included, for words of three or more characters; the CJK index of
// search_cjk.go covers Chinese, Japanese and Korean words of any length.
//
// The tables are derived data created idempotently without a schema version:
// an older binary ignores them, and whatever it commits meanwhile is picked up
// by the resumable backfill, whose cursor only ever moves forward over
// sequences it has examined.
var messageSearchStatements = []string{
	`CREATE TABLE IF NOT EXISTS hub_message_index(seq INTEGER PRIMARY KEY,session TEXT NOT NULL,turn TEXT NOT NULL,role TEXT NOT NULL,time INTEGER NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS hub_message_index_session ON hub_message_index(session,seq)`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS hub_message_fts USING fts5(body,content='',contentless_delete=1,tokenize='trigram')`,
	`CREATE TABLE IF NOT EXISTS hub_message_index_state(id INTEGER PRIMARY KEY CHECK(id=1),scanned INTEGER NOT NULL CHECK(scanned>=0))`,
	`INSERT OR IGNORE INTO hub_message_index_state(id,scanned) VALUES(1,0)`,
}

const (
	// messageSearchIndexedBudget bounds the index candidates one page examines
	// when the query has a word the trigram or the CJK index can look up.
	messageSearchIndexedBudget = 512
	// messageSearchScanBudget bounds the newest messages one page scans when
	// no index can: every word is shorter than hub.MinIndexedTermRunes and has
	// no CJK character (short latin words, digits, punctuation).
	messageSearchScanBudget = 2048
	messageSearchBatch      = 64
	// maxBackfillEvents bounds one backfill transaction.
	maxBackfillEvents = 8192
	// A dense run of messages costs much more than the same number of
	// tool events. Yield the writer after either limit. The first message
	// always makes progress, even if it alone exceeds the byte budget.
	backfillMessageLimit = 256
	backfillTextBudget   = 1 << 20
	// messagePurgeBound bounds the index rows one transaction removes for a
	// soft-deleted session; the rest is purged by later backfill passes, and
	// searches skip deleted sessions regardless.
	messagePurgeBound = 4096
	maxArchivedLookup = 256
)

func messageSearchSchema(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range slices.Concat(messageSearchStatements, cjkSearchStatements) {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// messageText is the SQL that reads a history row's message text: the user's
// own words on a Turn's input entry, the text of an interjection receipt or of
// a final assistant message, and NULL for everything else (tool calls and
// results, reasoning, deltas, timeline and status rows).
const messageText = `CASE json_extract(e.data,'$.event.kind') WHEN 'message' THEN json_extract(e.data,'$.event.text') WHEN 'input_delivered' THEN json_extract(e.data,'$.event.text') WHEN '' THEN CASE WHEN json_extract(e.data,'$.timeline') IS NULL THEN json_extract(e.data,'$.input') END END`
const messageRole = `CASE json_extract(e.data,'$.event.kind') WHEN 'message' THEN 'assistant' ELSE 'user' END`

// indexOrdinaryMessage writes both indexes after the caller has checked
// session visibility in this transaction. A message present in the trigram
// index before the CJK upgrade still gets its CJK row.
func indexOrdinaryMessage(ctx context.Context, tx *sql.Tx, seq int64, session, turn string, role hub.MessageRole, text string, at int64) error {
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO hub_message_index(seq,session,turn,role,time) VALUES(?,?,?,?,?)`, seq, session, turn, string(role), at)
	if err != nil {
		return err
	}
	added, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if added == 1 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO hub_message_fts(rowid,body) VALUES(?,?)`, seq, text); err != nil {
			return err
		}
	}
	return indexCJK(ctx, tx, seq, text)
}

// indexInserted indexes the history row the caller just inserted.
func indexInserted(ctx context.Context, tx *sql.Tx, inserted sql.Result, session, turn string, role hub.MessageRole, text string, at int64) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	seq, err := inserted.LastInsertId()
	if err != nil {
		return err
	}
	ordinary, err := liveSessions{}.ordinary(ctx, tx, session)
	if err != nil || !ordinary {
		return err
	}
	return indexOrdinaryMessage(ctx, tx, seq, session, turn, role, text, at)
}

// purgeSessionMessages removes at most bound messages of one session from
// both indexes and reports whether more remain. The history rows themselves
// are untouched.
func purgeSessionMessages(ctx context.Context, tx *sql.Tx, session string, bound int) (bool, error) {
	const victims = `SELECT seq FROM hub_message_index WHERE session=? ORDER BY seq LIMIT ?`
	if _, err := tx.ExecContext(ctx, `DELETE FROM hub_message_fts WHERE rowid IN (`+victims+`)`, session, bound); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM hub_message_cjk_fts WHERE rowid IN (SELECT seq FROM hub_message_cjk_rows WHERE seq IN (`+victims+`))`, session, bound); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM hub_message_cjk_rows WHERE seq IN (`+victims+`)`, session, bound); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM hub_message_index WHERE seq IN (`+victims+`)`, session, bound); err != nil {
		return false, err
	}
	var more int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT 1 FROM hub_message_index WHERE session=? LIMIT 1)`, session).Scan(&more)
	return more != 0, err
}

// purgeDeletedMessages removes at most messagePurgeBound index rows of one
// soft-deleted session and reports whether it found any to remove.
func purgeDeletedMessages(ctx context.Context, tx *sql.Tx) (bool, error) {
	var session string
	err := tx.QueryRowContext(ctx, `SELECT session FROM hub_message_index WHERE session IN (SELECT id FROM hub_sessions WHERE NOT (`+notDeletedFilter+`)) LIMIT 1`).Scan(&session)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = purgeSessionMessages(ctx, tx, session, messagePurgeBound)
	return err == nil, err
}

type backfillRow struct {
	seq           int64
	session, turn string
	role          hub.MessageRole
	text          string
	at            int64
}

// liveSessions remembers, for one backfill transaction, which sessions are
// live ordinary conversations whose messages belong in the indexes.
type liveSessions map[string]bool

func (l liveSessions) ordinary(ctx context.Context, tx *sql.Tx, session string) (bool, error) {
	if ok, seen := l[session]; seen {
		return ok, nil
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM hub_sessions WHERE id=? AND `+ordinarySessionFilter, session).Scan(&count); err != nil {
		return false, err
	}
	l[session] = count == 1
	return count == 1, nil
}

// BackfillMessageIndex indexes messages committed before the indexes existed
// (or by an older binary), examining at most maxEvents further history
// sequences in one transaction. Two durable cursors make it resumable across
// restarts. While the CJK cursor is behind the trigram cursor (a database
// whose trigram index predates the CJK index), a batch catches the CJK index
// up over already-indexed messages; otherwise it advances the trigram pass,
// which writes both indexes, and the CJK cursor moves with it. The CJK cursor
// never passes the trigram one, so whatever an older binary's backfill adds to
// hub_message_index lands above it. Progress reports the CJK cursor, the lower
// of the two. It reads hub_events and never changes them.
func (s *Store) BackfillMessageIndex(ctx context.Context, maxEvents int) (progress hub.MessageIndexProgress, err error) {
	defer func() { err = normalizeStoreError(err) }()
	if maxEvents < 1 || maxEvents > maxBackfillEvents {
		return progress, errors.New("message backfill batch must be 1..8192 history sequences")
	}
	purged := false
	err = s.transaction(ctx, func(tx *sql.Tx) error {
		if !s.messagesPurged.Load() {
			var err error
			if purged, err = purgeDeletedMessages(ctx, tx); err != nil {
				return err
			}
		}
		var scanned, cjk, total int64
		if err := tx.QueryRowContext(ctx, `SELECT scanned FROM hub_message_index_state WHERE id=1`).Scan(&scanned); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT scanned FROM hub_message_cjk_state WHERE id=1`).Scan(&cjk); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(seq),0) FROM hub_events`).Scan(&total); err != nil {
			return err
		}
		catchUp := cjk < scanned
		from, limit := scanned, total
		if catchUp {
			from, limit = cjk, scanned
		}
		upper := min(limit, from+int64(maxEvents))
		if upper > from {
			var err error
			upper, err = backfillMessages(ctx, tx, from, upper, catchUp)
			if err != nil {
				return err
			}
		}
		progress = hub.MessageIndexProgress{Scanned: uint64(max(upper, 0)), Total: uint64(max(total, 0)), Done: upper >= total}
		if upper <= from {
			return nil
		}
		if catchUp {
			_, err := tx.ExecContext(ctx, `UPDATE hub_message_cjk_state SET scanned=? WHERE id=1`, upper)
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE hub_message_index_state SET scanned=? WHERE id=1`, upper); err != nil {
			return err
		}
		// Both indexes were written through the same sequence.
		_, err = tx.ExecContext(ctx, `UPDATE hub_message_cjk_state SET scanned=max(scanned,?) WHERE id=1`, upper)
		return err
	})
	if err == nil && !purged {
		s.messagesPurged.Store(true)
	}
	return progress, err
}

// backfillMessages returns the last sequence examined, including gaps
// containing only non-message events. Only advance past text that was
// processed or deliberately excluded by the visibility check.
func backfillMessages(ctx context.Context, tx *sql.Tx, from, upper int64, catchUp bool) (int64, error) {
	query := `SELECT e.seq,e.session,coalesce(e.turn,''),` + messageRole + `,` + messageText + `,coalesce(json_extract(e.data,'$.time'),0)
		FROM hub_events e WHERE e.seq>? AND e.seq<=? AND json_extract(e.data,'$.event.kind') IN ('message','input_delivered','') ORDER BY e.seq`
	if catchUp {
		query = `SELECT m.seq,m.session,m.turn,m.role,` + messageText + `,m.time
			FROM hub_message_index m JOIN hub_events e ON e.seq=m.seq WHERE m.seq>? AND m.seq<=? ORDER BY m.seq`
	}
	rows, err := tx.QueryContext(ctx, query, from, upper)
	if err != nil {
		return 0, err
	}
	var found []backfillRow
	remaining := backfillTextBudget
	for rows.Next() {
		var row backfillRow
		var text sql.NullString
		if err = rows.Scan(&row.seq, &row.session, &row.turn, &row.role, &text, &row.at); err != nil {
			break
		}
		if !text.Valid || strings.TrimSpace(text.String) == "" {
			continue
		}
		if len(found) > 0 && len(text.String) > remaining {
			upper = row.seq - 1
			break
		}
		row.text = text.String
		found = append(found, row)
		remaining -= len(row.text)
		if len(found) == backfillMessageLimit || remaining <= 0 {
			upper = row.seq
			break
		}
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return 0, err
	}
	live := liveSessions{}
	for _, row := range found {
		ordinary, err := live.ordinary(ctx, tx, row.session)
		if err != nil {
			return 0, err
		}
		if !ordinary {
			continue
		}
		if catchUp {
			err = indexCJK(ctx, tx, row.seq, row.text)
		} else {
			err = indexOrdinaryMessage(ctx, tx, row.seq, row.session, row.turn, row.role, row.text, row.at)
		}
		if err != nil {
			return 0, err
		}
	}
	return upper, nil
}

// searchSession is what a page needs to know about a hit's session: whether
// it is a live ordinary conversation and which history ranges its current
// version line shows (nil shows everything).
type searchSession struct {
	ok              bool
	title, location string
	lined           bool
	ranges          [][2]uint64
}

func (v searchSession) visible(seq uint64) bool {
	if !v.lined {
		return true
	}
	for _, r := range v.ranges {
		if seq >= r[0] && seq <= r[1] {
			return true
		}
	}
	return false
}

func (s *Store) searchSession(ctx context.Context, id string) (searchSession, error) {
	session, err := read[hub.Session](ctx, s.list, `SELECT data FROM hub_sessions WHERE id=? AND `+ordinarySessionFilter, id)
	if errors.Is(err, sql.ErrNoRows) {
		return searchSession{}, nil
	}
	if err != nil {
		return searchSession{}, err
	}
	result := searchSession{ok: true, title: session.Title, location: session.Workspace}
	line, lined, err := activeLineOf(ctx, s.list, session)
	if err != nil {
		return searchSession{}, err
	}
	if lined {
		result.lined, result.ranges = true, segmentRanges(line)
	}
	return result, nil
}

type searchCandidate struct {
	seq           uint64
	session, turn string
	role          string
	at            int64
	text          sql.NullString
}

// SearchMessages reads one bounded page of committed messages matching every
// word of query, newest first. Words of three or more characters can go
// through the trigram index and words with CJK characters through the CJK
// index; a page uses the one index that constrains more of the words (the
// trigram index on a tie) and checks every candidate against all words. Only
// a query whose words are all short with no CJK character (short latin words,
// digits, punctuation) scans the newest index rows instead. Either way one page
// examines a fixed budget of candidates and reports where to continue, so no
// request walks a whole session or the whole history. Deleted, Worker and
// companion sessions and messages outside the session's current version line
// are skipped.
func (s *Store) SearchMessages(ctx context.Context, query string, cursor hub.MessageSearchCursor, limit int) (page hub.MessageSearchPage, err error) {
	defer func() { err = normalizeStoreError(err) }()
	terms, err := hub.ParseMessageQuery(query)
	if err != nil {
		return page, err
	}
	if limit < 1 || limit > hub.MaxMessageSearchPage || cursor.Before > math.MaxInt64 {
		return page, errors.New("bounded message search cursor/limit required")
	}
	var trigrams, characters []string
	for _, term := range terms {
		if utf8.RuneCountInString(term) >= hub.MinIndexedTermRunes {
			trigrams = append(trigrams, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
		}
		if phrase := cjkPhrase(term); phrase != "" {
			characters = append(characters, phrase)
		}
	}
	var lookup messageLookup
	switch {
	case len(characters) > len(trigrams):
		lookup = messageLookup{table: "hub_message_cjk_fts", match: strings.Join(characters, " AND ")}
	case len(trigrams) != 0:
		lookup = messageLookup{table: "hub_message_fts", match: strings.Join(trigrams, " AND ")}
	}
	budget := messageSearchScanBudget
	if lookup.table != "" {
		budget = messageSearchIndexedBudget
	}
	before := int64(math.MaxInt64)
	if cursor.Before != 0 {
		before = int64(cursor.Before)
	}
	sessions := map[string]searchSession{}
	exhausted := false
	page.Hits = []hub.MessageHit{}
	for page.Examined < budget && len(page.Hits) <= limit {
		if err = ctx.Err(); err != nil {
			return hub.MessageSearchPage{}, err
		}
		want := min(messageSearchBatch, budget-page.Examined)
		candidates, err := s.searchCandidates(ctx, lookup, before, want)
		if err != nil {
			return hub.MessageSearchPage{}, err
		}
		for _, candidate := range candidates {
			page.Examined++
			before = int64(candidate.seq)
			session, seen := sessions[candidate.session]
			if !seen {
				if session, err = s.searchSession(ctx, candidate.session); err != nil {
					return hub.MessageSearchPage{}, err
				}
				sessions[candidate.session] = session
			}
			if !session.ok || !session.visible(candidate.seq) || !candidate.text.Valid || !hub.MatchMessage(candidate.text.String, terms) {
				continue
			}
			snippet, matches, _ := hub.MessageSnippet(candidate.text.String, terms)
			page.Hits = append(page.Hits, hub.MessageHit{SessionID: candidate.session, Title: session.title, Workspace: session.location,
				Sequence: candidate.seq, TurnID: candidate.turn, Role: hub.MessageRole(candidate.role), Snippet: snippet, Matches: matches, Time: candidate.at})
			if len(page.Hits) > limit {
				break
			}
		}
		if len(candidates) < want {
			exhausted = true
			break
		}
	}
	switch {
	case len(page.Hits) > limit:
		page.Hits = page.Hits[:limit]
		page.Next, page.HasMore = hub.MessageSearchCursor{Before: page.Hits[limit-1].Sequence}, true
	case !exhausted:
		page.Next, page.HasMore = hub.MessageSearchCursor{Before: uint64(before)}, true
	}
	if len(page.Hits) == 0 {
		return page, nil
	}
	ids := make([]string, 0, len(page.Hits))
	for _, hit := range page.Hits {
		if !slices.Contains(ids, hit.SessionID) {
			ids = append(ids, hit.SessionID)
		}
	}
	archived, err := s.archivedSessions(ctx, ids)
	if err != nil {
		return hub.MessageSearchPage{}, err
	}
	for i := range page.Hits {
		page.Hits[i].Archived = archived[page.Hits[i].SessionID]
	}
	return page, nil
}

// messageLookup is the full-text index one search page reads and the FTS5
// expression it matches; the zero value scans the newest index rows instead.
// table is one of the two constant index names, never user input.
type messageLookup struct {
	table, match string
}

// searchCandidates reads the next batch of index rows below before, newest
// first, with each row's message text: through the lookup's index when it has
// one, otherwise straight down the index.
func (s *Store) searchCandidates(ctx context.Context, lookup messageLookup, before int64, limit int) ([]searchCandidate, error) {
	var rows *sql.Rows
	var err error
	if lookup.table != "" {
		rows, err = s.list.QueryContext(ctx, `SELECT m.seq,m.session,m.turn,m.role,m.time,`+messageText+` FROM `+lookup.table+` f JOIN hub_message_index m ON m.seq=f.rowid JOIN hub_events e ON e.seq=m.seq WHERE `+lookup.table+` MATCH ? AND f.rowid<? ORDER BY f.rowid DESC LIMIT ?`, lookup.match, before, limit)
	} else {
		rows, err = s.list.QueryContext(ctx, `SELECT m.seq,m.session,m.turn,m.role,m.time,`+messageText+` FROM hub_message_index m JOIN hub_events e ON e.seq=m.seq WHERE m.seq<? ORDER BY m.seq DESC LIMIT ?`, before, limit)
	}
	if err != nil {
		return nil, err
	}
	var candidates []searchCandidate
	for rows.Next() {
		var candidate searchCandidate
		if err = rows.Scan(&candidate.seq, &candidate.session, &candidate.turn, &candidate.role, &candidate.at, &candidate.text); err != nil {
			break
		}
		candidates = append(candidates, candidate)
	}
	return candidates, errors.Join(err, rows.Err(), rows.Close())
}

// ArchivedSessions reports which of the given sessions belong to a closed
// (archived) conversation tab of a developer worktree.
func (s *Store) ArchivedSessions(ctx context.Context, ids []string) (result map[string]bool, err error) {
	defer func() { err = normalizeStoreError(err) }()
	return s.archivedSessions(ctx, ids)
}

func (s *Store) archivedSessions(ctx context.Context, ids []string) (map[string]bool, error) {
	result := map[string]bool{}
	if len(ids) == 0 {
		return result, nil
	}
	if len(ids) > maxArchivedLookup {
		return nil, errors.New("archived lookup accepts at most 256 sessions")
	}
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		if id == "" || len(id) > 256 {
			return nil, errors.New("archived lookup requires bounded session identities")
		}
		args = append(args, id)
	}
	rows, err := s.list.QueryContext(ctx, `SELECT DISTINCT json_extract(tab.value,'$.session_id') FROM hub_conversation_tab_sets ts, json_each(ts.data,'$.tabs') tab WHERE json_extract(tab.value,'$.archived')=1 AND json_extract(tab.value,'$.session_id') IN (?`+strings.Repeat(",?", len(args)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		result[id] = true
	}
	return result, errors.Join(err, rows.Err(), rows.Close())
}

// forgetSessionMessages runs in the soft-delete transaction: the session's
// index rows go with it (at most messagePurgeBound now, the rest on a later
// backfill pass). Its history rows stay untouched.
func (s *Store) forgetSessionMessages(ctx context.Context, tx *sql.Tx, id string) error {
	if s.skipInlineSearchIndex.Load() {
		return nil
	}
	more, err := purgeSessionMessages(ctx, tx, id, messagePurgeBound)
	if err == nil && more {
		s.messagesPurged.Store(false)
	}
	return err
}
