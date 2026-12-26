package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestCompanionDisabledExecutionAndActiveWorkerDeleteGuard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStore(t)

	p := companionProfile(t, s, "bot-one")
	c, err := s.OpenCompanionConversation(ctx, p.OwnerID, p.ID, "", 0, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Disable without deleting: companionExecutionAllowed must block direct claims.
	p.Enabled = false
	p, err = s.SaveCompanion(ctx, p, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BeginTurn(ctx, c.SessionID, "disabled bypass"); !errors.Is(err, hub.ErrCompanionDisabled) {
		t.Fatalf("expected ErrCompanionDisabled for disabled 1:1 companion, got %v", err)
	}

	// Re-enable for group and active child-worker deletion checks.
	p.Enabled = true
	p, err = s.SaveCompanion(ctx, p, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.SaveCompanionGroup(ctx, hub.CompanionGroup{
		OwnerID:    p.OwnerID,
		Name:       "ops-group",
		Members:    []string{p.ID},
		ReplyMode:  "all",
		ReplyLimit: 1,
		Workspace:  t.TempDir(),
		Enabled:    true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	round, err := s.BeginCompanionRound(ctx, p.OwnerID, g.ID, g.Revision, "kickoff", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishCompanionRound(ctx, p.OwnerID, round.ID, "completed", ""); err != nil {
		t.Fatal(err)
	}
	memberSession := round.Members[0].SessionID

	// Disable group without deleting: direct BeginTurn on member session must be blocked.
	g.Enabled = false
	g, err = s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BeginTurn(ctx, memberSession, "disabled group bypass"); !errors.Is(err, hub.ErrCompanionDisabled) {
		t.Fatalf("expected ErrCompanionDisabled for disabled group member, got %v", err)
	}

	// Re-enable group and attach an active Team Worker led by the 1:1 companion session.
	g.Enabled = true
	g, err = s.SaveCompanionGroup(ctx, g, g.Revision)
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, c.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.AddWorker(ctx, c.SessionID, team.Team.ID, "child-worker", target("a"))
	if err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, c.SessionID, team.Team.ID, worker.ID, "active work", nil)
	claim, err := s.ClaimWorkerTask(ctx, c.SessionID, team.Team.ID, worker.ID)
	if err != nil || claim.Claim == nil {
		t.Fatalf("claim failed: %+v %v", claim, err)
	}
	if err = s.DeleteCompanion(ctx, p.OwnerID, p.ID, p.Revision); !errors.Is(err, hub.ErrSessionHasWorkers) {
		t.Fatalf("DeleteCompanion must refuse while child worker runs, got %v", err)
	}
	complete(t, s, *claim.Claim, "child-worker-native")

	// Also verify DeleteCompanionGroup refuses if a group member session leads an active child worker.
	gTeam, err := s.CreateTeam(ctx, memberSession)
	if err != nil {
		t.Fatal(err)
	}
	gWorker, err := s.AddWorker(ctx, memberSession, gTeam.Team.ID, "group-child", target("a"))
	if err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, memberSession, gTeam.Team.ID, gWorker.ID, "group active work", nil)
	gClaim, err := s.ClaimWorkerTask(ctx, memberSession, gTeam.Team.ID, gWorker.ID)
	if err != nil || gClaim.Claim == nil {
		t.Fatalf("group worker claim failed: %+v %v", gClaim, err)
	}
	if err = s.DeleteCompanionGroup(ctx, p.OwnerID, g.ID, g.Revision); !errors.Is(err, hub.ErrSessionHasWorkers) {
		t.Fatalf("DeleteCompanionGroup must refuse while child worker runs, got %v", err)
	}
	complete(t, s, *gClaim.Claim, "group-child-native")

	if err = s.DeleteCompanionGroup(ctx, p.OwnerID, g.ID, g.Revision); err != nil {
		t.Fatalf("DeleteCompanionGroup after worker completion failed: %v", err)
	}
	if err = s.DeleteCompanion(ctx, p.OwnerID, p.ID, p.Revision); err != nil {
		t.Fatalf("DeleteCompanion after worker completion failed: %v", err)
	}
}

func TestUnresumedWorkerDoesNotStarveOtherWorker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStore(t)
	lead, team, w1, w2 := teamFixture(t, s)

	// Worker 1 has an older overlapping write claim but is never resumed.
	enqueue(t, s, lead.ID, team.Team.ID, w1.ID, "unresumed writer", []hub.ResourceClaim{{Path: "src", Write: true}})
	enqueue(t, s, lead.ID, team.Team.ID, w2.ID, "resumed writer", []hub.ResourceClaim{{Path: "src/file.go", Write: true}})

	// Worker 2 must NOT be starved by unresumed Worker 1.
	claim2, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w2.ID)
	if err != nil || claim2.Claim == nil || len(claim2.BlockedBy) != 0 {
		t.Fatalf("unresumed Worker 1 starved Worker 2: claim=%+v err=%v", claim2, err)
	}

	// While Worker 2 is running, Worker 1 attempting to claim IS blocked and
	// records an active runnable reservation.
	blocked1, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w1.ID)
	if err != nil || blocked1.Claim != nil || len(blocked1.BlockedBy) != 1 || blocked1.BlockedBy[0] != claim2.Task.ID {
		t.Fatalf("running Worker 2 did not block Worker 1: %+v err=%v", blocked1, err)
	}
	// Enqueue a younger task on a third worker; once Worker 2 finishes, the
	// resumed older Worker 1 holds fair priority until it claims.
	w3, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "three", target("a"))
	if err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, lead.ID, team.Team.ID, w3.ID, "younger writer", []hub.ResourceClaim{{Path: "src/file.go", Write: true}})
	complete(t, s, *claim2.Claim, "w2-native")

	blocked3, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w3.ID)
	if err != nil || blocked3.Claim != nil || len(blocked3.BlockedBy) != 1 {
		t.Fatalf("younger Worker 3 jumped ahead of actively resumed Worker 1: %+v err=%v", blocked3, err)
	}
	claim1, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w1.ID)
	if err != nil || claim1.Claim == nil {
		t.Fatalf("resumed Worker 1 failed to claim: %+v err=%v", claim1, err)
	}
	complete(t, s, *claim1.Claim, "w1-native")

	claim3, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w3.ID)
	if err != nil || claim3.Claim == nil {
		t.Fatalf("Worker 3 failed to claim after Worker 1 finished: %+v err=%v", claim3, err)
	}
	complete(t, s, *claim3.Claim, "w3-native")
}

