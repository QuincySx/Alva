// INPUT: Explicit canonical directory, guarded filesystem resolution and bounded metadata reads.
// OUTPUT: Valid, Open and Scan for application-owned reads of project paths.
// POS: Shared filesystem traversal beneath project browsing and saved workspace references.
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

	"github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// Valid reports whether path is a canonical, bounded project-relative name.
func Valid(path string) bool {
	return path != "" && len(path) <= 4096 && utf8.ValidString(path) && !strings.ContainsAny(path, "\\\x00") && filepath.IsLocal(path) && filepath.ToSlash(filepath.Clean(path)) == path
}

// Open pins the explicitly supplied canonical directory. The caller closes both
// the workspace and the root when it finishes its reads.
func Open(directory string) (*workspace.Workspace, *security.Guard, *os.Root, error) {
	canonical, err := filepath.EvalSymlinks(directory)
	if err != nil || canonical != directory {
		return nil, nil, nil, errors.New("saved workspace must remain a canonical real directory")
	}
	observed, err := os.Lstat(directory)
	if err != nil {
		return nil, nil, nil, err
	}
	w, err := workspace.OpenWorkspace(directory)
	if err != nil {
		return nil, nil, nil, err
	}
	guard, err := security.NewGuard(directory, nil, w, nil)
	if err != nil {
		w.Close()
		return nil, nil, nil, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		w.Close()
		return nil, nil, nil, err
	}
	pinned, err := root.Stat(".")
	if err != nil || !os.SameFile(observed, pinned) {
		return nil, nil, nil, errors.Join(errors.New("project directory changed while opening"), err, root.Close(), w.Close())
	}
	return w, guard, root, nil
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
func Scan(ctx context.Context, start string, root *os.Root, guard *security.Guard, budget int, skip func(name string) bool) (ScanResult, error) {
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
		if _, err := guard.CheckPath(ctx, path, abi.AccessRead); err != nil {
			if ctx.Err() != nil {
				return page, ctx.Err()
			}
			continue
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
