package searchindex

import (
	"context"
	"database/sql"
	"strings"
	"unicode"
)

// cjkGap separates non-adjacent CJK runs so "部署 k8s，回滚" indexes as
// "部 署 x 回 滚" and "部署" never matches "部 署" or "部…署".
const cjkGap = "x"

var cjkSearchStatements = []string{
	`CREATE VIRTUAL TABLE IF NOT EXISTS search_cjk_fts USING fts5(body,content='',contentless_delete=1,tokenize='ascii')`,
	`CREATE TABLE IF NOT EXISTS search_cjk_rows(seq INTEGER PRIMARY KEY)`,
}

func cjkRune(r rune) bool {
	if r < 0x1100 {
		return false
	}
	return r == 0x30FC || r == 0xFF70 || unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Bopomofo)
}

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

func cjkPhrase(term string) string {
	body := cjkIndexText(term)
	if body == "" {
		return ""
	}
	return `"` + body + `"`
}

func indexCJK(ctx context.Context, tx *sql.Tx, seq int64, text string) error {
	body := cjkIndexText(text)
	if body == "" {
		return nil
	}
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO search_cjk_rows(seq) VALUES(?)`, seq)
	if err != nil {
		return err
	}
	if added, err := result.RowsAffected(); err != nil || added != 1 {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO search_cjk_fts(rowid,body) VALUES(?,?)`, seq, body)
	return err
}
