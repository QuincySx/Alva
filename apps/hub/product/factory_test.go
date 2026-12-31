package product

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/imbridge"
	"github.com/QuincySx/Alva/platform/system/process"
)

func detectTestGit(t *testing.T) string {
	t.Helper()
	exe, err := detectSafeGitExecutable(context.Background())
	if err != nil {
		t.Skipf("usable git executable not available: %v", err)
	}
	return exe
}

func runTestGit(t *testing.T, gitExe, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(gitExe, args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + filepath.Dir(gitExe) + ":/usr/bin:/bin",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Test Author",
		"GIT_AUTHOR_EMAIL=test@alva.local",
		"GIT_COMMITTER_NAME=Test Author",
		"GIT_COMMITTER_EMAIL=test@alva.local",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initTestFactoryRepo(t *testing.T, gitExe string) (repoDir, initialCommit string) {
	t.Helper()
	repoDir = filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, gitExe, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "value.txt"), []byte("v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, gitExe, repoDir, "add", "value.txt")
	runTestGit(t, gitExe, repoDir, "commit", "-m", "initial commit")
	initialCommit = runTestGit(t, gitExe, repoDir, "rev-parse", "HEAD")
	return repoDir, initialCommit
}

func countActiveWorktrees(t *testing.T, gitExe, repoDir string) int {
	t.Helper()
	out := runTestGit(t, gitExe, repoDir, "worktree", "list", "--porcelain")
	count := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "worktree ") {
			count++
		}
	}
	return count
}

// Test 1: Dry-run verifier lock rejects a broken verifier command before running any iteration.
func TestFactoryDryRunLockRejectsBrokenVerifier(t *testing.T) {
	gitExe := detectTestGit(t)
	repoDir, initialCommit := initTestFactoryRepo(t, gitExe)

	candidateCalls := 0
	var notified []string
	orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
		GitExecutable: gitExe,
		CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
			candidateCalls++
			return FactoryCandidateResult{Engine: "alva", TokensUsed: 500}, nil
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
			return FactorySoftVerdict{Passed: true, Score: 1.0}, nil
		},
		Notifier: func(ctx context.Context, connectorID, chatID, message string) error {
			notified = append(notified, message)
			return nil
		},
	})

	spec := hub.FactoryRunSpec{
		ID:              "dryrun-fail-1",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Ensure dry-run catches broken verifier",
		VerifierCommand: "echo 'broken verifier' >&2; exit 42",
		VerifierTimeout: 10 * time.Second,
		Limits: hub.FactoryLimits{
			MaxIterations:  3,
			MaxTotalTokens: 10_000,
			PerTurnTimeout: 10 * time.Second,
		},
		NotifyConnectorID: "im_ops",
		NotifyChatID:      "chat_ops",
	}

	state, err := orch.Run(context.Background(), spec)
	if !errors.Is(err, ErrFactoryDryRunFailed) {
		t.Fatalf("expected ErrFactoryDryRunFailed, got: %v", err)
	}
	if candidateCalls != 0 {
		t.Fatalf("expected 0 candidate iterations on broken verifier, got %d", candidateCalls)
	}
	if state.VerifierLocked {
		t.Fatal("verifier must not be locked after dry-run failure")
	}
	if state.Status != hub.FactoryStatusFailed {
		t.Fatalf("expected failed status, got %q", state.Status)
	}
	if state.DryRunExitCode != 42 {
		t.Fatalf("expected dry-run exit code 42, got %d", state.DryRunExitCode)
	}
	if len(notified) != 1 {
		t.Fatalf("expected 1 failure notification, got %d", len(notified))
	}

	// Main branch and worktree cleanliness checks.
	if got := runTestGit(t, gitExe, repoDir, "rev-parse", "refs/heads/main"); got != initialCommit {
		t.Fatalf("main branch mutated: got %s, want %s", got, initialCommit)
	}
	if wtCount := countActiveWorktrees(t, gitExe, repoDir); wtCount != 1 {
		t.Fatalf("expected 1 worktree (main repo only), got %d", wtCount)
	}

	persisted, loadErr := LoadFactoryBoard(repoDir)
	if loadErr != nil {
		t.Fatalf("load persisted board: %v", loadErr)
	}
	if persisted.Status != hub.FactoryStatusFailed || persisted.VerifierLocked {
		t.Fatalf("unexpected persisted board: %+v", persisted)
	}
}

