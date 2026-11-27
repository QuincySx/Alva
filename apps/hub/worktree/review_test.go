// INPUT: Explicit /usr/bin/git, temporary repositories and a temporary HOME holding the fixture's global Git configuration
// OUTPUT: Review status parsing, staged and unstaged line counts, literal diff sides, stage/unstage, commit, hook/filter/diff-driver traps, signing and cancel regressions
// POS: [L7 Hub product tests] Never touches a user repository, the user's HOME or global Git configuration
package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

type reviewFixture struct {
	m          *Manager
	repo, home string
}

// newReviewFixture builds an approved Manager whose UserGit is a temporary
// HOME with its own ~/.gitconfig, plus one committed temporary repository.
func newReviewFixture(t *testing.T, global string, signing map[string]string) reviewFixture {
	t.Helper()
	const git = "/usr/bin/git"
	if _, err := os.Stat(git); err != nil {
		t.Fatal("explicit fixture Git required; no executable discovery/install", err)
	}
	home := t.TempDir()
	config := "[user]\n\tname = Review Fixture\n\temail = review@example.invalid\n[commit]\n\tgpgsign = false\n[core]\n\texcludesFile = " + filepath.Join(home, "global-ignore") + "\n" + global
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "global-ignore"), []byte("*.globally-ignored\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := New(Config{GitExecutable: git, Root: filepath.Join(t.TempDir(), "private"), ApprovedHostAccess: true, UserGit: UserGit{Home: home, Signing: signing}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := m.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	repo := t.TempDir()
	gitRun(t, m, repo, "init", "--initial-branch=main")
	writeFixture(t, repo, "tracked.txt", "one\ntwo\nthree\n")
	writeFixture(t, repo, "rename-me.txt", "rename source\n")
	writeFixture(t, repo, "remove-me.txt", "deleted later\n")
	gitRun(t, m, repo, "add", "--", "tracked.txt", "rename-me.txt", "remove-me.txt")
	gitRun(t, m, repo, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "fixture base")
	return reviewFixture{m: m, repo: repo, home: home}
}

