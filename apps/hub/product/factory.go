package product

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/imbridge"
	"github.com/QuincySx/Alva/platform/system/process"
)

const (
	factoryMaxDiffBytes       = 512 << 10 // 512 KiB max diff sent to SoftJudge
	factoryMaxOutputBytes     = 256 << 10 // 256 KiB per stdout/stderr capture
	factoryMaxPriorLessons    = 20
	factoryGitCommandTimeout  = 30 * time.Second
	factoryCleanupTimeout     = 15 * time.Second
	factoryNotifyTimeout      = 15 * time.Second
)

// ErrFactoryDryRunFailed indicates that the host verifier failed its initial
// dry-run self-check inside an isolated worktree before iteration 1.
var ErrFactoryDryRunFailed = errors.New("factory verifier dry-run failed")

// FactoryCandidateRequest provides the isolated worktree and accumulated
// context for one evolutionary search candidate turn.
type FactoryCandidateRequest struct {
	RunID          string
	Iteration      int
	WorktreeDir    string
	Goal           string
	FrontierCommit string
	PriorLessons   []string
}

// FactoryCandidateResult summarizes one candidate execution inside the worktree.
type FactoryCandidateResult struct {
	Engine     string
	Summary    string
	TokensUsed int64 // input (including cache) + output tokens
	Done       bool  // optional signal that the objective is fully satisfied
}

// FactoryCandidateRunner executes one candidate edit inside an isolated Git
// worktree. Injectable so tests require zero real LLM calls.
type FactoryCandidateRunner func(ctx context.Context, req FactoryCandidateRequest) (FactoryCandidateResult, error)

// FactorySoftVerdict is the read-only blind reviewer judgment on a candidate diff.
type FactorySoftVerdict struct {
	Passed bool
	Score  float64
	Notes  string
}

// FactorySoftJudge performs a read-only blind review of `git diff frontier..candidate`
// against the natural-language goal.
type FactorySoftJudge func(ctx context.Context, diff string, goal string) (FactorySoftVerdict, error)

// FactoryNotifier dispatches an asynchronous completion or hard-stop summary to
// a bound global IM connector chat.
type FactoryNotifier func(ctx context.Context, connectorID, chatID, message string) error

// NewConnectorFactoryNotifier builds a Fail-Closed FactoryNotifier backed by
// ConnectorService and registered imbridge.ChannelBridge senders. It resolves
// the exact connector + chatID binding first so disabled, revoked, or missing
// connectors fail loudly with hub.ErrConnectorUnavailable instead of sending or
// silently falling back.
func NewConnectorFactoryNotifier(svc *ConnectorService, senders map[string]imbridge.ChannelBridge) FactoryNotifier {
	return func(ctx context.Context, connectorID, chatID, message string) error {
		cid := strings.TrimSpace(connectorID)
		chat := strings.TrimSpace(chatID)
		if svc == nil {
			return &hub.ConnectorUnavailableError{
				ConnectorID: cid,
				Status:      hub.ConnectorStatusMissing,
				Detail:      "connector service unavailable",
			}
		}
		resolved, err := svc.ResolveBinding(cid, chat)
		if err != nil {
			return err
		}
		var bridge imbridge.ChannelBridge
		if senders != nil {
			if b, ok := senders[resolved.ConnectorID]; ok && b != nil {
				bridge = b
			} else if b, ok := senders[resolved.Platform]; ok && b != nil {
				bridge = b
			}
		}
		if bridge == nil {
			return &hub.ConnectorUnavailableError{
				ConnectorID: resolved.ConnectorID,
				Status:      hub.ConnectorStatusMissing,
				Detail:      fmt.Sprintf("no active sender registered for platform %q", resolved.Platform),
			}
		}
		return bridge.Send(ctx, resolved.Binding.ChatID, message)
	}
}

// FactoryOrchestratorConfig configures injectable collaborators and runtime hooks
// for FactoryOrchestrator.
type FactoryOrchestratorConfig struct {
	CandidateRunner FactoryCandidateRunner
	SoftJudge       FactorySoftJudge
	Notifier        FactoryNotifier
	GitExecutable   string
	WorktreeBaseDir string
	Now             func() time.Time
	OnBoardUpdate   func(hub.FactoryBoardState)
}

// FactoryOrchestrator executes headless Software Factory overnight verification
// and evolutionary search runs with isolated Git worktrees, verifier dry-run
// locking, dual-gate judging, Git mechanical ratchet, 3 hard stop gates, atomic
// board persistence, and IM summary notifications.
type FactoryOrchestrator struct {
	cfg FactoryOrchestratorConfig
}

// NewFactoryOrchestrator creates a new FactoryOrchestrator.
func NewFactoryOrchestrator(cfg FactoryOrchestratorConfig) *FactoryOrchestrator {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &FactoryOrchestrator{cfg: cfg}
}

// LoadFactoryBoard reads the persisted `.alva/factory-board.json` ledger from repoDir.
func LoadFactoryBoard(repoDir string) (hub.FactoryBoardState, error) {
	raw, err := os.ReadFile(hub.FactoryBoardPath(repoDir))
	if err != nil {
		return hub.FactoryBoardState{}, err
	}
	var state hub.FactoryBoardState
	if err := json.Unmarshal(raw, &state); err != nil {
		return hub.FactoryBoardState{}, fmt.Errorf("decode factory board: %w", err)
	}
	return state, nil
}

