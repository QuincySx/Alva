// INPUT: Saved-workspace navigation pages, the confined managed-skill repository and explicit user operations
// OUTPUT: ProjectSkills and project-scoped list/form/save/archive/restore that need no selected task
// POS: [L7 Hub product] One saved project's .alva/skills; no global root, scan, script execution or change to a running Turn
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

// ProjectSkills is one saved project's managed Skills and archived versions.
type ProjectSkills struct {
	Workspace string `json:"workspace"`
	// Directory reports whether the managed directory exists; saving the
	// first Skill creates it.
	Directory bool             `json:"directory"`
	Skills    []skill.Skill    `json:"skills"`
	Archives  []skill.Archived `json:"archives"`
}

// projectSessionPages bounds the idle check over a project's saved tasks.
const projectSessionPages = 64

var errNotSavedProject = errors.New("这个目录不是已保存的项目，请从项目列表里选择。")

// savedProject accepts only a workspace some saved task uses. With idle it
// also requires that none of the project's tasks is running or waiting, so a
// change applies to every task from its next Turn.
func (s *HubService) savedProject(ctx context.Context, workspace string, idle bool) error {
	if workspace == "" || !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace {
		return errNotSavedProject
	}
	cursor := hub.SessionCursor{}
	for page := 0; page < projectSessionPages; page++ {
		sessions, err := s.BrowseWorkspaceSessions(ctx, workspace, "", cursor, 128)
		if err != nil {
			return err
		}
		if page == 0 && len(sessions.Sessions) == 0 {
			return errNotSavedProject
		}
		if !idle {
			return nil
		}
		for _, session := range sessions.Sessions {
			if hub.BlocksInput(session.Status) {
				title := session.Title
				if title == "" {
					title = "未命名任务"
				}
				return fmt.Errorf("项目里的任务「%s」正在运行或等待，等它结束后再修改技能。", title)
			}
		}
		if !sessions.HasMore {
			return nil
		}
		cursor = sessions.Next
	}
	return errors.New("项目里的任务太多，无法确认它们都已结束，暂时不能修改技能。")
}

func (s *HubService) savedProjectSkills(ctx context.Context, workspace string, write, create bool) (*skill.FS, error) {
	if err := s.savedProject(ctx, workspace, write); err != nil {
		return nil, err
	}
	return openManagedSkills(workspace, write, create)
}

// ProjectSkills lists a saved project's managed Skills and archived versions.
// A project without the managed directory has none yet.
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

// ProjectSkillForm loads one of a saved project's Skills into the form.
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

// SaveProjectSkillForm is SaveSkillForm for a saved project: the first Skill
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
