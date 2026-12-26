package searchindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

const (
	searchIndexedBudget = 512
	searchScanBudget    = 2048
	searchBatch         = 64
	maxBackfillEvents   = 8192
	tailCatchUpBatch    = 2048
	tailCatchUpMaxSteps = 4
	purgeBound          = 4096
)

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS search_messages(
		seq INTEGER PRIMARY KEY,
		session TEXT NOT NULL,
		turn TEXT NOT NULL,
		role TEXT NOT NULL,
		time INTEGER NOT NULL,
		body TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS search_messages_session ON search_messages(session,seq)`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS search_trigram_fts USING fts5(body,content='',contentless_delete=1,tokenize='trigram')`,
	`CREATE TABLE IF NOT EXISTS search_state(id INTEGER PRIMARY KEY CHECK(id=1),scanned INTEGER NOT NULL CHECK(scanned>=0))`,
	`INSERT OR IGNORE INTO search_state(id,scanned) VALUES(1,0)`,
}

// Index is a dedicated, completely rebuildable FTS5 search projection backed by
// <searchDir>/index.sqlite (WAL mode + busy_timeout, zero exclusive .lock file).
// It stores only final user/assistant message text (never deltas or tool output)
// tailed in bounded batches from hub.MessageSearchSource.
type Index struct {
	db     *sql.DB
	source hub.MessageSearchSource
	syncMu sync.Mutex
}