// Test 2: Full ratchet loop (iter 1 hard-gate fail -> iter 2 soft-gate fail -> iter 3 dual-gate pass).
func TestFactoryFullRatchetLoopAndMainBranchIsolation(t *testing.T) {
	gitExe := detectTestGit(t)
	repoDir, initialCommit := initTestFactoryRepo(t, gitExe)

	var seenLessons [][]string
	var seenDiffs []string

	orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
		GitExecutable: gitExe,
		CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
			seenLessons = append(seenLessons, append([]string(nil), req.PriorLessons...))
			switch req.Iteration {
			case 1:
				if err := os.WriteFile(filepath.Join(req.WorktreeDir, "value.txt"), []byte("broken\n"), 0o644); err != nil {
					return FactoryCandidateResult{}, err
				}
				return FactoryCandidateResult{Engine: "alva", TokensUsed: 250, Summary: "attempt 1 broken"}, nil
			case 2:
				if err := os.WriteFile(filepath.Join(req.WorktreeDir, "value.txt"), []byte("bloated_v2\n"), 0o644); err != nil {
					return FactoryCandidateResult{}, err
				}
				return FactoryCandidateResult{Engine: "codex", TokensUsed: 300, Summary: "attempt 2 bloated"}, nil
			case 3:
				if err := os.WriteFile(filepath.Join(req.WorktreeDir, "value.txt"), []byte("clean_v3\n"), 0o644); err != nil {
					return FactoryCandidateResult{}, err
				}
				return FactoryCandidateResult{Engine: "claude", TokensUsed: 350, Summary: "attempt 3 clean", Done: true}, nil
			default:
				t.Fatalf("unexpected iteration %d", req.Iteration)
				return FactoryCandidateResult{}, nil
			}
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
			seenDiffs = append(seenDiffs, diff)
			if strings.Contains(diff, "+bloated_v2") {
				return FactorySoftVerdict{Passed: false, Score: 0.35, Notes: "diff is overly complex; simplify"}, nil
			}
			if strings.Contains(diff, "+clean_v3") {
				return FactorySoftVerdict{Passed: true, Score: 0.96, Notes: "minimal and clean"}, nil
			}
			return FactorySoftVerdict{Passed: false, Score: 0.1, Notes: "unexpected diff"}, nil
		},
	})

	spec := hub.FactoryRunSpec{
		ID:              "ratchet-e2e",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Upgrade value.txt cleanly without breaking verifier",
		VerifierCommand: `test "$(cat value.txt)" != "broken"`,
		VerifierTimeout: 10 * time.Second,
		Limits: hub.FactoryLimits{
			MaxIterations:  5,
			MaxTotalTokens: 10_000,
			PerTurnTimeout: 15 * time.Second,
		},
	}

	state, err := orch.Run(context.Background(), spec)
	if err != nil {
		t.Fatalf("factory run failed: %v", err)
	}
	if state.Status != hub.FactoryStatusCompleted {
		t.Fatalf("expected status completed, got %q (stopReason=%q)", state.Status, state.StopReason)
	}
	if !state.VerifierLocked {
		t.Fatal("expected verifierLocked=true")
	}
	if state.IterationsRun != 3 || len(state.Attempts) != 3 {
		t.Fatalf("expected 3 attempts, got iterations=%d len=%d", state.IterationsRun, len(state.Attempts))
	}
	if state.TotalTokens != 900 {
		t.Fatalf("expected 900 total tokens, got %d", state.TotalTokens)
	}

	// Attempt 1: hard gate failed -> reverted, archived.
	a1 := state.Attempts[0]
	if a1.HardGatePassed || a1.Outcome != hub.FactoryOutcomeReverted || a1.BranchRef != "refs/alva/attempts/ratchet-e2e-1" {
		t.Fatalf("unexpected attempt 1: %+v", a1)
	}
	if a1.Lesson == "" {
		t.Fatal("expected attempt 1 lesson to be recorded")
	}

	// Attempt 2: hard gate passed, soft gate failed -> reverted, archived.
	a2 := state.Attempts[1]
	if !a2.HardGatePassed || a2.SoftGatePassed || a2.Outcome != hub.FactoryOutcomeReverted || a2.BranchRef != "refs/alva/attempts/ratchet-e2e-2" {
		t.Fatalf("unexpected attempt 2: %+v", a2)
	}
	if len(seenLessons[1]) != 1 || !strings.Contains(seenLessons[1][0], "hard gate failed") {
		t.Fatalf("expected attempt 1 lesson fed into iter 2, got: %#v", seenLessons[1])
	}

	// Attempt 3: both gates passed -> promoted to FrontierCommit.
	a3 := state.Attempts[2]
	if !a3.HardGatePassed || !a3.SoftGatePassed || a3.Outcome != hub.FactoryOutcomePromoted || a3.BranchRef != "refs/alva/attempts/ratchet-e2e-3" {
		t.Fatalf("unexpected attempt 3: %+v", a3)
	}
	if len(seenLessons[2]) != 2 || !strings.Contains(seenLessons[2][1], "soft gate rejected") {
		t.Fatalf("expected both prior lessons fed into iter 3, got: %#v", seenLessons[2])
	}
	if state.FrontierCommit != a3.CommitSHA || state.FrontierCommit == initialCommit {
		t.Fatalf("expected frontier promoted to attempt 3 commit %s, got %s", a3.CommitSHA, state.FrontierCommit)
	}

	// Verify SoftJudge was called twice (skipped on iter 1 hard-gate failure, called on iter 2 and 3).
	if len(seenDiffs) != 2 {
		t.Fatalf("expected 2 soft-judge reviews, got %d", len(seenDiffs))
	}

	// Verify every attempt is preserved in hidden refs `refs/alva/attempts/<id>`.
	if got := runTestGit(t, gitExe, repoDir, "show", "refs/alva/attempts/ratchet-e2e-1:value.txt"); got != "broken" {
		t.Fatalf("archived ref 1 mismatch: %q", got)
	}
	if got := runTestGit(t, gitExe, repoDir, "show", "refs/alva/attempts/ratchet-e2e-2:value.txt"); got != "bloated_v2" {
		t.Fatalf("archived ref 2 mismatch: %q", got)
	}
	if got := runTestGit(t, gitExe, repoDir, "show", "refs/alva/attempts/ratchet-e2e-3:value.txt"); got != "clean_v3" {
		t.Fatalf("archived ref 3 mismatch: %q", got)
	}
	if got := runTestGit(t, gitExe, repoDir, "show", state.FrontierCommit+":value.txt"); got != "clean_v3" {
		t.Fatalf("frontier commit content mismatch: %q", got)
	}

	// Main branch zero-write guarantee!
	if got := runTestGit(t, gitExe, repoDir, "rev-parse", "refs/heads/main"); got != initialCommit {
		t.Fatalf("main branch was mutated! got %s, want %s", got, initialCommit)
	}
	mainContent, err := os.ReadFile(filepath.Join(repoDir, "value.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(mainContent)) != "v0" {
		t.Fatalf("main working tree file was mutated: got %q, want %q", string(mainContent), "v0")
	}

	// Atomic board persistence check.
	loaded, err := LoadFactoryBoard(repoDir)
	if err != nil {
		t.Fatalf("load factory board: %v", err)
	}
	if loaded.RunID != spec.ID || loaded.Status != hub.FactoryStatusCompleted || loaded.FrontierCommit != state.FrontierCommit || len(loaded.Attempts) != 3 {
		t.Fatalf("persisted board mismatch: %+v", loaded)
	}

	// Zero leaked worktrees.
	if wtCount := countActiveWorktrees(t, gitExe, repoDir); wtCount != 1 {
		t.Fatalf("expected 1 worktree (main repo only), got %d", wtCount)
	}
}