// Run executes a full Software Factory run from dry-run verifier lock through
// iterative dual-gate ratcheting until completion or one of the 3 hard stops.
func (o *FactoryOrchestrator) Run(ctx context.Context, rawSpec hub.FactoryRunSpec) (hub.FactoryBoardState, error) {
	if o == nil {
		return hub.FactoryBoardState{}, errors.New("factory orchestrator is nil")
	}
	if o.cfg.CandidateRunner == nil {
		return hub.FactoryBoardState{}, errors.New("factory candidate runner is required")
	}
	if o.cfg.SoftJudge == nil {
		return hub.FactoryBoardState{}, errors.New("factory soft judge is required")
	}
	if err := rawSpec.Validate(); err != nil {
		return hub.FactoryBoardState{}, err
	}
	spec := rawSpec.Normalize()

	gitExe, err := o.resolveGitExecutable(ctx)
	if err != nil {
		return hub.FactoryBoardState{}, err
	}

	repoDir, err := canonicalizeDir(spec.RepoDir)
	if err != nil {
		return hub.FactoryBoardState{}, fmt.Errorf("resolve factory repoDir: %w", err)
	}
	spec.RepoDir = repoDir

	tmpParent, err := os.MkdirTemp(strings.TrimSpace(o.cfg.WorktreeBaseDir), "alva-factory-*")
	if err != nil {
		return hub.FactoryBoardState{}, fmt.Errorf("create factory temp root: %w", err)
	}
	if resolvedTmp, err := filepath.EvalSymlinks(tmpParent); err == nil {
		tmpParent = filepath.Clean(resolvedTmp)
	}
	verifierCacheDir := filepath.Join(tmpParent, "cache")
	if err := os.MkdirAll(verifierCacheDir, 0o700); err != nil {
		_ = os.RemoveAll(tmpParent)
		return hub.FactoryBoardState{}, fmt.Errorf("create verifier cache dir: %w", err)
	}
	hooksPath := "/dev/null"
	var hooksDir string
	if runtime.GOOS == "windows" {
		hooksDir = filepath.Join(tmpParent, "hooks")
		if err := os.MkdirAll(hooksDir, 0o700); err != nil {
			_ = os.RemoveAll(tmpParent)
			return hub.FactoryBoardState{}, fmt.Errorf("create empty hooks dir: %w", err)
		}
		hooksPath = hooksDir
	}

	runner := &factoryGit{
		exe:       gitExe,
		hooksPath: hooksPath,
	}

	baseCommit, err := runner.resolveBranchCommit(ctx, repoDir, spec.BaseBranch)
	if err != nil {
		_ = os.RemoveAll(tmpParent)
		return hub.FactoryBoardState{}, fmt.Errorf("resolve base branch %q: %w", spec.BaseBranch, err)
	}

	now := o.cfg.Now().UTC()
	state := hub.FactoryBoardState{
		Version:         hub.FactoryBoardVersion,
		RunID:           spec.ID,
		Goal:            spec.Goal,
		BaseBranch:      spec.BaseBranch,
		BaseCommit:      baseCommit,
		Status:          hub.FactoryStatusPending,
		VerifierCommand: spec.VerifierCommand,
		VerifierLocked:  false,
		FrontierCommit:  baseCommit,
		Limits:          spec.Limits,
		StartedAt:       now,
		UpdatedAt:       now,
	}
	if err := o.persistBoard(repoDir, state); err != nil {
		_ = os.RemoveAll(tmpParent)
		return state.Clone(), err
	}

	worktreeDir := filepath.Join(tmpParent, "wt")
	if err := runner.addDetachedWorktree(ctx, repoDir, worktreeDir, baseCommit); err != nil {
		_ = os.RemoveAll(tmpParent)
		state.Status = hub.FactoryStatusFailed
		state.StopReason = "create isolated worktree failed: " + err.Error()
		finished := o.cfg.Now().UTC()
		state.UpdatedAt = finished
		state.FinishedAt = &finished
		_ = o.persistBoard(repoDir, state)
		return state.Clone(), err
	}
	if resolvedWT, err := filepath.EvalSymlinks(worktreeDir); err == nil {
		worktreeDir = filepath.Clean(resolvedWT)
	}
	if err := runner.pinWorktreeGitFile(worktreeDir); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), factoryCleanupTimeout)
		_ = runner.removeWorktree(cleanupCtx, repoDir, worktreeDir)
		_ = runner.pruneWorktrees(cleanupCtx, repoDir)
		cancel()
		_ = os.RemoveAll(tmpParent)
		state.Status = hub.FactoryStatusFailed
		state.StopReason = "pin isolated worktree .git file failed: " + err.Error()
		finished := o.cfg.Now().UTC()
		state.UpdatedAt = finished
		state.FinishedAt = &finished
		_ = o.persistBoard(repoDir, state)
		return state.Clone(), err
	}

	// Always remove the isolated worktree using a fresh cleanup context so
	// cancellation or per-turn timeouts never leak worktrees.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), factoryCleanupTimeout)
		defer cancel()
		_ = runner.removeWorktree(cleanupCtx, repoDir, worktreeDir)
		_ = runner.pruneWorktrees(cleanupCtx, repoDir)
		_ = os.RemoveAll(tmpParent)
	}()

	vCfg := verifierRuntime{
		worktreeDir: worktreeDir,
		cacheDir:    verifierCacheDir,
		hooksDir:    hooksDir,
	}

	state.Status = hub.FactoryStatusRunning
	state.UpdatedAt = o.cfg.Now().UTC()
	if err := o.persistBoard(repoDir, state); err != nil {
		return state.Clone(), err
	}

	// Step 1: Host Verifier Dry-Run Lock inside isolated worktree (never main repo!).
	dryRes := o.runVerifier(ctx, vCfg, spec.VerifierCommand, spec.VerifierTimeout, spec.UseOSSandbox)
	state.DryRunExitCode = dryRes.exitCode
	if ctx.Err() != nil {
		state.Status = hub.FactoryStatusCanceled
		state.StopReason = "run canceled during verifier dry-run: " + ctx.Err().Error()
		o.finalizeAndNotify(repoDir, spec, &state)
		return state.Clone(), ctx.Err()
	}
	if dryRes.infraErr != nil {
		state.Status = hub.FactoryStatusFailed
		state.StopReason = fmt.Sprintf("verifier dry-run error: %s", truncateSummary(dryRes.infraErr.Error()))
		o.finalizeAndNotify(repoDir, spec, &state)
		return state.Clone(), fmt.Errorf("%w: %w", ErrFactoryDryRunFailed, dryRes.infraErr)
	}
	if dryRes.timedOut {
		state.Status = hub.FactoryStatusFailed
		state.StopReason = fmt.Sprintf("verifier dry-run timed out after %s", spec.VerifierTimeout)
		o.finalizeAndNotify(repoDir, spec, &state)
		return state.Clone(), fmt.Errorf("%w: timed out after %s", ErrFactoryDryRunFailed, spec.VerifierTimeout)
	}
	if spec.MustPassDryRun() && dryRes.exitCode != 0 {
		state.Status = hub.FactoryStatusFailed
		state.StopReason = fmt.Sprintf("verifier dry-run failed (exit %d): %s", dryRes.exitCode, dryRes.summary)
		o.finalizeAndNotify(repoDir, spec, &state)
		return state.Clone(), fmt.Errorf("%w (exit %d): %s", ErrFactoryDryRunFailed, dryRes.exitCode, dryRes.summary)
	}

	// Lock verifier and scrub any dry-run scratch files from the isolated worktree.
	state.VerifierLocked = true
	state.UpdatedAt = o.cfg.Now().UTC()
	if err := runner.resetAndClean(ctx, worktreeDir, state.FrontierCommit); err != nil {
		state.Status = hub.FactoryStatusFailed
		state.StopReason = "clean worktree after dry-run failed: " + err.Error()
		o.finalizeAndNotify(repoDir, spec, &state)
		return state.Clone(), err
	}
	if err := o.persistBoard(repoDir, state); err != nil {
		return state.Clone(), err
	}

	// Step 2: Evolutionary ratchet loop enforcing all 3 hard stop gates.
	var priorLessons []string
	var runErr error

	for {
		if ctx.Err() != nil {
			state.Status = hub.FactoryStatusCanceled
			state.StopReason = "run canceled: " + ctx.Err().Error()
			runErr = ctx.Err()
			break
		}
		// Hard Stop Gate 1: Token budget cutoff (refuse next model turn, preserve state).
		if state.TotalTokens >= spec.Limits.MaxTotalTokens {
			state.Status = hub.FactoryStatusStoppedBudget
			state.StopReason = fmt.Sprintf("token budget reached (%d / %d tokens)", state.TotalTokens, spec.Limits.MaxTotalTokens)
			break
		}
		// Hard Stop Gate 2: Maximum iterations cutoff.
		if state.IterationsRun >= spec.Limits.MaxIterations {
			state.Status = hub.FactoryStatusStoppedIterations
			state.StopReason = fmt.Sprintf("max iterations reached (%d / %d)", state.IterationsRun, spec.Limits.MaxIterations)
			break
		}

		iter := state.IterationsRun + 1
		attemptID := hub.FactoryAttemptID(spec.ID, iter)
		branchRef := hub.FactoryAttemptRef(spec.ID, iter)
		startedAt := o.cfg.Now().UTC()

		attempt := hub.FactoryAttempt{
			ID:        attemptID,
			Iteration: iter,
			StartedAt: startedAt,
		}

		// Ensure isolated worktree starts strictly at FrontierCommit.
		if err := runner.resetAndClean(ctx, worktreeDir, state.FrontierCommit); err != nil {
			state.Status = hub.FactoryStatusFailed
			state.StopReason = "reset worktree before iteration failed: " + err.Error()
			runErr = err
			break
		}

		// Hard Stop Gate 3: Per-turn timeout wrapping candidate + dual gates.
		turnCtx, turnCancel := context.WithTimeout(ctx, spec.Limits.PerTurnTimeout)
		candRes, candErr := o.cfg.CandidateRunner(turnCtx, FactoryCandidateRequest{
			RunID:          spec.ID,
			Iteration:      iter,
			WorktreeDir:    worktreeDir,
			Goal:           spec.Goal,
			FrontierCommit: state.FrontierCommit,
			PriorLessons:   slices.Clone(priorLessons),
		})

		attempt.Engine = strings.TrimSpace(candRes.Engine)
		if candRes.TokensUsed > 0 {
			attempt.TokensUsed = candRes.TokensUsed
			state.TotalTokens += candRes.TokensUsed
		}
		state.IterationsRun = iter

		if ctx.Err() != nil {
			turnCancel()
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.Lesson = "iteration canceled"
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			state.Status = hub.FactoryStatusCanceled
			state.StopReason = "run canceled: " + ctx.Err().Error()
			runErr = ctx.Err()
			_ = o.persistBoard(repoDir, state)
			break
		}
		if errors.Is(candErr, context.DeadlineExceeded) || errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
			turnCancel()
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.Lesson = fmt.Sprintf("per-turn timeout (%s) exceeded during candidate execution", spec.Limits.PerTurnTimeout)
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			state.Status = hub.FactoryStatusStoppedTimeout
			state.StopReason = fmt.Sprintf("per-turn timeout (%s) exceeded on iteration %d", spec.Limits.PerTurnTimeout, iter)
			_ = o.persistBoard(repoDir, state)
			break
		}
		if candErr != nil {
			turnCancel()
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.Lesson = fmt.Sprintf("iteration %d failed: %s", iter, truncateSummary(candErr.Error()))
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			priorLessons = appendBoundedLesson(priorLessons, attempt.Lesson)
			state.UpdatedAt = o.cfg.Now().UTC()
			_ = runner.resetAndClean(ctx, worktreeDir, state.FrontierCommit)
			if err := o.persistBoard(repoDir, state); err != nil {
				runErr = err
				break
			}
			continue
		}

		// Snapshot candidate edits inside the isolated worktree.
		candidateCommit, changed, snapErr := runner.snapshotCandidate(turnCtx, worktreeDir, state.FrontierCommit, attemptID)
		if ctx.Err() != nil {
			turnCancel()
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.Lesson = "iteration canceled while snapshotting candidate"
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			state.Status = hub.FactoryStatusCanceled
			state.StopReason = "run canceled: " + ctx.Err().Error()
			runErr = ctx.Err()
			_ = o.persistBoard(repoDir, state)
			break
		}
		if errors.Is(snapErr, context.DeadlineExceeded) || errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
			turnCancel()
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.Lesson = fmt.Sprintf("per-turn timeout (%s) exceeded while snapshotting candidate", spec.Limits.PerTurnTimeout)
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			state.Status = hub.FactoryStatusStoppedTimeout
			state.StopReason = fmt.Sprintf("per-turn timeout (%s) exceeded on iteration %d", spec.Limits.PerTurnTimeout, iter)
			_ = o.persistBoard(repoDir, state)
			break
		}
		if snapErr != nil {
			turnCancel()
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.Lesson = fmt.Sprintf("iteration %d snapshot error: %s", iter, truncateSummary(snapErr.Error()))
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			priorLessons = appendBoundedLesson(priorLessons, attempt.Lesson)
			state.UpdatedAt = o.cfg.Now().UTC()
			_ = runner.resetAndClean(ctx, worktreeDir, state.FrontierCommit)
			if err := o.persistBoard(repoDir, state); err != nil {
				runErr = err
				break
			}
			continue
		}
		if !changed {
			turnCancel()
			attempt.CommitSHA = state.FrontierCommit
			attempt.Outcome = hub.FactoryOutcomeSkipped
			attempt.Lesson = fmt.Sprintf("iteration %d skipped: candidate produced no changes", iter)
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			priorLessons = appendBoundedLesson(priorLessons, attempt.Lesson)
			state.UpdatedAt = o.cfg.Now().UTC()
			if err := o.persistBoard(repoDir, state); err != nil {
				runErr = err
				break
			}
			continue
		}

		// Archive every candidate commit to hidden ref `refs/alva/attempts/<id>` BEFORE deciding.
		if err := runner.updateRef(turnCtx, repoDir, branchRef, candidateCommit); err != nil {
			turnCancel()
			attempt.CommitSHA = candidateCommit
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.Lesson = "archive attempt ref failed: " + truncateSummary(err.Error())
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			state.Status = hub.FactoryStatusFailed
			state.StopReason = attempt.Lesson
			runErr = err
			_ = o.persistBoard(repoDir, state)
			break
		}
		attempt.CommitSHA = candidateCommit
		attempt.BranchRef = branchRef

		// Gate 1 (Hard Gate): Host Verifier Command inside isolated worktree.
		vRes := o.runVerifier(turnCtx, vCfg, spec.VerifierCommand, spec.VerifierTimeout, spec.UseOSSandbox)
		if ctx.Err() != nil {
			turnCancel()
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.HardGateExitCode = vRes.exitCode
			attempt.HardGateSummary = vRes.summary
			attempt.Lesson = "iteration canceled during verifier"
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			state.Status = hub.FactoryStatusCanceled
			state.StopReason = "run canceled: " + ctx.Err().Error()
			runErr = ctx.Err()
			_ = o.persistBoard(repoDir, state)
			break
		}
		if errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
			turnCancel()
			attempt.Outcome = hub.FactoryOutcomeFailed
			attempt.HardGateExitCode = vRes.exitCode
			attempt.HardGateSummary = vRes.summary
			attempt.Lesson = fmt.Sprintf("per-turn timeout (%s) exceeded during verifier", spec.Limits.PerTurnTimeout)
			attempt.FinishedAt = o.cfg.Now().UTC()
			state.Attempts = append(state.Attempts, attempt)
			state.Status = hub.FactoryStatusStoppedTimeout
			state.StopReason = fmt.Sprintf("per-turn timeout (%s) exceeded on iteration %d", spec.Limits.PerTurnTimeout, iter)
			_ = o.persistBoard(repoDir, state)
			break
		}

		attempt.HardGateExitCode = vRes.exitCode
		if vRes.infraErr != nil {
			attempt.HardGatePassed = false
			attempt.HardGateSummary = truncateSummary(vRes.infraErr.Error())
		} else if vRes.timedOut {
			attempt.HardGatePassed = false
			attempt.HardGateSummary = fmt.Sprintf("verifier timed out after %s", spec.VerifierTimeout)
		} else {
			attempt.HardGatePassed = vRes.exitCode == 0
			attempt.HardGateSummary = vRes.summary
		}

		// Gate 2 (Soft Gate): Blind read-only review on `git diff frontier..candidate`.
		if attempt.HardGatePassed {
			diffText, diffErr := runner.diffCommits(turnCtx, worktreeDir, state.FrontierCommit, candidateCommit)
			if diffErr != nil {
				if ctx.Err() != nil {
					turnCancel()
					attempt.Outcome = hub.FactoryOutcomeFailed
					attempt.Lesson = "iteration canceled while computing diff"
					attempt.FinishedAt = o.cfg.Now().UTC()
					state.Attempts = append(state.Attempts, attempt)
					state.Status = hub.FactoryStatusCanceled
					state.StopReason = "run canceled: " + ctx.Err().Error()
					runErr = ctx.Err()
					_ = o.persistBoard(repoDir, state)
					break
				}
				attempt.SoftGatePassed = false
				attempt.SoftGateNotes = "diff generation failed: " + truncateSummary(diffErr.Error())
			} else {
				verdict, judgeErr := o.cfg.SoftJudge(turnCtx, diffText, spec.Goal)
				if ctx.Err() != nil {
					turnCancel()
					attempt.Outcome = hub.FactoryOutcomeFailed
					attempt.Lesson = "iteration canceled during soft gate review"
					attempt.FinishedAt = o.cfg.Now().UTC()
					state.Attempts = append(state.Attempts, attempt)
					state.Status = hub.FactoryStatusCanceled
					state.StopReason = "run canceled: " + ctx.Err().Error()
					runErr = ctx.Err()
					_ = o.persistBoard(repoDir, state)
					break
				}
				if errors.Is(judgeErr, context.DeadlineExceeded) || errors.Is(turnCtx.Err(), context.DeadlineExceeded) {
					turnCancel()
					attempt.Outcome = hub.FactoryOutcomeFailed
					attempt.Lesson = fmt.Sprintf("per-turn timeout (%s) exceeded during soft gate review", spec.Limits.PerTurnTimeout)
					attempt.FinishedAt = o.cfg.Now().UTC()
					state.Attempts = append(state.Attempts, attempt)
					state.Status = hub.FactoryStatusStoppedTimeout
					state.StopReason = fmt.Sprintf("per-turn timeout (%s) exceeded on iteration %d", spec.Limits.PerTurnTimeout, iter)
					_ = o.persistBoard(repoDir, state)
					break
				}
				if judgeErr != nil {
					attempt.SoftGatePassed = false
					attempt.SoftGateNotes = "soft judge error: " + truncateSummary(judgeErr.Error())
				} else {
					attempt.SoftGatePassed = verdict.Passed
					attempt.SoftGateScore = verdict.Score
					attempt.SoftGateNotes = truncateSummary(verdict.Notes)
				}
			}
		} else {
			attempt.SoftGatePassed = false
			attempt.SoftGateNotes = "skipped: hard gate failed"
		}

		turnCancel()

		// Mechanical Ratchet: promote ONLY when BOTH hard gate AND soft gate pass.
		promoted := attempt.HardGatePassed && attempt.SoftGatePassed
		if promoted {
			attempt.Outcome = hub.FactoryOutcomePromoted
			state.FrontierCommit = candidateCommit
			_ = runner.resetAndClean(ctx, worktreeDir, state.FrontierCommit)
		} else {
			attempt.Outcome = hub.FactoryOutcomeReverted
			if !attempt.HardGatePassed {
				attempt.Lesson = fmt.Sprintf("iteration %d reverted (ref %s): hard gate failed (exit %d): %s",
					iter, branchRef, attempt.HardGateExitCode, attempt.HardGateSummary)
			} else {
				attempt.Lesson = fmt.Sprintf("iteration %d reverted (ref %s): soft gate rejected (score %.2f): %s",
					iter, branchRef, attempt.SoftGateScore, attempt.SoftGateNotes)
			}
			attempt.Lesson = truncateSummary(attempt.Lesson)
			priorLessons = appendBoundedLesson(priorLessons, attempt.Lesson)
			if err := runner.resetAndClean(ctx, worktreeDir, state.FrontierCommit); err != nil {
				attempt.FinishedAt = o.cfg.Now().UTC()
				state.Attempts = append(state.Attempts, attempt)
				state.Status = hub.FactoryStatusFailed
				state.StopReason = "revert worktree to frontier failed: " + err.Error()
				runErr = err
				_ = o.persistBoard(repoDir, state)
				break
			}
		}

		attempt.FinishedAt = o.cfg.Now().UTC()
		state.Attempts = append(state.Attempts, attempt)
		state.UpdatedAt = o.cfg.Now().UTC()
		if err := o.persistBoard(repoDir, state); err != nil {
			runErr = err
			break
		}

		if promoted && candRes.Done {
			state.Status = hub.FactoryStatusCompleted
			state.StopReason = fmt.Sprintf("goal completed and promoted at %s", factoryShortSHA(candidateCommit))
			break
		}
	}

	o.finalizeAndNotify(repoDir, spec, &state)
	return state.Clone(), runErr
}

