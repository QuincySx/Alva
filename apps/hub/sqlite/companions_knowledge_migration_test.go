package sqlite

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestCompanionKnowledgeMigrationV12ToV13PreservesExistingGroups(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "product")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	p := companionProfile(t, s, "Architect")
	g, err := s.SaveCompanionGroup(ctx, hub.CompanionGroup{
		OwnerID:    p.OwnerID,
		Name:       "Legacy V12 Group",
		Members:    []string{p.ID},
		ReplyMode:  "all",
		ReplyLimit: 1,
		Workspace:  t.TempDir(),
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an existing v12 database (before hub_companion_group_knowledge existed).
	for _, q := range []string{
		`DROP TABLE hub_companion_group_knowledge`,
		`DROP INDEX hub_companion_groups_owner_id`,
		`PRAGMA user_version=12`,
	} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			t.Fatalf("downgrade to v12 (%s): %v", q, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify clean v12 -> v13 migration preserves existing group and activates v13 schema.
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatalf("Open v12->v13: %v", err)
	}
	defer s.Close()

	var version int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 13 {
		t.Fatalf("expected user_version=13, got %d err=%v", version, err)
	}
	gotGroup, err := s.CompanionGroup(ctx, g.OwnerID, g.ID)
	if err != nil || gotGroup.Name != "Legacy V12 Group" {
		t.Fatalf("existing group lost or altered across v12->v13: %+v err=%v", gotGroup, err)
	}
	item, err := s.SaveCompanionKnowledge(ctx, hub.CompanionGroupKnowledgeItem{
		OwnerID: g.OwnerID,
		GroupID: g.ID,
		Status:  hub.CompanionKnowledgeConfirmed,
		Title:   "Post-migration note",
		Content: "Migrated cleanly.",
		Source: hub.CompanionGroupKnowledgeSource{
			Kind:   hub.CompanionKnowledgeSourceNote,
			SHA256: testSHA("Migrated cleanly."),
			Bytes:  17,
		},
	}, gotGroup.Revision, 0)
	if err != nil || item.Revision != 1 {
		t.Fatalf("SaveCompanionKnowledge after v12->v13 migration failed: %+v err=%v", item, err)
	}
}
