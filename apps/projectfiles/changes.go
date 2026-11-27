// INPUT: Project-relative paths reported as removed or changed, plus read-only directory and index metadata.
// OUTPUT: Synthetic entries for removed paths, merged directory rows and file matches within the changed paths.
// POS: Pure project browser projection covering paths and metadata only.
package projectfiles

import (
	"path"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/internal/projectpath"
	"github.com/QuincySx/Alva/sdk/agent/security"
)

// RemovedChildren groups removed entries by their immediate parent folder and
// name. Missing ancestors are inferred as folders, with the root called ".".
func RemovedChildren(removed []string) map[string]map[string]DirectoryEntry {
	children := make(map[string]map[string]DirectoryEntry)
	for _, relative := range removed {
		if !visibleRemovedPath(relative) {
			continue
		}
		for child := relative; child != "."; child = path.Dir(child) {
			parent, name := path.Dir(child), path.Base(child)
			if children[parent] == nil {
				children[parent] = make(map[string]DirectoryEntry)
			}
			if _, exists := children[parent][name]; !exists || child == relative {
				children[parent][name] = DirectoryEntry{Name: name, Path: child, Directory: child != relative}
			}
		}
	}
	return children
}

// MergeDirectoryEntries adds inferred children to a successfully listed level.
// Entries observed on disk win, even when they are unavailable or have a
// different file type. The input listing keeps its order and backing slice.
func MergeDirectoryEntries(listed []DirectoryEntry, removed map[string]DirectoryEntry) []DirectoryEntry {
	if len(removed) == 0 {
		return listed
	}
	seen := make(map[string]bool, len(listed))
	for _, entry := range listed {
		seen[entry.Path] = true
	}
	var merged []DirectoryEntry
	for _, entry := range removed {
		if seen[entry.Path] {
			continue
		}
		if merged == nil {
			merged = slices.Clone(listed)
		}
		merged = append(merged, entry)
	}
	if merged == nil {
		return listed
	}
	sortDirectory(merged)
	return merged
}

// WithRemoved adds safe, absent leaf paths to the bounded search index. A
// skipped or unavailable observation blocks inference below it. Directory
// listings supplement the index, which omits protected paths and symlinks.
func WithRemoved(index Index, removed []string, listed map[string]DirectoryEntry) Index {
	if len(removed) == 0 {
		return index
	}
	observed := make(map[string]IndexEntry, len(index.Entries))
	for _, entry := range index.Entries {
		observed[entry.Path] = entry
	}
	var entries []IndexEntry
	added := make(map[string]bool)
	for _, relative := range removed {
		if _, exists := observed[relative]; exists || added[relative] || !visibleRemovedPath(relative) || blockedRemovedPath(relative, observed, listed) {
			continue
		}
		if entries == nil {
			entries = slices.Clone(index.Entries)
		}
		entries = append(entries, IndexEntry{Path: relative, Name: path.Base(relative)})
		added[relative] = true
	}
	if entries != nil {
		slices.SortFunc(entries, func(a, b IndexEntry) int { return strings.Compare(a.Path, b.Path) })
		index.Entries = entries
	}
	return index
}

// MatchChanged limits the indexed entries to files whose paths changed.
// An empty query lists all such files in index order.
func MatchChanged(index Index, query string, changed func(string) bool) []FileMatch {
	if changed == nil {
		return nil
	}
	var files []IndexEntry
	for _, entry := range index.Entries {
		if !entry.Directory && !entry.Skipped && changed(entry.Path) {
			files = append(files, entry)
		}
	}
	if query != "" {
		return Match(Index{Entries: files, Limited: index.Limited}, query)
	}
	matches := make([]FileMatch, 0, len(files))
	for _, entry := range files {
		result := FileMatch{IndexEntry: entry}
		if parent := path.Dir(entry.Path); parent != "." {
			result.Parent = parent
		}
		matches = append(matches, result)
	}
	return matches
}

func visibleRemovedPath(relative string) bool {
	if relative == "." || !projectpath.Valid(relative) {
		return false
	}
	filter := security.SensitivePathFilter{}
	for remaining := relative; ; {
		name, rest, hasChild := strings.Cut(remaining, "/")
		if strings.EqualFold(name, ".git") || filter.IsSensitive(name) || hasChild && skippedDirectory(name) != "" {
			return false
		}
		if !hasChild {
			return true
		}
		remaining = rest
	}
}

func blockedRemovedPath(relative string, observed map[string]IndexEntry, listed map[string]DirectoryEntry) bool {
	for at := relative; at != "."; at = path.Dir(at) {
		if entry, ok := observed[at]; ok && (entry.Skipped || !entry.Directory) {
			return true
		}
		if entry, ok := listed[at]; ok && (entry.Unavailable != "" || entry.Skipped || entry.Directory != (at != relative)) {
			return true
		}
	}
	return false
}
