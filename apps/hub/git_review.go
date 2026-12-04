// INPUT: context and bounded pure values read from the task workspace's Git repository
// OUTPUT: GitReviewStatus/GitChangedFile/GitLineStats/GitFileDiff/GitCommitReceipt, the GitReviewSource and GitReviewSessions ports, path/message validation and the not-a-repository sentinel
// POS: [L7 Hub product] Contract for read-only desktop review and separate backend index and commit operations.
package hub

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	// MaxGitReviewFiles is how many changed files one status lists; the rest
	// are only counted ("还有 N 个文件").
	MaxGitReviewFiles = 500
	// MaxGitReviewPaths bounds one explicit stage/unstage request.
	MaxGitReviewPaths = 4096
	// MaxGitDiffBytes bounds the text comparison. Raster revisions have their own input budget.
	MaxGitDiffBytes      = 256 << 10
	MaxGitImageDiffBytes = 20 << 20
	// MaxGitCommitMessage bounds the commit message the user typed.
	MaxGitCommitMessage = 64 << 10
	// GitCommitSubjectHint is the conventional first-line length the commit box hints at.
	GitCommitSubjectHint = 72
)

// ErrGitReviewNotRepository means the task workspace is not inside a Git work tree.
var ErrGitReviewNotRepository = errors.New("当前工作区不是 Git 仓库")

// GitChange names one side of a file change as Git reports it.
type GitChange string

const (
	GitUnchanged   GitChange = ""
	GitModified    GitChange = "modified"
	GitAdded       GitChange = "added"
	GitDeleted     GitChange = "deleted"
	GitRenamed     GitChange = "renamed"
	GitCopied      GitChange = "copied"
	GitTypeChanged GitChange = "typechange"
	GitUntracked   GitChange = "untracked"
	GitConflicted  GitChange = "conflicted"
)

// GitLineStats counts added and removed text lines on one side of a change.
type GitLineStats struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

// GitChangedFile is one `git status --porcelain=v2` entry. Staged compares
// HEAD with the index; Unstaged compares the index with the work tree, or is
// GitUntracked. OrigPath is the source of a rename or copy. A nil line stats
// pointer means the count was unavailable or was not requested.
type GitChangedFile struct {
	Path          string        `json:"path"`
	OrigPath      string        `json:"orig_path,omitempty"`
	Staged        GitChange     `json:"staged,omitempty"`
	Unstaged      GitChange     `json:"unstaged,omitempty"`
	Submodule     bool          `json:"submodule,omitempty"`
	StagedStats   *GitLineStats `json:"staged_stats,omitempty"`
	UnstagedStats *GitLineStats `json:"unstaged_stats,omitempty"`
}

// Conflicted reports an unmerged entry; it is never staged from Alva.
func (f GitChangedFile) Conflicted() bool { return f.Staged == GitConflicted }

// GitReviewStatus is one bounded status read of the repository containing a
// task workspace. Counts cover every entry; Files lists at most
// MaxGitReviewFiles of them. Fingerprint identifies HEAD plus the staged set
// the user saw, so a commit refuses when either changed meanwhile.
type GitReviewStatus struct {
	Toplevel    string           `json:"toplevel"`
	Branch      string           `json:"branch,omitempty"`
	Detached    bool             `json:"detached,omitempty"`
	Head        string           `json:"head,omitempty"`
	Upstream    string           `json:"upstream,omitempty"`
	Ahead       int              `json:"ahead,omitempty"`
	Behind      int              `json:"behind,omitempty"`
	Operation   string           `json:"operation,omitempty"` // merge, rebase, cherry-pick or revert in progress
	Files       []GitChangedFile `json:"files,omitempty"`
	Total       int              `json:"total"`
	Staged      int              `json:"staged"`
	Unstaged    int              `json:"unstaged"`
	Untracked   int              `json:"untracked"`
	Conflicted  int              `json:"conflicted"`
	Fingerprint string           `json:"fingerprint"`
}

// Hidden is how many changed files the status counted but did not list.
func (s GitReviewStatus) Hidden() int { return max(0, s.Total-len(s.Files)) }

