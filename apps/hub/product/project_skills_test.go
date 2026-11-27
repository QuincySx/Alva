// INPUT: Real product fixture, saved project workspaces without a selected task, an imported repository with fake Git facts and worktree tabs, and store wrappers reporting a running task
// OUTPUT: Project-scoped Skill listing/create/edit/archive/restore, saved-project and Git repository/worktree listing and validation, and running-task refusal regressions
// POS: [L7 Hub product] Proves Skills are managed per project (a worktree is its own checkout) with no session ID, global root, Git call or execution
package product

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

// runningProjectStore reports one saved task as running in project pages.
type runningProjectStore struct {
	ServiceStore
	running string
}

func (r runningProjectStore) PageWorkspaces(ctx context.Context, query hub.WorkspaceNavigationQuery, cursor hub.WorkspaceCursor, limit int) (hub.WorkspacePage, error) {
	return r.ServiceStore.(hub.WorkspaceNavigationStore).PageWorkspaces(ctx, query, cursor, limit)
}

func (r runningProjectStore) PageWorkspaceSessions(ctx context.Context, workspace, query string, cursor hub.SessionCursor, limit int) (hub.SessionPage, error) {
	page, err := r.ServiceStore.(hub.WorkspaceNavigationStore).PageWorkspaceSessions(ctx, workspace, query, cursor, limit)
	for i := range page.Sessions {
		if page.Sessions[i].ID == r.running {
			page.Sessions[i].Status = hub.Running
		}
	}
	return page, err
}

func TestProjectSkillsWorkWithoutATask(t *testing.T) {
	s, requests := fixture(t)
	ctx := context.Background()
	project := settingsSession(t, s, "project task")
	workspace := project.Workspace
	view, err := s.ProjectSkills(ctx, workspace)
	if err != nil || view.Directory || len(view.Skills) != 0 || len(view.Archives) != 0 || view.Workspace != workspace {
		t.Fatal("a project without .alva/skills did not list as empty", view, err)
	}
	// The first Skill creates the managed directory; nothing names a session.
	if err = s.SaveProjectSkillForm(ctx, workspace, "", SkillForm{Name: "notes", Description: "Write release notes", Body: "Use the changelog."}); err != nil {
		t.Fatal(err)
	}
	if view, err = s.ProjectSkills(ctx, workspace); err != nil || !view.Directory || len(view.Skills) != 1 || view.Skills[0].Meta.Name != "notes" {
		t.Fatal("saved Skill not listed for the project", view, err)
	}
	// Another task of the same project sees the same Skill through its own session.
	sibling, err := s.Create(ctx, "sibling", workspace)
	if err != nil {
		t.Fatal(err)
	}
	if list, err := s.Skills(ctx, sibling.ID); err != nil || len(list) != 1 {
		t.Fatal("project Skill is not shared by the project's tasks", list, err)
	}
	form, err := s.ProjectSkillForm(ctx, workspace, "notes")
	if err != nil || form.Body != "Use the changelog." {
		t.Fatal("form did not load the project Skill", form, err)
	}
	form.Body = "Use the changelog, newest first."
	if err = s.SaveProjectSkillForm(ctx, workspace, "notes", form); err != nil {
		t.Fatal(err)
	}
	if view, err = s.ProjectSkills(ctx, workspace); err != nil || len(view.Skills) != 1 || len(view.Archives) != 1 || view.Archives[0].Name != "notes" {
		t.Fatal("edit did not keep the old version as an archive", view, err)
	}
	old := view.Archives[0].Receipt
	if err = s.RestoreProjectSkill(ctx, workspace, old); err == nil || !strings.Contains(err.Error(), "已有同名技能") {
		t.Fatal("restoring over an active Skill was not refused", err)
	}
	receipt, err := s.ArchiveProjectSkill(ctx, workspace, "notes")
	if err != nil {
		t.Fatal(err)
	}
	if view, err = s.ProjectSkills(ctx, workspace); err != nil || len(view.Skills) != 0 || len(view.Archives) != 2 {
		t.Fatal("archive did not move the Skill aside", view, err)
	}
	if err = s.RestoreProjectSkill(ctx, workspace, old); err != nil {
		t.Fatal(err)
	}
	if form, err = s.ProjectSkillForm(ctx, workspace, "notes"); err != nil || form.Body != "Use the changelog." {
		t.Fatal("restore did not bring back the chosen version", form, err)
	}
	// A receipt from another project is not restorable here.
	other := settingsSession(t, s, "other project")
	if err = s.RestoreProjectSkill(ctx, other.Workspace, receipt); err == nil {
		t.Fatal("foreign project archive accepted")
	}
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("project Skill management started an Agent")
	}
}