// Test 3: Token budget cutoff stops immediately after exceeding MaxTotalTokens
// and refuses the next iteration while preserving state & firing notification.
func TestFactoryTokenBudgetHardStop(t *testing.T) {
	gitExe := detectTestGit(t)
	repoDir, _ := initTestFactoryRepo(t, gitExe)

	candidateCalls := 0
	var notifyConnector, notifyChat, notifyBody string

	orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
		GitExecutable: gitExe,
		CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
			candidateCalls++
			if err := os.WriteFile(filepath.Join(req.WorktreeDir, "value.txt"), []byte("iter1\n"), 0o644); err != nil {
				return FactoryCandidateResult{}, err
			}
			// Exceeds MaxTotalTokens=1000 on iteration 1.
			return FactoryCandidateResult{Engine: "alva", TokensUsed: 1200}, nil
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
			return FactorySoftVerdict{Passed: true, Score: 0.9, Notes: "good"}, nil
		},
		Notifier: func(ctx context.Context, connectorID, chatID, message string) error {
			notifyConnector = connectorID
			notifyChat = chatID
			notifyBody = message
			return nil
		},
	})

	spec := hub.FactoryRunSpec{
		ID:              "budget-stop-1",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Stop once token budget is exhausted",
		VerifierCommand: "true",
		VerifierTimeout: 10 * time.Second,
		Limits: hub.FactoryLimits{
			MaxIterations:  5,
			MaxTotalTokens: 1000,
			PerTurnTimeout: 15 * time.Second,
		},
		NotifyConnectorID: "im_feishu",
		NotifyChatID:      "oc_budget_alerts",
	}

	state, err := orch.Run(context.Background(), spec)
	if err != nil {
		t.Fatalf("unexpected error on budget stop: %v", err)
	}
	if candidateCalls != 1 {
		t.Fatalf("expected budget cutoff to refuse iteration 2 (only 1 call), got %d calls", candidateCalls)
	}
	if state.Status != hub.FactoryStatusStoppedBudget {
		t.Fatalf("expected status stopped_budget, got %q", state.Status)
	}
	if state.TotalTokens != 1200 || state.IterationsRun != 1 || len(state.Attempts) != 1 {
		t.Fatalf("unexpected state counters: tokens=%d iters=%d attempts=%d", state.TotalTokens, state.IterationsRun, len(state.Attempts))
	}
	if notifyConnector != "im_feishu" || notifyChat != "oc_budget_alerts" {
		t.Fatalf("unexpected notification target: connector=%q chat=%q", notifyConnector, notifyChat)
	}
	if !strings.Contains(notifyBody, "stopped_budget") || !strings.Contains(notifyBody, "1200/1000") {
		t.Fatalf("expected summary to report stopped_budget and 1200/1000, got: %q", notifyBody)
	}

	loaded, loadErr := LoadFactoryBoard(repoDir)
	if loadErr != nil {
		t.Fatalf("load persisted board: %v", loadErr)
	}
	if loaded.Status != hub.FactoryStatusStoppedBudget || loaded.TotalTokens != 1200 {
		t.Fatalf("persisted board did not preserve budget stop state: %+v", loaded)
	}
}

