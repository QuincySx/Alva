package projectfiles

import (
	"fmt"
	"testing"
)

func BenchmarkProjectSearch(b *testing.B) {
	var idx Index
	for i := range IndexNodes - 1 {
		name := fmt.Sprintf("WorkspaceNavigation%04d.go", i)
		idx.Entries = append(idx.Entries, IndexEntry{Name: name, Path: "apps/hub/desktop/windows/components/" + name})
	}
	for _, q := range []string{"nav", "components/WorkspaceNavigation198", "no-such-long-pattern"} {
		b.Run(q, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				Match(idx, q)
			}
		})
	}
}

func BenchmarkDirectorySort(b *testing.B) {
	src := make([]DirectoryEntry, DirectoryReadLimit)
	for i := range src {
		src[i] = DirectoryEntry{Name: fmt.Sprintf("Component%04d.go", i*313%len(src)), Directory: i%7 == 0}
	}
	rows := make([]DirectoryEntry, len(src))
	b.ReportAllocs()
	for b.Loop() {
		copy(rows, src)
		sortDirectory(rows)
	}
}

func TestQueryUnicodeOffsets(t *testing.T) {
	for _, tc := range []struct {
		path, query string
		start, end  int
	}{
		{"aKelvin", "kel", 1, 6},
		{"ababaBac", "ABABAC", 2, 8},
		{"aſ样例", "S样", 1, 6},
		{"xΣς", "σσ", 1, 5},
		{"foo/文件.go", "文件", 4, 10},
		{"aİ", "i", -1, -1},
		{"aß", "SS", -1, -1},
	} {
		start, end := compileQuery(tc.query).find(tc.path)
		if start != tc.start || end != tc.end {
			t.Errorf("%q in %q got %d:%d", tc.query, tc.path, start, end)
		}
	}
}

func TestDirectorySortKeysMoveWithEntries(t *testing.T) {
	rows := []DirectoryEntry{{Name: "z"}, {Name: "a"}, {Name: "Z", Directory: true}, {Name: "A"}, {Name: "B", Directory: true}, {Name: "É"}, {Name: "é"}}
	sortDirectory(rows)
	for i, name := range []string{"B", "Z", "A", "a", "z", "É", "é"} {
		if rows[i].Name != name {
			t.Fatalf("order %v", rows)
		}
	}
}
