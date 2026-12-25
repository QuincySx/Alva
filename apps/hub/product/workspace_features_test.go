package product

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/platform/storage"
)

type featureFixture struct {
	found    hub.GitCandidate
	switches []bool
}

func (f *featureFixture) service(t *testing.T, store hub.WorkspaceFeaturesStore, options WorkspaceFeaturesOptions) *WorkspaceFeaturesService {
	t.Helper()
	saved, err := store.WorkspaceFeatures(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	options.DetectGit = func(context.Context) hub.GitCandidate { return f.found }
	options.SetTurnChanges = func(on bool) { f.switches = append(f.switches, on) }
	service, err := NewWorkspaceFeaturesService(store, saved, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return service
}

func featureStore(t *testing.T) *productstore.Store {
	t.Helper()
	store, err := productstore.Open(t.Context(), filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestWorkspaceFeaturesGitApprovalIsSavedExplicitlyAndAppliesAfterRestart(t *testing.T) {
	t.Parallel()
	store := featureStore(t)
	fake := &featureFixture{found: hub.GitCandidate{Problem: "需要安装 Xcode 命令行工具", NeedsCommandLineTools: true}}
	service := fake.service(t, store, WorkspaceFeaturesOptions{})
	if view := service.Snapshot(); view.GitState != GitAccessUndetected || view.TurnChanges != TurnChangesOff || view.Revision != 1 {
		t.Fatalf("cold snapshot must not detect: %+v", view)
	}
	if err := service.DetectGit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if view := service.Snapshot(); view.GitState != GitAccessNeedsTools || view.GitProblem != "需要安装 Xcode 命令行工具" {
		t.Fatalf("missing tools: %+v", view)
	}
	if err := service.EnableGit(t.Context(), 1); err == nil {
		t.Fatal("enabled Git without a runnable detection")
	}
	fake.found = hub.GitCandidate{Command: "/opt/homebrew/bin/git", Version: "git version 2.47.0"}
	if err := service.DetectGit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if view := service.Snapshot(); view.GitState != GitAccessAvailable || view.Candidate.Command != "/opt/homebrew/bin/git" {
		t.Fatalf("available: %+v", view)
	}
	if err := service.EnableGit(t.Context(), 7); !errors.Is(err, hub.ErrWorkspaceFeaturesConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	if err := service.EnableGit(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	view := service.Snapshot()
	if view.GitState != GitAccessRestart || view.Saved.Git.Executable != "/opt/homebrew/bin/git" || view.Saved.Git.ApprovedAt <= 0 || view.Revision != 2 {
		t.Fatalf("an approval without a running Git owner must say restart: %+v", view)
	}
	if committed, err := store.WorkspaceFeatures(t.Context()); err != nil || committed.Git != view.Saved.Git {
		t.Fatalf("approval not durable: %+v %v", committed, err)
	}
	if len(fake.switches) != 0 {
		t.Fatal("Git approval touched the savepoint switch")
	}
	// The next start serves the saved Git: enabled, and disabling keeps this
	// process's owner until restart.
	restarted := fake.service(t, store, WorkspaceFeaturesOptions{ActiveGit: "/opt/homebrew/bin/git"})
	if view = restarted.Snapshot(); view.GitState != GitAccessEnabled {
		t.Fatalf("restart: %+v", view)
	}
	if err := restarted.DisableGit(t.Context(), view.Revision); err != nil {
		t.Fatal(err)
	}
	if view = restarted.Snapshot(); view.GitState != GitAccessStopping || view.Saved.Git.Enabled() || view.ActiveGit != "/opt/homebrew/bin/git" {
		t.Fatalf("disable must say it stops after restart: %+v", view)
	}
}

func TestWorkspaceFeaturesFailedStartupAndFlagsWin(t *testing.T) {
	t.Parallel()
	store := featureStore(t)
	if _, err := store.SaveWorkspaceFeatures(t.Context(), 1, hub.WorkspaceFeatures{Git: hub.GitAccess{Executable: "/gone/git", Version: "git version 2", ApprovedAt: 1}}); err != nil {
		t.Fatal(err)
	}
	fake := &featureFixture{found: hub.GitCandidate{Command: "/opt/homebrew/bin/git", Version: "git version 2.47.0"}}
	failed := fake.service(t, store, WorkspaceFeaturesOptions{GitProblem: "Git 可执行文件已不存在：/gone/git"})
	if view := failed.Snapshot(); view.GitState != GitAccessFailed || view.GitProblem != "Git 可执行文件已不存在：/gone/git" {
		t.Fatalf("start failure must stay on the row: %+v", view)
	}
	if err := failed.DetectGit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := failed.EnableGit(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if view := failed.Snapshot(); view.GitState != GitAccessRestart {
		t.Fatalf("a newly approved Git is not the failed one: %+v", view)
	}
	flags := fake.service(t, store, WorkspaceFeaturesOptions{GitStartup: true, TurnChangesStartup: true, ActiveGit: "/flag/git"})
	view := flags.Snapshot()
	if view.GitState != GitAccessStartup || view.TurnChanges != TurnChangesStartup || view.ActiveGit != "/flag/git" {
		t.Fatalf("flags must win: %+v", view)
	}
	if err := flags.DisableGit(t.Context(), view.Revision); err == nil {
		t.Fatal("changed Git configured by startup flags")
	}
	if err := flags.SetTurnChanges(t.Context(), view.Revision, false); err == nil || len(fake.switches) != 0 {
		t.Fatal("changed savepoints configured by startup flags")
	}
	if committed, _ := store.WorkspaceFeatures(t.Context()); committed.Revision != view.Revision {
		t.Fatal("a refused change was saved")
	}
}

func TestWorkspaceFeaturesSavepointSwitchSavesThenAppliesLive(t *testing.T) {
	t.Parallel()
	store := featureStore(t)
	fake := &featureFixture{}
	service := fake.service(t, store, WorkspaceFeaturesOptions{})
	if err := service.SetTurnChanges(t.Context(), 1, true); err != nil {
		t.Fatal(err)
	}
	if view := service.Snapshot(); view.TurnChanges != TurnChangesOn || len(fake.switches) != 1 || !fake.switches[0] {
		t.Fatalf("switch on: %+v %v", view, fake.switches)
	}
	if err := service.SetTurnChanges(t.Context(), 1, false); !errors.Is(err, hub.ErrWorkspaceFeaturesConflict) || len(fake.switches) != 1 {
		t.Fatalf("stale switch applied: %v %v", err, fake.switches)
	}
	if err := service.SetTurnChanges(t.Context(), 2, false); err != nil {
		t.Fatal(err)
	}
	if committed, err := store.WorkspaceFeatures(t.Context()); err != nil || committed.TurnChanges || committed.Revision != 3 || len(fake.switches) != 2 || fake.switches[1] {
		t.Fatalf("switch off: %+v %v %v", committed, err, fake.switches)
	}
	if err := service.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := service.SetTurnChanges(t.Context(), 3, true); !errors.Is(err, storage.ErrClosed) {
		t.Fatalf("closed service admitted a save: %v", err)
	}
	if err := service.DetectGit(t.Context()); !errors.Is(err, storage.ErrClosed) {
		t.Fatalf("closed service admitted detection: %v", err)
	}
}

func TestWorkspaceFeaturesRequiresExplicitPorts(t *testing.T) {
	t.Parallel()
	store := featureStore(t)
	saved, err := store.WorkspaceFeatures(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	detect := func(context.Context) hub.GitCandidate { return hub.GitCandidate{} }
	if _, err = NewWorkspaceFeaturesService(store, saved, WorkspaceFeaturesOptions{SetTurnChanges: func(bool) {}}); err == nil {
		t.Fatal("constructed without Git detection")
	}
	// Storage without a savepoint store shows the switch as unsupported and refuses it.
	unsupported, err := NewWorkspaceFeaturesService(store, saved, WorkspaceFeaturesOptions{DetectGit: detect})
	if err != nil {
		t.Fatal(err)
	}
	if view := unsupported.Snapshot(); view.TurnChanges != TurnChangesUnsupported {
		t.Fatalf("unsupported savepoints: %+v", view)
	}
	if err = unsupported.SetTurnChanges(t.Context(), saved.Revision, true); err == nil {
		t.Fatal("saved savepoints the storage cannot keep")
	}
	if committed, _ := store.WorkspaceFeatures(t.Context()); committed.TurnChanges {
		t.Fatal("refused switch was saved")
	}
	if _, err = NewWorkspaceFeaturesService(nil, saved, WorkspaceFeaturesOptions{DetectGit: detect, SetTurnChanges: func(bool) {}}); err == nil {
		t.Fatal("constructed without storage")
	}
	if _, err = NewWorkspaceFeaturesService(store, hub.WorkspaceFeatures{}, WorkspaceFeaturesOptions{DetectGit: detect, SetTurnChanges: func(bool) {}}); err == nil {
		t.Fatal("constructed from an invalid snapshot")
	}
}

func TestGitAndSavepointDisclosuresStateWhatAlvaDoesAndDoesNot(t *testing.T) {
	t.Parallel()
	git := strings.Join(GitAccessDisclosure(hub.GitCandidate{Command: "/opt/homebrew/bin/git", Version: "git version 2.47.0"}), "\n")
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

func TestWorkspaceFeaturesPendingRestartTransitions(t *testing.T) {
	t.Parallel()
	store := featureStore(t)
	fake := &featureFixture{found: hub.GitCandidate{Command: "/opt/homebrew/bin/git", Version: "git version 2.47.0"}}

	// Fresh process without active Git: undetected/available are not pending restart.
	s := fake.service(t, store, WorkspaceFeaturesOptions{})
	if view := s.Snapshot(); view.PendingRestart || view.GitState != GitAccessUndetected {
		t.Fatalf("undetected must not be PendingRestart: %+v", view)
	}
	if err := s.DetectGit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if view := s.Snapshot(); view.PendingRestart || view.GitState != GitAccessAvailable {
		t.Fatalf("available must not be PendingRestart: %+v", view)
	}

	// Enabling Git without an active Git owner marks PendingRestart=true.
	if err := s.EnableGit(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if view := s.Snapshot(); !view.PendingRestart || view.GitState != GitAccessRestart || view.ActiveGit != "" {
		t.Fatalf("enabled without active Git must be PendingRestart: %+v", view)
	}

	// Withdrawing approval while ActiveGit=="" clears PendingRestart.
	if err := s.DisableGit(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if view := s.Snapshot(); view.PendingRestart || view.GitState != GitAccessAvailable {
		t.Fatalf("withdrawing enable must clear PendingRestart: %+v", view)
	}

	// Re-enable and simulate a restarted backend serving that exact Git.
	if err := s.EnableGit(t.Context(), 3); err != nil {
		t.Fatal(err)
	}
	restarted := fake.service(t, store, WorkspaceFeaturesOptions{ActiveGit: "/opt/homebrew/bin/git"})
	if view := restarted.Snapshot(); view.PendingRestart || view.GitState != GitAccessEnabled {
		t.Fatalf("restarted matching ActiveGit must clear PendingRestart: %+v", view)
	}

	// Disabling while ActiveGit is running marks PendingRestart=true (stopping).
	if err := restarted.DisableGit(t.Context(), 4); err != nil {
		t.Fatal(err)
	}
	if view := restarted.Snapshot(); !view.PendingRestart || view.GitState != GitAccessStopping || view.ActiveGit != "/opt/homebrew/bin/git" {
		t.Fatalf("disabling active Git must be PendingRestart: %+v", view)
	}

	// Re-enabling the SAME executable clears PendingRestart back to Enabled.
	if err := restarted.DetectGit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := restarted.EnableGit(t.Context(), 5); err != nil {
		t.Fatal(err)
	}
	if view := restarted.Snapshot(); view.PendingRestart || view.GitState != GitAccessEnabled {
		t.Fatalf("re-enabling same active Git must clear PendingRestart: %+v", view)
	}

	// Switching to a different Git executable while old ActiveGit runs marks PendingRestart=true.
	fake.found = hub.GitCandidate{Command: "/usr/local/bin/git", Version: "git version 2.48.0"}
	if err := restarted.DetectGit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := restarted.EnableGit(t.Context(), 6); err != nil {
		t.Fatal(err)
	}
	if view := restarted.Snapshot(); !view.PendingRestart || view.GitState != GitAccessRestart || view.ActiveGit != "/opt/homebrew/bin/git" {
		t.Fatalf("switching to different Git must be PendingRestart: %+v", view)
	}

	// Startup flags and failed startup states are not PendingRestart.
	flagged := fake.service(t, store, WorkspaceFeaturesOptions{GitStartup: true, ActiveGit: "/flag/git"})
	if view := flagged.Snapshot(); view.PendingRestart || view.GitState != GitAccessStartup {
		t.Fatalf("startup Git must not be PendingRestart: %+v", view)
	}
	failed := fake.service(t, store, WorkspaceFeaturesOptions{GitProblem: "missing executable"})
	if view := failed.Snapshot(); view.PendingRestart || view.GitState != GitAccessFailed {
		t.Fatalf("failed Git must not be PendingRestart: %+v", view)
	}
}