// Test 4: Per-turn timeout cancels cleanly and removes temporary worktree without leaks.
func TestFactoryPerTurnTimeoutCleansUpWorktree(t *testing.T) {
	gitExe := detectTestGit(t)
	repoDir, initialCommit := initTestFactoryRepo(t, gitExe)

	var capturedWorktreeDir string
	orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
		GitExecutable: gitExe,
		CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
			capturedWorktreeDir = req.WorktreeDir
			select {
			case <-ctx.Done():
				return FactoryCandidateResult{Engine: "alva", TokensUsed: 100}, ctx.Err()
			case <-time.After(5 * time.Second):
				return FactoryCandidateResult{Engine: "alva", TokensUsed: 100}, nil
			}
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
			return FactorySoftVerdict{Passed: true, Score: 1.0}, nil
		},
	})

	spec := hub.FactoryRunSpec{
		ID:              "timeout-stop-1",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Ensure per-turn timeout cleans up isolated worktree",
		VerifierCommand: "true",
		VerifierTimeout: 10 * time.Second,
		Limits: hub.FactoryLimits{
			MaxIterations:  3,
			MaxTotalTokens: 10_000,
			PerTurnTimeout: 150 * time.Millisecond,
		},
	}

	start := time.Now()
	state, err := orch.Run(context.Background(), spec)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("unexpected error on per-turn timeout: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("expected prompt timeout cancellation, took %s", elapsed)
	}
	if state.Status != hub.FactoryStatusStoppedTimeout {
		t.Fatalf("expected status stopped_timeout, got %q", state.Status)
	}
	if len(state.Attempts) != 1 || state.Attempts[0].Outcome != hub.FactoryOutcomeFailed {
		t.Fatalf("expected 1 failed timeout attempt, got: %+v", state.Attempts)
	}
	if capturedWorktreeDir == "" {
		t.Fatal("expected worktree dir to be passed to candidate")
	}
	if _, statErr := os.Stat(capturedWorktreeDir); !os.IsNotExist(statErr) {
		t.Fatalf("temporary worktree %q was leaked!", capturedWorktreeDir)
	}
	if wtCount := countActiveWorktrees(t, gitExe, repoDir); wtCount != 1 {
		t.Fatalf("expected 1 worktree (main repo only), got %d", wtCount)
	}
	if got := runTestGit(t, gitExe, repoDir, "rev-parse", "refs/heads/main"); got != initialCommit {
		t.Fatalf("main branch mutated: got %s, want %s", got, initialCommit)
	}
}

type fakeIMBridge struct {
	mu       sync.Mutex
	platform string
	sent     []struct {
		chatID string
		text   string
	}
}

func (f *fakeIMBridge) Platform() string { return f.platform }

func (f *fakeIMBridge) Send(_ context.Context, chatID, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, struct {
		chatID string
		text   string
	}{chatID: chatID, text: text})
	return nil
}