func TestProjectSkillsRequireASavedProject(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	stranger := t.TempDir()
	for _, workspace := range []string{"", "relative", stranger, stranger + "/../" + filepath.Base(stranger)} {
		if _, err := s.ProjectSkills(ctx, workspace); !errors.Is(err, errNotSavedProject) {
			t.Fatal("unsaved directory listed as a project", workspace, err)
		}
		if err := s.SaveProjectSkillForm(ctx, workspace, "", SkillForm{Name: "x", Description: "x", Body: "x"}); !errors.Is(err, errNotSavedProject) {
			t.Fatal("unsaved directory accepted a Skill", workspace, err)
		}
	}
	if _, err := os.Stat(filepath.Join(stranger, ".alva")); !os.IsNotExist(err) {
		t.Fatal("an unsaved directory got a managed Skill directory")
	}
}

func TestProjectSkillChangesWaitForTheProjectsRunningTask(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	project := settingsSession(t, s, "busy task")
	if err := s.SaveProjectSkillForm(ctx, project.Workspace, "", SkillForm{Name: "notes", Description: "d", Body: "b"}); err != nil {
		t.Fatal(err)
	}
	s.Store = runningProjectStore{ServiceStore: s.Store, running: project.ID}
	if _, err := s.ProjectSkills(ctx, project.Workspace); err != nil {
		t.Fatal("listing is refused while a task runs", err)
	}
	if _, err := s.ArchiveProjectSkill(ctx, project.Workspace, "notes"); err == nil || !strings.Contains(err.Error(), "busy task") {
		t.Fatal("archive ran while the project's task was running", err)
	}
	if err := s.SaveProjectSkillForm(ctx, project.Workspace, "", SkillForm{Name: "more", Description: "d", Body: "b"}); err == nil || !strings.Contains(err.Error(), "正在运行") {
		t.Fatal("save ran while the project's task was running", err)
	}
}

// countedGitSource counts every approved-Git call so a test can prove that
// listing and managing Skills make none.
type countedGitSource struct {
	developerSourceFixture
	calls *atomic.Int32
}

func (s countedGitSource) InspectDeveloperRepository(ctx context.Context, path string) (hub.DeveloperRepositoryIdentity, error) {
	s.calls.Add(1)
	return s.developerSourceFixture.InspectDeveloperRepository(ctx, path)
}

func (s countedGitSource) ListDeveloperWorktrees(ctx context.Context, repositoryID, path string) ([]hub.DeveloperWorktree, error) {
	s.calls.Add(1)
	return s.developerSourceFixture.ListDeveloperWorktrees(ctx, repositoryID, path)
}

// runningTabTaskStore also reports the running task through Detail, the read
// the idle check uses for tasks held by worktree conversation tabs.
type runningTabTaskStore struct{ runningProjectStore }

func (r runningTabTaskStore) Detail(ctx context.Context, id string) (hub.Detail, error) {
	detail, err := r.ServiceStore.Detail(ctx, id)
	if detail.Session.ID == r.running {
		detail.Session.Status = hub.Running
	}
	return detail, err
}

