package projectpath

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// Valid reports whether path is a canonical, bounded project-relative name.
func Valid(path string) bool {
	return path != "" && len(path) <= 4096 && utf8.ValidString(path) && !strings.ContainsAny(path, "\\\x00") && filepath.IsLocal(path) && filepath.ToSlash(filepath.Clean(path)) == path
}

// Entry describes metadata observed during traversal.
type Entry struct {
	Path string
	Info os.FileInfo
}

// ScanResult records intentional skips in Truncated and budget exhaustion in Limited.
type ScanResult struct {
	Entries            []Entry
	Scanned            int
	Truncated, Limited bool
}

// Scan reads names and metadata, never file bodies. Every
// directory read has the remaining node budget, including very wide roots.
// Folders below start that skip names are listed but not entered.
func Scan(ctx context.Context, start string, root *os.Root, check func(context.Context, string) error, budget int, skip func(name string) bool) (ScanResult, error) {
	var page ScanResult
	queue := []string{start}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		path := queue[0]
		queue = queue[1:]
		if !Valid(path) {
			continue
		}
		if check != nil {
			if err := check(ctx, path); err != nil {
				if ctx.Err() != nil {
					return page, ctx.Err()
				}
				continue
			}
		}
		info, err := root.Lstat(filepath.FromSlash(path))
		if err != nil {
			return page, err
		}
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) {
			continue
		}
		page.Entries = append(page.Entries, Entry{Path: path, Info: info})
		page.Scanned++
		if !info.IsDir() {
			continue
		}
		if path != start && skip(info.Name()) {
			page.Truncated = true
			continue
		}
		remaining := budget - page.Scanned - len(queue)
		if remaining <= 0 {
			page.Truncated, page.Limited = true, true
			continue
		}
		file, err := root.Open(filepath.FromSlash(path))
		if err != nil {
			return page, err
		}
		entries, readErr := file.ReadDir(remaining + 1)
		closeErr := file.Close()
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return page, errors.Join(readErr, closeErr)
		}
		if closeErr != nil {
			return page, closeErr
		}
		if len(entries) > remaining {
			entries = entries[:remaining]
			page.Truncated, page.Limited = true, true
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink == 0 {
				queue = append(queue, filepath.ToSlash(filepath.Join(path, entry.Name())))
			}
		}
	}
	sort.Slice(page.Entries, func(i, j int) bool { return page.Entries[i].Path < page.Entries[j].Path })
	return page, nil
}