func (o *FactoryOrchestrator) finalizeAndNotify(repoDir string, spec hub.FactoryRunSpec, state *hub.FactoryBoardState) {
	now := o.cfg.Now().UTC()
	state.UpdatedAt = now
	state.FinishedAt = &now
	_ = o.persistBoard(repoDir, *state)

	if spec.NotifyConnectorID == "" || o.cfg.Notifier == nil {
		return
	}
	notifyCtx, cancel := context.WithTimeout(context.Background(), factoryNotifyTimeout)
	defer cancel()
	msg := formatFactorySummary(*state)
	if err := o.cfg.Notifier(notifyCtx, spec.NotifyConnectorID, spec.NotifyChatID, msg); err != nil {
		state.NotifyError = truncateSummary(err.Error())
		state.UpdatedAt = o.cfg.Now().UTC()
		_ = o.persistBoard(repoDir, *state)
	}
}

func formatFactorySummary(state hub.FactoryBoardState) string {
	promoted := 0
	reverted := 0
	for _, a := range state.Attempts {
		switch a.Outcome {
		case hub.FactoryOutcomePromoted:
			promoted++
		case hub.FactoryOutcomeReverted:
			reverted++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Alva Factory] run=%s status=%s", state.RunID, state.Status)
	if state.StopReason != "" {
		fmt.Fprintf(&b, " reason=%s", state.StopReason)
	}
	fmt.Fprintf(&b, "\niterations=%d/%d tokens=%d/%d promoted=%d reverted=%d frontier=%s",
		state.IterationsRun, state.Limits.MaxIterations,
		state.TotalTokens, state.Limits.MaxTotalTokens,
		promoted, reverted, factoryShortSHA(state.FrontierCommit))
	return b.String()
}

func (o *FactoryOrchestrator) persistBoard(repoDir string, state hub.FactoryBoardState) error {
	if err := writeFactoryBoardAtomic(repoDir, state); err != nil {
		return err
	}
	if o.cfg.OnBoardUpdate != nil {
		o.cfg.OnBoardUpdate(state.Clone())
	}
	return nil
}

func writeFactoryBoardAtomic(repoDir string, state hub.FactoryBoardState) error {
	boardPath := hub.FactoryBoardPath(repoDir)
	dir := filepath.Dir(boardPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create factory board dir: %w", err)
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode factory board: %w", err)
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, ".factory-board-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp factory board: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, boardPath); err != nil {
		return fmt.Errorf("replace factory board: %w", err)
	}
	cleanup = false
	return nil
}

type verifierRuntime struct {
	worktreeDir string
	cacheDir    string
	hooksDir    string
}

type verifierExecResult struct {
	exitCode int
	summary  string
	timedOut bool
	infraErr error
}

func (o *FactoryOrchestrator) runVerifier(ctx context.Context, vCfg verifierRuntime, command string, timeout time.Duration, useSandbox bool) verifierExecResult {
	vCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	homeDir, _ := os.UserHomeDir()
	var sandbox *process.SandboxPolicy
	if useSandbox {
		denyReads := process.DefaultSensitiveReadDenies(homeDir)
		// Block sandboxed verifier processes from reading/modifying the
		// worktree's .git pointer (and any hooks dir on non-Unix) so they
		// cannot hijack subsequent unsandboxed host git commands.
		denyReads = append(denyReads, filepath.Join(vCfg.worktreeDir, ".git"))
		if vCfg.hooksDir != "" {
			denyReads = append(denyReads, vCfg.hooksDir)
		}
		var writableDirs []string
		if vCfg.cacheDir != "" {
			writableDirs = append(writableDirs, vCfg.cacheDir)
		}
		sandbox = &process.SandboxPolicy{
			WorkspaceDir:          vCfg.worktreeDir,
			WritableDirs:          writableDirs,
			DenyReadDirs:          denyReads,
			AllowNetwork:          false,
			FallbackIfUnavailable: false,
		}
	}

	env := make(map[string]string, 8)
	if pathVal := sanitizeEnvValue(os.Getenv("PATH"), 4096); pathVal != "" {
		env["PATH"] = pathVal
	}
	if tmpVal := sanitizeEnvValue(os.Getenv("TMPDIR"), 1024); tmpVal != "" {
		env["TMPDIR"] = tmpVal
	}
	if homeVal := sanitizeEnvValue(homeDir, 1024); homeVal != "" {
		env["HOME"] = homeVal
	}
	if gopathVal := sanitizeEnvValue(os.Getenv("GOPATH"), 1024); gopathVal != "" {
		env["GOPATH"] = gopathVal
	}
	if gomodVal := sanitizeEnvValue(os.Getenv("GOMODCACHE"), 1024); gomodVal != "" {
		env["GOMODCACHE"] = gomodVal
	}
	if useSandbox {
		// Under OS sandbox, host $HOME caches are read-only; direct Go build
		// cache to the dedicated writable scratch directory outside worktree.
		if vCfg.cacheDir != "" {
			env["GOCACHE"] = vCfg.cacheDir
		}
	} else if gocacheVal := sanitizeEnvValue(os.Getenv("GOCACHE"), 1024); gocacheVal != "" {
		env["GOCACHE"] = gocacheVal
	} else if vCfg.cacheDir != "" {
		env["GOCACHE"] = vCfg.cacheDir
	}

	shellBin := "/bin/sh"
	shellArgs := []string{"-c", command}
	if runtime.GOOS == "windows" {
		shellBin = "cmd.exe"
		shellArgs = []string{"/C", command}
	}

	code, stdout, stderr, timedOut, err := runManagedProcess(vCtx, process.Config{
		Command: shellBin,
		Args:    shellArgs,
		Cwd:     vCfg.worktreeDir,
		Env:     env,
		Sandbox: sandbox,
	}, factoryMaxOutputBytes)
	if err != nil {
		return verifierExecResult{
			exitCode: code,
			timedOut: timedOut,
			infraErr: err,
			summary:  summarizeCommandOutput(stdout, stderr),
		}
	}
	if timedOut {
		return verifierExecResult{
			exitCode: code,
			timedOut: true,
			summary:  summarizeCommandOutput(stdout, stderr),
		}
	}
	return verifierExecResult{
		exitCode: code,
		summary:  summarizeCommandOutput(stdout, stderr),
	}
}

func readBoundedAndDrain(r io.Reader, limit int) []byte {
	if limit < 0 {
		limit = 0
	}
	data, _ := io.ReadAll(io.LimitReader(r, int64(limit)))
	_, _ = io.Copy(io.Discard, r)
	return data
}

func runManagedProcess(ctx context.Context, cfg process.Config, maxCaptureBytes int) (exitCode int, stdout, stderr []byte, timedOut bool, err error) {
	child, startErr := process.Start(cfg)
	if startErr != nil {
		return -1, nil, nil, false, startErr
	}
	_ = child.Stdin.Close()

	stop := context.AfterFunc(ctx, child.BeginClose)
	defer stop()

	outCh := make(chan []byte, 1)
	errCh := make(chan []byte, 1)
	go func() {
		outCh <- readBoundedAndDrain(child.Stdout, maxCaptureBytes)
	}()
	go func() {
		errCh <- readBoundedAndDrain(child.Stderr, maxCaptureBytes)
	}()

	// Await pipe EOF (or BeginClose on ctx cancel/timeout) BEFORE child.Wait,
	// because Process.Wait invokes BeginClose which closes Stdout/Stderr as soon
	// as the leader exits and would otherwise race/truncate unread buffered output.
	stdout = <-outCh
	stderr = <-errCh

	var waitErr error
	if ctx.Err() == nil {
		waitErr = child.Wait(ctx)
	}

	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cleanupCancel()
	_ = child.Close(cleanupCtx)

	code, exited := child.ExitCode()
	if !exited {
		code = -1
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return code, stdout, stderr, true, nil
	}
	if ctx.Err() != nil {
		return code, stdout, stderr, false, ctx.Err()
	}
	if waitErr != nil && !exited {
		return code, stdout, stderr, false, waitErr
	}
	return code, stdout, stderr, false, nil
}

func (o *FactoryOrchestrator) resolveGitExecutable(ctx context.Context) (string, error) {
	if exe := strings.TrimSpace(o.cfg.GitExecutable); exe != "" {
		if !filepath.IsAbs(exe) {
			return "", fmt.Errorf("git executable %q must be an absolute path", exe)
		}
		info, err := os.Stat(exe)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			return "", fmt.Errorf("git executable %q is not runnable", exe)
		}
		return exe, nil
	}
	return detectSafeGitExecutable(ctx)
}