func TestAddWorkerInWorkspaceExplicitAndDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStore(t)
	leadDir := t.TempDir()
	projectDir := t.TempDir()

	lead, err := s.CreateSession(ctx, "Lead", leadDir, target("a"))
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.AddWorkerInWorkspace(ctx, lead.ID, team.Team.ID, "bad-rel", "relative/path", target("a")); err == nil {
		t.Fatal("relative workspace accepted")
	}
	if _, err = s.AddWorkerInWorkspace(ctx, lead.ID, team.Team.ID, "bad-nul", "/tmp/bad\x00path", target("a")); err == nil {
		t.Fatal("NUL workspace accepted")
	}

	defaultWorker, err := s.AddWorkerInWorkspace(ctx, lead.ID, team.Team.ID, "default-ws", "", target("a"))
	if err != nil {
		t.Fatal(err)
	}
	defaultDetail, err := s.Detail(ctx, defaultWorker.SessionID)
	if err != nil || defaultDetail.Session.Workspace != lead.Workspace {
		t.Fatalf("default workspace mismatch: got %q want %q err=%v", defaultDetail.Session.Workspace, lead.Workspace, err)
	}

	explicitWorker, err := s.AddWorkerInWorkspace(ctx, lead.ID, team.Team.ID, "project-ws", projectDir+string(filepath.Separator), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	explicitDetail, err := s.Detail(ctx, explicitWorker.SessionID)
	if err != nil || explicitDetail.Session.Workspace != filepath.Clean(projectDir) {
		t.Fatalf("explicit workspace mismatch: got %q want %q err=%v", explicitDetail.Session.Workspace, filepath.Clean(projectDir), err)
	}
}

