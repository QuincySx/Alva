package hub

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// PullRequestReviewStatus represents the authoritative review verdict of an
// open pull request, derived strictly from real GitHub reviews and trusted
// owner overrides (never from spoofable repository labels).
type PullRequestReviewStatus string

const (
	PRReviewApproved         PullRequestReviewStatus = "approved"
	PRReviewChangesRequested PullRequestReviewStatus = "changes_requested"
	PRReviewNeedsDecision    PullRequestReviewStatus = "needs_decision"
	PRReviewPending          PullRequestReviewStatus = "pending"
)

// PullRequestReviewSource identifies what established ReviewStatus.
type PullRequestReviewSource string

const (
	PRReviewSourceGitHub PullRequestReviewSource = "github"
	PRReviewSourceOwner  PullRequestReviewSource = "owner"
	PRReviewSourceNone   PullRequestReviewSource = "none"
)

// PullRequestMergeMethod selects the GitHub merge strategy.
type PullRequestMergeMethod string

const (
	PRMergeSquash PullRequestMergeMethod = "squash"
	PRMergeCommit PullRequestMergeMethod = "merge"
	PRMergeRebase PullRequestMergeMethod = "rebase"
)

// PullRequestRisks captures exception-only signals shown when non-clean.
type PullRequestRisks struct {
	APIChange      bool   `json:"api_change,omitempty"`
	APISummary     string `json:"api_summary,omitempty"`
	PerfRegression bool   `json:"perf_regression,omitempty"`
	PerfSummary    string `json:"perf_summary,omitempty"`
}

// PullRequestCI summarizes status checks for the current head commit.
type PullRequestCI struct {
	State   string `json:"state"` // passed, failed, pending, none
	Total   int    `json:"total"`
	Passed  int    `json:"passed"`
	Failed  int    `json:"failed"`
	Pending int    `json:"pending"`
}

// PullRequestItem is one open GitHub PR projected into Alva's decision panel.
type PullRequestItem struct {
	ID              string                   `json:"id"` // canonical "owner/repo#number"
	Repo            string                   `json:"repo"`
	Number          int                      `json:"number"`
	URL             string                   `json:"url"`
	Title           string                   `json:"title"`
	Excerpt         string                   `json:"excerpt,omitempty"`
	Author          string                   `json:"author"`
	State           string                   `json:"state"` // OPEN, MERGED, CLOSED
	IsDraft         bool                     `json:"is_draft,omitempty"`
	BaseRef         string                   `json:"base_ref"`
	HeadRef         string                   `json:"head_ref"`
	HeadSHA         string                   `json:"head_sha"`
	Additions       int                      `json:"additions,omitempty"`
	Deletions       int                      `json:"deletions,omitempty"`
	ChangedFiles    int                      `json:"changed_files,omitempty"`
	Mergeable       string                   `json:"mergeable"` // MERGEABLE, CONFLICTING, UNKNOWN
	AllowedMethods  []PullRequestMergeMethod `json:"allowed_methods,omitempty"`
	ReviewStatus    PullRequestReviewStatus  `json:"review_status"`
	ReviewSource    PullRequestReviewSource  `json:"review_source"`
	ReviewStale     bool                     `json:"review_stale,omitempty"`
	LabelUnverified bool                     `json:"label_unverified,omitempty"`
	OwnerNote       string                   `json:"owner_note,omitempty"`
	Risks           PullRequestRisks         `json:"risks"`
	CI              PullRequestCI            `json:"ci"`
	GroupID         string                   `json:"group_id,omitempty"`
	Workspace       string                   `json:"workspace,omitempty"`
	UpdatedAt       int64                    `json:"updated_at,omitempty"`
}

// PullRequestOp records an idempotent explicit merge or owner override result.
type PullRequestOp struct {
	OpID    string `json:"op_id"`
	PRID    string `json:"pr_id"`
	Kind    string `json:"kind"`  // merge, override
	State   string `json:"state"` // done, error
	Message string `json:"message,omitempty"`
	At      int64  `json:"at"`
}