// detectSafeGitExecutable locates a runnable git binary without ever invoking
// the macOS /usr/bin/git placeholder shim.
func detectSafeGitExecutable(ctx context.Context) (string, error) {
	isDarwinShim := func(p string) bool {
		if runtime.GOOS != "darwin" {
			return false
		}
		if filepath.Clean(p) == "/usr/bin/git" {
			return true
		}
		if resolved, err := filepath.EvalSymlinks(p); err == nil && filepath.Clean(resolved) == "/usr/bin/git" {
			return true
		}
		return false
	}
	isRunnable := func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
	}
	probe := func(p string) bool {
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(probeCtx, p, "--version")
		cmd.Env = []string{
			"PATH=" + filepath.Dir(p),
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=/dev/null",
			"LC_ALL=C",
		}
		out, err := cmd.Output()
		return err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "git version ")
	}

	var dirs []string
	seen := map[string]bool{}
	addDir := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" || !filepath.IsAbs(d) {
			return
		}
		d = filepath.Clean(d)
		if !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		addDir(d)
	}
	for _, d := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"} {
		addDir(d)
	}

	sawShim := false
	for _, dir := range dirs {
		cand := filepath.Join(dir, "git")
		if runtime.GOOS == "windows" {
			cand += ".exe"
		}
		if !isRunnable(cand) {
			continue
		}
		if isDarwinShim(cand) {
			sawShim = true
			continue
		}
		if probe(cand) {
			return cand, nil
		}
	}

	if runtime.GOOS == "darwin" && sawShim {
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var devDirs []string
		if out, err := exec.CommandContext(probeCtx, "/usr/bin/xcode-select", "-p").Output(); err == nil {
			if dir := strings.TrimSpace(string(out)); filepath.IsAbs(dir) {
				devDirs = append(devDirs, dir)
			}
		}
		devDirs = append(devDirs, "/Library/Developer/CommandLineTools")
		for _, devDir := range devDirs {
			cand := filepath.Join(devDir, "usr", "bin", "git")
			if isRunnable(cand) && !isDarwinShim(cand) && probe(cand) {
				return cand, nil
			}
		}
		return "", errors.New("usable git executable not found (Xcode Command Line Tools required)")
	}
	if runtime.GOOS != "darwin" {
		if p, err := exec.LookPath("git"); err == nil && filepath.IsAbs(p) && probe(p) {
			return p, nil
		}
	}
	return "", errors.New("usable git executable not found")
}

