package hub

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/integration/engine"
)

type WorkerLifecycle string

const (
	WorkerActive     WorkerLifecycle = "active"
	WorkerHibernated WorkerLifecycle = "hibernated"
	WorkerArchived   WorkerLifecycle = "archived"
)

type TeamRun struct {
	ID            string `json:"id"`
	LeadSessionID string `json:"lead_session_id"`
	Status        string `json:"status"`
	CreatedAt     int64  `json:"created_at"`
}
type Worker struct {
	ID        string          `json:"id"`
	TeamID    string          `json:"team_id"`
	SessionID string          `json:"session_id"`
	Name      string          `json:"name"`
	Lifecycle WorkerLifecycle `json:"lifecycle"`
	CreatedAt int64           `json:"created_at"`
	Worktree  *WorkerWorktree `json:"worktree,omitempty"`
}
type TeamDetail struct {
	Team    TeamRun  `json:"team"`
	Workers []Worker `json:"workers"`
}

// Resource claims are scheduling intent, not filesystem grants or proof that
// an external engine obeys the SDK lock. Actual tools still use the shared lock;
// opaque external engines additionally acquire the whole-workspace lease.
type ResourceClaim struct {
	Path  string `json:"path"`
	Write bool   `json:"write"`
}

func ValidateTask(scope string, claims []ResourceClaim) error {
	if strings.TrimSpace(scope) == "" || len(scope) > 16<<10 || !utf8.ValidString(scope) || len(claims) > 16 {
		return errors.New("task requires 1..16 KiB scope and at most 16 resource claims")
	}
	for _, claim := range claims {
		if len(claim.Path) > 1024 || !utf8.ValidString(claim.Path) || (claim.Path != "." && !filepath.IsLocal(claim.Path)) || filepath.Clean(claim.Path) != claim.Path {
			return errors.New("resource path must be a clean local workspace-relative path")
		}
	}
	return nil
}
func ClaimsConflict(a, b []ResourceClaim) bool {
	for _, left := range a {
		for _, right := range b {
			if (left.Write || right.Write) && overlaps(filepath.Join("/", left.Path), filepath.Join("/", right.Path)) {
				return true
			}
		}
	}
	return false
}

const TaskQueued engine.Outcome = "queued"

type WorkerOutcome struct {
	Status         engine.Outcome `json:"status"`
	TurnID         string         `json:"turn_id"`
	Summary        string         `json:"summary"`
	ResultSequence uint64         `json:"result_sequence,omitempty"`
	ChangedFiles   []string       `json:"changed_files"`
	Verification   []string       `json:"verification"`
	Risks          []string       `json:"risks"`
	Processing     string         `json:"processing"`
}

// WorkerAssignment keeps the optional checkpoint with the task it governs.
// It never grants additional tool, workspace or account permissions.
type WorkerAssignment struct {
	Scope            string
	Claims           []ResourceClaim
	DependsOn        []string
	Checkpoint       string
	BriefPattern     string
	Supervise        bool
	ReviewCount      int
	SupervisorTaskID string
}

// A supervisor is an Alva worker with team communication only. Each direct
// report references a specific earlier supervisor task in the same team.
func (a WorkerAssignment) ValidateReview() error {
	if _, err := ParseWorkerCheckpoint(a.Checkpoint, a.BriefPattern); err != nil {
		return err
	}
	if a.ReviewCount < 0 || a.ReviewCount > 16 || a.ReviewCount != 0 && !a.Supervise {
		return errors.New("review_count is only for supervise and must be 1..16")
	}
	if a.Supervise && (a.SupervisorTaskID != "" || a.Checkpoint != "" || len(a.Claims) > 0) {
		return errors.New("supervise is a communication-only task, omit claims, supervisor_task_id and checkpoint")
	}
	if id := a.SupervisorTaskID; id != "" {
		if a.Checkpoint == "" || len(id) > 128 || !strings.HasPrefix(id, "task-") || strings.TrimSpace(id) != id {
			return errors.New("supervisor_task_id requires an existing supervisor task and a worker checkpoint")
		}
		for _, dep := range a.DependsOn {
			if dep == id {
				return errors.New("a supervisor must be running, omit its task from depends_on")
			}
		}
	}
	return nil
}

