// INPUT: SQLite's bound memory namespace, File metadata and the shared catalog contract.
// OUTPUT: Bounded browsing and revision-checked mutation for saved project memories.
// POS: [platform / durable storage] User actions operate on the existing index with no file or account access.
package memorysqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/agent/memory"
)

var _ storage.MemoryCatalog = (*Backend)(nil)

func (b *Backend) PageMemory(ctx context.Context, after string, limit int) ([]memory.File, error) {
	if !bounded(after, 4096) || limit < 1 || limit > 65 {
		return nil, ErrBudget
	}
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	if b.store.closed {
		return nil, ErrClosed
	}
	rows, err := b.store.db.QueryContext(ctx, `SELECT path,source,hash,mtime,size FROM memory_files WHERE namespace=? AND path>? ORDER BY path LIMIT ?`, b.namespace, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []memory.File
	for rows.Next() {
		var file memory.File
		if err := rows.Scan(&file.Path, &file.Source, &file.Hash, &file.MTime, &file.Size); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}

func (b *Backend) ReadMemory(ctx context.Context, path string) (memory.File, string, error) {
	var file memory.File
	if path == "" || !bounded(path, 4096) {
		return file, "", ErrBudget
	}
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	if b.store.closed {
		return file, "", ErrClosed
	}
	err := b.store.db.QueryRowContext(ctx, `SELECT path,source,hash,mtime,size FROM memory_files WHERE namespace=? AND path=?`, b.namespace, path).
		Scan(&file.Path, &file.Source, &file.Hash, &file.MTime, &file.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return file, "", storage.ErrNotFound
	}
	if err != nil {
		return file, "", err
	}
	rows, err := b.store.db.QueryContext(ctx, `SELECT text FROM memory_chunks WHERE namespace=? AND path=? ORDER BY start_line,id LIMIT 2049`, b.namespace, path)
	if err != nil {
		return file, "", err
	}
	defer rows.Close()
	var text strings.Builder
	for n := 0; rows.Next(); n++ {
		var part string
		if err = rows.Scan(&part); err != nil {
			return file, "", err
		}
		if n >= 2048 || text.Len()+len(part)+1 > MaxChunkBytes+1 {
			return file, "", ErrBudget
		}
		if n > 0 {
			text.WriteByte('\n')
		}
		text.WriteString(part)
	}
	return file, text.String(), rows.Err()
}

func (b *Backend) ReviseMemory(ctx context.Context, expected memory.File, text string) error {
	if filepath.IsAbs(expected.Path) || expected.Source == "workspace" {
		return errors.New("edit the workspace source and run an explicit memory sync")
	}
	if expected.Path == "" || expected.Hash == "" || strings.TrimSpace(text) == "" || !bounded(text, 64<<10) {
		return errors.New("memory content must be nonempty and at most 64 KiB")
	}
	file := expected
	digest := sha256.Sum256([]byte(text))
	file.Hash, file.Size = hex.EncodeToString(digest[:]), int64(len(text))
	file.MTime = time.Now().UTC().Format(time.RFC3339Nano)
	chunk := memory.Chunk{Path: file.Path, Source: file.Source, Hash: file.Hash, Text: text, StartLine: 1, EndLine: int64(strings.Count(text, "\n") + 1)}
	return b.replaceFile(ctx, file, []memory.Chunk{chunk}, &expected)
}

func (b *Backend) ForgetMemory(ctx context.Context, expected memory.File) error {
	if expected.Path == "" || expected.Hash == "" || !bounded(expected.Path, 4096) {
		return ErrBudget
	}
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	if b.store.closed {
		return ErrClosed
	}
	result, err := b.store.db.ExecContext(ctx, `DELETE FROM memory_files WHERE namespace=? AND path=? AND source=? AND hash=? AND mtime=? AND size=?`, b.namespace, expected.Path, expected.Source, expected.Hash, expected.MTime, expected.Size)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return storage.ErrMemoryChanged
	}
	return err
}

func checkMemoryRevision(err error, current, expected memory.File) error {
	if errors.Is(err, sql.ErrNoRows) || err == nil && current != expected {
		return storage.ErrMemoryChanged
	}
	return err
}
