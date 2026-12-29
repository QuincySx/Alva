package product

import (
	"fmt"
	"strings"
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