func (a WorkerAssignment) RequiresReview() bool {
	return a.Checkpoint != "" || a.BriefPattern != "" || a.Supervise || a.ReviewCount != 0 || a.SupervisorTaskID != ""
}

type WorkerReview struct {
	WorkerCheckpoint
	TaskID           string
	Supervise        bool
	ReviewCount      int
	SupervisorTaskID string
}

func (r WorkerReview) Required() bool {
	return r.Focus != "" || r.Supervise || r.SupervisorTaskID != ""
}

// WorkerCheckpoint is prepared for one running task, never supplied by the
// worker sending the brief. A pattern restricts only check_in payloads.
type WorkerCheckpoint struct {
	Focus   string
	pattern *regexp.Regexp
}

func (c WorkerCheckpoint) Accepts(body string) bool {
	return c.pattern == nil || c.pattern.MatchString(body)
}

func ParseWorkerCheckpoint(focus, pattern string) (WorkerCheckpoint, error) {
	var c WorkerCheckpoint
	if focus != "" && (len(focus) > 512 || strings.TrimSpace(focus) == "" || !utf8.ValidString(focus) || strings.ContainsRune(focus, 0)) {
		return c, errors.New("checkpoint requires 1..512 UTF-8 bytes")
	}
	if pattern != "" {
		if focus == "" || len(pattern) > 256 || strings.TrimSpace(pattern) == "" || strings.ContainsAny(pattern, "\x00\r\n") {
			return c, errors.New("brief_pattern requires checkpoint and a single line of up to 256 UTF-8 bytes")
		}
		// Validate the expression on its own before wrapping it. Neither
		// alternation nor an unmatched parenthesis can bypass the anchors.
		if _, err := regexp.Compile(pattern); err != nil {
			return c, errors.New("invalid brief_pattern")
		}
		re, err := regexp.Compile(`\A(?:` + pattern + `)\z`)
		if err != nil {
			return c, errors.New("invalid brief_pattern")
		}
		c.pattern = re
	}
	c.Focus = focus
	return c, nil
}

type WorkerTask struct {
	ID               string             `json:"id"`
	Sequence         uint64             `json:"sequence"`
	TeamID           string             `json:"team_id"`
	WorkerID         string             `json:"worker_id"`
	Scope            string             `json:"scope"`
	Checkpoint       string             `json:"checkpoint,omitempty"`
	BriefPattern     string             `json:"brief_pattern,omitempty"`
	Supervise        bool               `json:"supervise,omitempty"`
	ReviewCount      int                `json:"review_count,omitempty"`
	SupervisorTaskID string             `json:"supervisor_task_id,omitempty"`
	Claims           []ResourceClaim    `json:"claims"`
	Status           engine.Outcome     `json:"status"`
	TurnID           string             `json:"turn_id"`
	Outcome          *WorkerOutcome     `json:"outcome,omitempty"`
	CreatedAt        int64              `json:"created_at"`
	EndedAt          int64              `json:"ended_at"`
	RequiredBranchID string             `json:"required_branch_id,omitempty"`
	ComposerInput    *ComposerTurnInput `json:"composer_input,omitempty"`
	DependsOn        []string           `json:"depends_on,omitempty"`
}

const (
	MaxTaskDependencies     = 16
	MaxTeamMessageBodyBytes = 4 << 10
	MaxTeamMessagesPerTeam  = 256
)

func ValidateTaskDependencies(deps []string) error {
	if len(deps) > MaxTaskDependencies {
		return errors.New("task supports at most 16 dependencies")
	}
	seen := make(map[string]bool, len(deps))
	for _, id := range deps {
		if strings.TrimSpace(id) == "" || len(id) > 128 || !utf8.ValidString(id) || strings.ContainsRune(id, 0) || seen[id] {
			return errors.New("task dependency IDs must be unique bounded non-empty strings")
		}
		seen[id] = true
	}
	return nil
}

// TeamMessage is one bounded peer-to-peer or team-broadcast mailbox message
// exchanged between workers in the same active Team.
type TeamMessage struct {
	ID           string `json:"id"`
	Sequence     uint64 `json:"sequence"`
	TeamID       string `json:"team_id"`
	FromWorkerID string `json:"from_worker_id"`
	ToWorkerID   string `json:"to_worker_id,omitempty"`
	Topic        string `json:"topic,omitempty"`
	Body         string `json:"body"`
	CreatedAt    int64  `json:"created_at"`
}

