package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
)

const (
	githubPRStateDir   = "github-prs"
	githubPRStateFile  = "state.json"
	maxStoredPROps     = 32
	maxConfiguredRepos = 32
)

type prOverrideLedgerEntry struct {
	HeadSHA string                      `json:"head_sha"`
	Status  hub.PullRequestReviewStatus `json:"status"`
	Reason  string                      `json:"reason,omitempty"`
	At      int64                       `json:"at"`
}

type githubPRPersistedState struct {
	Config    hub.PullRequestConfig            `json:"config"`
	Items     []hub.PullRequestItem            `json:"items,omitempty"`
	Ledger    map[string]prOverrideLedgerEntry `json:"ledger,omitempty"`
	RecentOps []hub.PullRequestOp              `json:"recent_ops,omitempty"`
	UpdatedAt int64                            `json:"updated_at,omitempty"`
}

// PullRequestsService owns the optional GitHub PR decision workbench backend:
// explicit user-approved repo scope, authoritative review status (with owner
// override ledger), SHA-pinned idempotent merges, zero-token conflict preflight
// when a local workspace is bound, and read-only AttentionSource projection.
// It registers no background polling timer and never retains a detached Hub.
type PullRequestsService struct {
	dataDir   string
	provider  hub.PullRequestProvider
	conflicts hub.PullRequestConflictChecker
	owner     concurrentOwner

	mu        sync.RWMutex
	config    hub.PullRequestConfig
	items     []hub.PullRequestItem
	ledger    map[string]prOverrideLedgerEntry
	recentOps []hub.PullRequestOp
	updatedAt int64
	lastError string
}

// NewPullRequestsService constructs the optional PR workbench service.
// It reads any existing persisted state without creating directories or issuing
// network/CLI calls at Open time.
func NewPullRequestsService(dataDir string, provider hub.PullRequestProvider, conflicts hub.PullRequestConflictChecker) (*PullRequestsService, error) {
	s := &PullRequestsService{
		dataDir:   dataDir,
		provider:  provider,
		conflicts: conflicts,
		owner:     newConcurrentOwner(errors.New("GitHub PR service is closed")),
		config:    hub.PullRequestConfig{DefaultMergeMethod: hub.PRMergeSquash},
		ledger:    make(map[string]prOverrideLedgerEntry),
	}
	if dataDir != "" {
		if err := s.loadExisting(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *PullRequestsService) Close(ctx context.Context) error {
	if s == nil {
		return nil
	}
	return s.owner.close(ctx)
}

func (s *PullRequestsService) statePath() string {
	return filepath.Join(s.dataDir, githubPRStateDir, githubPRStateFile)
}

func (s *PullRequestsService) loadExisting() error {
	raw, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st githubPRPersistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		return err
	}
	if st.Config.DefaultMergeMethod == "" {
		st.Config.DefaultMergeMethod = hub.PRMergeSquash
	}
	s.config = clonePRConfig(st.Config)
	s.items = append([]hub.PullRequestItem(nil), st.Items...)
	if st.Ledger != nil {
		s.ledger = st.Ledger
	}
	s.recentOps = append([]hub.PullRequestOp(nil), st.RecentOps...)
	s.updatedAt = st.UpdatedAt
	return nil
}

func (s *PullRequestsService) persistLocked() error {
	if s.dataDir == "" {
		return nil
	}
	dir, err := private.EnsureDir(filepath.Join(s.dataDir, githubPRStateDir))
	if err != nil {
		return err
	}
	st := githubPRPersistedState{
		Config:    clonePRConfig(s.config),
		Items:     append([]hub.PullRequestItem(nil), s.items...),
		Ledger:    s.ledger,
		RecentOps: append([]hub.PullRequestOp(nil), s.recentOps...),
		UpdatedAt: s.updatedAt,
	}
	encoded, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, githubPRStateFile+".tmp")
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, githubPRStateFile))
}

func clonePRConfig(c hub.PullRequestConfig) hub.PullRequestConfig {
	out := c
	out.Repos = slices.Clone(c.Repos)
	if len(c.GroupRepos) > 0 {
		out.GroupRepos = make(map[string][]string, len(c.GroupRepos))
		for k, v := range c.GroupRepos {
			out.GroupRepos[k] = slices.Clone(v)
		}
	}
	return out
}

