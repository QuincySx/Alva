package projectfiles

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/QuincySx/Alva/apps/internal/projectpath"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// DirectoryReadLimit is how many names a single folder listing returns.
const DirectoryReadLimit = 5000

// DirectoryEntry is one name in a listed folder. Unavailable, when
// set, says in the pane's words why the row neither opens nor expands: a
// skipped folder ("已跳过 · 版本库"), a path the security guard excludes
// ("受保护"), a symlink ("符号链接", never followed), a special file or a
// name the project cannot address. Skipped distinguishes a directory excluded
// by the project browser. Only names are read, never contents.
type DirectoryEntry struct {
	Name, Path  string
	Directory   bool
	Unavailable string
	Skipped     bool
}

// DirectoryListing is one folder level: folders first, then files,
// each by case-insensitive name and then by bytes. Truncated says the folder
// has more than DirectoryReadLimit names and only that many were
// read and sorted.
type DirectoryListing struct {
	Revision  string
	Path      string
	Entries   []DirectoryEntry
	Truncated bool
}

// skippedDirectory is why the files tab does not list a folder of
// this name, or "" for one it lists (req_alva_resources_files_tree).
func skippedDirectory(name string) string {
	switch name {
	case ".git", ".svn", ".hg":
		return "已跳过 · 版本库"
	case "node_modules", "vendor", "Pods", ".venv", "venv":
		return "已跳过 · 依赖目录"
	case "dist", "build", "target", ".next", "DerivedData":
		return "已跳过 · 构建输出"
	case "__pycache__", ".cache", ".turbo", ".gradle":
		return "已跳过 · 缓存"
	case ".idea":
		return "已跳过 · 编辑器配置"
	}
	return ""
}

// Keep each folded key alongside its entry through swaps. Re-folding both
// names in each comparison is particularly expensive for mixed-case trees.
type directoryOrder struct {
	entries []DirectoryEntry
	keys    []string
}

func (d directoryOrder) Len() int { return len(d.entries) }
func (d directoryOrder) Swap(i, j int) {
	d.keys[i], d.keys[j] = d.keys[j], d.keys[i]
	d.entries[i], d.entries[j] = d.entries[j], d.entries[i]
}
func (d directoryOrder) Less(i, j int) bool {
	a, b := d.entries[i], d.entries[j]
	if a.Directory != b.Directory {
		return a.Directory
	}
	if d.keys[i] != d.keys[j] {
		return d.keys[i] < d.keys[j]
	}
	return a.Name < b.Name
}

func sortDirectory(entries []DirectoryEntry) {
	if len(entries) < 2 {
		return
	}
	keys := make([]string, len(entries))
	for i := range entries {
		keys[i] = strings.ToLower(entries[i].Name)
	}
	sort.Stable(directoryOrder{entries, keys})
}

// DirectoryRevision checks a single directory without enumerating its children.
// The token signals a possible change; it never authorizes access.
func (b *Browser) DirectoryRevision(ctx context.Context, dir string) (string, error) {
	if dir != "." && !projectpath.Valid(dir) {
		return "", errors.New("canonical project-relative folder path required")
	}
	if err := b.checkRoot(ctx); err != nil {
		return "", err
	}
	if _, err := b.guard.CheckPath(ctx, dir, abi.AccessRead); err != nil {
		return "", err
	}
	// Reject links at every component, including a link used as an ancestor.
	// os.Root confines traversal but intentionally permits links within it.
	for at := dir; at != "."; at = path.Dir(at) {
		part, err := b.root.Lstat(filepath.FromSlash(at))
		if err != nil {
			return "", err
		}
		if part.Mode()&os.ModeSymlink != 0 || skippedDirectory(path.Base(at)) != "" {
			return "", ErrChanged
		}
	}
	info, err := b.root.Lstat(filepath.FromSlash(dir))
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || dir != "." && skippedDirectory(path.Base(dir)) != "" {
		return "", ErrChanged
	}
	return Revision(dir, info), nil
}

// List reads one guarded level in display order.
func (b *Browser) List(ctx context.Context, dir string) (DirectoryListing, error) {
	return b.ListProgress(ctx, dir, 0, nil)
}

// ListProgress optionally publishes the first sorted, checked rows before
// inspecting the rest. No unchecked names are exposed to the callback.
func (b *Browser) ListProgress(ctx context.Context, dir string, first int, emit func(DirectoryListing)) (DirectoryListing, error) {
	var result DirectoryListing
	revision, err := b.DirectoryRevision(ctx, dir)
	if err != nil {
		return result, err
	}
	result.Revision = revision
	file, err := b.root.Open(filepath.FromSlash(dir))
	if err != nil {
		return result, err
	}
	names, readErr := file.ReadDir(DirectoryReadLimit + 1)
	closeErr := file.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return result, errors.Join(readErr, closeErr)
	}
	if closeErr != nil {
		return result, closeErr
	}
	result.Path = dir
	if len(names) > DirectoryReadLimit {
		names, result.Truncated = names[:DirectoryReadLimit], true
	}
	result.Entries = make([]DirectoryEntry, 0, len(names))
	for _, name := range names {
		if err = ctx.Err(); err != nil {
			return DirectoryListing{}, err
		}
		entry := DirectoryEntry{Name: strings.ToValidUTF8(name.Name(), "�"), Directory: name.IsDir()}
		entry.Path = entry.Name
		if dir != "." {
			entry.Path = dir + "/" + entry.Name
		}
		kind := name.Type()
		switch {
		case kind&os.ModeSymlink != 0:
			entry.Unavailable = "符号链接"
		case !kind.IsDir() && !kind.IsRegular():
			entry.Unavailable = "特殊文件"
		case entry.Name != name.Name() || !projectpath.Valid(entry.Path):
			entry.Unavailable = "名称无法读取"
		}
		result.Entries = append(result.Entries, entry)
	}
	sortDirectory(result.Entries)
	for i := range result.Entries {
		if err := ctx.Err(); err != nil {
			return DirectoryListing{}, err
		}
		entry := &result.Entries[i]
		if entry.Unavailable == "" {
			if _, err := b.guard.CheckPath(ctx, entry.Path, abi.AccessRead); err != nil {
				if ctx.Err() != nil {
					return DirectoryListing{}, ctx.Err()
				}
				entry.Unavailable = "受保护"
			} else if entry.Directory {
				entry.Unavailable = skippedDirectory(entry.Name)
				entry.Skipped = entry.Unavailable != ""
			}
		}
		if emit != nil && i+1 == first && first < len(result.Entries) {
			if err := b.checkRoot(ctx); err != nil {
				return DirectoryListing{}, err
			}
			part := result
			part.Entries = result.Entries[:first:first]
			emit(part)
		}
	}
	if err := b.checkRoot(ctx); err != nil {
		return DirectoryListing{}, err
	}
	return result, nil
}
