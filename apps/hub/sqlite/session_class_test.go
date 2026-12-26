package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestSessionClassificationBackfillWorktreePromotionAndFailClosedOwnership(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "product")

	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}

	ordinary, err := s.CreateSession(ctx, "ordinary chat", t.TempDir(), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	lead, err := s.CreateSession(ctx, "team lead", t.TempDir(), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "worker-1", target("a"))
	if err != nil {
		t.Fatal(err)
	}
	prof := companionProfile(t, s, "bot-class")
	comp, err := s.OpenCompanionConversation(ctx, prof.OwnerID, prof.ID, "", 0, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	repo := developerRepositoryFixture(t, s)
	scope := hub.WorktreeScope{RepositoryID: repo.ID, Path: repo.Path}
	tab := draftConversationTab("class-tab", "worktree chat", developerTime)
	tabs, err := s.SaveConversationTabs(ctx, hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{tab}, ActiveTabID: tab.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.SaveComposerDraft(ctx, hub.ComposerDraft{Scope: hub.ComposerDraftScope{Kind: "home", ID: tab.DraftID}, Text: "hello"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := s.AdmitConversationTab(ctx, draft, "worktree session", scope, tab.ID, tabs.Revision, target("alva"))
	if err != nil {
		t.Fatal(err)
	}

	// Verify live column values immediately after creation/admission.
	assertClass := func(store *Store, id, wantKind, wantOwner, wantScope string) {
		t.Helper()
		var kind, owner, nav string
		if err := store.db.QueryRowContext(ctx, `SELECT session_kind, owner_module, navigation_scope FROM hub_sessions WHERE id=?`, id).Scan(&kind, &owner, &nav); err != nil {
			t.Fatalf("query class for %s: %v", id, err)
		}
		if kind != wantKind || owner != wantOwner || nav != wantScope {
			t.Fatalf("session %s class = (%q,%q,%q), want (%q,%q,%q)", id, kind, owner, nav, wantKind, wantOwner, wantScope)
		}
	}
	assertClass(s, ordinary.ID, "chat", "core", "ordinary")
	assertClass(s, admitted.Session.ID, "chat", "core", "workspace")
	assertClass(s, worker.SessionID, "worker", "team", "managed")
	assertClass(s, comp.SessionID, "companion", "companions", "managed")

	// Simulate a legacy pre-classification database by resetting all columns to defaults,
	// closing, and reopening so sessionClassificationSchema backfills them while keeping user_version=13.
	if _, err = s.db.ExecContext(ctx, `UPDATE hub_sessions SET session_kind='chat', owner_module='core', navigation_scope='ordinary'`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var userVersion int
	if err = s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&userVersion); err != nil {
		t.Fatal(err)
	}
	if userVersion != 13 {
		t.Fatalf("PRAGMA user_version = %d, want 13", userVersion)
	}
	assertClass(s, ordinary.ID, "chat", "core", "ordinary")
	assertClass(s, admitted.Session.ID, "chat", "core", "workspace")
	assertClass(s, worker.SessionID, "worker", "team", "managed")
	assertClass(s, comp.SessionID, "companion", "companions", "managed")

	// Fail-closed ownership check for unknown external module rows.
	extSession, err := s.CreateSession(ctx, "external module session", t.TempDir(), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE hub_sessions SET owner_module='plugin_external', navigation_scope='managed' WHERE id=?`, extSession.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.RenameSession(ctx, extSession.ID, "renamed"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("RenameSession on external owner_module = %v, want ErrNotFound", err)
	}
	if err = s.PinSession(ctx, extSession.ID, true); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("PinSession on external owner_module = %v, want ErrNotFound", err)
	}
	if err = s.DeleteSession(ctx, extSession.ID); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("DeleteSession on external owner_module = %v, want ErrNotFound", err)
	}
	if _, err = s.BeginTurn(ctx, extSession.ID, "bypass"); err == nil {
		t.Fatal("BeginTurn admitted a session owned by an external module")
	}
}

func TestSessionNavigationAndListingWorkWithoutOptionalFeatureTables(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStore(t)

	ordinary, err := s.CreateSession(ctx, "standalone chat", t.TempDir(), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.PinSession(ctx, ordinary.ID, true); err != nil {
		t.Fatal(err)
	}
	repo := developerRepositoryFixture(t, s)
	scope := hub.WorktreeScope{RepositoryID: repo.ID, Path: repo.Path}
	tab := draftConversationTab("drop-tab", "worktree tab", developerTime)
	tabs, err := s.SaveConversationTabs(ctx, hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{tab}, ActiveTabID: tab.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.SaveComposerDraft(ctx, hub.ComposerDraft{Scope: hub.ComposerDraftScope{Kind: "home", ID: tab.DraftID}, Text: "hello"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := s.AdmitConversationTab(ctx, draft, "worktree chat", scope, tab.ID, tabs.Revision, target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	lead, err := s.CreateSession(ctx, "lead", t.TempDir(), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "worker", target("a"))
	if err != nil {
		t.Fatal(err)
	}
	prof := companionProfile(t, s, "bot-drop")
	comp, err := s.OpenCompanionConversation(ctx, prof.OwnerID, prof.ID, "", 0, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Drop optional feature tables completely; core session listing, navigation,
	// pinning, renaming, and worker plain-turn refusal must keep working!
	for _, stmt := range []string{
		`PRAGMA foreign_keys=OFF`,
		`DROP TABLE hub_worker_tasks`,
		`DROP TABLE hub_workers`,
		`DROP TABLE hub_companion_conversations`,
		`DROP TABLE hub_conversation_tab_sets`,
		`PRAGMA foreign_keys=ON`,
	} {
		if _, err = s.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	allOrdinary, err := s.PageSessions(ctx, "", hub.SessionCursor{}, 32)
	if err != nil {
		t.Fatalf("PageSessions after dropping optional tables: %v", err)
	}
	if len(allOrdinary.Sessions) != 3 {
		t.Fatalf("PageSessions count = %d, want 3 (ordinary + lead + worktree; excluding worker & companion): %+v", len(allOrdinary.Sessions), allOrdinary.Sessions)
	}
	for _, item := range allOrdinary.Sessions {
		if item.ID == worker.SessionID || item.ID == comp.SessionID {
			t.Fatalf("managed session leaked into PageSessions: %s", item.ID)
		}
	}

	navPage, err := s.PageOrdinarySessions(ctx, "", hub.SessionCursor{}, 32)
	if err != nil {
		t.Fatalf("PageOrdinarySessions after dropping optional tables: %v", err)
	}
	if len(navPage.Sessions) != 2 {
		t.Fatalf("PageOrdinarySessions count = %d, want 2 (excluding worktree tab %s): %+v", len(navPage.Sessions), admitted.Session.ID, navPage.Sessions)
	}
	for _, item := range navPage.Sessions {
		if item.ID == admitted.Session.ID || item.ID == worker.SessionID || item.ID == comp.SessionID {
			t.Fatalf("non-ordinary session leaked into PageOrdinarySessions: %s", item.ID)
		}
	}

	pinned, err := s.PinnedSessions(ctx)
	if err != nil || len(pinned) != 1 || pinned[0].ID != ordinary.ID {
		t.Fatalf("PinnedSessions after drop: %+v err=%v", pinned, err)
	}
	pinnedOrd, err := s.PinnedOrdinarySessions(ctx)
	if err != nil || len(pinnedOrd) != 1 || pinnedOrd[0].ID != ordinary.ID {
		t.Fatalf("PinnedOrdinarySessions after drop: %+v err=%v", pinnedOrd, err)
	}

	if err = s.RenameSession(ctx, ordinary.ID, "renamed without optional tables"); err != nil {
		t.Fatalf("RenameSession after drop: %v", err)
	}
	if _, err = s.BeginTurn(ctx, worker.SessionID, "bypass worker"); err == nil {
		t.Fatal("BeginTurn admitted worker session after dropping hub_workers")
	}
}
