// INPUT: Real private product SQLite and the shared hub last-session bound
// OUTPUT: Fresh empty location, replace, durable reopen, bound rejection and new-session status regressions
// POS: [L7 SQLite adapter test] Proves the view location persists alone and a new session has no outcome yet
package sqlite

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestLastSessionLocationIsDurableAndBounded(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	store, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.LastSession(ctx); err != nil || got != "" {
		t.Fatalf("fresh location must be empty: %q %v", got, err)
	}
	session, err := store.CreateSession(ctx, "Fresh", filepath.Join(t.TempDir(), "w"), hub.Target{EngineID: "alva", ModelID: "m", ProviderID: "p", AccountSource: "a", BillingRoute: "b"})
	if err != nil {
		t.Fatal(err)
	}
	// G2-12: a session no Turn has run in has no outcome yet.
	if session.Status != hub.NotStarted {
		t.Fatalf("new session claimed an outcome: %q", session.Status)
	}
	for _, id := range []string{"hub-a", session.ID, ""} {
		if err = store.SetLastSession(ctx, id); err != nil {
			t.Fatal(err)
		}
		if got, err := store.LastSession(ctx); err != nil || got != id {
			t.Fatalf("location not replaced: %q %v", got, err)
		}
	}
	for _, invalid := range []string{strings.Repeat("x", 257), "a\nb", "a\x00"} {
		if err = store.SetLastSession(ctx, invalid); err == nil {
			t.Fatalf("stored an unbounded location %q", invalid)
		}
	}
	if err = store.SetLastSession(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if got, err := store.LastSession(ctx); err != nil || got != session.ID {
		t.Fatalf("reopen lost the location: %q %v", got, err)
	}
	detail, err := store.Detail(ctx, session.ID)
	if err != nil || detail.Session.Status != hub.NotStarted {
		t.Fatalf("reopen changed the fresh session's status: %+v %v", detail.Session, err)
	}
}
