// INPUT: context, database/sql, encoding/json, kernel/abi, llm/wire.
// OUTPUT: Atomic Session append/runtime reads and bounded Repository Page/PageBefore/Search metadata with pairing and tool-time columns.
// POS: [platform / durable storage] Typed execution fact authority with Inspector paths independent from runtime restoration.
package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/storage/redaction"
	"github.com/QuincySx/Alva/platform/storage/sqlite"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const MaxBatchRecords = 2 + 3*wire.MaxStreamContentBlocks
const maxRuntimeRecords = 4096
const maxRuntimeBytes = 64 << 20

// Account for retained decoded record/key overhead as well as stored bytes.
const runtimeRecordOverhead = 512

func (s *Session) AppendRecords(ctx context.Context, input []abi.SessionRecord) ([]abi.SessionRecord, error) {
	committed, err := s.appendRecords(ctx, input)
	return committed, ownCancellation(ctx, err)
}

// ownCancellation restores the caller's own context error when that context
// ended mid-operation. The driver reports its interrupt bare and database/sql
// reports ErrTxDone after rolling back on the context, neither carrying the
// context's error, so without this a user Stop or deadline landing inside a
// storage call would look like a storage fault to every layer above.
func ownCancellation(ctx context.Context, err error) error {
	if err != nil && ctx.Err() != nil && sqlite.CancelEffect(err) {
		return ctx.Err()
	}
	return err
}

func (s *Session) appendRecords(ctx context.Context, input []abi.SessionRecord) ([]abi.SessionRecord, error) {
	r := s.repository
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, storage.ErrClosed
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, s.owner, s.id); err != nil {
		return nil, err
	}
	committed, err := appendTx(ctx, tx, s.id, input)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return committed, nil
}