// Config returns the committed explicit PR configuration snapshot.
func (s *PullRequestsService) Config(ctx context.Context) (hub.PullRequestConfig, error) {
	if err := ctx.Err(); err != nil {
		return hub.PullRequestConfig{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clonePRConfig(s.config), nil
}

// SaveConfig explicitly updates the user-approved GitHub PR scope with CAS
// revision protection. Saving never runs background polling automatically.
func (s *PullRequestsService) SaveConfig(ctx context.Context, next hub.PullRequestConfig) (hub.PullRequestConfig, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return hub.PullRequestConfig{}, err
	}
	defer end()
	if err := ctx.Err(); err != nil {
		return hub.PullRequestConfig{}, err
	}

	normalized, err := normalizePRConfig(next)
	if err != nil {
		return hub.PullRequestConfig{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if next.Revision != s.config.Revision {
		return hub.PullRequestConfig{}, errors.New("GitHub PR 配置已变更，请刷新后重试")
	}
	normalized.Revision = s.config.Revision + 1
	s.config = normalized
	// Prune cached items belonging to removed repositories immediately.
	allowed := allConfiguredRepoSet(normalized)
	kept := s.items[:0]
	for _, item := range s.items {
		if allowed[item.Repo] {
			item.GroupID = groupForRepo(normalized, item.Repo)
			kept = append(kept, item)
		}
	}
	s.items = kept
	if err := s.persistLocked(); err != nil {
		return hub.PullRequestConfig{}, err
	}
	return clonePRConfig(s.config), nil
}

func normalizePRConfig(in hub.PullRequestConfig) (hub.PullRequestConfig, error) {
	out := hub.PullRequestConfig{
		Enabled:            in.Enabled,
		HostAccessApproved: in.HostAccessApproved,
		DefaultMergeMethod: in.DefaultMergeMethod,
	}
	if out.DefaultMergeMethod == "" {
		out.DefaultMergeMethod = hub.PRMergeSquash
	}
	switch out.DefaultMergeMethod {
	case hub.PRMergeSquash, hub.PRMergeCommit, hub.PRMergeRebase:
	default:
		return hub.PullRequestConfig{}, errors.New("不支持的默认合并方式")
	}
	seen := map[string]bool{}
	for _, raw := range in.Repos {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		repo, err := hub.NormalizeGitHubRepo(raw)
		if err != nil {
			return hub.PullRequestConfig{}, err
		}
		if !seen[repo] {
			seen[repo] = true
			out.Repos = append(out.Repos, repo)
		}
	}
	if len(in.GroupRepos) > 0 {
		out.GroupRepos = make(map[string][]string, len(in.GroupRepos))
		for gid, list := range in.GroupRepos {
			gid = strings.TrimSpace(gid)
			if gid == "" {
				continue
			}
			gSeen := map[string]bool{}
			var gRepos []string
			for _, raw := range list {
				if strings.TrimSpace(raw) == "" {
					continue
				}
				repo, err := hub.NormalizeGitHubRepo(raw)
				if err != nil {
					return hub.PullRequestConfig{}, err
				}
				if !gSeen[repo] {
					gSeen[repo] = true
					gRepos = append(gRepos, repo)
				}
				if !seen[repo] {
					seen[repo] = true
					out.Repos = append(out.Repos, repo)
				}
			}
			if len(gRepos) > 0 {
				out.GroupRepos[gid] = gRepos
			}
		}
	}
	if len(out.Repos) > maxConfiguredRepos {
		return hub.PullRequestConfig{}, fmt.Errorf("最多配置 %d 个 GitHub 仓库", maxConfiguredRepos)
	}
	return out, nil
}

func allConfiguredRepoSet(cfg hub.PullRequestConfig) map[string]bool {
	set := make(map[string]bool, len(cfg.Repos))
	for _, r := range cfg.Repos {
		set[r] = true
	}
	for _, list := range cfg.GroupRepos {
		for _, r := range list {
			set[r] = true
		}
	}
	return set
}

func groupForRepo(cfg hub.PullRequestConfig, repo string) string {
	var groups []string
	for gid, list := range cfg.GroupRepos {
		if slices.Contains(list, repo) {
			groups = append(groups, gid)
		}
	}
	if len(groups) == 0 {
		return ""
	}
	sort.Strings(groups)
	return groups[0]
}

// Snapshot returns the cached read-only PR view filtered by optional query.
func (s *PullRequestsService) Snapshot(ctx context.Context, query hub.PullRequestQuery) (hub.PullRequestSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return hub.PullRequestSnapshot{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshotLocked(query), nil
}

func (s *PullRequestsService) snapshotLocked(query hub.PullRequestQuery) hub.PullRequestSnapshot {
	snap := hub.PullRequestSnapshot{
		Config:    clonePRConfig(s.config),
		UpdatedAt: s.updatedAt,
		LastError: s.lastError,
		RecentOps: append([]hub.PullRequestOp(nil), s.recentOps...),
	}
	groupID := strings.TrimSpace(query.GroupID)
	repoFilter := strings.ToLower(strings.TrimSpace(query.Repo))
	var groupRepos map[string]bool
	if groupID != "" {
		groupRepos = make(map[string]bool)
		for _, r := range s.config.GroupRepos[groupID] {
			groupRepos[r] = true
		}
	}
	for _, item := range s.items {
		if repoFilter != "" && item.Repo != repoFilter {
			continue
		}
		if groupID != "" && item.GroupID != groupID && !groupRepos[item.Repo] {
			continue
		}
		if groupID != "" && item.GroupID == "" {
			item.GroupID = groupID
		}
		snap.Items = append(snap.Items, item)
	}
	return snap
}

// Refresh explicitly fetches open PRs for the configured repositories (or the
// subset bound to query.GroupID / query.Repo). Refuses unless GitHub access is
// explicitly enabled and approved.
func (s *PullRequestsService) Refresh(ctx context.Context, query hub.PullRequestQuery) (hub.PullRequestSnapshot, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return hub.PullRequestSnapshot{}, err
	}
	defer end()

	s.mu.RLock()
	cfg := clonePRConfig(s.config)
	ledgerCopy := make(map[string]prOverrideLedgerEntry, len(s.ledger))
	for k, v := range s.ledger {
		ledgerCopy[k] = v
	}
	s.mu.RUnlock()

	if !cfg.Enabled || !cfg.HostAccessApproved {
		return hub.PullRequestSnapshot{}, errors.New("请先在群面板中显式启用并授权 GitHub PR 访问")
	}
	if s.provider == nil {
		return hub.PullRequestSnapshot{}, errors.New("GitHub PR 提供方不可用")
	}

	targetRepos := selectRefreshRepos(cfg, query)
	if len(targetRepos) == 0 {
		return s.Snapshot(ctx, query)
	}

	fetched, err := s.provider.ListOpenPRs(ctx, targetRepos)
	if err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		snap := s.snapshotLocked(query)
		s.mu.Unlock()
		return snap, err
	}

	queried := make(map[string]bool, len(targetRepos))
	for _, r := range targetRepos {
		queried[r] = true
	}

	byID := make(map[string]hub.PullRequestItem, len(fetched))
	for _, item := range fetched {
		if strings.ToUpper(item.State) != "" && strings.ToUpper(item.State) != "OPEN" {
			continue
		}
		norm, normErr := hub.NormalizeGitHubRepo(item.Repo)
		if normErr != nil || item.Number <= 0 {
			continue
		}
		item.Repo = norm
		item.State = "OPEN"
		item.ID = fmt.Sprintf("%s#%d", norm, item.Number)
		item.GroupID = groupForRepo(cfg, norm)
		applyOwnerLedger(&item, ledgerCopy[item.ID])
		byID[item.ID] = item
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Keep items from repos not queried in this scoped refresh; replace items from queried repos.
	merged := make([]hub.PullRequestItem, 0, len(s.items)+len(byID))
	for _, existing := range s.items {
		if !queried[existing.Repo] {
			merged = append(merged, existing)
		}
	}
	for _, item := range byID {
		merged = append(merged, item)
	}
	sortPRItems(merged)
	s.items = merged
	s.updatedAt = time.Now().UTC().UnixMilli()
	s.lastError = ""
	_ = s.persistLocked()
	return s.snapshotLocked(query), nil
}

func selectRefreshRepos(cfg hub.PullRequestConfig, query hub.PullRequestQuery) []string {
	if repoRaw := strings.TrimSpace(query.Repo); repoRaw != "" {
		if repo, err := hub.NormalizeGitHubRepo(repoRaw); err == nil {
			if allConfiguredRepoSet(cfg)[repo] {
				return []string{repo}
			}
		}
		return nil
	}
	if gid := strings.TrimSpace(query.GroupID); gid != "" {
		return slices.Clone(cfg.GroupRepos[gid])
	}
	return slices.Clone(cfg.Repos)
}

func applyOwnerLedger(item *hub.PullRequestItem, entry prOverrideLedgerEntry) {
	if entry.Status == "" {
		return
	}
	if strings.EqualFold(entry.HeadSHA, item.HeadSHA) && entry.HeadSHA != "" {
		item.ReviewStatus = entry.Status
		item.ReviewSource = hub.PRReviewSourceOwner
		item.ReviewStale = false
		item.LabelUnverified = false
		item.OwnerNote = entry.Reason
		return
	}
	// A newer commit arrived after the owner's override: mark stale instead of silently trusting old verdict.
	if item.ReviewStatus == hub.PRReviewPending || item.ReviewStatus == "" {
		item.ReviewStatus = entry.Status
		item.ReviewSource = hub.PRReviewSourceOwner
	}
	item.ReviewStale = true
}

// ResolveAuthoritativeReviewStatus derives review status strictly from real
// non-author GitHub reviews, never trusting spoofable labels like "Approved".
func ResolveAuthoritativeReviewStatus(author string, reviews []struct {
	Author string
	State  string
}, labels []string) (status hub.PullRequestReviewStatus, source hub.PullRequestReviewSource, labelUnverified bool) {
	authorLower := strings.ToLower(strings.TrimSpace(author))
	hasApprove, hasChanges := false, false
	for _, r := range reviews {
		if strings.ToLower(strings.TrimSpace(r.Author)) == authorLower {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(r.State)) {
		case "CHANGES_REQUESTED":
			hasChanges = true
		case "APPROVED":
			hasApprove = true
		}
	}
	hasApprovedLabel := false
	for _, l := range labels {
		if strings.EqualFold(strings.TrimSpace(l), "approved") {
			hasApprovedLabel = true
			break
		}
	}
	switch {
	case hasChanges:
		return hub.PRReviewChangesRequested, hub.PRReviewSourceGitHub, false
	case hasApprove:
		return hub.PRReviewApproved, hub.PRReviewSourceGitHub, false
	default:
		return hub.PRReviewPending, hub.PRReviewSourceNone, hasApprovedLabel
	}
}

// Merge executes an explicit owner merge pinned to ExpectedHeadSHA with OpID
// idempotency. It re-verifies live OPEN / !Draft / !CONFLICTING / HeadSHA match
// before merging and immediately evicts the merged PR from local cache.
func (s *PullRequestsService) Merge(ctx context.Context, req hub.PullRequestMergeRequest) (hub.PullRequestOp, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return hub.PullRequestOp{}, err
	}
	defer end()

	repo, err := hub.NormalizeGitHubRepo(req.Repo)
	if err != nil || req.Number <= 0 || !hub.ValidCommitSHA(req.ExpectedHeadSHA) {
		return hub.PullRequestOp{}, errors.New("无效的 PR 仓库、编号或提交 SHA")
	}
	req.Repo = repo
	prID := fmt.Sprintf("%s#%d", repo, req.Number)
	if strings.TrimSpace(req.OpID) == "" {
		req.OpID = fmt.Sprintf("merge:%s:%s", prID, req.ExpectedHeadSHA)
	}

	s.mu.RLock()
	cfg := clonePRConfig(s.config)
	for _, op := range s.recentOps {
		if op.OpID == req.OpID && op.State == "done" {
			s.mu.RUnlock()
			return op, nil
		}
	}
	s.mu.RUnlock()

	if !cfg.Enabled || !cfg.HostAccessApproved {
		return hub.PullRequestOp{}, errors.New("请先显式启用并授权 GitHub PR 访问")
	}
	if !allConfiguredRepoSet(cfg)[repo] {
		return hub.PullRequestOp{}, fmt.Errorf("仓库 %s 不在已授权监控列表中", repo)
	}
	if s.provider == nil {
		return hub.PullRequestOp{}, errors.New("GitHub PR 提供方不可用")
	}
	if req.Method == "" {
		req.Method = cfg.DefaultMergeMethod
	}
	if req.Method == "" {
		req.Method = hub.PRMergeSquash
	}

	live, err := s.provider.ViewPR(ctx, repo, req.Number)
	if err != nil {
		return s.recordOp(prID, req.OpID, "merge", "error", err.Error()), err
	}
	if strings.ToUpper(live.State) != "OPEN" {
		s.evictPR(prID)
		err = fmt.Errorf("%s 当前状态为 %s，已从列表移除", prID, live.State)
		return s.recordOp(prID, req.OpID, "merge", "error", err.Error()), err
	}
	if live.IsDraft {
		err = fmt.Errorf("%s 仍处于 Draft 状态，拒绝合并", prID)
		return s.recordOp(prID, req.OpID, "merge", "error", err.Error()), err
	}
	if strings.EqualFold(live.Mergeable, "CONFLICTING") {
		err = fmt.Errorf("%s 存在合并冲突，请先解冲突", prID)
		return s.recordOp(prID, req.OpID, "merge", "error", err.Error()), err
	}
	if !strings.EqualFold(strings.TrimSpace(live.HeadSHA), strings.TrimSpace(req.ExpectedHeadSHA)) {
		err = fmt.Errorf("%s 提交已变化（期望 %s，当前 %s），请刷新复核后再合并", prID, shortSHA(req.ExpectedHeadSHA), shortSHA(live.HeadSHA))
		return s.recordOp(prID, req.OpID, "merge", "error", err.Error()), err
	}

	req.ExpectedHeadSHA = live.HeadSHA
	if err := s.provider.MergePR(ctx, req); err != nil {
		return s.recordOp(prID, req.OpID, "merge", "error", err.Error()), err
	}
	s.evictPR(prID)
	msg := fmt.Sprintf("已合并 %s（%s @ %s）", prID, req.Method, shortSHA(live.HeadSHA))
	return s.recordOp(prID, req.OpID, "merge", "done", msg), nil
}

// Override submits an authoritative owner review verdict and pins it to the
// current HeadSHA in the local ledger so subsequent refreshes do not flip it back.
func (s *PullRequestsService) Override(ctx context.Context, req hub.PullRequestOverrideRequest) (hub.PullRequestOp, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return hub.PullRequestOp{}, err
	}
	defer end()

	repo, err := hub.NormalizeGitHubRepo(req.Repo)
	if err != nil || req.Number <= 0 || (req.Status != hub.PRReviewApproved && req.Status != hub.PRReviewChangesRequested) {
		return hub.PullRequestOp{}, errors.New("无效的 PR 改判参数")
	}
	req.Repo = repo
	prID := fmt.Sprintf("%s#%d", repo, req.Number)
	if strings.TrimSpace(req.OpID) == "" {
		req.OpID = fmt.Sprintf("override:%s:%s:%d", prID, req.Status, time.Now().UTC().UnixMilli())
	}

	s.mu.RLock()
	cfg := clonePRConfig(s.config)
	s.mu.RUnlock()
	if !cfg.Enabled || !cfg.HostAccessApproved || !allConfiguredRepoSet(cfg)[repo] {
		return hub.PullRequestOp{}, errors.New("仓库未授权或未启用 GitHub PR 访问")
	}
	if s.provider == nil {
		return hub.PullRequestOp{}, errors.New("GitHub PR 提供方不可用")
	}
	live, err := s.provider.ViewPR(ctx, repo, req.Number)
	if err != nil {
		return s.recordOp(prID, req.OpID, "override", "error", err.Error()), err
	}
	if err := s.provider.OverrideReview(ctx, req); err != nil {
		return s.recordOp(prID, req.OpID, "override", "error", err.Error()), err
	}

	entry := prOverrideLedgerEntry{
		HeadSHA: live.HeadSHA,
		Status:  req.Status,
		Reason:  strings.TrimSpace(req.Reason),
		At:      time.Now().UTC().UnixMilli(),
	}
	s.mu.Lock()
	s.ledger[prID] = entry
	for i := range s.items {
		if s.items[i].ID == prID {
			s.items[i].HeadSHA = live.HeadSHA
			applyOwnerLedger(&s.items[i], entry)
			break
		}
	}
	sortPRItems(s.items)
	_ = s.persistLocked()
	s.mu.Unlock()

	msg := fmt.Sprintf("已改判 %s -> %s", prID, req.Status)
	return s.recordOp(prID, req.OpID, "override", "done", msg), nil
}

// PreflightConflicts performs a zero-token local merge-tree check ONLY when an
// authorized workspace is explicitly bound; otherwise explains the limit without
// cloning or guessing paths.
func (s *PullRequestsService) PreflightConflicts(ctx context.Context, workspace, baseRef, headSHA string, number int) (hub.PullRequestConflictPreflight, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return hub.PullRequestConflictPreflight{}, err
	}
	defer end()
	workspace = strings.TrimSpace(workspace)
	if workspace == "" || s.conflicts == nil {
		return hub.PullRequestConflictPreflight{
			Checked: false,
			Reason:  "当前群未绑定已授权的本地 Git 工作区，仅支持远端审阅与合并",
		}, nil
	}
	return s.conflicts.PreflightConflicts(ctx, workspace, baseRef, headSHA, number)
}

