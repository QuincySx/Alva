package product

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestScopedMemoryIndexCapsDayDateAndGroupPrivacyIsolation(t *testing.T) {
	idx := NewScopedMemoryIndex()
	day1 := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	day1Later := time.Date(2026, 12, 29, 21, 30, 0, 0, time.UTC)

	if _, err := idx.Upsert("priv-1", MemoryEntry{ID: "u1", Scope: MemoryScopeUser, Title: "Prefs", Summary: "Keep replies concise"}, day1); err != nil {
		t.Fatal(err)
	}
	snap1 := idx.StartupSnapshot("priv-1", true)
	// Same-day rewrite keeps exact day string (preserves Prompt Prefix Cache).
	if _, err := idx.Upsert("priv-1", MemoryEntry{ID: "u1", Scope: MemoryScopeUser, Title: "Prefs", Summary: "Keep replies concise"}, day1Later); err != nil {
		t.Fatal(err)
	}
	snap2 := idx.StartupSnapshot("priv-1", true)
	if snap1 != snap2 {
		t.Fatalf("same-day rewrite drifted snapshot:\n%s\nvs\n%s", snap1, snap2)
	}

	// Shared/group session strips user memory completely and refuses user writes.
	idx.MarkSessionShared("group-1")
	if _, err := idx.Upsert("group-1", MemoryEntry{ID: "p1", Scope: MemoryScopeProject, Title: "Build", Summary: "Use go test"}, day1); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Upsert("group-1", MemoryEntry{ID: "u2", Scope: MemoryScopeUser, Title: "Leak", Summary: "Private"}, day1); err == nil {
		t.Fatal("expected user memory write refused inside shared session")
	}
	groupSnap := idx.StartupSnapshot("group-1", true)
	if strings.Contains(groupSnap, "Keep replies concise") || !strings.Contains(groupSnap, "Use go test") {
		t.Fatalf("shared session snapshot leaked user memory or missed project memory:\n%s", groupSnap)
	}
	if hits := idx.Search("group-1", "concise", true); len(hits) != 0 {
		t.Fatalf("shared session search leaked user memory: %+v", hits)
	}

	// Enforce 12 KiB hard expansion cap.
	big := strings.Repeat("x", 3000)
	var rejected bool
	for i := 0; i < 6; i++ {
		_, err := idx.Upsert("priv-1", MemoryEntry{ID: fmt.Sprintf("b%d", i), Scope: MemoryScopeProject, Title: "Bulk", Summary: big}, day1)
		if err != nil {
			rejected = true
			break
		}
	}
	if !rejected {
		t.Fatal("expected 12 KiB hard cap to reject overflow write")
	}
}

func TestScopedMemoryWorkspaceBoundaryAndUnassignedEntries(t *testing.T) {
	dir := t.TempDir()
	a, b := t.TempDir(), t.TempDir()
	open := func(path string) *ScopedMemoryIndex {
		t.Helper()
		idx, err := OpenWorkspaceMemoryIndex(dir, path)
		if err != nil {
			t.Fatal(err)
		}
		return idx
	}
	write := func(idx *ScopedMemoryIndex, scope MemoryScope, id, text string) {
		t.Helper()
		if _, err := idx.Upsert("session-a", MemoryEntry{ID: id, Scope: scope, Title: "交接", Summary: text}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	// Older project records had no project identifier. Preserve those entries
	// without assigning them to the first project opened after an upgrade.
	old := open("")
	write(old, MemoryScopeProject, "project", "unassigned-567")
	write(old, MemoryScopeUser, "private", "personal-902")
	first := open(a)
	second := open(b)
	write(first, MemoryScopeProject, "id", "spring-732")
	write(second, MemoryScopeProject, "id", "autumn-833")
	if err := first.MarkSessionShared("shared"); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Upsert("shared", MemoryEntry{ID: "forbidden", Scope: MemoryScopeUser}, time.Now()); err == nil {
		t.Fatal("stale window wrote private memory from a shared session")
	}
	// An edit through an older window must preserve newer entries and flags.
	write(second, MemoryScopeUser, "private2", "personal-903")
	for _, tc := range []struct{ path, want, other string }{{a, "spring-732", "autumn-833"}, {b, "autumn-833", "spring-732"}} {
		idx := open(tc.path)
		list := idx.List(MemoryScopeProject)
		if len(list) != 1 || list[0].Summary != tc.want {
			t.Fatalf("drawer %v", list)
		}
		for _, session := range []string{"session-a", "another", "shared"} {
			snap := idx.StartupSnapshot(session, true)
			if !strings.Contains(snap, tc.want) || strings.Contains(snap, tc.other) || strings.Contains(snap, "unassigned-567") {
				t.Fatalf("wrong project in %q", snap)
			}
			if want := session != "shared"; strings.Contains(snap, "personal-902") != want || strings.Contains(snap, "personal-903") != want {
				t.Fatalf("wrong user scope in %q", snap)
			}
			if len(idx.Search(session, tc.other, true)) != 0 || len(idx.Search(session, "unassigned", true)) != 0 || len(idx.Search(session, tc.want, true)) != 1 {
				t.Fatal("search crossed scope")
			}
		}
		md, err := os.ReadFile(filepath.Join(idx.project.dir, "MEMORY.md"))
		if err != nil || !strings.Contains(string(md), tc.want) || strings.Contains(string(md), "personal-") {
			t.Fatalf("project mirror=%s err=%v", md, err)
		}
	}
	if idx := open(""); len(idx.List(MemoryScopeProject)) != 1 || len(idx.Search("session-a", "unassigned", true)) != 0 || strings.Contains(idx.StartupSnapshot("session-a", true), "unassigned") {
		t.Fatal("unassigned entry injected or lost")
	}
	if err := open(b).DeleteEntry(MemoryScopeProject, "id"); err != nil {
		t.Fatal(err)
	}
	if len(open(a).List(MemoryScopeProject)) != 1 || len(open(b).List(MemoryScopeProject)) != 0 {
		t.Fatal("delete crossed projects")
	}
	if _, err := OpenWorkspaceMemoryIndex(dir, filepath.Join(a, "missing")); err == nil {
		t.Fatal("missing workspace silently reopened another index")
	}
}

func TestScopedMemoryConcurrentWindowsMergeWrites(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	var windows []*ScopedMemoryIndex
	for i := 0; i < 8; i++ {
		w, err := OpenWorkspaceMemoryIndex(dir, root)
		if err != nil {
			t.Fatal(err)
		}
		windows = append(windows, w)
	}
	var wg sync.WaitGroup
	for i, w := range windows {
		wg.Go(func() {
			if _, err := w.Upsert("writer", MemoryEntry{ID: fmt.Sprint(i), Scope: MemoryScopeProject, Title: "中文标题", Summary: fmt.Sprint(i)}, time.Now()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	reopened, err := OpenWorkspaceMemoryIndex(dir, root)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(reopened.List(MemoryScopeProject)); n != len(windows) {
		t.Fatalf("only %d writes survived", n)
	}
}
