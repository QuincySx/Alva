package localcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

// GHCLIProvider implements hub.PullRequestProvider using the explicit user-approved
// `gh` CLI executable. It never runs automatically at startup; every method is
// invoked only after the user explicitly approves GitHub PR access.
type GHCLIProvider struct {
	Executable string
}

func (p GHCLIProvider) bin() (string, error) {
	if strings.TrimSpace(p.Executable) != "" {
		return p.Executable, nil
	}
	path, err := exec.LookPath("gh")
	if err != nil {
		return "", errors.New("未找到 gh 命令行工具")
	}
	return path, nil
}

func (p GHCLIProvider) run(ctx context.Context, timeout time.Duration, args ...string) ([]byte, error) {
	bin, err := p.bin()
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return stdout.Bytes(), nil
}

type ghPRJSON struct {
	Number       int    `json:"number"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	URL          string `json:"url"`
	State        string `json:"state"`
	IsDraft      bool   `json:"isDraft"`
	BaseRefName  string `json:"baseRefName"`
	HeadRefName  string `json:"headRefName"`
	HeadRefOid   string `json:"headRefOid"`
	Additions    int    `json:"additions"`
	Deletions    int    `json:"deletions"`
	ChangedFiles int    `json:"changedFiles"`
	Mergeable    string `json:"mergeable"`
	UpdatedAt    string `json:"updatedAt"`
	Author       struct {
		Login string `json:"login"`
	} `json:"author"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Reviews []struct {
		Author struct {
			Login string `json:"login"`
		} `json:"author"`
		State string `json:"state"`
	} `json:"reviews"`
	StatusCheckRollup []struct {
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		State      string `json:"state"`
	} `json:"statusCheckRollup"`
}

const ghPRFields = "number,title,body,url,state,isDraft,baseRefName,headRefName,headRefOid,additions,deletions,changedFiles,mergeable,updatedAt,author,labels,reviews,statusCheckRollup"

func (p GHCLIProvider) ListOpenPRs(ctx context.Context, repos []string) ([]hub.PullRequestItem, error) {
	var all []hub.PullRequestItem
	for _, repo := range repos {
		norm, err := hub.NormalizeGitHubRepo(repo)
		if err != nil {
			return nil, err
		}
		raw, err := p.run(ctx, 20*time.Second, "pr", "list", "-R", norm, "--state", "open", "--limit", "30", "--json", ghPRFields)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", norm, err)
		}
		var nodes []ghPRJSON
		if err := json.Unmarshal(raw, &nodes); err != nil {
			return nil, fmt.Errorf("%s: 无法解析 gh 输出: %w", norm, err)
		}
		for _, n := range nodes {
			all = append(all, convertGHPR(norm, n))
		}
	}
	return all, nil
}

func (p GHCLIProvider) ViewPR(ctx context.Context, repo string, number int) (hub.PullRequestItem, error) {
	norm, err := hub.NormalizeGitHubRepo(repo)
	if err != nil {
		return hub.PullRequestItem{}, err
	}
	raw, err := p.run(ctx, 15*time.Second, "pr", "view", strconv.Itoa(number), "-R", norm, "--json", ghPRFields)
	if err != nil {
		return hub.PullRequestItem{}, err
	}
	var node ghPRJSON
	if err := json.Unmarshal(raw, &node); err != nil {
		return hub.PullRequestItem{}, err
	}
	return convertGHPR(norm, node), nil
}

func (p GHCLIProvider) MergePR(ctx context.Context, req hub.PullRequestMergeRequest) error {
	args := []string{
		"pr", "merge", strconv.Itoa(req.Number),
		"-R", req.Repo,
		"--" + string(req.Method),
		"--match-head-commit", req.ExpectedHeadSHA,
	}
	if req.Method != hub.PRMergeRebase {
		if strings.TrimSpace(req.Subject) != "" {
			args = append(args, "--subject", req.Subject)
		}
		if strings.TrimSpace(req.Body) != "" {
			args = append(args, "--body", req.Body)
		}
	}
	if req.DeleteBranch {
		args = append(args, "--delete-branch")
	}
	_, err := p.run(ctx, 30*time.Second, args...)
	return err
}

func (p GHCLIProvider) OverrideReview(ctx context.Context, req hub.PullRequestOverrideRequest) error {
	flag := "--approve"
	body := strings.TrimSpace(req.Reason)
	if req.Status == hub.PRReviewChangesRequested {
		flag = "--request-changes"
		if body == "" {
			body = "Changes requested from Alva."
		}
	} else if body == "" {
		body = "Approved from Alva."
	}
	_, err := p.run(ctx, 20*time.Second, "pr", "review", strconv.Itoa(req.Number), "-R", req.Repo, flag, "--body", body)
	return err
}

