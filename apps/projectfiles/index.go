package projectfiles

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/internal/projectpath"
)

// IndexNodes is the metadata node budget for the project index, including its root.
const IndexNodes = 4096

// SearchNodes is reserved for explicit searches. Background warmup stays small.
const SearchNodes = 131072

// IndexEntry is a file or folder the files-tab search can find.
type IndexEntry struct {
	Path, Name string
	Directory  bool
	Skipped    bool
}

// Index is the files tab's search index: names and types of the
// first budgeted files and folders, breadth first and sorted
// by path. Skipped folders appear by name without their children. Guard-excluded
// paths and symlinks are omitted. Limited says the budget ran out.
type Index struct {
	Entries     []IndexEntry
	Limited     bool
	Revisions   map[string]string
	Directories []string // Sorted off the UI thread for bounded rotation.
	Expanded    bool
}

// Index scans project metadata breadth first and omits the root from the result.
func (b *Browser) Index(ctx context.Context) (Index, error) {
	return b.scanIndex(ctx, IndexNodes)
}

// SearchIndex reads a larger, still bounded snapshot for interactive queries.
func (b *Browser) SearchIndex(ctx context.Context) (Index, error) {
	return b.scanIndex(ctx, SearchNodes)
}

func (b *Browser) scanIndex(ctx context.Context, budget int) (Index, error) {
	index := Index{Expanded: budget == SearchNodes}
	if err := b.checkRoot(ctx); err != nil {
		return index, err
	}
	skip := func(name string) bool { return skippedDirectory(name) != "" }
	check := func(ctx context.Context, p string) error {
		_, err := b.guard.CheckRead(ctx, p)
		return err
	}
	scan, err := projectpath.Scan(ctx, ".", b.root, check, budget, skip)
	if err != nil {
		return index, err
	}
	index.Limited = scan.Limited
	index.Revisions = make(map[string]string)
	for _, entry := range scan.Entries {
		if entry.Info.IsDir() && (entry.Path == "." || !skip(path.Base(entry.Path))) {
			index.Revisions[entry.Path] = Revision(entry.Path, entry.Info)
			if entry.Path != "." {
				index.Directories = append(index.Directories, entry.Path)
			}
		}
		if entry.Path != "." {
			name, directory := path.Base(entry.Path), entry.Info.IsDir()
			index.Entries = append(index.Entries, IndexEntry{
				Path: entry.Path, Name: name, Directory: directory, Skipped: directory && skip(name),
			})
		}
	}
	if err := b.checkRoot(ctx); err != nil {
		return Index{}, err
	}
	return index, nil
}

// PatchIndex reuses all unchanged levels of a complete index. A new subtree
// needs a bounded breadth-first scan, as does a change at a budget boundary.
func PatchIndex(old *Index, changes map[string]DirectoryListing) *Index {
	if old == nil || old.Limited {
		return nil
	}
	next := &Index{Expanded: old.Expanded, Revisions: make(map[string]string, len(old.Revisions))}
	for dir, rev := range old.Revisions {
		next.Revisions[dir] = rev
	}
	for dir, list := range changes {
		if list.Truncated || old.Revisions[dir] == "" {
			return nil
		}
		next.Revisions[dir] = list.Revision
		for _, entry := range list.Entries {
			if entry.Unavailable != "" && !entry.Skipped {
				continue
			}
			if entry.Directory && !entry.Skipped && old.Revisions[entry.Path] == "" {
				return nil
			}
			next.Entries = append(next.Entries, IndexEntry{Path: entry.Path, Name: entry.Name, Directory: entry.Directory, Skipped: entry.Skipped})
		}
	}
	for _, entry := range old.Entries {
		if _, changed := changes[path.Dir(entry.Path)]; !changed {
			next.Entries = append(next.Entries, entry)
		}
	}
	budget := IndexNodes
	if old.Expanded {
		budget = SearchNodes
	}
	if len(next.Entries) >= budget {
		return nil
	}
	slices.SortFunc(next.Entries, func(a, b IndexEntry) int { return strings.Compare(a.Path, b.Path) })
	// A removed or newly protected directory must drop its descendants too.
	visible := map[string]bool{".": true}
	next.Entries = slices.DeleteFunc(next.Entries, func(e IndexEntry) bool {
		if !visible[path.Dir(e.Path)] {
			return true
		}
		if e.Directory && !e.Skipped {
			visible[e.Path] = true
			next.Directories = append(next.Directories, e.Path)
		}
		return false
	})
	for dir := range next.Revisions {
		if !visible[dir] {
			delete(next.Revisions, dir)
		}
	}
	return next
}