func appendTx(ctx context.Context, tx *sql.Tx, id string, input []abi.SessionRecord) ([]abi.SessionRecord, error) {
	if err := validateRecordBatchBudget(input); err != nil {
		return nil, err
	}
	owned := abi.CloneRecords(input)
	for index := range owned {
		if err := redaction.RedactRecord(&owned[index]); err != nil {
			return nil, err
		}
		record := owned[index]
		if err := record.Validate(); err != nil {
			return nil, err
		}
		if record.ID != "" || record.Sequence != 0 || !record.Time.IsZero() {
			return nil, errors.New("record identity is store-owned")
		}
	}
	var next uint64
	if err := tx.QueryRowContext(ctx, "SELECT next_seq FROM sessions WHERE id=?", id).Scan(&next); err != nil {
		return nil, err
	}
	if len(owned) == 0 {
		return nil, nil
	}
	initialNext := next
	needSeqs := make(map[uint64]struct{})
	if initialNext > 1 && owned[0].Parent == nil {
		needSeqs[initialNext-1] = struct{}{}
	}
	seenModelIntents := make(map[string]struct{})
	needModelIntents := make(map[string]struct{})
	seenToolIntents := make(map[[2]string]struct{})
	needToolIntents := make(map[[2]string]struct{})
	for index := range owned {
		record := &owned[index]
		seq := initialNext + uint64(index)
		if record.Parent != nil {
			if record.Parent.SessionID != id || record.Parent.Sequence == 0 || record.Parent.Sequence >= seq {
				return nil, errors.New("causal parent is outside committed/staged session")
			}
			if record.Parent.Sequence < initialNext {
				needSeqs[record.Parent.Sequence] = struct{}{}
			}
		}
		switch record.Kind {
		case abi.RecordModelIntent:
			seenModelIntents[record.ModelIntent.RequestID] = struct{}{}
		case abi.RecordModelOutcome:
			if _, ok := seenModelIntents[record.ModelOutcome.RequestID]; !ok {
				needModelIntents[record.ModelOutcome.RequestID] = struct{}{}
			}
		case abi.RecordToolIntent:
			seenToolIntents[[2]string{record.ToolIntent.RunID, record.ToolIntent.Call.ID}] = struct{}{}
		case abi.RecordToolOutcome:
			key := [2]string{record.ToolOutcome.RunID, record.ToolOutcome.CallID}
			if _, ok := seenToolIntents[key]; !ok {
				needToolIntents[key] = struct{}{}
			}
		}
	}
	dbParentIDs, err := fetchRecordIDsTx(ctx, tx, id, needSeqs)
	if err != nil {
		return nil, err
	}
	dbModelIntents, err := fetchModelIntentsTx(ctx, tx, id, needModelIntents)
	if err != nil {
		return nil, err
	}
	dbToolIntents, err := fetchToolIntentsTx(ctx, tx, id, needToolIntents)
	if err != nil {
		return nil, err
	}
	batchIDs := make(map[uint64]string, len(owned))
	loopModelIntents := make(map[string]struct{}, len(seenModelIntents))
	loopToolIntents := make(map[[2]string]struct{}, len(seenToolIntents))
	prevID := dbParentIDs[initialNext-1]
	for index := range owned {
		record := &owned[index]
		if record.Parent != nil {
			var parentID string
			var ok bool
			if record.Parent.Sequence < initialNext {
				parentID, ok = dbParentIDs[record.Parent.Sequence]
			} else {
				parentID, ok = batchIDs[record.Parent.Sequence]
			}
			if !ok {
				return nil, sql.ErrNoRows
			}
			if parentID != record.Parent.RecordID {
				return nil, errors.New("causal parent identity mismatch")
			}
		}
		var requestID, runID, callID, status, startedNS, endedNS any
		switch record.Kind {
		case abi.RecordModelIntent:
			requestID = record.ModelIntent.RequestID
			loopModelIntents[record.ModelIntent.RequestID] = struct{}{}
		case abi.RecordModelOutcome:
			requestID = record.ModelOutcome.RequestID
			status = record.ModelOutcome.Status
			if _, ok := loopModelIntents[record.ModelOutcome.RequestID]; !ok {
				if _, found := dbModelIntents[record.ModelOutcome.RequestID]; !found {
					return nil, errors.New("model outcome has no matching intent")
				}
			}
		case abi.RecordToolIntent:
			runID = record.ToolIntent.RunID
			callID = record.ToolIntent.Call.ID
			loopToolIntents[[2]string{record.ToolIntent.RunID, record.ToolIntent.Call.ID}] = struct{}{}
		case abi.RecordToolOutcome:
			runID = record.ToolOutcome.RunID
			callID = record.ToolOutcome.CallID
			status = record.ToolOutcome.Status
			if started := record.ToolOutcome.StartedAt; !started.IsZero() {
				startedNS = started.UnixNano()
			}
			if ended := record.ToolOutcome.EndedAt; !ended.IsZero() {
				endedNS = ended.UnixNano()
			}
			key := [2]string{record.ToolOutcome.RunID, record.ToolOutcome.CallID}
			if _, ok := loopToolIntents[key]; !ok {
				if _, found := dbToolIntents[key]; !found {
					return nil, errors.New("tool outcome has no matching intent")
				}
			}
		}
		record.Sequence = next
		record.ID = fmt.Sprintf("%s:%d", id, next)
		record.Time = time.Now().UTC()
		if record.Message != nil && record.Message.ID == "" {
			record.Message.ID = record.ID
		}
		if record.Parent == nil && next > 1 {
			if prevID == "" {
				return nil, sql.ErrNoRows
			}
			record.Parent = &abi.RecordReference{SessionID: id, RecordID: prevID, Sequence: next - 1}
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			return nil, err
		}
		artInput := storage.ArtifactInput{Kind: "typed-record-json", Name: record.ID, MediaType: "application/json", Processing: "Complete committed typed record JSON; inspection only reads requested byte ranges, never resumes execution", Data: encoded, Text: true}
		sha, err := validateArtifactInput(artInput, maxRecordBytes)
		if err != nil {
			return nil, err
		}
		info, err := insertArtifactTx(ctx, tx, id, artInput, sha, "")
		if err != nil {
			return nil, err
		}
		var parent any
		if record.Parent != nil {
			data, _ := json.Marshal(record.Parent)
			parent = string(data)
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO records(session_id,seq,id,time_ns,kind,namespace,type,schema_version,parent_json,summary,artifact_id,request_id,run_id,call_id,status,started_ns,ended_ns) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)", id, next, record.ID, record.Time.UnixNano(), record.Kind, record.Namespace, record.Type, record.SchemaVersion, parent, summary(*record), info.ID, requestID, runID, callID, status, startedNS, endedNS)
		if err != nil {
			return nil, fmt.Errorf("append typed record: %w", err)
		}
		batchIDs[next] = record.ID
		prevID = record.ID
		next++
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sessions SET next_seq=? WHERE id=?", next, id); err != nil {
		return nil, err
	}
	return abi.CloneRecords(owned), nil
}