// Open opens or creates <searchDir>/index.sqlite backed by source.
func Open(ctx context.Context, searchDir string, source hub.MessageSearchSource) (*Index, error) {
	if storage.Missing(source) {
		return nil, errors.New("message search source required")
	}
	canonical, err := privatefs.EnsureDir(searchDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(canonical, "index.sqlite")
	file, err := privatefs.OpenFile(path)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Opaque: url.PathEscape(path), RawQuery: "_txlock=immediate"}).String()
	db, err := driver.Open(dsn, func(conn *sqlite3.Conn) error {
		if err := fts5.Register(conn); err != nil {
			return err
		}
		for _, pragma := range []string{
			"PRAGMA busy_timeout=5000",
			"PRAGMA foreign_keys=ON",
			"PRAGMA journal_mode=WAL",
			"PRAGMA synchronous=NORMAL",
		} {
			if err := conn.Exec(pragma); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("configure search index SQLite: %w", err)
	}
	idx := &Index{db: db, source: source}
	if err := idx.transaction(ctx, func(tx *sql.Tx) error {
		for _, stmt := range slices.Concat(schemaStatements, cjkSearchStatements) {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		_ = db.Close()
		return nil, err
	}
	return idx, nil
}

// Close closes the dedicated search index SQLite handle.
func (idx *Index) Close() error {
	if idx == nil || idx.db == nil {
		return nil
	}
	return normalizeError(idx.db.Close())
}

func normalizeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrConnDone) {
		return storage.ErrClosed
	}
	return err
}

func (idx *Index) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := idx.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// BackfillMessageIndex tails at most maxEvents further history sequences from
// the configured MessageSearchSource and commits them into index.sqlite.
func (idx *Index) BackfillMessageIndex(ctx context.Context, maxEvents int) (progress hub.MessageIndexProgress, err error) {
	defer func() { err = normalizeError(err) }()
	if maxEvents < 1 || maxEvents > maxBackfillEvents {
		return progress, errors.New("message backfill batch must be 1..8192 history sequences")
	}
	idx.syncMu.Lock()
	defer idx.syncMu.Unlock()

	var scanned int64
	if err := idx.db.QueryRowContext(ctx, `SELECT scanned FROM search_state WHERE id=1`).Scan(&scanned); err != nil {
		return progress, err
	}
	if scanned < 0 {
		scanned = 0
	}
	events, examinedTo, total, err := idx.source.SearchableMessagesAfter(ctx, uint64(scanned), maxEvents)
	if err != nil {
		return progress, err
	}
	if len(events) > 0 || examinedTo > uint64(scanned) {
		if err := idx.transaction(ctx, func(tx *sql.Tx) error {
			for _, ev := range events {
				if strings.TrimSpace(ev.Text) == "" {
					continue
				}
				res, err := tx.ExecContext(ctx,
					`INSERT OR IGNORE INTO search_messages(seq,session,turn,role,time,body) VALUES(?,?,?,?,?,?)`,
					int64(ev.Sequence), ev.SessionID, ev.TurnID, string(ev.Role), ev.Time, ev.Text,
				)
				if err != nil {
					return err
				}
				added, err := res.RowsAffected()
				if err != nil {
					return err
				}
				if added == 1 {
					if _, err := tx.ExecContext(ctx, `INSERT INTO search_trigram_fts(rowid,body) VALUES(?,?)`, int64(ev.Sequence), ev.Text); err != nil {
						return err
					}
				}
				if err := indexCJK(ctx, tx, int64(ev.Sequence), ev.Text); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, `UPDATE search_state SET scanned=max(scanned,?) WHERE id=1`, int64(examinedTo))
			return err
		}); err != nil {
			return progress, err
		}
	}
	effective := max(uint64(scanned), examinedTo)
	return hub.MessageIndexProgress{
		Scanned: effective,
		Total:   total,
		Done:    effective >= total,
	}, nil
}

func (idx *Index) catchUpTail(ctx context.Context) error {
	for range tailCatchUpMaxSteps {
		if err := ctx.Err(); err != nil {
			return err
		}
		progress, err := idx.BackfillMessageIndex(ctx, tailCatchUpBatch)
		if err != nil {
			return err
		}
		if progress.Done {
			return nil
		}
	}
	return nil
}

type messageLookup struct {
	table, match string
}

type searchCandidate struct {
	seq           uint64
	session, turn string
	role          string
	at            int64
	body          string
}

// SearchMessages runs a bounded tail catch-up for instant read-your-writes,
// queries index.sqlite (trigram FTS5, CJK FTS5, or bounded recent scan),
// verifies live session/version-line visibility via MessageSearchSource,
// lazily purges soft-deleted sessions, and attaches archived tab flags.
func (idx *Index) SearchMessages(ctx context.Context, query string, cursor hub.MessageSearchCursor, limit int) (page hub.MessageSearchPage, err error) {
	defer func() { err = normalizeError(err) }()
	terms, err := hub.ParseMessageQuery(query)
	if err != nil {
		return page, err
	}
	if limit < 1 || limit > hub.MaxMessageSearchPage || cursor.Before > math.MaxInt64 {
		return page, errors.New("bounded message search cursor/limit required")
	}
	if err = idx.catchUpTail(ctx); err != nil {
		return hub.MessageSearchPage{}, err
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
		lookup = messageLookup{table: "search_cjk_fts", match: strings.Join(characters, " AND ")}
	case len(trigrams) != 0:
		lookup = messageLookup{table: "search_trigram_fts", match: strings.Join(trigrams, " AND ")}
	}
	budget := searchScanBudget
	if lookup.table != "" {
		budget = searchIndexedBudget
	}
	before := int64(math.MaxInt64)
	if cursor.Before != 0 {
		before = int64(cursor.Before)
	}

	sessions := make(map[string]hub.SearchSessionMeta)
	var staleSessions []string
	exhausted := false
	page.Hits = []hub.MessageHit{}
	for page.Examined < budget && len(page.Hits) <= limit {
		if err = ctx.Err(); err != nil {
			return hub.MessageSearchPage{}, err
		}
		want := min(searchBatch, budget-page.Examined)
		candidates, err := idx.searchCandidates(ctx, lookup, before, want)
		if err != nil {
			return hub.MessageSearchPage{}, err
		}
		for _, candidate := range candidates {
			page.Examined++
			before = int64(candidate.seq)
			meta, seen := sessions[candidate.session]
			if !seen {
				meta, err = idx.source.SearchSessionMeta(ctx, candidate.session)
				if err != nil {
					return hub.MessageSearchPage{}, err
				}
				sessions[candidate.session] = meta
				if !meta.Visible {
					staleSessions = append(staleSessions, candidate.session)
				}
			}
			if !meta.VisibleSequence(candidate.seq) || !hub.MatchMessage(candidate.body, terms) {
				continue
			}
			snippet, matches, _ := hub.MessageSnippet(candidate.body, terms)
			page.Hits = append(page.Hits, hub.MessageHit{
				SessionID: candidate.session,
				Title:     meta.Title,
				Workspace: meta.Workspace,
				Sequence:  candidate.seq,
				TurnID:    candidate.turn,
				Role:      hub.MessageRole(candidate.role),
				Snippet:   snippet,
				Matches:   matches,
				Time:      candidate.at,
			})
			if len(page.Hits) > limit {
				break
			}
		}
		if len(candidates) < want {
			exhausted = true
			break
		}
	}

	if len(staleSessions) > 0 {
		_ = idx.purgeSessions(ctx, staleSessions)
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
	archived, err := idx.source.ArchivedSessions(ctx, ids)
	if err != nil {
		return hub.MessageSearchPage{}, err
	}
	for i := range page.Hits {
		page.Hits[i].Archived = archived[page.Hits[i].SessionID]
	}
	return page, nil
}

func (idx *Index) searchCandidates(ctx context.Context, lookup messageLookup, before int64, limit int) ([]searchCandidate, error) {
	var rows *sql.Rows
	var err error
	if lookup.table != "" {
		rows, err = idx.db.QueryContext(ctx,
			`SELECT m.seq,m.session,m.turn,m.role,m.time,m.body FROM `+lookup.table+` f JOIN search_messages m ON m.seq=f.rowid WHERE `+lookup.table+` MATCH ? AND f.rowid<? ORDER BY f.rowid DESC LIMIT ?`,
			lookup.match, before, limit,
		)
	} else {
		rows, err = idx.db.QueryContext(ctx,
			`SELECT seq,session,turn,role,time,body FROM search_messages WHERE seq<? ORDER BY seq DESC LIMIT ?`,
			before, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	var candidates []searchCandidate
	for rows.Next() {
		var c searchCandidate
		if err = rows.Scan(&c.seq, &c.session, &c.turn, &c.role, &c.at, &c.body); err != nil {
			break
		}
		candidates = append(candidates, c)
	}
	return candidates, errors.Join(err, rows.Err(), rows.Close())
}

func (idx *Index) purgeSessions(ctx context.Context, sessions []string) error {
	idx.syncMu.Lock()
	defer idx.syncMu.Unlock()
	return idx.transaction(ctx, func(tx *sql.Tx) error {
		const victims = `SELECT seq FROM search_messages WHERE session=? ORDER BY seq LIMIT ?`
		for _, sessionID := range sessions {
			if _, err := tx.ExecContext(ctx, `DELETE FROM search_trigram_fts WHERE rowid IN (`+victims+`)`, sessionID, purgeBound); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM search_cjk_fts WHERE rowid IN (SELECT seq FROM search_cjk_rows WHERE seq IN (`+victims+`))`, sessionID, purgeBound); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM search_cjk_rows WHERE seq IN (`+victims+`)`, sessionID, purgeBound); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM search_messages WHERE seq IN (`+victims+`)`, sessionID, purgeBound); err != nil {
				return err
			}
		}
		return nil
	})
}

// ArchivedSessions forwards archived-tab lookups to the configured MessageSearchSource.
func (idx *Index) ArchivedSessions(ctx context.Context, ids []string) (map[string]bool, error) {
	return idx.source.ArchivedSessions(ctx, ids)
}

var _ hub.MessageSearchStore = (*Index)(nil)
