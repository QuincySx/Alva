package hub

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// Relative workspace path and hidden Git ref prefix for Software Factory runs.
const (
	FactoryBoardRelativePath = ".alva/factory-board.json"
	FactoryAttemptRefPrefix  = "refs/alva/attempts/"
	FactoryBoardVersion      = 1
)

// Defaults and strict bounds for Software Factory runs.
const (
	DefaultFactoryVerifierTimeout = 2 * time.Minute
	MaxFactoryVerifierTimeout     = 30 * time.Minute
	MaxFactoryPerTurnTimeout      = 1 * time.Hour
	MaxFactoryIterationsLimit     = 100

	MaxFactoryIDLen      = 64
	MaxFactoryBranchLen  = 256
	MaxFactoryPathLen    = 4096
	MaxFactoryGoalLen    = 8192
	MaxFactoryCommandLen = 4096
	MaxFactorySummaryLen = 2048
)

// FactoryRunStatus describes the lifecycle state of a Software Factory run.
type FactoryRunStatus string

const (
	FactoryStatusPending           FactoryRunStatus = "pending"
	FactoryStatusRunning           FactoryRunStatus = "running"
	FactoryStatusCompleted         FactoryRunStatus = "completed"
	FactoryStatusStoppedBudget     FactoryRunStatus = "stopped_budget"
	FactoryStatusStoppedIterations FactoryRunStatus = "stopped_iterations"
	FactoryStatusStoppedTimeout    FactoryRunStatus = "stopped_timeout"
	FactoryStatusFailed            FactoryRunStatus = "failed"
	FactoryStatusCanceled          FactoryRunStatus = "canceled"
)

// IsTerminal reports whether the factory run has reached a final state.
func (s FactoryRunStatus) IsTerminal() bool {
	switch s {
	case FactoryStatusCompleted,
		FactoryStatusStoppedBudget,
		FactoryStatusStoppedIterations,
		FactoryStatusStoppedTimeout,
		FactoryStatusFailed,
		FactoryStatusCanceled:
		return true
	default:
		return false
	}
}

// FactoryAttemptOutcome records the mechanical ratchet decision for one iteration.
type FactoryAttemptOutcome string

const (
	FactoryOutcomePromoted FactoryAttemptOutcome = "promoted"
	FactoryOutcomeReverted FactoryAttemptOutcome = "reverted"
	FactoryOutcomeFailed   FactoryAttemptOutcome = "failed"
	FactoryOutcomeSkipped  FactoryAttemptOutcome = "skipped"
)

// FactoryLimits defines the 3 mandatory hard stop gates for every overnight
// Software Factory run. Unbounded runs are strictly forbidden.
type FactoryLimits struct {
	MaxIterations  int           `json:"maxIterations"`
	MaxTotalTokens int64         `json:"maxTotalTokens"` // input (including cache) + output
	PerTurnTimeout time.Duration `json:"perTurnTimeout"`
}

// Validate enforces all 3 hard stop gates are positive and within bounds.
func (l FactoryLimits) Validate() error {
	if l.MaxIterations <= 0 {
		return errors.New("factory limits: maxIterations must be greater than 0")
	}
	if l.MaxIterations > MaxFactoryIterationsLimit {
		return fmt.Errorf("factory limits: maxIterations (%d) exceeds maximum %d", l.MaxIterations, MaxFactoryIterationsLimit)
	}
	if l.MaxTotalTokens <= 0 {
		return errors.New("factory limits: maxTotalTokens must be greater than 0")
	}
	if l.PerTurnTimeout <= 0 {
		return errors.New("factory limits: perTurnTimeout must be greater than 0")
	}
	if l.PerTurnTimeout > MaxFactoryPerTurnTimeout {
		return fmt.Errorf("factory limits: perTurnTimeout (%s) exceeds maximum %s", l.PerTurnTimeout, MaxFactoryPerTurnTimeout)
	}
	return nil
}

// FactoryRunSpec configures one isolated Software Factory verification /
// evolutionary search run.
type FactoryRunSpec struct {
	ID                string        `json:"id"`
	RepoDir           string        `json:"repoDir"`
	BaseBranch        string        `json:"baseBranch"`
	Goal              string        `json:"goal"`
	VerifierCommand   string        `json:"verifierCommand"`
	VerifierTimeout   time.Duration `json:"verifierTimeout,omitempty"`
	RequireDryRunPass *bool         `json:"requireDryRunPass,omitempty"` // nil defaults to true
	Limits            FactoryLimits `json:"limits"`
	NotifyConnectorID string        `json:"notifyConnectorId,omitempty"`
	NotifyChatID      string        `json:"notifyChatId,omitempty"`
	UseOSSandbox      bool          `json:"useOsSandbox,omitempty"`
}