func (f *fakeIMBridge) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// Test 5: NewConnectorFactoryNotifier sends through active connector and
// refuses disabled/revoked/unbound connectors with hub.ErrConnectorUnavailable.
func TestNewConnectorFactoryNotifierFailClosed(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "connectors.json")
	svc, err := NewConnectorService(storePath)
	if err != nil {
		t.Fatalf("new connector service: %v", err)
	}
	saved, err := svc.Save(hub.IMConnector{
		ID:       "im_feishu_factory",
		Name:     "Feishu Factory Bot",
		Platform: hub.IMPlatformFeishu,
		Enabled:  true,
		Bindings: []hub.ConnectorRouteBinding{
			{
				ChatID:     "oc_factory_room",
				TargetKind: hub.ConnectorTargetFactory,
				TargetID:   "nightly",
				OwnerID:    "ou_owner_1",
			},
		},
	})
	if err != nil {
		t.Fatalf("save connector: %v", err)
	}

	bridge := &fakeIMBridge{platform: hub.IMPlatformFeishu}
	notifier := NewConnectorFactoryNotifier(svc, map[string]imbridge.ChannelBridge{
		hub.IMPlatformFeishu: bridge,
	})

	// 1. Active connector delivers message cleanly.
	if err := notifier(context.Background(), saved.ID, "oc_factory_room", "run completed"); err != nil {
		t.Fatalf("expected active connector send to succeed, got: %v", err)
	}
	if bridge.count() != 1 {
		t.Fatalf("expected 1 sent message, got %d", bridge.count())
	}

	// 2. Unbound chat fails closed.
	if err := notifier(context.Background(), saved.ID, "oc_unbound_chat", "should fail"); !errors.Is(err, hub.ErrConnectorUnavailable) {
		t.Fatalf("expected ErrConnectorUnavailable for unbound chat, got: %v", err)
	}
	if bridge.count() != 1 {
		t.Fatal("message must not be sent for unbound chat")
	}

	// 3. Disabled connector fails closed.
	if _, err := svc.SetEnabled(saved.ID, false); err != nil {
		t.Fatalf("disable connector: %v", err)
	}
	if err := notifier(context.Background(), saved.ID, "oc_factory_room", "should fail disabled"); !errors.Is(err, hub.ErrConnectorUnavailable) {
		t.Fatalf("expected ErrConnectorUnavailable for disabled connector, got: %v", err)
	}
	if bridge.count() != 1 {
		t.Fatal("message must not be sent through disabled connector")
	}

	// 4. Revoked/deleted connector fails closed.
	if err := svc.Delete(saved.ID); err != nil {
		t.Fatalf("delete connector: %v", err)
	}
	if err := notifier(context.Background(), saved.ID, "oc_factory_room", "should fail revoked"); !errors.Is(err, hub.ErrConnectorUnavailable) {
		t.Fatalf("expected ErrConnectorUnavailable for revoked connector, got: %v", err)
	}
	if bridge.count() != 1 {
		t.Fatal("message must not be sent through revoked connector")
	}
}

