package sqlite

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func testSHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func openKnowledgeStoreFixture(t *testing.T) (*Store, hub.CompanionProfile, hub.CompanionGroup) {
	t.Helper()
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "product")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	p := companionProfile(t, s, "Planner")
	g, err := s.SaveCompanionGroup(ctx, hub.CompanionGroup{
		OwnerID:    p.OwnerID,
		Name:       "Design Group",
		Members:    []string{p.ID},
		ReplyMode:  "all",
		ReplyLimit: 1,
		Workspace:  t.TempDir(),
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return s, p, g
}

func TestCompanionKnowledgeCRUDCASPagingAndWorkspaceStale(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _, g := openKnowledgeStoreFixture(t)

	// 1. Create a confirmed manual note.
	noteBody := "Use pure stdlib in apps/hub."
	noteItem, err := s.SaveCompanionKnowledge(ctx, hub.CompanionGroupKnowledgeItem{
		OwnerID: g.OwnerID,
		GroupID: g.ID,
		Status:  hub.CompanionKnowledgeConfirmed,
		Title:   "Architecture Rule",
		Content: noteBody,
		Source: hub.CompanionGroupKnowledgeSource{
			Kind:   hub.CompanionKnowledgeSourceNote,
			SHA256: testSHA(noteBody),
			Bytes:  int64(len(noteBody)),
		},
	}, g.Revision, 0)
	if err != nil {
		t.Fatalf("create note: %v", err)
	}
	if noteItem.ID == "" || noteItem.Revision != 1 || noteItem.ConfirmedAt == 0 {
		t.Fatalf("unexpected note item: %+v", noteItem)
	}

	// 2. Create a candidate file item.
	wsSHA := hub.CompanionKnowledgeWorkspaceSHA256(g.Workspace)
	fileItem, err := s.SaveCompanionKnowledge(ctx, hub.CompanionGroupKnowledgeItem{
		OwnerID: g.OwnerID,
		GroupID: g.ID,
		Status:  hub.CompanionKnowledgeCandidate,
		Title:   "Design Spec",
		Content: "Group knowledge belongs to group_id.",
		Source: hub.CompanionGroupKnowledgeSource{
			Kind:            hub.CompanionKnowledgeSourceFile,
			Path:            "docs/spec.md",
			WorkspaceSHA256: wsSHA,
			SHA256:          testSHA("raw-spec"),
			Bytes:           8,
		},
	}, g.Revision, 0)
	if err != nil {
		t.Fatalf("create file item: %v", err)
	}
	if fileItem.ConfirmedAt != 0 {
		t.Fatalf("candidate must not have confirmed_at: %+v", fileItem)
	}

	// Duplicate live file pin must be rejected by partial unique index.
	if _, err := s.SaveCompanionKnowledge(ctx, hub.CompanionGroupKnowledgeItem{
		OwnerID: g.OwnerID,
		GroupID: g.ID,
		Status:  hub.CompanionKnowledgeConfirmed,
		Title:   "Duplicate File",
		Content: "dup",
		Source:  fileItem.Source,
	}, g.Revision, 0); err == nil {
		t.Fatal("expected duplicate live file knowledge entry to fail")
	}

	// CompanionKnowledgeForRound returns ONLY confirmed entries.
	forRound, err := s.CompanionKnowledgeForRound(ctx, g.OwnerID, g.ID, 10)
	if err != nil || len(forRound) != 1 || forRound[0].ID != noteItem.ID {
		t.Fatalf("expected only confirmed note in CompanionKnowledgeForRound, got %+v err=%v", forRound, err)
	}

	// CAS conflict on stale item revision.
	confirmDraft := fileItem
	confirmDraft.Status = hub.CompanionKnowledgeConfirmed
	if _, err := s.SaveCompanionKnowledge(ctx, confirmDraft, g.Revision, 99); !errors.Is(err, hub.ErrCompanionConflict) {
		t.Fatalf("expected ErrCompanionConflict on stale item rev, got %v", err)
	}
	fileItem, err = s.SaveCompanionKnowledge(ctx, confirmDraft, g.Revision, fileItem.Revision)
	if err != nil || fileItem.Status != hub.CompanionKnowledgeConfirmed || fileItem.ConfirmedAt == 0 || fileItem.Revision != 2 {
		t.Fatalf("confirm file item failed: %+v err=%v", fileItem, err)
	}

	// Keyset paging with limit=1 and search filter.
	page1, err := s.CompanionKnowledgePage(ctx, g.OwnerID, g.ID, hub.CompanionGroupKnowledgeQuery{Limit: 1})
	if err != nil || len(page1.Items) != 1 || !page1.HasMore || page1.NextBefore == "" {
		t.Fatalf("unexpected page1: %+v err=%v", page1, err)
	}
	page2, err := s.CompanionKnowledgePage(ctx, g.OwnerID, g.ID, hub.CompanionGroupKnowledgeQuery{Limit: 1, Before: page1.NextBefore})
	if err != nil || len(page2.Items) != 1 || page2.HasMore || page2.Items[0].ID == page1.Items[0].ID {
		t.Fatalf("unexpected page2: %+v err=%v", page2, err)
	}
	// Foreign/mismatched status cursor must be rejected.
	if _, err := s.CompanionKnowledgePage(ctx, g.OwnerID, g.ID, hub.CompanionGroupKnowledgeQuery{Status: hub.CompanionKnowledgeConfirmed, Limit: 1, Before: page1.NextBefore}); err == nil {
		t.Fatal("expected mismatched filter cursor rejection")
	}

	// Changing g.Workspace transactionally marks live file items stale (workspace_changed) while keeping note items confirmed.
	gNext := g
	gNext.Workspace = t.TempDir()
	g, err = s.SaveCompanionGroup(ctx, gNext, g.Revision)
	if err != nil {
		t.Fatalf("SaveCompanionGroup workspace change: %v", err)
	}
	reloadedFile, err := s.CompanionKnowledgeItem(ctx, g.OwnerID, g.ID, fileItem.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloadedFile.Status != hub.CompanionKnowledgeStale || reloadedFile.StaleReason != hub.CompanionKnowledgeStaleWorkspaceChanged || reloadedFile.Revision != fileItem.Revision+1 {
		t.Fatalf("expected file item marked stale on workspace change, got %+v", reloadedFile)
	}
	reloadedNote, err := s.CompanionKnowledgeItem(ctx, g.OwnerID, g.ID, noteItem.ID)
	if err != nil || reloadedNote.Status != hub.CompanionKnowledgeConfirmed {
		t.Fatalf("note item should remain confirmed after workspace change: %+v err=%v", reloadedNote, err)
	}

	// Delete item with CAS.
	if err := s.DeleteCompanionKnowledge(ctx, g.OwnerID, g.ID, reloadedFile.ID, g.Revision, 1); !errors.Is(err, hub.ErrCompanionConflict) {
		t.Fatalf("expected ErrCompanionConflict on stale delete rev, got %v", err)
	}
	if err := s.DeleteCompanionKnowledge(ctx, g.OwnerID, g.ID, reloadedFile.ID, g.Revision, reloadedFile.Revision); err != nil {
		t.Fatalf("DeleteCompanionKnowledge: %v", err)
	}
	if _, err := s.CompanionKnowledgeItem(ctx, g.OwnerID, g.ID, reloadedFile.ID); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestCompanionKnowledgeActiveRoundGuardAtomicDeliveryAndSourceMessage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, p, g := openKnowledgeStoreFixture(t)

	noteItem, err := s.SaveCompanionKnowledge(ctx, hub.CompanionGroupKnowledgeItem{
		OwnerID: g.OwnerID,
		GroupID: g.ID,
		Status:  hub.CompanionKnowledgeConfirmed,
		Title:   "API Guideline",
		Content: "Keep payloads small.",
		Source: hub.CompanionGroupKnowledgeSource{
			Kind:   hub.CompanionKnowledgeSourceNote,
			SHA256: testSHA("Keep payloads small."),
			Bytes:  20,
		},
	}, g.Revision, 0)
	if err != nil {
		t.Fatal(err)
	}

	// Start an active round.
	r, err := s.BeginCompanionRound(ctx, g.OwnerID, g.ID, g.Revision, "Check API guideline", nil)
	if err != nil {
		t.Fatal(err)
	}

	// User mutation is blocked while round is active, whereas MarkCompanionKnowledgeStale is permitted.
	if _, err := s.SaveCompanionKnowledge(ctx, hub.CompanionGroupKnowledgeItem{
		OwnerID: g.OwnerID,
		GroupID: g.ID,
		Status:  hub.CompanionKnowledgeCandidate,
		Title:   "Blocked during round",
		Content: "blocked",
		Source:  noteItem.Source,
	}, g.Revision, 0); !errors.Is(err, hub.ErrSessionBusy) {
		t.Fatalf("expected ErrSessionBusy during active round, got %v", err)
	}
	if err := s.DeleteCompanionKnowledge(ctx, g.OwnerID, g.ID, noteItem.ID, g.Revision, noteItem.Revision); !errors.Is(err, hub.ErrSessionBusy) {
		t.Fatalf("expected ErrSessionBusy on delete during active round, got %v", err)
	}
	staled, err := s.MarkCompanionKnowledgeStale(ctx, g.OwnerID, g.ID, noteItem.ID, noteItem.Revision, hub.CompanionKnowledgeStaleSourceChanged)
	if err != nil || staled.Status != hub.CompanionKnowledgeStale || staled.StaleReason != hub.CompanionKnowledgeStaleSourceChanged {
		t.Fatalf("MarkCompanionKnowledgeStale during active round failed: %+v err=%v", staled, err)
	}

	// Freeze citations and advance round to admitting with matching PendingPromptSHA256.
	prompt := "Full prompt containing frozen knowledge excerpt"
	cit := hub.CompanionGroupKnowledgeCitation{
		ID:            noteItem.ID,
		Revision:      noteItem.Revision,
		Title:         noteItem.Title,
		SourceKind:    hub.CompanionKnowledgeSourceNote,
		SHA256:        noteItem.Source.SHA256,
		ExcerptSHA256: testSHA("Keep payloads small."),
		ExcerptBytes:  20,
	}
	r.KnowledgeFrozen = true
	r.KnowledgeCitations = []hub.CompanionGroupKnowledgeCitation{cit}
	r.Stage = "admitting"
	r.PendingPromptSHA256 = testSHA(prompt)
	r, err = s.SaveCompanionRoundProgress(ctx, g.OwnerID, r, r.Revision)
	if err != nil {
		t.Fatalf("freeze citations + admitting: %v", err)
	}

	// Mutating frozen citations must be rejected by sameCompanionRound.
	mutated := r
	mutated.KnowledgeCitations = nil
	if _, err := s.SaveCompanionRoundProgress(ctx, g.OwnerID, mutated, r.Revision); !errors.Is(err, hub.ErrCompanionConflict) {
		t.Fatalf("expected ErrCompanionConflict when mutating frozen citations, got %v", err)
	}

	// Admitting member Turn atomically records KnowledgeDelivery inside the same SQLite tx.
	memberSession := r.Members[0].SessionID
	claim, err := s.BeginTurn(ctx, memberSession, prompt)
	if err != nil {
		t.Fatalf("BeginTurn for member session: %v", err)
	}
	reloadedRound, err := s.CompanionRound(ctx, g.OwnerID, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloadedRound.KnowledgeDeliveries) != 1 {
		t.Fatalf("expected 1 atomic KnowledgeDelivery receipt, got %+v", reloadedRound.KnowledgeDeliveries)
	}
	deliv := reloadedRound.KnowledgeDeliveries[0]
	if deliv.CompanionID != p.ID || deliv.SessionID != memberSession || deliv.TurnID != claim.Turn.ID || deliv.PromptSHA256 != testSHA(prompt) || deliv.DeliveredAt <= 0 {
		t.Fatalf("unexpected delivery receipt: %+v", deliv)
	}

	// Dropping recorded deliveries must be rejected by sameCompanionRound.
	dropped := reloadedRound
	dropped.KnowledgeDeliveries = nil
	if _, err := s.SaveCompanionRoundProgress(ctx, g.OwnerID, dropped, reloadedRound.Revision); !errors.Is(err, hub.ErrCompanionConflict) {
		t.Fatalf("expected ErrCompanionConflict when dropping recorded deliveries, got %v", err)
	}

	// Finish round and verify CompanionKnowledgeSourceMessage resolves the saved user message and can be saved as a candidate.
	msgs, err := s.CompanionMessages(ctx, g.OwnerID, g.ID, g.ScopeRevision, 10)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("CompanionMessages failed: %+v err=%v", msgs, err)
	}
	srcMsg, err := s.CompanionKnowledgeSourceMessage(ctx, g.OwnerID, g.ID, g.ScopeRevision, msgs[0].ID)
	if err != nil || srcMsg.ID != msgs[0].ID {
		t.Fatalf("CompanionKnowledgeSourceMessage failed: %+v err=%v", srcMsg, err)
	}
	if err := s.FinishCompanionRound(ctx, g.OwnerID, r.ID, "completed", ""); err != nil {
		t.Fatal(err)
	}
	msgItem, err := s.SaveCompanionKnowledge(ctx, hub.CompanionGroupKnowledgeItem{
		OwnerID: g.OwnerID,
		GroupID: g.ID,
		Status:  hub.CompanionKnowledgeCandidate,
		Title:   "Saved Group Conclusion",
		Content: srcMsg.Text,
		Source: hub.CompanionGroupKnowledgeSource{
			Kind:          hub.CompanionKnowledgeSourceMessage,
			MessageID:     srcMsg.ID,
			ScopeRevision: g.ScopeRevision,
			SHA256:        testSHA(srcMsg.Text),
			Bytes:         int64(len(srcMsg.Text)),
		},
	}, g.Revision, 0)
	if err != nil || msgItem.Source.MessageID != srcMsg.ID {
		t.Fatalf("save message-sourced candidate failed: %+v err=%v", msgItem, err)
	}
}

func TestAutomationRejectsCompanionPrivateAndGroupSessions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, p, g := openKnowledgeStoreFixture(t)

	privateConv, err := s.OpenCompanionConversation(ctx, p.OwnerID, p.ID, "", 0, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	groupConv, err := s.OpenCompanionConversation(ctx, p.OwnerID, p.ID, g.ID, g.Revision, g.Workspace)
	if err != nil {
		t.Fatal(err)
	}

	draft := hub.AutomationDraft{
		Title:           "Illegal companion cron",
		Prompt:          "bypass persona",
		IntervalMinutes: 15,
	}
	for _, sid := range []string{privateConv.SessionID, groupConv.SessionID} {
		if _, err := s.CreateAutomation(ctx, sid, draft); err == nil || !strings.Contains(err.Error(), "ordinary session") {
			t.Fatalf("expected automation rejected on companion session %s, got err=%v", sid, err)
		}
	}
}