func fetchRecordIDsTx(ctx context.Context, tx *sql.Tx, sessionID string, seqs map[uint64]struct{}) (map[uint64]string, error) {
	out := make(map[uint64]string, len(seqs))
	if len(seqs) == 0 {
		return out, nil
	}
	all := make([]uint64, 0, len(seqs))
	for seq := range seqs {
		all = append(all, seq)
	}
	for start := 0; start < len(all); start += 256 {
		end := min(start+256, len(all))
		batch := all[start:end]
		args := make([]any, 0, len(batch)+1)
		args = append(args, sessionID)
		placeholders := make([]string, len(batch))
		for i, seq := range batch {
			placeholders[i] = "?"
			args = append(args, seq)
		}
		rows, err := tx.QueryContext(ctx, "SELECT seq,id FROM records WHERE session_id=? AND seq IN ("+strings.Join(placeholders, ",")+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var seq uint64
			var recID string
			if err := rows.Scan(&seq, &recID); err != nil {
				rows.Close()
				return nil, err
			}
			out[seq] = recID
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

func fetchModelIntentsTx(ctx context.Context, tx *sql.Tx, sessionID string, reqIDs map[string]struct{}) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(reqIDs))
	if len(reqIDs) == 0 {
		return out, nil
	}
	all := make([]string, 0, len(reqIDs))
	for reqID := range reqIDs {
		all = append(all, reqID)
	}
	for start := 0; start < len(all); start += 256 {
		end := min(start+256, len(all))
		batch := all[start:end]
		args := make([]any, 0, len(batch)+1)
		args = append(args, sessionID)
		placeholders := make([]string, len(batch))
		for i, reqID := range batch {
			placeholders[i] = "?"
			args = append(args, reqID)
		}
		rows, err := tx.QueryContext(ctx, "SELECT request_id FROM records WHERE session_id=? AND kind='model_intent' AND request_id IN ("+strings.Join(placeholders, ",")+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var reqID string
			if err := rows.Scan(&reqID); err != nil {
				rows.Close()
				return nil, err
			}
			out[reqID] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

func fetchToolIntentsTx(ctx context.Context, tx *sql.Tx, sessionID string, keys map[[2]string]struct{}) (map[[2]string]struct{}, error) {
	out := make(map[[2]string]struct{}, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	all := make([][2]string, 0, len(keys))
	for key := range keys {
		all = append(all, key)
	}
	for start := 0; start < len(all); start += 64 {
		end := min(start+64, len(all))
		batch := all[start:end]
		args := make([]any, 0, len(batch)*2+1)
		args = append(args, sessionID)
		clauses := make([]string, len(batch))
		for i, key := range batch {
			clauses[i] = "(run_id=? AND call_id=?)"
			args = append(args, key[0], key[1])
		}
		rows, err := tx.QueryContext(ctx, "SELECT run_id,call_id FROM records WHERE session_id=? AND kind='tool_intent' AND ("+strings.Join(clauses, " OR ")+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var runID, callID string
			if err := rows.Scan(&runID, &callID); err != nil {
				rows.Close()
				return nil, err
			}
			out[[2]string{runID, callID}] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

func summary(record abi.SessionRecord) string {
	text := string(record.Kind)
	switch {
	case record.Message != nil:
		text = string(record.Message.Role) + ": " + record.Message.Text()
	case record.ToolIntent != nil:
		text = record.ToolIntent.Call.Name + " " + record.ToolIntent.Call.ID
	case record.ToolOutcome != nil:
		text = string(record.ToolOutcome.Status) + " " + record.ToolOutcome.CallID
	case record.ModelOutcome != nil:
		text = string(record.ModelOutcome.Status)
	case record.Kind == abi.RecordExtension:
		text = record.Namespace + "/" + record.Type
	}
	if len(text) > 256 {
		text = text[:256]
		for len(text) > 0 && !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return text
}

func (r *Repository) runtimeRecordBlobsLocked(ctx context.Context, owner, id string, after uint64, conversationOnly bool) ([][]byte, error) {
	if err := authorize(ctx, r.db, owner, id); err != nil {
		return nil, err
	}
	query := "SELECT r.artifact_id,a.bytes FROM records r LEFT JOIN artifacts a ON a.id=r.artifact_id AND a.session_id=r.session_id WHERE r.session_id=? AND r.seq>?"
	limit := maxRuntimeRecords
	if conversationOnly {
		query += " AND r.kind='conversation'"
		// Messages is the complete conversation projection, not an Inspector
		// record page. Bound its retained size without making 4097 tiny messages
		// fail before the explicitly configured context system can compact them.
		limit = maxRuntimeBytes / runtimeRecordOverhead
	}
	query += " ORDER BY r.seq LIMIT ?"
	rows, err := r.db.QueryContext(ctx, query, id, after, limit+1)
	if err != nil {
		return nil, err
	}
	var keys []string
	retainedBytes := int64(0)
	for rows.Next() {
		var key string
		var size sql.NullInt64
		if err = rows.Scan(&key, &size); err != nil {
			rows.Close()
			return nil, err
		}
		if !size.Valid || size.Int64 < 0 {
			rows.Close()
			return nil, errors.New("runtime record artifact metadata missing or invalid")
		}
		cost := size.Int64 + runtimeRecordOverhead
		if cost < size.Int64 || cost > maxRuntimeBytes-retainedBytes {
			rows.Close()
			return nil, errors.New("runtime history exceeds 64 MiB restore budget; use bounded retrieval")
		}
		retainedBytes += cost
		keys = append(keys, key)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(keys) > limit {
		return nil, errors.New("runtime history exceeds 4096-record restore budget; use bounded retrieval")
	}
	blobs := make([][]byte, 0, len(keys))
	remaining := maxRuntimeBytes
	for _, key := range keys {
		data, err := r.readFullLocked(ctx, key, remaining)
		if err != nil {
			return nil, err
		}
		remaining -= len(data) + runtimeRecordOverhead
		blobs = append(blobs, data)
	}
	return blobs, nil
}

func decodeRuntimeRecords(blobs [][]byte) ([]abi.SessionRecord, error) {
	records := make([]abi.SessionRecord, 0, len(blobs))
	for _, data := range blobs {
		var record abi.SessionRecord
		if err := json.Unmarshal(data, &record); err != nil {
			return nil, errors.New("stored typed record decoding failed")
		}
		if err := record.Validate(); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func (s *Session) Records(ctx context.Context, after uint64) ([]abi.SessionRecord, error) {
	r := s.repository
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, storage.ErrClosed
	}
	blobs, err := r.runtimeRecordBlobsLocked(ctx, s.owner, s.id, after, false)
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return decodeRuntimeRecords(blobs)
}
func (s *Session) Messages(ctx context.Context) ([]wire.Message, error) {
	r := s.repository
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, storage.ErrClosed
	}
	blobs, err := r.runtimeRecordBlobsLocked(ctx, s.owner, s.id, 0, true)
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	records, err := decodeRuntimeRecords(blobs)
	if err != nil {
		return nil, err
	}
	messages := make([]wire.Message, 0, len(records))
	for _, record := range records {
		messages = append(messages, *record.Message)
	}
	return messages, nil
}

// recordColumns is the metadata projection shared by every bounded page and
// lookup; scanRecordEntry decodes one row of it. Bodies are never selected.
const recordColumns = `r.id,r.seq,r.kind,r.namespace,r.type,r.schema_version,r.parent_json,r.summary,a.id,a.media_type,a.processing,a.sha256,a.bytes,r.time_ns,coalesce(r.request_id,''),coalesce(r.run_id,''),coalesce(r.call_id,''),coalesce(r.status,''),r.started_ns,r.ended_ns`

type rowScanner interface{ Scan(...any) error }

func scanRecordEntry(row rowScanner) (storage.RecordEntry, error) {
	var entry storage.RecordEntry
	var parent sql.NullString
	var info storage.ArtifactInfo
	var created int64
	var started, ended sql.NullInt64
	if err := row.Scan(&entry.ID, &entry.Sequence, &entry.Kind, &entry.Namespace, &entry.Type, &entry.SchemaVersion, &parent, &entry.Summary, &info.ID, &info.MediaType, &info.Processing, &info.SHA256, &info.Bytes, &created, &entry.RequestID, &entry.RunID, &entry.CallID, &entry.Status, &started, &ended); err != nil {
		return storage.RecordEntry{}, err
	}
	if parent.Valid {
		if err := json.Unmarshal([]byte(parent.String), &entry.Parent); err != nil {
			return storage.RecordEntry{}, errors.New("stored record parent metadata is invalid")
		}
	}
	entry.Time = time.Unix(0, created).UTC()
	if started.Valid {
		entry.StartedAt = time.Unix(0, started.Int64).UTC()
	}
	if ended.Valid {
		entry.EndedAt = time.Unix(0, ended.Int64).UTC()
	}
	entry.Value = info.Reference()
	return entry, nil
}

// snapshotLocked authorizes the session and fixes the requested high-water.
func (r *Repository) snapshotLocked(ctx context.Context, owner, id string, limit int, highWater uint64) (uint64, error) {
	if limit < 1 || limit > 100 {
		return 0, errors.New("record page limit must be 1..100")
	}
	if err := authorize(ctx, r.db, owner, id); err != nil {
		return 0, err
	}
	var current uint64
	if err := r.db.QueryRowContext(ctx, "SELECT next_seq-1 FROM sessions WHERE id=?", id).Scan(&current); err != nil {
		return 0, err
	}
	if highWater == 0 {
		highWater = current
	}
	if highWater > current {
		return 0, errors.New("record cursor is ahead of committed high-water")
	}
	return highWater, nil
}

func (r *Repository) pageLocked(ctx context.Context, owner, id string, after uint64, limit int, highWater uint64) (storage.RecordPage, error) {
	highWater, err := r.snapshotLocked(ctx, owner, id, limit, highWater)
	if err != nil {
		return storage.RecordPage{}, err
	}
	if after > highWater {
		return storage.RecordPage{}, errors.New("record cursor is ahead of committed high-water")
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+recordColumns+` FROM records r LEFT JOIN artifacts a ON a.id=r.artifact_id AND a.session_id=r.session_id WHERE r.session_id=? AND r.seq>? AND r.seq<=? ORDER BY r.seq LIMIT ?`, id, after, highWater, limit+1)
	if err != nil {
		return storage.RecordPage{}, err
	}
	defer rows.Close()
	page := storage.RecordPage{Next: after, HighWater: highWater}
	for rows.Next() {
		entry, err := scanRecordEntry(rows)
		if err != nil {
			return storage.RecordPage{}, err
		}
		if len(page.Entries) == limit {
			page.HasMore = true
			break
		}
		page.Entries = append(page.Entries, entry)
		page.Next = entry.Sequence
	}
	return page, rows.Err()
}

// PageBefore walks the (session_id,seq) primary key in reverse, so a page from
// the end of a long session costs the same as one from its start.
func (r *Repository) PageBefore(ctx context.Context, owner, id string, before uint64, limit int, highWater uint64) (storage.RecordPage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return storage.RecordPage{}, storage.ErrClosed
	}
	highWater, err := r.snapshotLocked(ctx, owner, id, limit, highWater)
	if err != nil {
		return storage.RecordPage{}, err
	}
	if before == 0 {
		before = highWater + 1
	}
	if before > highWater+1 {
		return storage.RecordPage{}, errors.New("record cursor is ahead of committed high-water")
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+recordColumns+` FROM records r LEFT JOIN artifacts a ON a.id=r.artifact_id AND a.session_id=r.session_id WHERE r.session_id=? AND r.seq<? AND r.seq<=? ORDER BY r.seq DESC LIMIT ?`, id, before, highWater, limit+1)
	if err != nil {
		return storage.RecordPage{}, err
	}
	defer rows.Close()
	page := storage.RecordPage{HighWater: highWater, Before: before}
	for rows.Next() {
		entry, err := scanRecordEntry(rows)
		if err != nil {
			return storage.RecordPage{}, err
		}
		if len(page.Entries) == limit {
			page.HasEarlier = true
			break
		}
		page.Entries = append(page.Entries, entry)
	}
	if err = rows.Err(); err != nil {
		return storage.RecordPage{}, err
	}
	slices.Reverse(page.Entries)
	page.Next = before - 1
	if len(page.Entries) != 0 {
		page.Before = page.Entries[0].Sequence
		page.Next = page.Entries[len(page.Entries)-1].Sequence
	}
	page.HasMore = page.Next < highWater
	return page, nil
}
func (r *Repository) Page(ctx context.Context, owner, id string, after uint64, limit int, highWater uint64) (storage.RecordPage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return storage.RecordPage{}, storage.ErrClosed
	}
	return r.pageLocked(ctx, owner, id, after, limit, highWater)
}

// Search is literal over serialized typed record JSON, one first match/record.
// It scans at most 100 records and approximately 1 MiB (one larger record may
// exceed that byte budget), returning an explicit continuation high-water.
func (r *Repository) Search(ctx context.Context, owner, id, query string, after uint64, limit int, highWater uint64) (storage.SearchPage, error) {
	if query == "" || len(query) > 256 || !utf8.ValidString(query) || limit < 1 || limit > 20 {
		return storage.SearchPage{}, errors.New("literal record search requires 1..256 UTF-8 bytes and 1..20 matches")
	}
	type searchItem struct {
		entry  storage.RecordEntry
		info   storage.ArtifactInfo
		chunks []chunkMeta
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return storage.SearchPage{}, storage.ErrClosed
	}
	page, err := r.pageLocked(ctx, owner, id, after, 100, highWater)
	if err != nil {
		r.mu.Unlock()
		return storage.SearchPage{}, err
	}
	items := make([]searchItem, 0, len(page.Entries))
	scanned := int64(0)
	for _, entry := range page.Entries {
		if scanned > 0 && scanned+entry.Value.Bytes > 1<<20 {
			break
		}
		info, err := r.artifactInfoLocked(ctx, owner, id, entry.Value.URI)
		if err != nil {
			r.mu.Unlock()
			return storage.SearchPage{}, err
		}
		chunks, err := r.searchArtifactMetaLocked(ctx, info)
		if err != nil {
			r.mu.Unlock()
			return storage.SearchPage{}, err
		}
		items = append(items, searchItem{entry: entry, info: info, chunks: chunks})
		scanned += entry.Value.Bytes
	}
	r.mu.Unlock()

	result := storage.SearchPage{Next: after, HighWater: page.HighWater}
	for _, item := range items {
		matches, err := r.searchArtifactChunks(ctx, item.info, item.chunks, query, 1)
		if err != nil {
			return storage.SearchPage{}, err
		}
		result.Next = item.entry.Sequence
		if len(matches) > 0 {
			result.Matches = append(result.Matches, storage.RecordMatch{Entry: item.entry, Offset: matches[0].Offset, Snippet: matches[0].Text})
			if len(result.Matches) == limit {
				break
			}
		}
	}
	result.HasMore = result.Next < result.HighWater
	return result, nil
}
