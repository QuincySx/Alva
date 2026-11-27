// INPUT: Real SQLite history, version switching, and saved worktree tab metadata.
// OUTPUT: Regression coverage for fast replies, visible versions and open-tab summaries.
// POS: [L7 SQLite tests] Records deterministic product facts without running an engine.
package sqlite

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestNavigationAttentionUsesCommittedReplyAndVisibleVersion(t *testing.T) {
	store := newStore(t)
	ctx := t.Context()
	session, turns := threeTurns(t, store)
	baseline, err := store.NavigationAttentionBaseline(ctx)
	if err != nil {
		t.Fatal(err)
	}
	query := hub.NavigationAttentionQuery{After: baseline, Sessions: []string{session.ID}}
	read := func() hub.NavigationSessionActivity {
		t.Helper()
		snapshot, err := store.NavigationAttention(ctx, query)
		if err != nil || len(snapshot.Sessions) != 1 {
			t.Fatalf("session activity = %+v, %v", snapshot, err)
		}
		return snapshot.Sessions[0]
	}
	if activity := read(); activity.Reply != 0 || activity.Status != engine.Succeeded {
		t.Fatal("startup history counted as unread", activity)
	}
	turnReply(t, store, session.ID, hub.ComposerTurnInput{Prompt: "regenerate", Line: &hub.LineFork{TurnID: turns[2].Turn.ID}}, "native-edit", "new reply")
	activity := read() // the whole turn finished between observations
	if activity.Reply <= baseline || activity.Status != engine.Succeeded {
		t.Fatal("committed reply was missed", activity)
	}
	lines, err := store.Lines(ctx, session.ID)
	if err != nil || len(lines) != 2 {
		t.Fatal(lines, err)
	}
	if err = store.SelectLine(ctx, session.ID, lines[0].ID); err != nil {
		t.Fatal(err)
	}
	if hidden := read(); hidden.Reply != 0 {
		t.Fatal("a hidden version still counted as unread", hidden)
	}
	claim, err := store.BeginTurn(ctx, session.ID, "commentary and a partial stream")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range []engine.Event{
		{Kind: engine.Message, ID: "commentary", Phase: engine.MessageCommentary, Text: "Working on it"},
		{Kind: engine.MessageDelta, ID: "draft", Text: "Partial stream"},
	} {
		if err := store.Record(ctx, claim.Attempt.ID, event, false); err != nil {
			t.Fatal(err)
		}
	}
	if working := read(); working.Reply != 0 || working.Status != hub.Running || working.AttemptID != claim.Attempt.ID {
		t.Fatal("working text counted as a committed reply", working)
	}
}

func TestNavigationAttentionSummarizesOnlyOpenWorktreeTabs(t *testing.T) {
	store := newStore(t)
	ctx := t.Context()
	repo := developerRepositoryFixture(t, store)
	scope := hub.WorktreeScope{RepositoryID: repo.ID, Path: repo.Path}
	active := draftConversationTab("pending-session", "New worktree session", developerTime)
	other := draftConversationTab("pending-draft", "Unsent draft", developerTime)
	tabs, err := store.SaveConversationTabs(ctx, hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{active, other}, ActiveTabID: active.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := store.SaveComposerDraft(ctx, hub.ComposerDraft{Scope: hub.ComposerDraftScope{Kind: "home", ID: active.DraftID}, Text: "first input"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := store.AdmitConversationTab(ctx, draft, "Worktree session", scope, active.ID, tabs.Revision, target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	turnReply(t, store, admitted.Session.ID, hub.ComposerTurnInput{Prompt: "work"}, "native-worktree", "worktree reply")
	query := hub.NavigationAttentionQuery{Scopes: []hub.WorktreeScope{scope, scope}}
	snapshot, err := store.NavigationAttention(ctx, query)
	if err != nil || len(snapshot.Worktrees) != 1 || snapshot.Worktrees[0].Tabs != 2 || len(snapshot.Sessions) != 1 || snapshot.Sessions[0].ID != admitted.Session.ID || snapshot.Sessions[0].Reply == 0 {
		t.Fatal("worktree read lost its draft count or actual reply", snapshot, err)
	}
	tabs = admitted.Tabs
	tabs.Tabs[0].Archived, tabs.ActiveTabID = true, other.ID
	if _, err = store.SaveConversationTabs(ctx, tabs, tabs.Revision); err != nil {
		t.Fatal(err)
	}
	snapshot, err = store.NavigationAttention(ctx, query)
	if err != nil || len(snapshot.Worktrees) != 1 || snapshot.Worktrees[0].Tabs != 1 || len(snapshot.Sessions) != 0 {
		t.Fatal("archive should remove only the view membership", snapshot, err)
	}
}