type factoryGit struct {
	exe                  string
	hooksPath            string
	worktreeDir          string
	worktreeGitFileBytes []byte
}

func (g *factoryGit) pinWorktreeGitFile(worktreeDir string) error {
	cleanWT := filepath.Clean(worktreeDir)
	gitPath := filepath.Join(cleanWT, ".git")
	info, err := os.Lstat(gitPath)
	if err != nil {
		return fmt.Errorf("stat worktree .git: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return errors.New("worktree .git must be a regular non-symlink file")
	}
	raw, err := os.ReadFile(gitPath)
	if err != nil {
		return fmt.Errorf("read worktree .git: %w", err)
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("gitdir:")) {
		return errors.New("worktree .git does not contain a valid gitdir pointer")
	}
	g.worktreeDir = cleanWT
	g.worktreeGitFileBytes = append([]byte(nil), raw...)
	return nil
}

// restoreWorktreeGitFile verifies that `<worktreeDir>/.git` is still a regular
// non-symlink file containing the exact initial gitdir pointer, and restores it
// cleanly if candidate/verifier code deleted, modified, or replaced it with a
// symlink or forged git directory.
func (g *factoryGit) restoreWorktreeGitFile() error {
	if g.worktreeDir == "" || len(g.worktreeGitFileBytes) == 0 {
		return nil
	}
	gitPath := filepath.Join(g.worktreeDir, ".git")
	info, err := os.Lstat(gitPath)
	if err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
		cur, readErr := os.ReadFile(gitPath)
		if readErr == nil && bytes.Equal(cur, g.worktreeGitFileBytes) {
			return nil
		}
	}
	if err == nil || !os.IsNotExist(err) {
		if rmErr := os.RemoveAll(gitPath); rmErr != nil {
			return fmt.Errorf("remove tampered worktree .git: %w", rmErr)
		}
	}
	f, openErr := os.OpenFile(gitPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if openErr != nil {
		return fmt.Errorf("restore worktree .git: %w", openErr)
	}
	_, writeErr := f.Write(g.worktreeGitFileBytes)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		return fmt.Errorf("write restored worktree .git: %w", errors.Join(writeErr, closeErr))
	}
	checkInfo, checkErr := os.Lstat(gitPath)
	if checkErr != nil || checkInfo.Mode()&os.ModeSymlink != 0 || !checkInfo.Mode().IsRegular() {
		return errors.New("restored worktree .git failed regular-file verification")
	}
	return nil
}

