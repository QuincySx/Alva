package product

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MemoryIndexSoftLimitBytes = 4 << 10  // 4 KiB soft warning
	MemoryIndexHardLimitBytes = 12 << 10 // 12 KiB hard expansion cap
)

// MemoryScope distinguishes personal user memory from repository-scoped project memory.
type MemoryScope string

const (
	MemoryScopeUser    MemoryScope = "user"
	MemoryScopeProject MemoryScope = "project"
)

// MemoryEntry is one compact host-derived index entry. UpdatedDay uses YYYY-MM-DD
// granularity so same-day edits never bust the upstream Prompt Prefix Cache.
type MemoryEntry struct {
	ID         string      `json:"id"`
	Scope      MemoryScope `json:"scope"`
	Title      string      `json:"title"`
	Summary    string      `json:"summary"`
	UpdatedDay string      `json:"updatedDay"`
}

// MemoryWriteResult reports whether the write succeeded and whether the soft
// budget warning was crossed.
type MemoryWriteResult struct {
	SoftLimitWarn bool
	TotalBytes    int
}

// ScopedMemoryIndex implements zero-vector FTS/substring search, host-derived
// MEMORY.md rendering with 4 KiB soft / 12 KiB hard limits, and irreversible
// shared/group-session privacy isolation (stripping user memory completely).
type ScopedMemoryIndex struct {
	mu             sync.RWMutex
	entries        map[string]MemoryEntry
	sharedSessions map[string]bool // permanent shared/group registry (never un-marked)
}

func NewScopedMemoryIndex() *ScopedMemoryIndex {
	return &ScopedMemoryIndex{
		entries:        make(map[string]MemoryEntry),
		sharedSessions: make(map[string]bool),
	}
}

// MarkSessionShared permanently marks sessionID as shared/group-visible so
// personal user memory is stripped from all snapshots and writes.
func (m *ScopedMemoryIndex) MarkSessionShared(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	m.mu.Lock()
	m.sharedSessions[sessionID] = true
	m.mu.Unlock()
}

// IsSessionShared reports whether sessionID is permanently isolated from user memory.
func (m *ScopedMemoryIndex) IsSessionShared(sessionID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sharedSessions[strings.TrimSpace(sessionID)]
}

// Upsert writes or updates a memory entry. Rejects writes to user scope from
// shared sessions and enforces the 12 KiB hard expansion cap (shrinking/replacing
// existing entries to reduce size is always allowed).
func (m *ScopedMemoryIndex) Upsert(sessionID string, entry MemoryEntry, now time.Time) (MemoryWriteResult, error) {
	entry.ID = strings.TrimSpace(entry.ID)
	if entry.ID == "" {
		return MemoryWriteResult{}, errors.New("memory entry id is required")
	}
	if entry.Scope == "" {
		entry.Scope = MemoryScopeProject
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	entry.UpdatedDay = now.Format("2006-01-02")

	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.Scope == MemoryScopeUser && m.sharedSessions[strings.TrimSpace(sessionID)] {
		return MemoryWriteResult{}, errors.New("user memory write refused inside shared/group session")
	}

	prevSize := len(m.renderMarkdownLocked(entry.Scope))
	prev, existed := m.entries[entry.ID]
	m.entries[entry.ID] = entry
	nextSize := len(m.renderMarkdownLocked(entry.Scope))

	if nextSize > MemoryIndexHardLimitBytes && nextSize > prevSize {
		// Revert expansion beyond 12 KiB hard limit.
		if existed {
			m.entries[entry.ID] = prev
		} else {
			delete(m.entries, entry.ID)
		}
		return MemoryWriteResult{}, fmt.Errorf("memory index exceeds %d byte hard cap (%d bytes); delete or merge older entries first", MemoryIndexHardLimitBytes, nextSize)
	}
	return MemoryWriteResult{
		SoftLimitWarn: nextSize >= MemoryIndexSoftLimitBytes,
		TotalBytes:    nextSize,
	}, nil
}

// Delete removes a memory entry (always permitted even over budget).
func (m *ScopedMemoryIndex) Delete(id string) {
	m.mu.Lock()
	delete(m.entries, strings.TrimSpace(id))
	m.mu.Unlock()
}

// StartupSnapshot renders the prompt-cache-stable MEMORY.md snapshot for a
// session. Shared/group sessions automatically strip all MemoryScopeUser items.
func (m *ScopedMemoryIndex) StartupSnapshot(sessionID string, includeUser bool) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	allowUser := includeUser && !m.sharedSessions[strings.TrimSpace(sessionID)]
	var parts []string
	if allowUser {
		if md := m.renderMarkdownLocked(MemoryScopeUser); md != "" {
			parts = append(parts, "## User Memory\n"+md)
		}
	}
	if md := m.renderMarkdownLocked(MemoryScopeProject); md != "" {
		parts = append(parts, "## Project Memory\n"+md)
	}
	return strings.Join(parts, "\n\n")
}

// Search performs zero-vector keyword/FTS matching respecting session privacy isolation.
func (m *ScopedMemoryIndex) Search(sessionID, query string, includeUser bool) []MemoryEntry {
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(terms) == 0 {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	allowUser := includeUser && !m.sharedSessions[strings.TrimSpace(sessionID)]
	var hits []MemoryEntry
	for _, e := range m.entries {
		if e.Scope == MemoryScopeUser && !allowUser {
			continue
		}
		hay := strings.ToLower(e.Title + " " + e.Summary)
		ok := true
		for _, t := range terms {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
		}
		if ok {
			hits = append(hits, e)
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].ID < hits[j].ID })
	return hits
}

func (m *ScopedMemoryIndex) renderMarkdownLocked(scope MemoryScope) string {
	var list []MemoryEntry
	for _, e := range m.entries {
		if e.Scope == scope {
			list = append(list, e)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	var b strings.Builder
	for _, e := range list {
		fmt.Fprintf(&b, "- **%s**: %s (%s)\n", e.Title, e.Summary, e.UpdatedDay)
	}
	return b.String()
}
