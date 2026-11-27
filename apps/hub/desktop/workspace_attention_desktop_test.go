// INPUT: Real committed replies, focused/background and headless transcript rendering.
// OUTPUT: Only a shown reply clears across windows and persists through the application's batched writer.
// POS: [L7 Hub UI testing] Uses real SQLite and MyGo layout without launching a window or model.
//go:build desktop

package hubdesktop

import (
	"context"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestSidebarPendingReadErrorKeepsOnlyTheSameAttempt(t *testing.T) {
	state := workspaceAttentionState{sessions: map[string]navigationAttentionEntry{
		"live":     {status: hub.Running, attempt: "live-1", approvals: 2},
		"parked":   {status: engine.Waiting, attempt: "parked-1", questions: 1},
		"replaced": {status: hub.Running, attempt: "attempt-1", approvals: 1},
		"resumed":  {status: engine.Waiting, attempt: "waiting-1", questions: 1},
		"answered": {status: hub.Running, attempt: "answer-1", questions: 1},
		"finished": {status: hub.Running, attempt: "old-1", approvals: 1},
	}}
	state.acceptNavigationAttention(map[string]navigationAttentionEntry{
		"live":     {status: hub.Running, attempt: "live-1", pendingReadFailed: true},
		"parked":   {status: engine.Waiting, attempt: "parked-1", pendingReadFailed: true},
		"replaced": {status: hub.Running, attempt: "attempt-2", pendingReadFailed: true},
		"resumed":  {status: hub.Running, attempt: "waiting-1", pendingReadFailed: true},
		"answered": {status: hub.Running, attempt: "answer-1"},
		"finished": {status: engine.Succeeded},
		"new":      {status: hub.Running, attempt: "new-1", pendingReadFailed: true},
	}, nil)
	if state.sessions["live"].approvals != 2 || state.sessions["parked"].questions != 1 {
		t.Fatal("a read failure cleared pending requests for the same attempt", state.sessions)
	}
	for _, id := range []string{"replaced", "resumed", "answered", "finished", "new"} {
		if next := state.sessions[id]; next.approvals != 0 || next.questions != 0 {
			t.Errorf("%s inherited a stale pending request: %+v", id, next)
		}
	}
}

func TestSidebarReplyReadRequiresFocusedConversationAndPersistsAcrossWindows(t *testing.T) {
	service, _ := fixture(t)
	ctx := t.Context()
	baseline, err := service.Conversations.NavigationAttentionBaseline(ctx)
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.Create(ctx, "Visibility test", "")
	if err != nil {
		t.Fatal(err)
	}
	claim, err := service.Store.BeginTurn(ctx, session.ID, "reply please")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{
		{Kind: engine.SessionStarted, SessionID: "native-visibility"},
		{Kind: engine.Message, ID: "reply", Phase: engine.MessageFinalAnswer, Text: "A visible new reply"},
		{Kind: engine.Completed, SessionID: "native-visibility", Outcome: engine.Succeeded},
	} {
		if err := service.Store.Record(ctx, claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.Store.FinishTurn(ctx, claim.Turn.ID, engine.Succeeded); err != nil {
		t.Fatal(err)
	}
	query := hub.NavigationAttentionQuery{Sessions: []string{session.ID}, After: baseline}
	snapshot, err := service.Conversations.NavigationAttention(ctx, query)
	if err != nil || len(snapshot.Sessions) != 1 || snapshot.Sessions[0].Reply == 0 {
		t.Fatalf("missing new reply: %+v, %v", snapshot, err)
	}
	reads := &navigationAttentionReads{baseline: baseline}
	page, other := NewNativePage(service), NewNativePage(service)
	page.ctx, other.ctx = ctx, ctx
	page.attention.reads, other.attention.reads = reads, reads
	page.attention.sessions, _ = readNavigationAttention(ctx, service, snapshot)
	other.attention.sessions = page.attention.sessions

	tester := ui.NewTester(workspaceStaticView(page), 1240, 850)
	page.selectSession(session.ID)
	page.acknowledgeNavigationAttention(true)
	if !other.sessionAttention(session).Unread {
		t.Fatal("selecting a conversation cleared a reply before rendering")
	}
	waitNativePage(t, tester, page, func() bool { return tester.HasText("A visible new reply") })
	page.acknowledgeNavigationAttention(false)
	if !other.sessionAttention(session).Unread {
		t.Fatal("an inactive window acknowledged a reply")
	}
	page.trace.active = true
	tester.Frame()
	page.acknowledgeNavigationAttention(true)
	if !other.sessionAttention(session).Unread {
		t.Fatal("the execution trace acknowledged a reply")
	}
	page.trace.active = false
	tester.Frame()
	page.acknowledgeNavigationAttention(true)
	page.acknowledgeNavigationAttention(true)
	if other.sessionAttention(session).Unread || len(reads.pending) != 1 {
		t.Fatal("the visible reply did not clear once for both windows", reads.pending)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := reads.flush(cancelled, service.Conversations); err == nil || len(reads.pending) != 1 {
		t.Fatal("a failed write discarded its pending receipt", err, reads.pending)
	}
	if more, err := reads.flush(ctx, service.Conversations); err != nil || more || len(reads.pending) != 0 {
		t.Fatal("a retry did not persist the queued receipt", more, err)
	}
	fresh, err := service.Conversations.NavigationAttention(ctx, query)
	if err != nil || len(fresh.Sessions) != 1 || fresh.Sessions[0].Reply != 0 {
		t.Fatalf("a fresh read reported a viewed reply: %+v, %v", fresh, err)
	}
}