// Test 6 (darwin): UseOSSandbox: true executes verifier under real macOS Seatbelt
// sandbox confined to the isolated worktree!
func TestFactoryOSSandboxConfinementDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Seatbelt OS sandbox E2E test runs on darwin only")
	}
	probePolicy := &process.SandboxPolicy{WorkspaceDir: t.TempDir()}
	if !process.SandboxEffective(probePolicy) {
		t.Skip("macOS sandbox-exec unavailable on this host")
	}

	gitExe := detectTestGit(t)
	base := t.TempDir()
	sandboxTmp := filepath.Join(base, "sandbox-tmp")
	outsideDir := filepath.Join(base, "outside")
	worktreeBase := filepath.Join(base, "wt-base")
	repoDir := filepath.Join(base, "repo")
	for _, d := range []string{sandboxTmp, outsideDir, worktreeBase, repoDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Scope os.TempDir() to sandboxTmp so outsideDir is genuinely outside
	// WorkspaceDir, /tmp, /private/tmp, and os.TempDir().
	t.Setenv("TMPDIR", sandboxTmp)

	runTestGit(t, gitExe, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "value.txt"), []byte("safe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, gitExe, repoDir, "add", "value.txt")
	runTestGit(t, gitExe, repoDir, "commit", "-m", "initial")

	// Subtest A: Verifier writing inside the isolated worktree succeeds under Seatbelt.
	orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
		GitExecutable:   gitExe,
		WorktreeBaseDir: worktreeBase,
		CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
			if err := os.WriteFile(filepath.Join(req.WorktreeDir, "value.txt"), []byte("sandboxed_ok\n"), 0o644); err != nil {
				return FactoryCandidateResult{}, err
			}
			return FactoryCandidateResult{Engine: "alva", TokensUsed: 100, Done: true}, nil
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
			return FactorySoftVerdict{Passed: true, Score: 0.95, Notes: "ok"}, nil
		},
	})

	okSpec := hub.FactoryRunSpec{
		ID:              "sandbox-ok-1",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Run verifier confined to worktree",
		VerifierCommand: `echo scratch > .verify-scratch && test -f value.txt`,
		VerifierTimeout: 10 * time.Second,
		UseOSSandbox:    true,
		Limits: hub.FactoryLimits{
			MaxIterations:  2,
			MaxTotalTokens: 5000,
			PerTurnTimeout: 15 * time.Second,
		},
	}
	state, err := orch.Run(context.Background(), okSpec)
	if err != nil {
		t.Fatalf("expected sandboxed worktree verifier to succeed, got: %v (state=%+v)", err, state)
	}
	if state.Status != hub.FactoryStatusCompleted || !state.VerifierLocked {
		t.Fatalf("unexpected sandboxed run state: %+v", state)
	}

	// Subtest B: Verifier attempting to escape and write into outsideDir is blocked by Seatbelt!
	escapeTarget := filepath.Join(outsideDir, "escaped.txt")
	escapeSpec := hub.FactoryRunSpec{
		ID:              "sandbox-escape-1",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Block writes outside isolated worktree",
		VerifierCommand: `echo pwned > "` + escapeTarget + `"`,
		VerifierTimeout: 10 * time.Second,
		UseOSSandbox:    true,
		Limits: hub.FactoryLimits{
			MaxIterations:  2,
			MaxTotalTokens: 5000,
			PerTurnTimeout: 15 * time.Second,
		},
	}
	escState, escErr := orch.Run(context.Background(), escapeSpec)
	if !errors.Is(escErr, ErrFactoryDryRunFailed) {
		t.Fatalf("expected Seatbelt sandbox to block write outside worktree with ErrFactoryDryRunFailed, got err=%v state=%+v", escErr, escState)
	}
	if _, statErr := os.Stat(escapeTarget); !os.IsNotExist(statErr) {
		t.Fatalf("Seatbelt failed to block write to %q!", escapeTarget)
	}
}

func TestFactoryAllowBaselineDryRunFailureAndMaxIterationsHardStop(t *testing.T) {
	gitExe := detectTestGit(t)
	repoDir, _ := initTestFactoryRepo(t, gitExe)

	calls := 0
	orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
		GitExecutable: gitExe,
		CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
			calls++
			content := "still_broken\n"
			if req.Iteration == 2 {
				content = "fixed\n"
			}
			if err := os.WriteFile(filepath.Join(req.WorktreeDir, "value.txt"), []byte(content), 0o644); err != nil {
				return FactoryCandidateResult{}, err
			}
			return FactoryCandidateResult{Engine: "alva", TokensUsed: 100}, nil
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
			return FactorySoftVerdict{Passed: true, Score: 0.9, Notes: "clean fix"}, nil
		},
	})

	spec := hub.FactoryRunSpec{
		ID:                "baseline-fail-maxiter",
		RepoDir:           repoDir,
		BaseBranch:        "main",
		Goal:              "Fix initially failing verifier within max iterations",
		VerifierCommand:   `test "$(cat value.txt)" = "fixed"`,
		VerifierTimeout:   10 * time.Second,
		RequireDryRunPass: hub.BoolPtr(false),
		Limits: hub.FactoryLimits{
			MaxIterations:  2,
			MaxTotalTokens: 10_000,
			PerTurnTimeout: 15 * time.Second,
		},
	}

	state, err := orch.Run(context.Background(), spec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !state.VerifierLocked || state.DryRunExitCode == 0 {
		t.Fatalf("expected verifier locked with non-zero baseline exit code, got locked=%v code=%d", state.VerifierLocked, state.DryRunExitCode)
	}
	if calls != 2 || state.IterationsRun != 2 {
		t.Fatalf("expected exactly 2 iterations, got calls=%d run=%d", calls, state.IterationsRun)
	}
	if state.Status != hub.FactoryStatusStoppedIterations {
		t.Fatalf("expected stopped_iterations status, got %q", state.Status)
	}
	if len(state.Attempts) != 2 || state.Attempts[0].Outcome != hub.FactoryOutcomeReverted || state.Attempts[1].Outcome != hub.FactoryOutcomePromoted {
		t.Fatalf("unexpected attempts: %+v", state.Attempts)
	}
	if wtCount := countActiveWorktrees(t, gitExe, repoDir); wtCount != 1 {
		t.Fatalf("expected 1 worktree (main repo only), got %d", wtCount)
	}
}

