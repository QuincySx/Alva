// INPUT: A pinned project, canonical relative folder, and read-only path authorization.
// OUTPUT: A bounded one-level listing with sorted names and explicit unavailable reasons.
// POS: Shared project browsing of one authorized directory level.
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

// sortDirectory orders a level as mojian's explorer does: folders
// first, each group by case-insensitive name, then by the bytes.
func sortDirectory(entries []DirectoryEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Directory != b.Directory {
			return a.Directory
		}
		if la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name); la != lb {
			return la < lb
		}
		return a.Name < b.Name
	})
}

// List returns one level of dir, or of the project's root when dir is ".".
// It reads at most DirectoryReadLimit+1 names and types.
func (b *Browser) List(ctx context.Context, dir string) (DirectoryListing, error) {
	var result DirectoryListing
	if dir != "." && !projectpath.Valid(dir) {
		return result, errors.New("canonical project-relative folder path required")
	}
	if err := b.checkRoot(ctx); err != nil {
		return result, err
	}
	if _, err := b.guard.CheckPath(ctx, dir, abi.AccessRead); err != nil {
		return result, err
	}
	// Reject links at every component, including a link used as an ancestor.
	// os.Root confines traversal but intentionally permits links within it.
	for at := dir; at != "."; at = path.Dir(at) {
		part, err := b.root.Lstat(filepath.FromSlash(at))
		if err != nil {
			return result, err
		}
		if part.Mode()&os.ModeSymlink != 0 || skippedDirectory(path.Base(at)) != "" {
			return result, ErrChanged
		}
	}
	info, err := b.root.Lstat(filepath.FromSlash(dir))
	if err != nil {
		return result, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || dir != "." && skippedDirectory(path.Base(dir)) != "" {
		return result, ErrChanged
	}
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
		default:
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
		result.Entries = append(result.Entries, entry)
	}
	sortDirectory(result.Entries)
	if err := b.checkRoot(ctx); err != nil {
		return DirectoryListing{}, err
	}
	return result, nil
}