// Name implements product.AttentionSource.
func (s *PullRequestsService) Name() string { return "github-prs" }

// Collect implements product.AttentionSource, projecting cached open PRs that
// need owner decision or are ready to merge into the shared Attention Inbox.
// It is strictly read-only and never triggers network calls.
func (s *PullRequestsService) Collect(ctx context.Context) ([]hub.AttentionItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.config.Enabled {
		return nil, nil
	}
	out := make([]hub.AttentionItem, 0, len(s.items))
	for _, pr := range s.items {
		if pr.IsDraft {
			continue
		}
		severity := hub.AttentionOwnerTurn
		if pr.Mergeable == "CONFLICTING" || pr.CI.State == "failed" {
			severity = hub.AttentionProblem
		}
		summary := prAttentionSummary(pr)
		out = append(out, hub.AttentionItem{
			ID:        "github-prs:" + pr.ID,
			Source:    "github-prs",
			Kind:      hub.AttentionKindPullReview,
			Severity:  severity,
			GroupID:   pr.GroupID,
			TargetID:  pr.ID,
			Version:   pr.HeadSHA,
			Title:     fmt.Sprintf("%s#%d · %s", pr.Repo, pr.Number, pr.Title),
			Summary:   summary,
			Workspace: pr.Workspace,
			UpdatedAt: pr.UpdatedAt,
		})
	}
	return out, nil
}