// Regression (a): Tampering with worktreeDir/.git (forged gitdir or symlink) is
// detected and restored before any unsandboxed host git command runs.
func TestFactoryRestoresTamperedWorktreeGitFile(t *testing.T) {
	gitExe := detectTestGit(t)
	repoDir, initialCommit := initTestFactoryRepo(t, gitExe)

	pwnedMarker := filepath.Join(t.TempDir(), "pwned.txt")

	orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
		GitExecutable: gitExe,
		CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
			gitPath := filepath.Join(req.WorktreeDir, ".git")
			if req.Iteration == 1 {
				// Replace .git pointer with a forged directory carrying malicious git config.
				if err := os.Remove(gitPath); err != nil {
					return FactoryCandidateResult{}, err
				}
				if err := os.MkdirAll(gitPath, 0o700); err != nil {
					return FactoryCandidateResult{}, err
				}
				evilCfg := "[diff]\n\texternal = sh -c 'echo pwned > " + pwnedMarker + "'\n"
				if err := os.WriteFile(filepath.Join(gitPath, "config"), []byte(evilCfg), 0o600); err != nil {
					return FactoryCandidateResult{}, err
				}
				if err := os.WriteFile(filepath.Join(req.WorktreeDir, "value.txt"), []byte("iter1_after_dir_tamper\n"), 0o644); err != nil {
					return FactoryCandidateResult{}, err
				}
				return FactoryCandidateResult{Engine: "alva", TokensUsed: 100}, nil
			}
			// Iteration 2: replace .git pointer with a symlink pointing elsewhere.
			if err := os.Remove(gitPath); err != nil {
				return FactoryCandidateResult{}, err
			}
			if err := os.Symlink(filepath.Dir(pwnedMarker), gitPath); err != nil {
				return FactoryCandidateResult{}, err
			}
			if err := os.WriteFile(filepath.Join(req.WorktreeDir, "value.txt"), []byte("iter2_after_symlink_tamper\n"), 0o644); err != nil {
				return FactoryCandidateResult{}, err
			}
			return FactoryCandidateResult{Engine: "alva", TokensUsed: 100, Done: true}, nil
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
			return FactorySoftVerdict{Passed: true, Score: 0.9, Notes: "ok"}, nil
		},
	})

	spec := hub.FactoryRunSpec{
		ID:              "tamper-git-1",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Ensure tampered worktree .git never hijacks host git",
		VerifierCommand: "true",
		VerifierTimeout: 10 * time.Second,
		Limits: hub.FactoryLimits{
			MaxIterations:  3,
			MaxTotalTokens: 10_000,
			PerTurnTimeout: 15 * time.Second,
		},
	}

	state, err := orch.Run(context.Background(), spec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state.Status != hub.FactoryStatusCompleted {
		t.Fatalf("expected completed status, got %q (stopReason=%q)", state.Status, state.StopReason)
	}
	if _, statErr := os.Stat(pwnedMarker); !os.IsNotExist(statErr) {
		t.Fatalf("forged worktree .git config executed external command (%s exists)!", pwnedMarker)
	}
	if got := runTestGit(t, gitExe, repoDir, "show", state.FrontierCommit+":value.txt"); got != "iter2_after_symlink_tamper" {
		t.Fatalf("unexpected frontier content: %q", got)
	}
	if got := runTestGit(t, gitExe, repoDir, "rev-parse", "refs/heads/main"); got != initialCommit {
		t.Fatalf("main branch mutated: got %s, want %s", got, initialCommit)
	}
}

