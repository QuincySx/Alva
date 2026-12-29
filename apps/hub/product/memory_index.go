package product

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// A workspace reads two small documents. The account file owns personal
// entries and shared-session flags. Only an explicitly bound directory can
// contribute the project part of a prompt, regardless of the active UI mode.
type ScopedMemoryIndex struct {
	mu               sync.RWMutex
	account, project *memoryDocument
	bound            bool
}

type memoryDocument struct {
	dir            string
	Entries        []MemoryEntry `json:"entries"`
	SharedSessions []string      `json:"sharedSessions,omitempty"`
}

// NewScopedMemoryIndex creates an isolated, in-memory project.
func NewScopedMemoryIndex() *ScopedMemoryIndex {
	return &ScopedMemoryIndex{account: &memoryDocument{}, project: &memoryDocument{}, bound: true}
}

// OpenScopedMemoryIndex is the account view. Project entries saved before
// workspace binding are kept available for manual review here only.
func OpenScopedMemoryIndex(dir string) (*ScopedMemoryIndex, error) {
	return OpenWorkspaceMemoryIndex(dir, "")
}

func OpenWorkspaceMemoryIndex(dir, workspace string) (*ScopedMemoryIndex, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return NewScopedMemoryIndex(), nil
	}
	account, err := readMemoryDocument(dir)
	if err != nil {
		return nil, err
	}
	idx := &ScopedMemoryIndex{account: account, project: account}
	if workspace == "" {
		return idx, nil
	}
	if !filepath.IsAbs(workspace) {
		return nil, errors.New("project memory needs an absolute workspace")
	}
	root, err := verifyExistingCanonicalDirectory(workspace)
	if err != nil {
		return nil, err
	}
	projectDir := filepath.Join(dir, "projects", fmt.Sprintf("%x", sha256.Sum256([]byte(root))))
	idx.project, err = readMemoryDocument(projectDir)
	if err != nil {
		return nil, err
	}
	idx.bound = true
	return idx, nil
}

func readMemoryDocument(dir string) (*memoryDocument, error) {
	d := &memoryDocument{dir: dir}
	raw, err := os.ReadFile(filepath.Join(dir, "memory.json"))
	if os.IsNotExist(err) {
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, d); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *memoryDocument) list(scope MemoryScope) []MemoryEntry {
	var entries []MemoryEntry
	for _, entry := range d.Entries {
		if entry.Scope == scope {
			entries = append(entries, entry)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	return entries
}

func (d *memoryDocument) markdown(scope MemoryScope) string {
	var b strings.Builder
	for _, e := range d.list(scope) {
		fmt.Fprintf(&b, "- **%s**: %s (%s)\n", e.Title, e.Summary, e.UpdatedDay)
	}
	return b.String()
}

// Re-read under the writer lock. A second desktop window or the Hub marking
// a shared session must not replace other people's edits with a stale snapshot.
func (d *memoryDocument) change(scope MemoryScope, edit func(*memoryDocument) error) error {
	if d.dir == "" {
		next := memoryDocument{Entries: slices.Clone(d.Entries), SharedSessions: slices.Clone(d.SharedSessions)}
		if err := edit(&next); err != nil {
			return err
		}
		*d = next
		return nil
	}
	return updateModeFile(d.dir, func() error {
		next, err := readMemoryDocument(d.dir)
		if err != nil {
			return err
		}
		if err = edit(next); err != nil {
			return err
		}
		raw, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return err
		}
		if err = writeModeFile(d.dir, "memory.json", raw); err != nil {
			return err
		}
		*d = *next
		// MEMORY.md is a derived view only. Never render unassigned project
		// entries into the account file or personal entries into a project.
		md := d.markdown(scope)
		if md != "" {
			if scope == MemoryScopeUser {
				md = "## User Memory\n" + md
			} else {
				md = "## Project Memory\n" + md
			}
		}
		return writeModeFile(d.dir, "MEMORY.md", []byte(md))
	})
}

func (m *ScopedMemoryIndex) document(scope MemoryScope) (*memoryDocument, MemoryScope) {
	if scope == MemoryScopeProject && m.bound {
		return m.project, MemoryScopeProject
	}
	return m.account, MemoryScopeUser
}

// List is the manual drawer view. Unassigned records in the account view
// are never included by Search or StartupSnapshot.
func (m *ScopedMemoryIndex) List(scope MemoryScope) []MemoryEntry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if scope == "" {
		return append(m.account.list(MemoryScopeUser), m.project.list(MemoryScopeProject)...)
	}
	d, _ := m.document(scope)
	return d.list(scope)
}

