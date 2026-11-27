// INPUT: Real session history, duplicate read receipts and repeated opens of one product database.
// OUTPUT: Verifies first-use history suppression and persistent independent unread/read results.
// POS: [L7 SQLite tests] No external Agent or account is required.
package sqlite

import (
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestNavigationAttentionReceiptsSurviveReopen(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "product")
	open := func() *Store {
		t.Helper()
		s, err := Open(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	store := open()
	defer func() { _ = store.Close() }()
	reopen := func() {
		t.Helper()
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		store = open()
	}
	session, _ := threeTurns(t, store)
	origin, err := store.NavigationAttentionBaseline(ctx)
	if err != nil || origin == 0 {
		t.Fatalf("origin = %d, %v", origin, err)
	}
	unread := func() uint64 {
		t.Helper()
		base, err := store.NavigationAttentionBaseline(ctx)
		if err != nil || base != origin {
			t.Fatalf("baseline = %d, want %d: %v", base, origin, err)
		}
		activity, err := store.NavigationAttention(ctx, hub.NavigationAttentionQuery{Sessions: []string{session.ID}, After: base})
		if err != nil || len(activity.Sessions) != 1 {
			t.Fatalf("activity = %+v, %v", activity, err)
		}
		return activity.Sessions[0].Reply
	}
	if seq := unread(); seq != 0 {
		t.Fatalf("pre-upgrade history shown unread: %d", seq)
	}
	turnReply(t, store, session.ID, hub.ComposerTurnInput{Prompt: "first"}, "native-main", "older unseen reply")
	first := unread()
	turnReply(t, store, session.ID, hub.ComposerTurnInput{Prompt: "second"}, "native-main", "latest reply")
	latest := unread()
	if first <= origin || latest <= first {
		t.Fatalf("missing independent results: origin=%d first=%d latest=%d", origin, first, latest)
	}
	reopen()
	if seq := unread(); seq != latest {
		t.Fatalf("unseen reply after restart = %d, want %d", seq, latest)
	}
	if err := store.MarkNavigationRepliesRead(ctx, []uint64{latest, latest}); err != nil {
		t.Fatal(err)
	}
	reopen()
	if seq := unread(); seq != 0 {
		t.Fatalf("older or read reply resurfaced after restart: %d", seq)
	}
	turnReply(t, store, session.ID, hub.ComposerTurnInput{Prompt: "third"}, "native-main", "follow-up reply")
	if seq := unread(); seq <= latest {
		t.Fatalf("new result missing after acknowledging earlier reply: %d", seq)
	}
}
