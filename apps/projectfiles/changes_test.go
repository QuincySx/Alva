// INPUT: Removed and changed project-relative names plus bounded index and directory observations.
// OUTPUT: Regressions for safe inference, deterministic directory order and changed-file matching.
// POS: Tests the pure project browser projection without a filesystem or Git.
package projectfiles

import (
	"reflect"
	"slices"
	"testing"
)

func TestRemovedChildrenRejectsInvalidSkippedAndSensitivePaths(t *testing.T) {
	removed := []string{"docs/deep/old.go", "report.txt", "docs/deep/old.go", "build", "..", ".", "/root", "docs/../escape",
		"a\\b", "\x00loading\x00docs", ".env.backup", "docs/secrets.key/old.txt", "docs/.aws/old.txt", "vendor/hidden.go", ".GIT/object"}
	want := map[string]map[string]DirectoryEntry{
		".": {
			"docs":       {Name: "docs", Path: "docs", Directory: true},
			"report.txt": {Name: "report.txt", Path: "report.txt"},
			"build":      {Name: "build", Path: "build"},
		},
		"docs":      {"deep": {Name: "deep", Path: "docs/deep", Directory: true}},
		"docs/deep": {"old.go": {Name: "old.go", Path: "docs/deep/old.go"}},
	}
	if got := RemovedChildren(removed); !reflect.DeepEqual(got, want) {
		t.Fatalf("removed children = %#v, want %#v", got, want)
	}
}

func TestMergeDirectoryEntriesKeepsObservedEntriesAndNativeOrdering(t *testing.T) {
	listed := []DirectoryEntry{
		{Name: "c", Path: "c", Directory: true},
		{Name: "a.go", Path: "a.go", Unavailable: "受保护"},
		{Name: "B.go", Path: "B.go"},
	}
	before := slices.Clone(listed)
	removed := RemovedChildren([]string{"typo/old.go", "c", "a.go", "A.go", "b.txt"})
	want := []DirectoryEntry{
		listed[0], {Name: "typo", Path: "typo", Directory: true},
		{Name: "A.go", Path: "A.go"}, listed[1], listed[2], {Name: "b.txt", Path: "b.txt"},
	}
	if got := MergeDirectoryEntries(listed, removed["."]); !slices.Equal(got, want) || !slices.Equal(listed, before) {
		t.Fatalf("merged = %+v, original = %+v, want %+v", got, listed, want)
	}
}

func TestWithRemovedRespectsBoundedObservations(t *testing.T) {
	index := Index{Entries: []IndexEntry{
		{Path: "custom-skip", Name: "custom-skip", Directory: true, Skipped: true},
		{Path: "docs", Name: "docs", Directory: true},
		{Path: "docs/live.go", Name: "live.go"},
		{Path: "shadow", Name: "shadow"},
	}, Limited: true}
	listed := map[string]DirectoryEntry{
		"docs/link":  {Path: "docs/link", Name: "link", Unavailable: "符号链接"},
		"guarded":    {Path: "guarded", Name: "guarded", Directory: true, Unavailable: "受保护"},
		"now-folder": {Path: "now-folder", Name: "now-folder", Directory: true},
	}
	removed := []string{"docs/live.go", "docs/gone/old.go", "docs/gone/old.go", "z.txt", "docs/link/missing.go",
		"guarded/gone.go", "custom-skip/hidden.go", "shadow/old.go", "docs/.env.example", "docs/../outside", "now-folder"}
	before := slices.Clone(index.Entries)
	want := []IndexEntry{before[0], before[1], {Path: "docs/gone/old.go", Name: "old.go"}, before[2], before[3], {Path: "z.txt", Name: "z.txt"}}
	if got := WithRemoved(index, removed, listed); !got.Limited || !slices.Equal(got.Entries, want) || !slices.Equal(index.Entries, before) {
		t.Fatalf("search index = %+v, original = %+v, want %+v with limit retained", got, index, want)
	}
}

func TestMatchChangedCombinesMembershipAndNameFirstMatching(t *testing.T) {
	index := Index{Entries: []IndexEntry{
		{Path: "note.txt", Name: "note.txt"},
		{Path: "note/a.txt", Name: "a.txt"},
		{Path: "note/clean.txt", Name: "clean.txt"},
		{Path: "note/folder", Name: "folder", Directory: true},
		{Path: "z/notes.go", Name: "notes.go"},
	}}
	changed := func(path string) bool { return path != "note/clean.txt" }
	all := MatchChanged(index, "", changed)
	if len(all) != 3 || all[0].Path != "note.txt" || all[0].Parent != "" || all[1].Path != "note/a.txt" || all[1].Parent != "note" || all[2].Path != "z/notes.go" {
		t.Fatalf("all changed results = %+v", all)
	}
	searched := MatchChanged(index, "NOTE", changed)
	if len(searched) != 3 || searched[0].Path != "note.txt" || searched[0].NameHit != [2]int{0, 4} || searched[1].Path != "z/notes.go" ||
		searched[2].Path != "note/a.txt" || searched[2].ParentHit != [2]int{0, 4} {
		t.Fatalf("filtered changed results = %+v", searched)
	}
}
