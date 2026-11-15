// INPUT: Real product fixture, saved project workspaces without a selected task and a store wrapper reporting a running task
// OUTPUT: Project-scoped Skill listing/create/edit/archive/restore, saved-project validation and running-task refusal regressions
// POS: [L7 Hub product] Proves Skills are managed per saved project with no session ID, global root or execution
package product

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