func TestWorkerWaitingVisibilityAndSettlement(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStore(t)
	lead, team, w1, w2 := teamFixture(t, s)

	if err := s.SetDurableWaits(ctx, w1.SessionID, true); err != nil {
		t.Fatal(err)
	}
	task := enqueue(t, s, lead.ID, team.Team.ID, w1.ID, "needs approval", []hub.ResourceClaim{{Path: "src", Write: true}})
	claim, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w1.ID)
	if err != nil || claim.Claim == nil {
		t.Fatalf("claim failed: %+v %v", claim, err)
	}
	recordWaiting(t, s, *claim.Claim)
	if err = s.FinishTurn(ctx, claim.Claim.Turn.ID, engine.Waiting); err != nil {
		t.Fatal(err)
	}

	page, err := s.WorkerTasks(ctx, lead.ID, team.Team.ID, w1.ID, 0, 16)
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != task.ID || page.Tasks[0].Status != engine.Waiting {
		t.Fatalf("worker task did not transition to waiting: %+v err=%v", page, err)
	}

	// Lead history must contain a worker_waiting timeline fact.
	leadHistory, err := s.History(ctx, lead.ID, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	sawWaiting := false
	for _, entry := range leadHistory {
		if entry.Timeline != nil && entry.Timeline.Kind == "worker_waiting" {
			sawWaiting = true
			break
		}
	}
	if !sawWaiting {
		t.Fatal("missing worker_waiting timeline fact on LeadSessionID")
	}

	// While Worker 1 is waiting, overlapping claim on Worker 2 must stay blocked.
	enqueue(t, s, lead.ID, team.Team.ID, w2.ID, "conflicting while waiting", []hub.ResourceClaim{{Path: "src/a.go", Write: true}})
	blocked, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w2.ID)
	if err != nil || blocked.Claim != nil || len(blocked.BlockedBy) != 1 || blocked.BlockedBy[0] != task.ID {
		t.Fatalf("waiting worker task lost resource lock: %+v err=%v", blocked, err)
	}

	// Resume wait and settle to Succeeded cleanly.
	resumed, err := s.BeginWaitResume(ctx, w1.SessionID, claim.Claim.Branch.ID, claim.Claim.Turn.ID, waitingReceipt().Revision+1)
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, resumed, "waiting-native")

	page, err = s.WorkerTasks(ctx, lead.ID, team.Team.ID, w1.ID, 0, 16)
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].Status != engine.Succeeded || page.Tasks[0].Outcome == nil {
		t.Fatalf("resumed waiting worker task did not settle to Succeeded: %+v err=%v", page, err)
	}

	// Worker 2's previously-blocked older task can now claim and complete cleanly.
	claimW2, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w2.ID)
	if err != nil || claimW2.Claim == nil {
		t.Fatalf("Worker 2 failed to claim after waiting Worker 1 finished: %+v %v", claimW2, err)
	}
	complete(t, s, *claimW2.Claim, "w2-after-wait")

	// Also verify abandoning a waiting worker task settles cleanly to Interrupted.
	task2 := enqueue(t, s, lead.ID, team.Team.ID, w1.ID, "abandoned wait", nil)
	claim2, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w1.ID)
	if err != nil || claim2.Claim == nil {
		t.Fatalf("second claim failed: %+v %v", claim2, err)
	}
	recordWaiting(t, s, *claim2.Claim)
	if err = s.FinishTurn(ctx, claim2.Claim.Turn.ID, engine.Waiting); err != nil {
		t.Fatal(err)
	}
	if err = s.AbandonWaitingTurn(ctx, w1.SessionID, claim2.Claim.Branch.ID, claim2.Claim.Turn.ID); err != nil {
		t.Fatal(err)
	}
	page, err = s.WorkerTasks(ctx, lead.ID, team.Team.ID, w1.ID, 0, 16)
	if err != nil || len(page.Tasks) != 2 || page.Tasks[1].ID != task2.ID || page.Tasks[1].Status != engine.Interrupted {
		t.Fatalf("abandoned waiting worker task did not settle to Interrupted: %+v err=%v", page, err)
	}
}

