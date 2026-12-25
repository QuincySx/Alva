package projectfiles

import (
	"context"
	"path"
	"unicode"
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
	return MatchContext(context.Background(), index, query)
}

// MatchContext discards partial results when a newer query supersedes this one.
func MatchContext(ctx context.Context, index Index, query string) []FileMatch {
	if query == "" {
		return nil
	}
	needle := compileQuery(query)
	var named, pathed []FileMatch
	for i, entry := range index.Entries {
		if i%256 == 0 && ctx.Err() != nil {
			return nil
		}
		if start, _ := needle.find(entry.Path); start < 0 {
			continue
		}
		match := FileMatch{IndexEntry: entry}
		if parent := path.Dir(entry.Path); parent != "." {
			match.Parent = parent
		}
		if start, end := needle.find(entry.Name); start >= 0 {
			match.NameHit, match.NameMatch = [2]int{start, end}, true
			named = append(named, match)
			continue
		}
		if start, end := needle.find(match.Parent); start >= 0 {
			match.ParentHit = [2]int{start, end}
		}
		pathed = append(pathed, match)
	}
	return append(named, pathed...)
}

// Match with the same simple Unicode folding as strings.EqualFold. ASCII
// letters are the smallest members of their fold cycles in uppercase.
func foldRune(r rune) rune {
	if r < 128 {
		if r >= 'a' && r <= 'z' {
			return r - ('a' - 'A')
		}
		return r
	}
	// SimpleFold advances in ascending order, wrapping to the smallest rune.
	for {
		next := unicode.SimpleFold(r)
		if next <= r {
			return next
		}
		r = next
	}
}

// A single KMP prefix table is shared across all names and paths in a
// query. A long partial match no longer causes repeated UTF-8 rescans.
type fileQuery struct {
	text   []rune
	prefix []int
}

func compileQuery(query string) fileQuery {
	text := []rune(query)
	q := fileQuery{text, make([]int, len(text))}
	for i, r := range text {
		text[i] = foldRune(r)
		if i > 0 {
			q.prefix[i] = q.advance(q.prefix[i-1], text[i])
		}
	}
	return q
}

func (q fileQuery) advance(n int, r rune) int {
	for n > 0 && q.text[n] != r {
		n = q.prefix[n-1]
	}
	if q.text[n] == r {
		n++
	}
	return n
}

func (q fileQuery) find(s string) (int, int) {
	n := 0
	for i, r := range s {
		n = q.advance(n, foldRune(r))
		if n == len(q.text) {
			// Highlight offsets are in the original bytes. Fold-equivalent
			// characters can have different widths (e.g. K and K).
			_, width := utf8.DecodeRuneInString(s[i:])
			start := i
			for range n - 1 {
				_, size := utf8.DecodeLastRuneInString(s[:start])
				start -= size
			}
			return start, i + width
		}
	}
	return -1, -1
}
