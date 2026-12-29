package product

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// InboxPriority orders items identically across Desktop, macOS Notch HUD, and
// Mobile Relay: Waiting (0) > Unread (1) > Running (2) > Rest (3).
type InboxPriority int

const (
	InboxPriorityWaiting InboxPriority = 0
	InboxPriorityUnread  InboxPriority = 1
	InboxPriorityRunning InboxPriority = 2
	InboxPriorityRest    InboxPriority = 3
)

// InboxSection classifies every session into one of 4 deterministic sections.
type InboxSection string

const (
	InboxSectionInbox    InboxSection = "inbox"
	InboxSectionWorking  InboxSection = "working"
	InboxSectionSnoozed  InboxSection = "snoozed"
	InboxSectionArchived InboxSection = "archived"
)

// AutoRunHoldWindow keeps recently finished scheduled sessions in "working"
// when their next scheduled run fires within 10 minutes, preventing list jitter.
const AutoRunHoldWindow = 10 * time.Minute

// IndefiniteSnoozeTime marks a session snoozed until the user explicitly wakes it.
var IndefiniteSnoozeTime = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)

// InboxSignal describes the live runtime state of one session/task.
type InboxSignal struct {
	SessionID          string
	Title              string
	ModeID             string
	WaitingForUser     bool // pending approval, question, or durable wait
	Running            bool
	HasUnreadResult    bool
	SilentCompletion   bool // e.g. "Nothing to report" background run
	Pinned             bool
	Archived           bool
	LastActivityAt     time.Time
	NextScheduledRunAt time.Time
	Summary            string
}

// InboxHandling stores explicit user triage actions ("read != done").
type InboxHandling struct {
	HandledAt    time.Time
	SnoozedUntil time.Time
}

// InboxEntry is one projected item in the single-source-of-truth inbox view.
type InboxEntry struct {
	SessionID      string        `json:"sessionId"`
	Title          string        `json:"title"`
	ModeID         string        `json:"modeId,omitempty"`
	Section        InboxSection  `json:"section"`
	Priority       InboxPriority `json:"priority"`
	NeedsYou       bool          `json:"needsYou"`
	Waiting        bool          `json:"waiting"`
	Running        bool          `json:"running"`
	Summary        string        `json:"summary,omitempty"`
	LastActivityAt time.Time     `json:"lastActivityAt"`
	SnoozedUntil   time.Time     `json:"snoozedUntil,omitempty"`
}

// InboxProjection is the unified cross-surface inbox snapshot consumed by
// Desktop sidebar/status bar, macOS Notch HUD, and Mobile Relay viewer.
type InboxProjection struct {
	NeedsYouCount int          `json:"needsYouCount"`
	RunningCount  int          `json:"runningCount"`
	Inbox         []InboxEntry `json:"inbox"`
	Working       []InboxEntry `json:"working"`
	Snoozed       []InboxEntry `json:"snoozed"`
	Archived      []InboxEntry `json:"archived"`
}

// InboxStateMachine tracks explicit MarkDone/Snooze decisions and builds
// deterministic InboxProjection snapshots.
type InboxStateMachine struct {
	mu       sync.RWMutex
	handling map[string]InboxHandling
}

func NewInboxStateMachine() *InboxStateMachine {
	return &InboxStateMachine{handling: make(map[string]InboxHandling)}
}

// MarkDone records explicit completion ("read != done"). New activity after
// doneAt automatically re-opens the item into inbox.
func (m *InboxStateMachine) MarkDone(sessionID string, doneAt time.Time) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	if doneAt.IsZero() {
		doneAt = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.handling[sessionID]
	h.HandledAt = doneAt
	h.SnoozedUntil = time.Time{}
	m.handling[sessionID] = h
}

// Snooze defers a session until until (or IndefiniteSnoozeTime if zero).
func (m *InboxStateMachine) Snooze(sessionID string, until time.Time) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	if until.IsZero() {
		until = IndefiniteSnoozeTime
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.handling[sessionID]
	h.SnoozedUntil = until
	m.handling[sessionID] = h
}

