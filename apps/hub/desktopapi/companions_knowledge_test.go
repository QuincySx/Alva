package desktopapi

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	hubsqlite "github.com/QuincySx/Alva/apps/hub/sqlite"
)

func TestCompanionsKnowledgePortRPCRoundTrip(t *testing.T) {
	store, err := hubsqlite.Open(t.Context(), filepath.Join(t.TempDir(), "hub.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	svc, err := product.NewCompanionService(store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })

	ws := t.TempDir()
	docPath := filepath.Join(ws, "spec.md")
	if err := os.WriteFile(docPath, []byte("# Spec\n\nVersion 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	profile, err := store.SaveCompanion(t.Context(), hub.CompanionProfile{
		OwnerID: hub.LocalCompanionOwner,
		Name:    "Research",
		Target: hub.Target{
			EngineID:      "alva",
			ModelID:       "m1",
			ProviderID:    "local",
			AccountSource: "local-fixture",
			BillingRoute:  "no-billing",
		},
		Enabled: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	group, err := store.SaveCompanionGroup(t.Context(), hub.CompanionGroup{
		OwnerID:    hub.LocalCompanionOwner,
		Name:       "Knowledge Group",
		Members:    []string{profile.ID},
		ReplyMode:  "all",
		ReplyLimit: 1,
		Workspace:  ws,
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	round, err := store.BeginCompanionRound(t.Context(), hub.LocalCompanionOwner, group.ID, group.Revision, "Summarize spec", nil)
	if err != nil {
		t.Fatal(err)
	}
	msg := hub.CompanionMessage{
		ID:            "msg-k-1",
		RoundID:       round.ID,
		GroupID:       group.ID,
		GroupRevision: group.ScopeRevision,
		Author:        profile.Name,
		Text:          "Key decision: use SQLite v13.",
		CompanionID:   profile.ID,
		SessionID:     round.Members[0].SessionID,
		Status:        "completed",
		CreatedAt:     round.CreatedAt,
	}
	if err := store.AppendCompanionMessage(t.Context(), hub.LocalCompanionOwner, msg); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishCompanionRound(t.Context(), hub.LocalCompanionOwner, round.ID, "completed", ""); err != nil {
		t.Fatal(err)
	}

	path, ln := listenRPCTestSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{
				Client:     &Client{Operations: &fileFixture{}, Companions: svc},
				Compatible: func([]byte) bool { return true },
				Close:      func(context.Context) error { return nil },
			}, nil
		})
	}()

	lease, err := Connect(ctx, path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := lease.Client
	t.Cleanup(func() {
		_, _ = lease.Close(context.Background())
		cancel()
		<-done
	})

	// 1. AddKnowledgeNote + EditKnowledge + KnowledgePage.
	note, err := client.Companions.AddKnowledgeNote(ctx, hub.LocalCompanionOwner, group.ID, "Note 1", "Initial body", group.Revision)
	if err != nil || note.Status != hub.CompanionKnowledgeConfirmed {
		t.Fatalf("AddKnowledgeNote = (%+v, %v)", note, err)
	}
	note, err = client.Companions.EditKnowledge(ctx, hub.LocalCompanionOwner, group.ID, note.ID, "Note 1 Edited", "Updated body", group.Revision, note.Revision)
	if err != nil || note.Title != "Note 1 Edited" {
		t.Fatalf("EditKnowledge = (%+v, %v)", note, err)
	}

	// 2. PreviewKnowledgeFile + PinKnowledgeFile + RefreshKnowledgeFile.
	preview, err := client.Companions.PreviewKnowledgeFile(ctx, hub.LocalCompanionOwner, group.ID, "spec.md")
	if err != nil || preview.SHA256 == "" {
		t.Fatalf("PreviewKnowledgeFile = (%+v, %v)", preview, err)
	}
	pinned, err := client.Companions.PinKnowledgeFile(ctx, hub.LocalCompanionOwner, group.ID, "Spec Doc", "spec.md", preview.SHA256, group.Revision)
	if err != nil || pinned.Source.SHA256 != preview.SHA256 {
		t.Fatalf("PinKnowledgeFile = (%+v, %v)", pinned, err)
	}
	if err := os.WriteFile(docPath, []byte("# Spec\n\nVersion 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	preview2, err := client.Companions.PreviewKnowledgeFile(ctx, hub.LocalCompanionOwner, group.ID, "spec.md")
	if err != nil || preview2.SHA256 == preview.SHA256 {
		t.Fatalf("PreviewKnowledgeFile v2 = (%+v, %v)", preview2, err)
	}
	refreshed, err := client.Companions.RefreshKnowledgeFile(ctx, hub.LocalCompanionOwner, group.ID, pinned.ID, preview2.SHA256, group.Revision, pinned.Revision)
	if err != nil || refreshed.Source.SHA256 != preview2.SHA256 {
		t.Fatalf("RefreshKnowledgeFile = (%+v, %v)", refreshed, err)
	}

	// 3. ProposeKnowledgeMessage -> ConfirmKnowledge -> ArchiveKnowledge -> DeleteKnowledge.
	cand, err := client.Companions.ProposeKnowledgeMessage(ctx, hub.LocalCompanionOwner, group.ID, group.ScopeRevision, msg.ID, "SQLite Decision", group.Revision)
	if err != nil || cand.Status != hub.CompanionKnowledgeCandidate {
		t.Fatalf("ProposeKnowledgeMessage = (%+v, %v)", cand, err)
	}
	confirmed, err := client.Companions.ConfirmKnowledge(ctx, hub.LocalCompanionOwner, group.ID, cand.ID, group.Revision, cand.Revision)
	if err != nil || confirmed.Status != hub.CompanionKnowledgeConfirmed {
		t.Fatalf("ConfirmKnowledge = (%+v, %v)", confirmed, err)
	}
	archived, err := client.Companions.ArchiveKnowledge(ctx, hub.LocalCompanionOwner, group.ID, confirmed.ID, group.Revision, confirmed.Revision)
	if err != nil || archived.Status != hub.CompanionKnowledgeArchived {
		t.Fatalf("ArchiveKnowledge = (%+v, %v)", archived, err)
	}
	if err := client.Companions.DeleteKnowledge(ctx, hub.LocalCompanionOwner, group.ID, archived.ID, group.Revision, archived.Revision); err != nil {
		t.Fatalf("DeleteKnowledge: %v", err)
	}

	page, err := client.Companions.KnowledgePage(ctx, hub.LocalCompanionOwner, group.ID, hub.CompanionGroupKnowledgeQuery{Limit: 20})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("KnowledgePage = (%+v, %v)", page, err)
	}
}
