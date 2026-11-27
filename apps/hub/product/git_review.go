// INPUT: Saved task sessions (Detail) and the approved Git owner's GitReviewSource
// OUTPUT: GitReviewService: optional change statistics or selected-file coverage, file diff, stage/unstage/stage-all and explicit commit of a task workspace's repository, with joined shutdown
// POS: [L7 product service] Resolves the task to its saved workspace on every call; never pushes, pulls, merges, rebases, resets, discards or switches branches
package product

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/storage"
)

// GitReviewService resolves Git operations against a saved task workspace.
// Desktop review uses the read methods.
type GitReviewService struct {
	sessions hub.GitReviewSessions
	source   hub.GitReviewSource
	owner    concurrentOwner
}

func NewGitReviewService(sessions hub.GitReviewSessions, source hub.GitReviewSource) (*GitReviewService, error) {
	if storage.Missing(sessions) || storage.Missing(source) {
		return nil, errors.New("task sessions and an approved Git owner are required for Git review")
	}
	return &GitReviewService{sessions: sessions, source: source, owner: newConcurrentOwner(errGitReviewClosed)}, nil
}

func (s *GitReviewService) workspace(ctx context.Context, session string) (context.Context, func(), string, error) {
	ctx, end, err := s.owner.begin(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	detail, err := s.sessions.Detail(ctx, session)
	if err == nil && (detail.Session.ID != session || detail.Session.DeletedAt != 0) {
		err = hub.ErrNotFound
	}
	if err == nil && (detail.Session.Workspace == "" || !filepath.IsAbs(detail.Session.Workspace)) {
		err = errors.New("这个任务没有项目目录，无法查看 Git 改动")
	}
	if err != nil {
		end()
		return nil, nil, "", err
	}
	return ctx, end, detail.Session.Workspace, nil
}

// Status reads the repository containing the task workspace.
func (s *GitReviewService) Status(ctx context.Context, session string) (hub.GitReviewStatus, error) {
	ctx, end, workspace, err := s.workspace(ctx, session)
	if err != nil {
		return hub.GitReviewStatus{}, err
	}
	defer end()
	return s.source.GitReviewStatus(ctx, workspace)
}

// StatusWithStats reads the status and any available line counts for the Git
// review tree. Sources without this capability still return ordinary status.
func (s *GitReviewService) StatusWithStats(ctx context.Context, session string) (hub.GitReviewStatus, error) {
	ctx, end, workspace, err := s.workspace(ctx, session)
	if err != nil {
		return hub.GitReviewStatus{}, err
	}
	defer end()
	if stats, ok := s.source.(interface {
		GitReviewStatusWithStats(context.Context, string) (hub.GitReviewStatus, error)
	}); ok {
		return stats.GitReviewStatusWithStats(ctx, workspace)
	}
	return s.source.GitReviewStatus(ctx, workspace)
}

// StatusIncluding reports whether the selected workspace-relative path was
// checked even when the repository's bounded change list omits other paths.
func (s *GitReviewService) StatusIncluding(ctx context.Context, session, path string) (status hub.GitReviewStatus, selectedChecked bool, err error) {
	if path == "" {
		status, err = s.Status(ctx, session)
		return status, false, err
	}
	if !hub.ValidGitReviewPath(path) || path == "." {
		return status, false, errors.New("文件路径无效")
	}
	ctx, end, workspace, err := s.workspace(ctx, session)
	if err != nil {
		return status, false, err
	}
	defer end()
	if selected, ok := s.source.(interface {
		GitReviewStatusIncluding(context.Context, string, string) (hub.GitReviewStatus, error)
	}); ok {
		status, err = selected.GitReviewStatusIncluding(ctx, workspace, path)
		return status, err == nil, err
	}
	status, err = s.source.GitReviewStatus(ctx, workspace)
	return status, err == nil && status.Hidden() == 0, err
}

// Diff reads both bounded sides of one listed file.
func (s *GitReviewService) Diff(ctx context.Context, session string, request hub.GitDiffRequest) (hub.GitFileDiff, error) {
	ctx, end, workspace, err := s.workspace(ctx, session)
	if err != nil {
		return hub.GitFileDiff{}, err
	}
	defer end()
	return s.source.GitReviewDiff(ctx, workspace, request)
}

// Stage stages explicit paths the user chose.
func (s *GitReviewService) Stage(ctx context.Context, session string, paths []string) error {
	if err := hub.ValidateGitReviewPaths(paths); err != nil {
		return err
	}
	ctx, end, workspace, err := s.workspace(ctx, session)
	if err != nil {
		return err
	}
	defer end()
	return s.source.GitReviewStage(ctx, workspace, append([]string(nil), paths...), false)
}

// StageAll stages every unstaged and untracked change ("全部暂存").
func (s *GitReviewService) StageAll(ctx context.Context, session string) error {
	ctx, end, workspace, err := s.workspace(ctx, session)
	if err != nil {
		return err
	}
	defer end()
	return s.source.GitReviewStage(ctx, workspace, nil, true)
}

// Unstage returns explicit paths to their HEAD state in the index only.
func (s *GitReviewService) Unstage(ctx context.Context, session string, paths []string) error {
	if err := hub.ValidateGitReviewPaths(paths); err != nil {
		return err
	}
	ctx, end, workspace, err := s.workspace(ctx, session)
	if err != nil {
		return err
	}
	defer end()
	return s.source.GitReviewUnstage(ctx, workspace, append([]string(nil), paths...))
}

// Commit commits the staged changes with the user's message when HEAD and the
// staged set still match fingerprint (the status the user reviewed).
func (s *GitReviewService) Commit(ctx context.Context, session, message, fingerprint string) (hub.GitCommitReceipt, error) {
	message, err := hub.GitCommitMessage(message)
	if err != nil {
		return hub.GitCommitReceipt{}, err
	}
	if !hub.ValidGitReviewFingerprint(fingerprint) {
		return hub.GitCommitReceipt{}, errors.New("请先刷新 Git 状态再提交")
	}
	ctx, end, workspace, err := s.workspace(ctx, session)
	if err != nil {
		return hub.GitCommitReceipt{}, err
	}
	defer end()
	return s.source.GitReviewCommit(ctx, workspace, message, fingerprint)
}

// Close cancels and joins every in-flight review call before the Git owner closes.
func (s *GitReviewService) Close(ctx context.Context) error { return s.owner.close(ctx) }