// Unsnooze clears any snooze timestamp on sessionID.
func (m *InboxStateMachine) Unsnooze(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.handling[sessionID]
	h.SnoozedUntil = time.Time{}
	m.handling[sessionID] = h
}

// Project computes the unified InboxProjection from live session signals.
func (m *InboxStateMachine) Project(signals []InboxSignal, now time.Time) InboxProjection {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	m.mu.RLock()
	snapshotHandling := make(map[string]InboxHandling, len(m.handling))
	for k, v := range m.handling {
		snapshotHandling[k] = v
	}
	m.mu.RUnlock()

	var proj InboxProjection
	for _, sig := range signals {
		h := snapshotHandling[sig.SessionID]
		entry := classifyInboxSignal(sig, h, now)
		if entry.NeedsYou {
			proj.NeedsYouCount++
		}
		if entry.Running {
			proj.RunningCount++
		}
		switch entry.Section {
		case InboxSectionInbox:
			proj.Inbox = append(proj.Inbox, entry)
		case InboxSectionWorking:
			proj.Working = append(proj.Working, entry)
		case InboxSectionSnoozed:
			proj.Snoozed = append(proj.Snoozed, entry)
		case InboxSectionArchived:
			proj.Archived = append(proj.Archived, entry)
		}
	}

	sortEntries := func(list []InboxEntry) {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Priority != list[j].Priority {
				return list[i].Priority < list[j].Priority
			}
			if !list[i].LastActivityAt.Equal(list[j].LastActivityAt) {
				return list[i].LastActivityAt.After(list[j].LastActivityAt)
			}
			return list[i].SessionID < list[j].SessionID
		})
	}
	sortEntries(proj.Inbox)
	sortEntries(proj.Working)
	sortEntries(proj.Snoozed)
	sortEntries(proj.Archived)
	return proj
}

func classifyInboxSignal(sig InboxSignal, h InboxHandling, now time.Time) InboxEntry {
	entry := InboxEntry{
		SessionID:      sig.SessionID,
		Title:          sig.Title,
		ModeID:         sig.ModeID,
		Waiting:        sig.WaitingForUser,
		Running:        sig.Running,
		Summary:        sig.Summary,
		LastActivityAt: sig.LastActivityAt,
	}

	// Waiting for user ALWAYS surfaces in Inbox regardless of snooze or prior MarkDone.
	if sig.WaitingForUser {
		entry.Section = InboxSectionInbox
		entry.Priority = InboxPriorityWaiting
		entry.NeedsYou = true
		return entry
	}

	// Active snooze suppresses non-waiting items until SnoozedUntil expires.
	if !h.SnoozedUntil.IsZero() && now.Before(h.SnoozedUntil) {
		entry.Section = InboxSectionSnoozed
		entry.Priority = InboxPriorityRest
		entry.SnoozedUntil = h.SnoozedUntil
		return entry
	}

	if sig.Running {
		entry.Section = InboxSectionWorking
		entry.Priority = InboxPriorityRunning
		return entry
	}

	// Anti-jitter hold: scheduled automation firing again within 10 minutes stays in Working.
	if !sig.NextScheduledRunAt.IsZero() && sig.NextScheduledRunAt.After(now) && sig.NextScheduledRunAt.Sub(now) <= AutoRunHoldWindow {
		entry.Section = InboxSectionWorking
		entry.Priority = InboxPriorityRunning
		return entry
	}

	// Silent completion ("Nothing to report") never pops back into Needs You.
	unhandledUnread := sig.HasUnreadResult && !sig.SilentCompletion && (h.HandledAt.IsZero() || sig.LastActivityAt.After(h.HandledAt))
	if unhandledUnread {
		entry.Section = InboxSectionInbox
		entry.Priority = InboxPriorityUnread
		entry.NeedsYou = true
		return entry
	}

	if sig.Archived || (!h.HandledAt.IsZero() && !sig.Pinned && !sig.LastActivityAt.After(h.HandledAt)) {
		entry.Section = InboxSectionArchived
		entry.Priority = InboxPriorityRest
		return entry
	}

	entry.Section = InboxSectionArchived
	entry.Priority = InboxPriorityRest
	return entry
}
