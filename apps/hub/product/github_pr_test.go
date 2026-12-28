package product

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

type fakePRProvider struct {
	open     []hub.PullRequestItem
	liveByID map[string]hub.PullRequestItem
	merges   atomic.Int32
	lastReq  hub.PullRequestMergeRequest
	overrides atomic.Int32
}

func (f *fakePRProvider) ListOpenPRs(_ context.Context, repos []string) ([]hub.PullRequestItem, error) {
	allowed := map[string]bool{}
	for _, r := range repos {
		allowed[r] = true
	}
	var out []hub.PullRequestItem
	for _, item := range f.open {
		if allowed[item.Repo] {
			out = append(out, item)
		}
	}
	return out, nil
}

func (f *fakePRProvider) ViewPR(_ context.Context, repo string, number int) (hub.PullRequestItem, error) {
	id := repo + "#" + itoa(number)
	if item, ok := f.liveByID[id]; ok {
		return item, nil
	}
	for _, item := range f.open {
		if item.Repo == repo && item.Number == number {
			return item, nil
		}
	}
	return hub.PullRequestItem{}, errors.New("not found")
}

func (f *fakePRProvider) MergePR(_ context.Context, req hub.PullRequestMergeRequest) error {
	f.merges.Add(1)
	f.lastReq = req
	return nil
}