func (g *factoryGit) run(ctx context.Context, cwd string, args ...string) ([]byte, error) {
	return g.runWithLimit(ctx, cwd, factoryMaxOutputBytes, args...)
}

func (g *factoryGit) runWithLimit(ctx context.Context, cwd string, maxCaptureBytes int, args ...string) ([]byte, error) {
	if g.worktreeDir != "" && filepath.Clean(cwd) == g.worktreeDir {
		if err := g.restoreWorktreeGitFile(); err != nil {
			return nil, err
		}
	}
	gitCtx, cancel := context.WithTimeout(ctx, factoryGitCommandTimeout)
	defer cancel()

	fullArgs := append([]string{
		"-c", "core.hooksPath=" + g.hooksPath,
		"-c", "core.attributesFile=/dev/null",
		"-c", "core.fsmonitor=false",
		"-c", "core.untrackedCache=false",
		"-c", "diff.external=",
		"-c", "credential.helper=",
		"-c", "protocol.allow=never",
		"-c", "maintenance.auto=false",
		"-c", "gc.auto=0",
		"-c", "commit.gpgsign=false",
	}, args...)

	env := map[string]string{
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"GIT_CONFIG_SYSTEM":   "/dev/null",
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_OPTIONAL_LOCKS":  "0",
		"GIT_AUTHOR_NAME":     "Alva Factory",
		"GIT_AUTHOR_EMAIL":    "factory@alva.local",
		"GIT_COMMITTER_NAME":  "Alva Factory",
		"GIT_COMMITTER_EMAIL": "factory@alva.local",
	}

	code, stdout, stderr, timedOut, err := runManagedProcess(gitCtx, process.Config{
		Command: g.exe,
		Args:    fullArgs,
		Cwd:     cwd,
		Env:     env,
	}, maxCaptureBytes)
	if err != nil {
		return nil, err
	}
	if timedOut {
		return nil, context.DeadlineExceeded
	}
	if code != 0 {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(stdout))
		}
		if msg == "" {
			msg = fmt.Sprintf("exit status %d", code)
		}
		return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout, nil
}