func convertGHPR(repo string, n ghPRJSON) hub.PullRequestItem {
	labels := make([]string, 0, len(n.Labels))
	for _, l := range n.Labels {
		labels = append(labels, l.Name)
	}
	reviews := make([]struct {
		Author string
		State  string
	}, 0, len(n.Reviews))
	for _, r := range n.Reviews {
		reviews = append(reviews, struct {
			Author string
			State  string
		}{Author: r.Author.Login, State: r.State})
	}
	status, source, unverified := product.ResolveAuthoritativeReviewStatus(n.Author.Login, reviews, labels)
	ci := summarizeGHCI(n.StatusCheckRollup)
	var updatedAt int64
	if parsed, err := time.Parse(time.RFC3339, n.UpdatedAt); err == nil {
		updatedAt = parsed.UnixMilli()
	}
	excerpt := strings.TrimSpace(n.Body)
	if len(excerpt) > 240 {
		excerpt = excerpt[:240]
	}
	return hub.PullRequestItem{
		ID:              fmt.Sprintf("%s#%d", repo, n.Number),
		Repo:            repo,
		Number:          n.Number,
		URL:             n.URL,
		Title:           n.Title,
		Excerpt:         excerpt,
		Author:          n.Author.Login,
		State:           strings.ToUpper(n.State),
		IsDraft:         n.IsDraft,
		BaseRef:         n.BaseRefName,
		HeadRef:         n.HeadRefName,
		HeadSHA:         n.HeadRefOid,
		Additions:       n.Additions,
		Deletions:       n.Deletions,
		ChangedFiles:    n.ChangedFiles,
		Mergeable:       strings.ToUpper(n.Mergeable),
		AllowedMethods:  []hub.PullRequestMergeMethod{hub.PRMergeSquash, hub.PRMergeCommit, hub.PRMergeRebase},
		ReviewStatus:    status,
		ReviewSource:    source,
		LabelUnverified: unverified,
		CI:              ci,
		UpdatedAt:       updatedAt,
	}
}

func summarizeGHCI(checks []struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}) hub.PullRequestCI {
	ci := hub.PullRequestCI{State: "none", Total: len(checks)}
	for _, c := range checks {
		concl := strings.ToUpper(strings.TrimSpace(c.Conclusion))
		state := strings.ToUpper(strings.TrimSpace(c.State))
		st := strings.ToUpper(strings.TrimSpace(c.Status))
		switch {
		case concl == "FAILURE" || concl == "TIMED_OUT" || concl == "CANCELLED" || state == "FAILURE" || state == "ERROR":
			ci.Failed++
		case concl == "SUCCESS" || concl == "NEUTRAL" || concl == "SKIPPED" || state == "SUCCESS":
			ci.Passed++
		case st != "" || state == "PENDING":
			ci.Pending++
		}
	}
	switch {
	case ci.Failed > 0:
		ci.State = "failed"
	case ci.Pending > 0:
		ci.State = "pending"
	case ci.Passed > 0:
		ci.State = "passed"
	}
	return ci
}

// GitMergeTreeChecker runs a zero-token read-only `git merge-tree` preflight
// inside an explicitly authorized local project checkout without modifying the
// working tree or index.
type GitMergeTreeChecker struct {
	GitExecutable string
}

func (c GitMergeTreeChecker) PreflightConflicts(ctx context.Context, workspace, baseRef, headSHA string, number int) (hub.PullRequestConflictPreflight, error) {
	gitBin := strings.TrimSpace(c.GitExecutable)
	if gitBin == "" {
		return hub.PullRequestConflictPreflight{Checked: false, Reason: "未启用受权 Git 可执行文件"}, nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	fetchRef := fmt.Sprintf("pull/%d/head", number)
	if baseRef == "" {
		baseRef = "main"
	}
	fetch := exec.CommandContext(runCtx, gitBin, "-C", workspace, "fetch", "--quiet", "origin", baseRef, fetchRef)
	if out, err := fetch.CombinedOutput(); err != nil {
		return hub.PullRequestConflictPreflight{Checked: false, Reason: strings.TrimSpace(string(out))}, err
	}
	targetHead := strings.TrimSpace(headSHA)
	if targetHead == "" {
		targetHead = "FETCH_HEAD"
	}
	cmd := exec.CommandContext(runCtx, gitBin, "-C", workspace, "merge-tree", "--write-tree", "--name-only", "origin/"+baseRef, targetHead)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return hub.PullRequestConflictPreflight{Checked: true, Clean: true}, nil
	}
	var conflicts []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "CONFLICT ") {
			conflicts = append(conflicts, line)
		}
	}
	if len(conflicts) == 0 {
		// git merge-tree prints tree OID on line 1, then conflicted filenames before blank line.
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		for i := 1; i < len(lines); i++ {
			l := strings.TrimSpace(lines[i])
			if l == "" {
				break
			}
			conflicts = append(conflicts, l)
		}
	}
	return hub.PullRequestConflictPreflight{
		Checked:       true,
		Clean:         false,
		ConflictFiles: conflicts,
	}, nil
}