func TestSkillProjectsListSavedProjectsAndGitWorktrees(t *testing.T) {
	s, requests := fixture(t)
	ctx := context.Background()
	saved := settingsSession(t, s, "ordinary task")
	root, linked, spare := canonicalTempDir(t), canonicalTempDir(t), canonicalTempDir(t)
	calls := &atomic.Int32{}
	source := countedGitSource{calls: calls, developerSourceFixture: developerSourceFixture{
		identity: hub.DeveloperRepositoryIdentity{Path: root, CommonDir: filepath.Join(root, ".git")},
		worktrees: []hub.DeveloperWorktree{
			{Path: root, Name: filepath.Base(root), Branch: "main", Head: fixtureOID("a"), Main: true},
			{Path: linked, Name: filepath.Base(linked), Branch: "feature", Head: fixtureOID("b")},
			{Path: spare, Name: filepath.Base(spare), Branch: "spare", Head: fixtureOID("c")},
		},
	}}
	workspaces, err := NewDeveloperWorkspacesService(s.Store.(hub.DeveloperRepositoryStore), source)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := NewComposerDraftsService(s.Store.(hub.ComposerDraftStore))
	if err != nil {
		t.Fatal(err)
	}
	tabs, err := NewConversationTabsService(s.Store.(hub.ConversationTabStore), s.DefaultTarget, drafts, workspaces)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = tabs.Close(context.Background())
		_ = drafts.Close(context.Background())
		_ = workspaces.Close(context.Background())
	})
	s.DeveloperWorkspaces, s.ConversationTabs = workspaces, tabs
	repository, err := workspaces.Import(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	// One task in the linked worktree, made the way a worktree tab's first Send does.
	scope := hub.WorktreeScope{RepositoryID: repository.ID, Path: linked}
	tab := productDraftTab("linked-task", time.Now().UTC().UnixMilli())
	set, err := tabs.Save(ctx, hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{tab}, ActiveTabID: tab.ID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := drafts.Save(ctx, hub.ComposerDraft{Scope: hub.ComposerDraftScope{Kind: "home", ID: tab.DraftID}, Text: "worktree prompt"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := tabs.CreateFirstSession(ctx, draft, "Worktree task", scope, tab.ID, set.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProjectSkills(ctx, linked); err != nil {
		t.Fatal("a worktree task's workspace was refused", err)
	}
	before := calls.Load()

	known := []hub.WorktreeScope{{RepositoryID: repository.ID, Path: root}, scope, {RepositoryID: repository.ID, Path: spare}, scope}
	list, err := s.SkillProjects(ctx, known, 128)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Projects) != 1 || list.Projects[0] != (SkillProject{Kind: SkillProjectSaved, Path: saved.Workspace, Name: filepath.Base(saved.Workspace), LastActiveAt: list.Projects[0].LastActiveAt}) || list.Projects[0].LastActiveAt <= 0 {
		t.Fatal("saved projects changed", list.Projects)
	}
	want := []SkillProject{
		{Kind: SkillProjectRepository, Path: root, Name: repository.Name, RepositoryID: repository.ID, RepositoryName: repository.Name},
		{Kind: SkillProjectWorktree, Path: linked, Name: filepath.Base(linked), RepositoryID: repository.ID, RepositoryName: repository.Name},
	}
	if len(list.Repositories) != len(want) || list.Repositories[0] != want[0] || list.Repositories[1] != want[1] || list.More || list.WorktreesMore {
		t.Fatal("Git group should be the repository then its worktree with a task, without the task-less worktree", list.Repositories)
	}

	// The worktree's Skills are its own files; the main checkout stays separate.
	if err = s.SaveProjectSkillForm(ctx, linked, "", SkillForm{Name: "review", Description: "Review this branch", Body: "Check tests."}); err != nil {
		t.Fatal(err)
	}
	if view, err := s.ProjectSkills(ctx, linked); err != nil || view.Workspace != linked || len(view.Skills) != 1 || view.Skills[0].Meta.Name != "review" {
		t.Fatal("worktree Skill not listed", view, err)
	}
	if _, err = os.Stat(filepath.Join(linked, ManagedSkillDirectory, "review", "SKILL.md")); err != nil {
		t.Fatal("Skill not stored in the worktree's own .alva/skills", err)
	}
	if view, err := s.ProjectSkills(ctx, root); err != nil || view.Directory || len(view.Skills) != 0 {
		t.Fatal("the imported repository's main checkout is not its own project", view, err)
	}
	if _, err = s.ProjectSkills(ctx, spare); !errors.Is(err, errNotSavedProject) {
		t.Fatal("a worktree without a task was accepted", err)
	}
	if err = s.SaveProjectSkillForm(ctx, spare, "", SkillForm{Name: "x", Description: "x", Body: "x"}); !errors.Is(err, errNotSavedProject) {
		t.Fatal("a worktree without a task accepted a Skill", err)
	}
	for _, path := range []string{root, spare} {
		if _, err = os.Stat(filepath.Join(path, ".alva")); !os.IsNotExist(err) {
			t.Fatal("another checkout got a Skill directory", path, err)
		}
	}
	if got := calls.Load(); got != before {
		t.Fatalf("listing or managing Skills called Git %d times", got-before)
	}

	// A running task held by the worktree's tabs blocks changes, not reads.
	s.Store = runningTabTaskStore{runningProjectStore{ServiceStore: s.Store, running: admitted.Session.ID}}
	if _, err = s.ProjectSkills(ctx, linked); err != nil {
		t.Fatal("listing is refused while the worktree's task runs", err)
	}
	if _, err = s.ArchiveProjectSkill(ctx, linked, "review"); err == nil || !strings.Contains(err.Error(), "Worktree task") {
		t.Fatal("archive ran while the worktree's task was running", err)
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("Skill management started an Agent")
	}
}