func (g *factoryGit) resolveBranchCommit(ctx context.Context, repoDir, branch string) (string, error) {
	if out, err := g.run(ctx, repoDir, "rev-parse", "--verify", "refs/heads/"+branch+"^{commit}"); err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	out, err := g.run(ctx, repoDir, "rev-parse", "--verify", branch+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (g *factoryGit) addDetachedWorktree(ctx context.Context, repoDir, worktreeDir, commit string) error {
	_, err := g.run(ctx, repoDir, "worktree", "add", "--detach", worktreeDir, commit)
	return err
}

func (g *factoryGit) removeWorktree(ctx context.Context, repoDir, worktreeDir string) error {
	_, err := g.run(ctx, repoDir, "worktree", "remove", "--force", worktreeDir)
	return err
}

func (g *factoryGit) pruneWorktrees(ctx context.Context, repoDir string) error {
	_, err := g.run(ctx, repoDir, "worktree", "prune")
	return err
}

func (g *factoryGit) resetAndClean(ctx context.Context, worktreeDir, commit string) error {
	if _, err := g.run(ctx, worktreeDir, "reset", "--hard", commit); err != nil {
		return err
	}
	_, err := g.run(ctx, worktreeDir, "clean", "-fd")
	return err
}

func (g *factoryGit) updateRef(ctx context.Context, repoDir, refName, commit string) error {
	_, err := g.run(ctx, repoDir, "update-ref", refName, commit)
	return err
}

func (g *factoryGit) snapshotCandidate(ctx context.Context, worktreeDir, frontierCommit, attemptID string) (commitSHA string, changed bool, err error) {
	statusOut, err := g.run(ctx, worktreeDir, "status", "--porcelain")
	if err != nil {
		return "", false, err
	}
	if len(bytes.TrimSpace(statusOut)) > 0 {
		if _, err := g.run(ctx, worktreeDir, "add", "-A"); err != nil {
			return "", false, err
		}
		// Check whether staging actually produced index changes (in case all files were gitignored).
		stagedOut, err := g.run(ctx, worktreeDir, "diff", "--cached", "--name-only")
		if err != nil {
			return "", false, err
		}
		if len(bytes.TrimSpace(stagedOut)) > 0 {
			if _, err := g.run(ctx, worktreeDir, "commit", "--no-verify", "-m", "alva-factory: attempt "+attemptID); err != nil {
				return "", false, err
			}
		}
	}
	headOut, err := g.run(ctx, worktreeDir, "rev-parse", "HEAD")
	if err != nil {
		return "", false, err
	}
	head := strings.TrimSpace(string(headOut))
	if head == "" || head == frontierCommit {
		return frontierCommit, false, nil
	}
	return head, true, nil
}

func (g *factoryGit) diffCommits(ctx context.Context, worktreeDir, fromCommit, toCommit string) (string, error) {
	out, err := g.runWithLimit(ctx, worktreeDir, factoryMaxDiffBytes+4096, "diff", "--no-color", "--no-ext-diff", "--no-textconv", fromCommit+".."+toCommit)
	if err != nil {
		return "", err
	}
	if len(out) > factoryMaxDiffBytes {
		return string(out[:factoryMaxDiffBytes]) + "\n... [diff truncated]", nil
	}
	return string(out), nil
}

func canonicalizeDir(dir string) (string, error) {
	cleaned := filepath.Clean(dir)
	info, err := os.Stat(cleaned)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", cleaned)
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved), nil
	}
	return cleaned, nil
}

func summarizeCommandOutput(stdout, stderr []byte) string {
	combined := strings.TrimSpace(string(stderr))
	if out := strings.TrimSpace(string(stdout)); out != "" {
		if combined == "" {
			combined = out
		} else {
			combined = out + "\n" + combined
		}
	}
	return truncateSummary(combined)
}

func truncateSummary(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= hub.MaxFactorySummaryLen {
		return s
	}
	runes := []rune(s)
	return string(runes[:hub.MaxFactorySummaryLen-3]) + "..."
}

func appendBoundedLesson(lessons []string, lesson string) []string {
	lesson = strings.TrimSpace(lesson)
	if lesson == "" {
		return lessons
	}
	lessons = append(lessons, lesson)
	if len(lessons) > factoryMaxPriorLessons {
		lessons = lessons[len(lessons)-factoryMaxPriorLessons:]
	}
	return lessons
}

func factoryShortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func sanitizeEnvValue(val string, maxLen int) string {
	if val == "" || len(val) > maxLen || strings.ContainsRune(val, 0) {
		return ""
	}
	return val
}
