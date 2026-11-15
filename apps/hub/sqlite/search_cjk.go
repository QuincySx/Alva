// INPUT: context, database/sql, unicode and the message index of search.go (hub_message_index rows, hub_events message text, ordinary-session filter)
// OUTPUT: the CJK character index (contentless FTS5 table of one-character tokens plus guard rows and a cursor), its text/phrase normalization, in-transaction writes and the bounded catch-up pass
// POS: [L7 Hub product storage] Lets one- and two-character Chinese/Japanese/Korean words use an index over the whole history; derived data that never rewrites hub_events
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
)

// The trigram index cannot look up words shorter than three characters, and
// most everyday Chinese words are two. The CJK index covers them: every Han
// ideograph, kana, hangul or bopomofo character of a message becomes its own
// token, and a word is looked up as the exact phrase of its characters.
//
// cjkIndexText is the whole normalization, applied alike to message text and
// to a query word: the CJK characters in order, separated by spaces, with
// cjkGap standing for each run of anything else between two of them (latin,
// digits, punctuation, whitespace); text before the first and after the last
// CJK character is dropped. So "部署 k8s，回滚" indexes as "部 署 x 回 滚" and
// "部署" never matches "部 署", "部…署" or "部门署". For a word that occurs in a
// message, the word's normalization is a run of consecutive tokens of the
// message's normalization, because the dropped edges are exactly the parts
// whose surroundings the word does not fix: the phrase lookup never misses a
// match, and MatchMessage still decides every candidate.
//
// The body is plain space-separated tokens, so the built-in ascii tokenizer
// (every non-ASCII character is a token character) splits it exactly as
// written, independent of SQLite's Unicode tables. CJK characters have no case,
// so case-insensitive matching needs no folding here.
const cjkGap = "x"

// hub_message_cjk_rows records which messages have a row in the contentless
// hub_message_cjk_fts, so writing a message twice (the trigram pass re-reading
// what a commit already indexed) is a no-op and a purge deletes exactly the
// rows that exist. hub_message_cjk_state is the catch-up cursor over
// hub_message_index for history indexed before this table existed.
var cjkSearchStatements = []string{
	`CREATE VIRTUAL TABLE IF NOT EXISTS hub_message_cjk_fts USING fts5(body,content='',contentless_delete=1,tokenize='ascii')`,
	`CREATE TABLE IF NOT EXISTS hub_message_cjk_rows(seq INTEGER PRIMARY KEY)`,
	`CREATE TABLE IF NOT EXISTS hub_message_cjk_state(id INTEGER PRIMARY KEY CHECK(id=1),scanned INTEGER NOT NULL CHECK(scanned>=0))`,
	`INSERT OR IGNORE INTO hub_message_cjk_state(id,scanned) VALUES(1,0)`,
}

// cjkRune reports whether r is indexed as a token of its own: Han ideographs,
// hiragana, katakana, hangul and bopomofo, plus the prolonged sound marks that
// sit inside katakana words.
func cjkRune(r rune) bool {
	if r < 0x1100 { // below the first hangul jamo: latin, greek, cyrillic, ...
		return false
	}
	return r == 0x30FC || r == 0xFF70 || unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Bopomofo)
}

// cjkIndexText normalizes message text or a query word for the CJK index; an
// empty result means there is nothing to index or look up.
func cjkIndexText(text string) string {
	var b strings.Builder
	gap := false
	for _, r := range text {
		if !cjkRune(r) {
			gap = true
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
			if gap {
				b.WriteString(cjkGap + " ")
			}
		}
		gap = false
		b.WriteRune(r)
	}
	return b.String()
}

// cjkPhrase is the FTS5 phrase that a message containing term must match, or
// "" when term has no CJK character. The body holds only CJK characters and
// cjkGap, so it never needs quoting.
func cjkPhrase(term string) string {
	body := cjkIndexText(term)
	if body == "" {
		return ""
	}
	return `"` + body + `"`
}

// indexCJK adds one message to the CJK index inside the caller's transaction,
// once: a message already there, or one without a CJK character, is skipped.
func indexCJK(ctx context.Context, tx *sql.Tx, seq int64, text string) error {
	body := cjkIndexText(text)
	if body == "" {
		return nil
	}
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO hub_message_cjk_rows(seq) VALUES(?)`, seq)
	if err != nil {
		return err
	}
	if added, err := result.RowsAffected(); err != nil || added != 1 {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO hub_message_cjk_fts(rowid,body) VALUES(?,?)`, seq, body)
	return err
}

// catchUpCJK adds the indexed messages with sequences in (from, upper] to the
// CJK index: history the trigram pass indexed before this index existed, or
// that an older binary indexed without it. It reads hub_message_index and the
// messages' text and changes neither.
func catchUpCJK(ctx context.Context, tx *sql.Tx, from, upper int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT m.seq,m.session,`+messageText+` FROM hub_message_index m JOIN hub_events e ON e.seq=m.seq WHERE m.seq>? AND m.seq<=? ORDER BY m.seq`, from, upper)
	if err != nil {
		return err
	}
	var found []backfillRow
	for rows.Next() {
		var row backfillRow
		var text sql.NullString
		if err = rows.Scan(&row.seq, &row.session, &text); err != nil {
			break
		}
		if text.Valid {
			row.text = text.String
			found = append(found, row)
		}
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	live := liveSessions{}
	for _, row := range found {
		ok, err := live.ordinary(ctx, tx, row.session)
		if err != nil {
			return err
		}
		if ok {
			if err = indexCJK(ctx, tx, row.seq, row.text); err != nil {
				return err
			}
		}
	}
	return nil
}