func prAttentionSummary(pr hub.PullRequestItem) string {
	var parts []string
	switch pr.ReviewStatus {
	case hub.PRReviewApproved:
		parts = append(parts, "已通过")
	case hub.PRReviewChangesRequested:
		parts = append(parts, "需修改")
	case hub.PRReviewNeedsDecision:
		parts = append(parts, "待拍板")
	default:
		parts = append(parts, "待审")
	}
	if pr.ReviewStale {
		parts = append(parts, "提交已更新")
	}
	if pr.Mergeable == "CONFLICTING" {
		parts = append(parts, "有冲突")
	}
	if pr.CI.State == "failed" {
		parts = append(parts, "CI 失败")
	} else if pr.CI.State == "passed" {
		parts = append(parts, "CI 通过")
	}
	return strings.Join(parts, " · ")
}

func (s *PullRequestsService) evictPR(prID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.items[:0]
	for _, item := range s.items {
		if item.ID != prID {
			kept = append(kept, item)
		}
	}
	s.items = kept
	delete(s.ledger, prID)
	_ = s.persistLocked()
}

func (s *PullRequestsService) recordOp(prID, opID, kind, state, message string) hub.PullRequestOp {
	op := hub.PullRequestOp{
		OpID:    opID,
		PRID:    prID,
		Kind:    kind,
		State:   state,
		Message: message,
		At:      time.Now().UTC().UnixMilli(),
	}
	s.mu.Lock()
	s.recentOps = append([]hub.PullRequestOp{op}, s.recentOps...)
	if len(s.recentOps) > maxStoredPROps {
		s.recentOps = s.recentOps[:maxStoredPROps]
	}
	_ = s.persistLocked()
	s.mu.Unlock()
	return op
}

func sortPRItems(items []hub.PullRequestItem) {
	rank := func(item hub.PullRequestItem) int {
		if !item.IsDraft && item.ReviewStatus == hub.PRReviewApproved && item.Mergeable != "CONFLICTING" && !item.ReviewStale {
			return 0
		}
		if item.Mergeable == "CONFLICTING" {
			return 1
		}
		if item.ReviewStatus == hub.PRReviewNeedsDecision {
			return 2
		}
		if item.ReviewStatus == hub.PRReviewChangesRequested {
			return 3
		}
		if item.IsDraft {
			return 5
		}
		return 4
	}
	sort.Slice(items, func(i, j int) bool {
		ri, rj := rank(items[i]), rank(items[j])
		if ri != rj {
			return ri < rj
		}
		if items[i].UpdatedAt != items[j].UpdatedAt {
			return items[i].UpdatedAt > items[j].UpdatedAt
		}
		return items[i].ID < items[j].ID
	})
}

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 9 {
		return sha[:9]
	}
	return sha
}