// BoolPtr returns a pointer to v for optional boolean spec fields.
func BoolPtr(v bool) *bool { return &v }

// MustPassDryRun reports whether the verifier dry-run self-check must exit 0
// before locking the verifier and starting iteration 1 (defaults to true).
func (s FactoryRunSpec) MustPassDryRun() bool {
	if s.RequireDryRunPass == nil {
		return true
	}
	return *s.RequireDryRunPass
}

// Clone returns a defensive copy of the spec.
func (s FactoryRunSpec) Clone() FactoryRunSpec {
	cp := s
	if s.RequireDryRunPass != nil {
		v := *s.RequireDryRunPass
		cp.RequireDryRunPass = &v
	}
	return cp
}

// Normalize trims string fields and applies safe defaults (e.g., 2m verifier timeout).
func (s FactoryRunSpec) Normalize() FactoryRunSpec {
	cp := s.Clone()
	cp.ID = strings.TrimSpace(cp.ID)
	cp.RepoDir = strings.TrimSpace(cp.RepoDir)
	if cp.RepoDir != "" {
		cp.RepoDir = filepath.Clean(cp.RepoDir)
	}
	cp.BaseBranch = strings.TrimSpace(cp.BaseBranch)
	cp.Goal = strings.TrimSpace(cp.Goal)
	cp.VerifierCommand = strings.TrimSpace(cp.VerifierCommand)
	if cp.VerifierTimeout == 0 {
		cp.VerifierTimeout = DefaultFactoryVerifierTimeout
	}
	cp.NotifyConnectorID = strings.TrimSpace(cp.NotifyConnectorID)
	cp.NotifyChatID = strings.TrimSpace(cp.NotifyChatID)
	return cp
}

// Validate checks every field and strictly rejects missing or zero hard-stop gates.
func (s FactoryRunSpec) Validate() error {
	if s.VerifierTimeout < 0 {
		return errors.New("factory spec: verifierTimeout must not be negative")
	}
	s = s.Normalize()
	if s.ID == "" {
		return errors.New("factory spec: id is required")
	}
	if err := validateFactoryID(s.ID); err != nil {
		return err
	}
	if s.RepoDir == "" {
		return errors.New("factory spec: repoDir is required")
	}
	if err := validateBoundedText("factory repoDir", s.RepoDir, MaxFactoryPathLen); err != nil {
		return err
	}
	if !filepath.IsAbs(s.RepoDir) {
		return fmt.Errorf("factory spec: repoDir %q must be an absolute path", s.RepoDir)
	}
	if s.BaseBranch == "" {
		return errors.New("factory spec: baseBranch is required")
	}
	if err := validateFactoryBranch(s.BaseBranch); err != nil {
		return err
	}
	if s.Goal == "" {
		return errors.New("factory spec: goal is required")
	}
	if err := validateMultilineText("factory goal", s.Goal, MaxFactoryGoalLen); err != nil {
		return err
	}
	if s.VerifierCommand == "" {
		return errors.New("factory spec: verifierCommand is required")
	}
	if err := validateMultilineText("factory verifierCommand", s.VerifierCommand, MaxFactoryCommandLen); err != nil {
		return err
	}
	if s.VerifierTimeout <= 0 || s.VerifierTimeout > MaxFactoryVerifierTimeout {
		return fmt.Errorf("factory spec: verifierTimeout (%s) must be between 1ns and %s", s.VerifierTimeout, MaxFactoryVerifierTimeout)
	}
	if err := s.Limits.Validate(); err != nil {
		return err
	}
	if (s.NotifyConnectorID != "") != (s.NotifyChatID != "") {
		return errors.New("factory spec: notifyConnectorId and notifyChatId must both be set or both be empty")
	}
	if s.NotifyConnectorID != "" {
		if err := validateConnectorIdentifier("factory notifyConnectorId", s.NotifyConnectorID); err != nil {
			return err
		}
		if err := validateBoundedText("factory notifyChatId", s.NotifyChatID, MaxConnectorFieldLen); err != nil {
			return err
		}
	}
	return nil
}

// FactoryAttempt records the full audit trail and dual-gate result of a single
// evolutionary search iteration.
type FactoryAttempt struct {
	ID               string                `json:"id"`
	Iteration        int                   `json:"iteration"`
	Engine           string                `json:"engine,omitempty"`
	BranchRef        string                `json:"branchRef,omitempty"`
	CommitSHA        string                `json:"commitSha,omitempty"`
	HardGatePassed   bool                  `json:"hardGatePassed"`
	HardGateExitCode int                   `json:"hardGateExitCode"`
	HardGateSummary  string                `json:"hardGateSummary,omitempty"`
	SoftGateScore    float64               `json:"softGateScore"`
	SoftGatePassed   bool                  `json:"softGatePassed"`
	SoftGateNotes    string                `json:"softGateNotes,omitempty"`
	Outcome          FactoryAttemptOutcome `json:"outcome"`
	TokensUsed       int64                 `json:"tokensUsed"`
	Lesson           string                `json:"lesson,omitempty"`
	StartedAt        time.Time             `json:"startedAt"`
	FinishedAt       time.Time             `json:"finishedAt"`
}

