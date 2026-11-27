// INPUT: A pinned project and its shared, guarded metadata scan.
// OUTPUT: A bounded file and folder name index, ordered by relative path.
// POS: Shared project browsing, with the same skipped directories as the one-level listing.
package projectfiles

import (
	"context"
	"path"

	"github.com/QuincySx/Alva/apps/internal/projectpath"
)

// IndexNodes is the metadata node budget for the project index, including its root.
const IndexNodes = 4096

// IndexEntry is a file or folder the files-tab search can find.
type IndexEntry struct {
	Path, Name string
	Directory  bool
	Skipped    bool
}

// Index is the files tab's search index: names and types of the
// first IndexNodes files and folders, breadth first and sorted
// by path. Skipped folders appear by name without their children. Guard-excluded
// paths and symlinks are omitted. Limited says the budget ran out.
type Index struct {
	Entries []IndexEntry
	Limited bool
}

// Index scans project metadata breadth first and omits the root from the result.
func (b *Browser) Index(ctx context.Context) (Index, error) {
	var index Index
	if err := b.checkRoot(ctx); err != nil {
		return index, err
	}
	skip := func(name string) bool { return skippedDirectory(name) != "" }
	scan, err := projectpath.Scan(ctx, ".", b.root, b.guard, IndexNodes, skip)
	if err != nil {
		return index, err
	}
	index.Limited = scan.Limited
	for _, entry := range scan.Entries {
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
