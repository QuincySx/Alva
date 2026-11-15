// INPUT: Real temporary private SQLite with synthetic ordered keys, a hand-written legacy credential row and test records.
// OUTPUT: Ordered-key round trip, legacy single-key forward read, hint derivation and last-test record save/load/revision/cascade regressions.
// POS: [L7 SQLite adapter] Durable multi-key and catalog-test facts without real accounts or network.
package sqlite

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func keysFixture(keys ...string) hub.ConnectionUpdate {
	u := connectionFixture()
	u.APIKey = ""
	u.ReplaceKeys = true
	for _, key := range keys {
		u.Keys = append(u.Keys, hub.ConnectionKeyEdit{Keep: -1, Value: key})
	}
	return u
}

func TestConnectionOrderedKeysRoundTripAndReorder(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "private")
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	created, err := s.SaveConnection(ctx, keysFixture("sk-aaaaaaaaaaaa-0001", "sk-bbbbbbbbbbbb-0002", "sk-cccccccccccc-0003"))
	if err != nil {
		t.Fatal(err)
	}
	edit := connectionUpdate(created)
	edit.ReplaceKeys = true
	edit.Keys = []hub.ConnectionKeyEdit{{Keep: 2}, {Keep: 0}, {Keep: -1, Value: "sk-dddddddddddd-0004"}}
	edited, err := s.SaveConnection(ctx, edit)
	if err != nil || fmt.Sprint(edited.KeyHints) != "[0003 0001 0004]" {
		t.Fatalf("%+v %v", edited, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	secret, err := s.ConnectionSecrets(ctx, edited.ID, edited.Revision)
	if err != nil || fmt.Sprint(secret.APIKeys) != "[sk-cccccccccccc-0003 sk-aaaaaaaaaaaa-0001 sk-dddddddddddd-0004]" || secret.APIKey != "sk-cccccccccccc-0003" {
		t.Fatalf("order lost across reopen: %v %v", secret.APIKeys, err)
	}
	listed, err := s.Connections(ctx)
	if err != nil || len(listed) != 1 || fmt.Sprint(listed[0].KeyHints) != "[0003 0001 0004]" {
		t.Fatalf("%+v %v", listed, err)
	}
	var stored string
	if err = s.db.QueryRowContext(ctx, `SELECT data FROM hub_connections WHERE id=?`, edited.ID).Scan(&stored); err != nil || strings.Contains(stored, "aaaaaaaaaaaa") {
		t.Fatalf("key material in ordinary metadata: %v", err)
	}
	var row string
	if err = s.db.QueryRowContext(ctx, `SELECT data FROM hub_connection_credentials WHERE connection=?`, edited.ID).Scan(&row); err != nil || !strings.Contains(row, `"api_keys"`) || strings.Contains(row, `"api_key"`) {
		t.Fatalf("write-back is not the ordered shape only: %s %v", row, err)
	}
	// An edit that keeps an index no longer present is refused and changes nothing.
	bad := connectionUpdate(edited)
	bad.ReplaceKeys, bad.Keys = true, []hub.ConnectionKeyEdit{{Keep: 3}}
	if _, err = s.SaveConnection(ctx, bad); err == nil {
		t.Fatal("kept index out of range accepted")
	}
}

func TestLegacySingleAPIKeyRowReadsAsOneKeyAndRewritesOrdered(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	created, err := s.SaveConnection(ctx, connectionFixture())
	if err != nil {
		t.Fatal(err)
	}
	legacy := `{"api_key":"sk-legacy-aaaaaaaa-7777","headers":{"X-Fixture":"synthetic-private-header"}}`
	if _, err = s.db.ExecContext(ctx, `UPDATE hub_connection_credentials SET data=? WHERE connection=?`, legacy, created.ID); err != nil {
		t.Fatal(err)
	}
	secret, err := s.ConnectionSecrets(ctx, created.ID, created.Revision)
	if err != nil || fmt.Sprint(secret.Keys()) != "[sk-legacy-aaaaaaaa-7777]" || secret.APIKey != "sk-legacy-aaaaaaaa-7777" {
		t.Fatalf("legacy row: %v %v", secret.Keys(), err)
	}
	listed, err := s.Connections(ctx)
	if err != nil || fmt.Sprint(listed[0].KeyHints) != "[7777]" {
		t.Fatalf("legacy hints must come from the private key: %+v %v", listed, err)
	}
	renamed := connectionUpdate(created)
	renamed.Name = "Renamed"
	saved, err := s.SaveConnection(ctx, renamed)
	if err != nil || fmt.Sprint(saved.KeyHints) != "[7777]" {
		t.Fatalf("%+v %v", saved, err)
	}
	var row string
	if err = s.db.QueryRowContext(ctx, `SELECT data FROM hub_connection_credentials WHERE connection=?`, created.ID).Scan(&row); err != nil || !strings.Contains(row, `"api_keys":["sk-legacy-aaaaaaaa-7777"]`) || strings.Contains(row, `"api_key"`) {
		t.Fatalf("rewrite did not use the ordered shape: %s %v", row, err)
	}
}

func TestConnectionTestRecordSaveLoadRevisionAndDeleteCascade(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "private")
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	created, err := s.SaveConnection(ctx, connectionFixture())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := s.LoadConnectionTest(ctx, created.ID); err != nil || ok {
		t.Fatalf("record before any test: %v %v", ok, err)
	}
	test := hub.ConnectionTest{Scope: "model_catalog_access", ModelCount: 3, At: 1700000000, Keys: []hub.ConnectionKeyTest{{Hint: "0001", OK: true, LatencyMS: 12}, {Hint: "0002", Problem: "model catalog request failed (HTTP 429)", LatencyMS: 5}}}
	if err = s.SaveConnectionTest(ctx, created.ID, created.Revision, test); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveConnectionTest(ctx, created.ID, created.Revision+1, test); err == nil {
		t.Fatal("record for a revision the connection is not at was accepted")
	}
	if err = s.SaveConnectionTest(ctx, "connection-missing", 1, test); err == nil {
		t.Fatal("record for an unknown connection was accepted")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	got, revision, ok, err := s.LoadConnectionTest(ctx, created.ID)
	if err != nil || !ok || revision != created.Revision || fmt.Sprint(got) != fmt.Sprint(test) {
		t.Fatalf("round trip: %+v %d %v %v", got, revision, ok, err)
	}
	// Editing the connection keeps the old record bound to its old revision.
	edit := connectionUpdate(created)
	edit.Name = "Edited"
	edited, err := s.SaveConnection(ctx, edit)
	if err != nil {
		t.Fatal(err)
	}
	if _, revision, ok, _ = s.LoadConnectionTest(ctx, created.ID); !ok || revision == edited.Revision {
		t.Fatalf("stale record must stay bound to revision %d, got %d %v", created.Revision, revision, ok)
	}
	if err = s.DeleteConnection(ctx, edited.ID, edited.Revision); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM hub_connection_tests`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleting the connection left %d test records: %v", count, err)
	}
	if _, _, ok, _ = s.LoadConnectionTest(ctx, created.ID); ok {
		t.Fatal("record survived connection deletion")
	}
}