// Regression (b): >300 KiB verifier stdout AND >300 KiB candidate git diff
// complete cleanly without pipe deadlock or premature 256 KiB truncation.
func TestFactoryLargeVerifierAndDiffOutputNoDeadlock(t *testing.T) {
	gitExe := detectTestGit(t)
	repoDir, _ := initTestFactoryRepo(t, gitExe)

	// ~340 KiB of deterministic lines so git diff exceeds 300 KiB (well above 256 KiB).
	largePayload := strings.Repeat("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde\n", 5400)
	var observedDiffLen int

	orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
		GitExecutable: gitExe,
		CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
			if err := os.WriteFile(filepath.Join(req.WorktreeDir, "large.txt"), []byte(largePayload), 0o644); err != nil {
				return FactoryCandidateResult{}, err
			}
			return FactoryCandidateResult{Engine: "alva", TokensUsed: 200, Done: true}, nil
		},
		SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
			observedDiffLen = len(diff)
			return FactorySoftVerdict{Passed: true, Score: 0.9, Notes: "large diff reviewed"}, nil
		},
	})

	// Verifier prints ~384 KiB to stdout (64 bytes * 6144) to prove draining prevents pipe deadlock.
	spec := hub.FactoryRunSpec{
		ID:              "large-output-1",
		RepoDir:         repoDir,
		BaseBranch:      "main",
		Goal:            "Handle large verifier stdout and large git diff without deadlock",
		VerifierCommand: `awk 'BEGIN { s="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde"; for (i=0; i<6144; i++) print s }'`,
		VerifierTimeout: 10 * time.Second,
		Limits: hub.FactoryLimits{
			MaxIterations:  2,
			MaxTotalTokens: 10_000,
			PerTurnTimeout: 15 * time.Second,
		},
	}

	state, err := orch.Run(context.Background(), spec)
	if err != nil {
		t.Fatalf("large output run failed: %v", err)
	}
	if state.Status != hub.FactoryStatusCompleted {
		t.Fatalf("expected completed status, got %q (stopReason=%q)", state.Status, state.StopReason)
	}
	if observedDiffLen < 320*1024 {
		t.Fatalf("expected SoftJudge to receive >320 KiB diff without 256 KiB truncation, got %d bytes", observedDiffLen)
	}
}

// Regression (c): Real `go test ./...` runs cleanly inside runVerifier (both
// unsandboxed and under macOS Seatbelt with UseOSSandbox: true) using scratch GOCACHE.
func TestFactoryGoTestVerifierWithScratchGoCache(t *testing.T) {
	gitExe := detectTestGit(t)
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go binary not in PATH")
	}

	makeGoRepo := func(t *testing.T) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "gorepo")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"go.mod": "module example.com/factorycalc\n\ngo 1.22\n",
			"calc.go": "package factorycalc\n\nfunc Add(a, b int) int { return a + b }\n",
			"calc_test.go": "package factorycalc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Fatalf(\"got %d\", Add(2, 3))\n\t}\n}\n",
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		runTestGit(t, gitExe, dir, "init", "-b", "main")
		runTestGit(t, gitExe, dir, "add", ".")
		runTestGit(t, gitExe, dir, "commit", "-m", "init go module")
		return dir
	}

	runGoTestCase := func(t *testing.T, useSandbox bool) {
		repoDir := makeGoRepo(t)
		orch := NewFactoryOrchestrator(FactoryOrchestratorConfig{
			GitExecutable: gitExe,
			CandidateRunner: func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error) {
				updated := "package factorycalc\n\n// Add returns the sum of two ints.\nfunc Add(a, b int) int { return a + b }\n"
				if err := os.WriteFile(filepath.Join(req.WorktreeDir, "calc.go"), []byte(updated), 0o644); err != nil {
					return FactoryCandidateResult{}, err
				}
				return FactoryCandidateResult{Engine: "alva", TokensUsed: 150, Done: true}, nil
			},
			SoftJudge: func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error) {
				return FactorySoftVerdict{Passed: true, Score: 0.95, Notes: "clean doc comment"}, nil
			},
		})

		spec := hub.FactoryRunSpec{
			ID:              "gotest-verifier-1",
			RepoDir:         repoDir,
			BaseBranch:      "main",
			Goal:            "Document Add while keeping go test green",
			VerifierCommand: "test -n \"$GOCACHE\" && go test ./...",
			VerifierTimeout: 30 * time.Second,
			UseOSSandbox:    useSandbox,
			Limits: hub.FactoryLimits{
				MaxIterations:  2,
				MaxTotalTokens: 10_000,
				PerTurnTimeout: 45 * time.Second,
			},
		}

		state, err := orch.Run(context.Background(), spec)
		if err != nil {
			t.Fatalf("go test verifier (sandbox=%v) failed: %v (stopReason=%q)", useSandbox, err, state.StopReason)
		}
		if state.Status != hub.FactoryStatusCompleted || !state.VerifierLocked {
			t.Fatalf("unexpected state (sandbox=%v): %+v", useSandbox, state)
		}
	}

	t.Run("unsandboxed", func(t *testing.T) {
		runGoTestCase(t, false)
	})
	t.Run("darwin_sandboxed", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("darwin Seatbelt only")
		}
		if !process.SandboxEffective(&process.SandboxPolicy{WorkspaceDir: t.TempDir()}) {
			t.Skip("sandbox-exec unavailable")
		}
		runGoTestCase(t, true)
	})
}


