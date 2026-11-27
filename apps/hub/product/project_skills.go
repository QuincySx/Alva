// INPUT: Saved-workspace navigation pages, imported developer repositories and their conversation tabs, the confined managed-skill repository and explicit user operations
// OUTPUT: SkillProjects (saved projects plus Git repositories/worktrees), ProjectSkills and project-scoped list/form/save/archive/restore that need no selected task
// POS: [L7 Hub product] One project's own <workspace>/.alva/skills (a worktree is its own checkout); stored facts only, no global root, scan, Git call, script execution or change to a running Turn
package product

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/protocol/skill"
)

// ProjectSkills is one project's managed Skills and archived versions.
type ProjectSkills struct {
	Workspace string `json:"workspace"`
	// Directory reports whether the managed directory exists; saving the
	// first Skill creates it.
	Directory bool             `json:"directory"`
	Skills    []skill.Skill    `json:"skills"`
	Archives  []skill.Archived `json:"archives"`
}

// SkillProjectKind says why a workspace's Skills can be managed.
type SkillProjectKind string

const (
	// SkillProjectSaved is a folder some saved ordinary task uses.
	SkillProjectSaved SkillProjectKind = "project"
	// SkillProjectRepository is an imported Git repository's main checkout.
	SkillProjectRepository SkillProjectKind = "repository"
	// SkillProjectWorktree is another worktree of an imported repository whose
	// conversation tabs hold a task. It is its own checkout, so its Skills are
	// its own files, apart from the main checkout and every other worktree.
	SkillProjectWorktree SkillProjectKind = "worktree"
)

// SkillProject is one workspace whose <Path>/.alva/skills can be managed.
type SkillProject struct {
	Kind SkillProjectKind `json:"kind"`
	Path string           `json:"path"`
	Name string           `json:"name"`
	// RepositoryID and RepositoryName name the imported repository of a Git
	// repository or worktree entry.
	RepositoryID   string `json:"repository_id,omitempty"`
	RepositoryName string `json:"repository_name,omitempty"`
	LastActiveAt   int64  `json:"last_active_at,omitempty"`
}

// SkillProjectList is the project selector: one page of saved projects, then
// the imported Git repositories, each followed by its listed worktrees.
type SkillProjectList struct {
	Projects     []SkillProject `json:"projects"`
	Repositories []SkillProject `json:"repositories"`
	// More reports that only the first page of saved projects is listed;
	// WorktreesMore that only the first known worktrees were considered.
	More          bool `json:"more"`
	WorktreesMore bool `json:"worktrees_more"`
}

// projectSessionPages bounds the idle check over a project's saved tasks.
const projectSessionPages = 64

// maxSkillWorktreeCandidates bounds the conversation-tab reads of one listing.
const maxSkillWorktreeCandidates = 128

var errNotSavedProject = errors.New("这个目录不是已保存的项目，请从项目列表里选择。")

// SkillProjects lists the workspaces whose Skills can be managed: one page of
// saved projects, every imported Git repository's main checkout and, under its
// repository, each of the caller's already-read worktrees (the window's
// navigation snapshot and the current task's worktree) whose conversation tabs
// hold a task. It reads stored facts only: no folder scan and no Git call. A
// path already listed is not repeated.
func (s *HubService) SkillProjects(ctx context.Context, worktrees []hub.WorktreeScope, limit int) (SkillProjectList, error) {
	page, err := s.BrowseWorkspaces(ctx, "", hub.WorkspaceCursor{}, limit)
	if err != nil {
		return SkillProjectList{}, err
	}
	list := SkillProjectList{Projects: make([]SkillProject, 0, len(page.Items)), Repositories: []SkillProject{}, More: page.HasMore}
	listed := make(map[string]bool, len(page.Items))
	for _, entry := range page.Items {
		list.Projects = append(list.Projects, SkillProject{Kind: SkillProjectSaved, Path: entry.Path, Name: entry.Name, LastActiveAt: entry.LastActiveAt})
		listed[entry.Path] = true
	}
	if s.DeveloperWorkspaces == nil {
		return list, nil
	}
	known := make(map[string][]string)
	seen := make(map[hub.WorktreeScope]bool, len(worktrees))
	for _, scope := range worktrees {
		if err = scope.Validate(); err != nil {
			return SkillProjectList{}, err
		}
		if seen[scope] {
			continue
		}
		if len(seen) == maxSkillWorktreeCandidates {
			list.WorktreesMore = true
			break
		}
		seen[scope] = true
		known[scope.RepositoryID] = append(known[scope.RepositoryID], scope.Path)
	}
	repositories, err := s.DeveloperWorkspaces.Repositories(ctx)
	if err != nil {
		return SkillProjectList{}, err
	}
	for _, repository := range repositories {
		if !listed[repository.Path] {
			list.Repositories = append(list.Repositories, SkillProject{Kind: SkillProjectRepository, Path: repository.Path, Name: repository.Name, RepositoryID: repository.ID, RepositoryName: repository.Name})
			listed[repository.Path] = true
		}
		for _, path := range known[repository.ID] {
			if listed[path] {
				continue
			}
			tasks, err := s.worktreeTasks(ctx, hub.WorktreeScope{RepositoryID: repository.ID, Path: path})
			if errors.Is(err, hub.ErrConversationTabsConflict) {
				continue // the path's tabs belong to another repository
			}
			if err != nil {
				return SkillProjectList{}, err
			}
			if len(tasks) == 0 {
				continue
			}
			list.Repositories = append(list.Repositories, SkillProject{Kind: SkillProjectWorktree, Path: path, Name: filepath.Base(path), RepositoryID: repository.ID, RepositoryName: repository.Name})
			listed[path] = true
		}
	}
	return list, nil
}