func (m *ScopedMemoryIndex) ScopeBytes(scope MemoryScope) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, _ := m.document(scope)
	return len(d.markdown(scope))
}

func (m *ScopedMemoryIndex) MarkSessionShared(sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Contains(m.account.SharedSessions, sessionID) {
		return nil
	}
	return m.account.change(MemoryScopeUser, func(d *memoryDocument) error {
		if !slices.Contains(d.SharedSessions, sessionID) {
			d.SharedSessions = append(d.SharedSessions, sessionID)
		}
		return nil
	})
}

func (m *ScopedMemoryIndex) IsSessionShared(sessionID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Contains(m.account.SharedSessions, strings.TrimSpace(sessionID))
}

// Upsert never changes an entry's scope. Only an explicit edit reuses an ID.
func (m *ScopedMemoryIndex) Upsert(sessionID string, entry MemoryEntry, now time.Time) (MemoryWriteResult, error) {
	entry.ID = strings.TrimSpace(entry.ID)
	if entry.ID == "" {
		return MemoryWriteResult{}, errors.New("memory entry id is required")
	}
	if entry.Scope == "" {
		entry.Scope = MemoryScopeProject
	}
	if entry.Scope != MemoryScopeProject && entry.Scope != MemoryScopeUser {
		return MemoryWriteResult{}, errors.New("invalid memory scope")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	entry.UpdatedDay = now.Format("2006-01-02")
	m.mu.Lock()
	defer m.mu.Unlock()
	d, render := m.document(entry.Scope)
	var result MemoryWriteResult
	err := d.change(render, func(next *memoryDocument) error {
		if entry.Scope == MemoryScopeUser && slices.Contains(next.SharedSessions, strings.TrimSpace(sessionID)) {
			return errors.New("user memory write refused inside shared/group session")
		}
		old := len(next.markdown(entry.Scope))
		i := slices.IndexFunc(next.Entries, func(e MemoryEntry) bool { return e.ID == entry.ID })
		if i < 0 {
			next.Entries = append(next.Entries, entry)
		} else {
			if next.Entries[i].Scope != entry.Scope {
				return errors.New("memory entry belongs to a different scope")
			}
			next.Entries[i] = entry
		}
		size := len(next.markdown(entry.Scope))
		if size > MemoryIndexHardLimitBytes && size > old {
			return fmt.Errorf("memory index exceeds %d byte hard cap (%d bytes); delete or merge older entries first", MemoryIndexHardLimitBytes, size)
		}
		result = MemoryWriteResult{SoftLimitWarn: size >= MemoryIndexSoftLimitBytes, TotalBytes: size}
		return nil
	})
	return result, err
}

func (m *ScopedMemoryIndex) DeleteEntry(scope MemoryScope, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, render := m.document(scope)
	return d.change(render, func(next *memoryDocument) error {
		next.Entries = slices.DeleteFunc(next.Entries, func(e MemoryEntry) bool { return e.ID == strings.TrimSpace(id) && e.Scope == scope })
		return nil
	})
}

func (m *ScopedMemoryIndex) StartupSnapshot(sessionID string, includeUser bool) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var parts []string
	if includeUser && !slices.Contains(m.account.SharedSessions, strings.TrimSpace(sessionID)) {
		if md := m.account.markdown(MemoryScopeUser); md != "" {
			parts = append(parts, "## User Memory\n"+md)
		}
	}
	if m.bound {
		if md := m.project.markdown(MemoryScopeProject); md != "" {
			parts = append(parts, "## Project Memory\n"+md)
		}
	}
	return strings.Join(parts, "\n\n")
}

// Search uses the same two visibility checks as the model snapshot.
func (m *ScopedMemoryIndex) Search(sessionID, query string, includeUser bool) []MemoryEntry {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var entries []MemoryEntry
	if includeUser && !slices.Contains(m.account.SharedSessions, strings.TrimSpace(sessionID)) {
		entries = m.account.list(MemoryScopeUser)
	}
	if m.bound {
		entries = append(entries, m.project.list(MemoryScopeProject)...)
	}
	return slices.DeleteFunc(entries, func(e MemoryEntry) bool {
		text := strings.ToLower(e.Title + " " + e.Summary)
		for _, term := range terms {
			if !strings.Contains(text, term) {
				return true
			}
		}
		return false
	})
}
