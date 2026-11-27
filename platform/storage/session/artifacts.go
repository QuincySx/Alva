// INPUT: context, database/sql, hashes, explicit blob.Store, agent/context and llm/wire.
// OUTPUT: storage.ArtifactInput, storage.ArtifactInfo, storage.ArtifactPage, owned artifact APIs and BoundReferences.
// POS: [platform / storage] Owns artifact authorization/hash metadata with inline or explicitly configured immutable bytes.
package session

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/storage/blob"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

const ChunkBytes = 4096
const maxRecordBytes = 32 << 20

func artifactID(uri string) (string, error) {
	const prefix = "alva-artifact://"
	if !strings.HasPrefix(uri, prefix) {
		return "", storage.ErrNotFound
	}
	id := strings.TrimPrefix(uri, prefix)
	if len(id) != 32 {
		return "", storage.ErrNotFound
	}
	decoded, err := hex.DecodeString(id)
	if err != nil || len(decoded) != 16 || id != strings.ToLower(id) {
		return "", storage.ErrNotFound
	}
	return id, nil
}
func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }

func validateArtifactInput(input storage.ArtifactInput, maxBytes int) (string, error) {
	if len(input.Data) > maxBytes {
		return "", errors.New("artifact byte budget exceeded")
	}
	if input.Kind == "" || len(input.Kind) > 64 || len(input.Name) > 256 || input.MediaType == "" || len(input.MediaType) > 256 || input.Processing == "" || len(input.Processing) > 2048 {
		return "", errors.New("bounded artifact metadata and explicit processing description required")
	}
	if input.Text && !utf8.Valid(input.Data) {
		return "", errors.New("text artifact must be valid UTF-8")
	}
	return digest(input.Data), nil
}

func findArtifact(ctx context.Context, q queryer, id string, input storage.ArtifactInput, sha string) (storage.ArtifactInfo, bool, error) {
	var existing storage.ArtifactInfo
	err := q.QueryRowContext(ctx, "SELECT id,session_id,kind,name,media_type,processing,sha256,bytes,is_text FROM artifacts WHERE session_id=? AND kind=? AND sha256=? AND name=? AND media_type=? AND processing=? AND is_text=?", id, input.Kind, sha, input.Name, input.MediaType, input.Processing, input.Text).Scan(&existing.ID, &existing.SessionID, &existing.Kind, &existing.Name, &existing.MediaType, &existing.Processing, &existing.SHA256, &existing.Bytes, &existing.Text)
	if err == nil {
		return existing, true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return storage.ArtifactInfo{}, false, nil
	}
	return storage.ArtifactInfo{}, false, err
}

func insertArtifactTx(ctx context.Context, tx *sql.Tx, id string, input storage.ArtifactInput, sha, objectKey string) (storage.ArtifactInfo, error) {
	key, err := newID()
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	info := storage.ArtifactInfo{ID: key, SessionID: id, Kind: input.Kind, Name: input.Name, MediaType: input.MediaType, Processing: input.Processing, SHA256: sha, Bytes: int64(len(input.Data)), Text: input.Text}
	if _, err = tx.ExecContext(ctx, "INSERT INTO artifacts(id,session_id,kind,name,media_type,processing,sha256,bytes,is_text,created_ns) VALUES(?,?,?,?,?,?,?,?,?,?)", info.ID, id, input.Kind, input.Name, input.MediaType, input.Processing, sha, len(input.Data), input.Text, time.Now().UTC().UnixNano()); err != nil {
		return storage.ArtifactInfo{}, err
	}
	if objectKey != "" {
		if _, err = tx.ExecContext(ctx, "INSERT INTO artifact_blobs(artifact_id,object_key) VALUES(?,?)", key, objectKey); err != nil {
			return storage.ArtifactInfo{}, err
		}
	}
	for offset := 0; offset < len(input.Data); offset += ChunkBytes {
		end := offset + ChunkBytes
		if end > len(input.Data) {
			end = len(input.Data)
		}
		chunk := input.Data[offset:end]
		stored := chunk
		if objectKey != "" {
			stored = []byte{}
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO artifact_chunks(artifact_id,chunk_index,data,sha256) VALUES(?,?,?,?)", key, offset/ChunkBytes, stored, digest(chunk)); err != nil {
			return storage.ArtifactInfo{}, err
		}
	}
	return info, nil
}

