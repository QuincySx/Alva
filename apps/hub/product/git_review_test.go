// INPUT: Fake task sessions, a counting fake Git source and a real approved Manager over a temporary repository and temporary HOME
// OUTPUT: Task-to-workspace resolution, validation before any Git call, the real status→stage→commit flow with line statistics and closed-owner refusal
// POS: [L7 product tests] Never touches a user repository, the user's HOME or global Git configuration
package product

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/worktree"
)

type gitReviewSessionsFixture map[string]hub.Session

func (f gitReviewSessionsFixture) Detail(_ context.Context, id string) (hub.Detail, error) {
	session, ok := f[id]
	if !ok {
		return hub.Detail{}, hub.ErrNotFound
	}
	return hub.Detail{Session: session}, nil
}

type gitReviewSourceFixture struct {
	calls      int
	workspaces []string
}

func (f *gitReviewSourceFixture) record(workspace string) {
	f.calls++
	f.workspaces = append(f.workspaces, workspace)
}
func (f *gitReviewSourceFixture) GitReviewStatus(_ context.Context, workspace string) (hub.GitReviewStatus, error) {
	f.record(workspace)
	return hub.GitReviewStatus{Toplevel: workspace}, nil
}
func (f *gitReviewSourceFixture) GitReviewDiff(_ context.Context, workspace string, request hub.GitDiffRequest) (hub.GitFileDiff, error) {
	f.record(workspace)
	return hub.GitFileDiff{Path: request.Path}, nil
}
func (f *gitReviewSourceFixture) GitReviewStage(_ context.Context, workspace string, _ []string, _ bool) error {
	f.record(workspace)
	return nil
}
func (f *gitReviewSourceFixture) GitReviewUnstage(_ context.Context, workspace string, _ []string) error {
	f.record(workspace)
	return nil
}
func (f *gitReviewSourceFixture) GitReviewCommit(_ context.Context, workspace, _, _ string) (hub.GitCommitReceipt, error) {
	f.record(workspace)
	return hub.GitCommitReceipt{}, nil
}

func TestGitReviewResolvesTheSavedWorkspaceAndValidatesBeforeGit(t *testing.T) {
	workspace := t.TempDir()
	sessions := gitReviewSessionsFixture{
		"session-live":    {ID: "session-live", Workspace: workspace},
		"session-deleted": {ID: "session-deleted", Workspace: workspace, DeletedAt: 1},
		"session-chat":    {ID: "session-chat"},
	}
	source := &gitReviewSourceFixture{}
	service, err := NewGitReviewService(sessions, source)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if status, err := service.Status(ctx, "session-live"); err != nil || status.Toplevel != workspace {
		t.Fatal("status did not use the saved workspace", status, err)
	}
	if status, err := service.StatusWithStats(ctx, "session-live"); err != nil || status.Toplevel != workspace {
		t.Fatal("stats did not fall back to the source's ordinary status", status, err)
	}
	if _, err = service.Status(ctx, "session-deleted"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("deleted task reviewed", err)
	}
	if _, err = service.Status(ctx, "session-missing"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("unknown task reviewed", err)
	}
	if _, err = service.Status(ctx, "session-chat"); err == nil || !strings.Contains(err.Error(), "没有项目目录") {
		t.Fatal("task without a workspace reviewed", err)
	}
	calls := source.calls
	for name, call := range map[string]func() error{
		"empty message": func() error {
			_, err := service.Commit(ctx, "session-live", " \n ", strings.Repeat("a", 64))
			return err
		},
		"bad fingerprint":  func() error { _, err := service.Commit(ctx, "session-live", "message", "stale"); return err },
		"no paths":         func() error { return service.Stage(ctx, "session-live", nil) },
		"escaping path":    func() error { return service.Stage(ctx, "session-live", []string{"../outside"}) },
		"git metadata":     func() error { return service.Unstage(ctx, "session-live", []string{".git/config"}) },
		"duplicated paths": func() error { return service.Unstage(ctx, "session-live", []string{"a.txt", "a.txt"}) },
	} {
		if err := call(); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	if source.calls != calls {
		t.Fatal("invalid requests reached Git")
	}
	if err = service.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Status(ctx, "session-live"); err == nil {
		t.Fatal("closed review owner admitted a call")
	}
	if _, err = NewGitReviewService(nil, source); err == nil {
		t.Fatal("missing sessions accepted")
	}
}

func TestGitReviewStagesAndCommitsATaskRepositoryWithTheUsersIdentity(t *testing.T) {
	ctx := t.Context()
	repo, home := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\n\tname = Product Fixture\n\temail = product@example.invalid\n[commit]\n\tgpgsign = false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
		cmd.Dir = repo
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_TERMINAL_PROMPT=0"}
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(data))
		}
		return strings.TrimSpace(string(data))
	}
	git("init", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manager, err := worktree.New(worktree.Config{GitExecutable: "/usr/bin/git", Root: filepath.Join(t.TempDir(), "managed"), ApprovedHostAccess: true, UserGit: worktree.UserGit{Home: home}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close(context.Background()) })
	service, err := NewGitReviewService(gitReviewSessionsFixture{"session-repo": {ID: "session-repo", Workspace: repo}}, manager)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	status, err := service.StatusWithStats(ctx, "session-repo")
	if err != nil || status.Head != "" || status.Untracked != 1 || status.Branch != "main" {
		t.Fatal("initial status", status, err)
	}
	if stats := status.Files[0].UnstagedStats; stats == nil || *stats != (hub.GitLineStats{Added: 1}) {
		t.Fatalf("initial untracked statistics %+v", stats)
	}
	if err = service.StageAll(ctx, "session-repo"); err != nil {
		t.Fatal(err)
	}
	if status, err = service.StatusWithStats(ctx, "session-repo"); err != nil || status.Staged != 1 {
		t.Fatal("staged status", status, err)
	}
	if stats := status.Files[0].StagedStats; stats == nil || *stats != (hub.GitLineStats{Added: 1}) {
		t.Fatalf("initial staged statistics %+v", stats)
	}
	diff, err := service.Diff(ctx, "session-repo", hub.GitDiffRequest{Path: "notes.txt", Side: hub.GitDiffStaged})
	if err != nil || diff.Old != "" || diff.New != "draft\n" {
		t.Fatal("first-commit staged diff", diff, err)
	}
	receipt, err := service.Commit(ctx, "session-repo", "  First notes  \n", status.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Subject != "First notes" || receipt.Commit != git("rev-parse", "HEAD") || git("log", "-1", "--format=%an|%s") != "Product Fixture|First notes" {
		t.Fatal("commit receipt or identity", receipt)
	}
}