func writeFixture(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func reviewFile(t *testing.T, status hub.GitReviewStatus, path string) hub.GitChangedFile {
	t.Helper()
	for _, file := range status.Files {
		if file.Path == path {
			return file
		}
	}
	t.Fatalf("%s missing from status %+v", path, status.Files)
	return hub.GitChangedFile{}
}

func TestParseReviewStatusReadsBranchRenamesConflictsAndUntracked(t *testing.T) {
	zero, a, b := strings.Repeat("0", 40), strings.Repeat("a", 40), strings.Repeat("b", 40)
	data := strings.Join([]string{
		"# branch.oid " + a, "# branch.head feature/x", "# branch.upstream origin/feature/x", "# branch.ab +2 -3",
		"1 .M N... 100644 100644 100644 " + a + " " + a + " src/with space.go",
		"1 A. N... 000000 100644 100644 " + zero + " " + b + " added.txt",
		"2 R. N... 100644 100644 100644 " + a + " " + a + " R100 new name.txt", "old name.txt",
		"u UU N... 100644 100644 100644 100644 " + a + " " + b + " " + a + " conflict.txt",
		"1 .M S..U 160000 160000 160000 " + a + " " + a + " vendor/module",
		"? untracked dir/file.txt",
		"! ignored.log", "",
	}, "\x00")
	header, entries, err := parseReviewStatus([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if header.head != a || header.branch != "feature/x" || header.upstream != "origin/feature/x" || header.ahead != 2 || header.behind != 3 || header.detached {
		t.Fatalf("header %+v", header)
	}
	if len(entries) != 6 {
		t.Fatalf("entries %+v", entries)
	}
	want := []hub.GitChangedFile{
		{Path: "src/with space.go", Unstaged: hub.GitModified},
		{Path: "added.txt", Staged: hub.GitAdded},
		{Path: "new name.txt", OrigPath: "old name.txt", Staged: hub.GitRenamed},
		{Path: "conflict.txt", Staged: hub.GitConflicted, Unstaged: hub.GitConflicted},
		{Path: "vendor/module", Unstaged: hub.GitModified, Submodule: true},
		{Path: "untracked dir/file.txt", Unstaged: hub.GitUntracked},
	}
	for i, entry := range entries {
		if entry.file != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, entry.file, want[i])
		}
	}
	if !entries[3].file.Conflicted() || entries[0].file.Conflicted() {
		t.Fatal("conflict classification")
	}
	initial, _, err := parseReviewStatus([]byte("# branch.oid (initial)\x00# branch.head (detached)\x00"))
	if err != nil || initial.head != "" || !initial.detached || initial.branch != "" {
		t.Fatalf("initial/detached header %+v %v", initial, err)
	}
	for _, corrupt := range []string{"1 .M N... 100644\x00", "2 R. N... 100644 100644 100644 " + a + " " + a + " R100 only-new\x00", "x what\x00", "? ../escape\x00", "? .git/config\x00"} {
		if _, _, err := parseReviewStatus([]byte(corrupt)); err == nil {
			t.Fatalf("accepted corrupt status %q", corrupt)
		}
	}
}

func TestReviewStatusListsRenamesUntrackedBinaryAndCapsTheList(t *testing.T) {
	f := newReviewFixture(t, "", nil)
	writeFixture(t, f.repo, "tracked.txt", "one\nTWO\nthree\n")
	gitRun(t, f.m, f.repo, "mv", "--", "rename-me.txt", "renamed.txt")
	writeFixture(t, f.repo, "new file.txt", "hello\n")
	writeFixture(t, f.repo, "image.bin", "\x00\x01\x02binary")
	writeFixture(t, f.repo, "noise.globally-ignored", "user's global excludesFile applies\n")
	if err := os.Remove(filepath.Join(f.repo, "remove-me.txt")); err != nil {
		t.Fatal(err)
	}
	status, err := f.m.GitReviewStatus(t.Context(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	top, _ := filepath.EvalSymlinks(f.repo)
	if status.Toplevel != top || status.Branch != "main" || status.Head == "" || status.Detached || status.Operation != "" {
		t.Fatalf("repository facts %+v", status)
	}
	if got := reviewFile(t, status, "renamed.txt"); got.OrigPath != "rename-me.txt" || got.Staged != hub.GitRenamed {
		t.Fatalf("rename %+v", got)
	}
	if got := reviewFile(t, status, "tracked.txt"); got.Unstaged != hub.GitModified || got.Staged != hub.GitUnchanged {
		t.Fatalf("modified %+v", got)
	}
	if got := reviewFile(t, status, "remove-me.txt"); got.Unstaged != hub.GitDeleted {
		t.Fatalf("deleted %+v", got)
	}
	if got := reviewFile(t, status, "image.bin"); got.Unstaged != hub.GitUntracked {
		t.Fatalf("binary untracked %+v", got)
	}
	reviewFile(t, status, "new file.txt")
	for _, file := range status.Files {
		if strings.HasSuffix(file.Path, ".globally-ignored") {
			t.Fatal("status ignored the user's global excludesFile", file)
		}
	}
	if status.Total != 5 || status.Staged != 1 || status.Unstaged != 2 || status.Untracked != 2 || status.Hidden() != 0 || !hub.ValidGitReviewFingerprint(status.Fingerprint) {
		t.Fatalf("counts %+v", status)
	}
	for i := range hub.MaxGitReviewFiles + 20 {
		writeFixture(t, f.repo, fmt.Sprintf("many/%04d.txt", i), "x\n")
	}
	status, err = f.m.GitReviewStatus(t.Context(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Files) != hub.MaxGitReviewFiles || status.Total != hub.MaxGitReviewFiles+25 || status.Hidden() != 25 || status.Untracked != hub.MaxGitReviewFiles+22 {
		t.Fatalf("cap: listed %d total %d hidden %d untracked %d", len(status.Files), status.Total, status.Hidden(), status.Untracked)
	}
	selected := fmt.Sprintf("%04d.txt", hub.MaxGitReviewFiles+19)
	selectedPath := "many/" + selected
	for _, file := range status.Files {
		if file.Path == selectedPath {
			t.Fatal("selected path was expected beyond the ordinary cap")
		}
	}
	included, err := f.m.GitReviewStatusIncluding(t.Context(), filepath.Join(f.repo, "many"), selected)
	if err != nil || included.Total != status.Total || included.Hidden() != status.Hidden() || included.Fingerprint != status.Fingerprint {
		t.Fatalf("selected-path status changed the counts or fingerprint: listed %d total %d hidden %d, %v", len(included.Files), included.Total, included.Hidden(), err)
	}
	if got := reviewFile(t, included, selectedPath); got.Unstaged != hub.GitUntracked {
		t.Fatalf("selected path status = %+v", got)
	}
}

func TestReviewStatusRefusesNonRepositoryAndReportsOperationInProgress(t *testing.T) {
	f := newReviewFixture(t, "", nil)
	if _, err := f.m.GitReviewStatus(t.Context(), t.TempDir()); !errors.Is(err, hub.ErrGitReviewNotRepository) {
		t.Fatal("plain directory was not reported as not a repository", err)
	}
	subdirectory := filepath.Join(f.repo, "nested", "deeper")
	if err := os.MkdirAll(subdirectory, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, f.repo, "tracked.txt", "changed\n")
	status, err := f.m.GitReviewStatus(t.Context(), subdirectory)
	if err != nil || reviewFile(t, status, "tracked.txt").Unstaged != hub.GitModified {
		t.Fatal("a workspace inside the repository did not review the whole repository", status, err)
	}
	head := strings.TrimSpace(string(gitRun(t, f.m, f.repo, "rev-parse", "HEAD")))
	writeFixture(t, f.repo, ".git/MERGE_HEAD", head+"\n")
	if status, err = f.m.GitReviewStatus(t.Context(), f.repo); err != nil || status.Operation != "merge" {
		t.Fatal("merge in progress not reported", status, err)
	}
	if err = f.m.GitReviewStage(t.Context(), f.repo, []string{"tracked.txt"}, false); err == nil || !strings.Contains(err.Error(), "合并") {
		t.Fatal("staging during a merge was not refused", err)
	}
	if _, err = f.m.GitReviewCommit(t.Context(), f.repo, "message", status.Fingerprint); err == nil || !strings.Contains(err.Error(), "合并") {
		t.Fatal("committing during a merge was not refused", err)
	}
}

func TestReviewStatusWithStatsKeepsSidesAndRenamePairsSeparate(t *testing.T) {
	f := newReviewFixture(t, "", nil)
	ctx := t.Context()
	const renamed = "dir/new\tname\n.txt"
	const untracked = "dir/untracked\tname.txt"
	writeFixture(t, f.repo, "tracked.txt", "one\nnew\nthree\nstaged\n")
	gitRun(t, f.m, f.repo, "add", "--", "tracked.txt")
	writeFixture(t, f.repo, "tracked.txt", "one\nnew\nthree\nworktree\nextra")
	writeFixture(t, f.repo, "rename-me.txt", strings.Repeat("long line\n", 10))
	gitRun(t, f.m, f.repo, "add", "--", "rename-me.txt")
	gitRun(t, f.m, f.repo, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--only", "-m", "long rename source", "--", "rename-me.txt")
	if err := os.Mkdir(filepath.Join(f.repo, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	gitRun(t, f.m, f.repo, "mv", "--", "rename-me.txt", renamed)
	writeFixture(t, f.repo, renamed, strings.Repeat("long line\n", 10)+"staged\n")
	gitRun(t, f.m, f.repo, "add", "--", renamed)
	writeFixture(t, f.repo, renamed, strings.Repeat("long line\n", 10)+"staged\nworktree\n")
	if err := os.Remove(filepath.Join(f.repo, "remove-me.txt")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, f.repo, untracked, "first\nlast")
	writeFixture(t, f.repo, "bin.dat", "binary\x00\n")
	gitRun(t, f.m, f.repo, "add", "--", "bin.dat")
	writeFixture(t, f.repo, "large.txt", strings.Repeat("x", hub.MaxGitDiffBytes+1))
	gitRun(t, f.m, f.repo, "add", "--", "large.txt")
	writeFixture(t, f.repo, "large-untracked.txt", strings.Repeat("x", hub.MaxGitDiffBytes+1))
	if err := os.Symlink("tracked.txt", filepath.Join(f.repo, "link.txt")); err != nil {
		t.Fatal(err)
	}
	gitRun(t, f.m, f.repo, "add", "--", "link.txt")

	plain, err := f.m.GitReviewStatus(ctx, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	status, err := f.m.GitReviewStatusWithStats(ctx, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if status.Fingerprint != plain.Fingerprint || status.Total != plain.Total {
		t.Fatal("statistics changed the underlying status", plain, status)
	}
	for _, file := range plain.Files {
		if file.StagedStats != nil || file.UnstagedStats != nil {
			t.Fatalf("ordinary status included line statistics for %q", file.Path)
		}
	}
	counts := func(path string, wantStaged, wantUnstaged *hub.GitLineStats) {
		t.Helper()
		file := reviewFile(t, status, path)
		equal := func(a, b *hub.GitLineStats) bool {
			return a == b || a != nil && b != nil && *a == *b
		}
		if !equal(file.StagedStats, wantStaged) || !equal(file.UnstagedStats, wantUnstaged) {
			t.Fatalf("%q staged = %+v, unstaged = %+v, want %+v and %+v", path, file.StagedStats, file.UnstagedStats, wantStaged, wantUnstaged)
		}
	}
	counts("tracked.txt", &hub.GitLineStats{Added: 2, Removed: 1}, &hub.GitLineStats{Added: 2, Removed: 1})
	counts(renamed, &hub.GitLineStats{Added: 1}, &hub.GitLineStats{Added: 1})
	counts("remove-me.txt", nil, &hub.GitLineStats{Removed: 1})
	counts(untracked, nil, &hub.GitLineStats{Added: 2})
	for _, path := range []string{"bin.dat", "large.txt", "large-untracked.txt", "link.txt"} {
		counts(path, nil, nil)
	}
}

func TestReviewStatsDoesNotRunGitDiffDrivers(t *testing.T) {
	dir := t.TempDir()
	marker, driver := filepath.Join(dir, "driver-called"), filepath.Join(dir, "driver")
	writeFixture(t, dir, "driver", "#!/bin/sh\nprintf called > \""+marker+"\"\nexit 1\n")
	if err := os.Chmod(driver, 0700); err != nil {
		t.Fatal(err)
	}
	f := newReviewFixture(t, "[diff]\n\texternal = "+driver+"\n[diff \"trap\"]\n\ttextconv = "+driver+"\n", nil)
	writeFixture(t, f.repo, ".gitattributes", "tracked.txt diff=trap\n")
	writeFixture(t, f.repo, "tracked.txt", "one\ntwo\nthree\nfour\n")
	status, err := f.m.GitReviewStatusWithStats(t.Context(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if stats := reviewFile(t, status, "tracked.txt").UnstagedStats; stats == nil || *stats != (hub.GitLineStats{Added: 1}) {
		t.Fatalf("statistics: %+v", stats)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("diff driver executed, marker lookup: %v", err)
	}
}

func TestReviewStatsHandlesUnstagedRenamesAndUnmergedIndexEntries(t *testing.T) {
	f := newReviewFixture(t, "", nil)
	ctx := t.Context()
	const renamed = "unstaged:name.txt"
	if err := os.Rename(filepath.Join(f.repo, "rename-me.txt"), filepath.Join(f.repo, renamed)); err != nil {
		t.Fatal(err)
	}
	gitRun(t, f.m, f.repo, "add", "--intent-to-add", "--", renamed)

	oldOID := strings.TrimSpace(string(gitRun(t, f.m, f.repo, "rev-parse", "HEAD:tracked.txt")))
	index := fmt.Sprintf("0 %s\ttracked.txt\n100644 %s 1\ttracked.txt\n100644 %s 2\ttracked.txt\n100644 %s 3\ttracked.txt\n",
		strings.Repeat("0", len(oldOID)), oldOID, oldOID, oldOID)
	if _, err := f.m.run(ctx, f.repo, []string{"update-index", "--index-info"}, nil, []byte(index), 64<<10); err != nil {
		t.Fatal(err)
	}
	status, err := f.m.GitReviewStatusWithStats(ctx, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	file := reviewFile(t, status, renamed)
	if file.Unstaged != hub.GitRenamed || file.OrigPath != "rename-me.txt" || file.StagedStats != nil ||
		file.UnstagedStats == nil || *file.UnstagedStats != (hub.GitLineStats{}) {
		t.Fatalf("unstaged exact rename %+v", file)
	}
	file = reviewFile(t, status, "tracked.txt")
	if !file.Conflicted() || file.StagedStats != nil || file.UnstagedStats != nil {
		t.Fatalf("unmerged file %+v", file)
	}
}

func TestReviewDiffShowsBoundedSidesAndSummarizesBinaryAndLargeFiles(t *testing.T) {
	f := newReviewFixture(t, "", nil)
	writeFixture(t, f.repo, "tracked.txt", "one\nTWO\nthree\n")
	gitRun(t, f.m, f.repo, "add", "--", "tracked.txt")
	writeFixture(t, f.repo, "tracked.txt", "one\nTWO\nthree\nfour\n")
	gitRun(t, f.m, f.repo, "mv", "--", "rename-me.txt", "renamed.txt")
	writeFixture(t, f.repo, "untracked.txt", "brand new\n")
	writeFixture(t, f.repo, "image.bin", "\x00\x01\x02binary")
	writeFixture(t, f.repo, "large.txt", strings.Repeat("x", hub.MaxGitDiffBytes+1))
	ctx := t.Context()
	staged, err := f.m.GitReviewDiff(ctx, f.repo, hub.GitDiffRequest{Path: "tracked.txt", Side: hub.GitDiffStaged})
	if err != nil || staged.Old != "one\ntwo\nthree\n" || staged.New != "one\nTWO\nthree\n" || staged.Binary || staged.TooLarge {
		t.Fatalf("staged side %+v %v", staged, err)
	}
	unstaged, err := f.m.GitReviewDiff(ctx, f.repo, hub.GitDiffRequest{Path: "tracked.txt", Side: hub.GitDiffUnstaged})
	if err != nil || unstaged.Old != "one\nTWO\nthree\n" || unstaged.New != "one\nTWO\nthree\nfour\n" {
		t.Fatalf("unstaged side %+v %v", unstaged, err)
	}
	renamed, err := f.m.GitReviewDiff(ctx, f.repo, hub.GitDiffRequest{Path: "renamed.txt", OrigPath: "rename-me.txt", Side: hub.GitDiffStaged})
	if err != nil || renamed.Old != "rename source\n" || renamed.New != "rename source\n" {
		t.Fatalf("rename side %+v %v", renamed, err)
	}
	untracked, err := f.m.GitReviewDiff(ctx, f.repo, hub.GitDiffRequest{Path: "untracked.txt", Side: hub.GitDiffUnstaged})
	if err != nil || untracked.Old != "" || untracked.New != "brand new\n" || untracked.OldSize != 0 {
		t.Fatalf("untracked side %+v %v", untracked, err)
	}
	binary, err := f.m.GitReviewDiff(ctx, f.repo, hub.GitDiffRequest{Path: "image.bin", Side: hub.GitDiffUnstaged})
	if err != nil || !binary.Binary || binary.New != "" || binary.NewSize != 9 {
		t.Fatalf("binary summary %+v %v", binary, err)
	}
	large, err := f.m.GitReviewDiff(ctx, f.repo, hub.GitDiffRequest{Path: "large.txt", Side: hub.GitDiffUnstaged})
	if err != nil || !large.TooLarge || large.New != "" || large.NewSize != hub.MaxGitDiffBytes+1 {
		t.Fatalf("large summary %+v %v", large, err)
	}
	if _, err = f.m.GitReviewDiff(ctx, f.repo, hub.GitDiffRequest{Path: "../outside", Side: hub.GitDiffUnstaged}); err == nil {
		t.Fatal("escaping path accepted")
	}
}

func TestReviewStageAndUnstageOnlyTouchTheIndex(t *testing.T) {
	f := newReviewFixture(t, "", nil)
	ctx := t.Context()
	writeFixture(t, f.repo, "tracked.txt", "edited\n")
	writeFixture(t, f.repo, "added.txt", "new\n")
	if err := os.Remove(filepath.Join(f.repo, "remove-me.txt")); err != nil {
		t.Fatal(err)
	}
	if err := f.m.GitReviewStage(ctx, f.repo, []string{"tracked.txt", "added.txt", "remove-me.txt"}, false); err != nil {
		t.Fatal(err)
	}
	status, err := f.m.GitReviewStatus(ctx, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if reviewFile(t, status, "tracked.txt").Staged != hub.GitModified || reviewFile(t, status, "added.txt").Staged != hub.GitAdded || reviewFile(t, status, "remove-me.txt").Staged != hub.GitDeleted || status.Unstaged != 0 || status.Untracked != 0 {
		t.Fatalf("stage result %+v", status.Files)
	}
	if err = f.m.GitReviewStage(ctx, f.repo, []string{"tracked.txt"}, false); err == nil {
		t.Fatal("staging a file without unstaged changes was not refused")
	}
	gitRun(t, f.m, f.repo, "mv", "--", "rename-me.txt", "renamed.txt")
	if err = f.m.GitReviewUnstage(ctx, f.repo, []string{"tracked.txt", "added.txt", "remove-me.txt", "renamed.txt"}); err != nil {
		t.Fatal(err)
	}
	if status, err = f.m.GitReviewStatus(ctx, f.repo); err != nil {
		t.Fatal(err)
	}
	if status.Staged != 0 || reviewFile(t, status, "tracked.txt").Unstaged != hub.GitModified || reviewFile(t, status, "added.txt").Unstaged != hub.GitUntracked ||
		reviewFile(t, status, "remove-me.txt").Unstaged != hub.GitDeleted || reviewFile(t, status, "rename-me.txt").Unstaged != hub.GitDeleted || reviewFile(t, status, "renamed.txt").Unstaged != hub.GitUntracked {
		t.Fatalf("unstage result %+v", status.Files)
	}
	for name, want := range map[string]string{"tracked.txt": "edited\n", "added.txt": "new\n", "renamed.txt": "rename source\n"} {
		if data, err := os.ReadFile(filepath.Join(f.repo, name)); err != nil || string(data) != want {
			t.Fatalf("work tree file %s changed: %q %v", name, data, err)
		}
	}
	if err = f.m.GitReviewStage(ctx, f.repo, nil, true); err != nil {
		t.Fatal(err)
	}
	if status, err = f.m.GitReviewStatus(ctx, f.repo); err != nil || status.Unstaged != 0 || status.Untracked != 0 || status.Staged == 0 {
		t.Fatal("stage all left changes", status, err)
	}
	if err = f.m.GitReviewStage(ctx, f.repo, nil, true); err == nil {
		t.Fatal("stage all with nothing to stage did not explain itself")
	}
}

func TestReviewNeverRunsFiltersOrHooksAndRefusesToStageFilteredFiles(t *testing.T) {
	traps := t.TempDir()
	marker := filepath.Join(traps, "executed")
	trap := filepath.Join(traps, "filter")
	if err := os.WriteFile(trap, []byte("#!/bin/sh\necho filter >> "+marker+"\ncat\n"), 0700); err != nil {
		t.Fatal(err)
	}
	f := newReviewFixture(t, "[filter \"trap\"]\n\tclean = "+trap+"\n\tsmudge = "+trap+"\n\trequired = true\n", nil)
	ctx := t.Context()
	writeFixture(t, f.repo, ".gitattributes", "trapped.txt filter=trap\n")
	writeFixture(t, f.repo, "trapped.txt", "original\n")
	gitRun(t, f.m, f.repo, "-c", "filter.trap.clean=cat", "add", "--", ".gitattributes", "trapped.txt")
	gitRun(t, f.m, f.repo, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "filtered")
	hooks := filepath.Join(f.repo, ".git", "hooks")
	for _, hook := range []string{"pre-commit", "commit-msg", "prepare-commit-msg", "post-commit"} {
		writeFixture(t, hooks, hook, "#!/bin/sh\necho "+hook+" >> "+marker+"\nexit 1\n")
		if err := os.Chmod(filepath.Join(hooks, hook), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// The same size and a later mtime force Git to hash the file for status.
	time.Sleep(10 * time.Millisecond)
	writeFixture(t, f.repo, "trapped.txt", "modified\n")
	writeFixture(t, f.repo, "plain.txt", "plain\n")
	status, err := f.m.GitReviewStatus(ctx, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	reviewFile(t, status, "trapped.txt")
	if _, err = f.m.GitReviewStatusWithStats(ctx, f.repo); err != nil {
		t.Fatal(err)
	}
	if _, err = f.m.GitReviewDiff(ctx, f.repo, hub.GitDiffRequest{Path: "trapped.txt", Side: hub.GitDiffUnstaged}); err != nil {
		t.Fatal(err)
	}
	if err = f.m.GitReviewStage(ctx, f.repo, []string{"trapped.txt"}, false); err == nil || !strings.Contains(err.Error(), "过滤器") || !strings.Contains(err.Error(), "trapped.txt") {
		t.Fatal("staging a filtered file was not refused", err)
	}
	if err = f.m.GitReviewStage(ctx, f.repo, nil, true); err == nil || !strings.Contains(err.Error(), "过滤器") {
		t.Fatal("stage all staged a filtered file", err)
	}
	if err = f.m.GitReviewStage(ctx, f.repo, []string{"plain.txt"}, false); err != nil {
		t.Fatal(err)
	}
	if status, err = f.m.GitReviewStatus(ctx, f.repo); err != nil {
		t.Fatal(err)
	}
	receipt, err := f.m.GitReviewCommit(ctx, f.repo, "Add plain file\n\nBody line.", status.Fingerprint)
	if err != nil {
		t.Fatal("hooks that exit 1 blocked the commit, so they ran", err)
	}
	if data, err := os.ReadFile(marker); err == nil {
		t.Fatalf("a repository hook or filter executed: %q", data)
	}
	if receipt.Subject != "Add plain file" || receipt.Branch != "main" || !validObject(receipt.Commit) {
		t.Fatalf("receipt %+v", receipt)
	}
}

func TestReviewCommitUsesTheUsersGitIdentityAndRefusesStaleOrEmptyCommits(t *testing.T) {
	f := newReviewFixture(t, "", nil)
	ctx := t.Context()
	writeFixture(t, f.repo, "tracked.txt", "edited\n")
	status, err := f.m.GitReviewStatus(ctx, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.m.GitReviewCommit(ctx, f.repo, "nothing staged", status.Fingerprint); err == nil || !strings.Contains(err.Error(), "没有已暂存") {
		t.Fatal("empty index commit not refused", err)
	}
	if err = f.m.GitReviewStage(ctx, f.repo, []string{"tracked.txt"}, false); err != nil {
		t.Fatal(err)
	}
	if status, err = f.m.GitReviewStatus(ctx, f.repo); err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"", "  \n\t "} {
		if _, err = f.m.GitReviewCommit(ctx, f.repo, message, status.Fingerprint); err == nil || !strings.Contains(err.Error(), "提交说明") {
			t.Fatalf("empty message %q accepted: %v", message, err)
		}
	}
	writeFixture(t, f.repo, "later.txt", "staged by someone else\n")
	gitRun(t, f.m, f.repo, "add", "--", "later.txt")
	if _, err = f.m.GitReviewCommit(ctx, f.repo, "stale", status.Fingerprint); err == nil || !strings.Contains(err.Error(), "刷新") {
		t.Fatal("commit after the staged set changed was not refused", err)
	}
	if status, err = f.m.GitReviewStatus(ctx, f.repo); err != nil {
		t.Fatal(err)
	}
	receipt, err := f.m.GitReviewCommit(ctx, f.repo, "Update tracked file", status.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(string(gitRun(t, f.m, f.repo, "rev-parse", "HEAD")))
	author := strings.TrimSpace(string(gitRun(t, f.m, f.repo, "log", "-1", "--format=%an <%ae>%n%s")))
	if receipt.Commit != head || author != "Review Fixture <review@example.invalid>\nUpdate tracked file" {
		t.Fatalf("commit did not use the user's global identity: %+v %q", receipt, author)
	}
	if status, err = f.m.GitReviewStatus(ctx, f.repo); err != nil || status.Staged != 0 || status.Head != head {
		t.Fatal("status after commit", status, err)
	}
}

func signingFixture(t *testing.T, body string) (reviewFixture, string) {
	t.Helper()
	dir := t.TempDir()
	program := filepath.Join(dir, "signer")
	if err := os.WriteFile(program, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "key.pub")
	if err := os.WriteFile(key, []byte("ssh-ed25519 AAAAfixture review@example.invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// Appended after the fixture's commit.gpgsign=false, so signing wins.
	global := "[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tprogram = " + program + "\n[user]\n\tsigningkey = " + key + "\n[commit]\n\tgpgsign = true\n"
	return newReviewFixture(t, global, map[string]string{"SSH_AUTH_SOCK": filepath.Join(dir, "agent.sock")}), dir
}

func TestReviewCommitSignsWithTheUsersConfiguredProgram(t *testing.T) {
	f, dir := signingFixture(t, "#!/bin/sh\nfor last; do :; done\necho \"$SSH_AUTH_SOCK\" > \"$(dirname \"$0\")/environment\"\nprintf -- '-----BEGIN SSH SIGNATURE-----\\nZml4dHVyZQ==\\n-----END SSH SIGNATURE-----\\n' > \"$last.sig\"\n")
	marker := filepath.Join(dir, "environment")
	ctx := t.Context()
	writeFixture(t, f.repo, "tracked.txt", "signed\n")
	if err := f.m.GitReviewStage(ctx, f.repo, []string{"tracked.txt"}, false); err != nil {
		t.Fatal(err)
	}
	status, err := f.m.GitReviewStatus(ctx, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := f.m.GitReviewCommit(ctx, f.repo, "Signed commit", status.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	object := string(gitRun(t, f.m, f.repo, "cat-file", "commit", receipt.Commit))
	if !strings.Contains(object, "gpgsig -----BEGIN SSH SIGNATURE-----") {
		t.Fatalf("commit was not signed by the configured program:\n%s", object)
	}
	if data, err := os.ReadFile(marker); err != nil || strings.TrimSpace(string(data)) != filepath.Join(dir, "agent.sock") {
		t.Fatalf("signing program did not receive the captured SSH_AUTH_SOCK: %q %v", data, err)
	}
}

func TestReviewCommitCancelStopsAWaitingSigningPrompt(t *testing.T) {
	f, dir := signingFixture(t, "#!/bin/sh\necho started > \"$(dirname \"$0\")/started\"\nsleep 30\n")
	writeFixture(t, f.repo, "tracked.txt", "waiting for a signature\n")
	if err := f.m.GitReviewStage(t.Context(), f.repo, []string{"tracked.txt"}, false); err != nil {
		t.Fatal(err)
	}
	status, err := f.m.GitReviewStatus(t.Context(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	before := strings.TrimSpace(string(gitRun(t, f.m, f.repo, "rev-parse", "HEAD")))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := f.m.GitReviewCommit(ctx, f.repo, "Never signed", status.Fingerprint)
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("signing program never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	started := time.Now()
	cancel()
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not stop the commit")
	}
	if err == nil || !strings.Contains(err.Error(), "已取消") || time.Since(started) > 8*time.Second {
		t.Fatal("cancel result", err, time.Since(started))
	}
	if after := strings.TrimSpace(string(gitRun(t, f.m, f.repo, "rev-parse", "HEAD"))); after != before {
		t.Fatal("a cancelled unsigned commit moved HEAD")
	}
}

func TestSummarizeStderrRedactsAndExplainsInChinese(t *testing.T) {
	text := summarizeStderr([]byte("hint: try this\nfatal: unable to access 'https://user:token@example.invalid/repo': nope\nerror: second\nthird\nfourth\n"))
	if strings.Contains(text, "token") || strings.Contains(text, "hint") || strings.Contains(text, "fourth") || !strings.Contains(text, "https://***@example.invalid") {
		t.Fatalf("summary %q", text)
	}
	if got := explainStderr("fatal: Unable to create '/r/.git/index.lock': File exists."); !strings.HasPrefix(got, "Git 索引正被其他程序使用") {
		t.Fatal(got)
	}
	if got := explainStderr("Author identity unknown\n*** Please tell me who you are."); !strings.Contains(got, "user.name") {
		t.Fatal(got)
	}
	if got := explainStderr("error: gpg failed to sign the data"); !strings.HasPrefix(got, "提交签名失败") {
		t.Fatal(got)
	}
	if long := summarizeStderr([]byte(strings.Repeat("长", 400))); len([]rune(long)) != 241 {
		t.Fatal("summary not bounded", len([]rune(long)))
	}
}

func TestUserGitSnapshotIsValidated(t *testing.T) {
	if _, err := checkedUserGit(UserGit{Home: "relative"}); err == nil {
		t.Fatal("relative home accepted")
	}
	if _, err := checkedUserGit(UserGit{Home: "/home/user", Signing: map[string]string{"GIT_DIR": "/x"}}); err == nil {
		t.Fatal("unlisted environment accepted")
	}
	user, err := checkedUserGit(UserGit{Home: "/home/user", Signing: map[string]string{"SSH_AUTH_SOCK": "/s", "TMPDIR": ""}})
	if err != nil || len(user.Signing) != 1 {
		t.Fatal(user, err)
	}
	m, repo := managerFixture(t)
	if _, err := m.execute(t.Context(), repo, []string{"status"}, nil, nil, 1<<10, false, runOptions{user: true}); err == nil || !strings.Contains(err.Error(), "用户目录") {
		t.Fatal("review command ran without the user's home", err)
	}
	if _, err := m.GitReviewStatus(t.Context(), repo); err == nil {
		t.Fatal("review status ran without the user's home")
	}
}