// worktreeTasks is the not-deleted tasks a worktree's conversation tabs hold,
// closed tabs included. It is a stored read, never a Git call.
func (s *HubService) worktreeTasks(ctx context.Context, scope hub.WorktreeScope) ([]string, error) {
	if s.ConversationTabs == nil {
		return nil, nil
	}
	tabs, err := s.ConversationTabs.Read(ctx, scope)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, tab := range tabs.Tabs {
		if tab.SessionID != "" && !tab.Unavailable {
			ids = append(ids, tab.SessionID)
		}
	}
	return ids, nil
}

// developerProject reports whether workspace is an imported repository's main
// checkout or a worktree whose conversation tabs hold a task, and returns the
// tasks those tabs hold so a change can wait for them.
func (s *HubService) developerProject(ctx context.Context, workspace string) (bool, []string, error) {
	if s.DeveloperWorkspaces == nil {
		return false, nil, nil
	}
	repositories, err := s.DeveloperWorkspaces.Repositories(ctx)
	if err != nil {
		return false, nil, err
	}
	accepted := false
	var tasks []string
	for _, repository := range repositories {
		accepted = accepted || repository.Path == workspace
		ids, err := s.worktreeTasks(ctx, hub.WorktreeScope{RepositoryID: repository.ID, Path: workspace})
		if errors.Is(err, hub.ErrConversationTabsConflict) {
			continue // the path's tabs belong to another repository
		}
		if err != nil {
			return false, nil, err
		}
		accepted = accepted || len(ids) > 0
		tasks = append(tasks, ids...)
	}
	return accepted, tasks, nil
}

// savedProject accepts only a workspace SkillProjects can list: a folder some
// saved task uses, an imported repository's main checkout or a worktree whose
// conversation tabs hold a task. With idle it also requires that none of the
// workspace's tasks (ordinary or in its conversation tabs) is running or
// waiting, so a change applies to every task from its next Turn.
func (s *HubService) savedProject(ctx context.Context, workspace string, idle bool) error {
	if workspace == "" || !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		return errNotSavedProject
	}
	saved, err := s.savedProjectTasks(ctx, workspace, idle)
	if err != nil || saved && !idle {
		return err
	}
	developer, tasks, err := s.developerProject(ctx, workspace)
	if err != nil {
		return err
	}
	if !saved && !developer {
		return errNotSavedProject
	}
	if !idle {
		return nil
	}
	for _, id := range tasks {
		detail, err := s.Store.Detail(ctx, id)
		if errors.Is(err, hub.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if hub.BlocksInput(detail.Session.Status) {
			return busyProjectTask(detail.Session.Title)
		}
	}
	return nil
}

// savedProjectTasks reports whether some saved ordinary task uses workspace;
// with idle it also refuses while one of them is running or waiting.
func (s *HubService) savedProjectTasks(ctx context.Context, workspace string, idle bool) (bool, error) {
	cursor := hub.SessionCursor{}
	for page := 0; page < projectSessionPages; page++ {
		sessions, err := s.BrowseWorkspaceSessions(ctx, workspace, "", cursor, 128)
		if err != nil {
			return false, err
		}
		if page == 0 && len(sessions.Sessions) == 0 {
			return false, nil
		}
		if !idle {
			return true, nil
		}
		for _, session := range sessions.Sessions {
			if hub.BlocksInput(session.Status) {
				return true, busyProjectTask(session.Title)
			}
		}
		if !sessions.HasMore {
			return true, nil
		}
		cursor = sessions.Next
	}
	return true, errors.New("项目里的任务太多，无法确认它们都已结束，暂时不能修改技能。")
}