// GitDiffStaged and GitDiffUnstaged select which side of a changed file a diff
// compares: HEAD with the index, or the index with the work tree.
const (
	GitDiffStaged   = "staged"
	GitDiffUnstaged = "unstaged"
)

// GitDiffRequest selects one listed file and side.
type GitDiffRequest struct {
	Path     string `json:"path"`
	OrigPath string `json:"orig_path,omitempty"`
	Side     string `json:"side"`
}

// GitFileDiff carries both bounded sides of one file for the shared diff
// view. Raster images use Images and leave Old/New empty. Other binary and oversized sides carry metadata.
type GitFileDiff struct {
	Images    *GitImageVersions `json:"-"`
	Path      string            `json:"path"`
	OrigPath  string            `json:"orig_path,omitempty"`
	Side      string            `json:"side"`
	Old       string            `json:"old,omitempty"`
	New       string            `json:"new,omitempty"`
	OldSize   int64             `json:"old_size"`
	NewSize   int64             `json:"new_size"`
	Binary    bool              `json:"binary,omitempty"`
	TooLarge  bool              `json:"too_large,omitempty"`
	Symlink   bool              `json:"symlink,omitempty"`
	Submodule bool              `json:"submodule,omitempty"`
}

// GitImageVersions contains literal encoded rasters from the requested Git sides.
// A nil side denotes a file absent in that version.
type GitImageVersions struct{ Before, After []byte }

// GitCommitReceipt is what an explicit commit actually created.
type GitCommitReceipt struct {
	Commit  string `json:"commit"`
	Branch  string `json:"branch,omitempty"`
	Subject string `json:"subject"`
}

// GitReviewSource is the approved Git owner's review capability. Every method
// works on the repository containing workspace.
type GitReviewSource interface {
	GitReviewStatus(ctx context.Context, workspace string) (GitReviewStatus, error)
	GitReviewDiff(ctx context.Context, workspace string, request GitDiffRequest) (GitFileDiff, error)
	// GitReviewStage stages the listed paths, or every unstaged/untracked entry when all is true.
	GitReviewStage(ctx context.Context, workspace string, paths []string, all bool) error
	GitReviewUnstage(ctx context.Context, workspace string, paths []string) error
	// GitReviewCommit commits the index when HEAD and the staged set still match fingerprint.
	GitReviewCommit(ctx context.Context, workspace, message, fingerprint string) (GitCommitReceipt, error)
}

// GitReviewSessions resolves a task to its saved workspace.
type GitReviewSessions interface {
	Detail(context.Context, string) (Detail, error)
}

// ValidGitReviewPath accepts a clean repository-relative path outside .git.
func ValidGitReviewPath(path string) bool {
	if path == "" || len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsRune(path, 0) || !filepath.IsLocal(path) || filepath.Clean(path) != path {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// ValidateGitReviewPaths checks one explicit stage/unstage selection.
func ValidateGitReviewPaths(paths []string) error {
	if len(paths) == 0 || len(paths) > MaxGitReviewPaths {
		return errors.New("请选择要操作的文件")
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if !ValidGitReviewPath(path) || seen[path] {
			return errors.New("文件路径无效")
		}
		seen[path] = true
	}
	return nil
}

// GitCommitMessage trims and checks the message typed in the commit box.
func GitCommitMessage(message string) (string, error) {
	message = strings.TrimSpace(message)
	switch {
	case message == "":
		return "", errors.New("请填写提交说明")
	case len(message) > MaxGitCommitMessage || !utf8.ValidString(message) || strings.ContainsRune(message, 0):
		return "", errors.New("提交说明过长或包含无效字符")
	}
	return message, nil
}

// GitCommitSubject is the first line of a commit message.
func GitCommitSubject(message string) string {
	subject, _, _ := strings.Cut(strings.TrimSpace(message), "\n")
	return strings.TrimSpace(subject)
}

// ValidGitReviewFingerprint accepts the status fingerprint format.
func ValidGitReviewFingerprint(value string) bool {
	return len(value) == 64 && strings.Trim(value, "0123456789abcdef") == ""
}
