// INPUT: A project metadata index and a literal query string.
// OUTPUT: Name-first matches with UTF-8 byte ranges for rendering highlights.
// POS: Pure matching for shared project browsers.
package projectfiles

import (
	"path"
	"strings"
	"unicode/utf8"
)

// FileMatch is a search result: the entry, the folder shown under
// its name (Parent, "" at the project root) and where the query is — in the
// name (NameHit) or, only when the name lacks it, in Parent (ParentHit) —
// as byte ranges, empty when the query spans both.
type FileMatch struct {
	IndexEntry
	Parent             string
	NameHit, ParentHit [2]int
	// NameMatch says the name holds the query (NameHit is its range).
	NameMatch bool
}

// Match finds query in the relative paths of index, ignoring
// case, as a substring (no subsequence matching): entries whose name holds
// it first, then those whose path alone does, each group by path.
func Match(index Index, query string) []FileMatch {
	if query == "" {
		return nil
	}
	var named, pathed []FileMatch
	for _, entry := range index.Entries {
		if start, _ := foldIndex(entry.Path, query); start < 0 {
			continue
		}
		match := FileMatch{IndexEntry: entry}
		if parent := path.Dir(entry.Path); parent != "." {
			match.Parent = parent
		}
		if start, end := foldIndex(entry.Name, query); start >= 0 {
			match.NameHit, match.NameMatch = [2]int{start, end}, true
			named = append(named, match)
			continue
		}
		if start, end := foldIndex(match.Parent, query); start >= 0 {
			match.ParentHit = [2]int{start, end}
		}
		pathed = append(pathed, match)
	}
	return append(named, pathed...)
}

// foldIndex returns the byte range of the first place in s holding sub,
// ignoring case as strings.EqualFold does, or -1, -1.
func foldIndex(s, sub string) (int, int) {
	if sub == "" {
		return -1, -1
	}
	runes := utf8.RuneCountInString(sub)
	for i := 0; i < len(s); {
		j := i
		for k := 0; k < runes && j < len(s); k++ {
			_, size := utf8.DecodeRuneInString(s[j:])
			j += size
		}
		if strings.EqualFold(s[i:j], sub) {
			return i, j
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return -1, -1
}
