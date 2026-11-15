// INPUT: Temporary selected SQLite, loopback catalog fixtures answering per API key and synthetic ordered keys.
// OUTPUT: Per-key catalog test results with latency, persistence only for the unchanged saved connection, stale-revision visibility, reopen/delete behavior and multi-key route resolution.
// POS: [L7 product testing] No real accounts or generation; every network action is explicitly invoked.
package product

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	productsqlite "github.com/QuincySx/Alva/apps/hub/sqlite"
)

// keyCatalog accepts only the keys in ok (200 with one model) and answers 429 to the rest.
func keyCatalog(t *testing.T, ok ...string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		seen = append(seen, key)
		mu.Unlock()
		for _, accepted := range ok {
			if key == accepted {
				_, _ = w.Write([]byte(`{"data":[{"id":"exact-model"}]}`))
				return
			}
		}
		http.Error(w, "synthetic limit "+key, 429)
	}))
	t.Cleanup(server.Close)
	return server, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), seen...) }
}

func keyedDraft(address string, keys ...string) hub.ConnectionUpdate {
	u := catalogDraft("openai_chat", address)
	u.APIKey, u.ReplaceHeaders, u.Headers = "", false, nil
	u.Enabled = true
	u.Models = []hub.ConnectionModel{{ID: "exact-model", Enabled: true}}
	u.ReplaceKeys = true
	for _, key := range keys {
		u.Keys = append(u.Keys, hub.ConnectionKeyEdit{Keep: -1, Value: key})
	}
	return u
}

func savedUnchanged(c hub.ModelConnection, keep int) hub.ConnectionUpdate {
	u := hub.ConnectionUpdate{ID: c.ID, ExpectedRevision: c.Revision, Name: c.Name, Protocol: c.Protocol, Endpoint: c.Endpoint, CatalogURL: c.CatalogURL, Auth: c.Auth, Enabled: c.Enabled, Models: c.Models}
	if keep > 0 {
		u.ReplaceKeys = true
		for i := 0; i < keep; i++ {
			u.Keys = append(u.Keys, hub.ConnectionKeyEdit{Keep: i})
		}
	}
	return u
}