// FactoryBoardState is the persisted Kanban / evolution ledger written
// atomically to `<repoDir>/.alva/factory-board.json`.
type FactoryBoardState struct {
	Version         int              `json:"version"`
	RunID           string           `json:"runId"`
	Goal            string           `json:"goal,omitempty"`
	BaseBranch      string           `json:"baseBranch,omitempty"`
	BaseCommit      string           `json:"baseCommit,omitempty"`
	Status          FactoryRunStatus `json:"status"`
	StopReason      string           `json:"stopReason,omitempty"`
	VerifierCommand string           `json:"verifierCommand,omitempty"`
	VerifierLocked  bool             `json:"verifierLocked"`
	DryRunExitCode  int              `json:"dryRunExitCode,omitempty"`
	FrontierCommit  string           `json:"frontierCommit,omitempty"`
	TotalTokens     int64            `json:"totalTokens"`
	IterationsRun   int              `json:"iterationsRun"`
	Limits          FactoryLimits    `json:"limits"`
	Attempts        []FactoryAttempt `json:"attempts,omitempty"`
	NotifyError     string           `json:"notifyError,omitempty"`
	StartedAt       time.Time        `json:"startedAt,omitempty"`
	UpdatedAt       time.Time        `json:"updatedAt,omitempty"`
	FinishedAt      *time.Time       `json:"finishedAt,omitempty"`
}

// Clone returns a defensive deep copy of the board state.
func (b FactoryBoardState) Clone() FactoryBoardState {
	cp := b
	if b.Attempts != nil {
		cp.Attempts = make([]FactoryAttempt, len(b.Attempts))
		copy(cp.Attempts, b.Attempts)
	}
	if b.FinishedAt != nil {
		t := *b.FinishedAt
		cp.FinishedAt = &t
	}
	return cp
}

// FactoryBoardPath returns the workspace board ledger path (`<repoDir>/.alva/factory-board.json`).
func FactoryBoardPath(repoDir string) string {
	return filepath.Join(filepath.Clean(strings.TrimSpace(repoDir)), ".alva", "factory-board.json")
}

// FactoryAttemptID returns the deterministic attempt identifier `<runID>-<iteration>`.
func FactoryAttemptID(runID string, iteration int) string {
	return fmt.Sprintf("%s-%d", strings.TrimSpace(runID), iteration)
}

// FactoryAttemptRef returns the hidden Git archive ref `refs/alva/attempts/<runID>-<iteration>`.
func FactoryAttemptRef(runID string, iteration int) string {
	return FactoryAttemptRefPrefix + FactoryAttemptID(runID, iteration)
}

func validateFactoryID(id string) error {
	if utf8.RuneCountInString(id) > MaxFactoryIDLen {
		return fmt.Errorf("factory id exceeds %d characters", MaxFactoryIDLen)
	}
	if id[0] == '-' || id[0] == '.' {
		return fmt.Errorf("factory id %q must start with an ASCII letter, digit, or '_'", id)
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return fmt.Errorf("factory id %q must use ASCII letters, digits, '-' or '_'", id)
		}
	}
	return nil
}

func validateFactoryBranch(branch string) error {
	if err := validateBoundedText("factory baseBranch", branch, MaxFactoryBranchLen); err != nil {
		return err
	}
	if strings.HasPrefix(branch, "-") || strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") ||
		strings.HasSuffix(branch, ".") || strings.HasSuffix(branch, ".lock") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "//") || strings.Contains(branch, "@{") {
		return fmt.Errorf("factory baseBranch %q is not a valid git branch name", branch)
	}
	for _, r := range branch {
		switch r {
		case ' ', '\t', '~', '^', ':', '?', '*', '[', '\\':
			return fmt.Errorf("factory baseBranch %q contains invalid git ref character %q", branch, r)
		}
	}
	return nil
}

func validateMultilineText(label, value string, maxRunes int) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s must be valid UTF-8", label)
	}
	if utf8.RuneCountInString(value) > maxRunes {
		return fmt.Errorf("%s exceeds %d characters", label, maxRunes)
	}
	for _, r := range value {
		if r == 0 || (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			return fmt.Errorf("%s contains invalid control characters", label)
		}
	}
	return nil
}