func putArtifactTx(ctx context.Context, tx *sql.Tx, id string, input storage.ArtifactInput, maxBytes int, external *BlobConfig) (storage.ArtifactInfo, error) {
	sha, err := validateArtifactInput(input, maxBytes)
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	existing, found, err := findArtifact(ctx, tx, id, input, sha)
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	if found {
		return existing, nil
	}
	var objectKey string
	if external != nil {
		objectKey, err = blob.NewKey()
		if err != nil {
			return storage.ArtifactInfo{}, err
		}
		// A successful immutable upload precedes the atomic metadata commit.
		// Failure/rollback can leave an orphan object, never a committed partial
		// reference. The repository does not retry or delete uncertain uploads.
		if err = external.Store.Put(ctx, objectKey, input.Data); err != nil {
			return storage.ArtifactInfo{}, err
		}
	}
	return insertArtifactTx(ctx, tx, id, input, sha, objectKey)
}

func (r *Repository) PutArtifact(ctx context.Context, owner, id string, input storage.ArtifactInput) (storage.ArtifactInfo, error) {
	info, err := r.putArtifact(ctx, owner, id, input)
	return info, ownCancellation(ctx, err)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func (r *Repository) putArtifact(ctx context.Context, owner, id string, input storage.ArtifactInput) (storage.ArtifactInfo, error) {
	if input.Kind == "typed-record-json" {
		return storage.ArtifactInfo{}, errors.New("typed record artifacts are owned by AppendRecords")
	}
	if input.Processing != "" && r.blobs != nil && r.blobs.Retention == blob.Volatile {
		const volatileNote = "; artifact bytes are process-lifetime only, not restart-durable"
		input.Processing = truncateUTF8Bytes(input.Processing, 2048-len(volatileNote)) + volatileNote
	}
	sha, err := validateArtifactInput(input, storage.MaxArtifactBytes)
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	// Check authorization and deduplication first without blocking on remote IO.
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return storage.ArtifactInfo{}, storage.ErrClosed
	}
	if err = authorize(ctx, r.db, owner, id); err != nil {
		r.mu.Unlock()
		return storage.ArtifactInfo{}, err
	}
	existing, found, err := findArtifact(ctx, r.db, id, input, sha)
	r.mu.Unlock()
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	if found {
		return existing, nil
	}
	// Perform external immutable blob upload outside r.mu and outside any SQLite transaction.
	var objectKey string
	if r.blobs != nil {
		objectKey, err = blob.NewKey()
		if err != nil {
			return storage.ArtifactInfo{}, err
		}
		if err = r.blobs.Store.Put(ctx, objectKey, input.Data); err != nil {
			return storage.ArtifactInfo{}, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return storage.ArtifactInfo{}, storage.ErrClosed
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, owner, id); err != nil {
		return storage.ArtifactInfo{}, err
	}
	existing, found, err = findArtifact(ctx, tx, id, input, sha)
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	if found {
		return existing, nil
	}
	info, err := insertArtifactTx(ctx, tx, id, input, sha, objectKey)
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	if err = tx.Commit(); err != nil {
		return storage.ArtifactInfo{}, err
	}
	return info, nil
}

func (r *Repository) artifactInfoLocked(ctx context.Context, owner, id, uri string) (storage.ArtifactInfo, error) {
	key, err := artifactID(uri)
	if err != nil {
		return storage.ArtifactInfo{}, err
	}
	var info storage.ArtifactInfo
	err = r.db.QueryRowContext(ctx, "SELECT a.id,a.session_id,a.kind,a.name,a.media_type,a.processing,a.sha256,a.bytes,a.is_text FROM artifacts a JOIN sessions s ON s.id=a.session_id WHERE s.owner=? AND s.id=? AND a.id=?", owner, id, key).Scan(&info.ID, &info.SessionID, &info.Kind, &info.Name, &info.MediaType, &info.Processing, &info.SHA256, &info.Bytes, &info.Text)
	if errors.Is(err, sql.ErrNoRows) {
		return storage.ArtifactInfo{}, storage.ErrNotFound
	}
	return info, err
}

func (r *Repository) readRangeMetaLocked(ctx context.Context, info storage.ArtifactInfo, offset int64, limit int) ([]chunkMeta, int64, error) {
	if offset < 0 || offset > info.Bytes || limit < 1 || limit > ChunkBytes+4 {
		return nil, 0, errors.New("artifact range outside bounded byte limits")
	}
	end := offset + int64(limit)
	if end > info.Bytes {
		end = info.Bytes
	}
	if end == offset {
		return nil, end, nil
	}
	rows, err := r.db.QueryContext(ctx, "SELECT c.chunk_index,c.data,c.sha256,coalesce(b.object_key,'') FROM artifact_chunks c LEFT JOIN artifact_blobs b ON b.artifact_id=c.artifact_id WHERE c.artifact_id=? AND c.chunk_index>=? AND c.chunk_index<=? ORDER BY c.chunk_index", info.ID, offset/ChunkBytes, (end-1)/ChunkBytes)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	chunks := make([]chunkMeta, 0, int((end-1)/ChunkBytes-offset/ChunkBytes+1))
	expected := offset / ChunkBytes
	for rows.Next() {
		var chunk chunkMeta
		if err = rows.Scan(&chunk.index, &chunk.data, &chunk.sha, &chunk.objectKey); err != nil {
			return nil, 0, err
		}
		if chunk.index != expected {
			return nil, 0, errors.New("artifact chunk integrity verification failed")
		}
		expected++
		chunks = append(chunks, chunk)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	return chunks, end, nil
}

func (r *Repository) readRangeChunks(ctx context.Context, info storage.ArtifactInfo, offset, end int64, chunks []chunkMeta) ([]byte, error) {
	if end == offset {
		return []byte{}, nil
	}
	data := make([]byte, 0, end-offset)
	for _, meta := range chunks {
		chunk, err := r.chunkData(ctx, meta.index, info.Bytes, meta.data, meta.sha, meta.objectKey, nil)
		if err != nil {
			return nil, err
		}
		start := int64(0)
		if offset > meta.index*ChunkBytes {
			start = offset - meta.index*ChunkBytes
		}
		finish := int64(len(chunk))
		if end < meta.index*ChunkBytes+finish {
			finish = end - meta.index*ChunkBytes
		}
		if start > finish {
			return nil, errors.New("artifact chunk length mismatch")
		}
		data = append(data, chunk[start:finish]...)
	}
	if int64(len(data)) != end-offset {
		return nil, errors.New("artifact chunk is missing")
	}
	return data, nil
}

func (r *Repository) ReadArtifact(ctx context.Context, owner, id, uri string, offset int64, limit int) (storage.ArtifactPage, error) {
	if limit < 1 || limit > ChunkBytes {
		return storage.ArtifactPage{}, errors.New("artifact page must be 1..4096 bytes")
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return storage.ArtifactPage{}, storage.ErrClosed
	}
	info, err := r.artifactInfoLocked(ctx, owner, id, uri)
	if err != nil {
		r.mu.Unlock()
		return storage.ArtifactPage{}, err
	}
	chunks, end, err := r.readRangeMetaLocked(ctx, info, offset, limit)
	r.mu.Unlock()
	if err != nil {
		return storage.ArtifactPage{}, err
	}
	data, err := r.readRangeChunks(ctx, info, offset, end, chunks)
	if err != nil {
		return storage.ArtifactPage{}, err
	}
	next := offset + int64(len(data))
	return storage.ArtifactPage{Info: info, Offset: offset, NextOffset: next, Data: data, Truncated: next < info.Bytes}, nil
}

func (r *Repository) readFullLocked(ctx context.Context, key string, bytesLimit int) ([]byte, error) {
	var total int64
	var sha string
	if err := r.db.QueryRowContext(ctx, "SELECT bytes,sha256 FROM artifacts WHERE id=?", key).Scan(&total, &sha); err != nil {
		return nil, err
	}
	if total > int64(bytesLimit) || total < 0 {
		return nil, errors.New("runtime record body budget exceeded")
	}
	rows, err := r.db.QueryContext(ctx, "SELECT c.chunk_index,c.data,c.sha256,coalesce(b.object_key,'') FROM artifact_chunks c LEFT JOIN artifact_blobs b ON b.artifact_id=c.artifact_id WHERE c.artifact_id=? ORDER BY c.chunk_index", key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	data := make([]byte, 0, int(total))
	expected := 0
	var readWindow blobWindow
	for rows.Next() {
		var index int
		var chunk []byte
		var hash, objectKey string
		if err = rows.Scan(&index, &chunk, &hash, &objectKey); err != nil {
			return nil, err
		}
		if index != expected {
			return nil, errors.New("record artifact chunk integrity verification failed")
		}
		chunk, err = r.chunkData(ctx, int64(index), total, chunk, hash, objectKey, &readWindow)
		if err != nil {
			return nil, err
		}
		expected++
		if len(data)+len(chunk) > bytesLimit {
			return nil, errors.New("runtime record body budget exceeded")
		}
		data = append(data, chunk...)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if int64(len(data)) != total || digest(data) != sha {
		return nil, errors.New("record artifact full hash verification failed")
	}
	return data, nil
}

type References struct {
	repository *Repository
	owner, id  string
}

func (r *Repository) BoundReferences(ctx context.Context, owner, id string) (agentcontext.ReferenceBackend, error) {
	if _, err := r.OpenSession(ctx, owner, id); err != nil {
		return nil, err
	}
	return &References{repository: r, owner: owner, id: id}, nil
}
func (b *References) StoreText(ctx context.Context, text string) (wire.Reference, error) {
	info, err := b.repository.PutArtifact(ctx, b.owner, b.id, storage.ArtifactInput{Kind: "context-text", MediaType: "text/plain; charset=utf-8", Processing: "Original UTF-8 text retained in this native session; raw bytes are not automatically sent to the model; no media transformation performed", Data: []byte(text), Text: true})
	if err != nil {
		return wire.Reference{}, err
	}
	return info.Reference(), nil
}
func (b *References) ReadText(ctx context.Context, uri string, offset int64, limit int) (agentcontext.TextPage, error) {
	if limit < 1 || limit > ChunkBytes {
		return agentcontext.TextPage{}, errors.New("text page must be 1..4096 bytes")
	}
	r := b.repository
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return agentcontext.TextPage{}, storage.ErrClosed
	}
	info, err := r.artifactInfoLocked(ctx, b.owner, b.id, uri)
	if err != nil {
		r.mu.Unlock()
		return agentcontext.TextPage{}, err
	}
	if !info.Text {
		r.mu.Unlock()
		return agentcontext.TextPage{}, errors.New("artifact is not declared UTF-8 text; raw media was not interpreted")
	}
	chunks, endOffset, err := r.readRangeMetaLocked(ctx, info, offset, limit+3)
	r.mu.Unlock()
	if err != nil {
		return agentcontext.TextPage{}, err
	}
	data, err := r.readRangeChunks(ctx, info, offset, endOffset, chunks)
	if err != nil {
		return agentcontext.TextPage{}, err
	}
	if len(data) > 0 && !utf8.RuneStart(data[0]) {
		return agentcontext.TextPage{}, errors.New("offset is not a UTF-8 boundary")
	}
	end := limit
	if end > len(data) {
		end = len(data)
	}
	for end > 0 && end < len(data) && !utf8.RuneStart(data[end]) {
		end--
	}
	if end == 0 && len(data) > 0 {
		return agentcontext.TextPage{}, errors.New("page limit cannot contain the next UTF-8 rune")
	}
	data = data[:end]
	if !utf8.Valid(data) {
		return agentcontext.TextPage{}, errors.New("text artifact contains invalid UTF-8")
	}
	next := offset + int64(len(data))
	return agentcontext.TextPage{URI: uri, Text: string(data), Offset: offset, NextOffset: next, TotalBytes: info.Bytes, Truncated: next < info.Bytes}, nil
}

func (b *References) SearchText(ctx context.Context, uri, query string, limit int) ([]agentcontext.TextMatch, error) {
	if query == "" || len(query) > 256 || !utf8.ValidString(query) || limit < 1 || limit > 20 {
		return nil, errors.New("literal search requires 1..256 UTF-8 bytes and 1..20 matches")
	}
	r := b.repository
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, storage.ErrClosed
	}
	info, err := r.artifactInfoLocked(ctx, b.owner, b.id, uri)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	if !info.Text {
		r.mu.Unlock()
		return nil, errors.New("artifact is not text")
	}
	chunks, err := r.searchArtifactMetaLocked(ctx, info)
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return r.searchArtifactChunks(ctx, info, chunks, query, limit)
}

func (r *Repository) searchArtifactMetaLocked(ctx context.Context, info storage.ArtifactInfo) ([]chunkMeta, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT c.chunk_index,c.data,c.sha256,coalesce(b.object_key,'') FROM artifact_chunks c LEFT JOIN artifact_blobs b ON b.artifact_id=c.artifact_id WHERE c.artifact_id=? ORDER BY c.chunk_index", info.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chunks := make([]chunkMeta, 0, int((info.Bytes+ChunkBytes-1)/ChunkBytes))
	var expected int64
	for rows.Next() {
		var chunk chunkMeta
		if err = rows.Scan(&chunk.index, &chunk.data, &chunk.sha, &chunk.objectKey); err != nil {
			return nil, err
		}
		if chunk.index != expected {
			return nil, errors.New("search artifact chunk integrity verification failed")
		}
		expected++
		chunks = append(chunks, chunk)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if expected != (info.Bytes+ChunkBytes-1)/ChunkBytes {
		return nil, errors.New("artifact search has missing chunks")
	}
	return chunks, nil
}

func (r *Repository) searchArtifactChunks(ctx context.Context, info storage.ArtifactInfo, chunks []chunkMeta, query string, limit int) ([]agentcontext.TextMatch, error) {
	var matches []agentcontext.TextMatch
	var carry string
	var nextMatch int64
	var readWindow blobWindow
	for _, meta := range chunks {
		data, err := r.chunkData(ctx, meta.index, info.Bytes, meta.data, meta.sha, meta.objectKey, &readWindow)
		if err != nil {
			return nil, err
		}
		window := carry + string(data)
		base := meta.index*ChunkBytes - int64(len(carry))
		position := 0
		for position <= len(window) {
			found := strings.Index(window[position:], query)
			if found < 0 {
				break
			}
			found += position
			absolute := base + int64(found)
			position = found + 1
			if absolute < nextMatch {
				continue
			}
			nextMatch = absolute + 1
			end := found + 256
			if end > len(window) {
				end = len(window)
			}
			for end > found && end < len(window) && !utf8.RuneStart(window[end]) {
				end--
			}
			snippet := window[found:end]
			for dropped := 0; !utf8.ValidString(snippet) && dropped < 3 && len(snippet) > 0; dropped++ {
				snippet = snippet[:len(snippet)-1]
			}
			if !utf8.ValidString(snippet) {
				return nil, errors.New("artifact search text is invalid UTF-8")
			}
			matches = append(matches, agentcontext.TextMatch{URI: info.Reference().URI, Text: snippet, Offset: absolute})
			if len(matches) == limit {
				return matches, nil
			}
		}
		keep := len(query) - 1
		if keep > len(window) {
			keep = len(window)
		}
		carry = window[len(window)-keep:]
	}
	return matches, nil
}