func TestTestConnectionReportsEveryKeyAndPersistsOnlyTheUnchangedSavedConnection(t *testing.T) {
	ctx := t.Context()
	server, seen := keyCatalog(t, "sk-good-aaaaaaaaa-0002")
	dir := filepath.Join(t.TempDir(), "keys")
	db, err := productsqlite.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewConnectionsService(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// A new draft is tested per key but never persisted.
	draft := keyedDraft(server.URL, "sk-bad-bbbbbbbbbb-0001", "sk-good-aaaaaaaaa-0002")
	result, err := service.TestConnection(ctx, draft)
	if err != nil || len(result.Keys) != 2 || result.At == 0 || result.ModelCount != 1 {
		t.Fatalf("draft test: %+v %v", result, err)
	}
	if result.Keys[0].OK || result.Keys[0].Hint != "0001" || result.Keys[0].Problem == "" || !result.Keys[1].OK || result.Keys[1].Hint != "0002" || result.Keys[1].Problem != "" {
		t.Fatalf("per-key results: %+v", result.Keys)
	}
	for _, k := range result.Keys {
		if k.LatencyMS < 0 || strings.Contains(k.Problem, "sk-") || strings.Contains(k.Problem, server.URL) || strings.Contains(k.Problem, "synthetic limit") {
			t.Fatalf("problem text is not sanitized: %+v", k)
		}
	}
	if strings.Join(seen(), ",") != "sk-bad-bbbbbbbbbb-0001,sk-good-aaaaaaaaa-0002" {
		t.Fatalf("keys must be probed once each in order: %v", seen())
	}
	saved, err := service.Save(ctx, draft)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := service.LastTest(saved.ID); ok {
		t.Fatal("a draft test was persisted for a connection that did not exist")
	}
	// The unchanged saved connection persists the result against its revision.
	if result, err = service.TestConnection(ctx, savedUnchanged(saved, 0)); err != nil || len(result.Keys) != 2 {
		t.Fatalf("%+v %v", result, err)
	}
	last, revision, ok := service.LastTest(saved.ID)
	if !ok || revision != saved.Revision || len(last.Keys) != 2 || last.At != result.At {
		t.Fatalf("last test: %+v %d %v", last, revision, ok)
	}
	// A key-preserving explicit list is still "unchanged"; a changed key list is not persisted.
	if _, err = service.TestConnection(ctx, savedUnchanged(saved, 2)); err != nil {
		t.Fatal(err)
	}
	changed := savedUnchanged(saved, 0)
	changed.ReplaceKeys = true
	changed.Keys = []hub.ConnectionKeyEdit{{Keep: 1}}
	one, err := service.TestConnection(ctx, changed)
	if err != nil || len(one.Keys) != 1 || one.Keys[0].Hint != "0002" {
		t.Fatalf("%+v %v", one, err)
	}
	if last, _, _ = service.LastTest(saved.ID); len(last.Keys) != 2 {
		t.Fatalf("a changed-credential test overwrote the saved record: %+v", last)
	}
	typed := savedUnchanged(saved, 0)
	typed.APIKey = "sk-good-aaaaaaaaa-0002"
	if _, err = service.TestConnection(ctx, typed); err != nil {
		t.Fatal(err)
	}
	if last, _, _ = service.LastTest(saved.ID); len(last.Keys) != 2 {
		t.Fatal("an edited-key test overwrote the saved record")
	}
	// Editing the connection leaves the record bound to the old revision: stale.
	renamed := savedUnchanged(saved, 0)
	renamed.Name = "Renamed"
	edited, err := service.Save(ctx, renamed)
	if err != nil {
		t.Fatal(err)
	}
	if _, revision, ok = service.LastTest(saved.ID); !ok || revision == edited.Revision || revision != saved.Revision {
		t.Fatalf("stale record must keep the old revision: %d (connection now %d) %v", revision, edited.Revision, ok)
	}
	// It survives a reopen unchanged, and is gone after the connection is deleted.
	if err = service.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = productsqlite.Open(ctx, dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if service, err = NewConnectionsService(ctx, db); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = service.Close(context.Background()) }()
	if _, revision, ok = service.LastTest(saved.ID); !ok || revision != saved.Revision {
		t.Fatalf("record lost across reopen: %d %v", revision, ok)
	}
	if err = service.Delete(ctx, edited.ID, edited.Revision); err != nil {
		t.Fatal(err)
	}
	if _, _, ok = service.LastTest(saved.ID); ok {
		t.Fatal("record survived deletion")
	}
}

func TestTestConnectionReturnsPerKeyResultsWithTheErrorWhenEveryKeyFails(t *testing.T) {
	server, _ := keyCatalog(t) // accepts nothing
	service := catalogServiceFixture(t)
	result, err := service.TestConnection(t.Context(), keyedDraft(server.URL, "sk-aaaaaaaaaaaa-0001", "sk-bbbbbbbbbbbb-0002"))
	if err == nil || len(result.Keys) != 2 || result.Keys[0].OK || result.Keys[1].OK {
		t.Fatalf("%+v %v", result, err)
	}
}

func TestResolveTargetKeysReturnsRemainingKeysAndResolveTargetStaysSingle(t *testing.T) {
	service := catalogServiceFixture(t)
	draft := keyedDraft("http://127.0.0.1:1", "sk-aaaaaaaaaaaa-0001", "sk-bbbbbbbbbbbb-0002", "sk-cccccccccccc-0003")
	saved, err := service.Save(t.Context(), draft)
	if err != nil {
		t.Fatal(err)
	}
	target := saved.Target(saved.Models[0])
	resolved, err := service.ResolveTargetKeys(t.Context(), target)
	if err != nil || resolved.Config.APIKey != "sk-aaaaaaaaaaaa-0001" || strings.Join(resolved.FallbackKeys, ",") != "sk-bbbbbbbbbbbb-0002,sk-cccccccccccc-0003" {
		t.Fatalf("%+v %v", resolved.FallbackKeys, err)
	}
	_, config, _, err := service.ResolveTarget(t.Context(), target)
	if err != nil || config.APIKey != "sk-aaaaaaaaaaaa-0001" {
		t.Fatalf("single-key route changed: %v", err)
	}
}
