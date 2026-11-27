// INPUT: Pure Git access/savepoint values and Git detection candidates
// OUTPUT: Validation bounds, approval-record construction and truthful confirmation disclosure regressions
// POS: [L7 Hub product test] One policy shared by SQLite, product service, bootstrap and the settings UI
package hub

import (
	"strings"
	"testing"
)

func TestWorkspaceFeaturesValidationKeepsGitFactsOnlyWhenApproved(t *testing.T) {
	valid := []WorkspaceFeatures{
		{Revision: 1},
		{Revision: 2, TurnChanges: true},
		{Revision: 3, Git: GitAccess{Executable: "/opt/homebrew/bin/git", Version: "git version 2.47.0", ApprovedAt: 1}},
	}
	for _, value := range valid {
		if err := value.Validate(); err != nil {
			t.Fatalf("%+v: %v", value, err)
		}
	}
	invalid := []WorkspaceFeatures{
		{},
		{Revision: 1, Git: GitAccess{Executable: "git", ApprovedAt: 1}},
		{Revision: 1, Git: GitAccess{Executable: "/usr/../usr/bin/git", ApprovedAt: 1}},
		{Revision: 1, Git: GitAccess{Executable: "/usr/bin/git"}},
		{Revision: 1, Git: GitAccess{Version: "git version 2"}},
		{Revision: 1, Git: GitAccess{ApprovedAt: 3}},
		{Revision: 1, Git: GitAccess{Executable: "/usr/bin/git", ApprovedAt: 1, Version: "line\nbreak"}},
	}
	for _, value := range invalid {
		if err := value.Validate(); err == nil {
			t.Fatalf("accepted %+v", value)
		}
	}
}

func TestGitAccessFromCandidateRequiresARunnableDetection(t *testing.T) {
	access, err := GitAccessFromCandidate(GitCandidate{Command: "/opt/homebrew/bin/git", Version: " git version 2.47.0 " + strings.Repeat("x", 200)}, 9)
	if err != nil || access.Executable != "/opt/homebrew/bin/git" || access.ApprovedAt != 9 || len([]rune(access.Version)) != 120 || strings.HasPrefix(access.Version, " ") {
		t.Fatalf("%+v %v", access, err)
	}
	for _, candidate := range []GitCandidate{
		{Problem: "未找到 Git"},
		{Command: "/usr/bin/git", Version: "git version 2", NeedsCommandLineTools: true},
		{Command: "git", Version: "git version 2"},
		{Command: "/opt/homebrew/bin/git"},
	} {
		if candidate.Usable() {
			t.Fatalf("usable: %+v", candidate)
		}
		if _, err = GitAccessFromCandidate(candidate, 1); err == nil {
			t.Fatalf("approved an unusable candidate: %+v", candidate)
		}
	}
}

func TestGitAndSavepointDisclosuresStateWhatAlvaDoesAndDoesNot(t *testing.T) {
	git := strings.Join(GitAccessDisclosure(GitCandidate{Command: "/opt/homebrew/bin/git", Version: "git version 2.47.0"}), "\n")
	for _, want := range []string{"/opt/homebrew/bin/git", "git version 2.47.0", "单独操作并确认", "启用本身不会对任何仓库执行操作", "不会自动提交、合并、推送或重置", "hooks", "clean/smudge 过滤器", "refs/alva/turns", "「项目文件」、文件标签和「Git 改动」通过 Git 只读查看文件状态与差异", "读取你的全局 Git 配置以应用忽略规则"} {
		if !strings.Contains(git, want) {
			t.Fatalf("Git disclosure misses %q:\n%s", want, git)
		}
	}
	for _, stale := range []string{"「暂存」", "「取消暂存」", "「提交」", "提交身份", "签名程序"} {
		if strings.Contains(git, stale) {
			t.Fatalf("desktop Git disclosure describes a write action %q:\n%s", stale, git)
		}
	}
	savepoints := strings.Join(TurnChangesDisclosure("/data/Alva"), "\n")
	for _, want := range []string{"发送被接受后", "4096 个文件", "128 MiB", "/data/Alva/turn-changes", "被改过就拒绝撤销", "不会自动删除"} {
		if !strings.Contains(savepoints, want) {
			t.Fatalf("savepoint disclosure misses %q:\n%s", want, savepoints)
		}
	}
}