func (f *fakePRProvider) OverrideReview(_ context.Context, _ hub.PullRequestOverrideRequest) error {
	f.overrides.Add(1)
	return nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

type fakeConflictChecker struct {
	calls atomic.Int32
	res   hub.PullRequestConflictPreflight
}

func (f *fakeConflictChecker) PreflightConflicts(context.Context, string, string, string, int) (hub.PullRequestConflictPreflight, error) {
	f.calls.Add(1)
	return f.res, nil
}

func TestPullRequestsExplicitOptInAuthoritativeReviewMergeAndAttention(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dataDir := filepath.Join(t.TempDir(), "pr-data")

	// Authoritative review check: never trust spoofable Approved label or self-review.
	st, src, unverified := ResolveAuthoritativeReviewStatus("alice", []struct {
		Author string
		State  string
	}{{Author: "alice", State: "APPROVED"}}, []string{"Approved"})
	if st != hub.PRReviewPending || src != hub.PRReviewSourceNone || !unverified {
		t.Fatalf("spoofable label/self-review promoted status: (%v, %v, %v)", st, src, unverified)
	}

	provider := &fakePRProvider{
		open: []hub.PullRequestItem{
			{
				Repo:         "quincysx/alva",
				Number:       12,
				URL:          "https://github.com/QuincySx/Alva/pull/12",
				Title:        "Add group PR panel",
				Author:       "bob",
				State:        "OPEN",
				BaseRef:      "main",
				HeadRef:      "feat/pr-panel",
				HeadSHA:      "1111111aaaaaaa",
				Mergeable:    "MERGEABLE",
				ReviewStatus: hub.PRReviewApproved,
				ReviewSource: hub.PRReviewSourceGitHub,
				CI:           hub.PullRequestCI{State: "pending", Total: 1, Pending: 1},
				UpdatedAt:    1000,
			},
		},
		liveByID: map[string]hub.PullRequestItem{},
	}
	conflicts := &fakeConflictChecker{res: hub.PullRequestConflictPreflight{Checked: true, Clean: false, ConflictFiles: []string{"README.md"}}}
	svc, err := NewPullRequestsService(dataDir, provider, conflicts)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(ctx)

	// Opening never creates github-prs directory or calls provider.
	if _, err := os.Stat(filepath.Join(dataDir, githubPRStateDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Open unexpectedly created github-prs dir: %v", err)
	}
	if _, err := svc.Refresh(ctx, hub.PullRequestQuery{}); err == nil {
		t.Fatal("Refresh succeeded without explicit opt-in and approval")
	}

	// Explicitly enable, approve host access, and bind repo to group grp-1.
	cfg, err := svc.SaveConfig(ctx, hub.PullRequestConfig{
		Enabled:            true,
		HostAccessApproved: true,
		DefaultMergeMethod: hub.PRMergeSquash,
		GroupRepos:         map[string][]string{"grp-1": {"QuincySx/Alva"}},
	})
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if cfg.Revision != 1 || len(cfg.Repos) != 1 || cfg.Repos[0] != "quincysx/alva" {
		t.Fatalf("unexpected normalized config: %+v", cfg)
	}

	snap, err := svc.Refresh(ctx, hub.PullRequestQuery{GroupID: "grp-1"})
	if err != nil || len(snap.Items) != 1 || snap.Items[0].ID != "quincysx/alva#12" {
		t.Fatalf("Refresh failed: %+v err=%v", snap, err)
	}

	// AttentionSource projects the PR into grp-1.
	attItems, err := svc.Collect(ctx)
	if err != nil || len(attItems) != 1 || attItems[0].GroupID != "grp-1" || attItems[0].Version != "1111111aaaaaaa" {
		t.Fatalf("AttentionSource Collect mismatch: %+v err=%v", attItems, err)
	}

	// Owner override pins to current HeadSHA and survives refresh; newer SHA marks ReviewStale.
	if _, err := svc.Override(ctx, hub.PullRequestOverrideRequest{
		Repo:   "quincysx/alva",
		Number: 12,
		Status: hub.PRReviewChangesRequested,
		Reason: "need error check",
	}); err != nil {
		t.Fatalf("Override: %v", err)
	}
	afterOverride, err := svc.Refresh(ctx, hub.PullRequestQuery{GroupID: "grp-1"})
	if err != nil || afterOverride.Items[0].ReviewStatus != hub.PRReviewChangesRequested || afterOverride.Items[0].ReviewStale {
		t.Fatalf("owner override did not stick on same SHA: %+v err=%v", afterOverride.Items, err)
	}
	provider.open[0].HeadSHA = "2222222bbbbbbb"
	afterNewCommit, err := svc.Refresh(ctx, hub.PullRequestQuery{GroupID: "grp-1"})
	if err != nil || !afterNewCommit.Items[0].ReviewStale {
		t.Fatalf("expected ReviewStale=true after new commit: %+v err=%v", afterNewCommit.Items, err)
	}

	// Merge refuses SHA drift!
	if _, err := svc.Merge(ctx, hub.PullRequestMergeRequest{
		OpID:            "op-drift",
		Repo:            "quincysx/alva",
		Number:          12,
		ExpectedHeadSHA: "1111111aaaaaaa",
	}); err == nil || !strings.Contains(err.Error(), "提交已变化") {
		t.Fatalf("expected SHA drift refusal, got %v", err)
	}
	if provider.merges.Load() != 0 {
		t.Fatal("SHA drift still called MergePR")
	}

	// Merge succeeds on matching SHA even while CI is pending, evicts PR, and deduplicates OpID.
	op1, err := svc.Merge(ctx, hub.PullRequestMergeRequest{
		OpID:            "op-merge-12",
		Repo:            "quincysx/alva",
		Number:          12,
		ExpectedHeadSHA: "2222222bbbbbbb",
	})
	if err != nil || op1.State != "done" || provider.merges.Load() != 1 {
		t.Fatalf("Merge failed: op=%+v merges=%d err=%v", op1, provider.merges.Load(), err)
	}
	op2, err := svc.Merge(ctx, hub.PullRequestMergeRequest{
		OpID:            "op-merge-12",
		Repo:            "quincysx/alva",
		Number:          12,
		ExpectedHeadSHA: "2222222bbbbbbb",
	})
	if err != nil || op2.OpID != op1.OpID || provider.merges.Load() != 1 {
		t.Fatalf("duplicate OpID replayed merge: op=%+v merges=%d err=%v", op2, provider.merges.Load(), err)
	}
	afterMerge, _ := svc.Snapshot(ctx, hub.PullRequestQuery{GroupID: "grp-1"})
	if len(afterMerge.Items) != 0 {
		t.Fatalf("merged PR was not evicted from cache: %+v", afterMerge.Items)
	}
	if remaining, _ := svc.Collect(ctx); len(remaining) != 0 {
		t.Fatalf("merged PR still in AttentionSource: %+v", remaining)
	}

	// Conflict preflight respects five-location separation: unchecked when no local workspace bound.
	noWS, err := svc.PreflightConflicts(ctx, "", "main", "2222222bbbbbbb", 12)
	if err != nil || noWS.Checked || conflicts.calls.Load() != 0 {
		t.Fatalf("expected Checked=false without bound workspace: %+v calls=%d err=%v", noWS, conflicts.calls.Load(), err)
	}
	withWS, err := svc.PreflightConflicts(ctx, "/authorized/repo", "main", "2222222bbbbbbb", 12)
	if err != nil || !withWS.Checked || withWS.Clean || len(withWS.ConflictFiles) != 1 || conflicts.calls.Load() != 1 {
		t.Fatalf("expected local conflict files with bound workspace: %+v err=%v", withWS, err)
	}
}
