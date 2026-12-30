package product

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/session"
)

func knowledgeServiceFixture(t *testing.T, eng engine.Runtime) (*HubService, hub.CompanionProfile, hub.CompanionGroup, string) {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "hub")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	store, err := productstore.Open(ctx, filepath.Join(dir, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := session.Open(ctx, filepath.Join(dir, "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	rt := hub.NewWithWaits(store)
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	if err := rt.Register("stub", eng); err != nil {
		t.Fatal(err)
	}
	target := hub.Target{EngineID: "stub", ModelID: "fixture", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	cs, err := NewCompanionService(store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close(context.Background()) })
	svc, err := NewHubServiceWithDependencies(HubServiceDependencies{
		Store:         store,
		Runtime:       rt,
		Repository:    repo,
		DefaultTarget: target,
		DataDirectory: dir,
		Demo:          true,
		Companions:    cs,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := svc.SaveCompanionProfile(ctx, hub.CompanionProfile{
		OwnerID:          hub.LocalCompanionOwner,
		Name:             "Planner",
		Role:             "System architect",
		Target:           target,
		PermissionPolicy: hub.PermissionAsk,
		Enabled:          true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	g, err := svc.SaveCompanionGroup(ctx, hub.CompanionGroup{
		OwnerID:    hub.LocalCompanionOwner,
		Name:       "Arch Group",
		Members:    []string{p.ID},
		ReplyMode:  "all",
		ReplyLimit: 1,
		Workspace:  ws,
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return svc, p, g, ws
}

func TestCompanionKnowledgeAllTenMethodsLifecycleAndExternalFilePreservation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	stub := &stubEngine{started: make(chan string, 8), outcome: engine.Succeeded, reply: "已核对。"}
	svc, _, g, ws := knowledgeServiceFixture(t, stub)

	// 1. AddKnowledgeNote -> confirmed.
	note, err := svc.Companions.AddKnowledgeNote(ctx, g.OwnerID, g.ID, "架构规范", "禁止在 SDK 中引入产品默认配置。", g.Revision)
	if err != nil || note.Status != hub.CompanionKnowledgeConfirmed || note.ConfirmedAt == 0 {
		t.Fatalf("AddKnowledgeNote failed: %+v err=%v", note, err)
	}

	// 2. PreviewKnowledgeFile + PinKnowledgeFile (and reject stale reviewedSHA256).
	docPath := filepath.Join(ws, "docs", "design.md")
	if err := os.MkdirAll(filepath.Dir(docPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docPath, []byte("# Design\nGroup knowledge is explicit.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	preview, err := svc.Companions.PreviewKnowledgeFile(ctx, g.OwnerID, g.ID, "docs/design.md")
	if err != nil || preview.SHA256 == "" || preview.Path != "docs/design.md" {
		t.Fatalf("PreviewKnowledgeFile failed: %+v err=%v", preview, err)
	}
	if _, err := svc.Companions.PinKnowledgeFile(ctx, g.OwnerID, g.ID, "Design", "docs/design.md", "0000000000000000000000000000000000000000000000000000000000000000", g.Revision); err == nil {
		t.Fatal("expected PinKnowledgeFile to reject mismatched reviewedSHA256")
	}
	pinned, err := svc.Companions.PinKnowledgeFile(ctx, g.OwnerID, g.ID, "Design Doc", "docs/design.md", preview.SHA256, g.Revision)
	if err != nil || pinned.Status != hub.CompanionKnowledgeConfirmed || pinned.Source.SHA256 != preview.SHA256 {
		t.Fatalf("PinKnowledgeFile failed: %+v err=%v", pinned, err)
	}

	// 3. EditKnowledge updates note title/content.
	note, err = svc.Companions.EditKnowledge(ctx, g.OwnerID, g.ID, note.ID, "架构铁律", "SDK 内核保持克制，严禁引入产品默认配置。", g.Revision, note.Revision)
	if err != nil || note.Title != "架构铁律" || note.Revision != 2 {
		t.Fatalf("EditKnowledge failed: %+v err=%v", note, err)
	}

	// 4. Modify file on disk -> RefreshKnowledgeFile with fresh preview re-pins cleanly.
	if err := os.WriteFile(docPath, []byte("# Design v2\nUpdated spec.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	preview2, err := svc.Companions.PreviewKnowledgeFile(ctx, g.OwnerID, g.ID, "docs/design.md")
	if err != nil || preview2.SHA256 == preview.SHA256 {
		t.Fatalf("PreviewKnowledgeFile v2 failed: %+v err=%v", preview2, err)
	}
	pinned, err = svc.Companions.RefreshKnowledgeFile(ctx, g.OwnerID, g.ID, pinned.ID, preview2.SHA256, g.Revision, pinned.Revision)
	if err != nil || pinned.Status != hub.CompanionKnowledgeConfirmed || pinned.Source.SHA256 != preview2.SHA256 {
		t.Fatalf("RefreshKnowledgeFile failed: %+v err=%v", pinned, err)
	}

	// 5. Run a quick round so we have a published message, then ProposeKnowledgeMessage -> ConfirmKnowledge.
	if _, err := svc.RunCompanionGroup(ctx, g.OwnerID, g.ID, g.Revision, "记录一下今天结论", nil, true); err != nil {
		t.Fatalf("RunCompanionGroup: %v", err)
	}
	msgs, err := svc.Companions.Messages(ctx, g.OwnerID, g.ID, g.ScopeRevision, 10)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("Messages: %+v err=%v", msgs, err)
	}
	cand, err := svc.Companions.ProposeKnowledgeMessage(ctx, g.OwnerID, g.ID, g.ScopeRevision, msgs[0].ID, "今日结论", g.Revision)
	if err != nil || cand.Status != hub.CompanionKnowledgeCandidate {
		t.Fatalf("ProposeKnowledgeMessage failed: %+v err=%v", cand, err)
	}
	cand, err = svc.Companions.ConfirmKnowledge(ctx, g.OwnerID, g.ID, cand.ID, g.Revision, cand.Revision)
	if err != nil || cand.Status != hub.CompanionKnowledgeConfirmed || cand.ConfirmedAt == 0 {
		t.Fatalf("ConfirmKnowledge failed: %+v err=%v", cand, err)
	}

	// 6. KnowledgePage returns all 3 confirmed entries.
	page, err := svc.Companions.KnowledgePage(ctx, g.OwnerID, g.ID, hub.CompanionGroupKnowledgeQuery{Status: hub.CompanionKnowledgeConfirmed})
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("KnowledgePage failed: len=%d err=%v", len(page.Items), err)
	}

	// 7. ArchiveKnowledge + DeleteKnowledge (external file docs/design.md MUST remain untouched!).
	archived, err := svc.Companions.ArchiveKnowledge(ctx, g.OwnerID, g.ID, cand.ID, g.Revision, cand.Revision)
	if err != nil || archived.Status != hub.CompanionKnowledgeArchived {
		t.Fatalf("ArchiveKnowledge failed: %+v err=%v", archived, err)
	}
	if err := svc.Companions.DeleteKnowledge(ctx, g.OwnerID, g.ID, pinned.ID, g.Revision, pinned.Revision); err != nil {
		t.Fatalf("DeleteKnowledge failed: %v", err)
	}
	rawDisk, err := os.ReadFile(docPath)
	if err != nil || string(rawDisk) != "# Design v2\nUpdated spec.\n" {
		t.Fatalf("DeleteKnowledge must never delete or modify external file, got %q err=%v", string(rawDisk), err)
	}
}

type companionStoreWithoutKnowledge struct {
	hub.CompanionStore
}

func TestCompanionKnowledgeUnsupportedStoreReturnsErrUnsupported(t *testing.T) {
	t.Parallel()
	cs, err := NewCompanionService(companionStoreWithoutKnowledge{})
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close(context.Background())
	if _, err := cs.KnowledgePage(t.Context(), hub.LocalCompanionOwner, "group-1", hub.CompanionGroupKnowledgeQuery{}); !errors.Is(err, engine.ErrUnsupported) {
		t.Fatalf("expected engine.ErrUnsupported, got %v", err)
	}
}
