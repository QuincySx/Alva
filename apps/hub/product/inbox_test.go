package product

import (
	"testing"
	"time"
)

func TestInboxStateMachinePriorityAndAntiJitter(t *testing.T) {
	sm := NewInboxStateMachine()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	// Mark s-done handled at 11:55; activity at 11:50 stays archived ("read != done" respected).
	sm.MarkDone("s-done", now.Add(-5*time.Minute))
	// Snooze s-snoozed until 12:30.
	sm.Snooze("s-snoozed", now.Add(30*time.Minute))

	proj := sm.Project([]InboxSignal{
		{SessionID: "s-unread", Title: "Finished review", HasUnreadResult: true, LastActivityAt: now.Add(-2 * time.Minute)},
		{SessionID: "s-wait", Title: "Approve shell", WaitingForUser: true, LastActivityAt: now.Add(-10 * time.Minute)},
		{SessionID: "s-run", Title: "Building", Running: true, LastActivityAt: now.Add(-1 * time.Minute)},
		{SessionID: "s-hold", Title: "Soon cron", NextScheduledRunAt: now.Add(5 * time.Minute), LastActivityAt: now.Add(-3 * time.Minute)},
		{SessionID: "s-silent", Title: "Quiet cron", HasUnreadResult: true, SilentCompletion: true, LastActivityAt: now},
		{SessionID: "s-done", Title: "Handled", HasUnreadResult: true, LastActivityAt: now.Add(-10 * time.Minute)},
		{SessionID: "s-snoozed", Title: "Deferred", HasUnreadResult: true, LastActivityAt: now.Add(-1 * time.Minute)},
	}, now)

	if proj.NeedsYouCount != 2 {
		t.Fatalf("expected 2 needs-you items (waiting + unread), got %d", proj.NeedsYouCount)
	}
	if len(proj.Inbox) != 2 || proj.Inbox[0].SessionID != "s-wait" || proj.Inbox[1].SessionID != "s-unread" {
		t.Fatalf("expected waiting ahead of unread in inbox, got %+v", proj.Inbox)
	}
	if len(proj.Working) != 2 {
		t.Fatalf("expected running + upcoming-cron hold in working, got %+v", proj.Working)
	}
	if len(proj.Snoozed) != 1 || proj.Snoozed[0].SessionID != "s-snoozed" {
		t.Fatalf("expected s-snoozed in snoozed, got %+v", proj.Snoozed)
	}
	if len(proj.Archived) != 2 {
		t.Fatalf("expected s-done + s-silent in archived, got %+v", proj.Archived)
	}

	// Waiting ALWAYS overrides snooze.
	proj2 := sm.Project([]InboxSignal{
		{SessionID: "s-snoozed", Title: "Deferred", WaitingForUser: true, LastActivityAt: now},
	}, now)
	if proj2.NeedsYouCount != 1 || len(proj2.Inbox) != 1 {
		t.Fatalf("waiting item must override snooze: %+v", proj2)
	}
}