func busyProjectTask(title string) error {
	if title == "" {
		title = "未命名任务"
	}
	return fmt.Errorf("项目里的任务「%s」正在运行或等待，等它结束后再修改技能。", title)
}

func (s *HubService) savedProjectSkills(ctx context.Context, workspace string, write, create bool) (*skill.FS, error) {
	if err := s.savedProject(ctx, workspace, write); err != nil {
		return nil, err
	}
	return openManagedSkills(workspace, write, create)
}

// ProjectSkills lists a project's managed Skills and archived versions; the
// project is any workspace SkillProjects can list. A project without the
// managed directory has none yet.
func (s *HubService) ProjectSkills(ctx context.Context, workspace string) (ProjectSkills, error) {
	view := ProjectSkills{Workspace: workspace, Skills: []skill.Skill{}, Archives: []skill.Archived{}}
	repository, err := s.savedProjectSkills(ctx, workspace, false, false)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(workspace); statErr != nil {
			return ProjectSkills{}, fmt.Errorf("项目文件夹不可用：%w", statErr)
		}
		return view, nil
	}
	if err != nil {
		return ProjectSkills{}, err
	}
	defer repository.Close()
	view.Directory = true
	if view.Skills, err = repository.List(ctx); err != nil {
		return ProjectSkills{}, err
	}
	archives, err := repository.Archives(ctx)
	if err != nil {
		return ProjectSkills{}, err
	}
	view.Archives = append(view.Archives, archives...)
	return view, nil
}

// ProjectSkillForm loads one of a project's Skills into the form.
func (s *HubService) ProjectSkillForm(ctx context.Context, workspace, name string) (SkillForm, error) {
	repository, err := s.savedProjectSkills(ctx, workspace, false, false)
	if err != nil {
		return SkillForm{}, err
	}
	defer repository.Close()
	document, err := repository.Load(ctx, name)
	if err != nil {
		return SkillForm{}, err
	}
	return skillFormOf(document), nil
}

// SaveProjectSkillForm is SaveSkillForm for a project: the first Skill
// creates the managed directory, and an edit archives the old version first.
func (s *HubService) SaveProjectSkillForm(ctx context.Context, workspace, original string, form SkillForm) error {
	return saveSkillForm(ctx, skillScope{
		open: func(write, create bool) (*skill.FS, error) {
			return s.savedProjectSkills(ctx, workspace, write, create)
		},
		archive: func(name string) (string, error) { return s.ArchiveProjectSkill(ctx, workspace, name) },
		restore: func(receipt string) error { return s.RestoreProjectSkill(ctx, workspace, receipt) },
		create:  true,
	}, original, form)
}

// ArchiveProjectSkill moves one Skill aside; it stays restorable from the
// project's archive list.
func (s *HubService) ArchiveProjectSkill(ctx context.Context, workspace, name string) (string, error) {
	repository, err := s.savedProjectSkills(ctx, workspace, true, false)
	if err != nil {
		return "", err
	}
	defer repository.Close()
	return repository.Archive(ctx, name)
}

// RestoreProjectSkill moves an archived version back. The receipt must be one
// Archive made in this project's managed directory, and no active Skill may
// already use its name.
func (s *HubService) RestoreProjectSkill(ctx context.Context, workspace, receipt string) error {
	repository, err := s.savedProjectSkills(ctx, workspace, true, false)
	if err != nil {
		return err
	}
	defer repository.Close()
	archives, err := repository.Archives(ctx)
	if err != nil {
		return err
	}
	name := ""
	for _, archived := range archives {
		if archived.Receipt == receipt {
			name = archived.Name
		}
	}
	if name == "" {
		return errors.New("这个归档不在项目的技能目录里。")
	}
	active, err := repository.List(ctx)
	if err != nil {
		return err
	}
	for _, item := range active {
		if item.Meta.Name == name {
			return fmt.Errorf("已有同名技能「%s」在用，先停用它再恢复这个版本。", name)
		}
	}
	return repository.Restore(ctx, receipt)
}