func TestForkSessionRegistersWorktreeConversationTab(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStore(t)

	repository := developerRepositoryFixture(t, s)
	scope := hub.WorktreeScope{RepositoryID: repository.ID, Path: repository.Path}
	tab := draftConversationTab("fork-source-tab", "Worktree tab", developerTime)
	tabs, err := s.SaveConversationTabs(ctx, hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{tab}, ActiveTabID: tab.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.SaveComposerDraft(ctx, hub.ComposerDraft{Scope: hub.ComposerDraftScope{Kind: "home", ID: tab.DraftID}, Text: "hello"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := s.AdmitConversationTab(ctx, draft, "Worktree session", scope, tab.ID, tabs.Revision, target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.BeginTurn(ctx, admitted.Session.ID, "first prompt")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, claim, "worktree-native-1")

	forked, err := s.ForkSession(ctx, admitted.Session.ID, hub.SessionFork{TurnID: claim.Turn.ID})
	if err != nil {
		t.Fatal(err)
	}
	ownerScope, ownedTab, err := s.ConversationTabForSession(ctx, forked.ID)
	if err != nil {
		t.Fatalf("forked worktree session was not registered in hub_conversation_tab_sets: %v", err)
	}
	if ownerScope != scope || ownedTab.SessionID != forked.ID || ownedTab.Archived {
		t.Fatalf("unexpected forked tab binding: scope=%+v tab=%+v", ownerScope, ownedTab)
	}
	updatedTabs, err := s.ConversationTabs(ctx, scope)
	if err != nil || len(updatedTabs.Tabs) != 2 || updatedTabs.ActiveTabID != ownedTab.ID {
		t.Fatalf("tab set did not include active forked tab: %+v err=%v", updatedTabs, err)
	}
	ordinary, err := s.PageOrdinarySessions(ctx, "", hub.SessionCursor{}, 32)
	if err != nil {
		t.Fatal(err)
	}
	for _, sess := range ordinary.Sessions {
		if sess.ID == forked.ID {
			t.Fatal("forked worktree session leaked into ordinary sidebar navigation")
		}
	}
}

func TestReadPoolDetailAndHistoryConcurrentWithWrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStore(t)

	sess, err := s.CreateSession(ctx, "read-pool", t.TempDir(), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		claim, err := s.BeginTurn(ctx, sess.ID, "prompt")
		if err != nil {
			t.Fatal(err)
		}
		complete(t, s, claim, "native-read-pool")
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, e := s.Detail(ctx, sess.ID); e != nil {
					errCh <- e
					return
				}
				if _, e := s.DetailIncludingDeleted(ctx, sess.ID); e != nil {
					errCh <- e
					return
				}
				if _, e := s.History(ctx, sess.ID, 0, 64); e != nil {
					errCh <- e
					return
				}
				if _, e := s.HistoryBefore(ctx, sess.ID, 0, 64); e != nil {
					errCh <- e
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 10; j++ {
			if e := s.RenameSession(ctx, sess.ID, "read-pool-updated"); e != nil {
				errCh <- e
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent read-pool / write error: %v", e)
	}
}

func TestAddWorkerSeededAndPinWorkerTaskAuth(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newStore(t)

	lead, err := s.CreateSession(ctx, "Lead", t.TempDir(), target("a"))
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	projectDir := t.TempDir()
	w, err := s.AddWorkerSeeded(ctx, lead.ID, team.Team.ID, "Analyst", projectDir, "comp-1", 3, "Analyst", "STRICT-SQLITE-COMPANION-ROLE", target("a"))
	if err != nil {
		t.Fatal(err)
	}
	task := enqueue(t, s, lead.ID, team.Team.ID, w.ID, "analyze module", nil)
	if err = s.PinWorkerTaskAuth(ctx, lead.ID, team.Team.ID, w.ID, task.ID, "route-key-1", "fp-abc123"); err != nil {
		t.Fatal(err)
	}
	// EditQueuedTask must preserve the auth pin.
	if err = s.EditQueuedTask(ctx, lead.ID, team.Team.ID, w.ID, task.ID, "analyze module v2", nil); err != nil {
		t.Fatal(err)
	}
	headID, routeKey, fp, err := s.WorkerHeadAuthPin(ctx, lead.ID, team.Team.ID, w.ID)
	if err != nil || headID != task.ID || routeKey != "route-key-1" || fp != "fp-abc123" {
		t.Fatalf("WorkerHeadAuthPin mismatch: id=%q route=%q fp=%q err=%v", headID, routeKey, fp, err)
	}
	claim, err := s.ClaimWorkerTask(ctx, lead.ID, team.Team.ID, w.ID)
	if err != nil || claim.Claim == nil {
		t.Fatalf("claim failed: %+v %v", claim, err)
	}
	if claim.Claim.Turn.Prompt == "" || !containsSubstring(claim.Claim.Turn.Prompt, "STRICT-SQLITE-COMPANION-ROLE") || !containsSubstring(claim.Claim.Turn.Prompt, "analyze module v2") {
		t.Fatalf("seeded companion role missing from claimed prompt: %q", claim.Claim.Turn.Prompt)
	}
	complete(t, s, *claim.Claim, "seeded-native")
}

func containsSubstring(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && func() bool {
		for i := 0; i <= len(haystack)-len(needle); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	}())
}
