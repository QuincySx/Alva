// INPUT: Temporary ordinary directories/Git repositories and actual immutable evidence bytes
// OUTPUT: Dirty baseline, binary/create/delete/mode undo, stale refusal and hook/filter/index preservation regressions
// POS: [L7 evidence acceptance] Never reads a user workspace or calls a model/account
package worktree

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func turnSnapshotFixture(t *testing.T, git *Manager) (*TurnSnapshots, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewTurnSnapshots(filepath.Join(t.TempDir(), "evidence"), git)
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}
func turnWrite(t *testing.T, root, name string, data []byte, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
func capturedTurn(t *testing.T, s *TurnSnapshots, root, before string) hub.TurnChanges {
	t.Helper()
	after, scope, err := s.Capture(t.Context(), root, "session", "turn", "after")
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.Difference(root, before, after)
	if err != nil {
		t.Fatal(err)
	}
	return hub.TurnChanges{Revision: 1, SessionID: "session", TurnID: "turn", Workspace: root, State: "ready", Before: before, After: after, Scope: scope, Files: files}
}

func TestTurnSnapshotsRestoreDirtyBinaryCreatedDeletedAndModes(t *testing.T) {
	s, root := turnSnapshotFixture(t, nil)
	turnWrite(t, root, "changed.txt", []byte("operator dirty before Send\n"), 0640)
	turnWrite(t, root, "deleted.bin", []byte{0xff, 0, 1, 2}, 0750)
	turnWrite(t, root, "untouched.txt", []byte("leave alone"), 0600)
	before, scope, err := s.Capture(t.Context(), root, "session", "turn", "before")
	if err != nil || scope != "directory" {
		t.Fatal(scope, err)
	}
	turnWrite(t, root, "changed.txt", []byte("agent result\n"), 0600)
	if err = os.Remove(filepath.Join(root, "deleted.bin")); err != nil {
		t.Fatal(err)
	}
	turnWrite(t, root, "new/nested.txt", []byte("created"), 0644)
	v := capturedTurn(t, s, root, before)
	if len(v.Files) != 3 {
		t.Fatal(v.Files)
	}
	if err = v.Validate(); err != nil {
		t.Fatal(err)
	}
	// A stale first path must reject the WHOLE set before another file changes.
	turnWrite(t, root, "changed.txt", []byte("operator later edit"), 0600)
	if err = s.Restore(t.Context(), v, true); err == nil {
		t.Fatal("later user edit overwritten")
	}
	if _, err = os.Stat(filepath.Join(root, "deleted.bin")); !os.IsNotExist(err) {
		t.Fatal("partial stale undo restored another path")
	}
	if data, _ := os.ReadFile(filepath.Join(root, "new/nested.txt")); string(data) != "created" {
		t.Fatal("partial stale undo removed new file")
	}
	turnWrite(t, root, "changed.txt", []byte("agent result\n"), 0600)
	if err = s.Restore(t.Context(), v, false); err != nil {
		t.Fatal(err)
	}
	if err = s.Restore(t.Context(), v, true); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		name string
		data []byte
		mode os.FileMode
	}{{"changed.txt", []byte("operator dirty before Send\n"), 0640}, {"deleted.bin", []byte{0xff, 0, 1, 2}, 0750}, {"untouched.txt", []byte("leave alone"), 0600}} {
		data, e := os.ReadFile(filepath.Join(root, check.name))
		info, e2 := os.Stat(filepath.Join(root, check.name))
		if e != nil || e2 != nil || !bytes.Equal(data, check.data) || info.Mode().Perm() != check.mode {
			t.Fatal(check.name, string(data), info, e, e2)
		}
	}
	if _, err = os.Stat(filepath.Join(root, "new/nested.txt")); !os.IsNotExist(err) {
		t.Fatal("created file retained", err)
	}
	// Snapshot bytes survive constructing a fresh owner; no Undo is automatic.
	fresh, err := NewTurnSnapshots(s.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, size, err := fresh.ReadFile(v, "changed.txt", "before", 0)
	if err != nil || size != int64(len(data)) || string(data) != "operator dirty before Send\n" {
		t.Fatal(string(data), size, err)
	}
}

func TestTurnSnapshotsRefuseReplacedParentCorruptBlobAndOversizedInput(t *testing.T) {
	for _, mode := range []string{"parent", "blob"} {
		t.Run(mode, func(t *testing.T) {
			s, root := turnSnapshotFixture(t, nil)
			turnWrite(t, root, "nested/file", []byte("original"), 0600)
			before, _, err := s.Capture(t.Context(), root, "s", "t", "before")
			if err != nil {
				t.Fatal(err)
			}
			turnWrite(t, root, "nested/file", []byte("result"), 0600)
			v := capturedTurn(t, s, root, before)
			if mode == "parent" {
				if err = os.Rename(filepath.Join(root, "nested"), filepath.Join(root, "saved")); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink("saved", filepath.Join(root, "nested")); err != nil {
					t.Fatal(err)
				}
			} else {
				if err = os.WriteFile(filepath.Join(s.root, "blobs", v.Files[0].BeforeSHA), []byte("tamper"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err = s.Restore(t.Context(), v, true); err == nil {
				t.Fatal("untrusted undo accepted")
			}
			path := filepath.Join(root, "nested/file")
			if mode == "parent" {
				path = filepath.Join(root, "saved/file")
			}
			if data, _ := os.ReadFile(path); string(data) != "result" {
				t.Fatal("untrusted undo changed target")
			}
		})
	}
	s, root := turnSnapshotFixture(t, nil)
	if _, _, err := s.Capture(t.Context(), filepath.Join(s.root, "blobs"), "s", "t", "before"); err == nil {
		t.Fatal("workspace inside private evidence accepted")
	}
	f, err := os.Create(filepath.Join(root, "large"))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(21 << 20); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, _, err = s.Capture(t.Context(), root, "s", "t", "before"); err == nil {
		t.Fatal("oversized snapshot accepted")
	}
}

func TestTurnSnapshotsGitUsesDirtyLiteralTreeRefsWithoutIndexHeadOrFilters(t *testing.T) {
	m, repo := managerFixture(t)
	repo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewTurnSnapshots(filepath.Join(t.TempDir(), "evidence"), m)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "filter-must-not-run")
	gitRun(t, m, repo, "config", "filter.trap.clean", "/bin/sh -c 'touch "+marker+"; cat'")
	gitRun(t, m, repo, "config", "filter.trap.smudge", "/bin/sh -c 'touch "+marker+"; cat'")
	turnWrite(t, repo, ".gitattributes", []byte("tracked.txt filter=trap\n"), 0600)
	turnWrite(t, repo, ".gitignore", []byte("ignored\n"), 0600)
	turnWrite(t, repo, "tracked.txt", []byte("dirty user baseline\n"), 0640)
	turnWrite(t, repo, "untracked.txt", []byte("user untracked"), 0600)
	turnWrite(t, repo, "ignored", []byte("ignored old"), 0600)
	head := gitRun(t, m, repo, "rev-parse", "HEAD")
	index, err := os.ReadFile(filepath.Join(repo, ".git/index"))
	if err != nil {
		t.Fatal(err)
	}
	before, scope, err := s.Capture(t.Context(), repo, "session", "turn", "before")
	if err != nil || scope != "git-unignored" {
		t.Fatal(scope, err)
	}
	turnWrite(t, repo, "tracked.txt", []byte("agent changed\n"), 0600)
	turnWrite(t, repo, "created", []byte("new"), 0600)
	turnWrite(t, repo, "ignored", []byte("ignored later"), 0600)
	if err = os.Remove(filepath.Join(repo, "untracked.txt")); err != nil {
		t.Fatal(err)
	}
	v := capturedTurn(t, s, repo, before)
	if len(v.Files) != 3 {
		t.Fatal(v.Files)
	}
	if err = s.Restore(t.Context(), v, true); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(repo, "tracked.txt")); string(data) != "dirty user baseline\n" {
		t.Fatal(string(data))
	}
	if data, _ := os.ReadFile(filepath.Join(repo, "ignored")); string(data) != "ignored later" {
		t.Fatal("ignored file modified")
	}
	if after := gitRun(t, m, repo, "rev-parse", "HEAD"); !bytes.Equal(head, after) {
		t.Fatal("HEAD changed")
	}
	afterIndex, _ := os.ReadFile(filepath.Join(repo, ".git/index"))
	if !bytes.Equal(index, afterIndex) {
		t.Fatal("index changed")
	}
	refs := string(gitRun(t, m, repo, "for-each-ref", "--format=%(objecttype) %(refname)", "refs/alva/turns"))
	if strings.Count(refs, "tree refs/alva/turns/") != 2 {
		t.Fatal(refs)
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("filter executed", err)
	}
}

func TestTurnSnapshotsPublishOnlyAfterDirectoryDurabilityAndReuseAtCap(t *testing.T) {
	s, root := turnSnapshotFixture(t, nil)
	s.syncEvidence = func(*os.Root) error { return errors.New("fixture directory sync failed") }
	if id, _, err := s.Capture(t.Context(), root, "s", "t", "before"); err == nil || id != "" {
		t.Fatal("undurable evidence was published", id, err)
	}
	s.syncEvidence = syncSnapshotDirectories
	id, _, err := s.Capture(t.Context(), root, "s", "t", "before")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1023; i++ {
		if err = os.WriteFile(filepath.Join(s.root, "snapshots", fmt.Sprintf("retained-%04d", i)), []byte("retained opaque evidence"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if reused, _, err := s.Capture(t.Context(), root, "s", "t", "check"); err != nil || reused != id {
		t.Fatal("unchanged existing evidence refused at exact cap", reused, err)
	}
	turnWrite(t, root, "new", []byte("new snapshot"), 0600)
	var skip *hub.TurnChangesSkip
	if _, _, err = s.Capture(t.Context(), root, "s", "t", "after"); !errors.As(err, &skip) {
		t.Fatal("new manifest beyond cap was not a storage-full skip", err)
	}
}

func sparseTurnFile(t *testing.T, path string, size int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

// G1-09: a workspace outside the savepoint bounds is a skip with a readable
// reason, not a refusal; tampered evidence still refuses.
func TestTurnSnapshotsReportSkipForOutOfBoundsWorkspaces(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		setup        func(t *testing.T, root, evidence string)
	}{
		{"symlink", "工作区包含符号链接：nested/link", func(t *testing.T, root, _ string) {
			turnWrite(t, root, "nested/file", []byte("x"), 0600)
			if err := os.Symlink("file", filepath.Join(root, "nested/link")); err != nil {
				t.Fatal(err)
			}
		}},
		{"repository-without-access", "工作区是 Git 仓库，但未启用 Git 访问（设置 › 数据与存储）", func(t *testing.T, root, _ string) {
			if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"nested-repository", "工作区包含嵌套的 Git 仓库：vendor/lib/.git", func(t *testing.T, root, _ string) {
			if err := os.MkdirAll(filepath.Join(root, "vendor/lib/.git"), 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"too-many-files", "工作区文件超过 4096 个", func(t *testing.T, root, _ string) {
			for i := range 4097 {
				turnWrite(t, root, fmt.Sprintf("d%02d/f%04d", i%40, i), nil, 0600)
			}
		}},
		{"large-file", "文件超过 20 MiB：media/big.bin", func(t *testing.T, root, _ string) {
			sparseTurnFile(t, filepath.Join(root, "media/big.bin"), 21<<20)
		}},
		{"total", "工作区文件合计超过 128 MiB", func(t *testing.T, root, _ string) {
			for i := range 7 {
				sparseTurnFile(t, filepath.Join(root, fmt.Sprintf("part-%d", i)), 19<<20)
			}
		}},
		{"evidence-full", evidenceFull, func(t *testing.T, root, evidence string) {
			turnWrite(t, root, "file", []byte("x"), 0600)
			for i := range 1025 {
				if err := os.WriteFile(filepath.Join(evidence, "snapshots", fmt.Sprintf("retained-%04d", i)), []byte("retained"), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, root := turnSnapshotFixture(t, nil)
			c.setup(t, root, s.root)
			id, _, err := s.Capture(t.Context(), root, "s", "t", "before")
			var skip *hub.TurnChangesSkip
			if !errors.As(err, &skip) || id != "" {
				t.Fatalf("want a skip, got %q %v", id, err)
			}
			if skip.Reason != c.reason {
				t.Fatalf("reason %q, want %q", skip.Reason, c.reason)
			}
		})
	}
	s, root := turnSnapshotFixture(t, nil)
	turnWrite(t, root, "file", []byte("x"), 0600)
	if err := os.RemoveAll(filepath.Join(s.root, "blobs")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, "blobs"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var skip *hub.TurnChangesSkip
	if _, _, err := s.Capture(t.Context(), root, "s", "t", "before"); err == nil || errors.As(err, &skip) {
		t.Fatal("replaced evidence directory was not a refusal", err)
	}
	if got := shownPath(strings.Repeat("长", 100) + "/x\n"); len(got) > 170 || !strings.HasPrefix(got, "…") || strings.ContainsRune(got, '\n') {
		t.Fatalf("shown path not bounded and printable: %q", got)
	}
}

func TestTurnSnapshotsRepositorySkipsTooManyFilesAndKeepsOutputBudgetDistinct(t *testing.T) {
	m, repo := managerFixture(t)
	repo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.run(t.Context(), repo, []string{"ls-files"}, nil, nil, 4); !errors.Is(err, errOutputBudget) {
		t.Fatal("stdout over budget is not distinguishable", err)
	}
	s, err := NewTurnSnapshots(filepath.Join(t.TempDir(), "evidence"), m)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 4097 {
		turnWrite(t, repo, fmt.Sprintf("u%02d/f%04d", i%40, i), nil, 0600)
	}
	var skip *hub.TurnChangesSkip
	if _, _, err = s.Capture(t.Context(), repo, "s", "t", "before"); !errors.As(err, &skip) || skip.Reason != "工作区文件超过 4096 个" {
		t.Fatal("repository over the file bound was not a skip", err)
	}
}