// ValidateTeamMessage checks the normalized payload at approval and storage.
func ValidateTeamMessage(topic, body string) error {
	if body == "" || len(body) > MaxTeamMessageBodyBytes || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return errors.New("team message body requires 1..4096 UTF-8 bytes")
	}
	if len(topic) > 120 || !utf8.ValidString(topic) || strings.ContainsAny(topic, "\x00\r\n") {
		return errors.New("team message topic must be <=120 single-line UTF-8 bytes")
	}
	return nil
}

// TeamCheckpointStore atomically binds a review to a queued task. The
// worker may only read the requirement for its own running assignment.
type TeamCheckpointStore interface {
	EnqueueWorkerAssignment(ctx context.Context, lead, team, worker string, assignment WorkerAssignment, routeKey, authFingerprint string) (WorkerTask, error)
	ActiveWorkerReview(ctx context.Context, sessionID string) (WorkerReview, error)
}

// TeamDAGStore extends TeamStore with dependency-aware task enqueueing.
type TeamDAGStore interface {
	EnqueueWorkerWithDeps(ctx context.Context, lead, team, worker, scope string, claims []ResourceClaim, dependsOn []string, routeKey, authFingerprint string) (WorkerTask, error)
}

// TeamMailboxStore provides a bounded peer-to-peer / broadcast mailbox scoped
// to a single Team (Claude Code Agent Teams / Mesh style).
type TeamMailboxStore interface {
	PostTeamMessage(ctx context.Context, lead, team, fromWorker, toWorker, topic, body string) (TeamMessage, error)
	TeamMessages(ctx context.Context, lead, team, toWorker string, afterSeq uint64, limit int) ([]TeamMessage, error)
}

// Drafts with native attachment references pin their exact saved branch at
// queue admission and claim. They cannot silently follow a later route switch.
type WorkerDraftStore interface {
	EnqueueWorkerOnBranch(context.Context, string, string, string, string, string, []ResourceClaim) (WorkerTask, error)
}

// Typed drafts freeze model input separately from the original manual task.
// The same FIFO claim owns their Turn; queueing never starts another runtime.
type ComposerWorkerDraftStore interface {
	EnqueueComposerWorkerOnBranch(context.Context, string, string, string, string, ComposerTurnInput, []ResourceClaim) (WorkerTask, error)
}
type WorkerTaskPage struct {
	Tasks   []WorkerTask `json:"tasks"`
	Next    uint64       `json:"next"`
	HasMore bool         `json:"has_more"`
}

// WorkerBlockReason describes queue admission, not a model or approval wait.
// A client can report the reason without revealing another team's task IDs.
type WorkerBlockReason string

const (
	WorkerBlockResources   WorkerBlockReason = "resources"
	WorkerBlockDependency  WorkerBlockReason = "dependency"
	WorkerDependencyFailed WorkerBlockReason = "dependency_failed"
)

type WorkerClaim struct {
	BlockedOn WorkerBlockReason
	Task      WorkerTask
	Claim     *Claim
	BlockedBy []string
	Dormant   bool
}

// Every operation requires the actual lead and team IDs; a worker/native ID
// cannot select another team. Queue consumption and Turn admission are atomic.
type TeamStore interface {
	CreateTeam(context.Context, string) (TeamDetail, error)
	Team(context.Context, string, string) (TeamDetail, error)
	TeamForLead(context.Context, string) (TeamDetail, error)
	AddWorker(context.Context, string, string, string, Target) (Worker, error)
	SetWorkerLifecycle(context.Context, string, string, string, WorkerLifecycle) error
	EndTeam(context.Context, string, string) error
	EnqueueWorker(context.Context, string, string, string, string, []ResourceClaim) (WorkerTask, error)
	EditQueuedTask(context.Context, string, string, string, string, string, []ResourceClaim) error
	CancelQueuedTask(context.Context, string, string, string, string) error
	WorkerTasks(context.Context, string, string, string, uint64, int) (WorkerTaskPage, error)
	ClaimWorkerTask(context.Context, string, string, string) (WorkerClaim, error)
}