// PullRequestConfig holds explicit user-approved GitHub PR scope. Alva never
// discovers gh credentials or repositories implicitly.
type PullRequestConfig struct {
	Enabled            bool                   `json:"enabled"`
	HostAccessApproved bool                   `json:"host_access_approved"`
	DefaultMergeMethod PullRequestMergeMethod `json:"default_merge_method,omitempty"`
	Repos              []string               `json:"repos,omitempty"`
	// GroupRepos binds specific owner/repo names to a companion group ID.
	GroupRepos map[string][]string `json:"group_repos,omitempty"`
	Revision   uint64              `json:"revision"`
}

// PullRequestQuery scopes a PullRequestSnapshot read.
type PullRequestQuery struct {
	GroupID string `json:"group_id,omitempty"`
	Repo    string `json:"repo,omitempty"`
}

// PullRequestSnapshot is the bounded read-only PR view served to desktop/clients.
type PullRequestSnapshot struct {
	Config    PullRequestConfig `json:"config"`
	Items     []PullRequestItem `json:"items,omitempty"`
	UpdatedAt int64             `json:"updated_at,omitempty"`
	LastError string            `json:"last_error,omitempty"`
	RecentOps []PullRequestOp   `json:"recent_ops,omitempty"`
}

// PullRequestMergeRequest executes an owner-confirmed merge pinned to head SHA.
type PullRequestMergeRequest struct {
	OpID            string                 `json:"op_id"`
	Repo            string                 `json:"repo"`
	Number          int                    `json:"number"`
	ExpectedHeadSHA string                 `json:"expected_head_sha"`
	Method          PullRequestMergeMethod `json:"method,omitempty"`
	DeleteBranch    bool                   `json:"delete_branch,omitempty"`
	Subject         string                 `json:"subject,omitempty"`
	Body            string                 `json:"body,omitempty"`
}

// PullRequestOverrideRequest records an authoritative owner review verdict.
type PullRequestOverrideRequest struct {
	OpID   string                  `json:"op_id"`
	Repo   string                  `json:"repo"`
	Number int                     `json:"number"`
	Status PullRequestReviewStatus `json:"status"` // approved or changes_requested
	Reason string                  `json:"reason,omitempty"`
}

// PullRequestConflictPreflight is the result of a zero-token local merge-tree check.
type PullRequestConflictPreflight struct {
	Checked       bool     `json:"checked"`
	Clean         bool     `json:"clean"`
	ConflictFiles []string `json:"conflict_files,omitempty"`
	Reason        string   `json:"reason,omitempty"`
}

// PullRequestProvider is the remote GitHub transport port (separate from local
// workspace conflict checks to preserve five-location separation).
type PullRequestProvider interface {
	ListOpenPRs(ctx context.Context, repos []string) ([]PullRequestItem, error)
	ViewPR(ctx context.Context, repo string, number int) (PullRequestItem, error)
	MergePR(ctx context.Context, req PullRequestMergeRequest) error
	OverrideReview(ctx context.Context, req PullRequestOverrideRequest) error
}

// PullRequestConflictChecker runs zero-token local conflict preflight only when
// an authorized project workspace is bound.
type PullRequestConflictChecker interface {
	PreflightConflicts(ctx context.Context, workspace, baseRef, headSHA string, number int) (PullRequestConflictPreflight, error)
}

var (
	prRepoPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	prSHAPattern  = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
)

// NormalizeGitHubRepo validates and lowercases an "owner/repo" identifier.
func NormalizeGitHubRepo(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	clean = strings.TrimPrefix(clean, "https://github.com/")
	clean = strings.TrimPrefix(clean, "http://github.com/")
	clean = strings.TrimSuffix(clean, ".git")
	clean = strings.TrimSuffix(clean, "/")
	if !prRepoPattern.MatchString(clean) {
		return "", errors.New("仓库格式需为 owner/repo")
	}
	return clean, nil
}

// ValidCommitSHA reports whether sha is a 7..40 character hex commit digest.
func ValidCommitSHA(sha string) bool {
	return prSHAPattern.MatchString(strings.TrimSpace(sha))
}
