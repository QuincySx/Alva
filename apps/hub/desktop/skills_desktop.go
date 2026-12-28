//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/integration/protocol/skill"
	"github.com/egoist/mygo/ui"
)

// rulesProjectLimit bounds the one saved-project page the selector reads.
const rulesProjectLimit = 128

// rulesPageState is Settings › 规则与 Skills for this window.
type rulesPageState struct {
	projects        product.SkillProjectList
	projectsLoaded  bool
	projectsLoading bool
	projectsProblem string
	projectsEpoch   uint64

	// project is the chosen workspace; picked marks an explicit choice that the
	// default (current task's workspace, else most recent project) keeps.
	project string
	picked  bool

	// view is the last read of project; epoch orders those reads. choice
	// changes with every project switch or page visit and drops receipts for
	// an earlier one; mutation owns busy so a dropped receipt never clears a
	// newer one.
	view     product.ProjectSkills
	loaded   bool
	loading  bool
	stale    bool
	failed   bool // problem came from the last read, not from a change
	epoch    uint64
	choice   uint64
	mutation uint64
	busy     string
	problem  string
	notice   string
	query    string
	form     skillFormState
	task     rulesTaskState
}

// skillFormState is the inline Skill editor.
type skillFormState struct {
	open                          bool
	original, name, summary, body string
	explicit                      bool
	errors                        product.FieldErrors
}

// rulesTaskState is the selected task's own switches.
type rulesTaskState struct {
	session       string
	generation    uint64
	epoch         uint64
	read, stale   bool
	loading, busy bool
	skillsEnabled bool
	compatibility string
	draft         string
	rules         []string
	skills        int
	agents        int
	inspect       string
	problem       string
	notice        string
}

// rulesSkillRow is one row of the list: an active Skill or an archived version.
type rulesSkillRow struct {
	name, description string
	receipt           string
	active, conflict  bool
}

// resetRules is called when the page is (re)opened: it reads the projects
// again and lets the default choice apply. In-flight receipts are dropped.
func (p *NativePage) resetRules() {
	r := &p.rules
	r.projectsLoaded, r.projectsProblem = false, ""
	r.projectsEpoch++
	r.projectsLoading = false
	r.project, r.picked = "", false
	r.view, r.loaded, r.loading, r.stale = product.ProjectSkills{}, false, false, false
	r.epoch++
	r.choice++
	r.busy, r.problem, r.notice, r.query, r.failed = "", "", "", "", false
	r.form = skillFormState{}
	r.task.epoch++
	r.task.session, r.task.read, r.task.loading, r.task.busy = "", false, false, false
}

func (p *NativePage) rulesTaskWorkspace() string {
	if p.selected == "" || p.detail.Session.ID != p.selected {
		return ""
	}
	return p.detail.Session.Workspace
}

// rulesDefaultProject is the selected task's workspace (a worktree tab's task
// defaults to its worktree), else the most recently used saved project, else
// the first Git repository.
func (p *NativePage) rulesDefaultProject() string {
	if p.selected != "" {
		return p.rulesTaskWorkspace()
	}
	best := product.SkillProject{}
	for _, entry := range p.rules.projects.Projects {
		if best.Path == "" || entry.LastActiveAt > best.LastActiveAt {
			best = entry
		}
	}
	if best.Path == "" && len(p.rules.projects.Repositories) > 0 {
		return p.rules.projects.Repositories[0].Path
	}
	return best.Path
}

// rulesWorktrees are the worktrees this window already knows: the one on
// screen (a worktree tab's task) first, then the navigation snapshot of each
// repository read so far. Gathering them reads nothing, so listing never runs Git.
func (p *NativePage) rulesWorktrees() []hub.WorktreeScope {
	s := &p.workspaces
	var scopes []hub.WorktreeScope
	if s.scope.RepositoryID != "" {
		scopes = append(scopes, s.scope)
	}
	ids := make([]string, 0, len(s.worktrees))
	for id := range s.worktrees {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, tree := range s.worktrees[id] {
			scopes = append(scopes, hub.WorktreeScope{RepositoryID: id, Path: tree.Path})
		}
	}
	return scopes
}

// rulesProjectEntry is the listed entry for the chosen workspace, if any.
func (p *NativePage) rulesProjectEntry() (product.SkillProject, bool) {
	r := &p.rules
	for _, group := range [][]product.SkillProject{r.projects.Projects, r.projects.Repositories} {
		for _, entry := range group {
			if entry.Path == r.project {
				return entry, true
			}
		}
	}
	return product.SkillProject{}, false
}

// rulesScope names the chosen workspace and its tasks in scope copy; a saved
// project (or an unlisted workspace such as a private one) keeps the original
// wording. "this" is always followed by Chinese text, so the Latin word keeps
// its trailing space.
func (p *NativePage) rulesScope() (this, tasks string) {
	entry, _ := p.rulesProjectEntry()
	switch entry.Kind {
	case product.SkillProjectRepository:
		return "这个仓库主目录", "仓库主目录里的任务"
	case product.SkillProjectWorktree:
		return "这个 Worktree ", "这个 Worktree 里的任务"
	}
	return "这个项目", "项目里的任务"
}

// observeRules starts the reads the page needs; Build calls it every frame.
func (p *NativePage) observeRules() {
	r := &p.rules
	if !r.projectsLoaded && !r.projectsLoading {
		p.loadRulesProjects()
	}
	if r.projectsLoaded && !r.picked {
		if want := p.rulesDefaultProject(); want != r.project {
			p.chooseRulesProject(want, false)
		}
	}
	if r.project != "" && (!r.loaded || r.stale) && !r.loading {
		p.loadRulesProject()
	}
	if p.selected == "" || p.detail.Session.ID != p.selected {
		return
	}
	t := &r.task
	if (t.session != p.selected || t.generation != p.generation || t.stale) && !t.loading {
		p.loadRulesTask()
	}
}

func (p *NativePage) loadRulesProjects() {
	r := &p.rules
	r.projectsEpoch++
	r.projectsLoading = true
	epoch, worktrees := r.projectsEpoch, p.rulesWorktrees()
	go func() {
		list, err := p.api().SkillProjects(p.ctx, worktrees, rulesProjectLimit)
		p.dispatch(func() {
			if r.projectsEpoch != epoch {
				return
			}
			r.projectsLoading, r.projectsLoaded = false, true
			if err != nil {
				r.projects, r.projectsProblem = product.SkillProjectList{}, err.Error()
				return
			}
			r.projects, r.projectsProblem = list, ""
		})
	}()
}

// chooseRulesProject switches the page to another project and drops every
// receipt and draft that belonged to the previous one.
func (p *NativePage) chooseRulesProject(workspace string, explicit bool) {
	r := &p.rules
	r.picked = r.picked || explicit
	if workspace == r.project {
		return
	}
	r.project = workspace
	r.view, r.loaded, r.loading, r.stale = product.ProjectSkills{}, false, false, false
	r.epoch++
	r.choice++
	r.busy, r.problem, r.notice, r.failed = "", "", "", false
	r.form = skillFormState{}
}

func (p *NativePage) loadRulesProject() {
	r := &p.rules
	r.epoch++
	r.loading, r.stale = true, false
	project, epoch := r.project, r.epoch
	go func() {
		view, err := p.api().ProjectSkills(p.ctx, project)
		p.dispatch(func() {
			if r.epoch != epoch || r.project != project {
				return
			}
			r.loading, r.loaded = false, true
			if err != nil {
				r.view, r.problem, r.failed = product.ProjectSkills{Workspace: project}, err.Error(), true
				return
			}
			if r.failed {
				r.problem, r.failed = "", false
			}
			r.view = view
		})
	}()
}

// rulesMutate runs one change to the chosen project's Skills. The project's
// list is read again afterwards; the receipt is shown only while the same
// choice is still on screen.
func (p *NativePage) rulesMutate(kind, notice string, op func(ctx context.Context, project string) error) {
	r := &p.rules
	if r.busy != "" || r.project == "" || r.loading {
		return
	}
	project, choice := r.project, r.choice
	r.mutation++
	token := r.mutation
	r.busy, r.problem, r.notice, r.failed = kind, "", "", false
	go func() {
		err := op(p.ctx, project)
		p.dispatch(func() {
			if r.mutation == token {
				r.busy = ""
			}
			if r.project != project {
				return
			}
			r.stale = true
			if r.choice != choice {
				return
			}
			var problems product.FieldErrors
			if errors.As(err, &problems) {
				r.form.errors = problems
				return
			}
			if err != nil {
				r.problem = err.Error()
				return
			}
			r.notice = notice
			if kind == "save" {
				r.form = skillFormState{}
			}
		})
	}()
}

func (p *NativePage) archiveRulesSkill(name string) {
	_, tasks := p.rulesScope()
	p.rulesMutate("archive", "已停用「"+name+"」并归档，打开它的开关即可恢复。"+tasks+"从下一轮起不再使用它。", func(ctx context.Context, project string) error {
		_, err := p.api().ArchiveProjectSkill(ctx, project, name)
		return err
	})
}

func (p *NativePage) restoreRulesSkill(name, receipt string) {
	_, tasks := p.rulesScope()
	p.rulesMutate("restore", "已恢复「"+name+"」，"+tasks+"从下一轮起可以使用它。", func(ctx context.Context, project string) error {
		return p.api().RestoreProjectSkill(ctx, project, receipt)
	})
}

func (p *NativePage) saveRulesSkill() {
	f := p.rules.form
	form := product.SkillForm{Name: f.name, Description: f.summary, Body: f.body, Explicit: f.explicit}
	p.rules.form.errors = nil
	_, tasks := p.rulesScope()
	p.rulesMutate("save", "已保存「"+strings.TrimSpace(f.name)+"」，"+tasks+"从下一轮起使用新内容。", func(ctx context.Context, project string) error {
		return p.api().SaveProjectSkillForm(ctx, project, f.original, form)
	})
}

func (p *NativePage) newRulesSkill() {
	r := &p.rules
	if r.busy != "" || r.project == "" {
		return
	}
	r.form = skillFormState{open: true}
	r.notice = ""
}

// editRulesSkill loads one Skill into the editor; a receipt for an earlier
// project or page visit never replaces what is on screen now.
func (p *NativePage) editRulesSkill(name string) {
	r := &p.rules
	if r.busy != "" || r.project == "" {
		return
	}
	project, choice := r.project, r.choice
	r.mutation++
	token := r.mutation
	r.busy, r.problem, r.notice, r.failed = "load", "", "", false
	go func() {
		form, err := p.api().ProjectSkillForm(p.ctx, project, name)
		p.dispatch(func() {
			if r.mutation == token {
				r.busy = ""
			}
			if r.project != project || r.choice != choice {
				return
			}
			if err != nil {
				r.problem = err.Error()
				return
			}
			r.form = skillFormState{open: true, original: name, name: form.Name, summary: form.Description, body: form.Body, explicit: form.Explicit}
		})
	}()
}

func (p *NativePage) loadRulesTask() {
	t := &p.rules.task
	id, generation := p.selected, p.generation
	if t.session != id {
		*t = rulesTaskState{epoch: t.epoch}
	}
	t.epoch++
	t.session, t.generation, t.loading, t.stale = id, generation, true, false
	epoch := t.epoch
	go func() {
		settings, err := p.api().SessionSettings(p.ctx, id)
		var rules []string
		skills, agents, inspect := 0, 0, ""
		if err == nil && settings.CompatibilityFile != "" {
			receipt, inspectErr := p.api().InspectCompatibility(p.ctx, id, settings.CompatibilityFile)
			if inspectErr != nil {
				inspect = inspectErr.Error()
			}
			for _, source := range receipt.Sources {
				if strings.HasPrefix(source.Kind, "rule:") {
					rules = append(rules, source.Path)
				}
			}
			skills, agents = len(receipt.Skills), len(receipt.Agents)
		}
		p.dispatch(func() {
			if t.epoch != epoch || t.session != id {
				return
			}
			t.loading = false
			if err != nil {
				t.problem = err.Error()
				return
			}
			if !t.read || t.draft == t.compatibility {
				t.draft = settings.CompatibilityFile
			}
			t.read, t.skillsEnabled, t.compatibility = true, settings.SkillsEnabled, settings.CompatibilityFile
			t.rules, t.skills, t.agents, t.inspect = rules, skills, agents, inspect
		})
	}()
}

func (p *NativePage) rulesTaskAction(notice string, op func(ctx context.Context, id string) error) {
	t := &p.rules.task
	if t.busy || t.loading || t.session == "" || t.session != p.selected {
		return
	}
	id, epoch := t.session, t.epoch
	t.busy, t.problem, t.notice = true, "", ""
	go func() {
		err := op(p.ctx, id)
		p.dispatch(func() {
			if t.epoch != epoch || t.session != id {
				return
			}
			t.busy, t.stale = false, true
			if err != nil {
				t.problem = err.Error()
				return
			}
			t.notice = notice
		})
	}()
}

func (p *NativePage) setRulesTaskSkills(enabled bool) {
	notice := "已关闭。下一轮起这个任务只使用你在输入框里明确选择的技能。"
	if enabled {
		notice = "已开启。下一轮起这个任务会参考项目里的技能。"
	}
	p.rulesTaskAction(notice, func(ctx context.Context, id string) error {
		return p.api().SetSkillsSwitch(ctx, id, enabled)
	})
}

func (p *NativePage) setRulesTaskCompatibility(file string) {
	file = strings.TrimSpace(file)
	notice := "已关闭项目规则兼容，下一轮生效。"
	if file != "" {
		notice = "已应用兼容配置，下一轮生效。"
	}
	p.rules.task.draft = file
	p.rulesTaskAction(notice, func(ctx context.Context, id string) error {
		return p.api().SetCompatibilityFile(ctx, id, file)
	})
}

func skillVersion(meta skill.Meta) string {
	switch v := meta.Metadata["version"].(type) {
	case string:
		return v
	case int, int64, float64:
		return fmt.Sprint(v)
	}
	return ""
}

func shortReceipt(receipt string) string {
	if len(receipt) > 6 {
		return receipt[len(receipt)-6:]
	}
	return receipt
}

// rulesRows is the searched list: active Skills and archived versions whose
// name is free (both in the main list), plus old versions of active Skills.
func (p *NativePage) rulesRows() (rows, older []rulesSkillRow) {
	r := &p.rules
	query := strings.ToLower(strings.TrimSpace(r.query))
	match := func(name, description string) bool {
		return query == "" || strings.Contains(strings.ToLower(name), query) || strings.Contains(strings.ToLower(description), query)
	}
	active := map[string]bool{}
	for _, item := range r.view.Skills {
		active[item.Meta.Name] = true
		if !match(item.Meta.Name, item.Meta.Description) {
			continue
		}
		parts := []string{"项目"}
		if version := skillVersion(item.Meta); version != "" {
			parts = append(parts, "版本 "+version)
		}
		if item.Meta.Invocation == skill.Explicit {
			parts = append(parts, "只在明确提到时使用")
		} else {
			parts = append(parts, "按说明自动选用")
		}
		if item.Meta.Description != "" {
			parts = append(parts, item.Meta.Description)
		}
		rows = append(rows, rulesSkillRow{name: item.Meta.Name, description: strings.Join(parts, " · "), active: true})
	}
	for _, archived := range r.view.Archives {
		if !match(archived.Name, "") {
			continue
		}
		row := rulesSkillRow{name: archived.Name, receipt: archived.Receipt, conflict: active[archived.Name]}
		if row.conflict {
			row.description = "旧版本 · 归档 " + shortReceipt(archived.Receipt) + " · 先停用当前版本才能恢复"
			older = append(older, row)
			continue
		}
		row.description = "已停用 · 归档 " + shortReceipt(archived.Receipt) + " · 打开开关即可恢复"
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].name != rows[j].name {
			return rows[i].name < rows[j].name
		}
		return rows[i].active && !rows[j].active
	})
	return rows, older
}

// rulesProjectOptions lists saved projects (folder icon, 项目) and then the
// Git repositories, each followed by its worktrees (branch icon, Git 仓库).
// The selected task's workspace is marked, and added when it is not listed.
func (p *NativePage) rulesProjectOptions() []kit.Option[string] {
	r := &p.rules
	task := p.rulesTaskWorkspace()
	options := make([]kit.Option[string], 0, len(r.projects.Projects)+len(r.projects.Repositories)+1)
	listed := false
	for _, group := range [][]product.SkillProject{r.projects.Projects, r.projects.Repositories} {
		for _, entry := range group {
			option := kit.Option[string]{Value: entry.Path, Label: entry.Name, Icon: icon.Folder, Description: "项目 · " + entry.Path}
			switch entry.Kind {
			case product.SkillProjectRepository:
				option.Icon, option.Description = icon.Branch, "Git 仓库 · "+entry.Path
			case product.SkillProjectWorktree:
				option.Label = p.rulesWorktreeLabel(entry)
				option.Icon, option.Description = icon.Branch, "Git 仓库 "+entry.RepositoryName+" 的 Worktree · "+entry.Path
			}
			if entry.Path == task {
				option.Label, listed = option.Label+"（当前任务）", true
			}
			options = append(options, option)
		}
	}
	if task != "" && !listed {
		label := filepath.Base(task) + "（当前任务）"
		if p.api().DataDirectory() != "" && strings.HasPrefix(task, filepath.Join(p.api().DataDirectory(), "workspaces")+string(filepath.Separator)) {
			label = "当前任务的私有工作区"
		}
		options = append(options, kit.Option[string]{Value: task, Label: label, Description: task})
	}
	return options
}

// rulesWorktreeLabel names a worktree as the sidebar does: its branch when the
// window's snapshot knows it, otherwise its folder name.
func (p *NativePage) rulesWorktreeLabel(entry product.SkillProject) string {
	for _, tree := range p.workspaces.worktrees[entry.RepositoryID] {
		if tree.Path == entry.Path && tree.Branch != "" {
			return tree.Branch
		}
	}
	return entry.Name
}

// rulesWorkspaceName names a workspace with its kind, as in 项目「app」,
// 仓库「app」 or Worktree「feature/login」.
func (p *NativePage) rulesWorkspaceName(path string) string {
	for _, entry := range p.rules.projects.Repositories {
		if entry.Path != path {
			continue
		}
		if entry.Kind == product.SkillProjectWorktree {
			return " Worktree「" + p.rulesWorktreeLabel(entry) + "」"
		}
		return "仓库「" + entry.Name + "」"
	}
	return "项目「" + filepath.Base(path) + "」"
}

// rulesScopeCopy says where the chosen workspace's Skills live and which tasks
// share them: a worktree is its own checkout, so its Skills are its own files.
func (p *NativePage) rulesScopeCopy() string {
	directory := product.ManagedSkillDirectory
	lead := "Skills 保存在这个项目的 " + directory + "，项目里的所有任务共用。"
	entry, _ := p.rulesProjectEntry()
	switch entry.Kind {
	case product.SkillProjectRepository:
		lead = "Skills 保存在这个仓库主目录的 " + directory + "，在主目录里工作的任务共用；每个 Worktree 是独立的检出，用的是它自己的 " + directory +
			"。这些文件和仓库里的其他文件一样，未被 Git 忽略时会出现在改动里。"
	case product.SkillProjectWorktree:
		lead = "Skills 保存在这个 Worktree 自己的 " + directory + "，只有在这个 Worktree 里工作的任务使用；主目录和其他 Worktree 是独立的检出，不受影响。" +
			"这些文件和 Worktree 里的其他文件一样，未被 Git 忽略时会出现在这个 Worktree 的改动里。"
	}
	return lead + "新增、修改或停用后，任务从下一轮开始使用新内容：" +
		"开启了「使用项目技能」的任务会按说明自动选用，其他任务只在输入框里明确选择时才会用到。Alva 只在需要时读取正文，不会运行其中的脚本，也不会因此给工具额外权限。"
}

func (p *NativePage) buildRulesSettings(c *ui.Context) {
	p.observeRules()
	r := &p.rules
	ui.Row(c.Key("rules-title")).FillWidth().PaddingEnd(12).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() { settingsPageTitle(c, "规则与 Skills", "") })
		if r.form.open {
			return
		}
		control := kit.Button(c, "添加 Skill", kit.ButtonProps{Kind: kit.Primary, Icon: icon.Plus, Key: "rules-add-skill",
			Disabled: r.project == "" || !r.loaded || r.busy != "", OnClick: p.newRulesSkill}).Label("Add skill")
		p.locateSetting("rules-add-skill", control)
	})
	if r.form.open {
		settingsEditorLayout(c, "rules-skill-form", "Skill editor", func() {
			ui.Column(c).FillWidth().Gap(20).Children(func() {
				ui.Row(c.Key("skill-project")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					kit.Icon(c, icon.Folder, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
					kit.Text(c, r.project, kit.TextProps{Tone: kit.ToneSecondary, SingleLine: true, Key: "directory"}).Grow(1).MinWidth(0).TruncateMiddle().Tooltip(r.project).Selectable()
				})
				p.buildRulesSkillForm(c)
				if r.problem != "" {
					ui.Text(c, r.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(c.Theme().Danger).Wrap()
				}
			})
		}, func() {
			busy := r.busy != ""
			kit.Button(c, "取消", kit.ButtonProps{Key: "cancel", Disabled: busy, OnClick: func() { r.form = skillFormState{} }}).Label("Cancel skill edit")
			kit.Button(c, "保存", kit.ButtonProps{Kind: kit.Primary, Key: "save", Busy: r.busy == "save", Disabled: busy && r.busy != "save", OnClick: p.saveRulesSkill}).Label("Save skill")
		})
		return
	}
	settingsScroll(c, "rules-settings-scroll", "Project skills and rules").Children(func() {
		ui.Column(c).FillWidth().Gap(24).Children(func() {
			if p.buildRulesProject(c) {
				p.buildRulesSkills(c)
			}
			p.buildRulesTask(c)
		})
	})
}

// buildRulesProject shows the selector, or the loading/error/empty state; it
// reports whether a project is chosen.
func (p *NativePage) buildRulesProject(c *ui.Context) bool {
	r := &p.rules
	t := c.Theme()
	if r.projectsProblem != "" {
		ui.Row(c.Key("rules-projects-problem")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "读取项目失败："+r.projectsProblem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Danger).Grow(1).MinWidth(0).Wrap()
			kit.Button(c, "重试", kit.ButtonProps{Key: "rules-projects-retry", OnClick: p.loadRulesProjects}).Label("Retry reading projects")
		})
		return false
	}
	if !r.projectsLoaded {
		ui.Text(c, "正在读取项目…").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
		return false
	}
	options := p.rulesProjectOptions()
	if len(options) == 0 {
		kit.EmptyState(c, kit.EmptyStateProps{Key: "rules-no-project", Title: "先添加一个项目",
			Action: func() {
				kit.Button(c, "添加项目", kit.ButtonProps{Icon: icon.Plus, Key: "rules-add-project", Disabled: p.busy}).Label("Add project").AlignSelf(ui.Center).Menu(func(m *ui.Menu) {
					if m.Item("选择文件夹…").Disabled(p.window == nil || p.busy).Chosen() {
						p.setPane("")
						p.startWorkspaceTask()
						p.chooseWorkspace()
					}
					if m.Item("Git 仓库…").Disabled(p.api().DeveloperWorkspaces() == nil || p.busy).Chosen() {
						p.setPane("")
						p.importWorkspaceDeveloperRepository()
					}
				})
			}})
		return false
	}
	if r.project == "" {
		ui.Text(c, "正在读取当前任务…").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
		return false
	}
	settingsGroup(c, "rules-project", "项目", p.rulesScopeCopy(), func() {
		value := r.project
		selector := kit.Select(c, &value, options, kit.SelectProps{Label: "Rules project", Placeholder: "选择项目", Disabled: r.busy != "", Key: "rules-project-select"})
		if len(r.projects.Repositories) > 0 {
			kit.Tooltip(c, selector, "Git 仓库下列出导入的仓库，以及侧栏里展开过、且有任务的 Worktree。")
		}
		if value != r.project {
			p.chooseRulesProject(value, true)
		}
		directory := filepath.Join(r.project, product.ManagedSkillDirectory)
		ui.Row(c.Key("rules-skill-directory")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "管理的目录："+directory).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine().TruncateMiddle().Tooltip(directory).Selectable()
			workspaceIconAction(c, "copy-rules-directory", "Copy skill directory path", "copy").Tooltip("复制路径").OnClick(func() { c.WriteClipboard(directory) })
		})
		if r.projects.More {
			ui.Text(c, fmt.Sprintf("只列出了前 %d 个项目。", rulesProjectLimit)).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
		}
		if r.projects.WorktreesMore {
			ui.Text(c, "Worktree 太多，只检查了前一部分。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
		}
	})
	return true
}

func (p *NativePage) buildRulesSkills(c *ui.Context) {
	r := &p.rules
	t := c.Theme()
	blocked := r.busy != "" || r.loading && !r.loaded
	settingsGroup(c, "rules-skills", "Skills", "", func() {
		if r.query != "" || len(r.view.Skills)+len(r.view.Archives) > 0 {
			kit.Input(c, &r.query, kit.InputProps{Label: "Search skills", Placeholder: "搜索名称或说明", Leading: icon.Search, Key: "rules-search"})
		}
		if r.notice != "" {
			ui.Text(c, r.notice).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Success).Wrap()
		}
		if r.problem != "" {
			ui.Text(c, r.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Danger).Wrap()
		}
		this, _ := p.rulesScope()
		if !r.loaded {
			ui.Text(c, "正在读取"+this+"的 Skills…").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
			return
		}
		rows, older := p.rulesRows()
		switch {
		case len(r.view.Skills) == 0 && len(r.view.Archives) == 0 && r.problem == "":
			ui.Text(c, this+"还没有 Skill").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
		case len(rows) == 0 && len(older) == 0 && strings.TrimSpace(r.query) != "":
			ui.Text(c, "没有名称或说明包含「"+strings.TrimSpace(r.query)+"」的 Skill。").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
		}
		ui.Column(c.Key("rules-skill-list")).Label("Project skills").FillWidth().Gap(2).Children(func() {
			for _, row := range rows {
				p.buildRulesSkillRow(c, row, blocked)
			}
		})
		if len(older) > 0 {
			ui.Text(c, "旧版本").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).Margin(8, 0, 0)
			ui.Column(c.Key("rules-skill-older")).Label("Older skill versions").FillWidth().Gap(2).Children(func() {
				for _, row := range older {
					p.buildRulesSkillRow(c, row, blocked)
				}
			})
		}
	})
}

func (p *NativePage) buildRulesSkillRow(c *ui.Context, row rulesSkillRow, blocked bool) {
	id := row.name
	if !row.active {
		id = row.receipt
	}
	kit.ListRow(c, row.name, kit.ListRowProps{Key: "rules-skill-" + id, Description: row.description,
		Leading: func() { kit.Icon(c, icon.Sparkles, kit.IconProps{Small: true, Key: "glyph"}) },
		Trailing: func() {
			on := row.active
			kit.Switch(c, &on, "Enable skill "+id, kit.SwitchProps{Key: "enabled", Disabled: blocked || row.conflict}).OnChange(func() {
				if row.active && !on {
					p.archiveRulesSkill(row.name)
				} else if !row.active && on {
					p.restoreRulesSkill(row.name, row.receipt)
				}
			})
			kit.IconButton(c, icon.More, "Skill actions "+id, kit.IconButtonProps{Key: "actions", Disabled: blocked, Tooltip: "更多操作"}).Menu(func(m *ui.Menu) {
				key := fmt.Sprintf("%d\x00%s\x00", p.rules.choice, id)
				if row.active {
					if m.Item("编辑").ID(key + "edit-project-skill").Disabled(blocked).Chosen() {
						p.editRulesSkill(row.name)
					}
					if m.Item("停用并归档").ID(key + "archive").Disabled(blocked).Chosen() {
						p.archiveRulesSkill(row.name)
					}
					return
				}
				if m.Item("恢复").ID(key + "restore").Disabled(blocked || row.conflict).Chosen() {
					p.restoreRulesSkill(row.name, row.receipt)
				}
			})
		}})
}

func (p *NativePage) buildRulesSkillForm(c *ui.Context) {
	r := &p.rules
	f := &r.form
	busy := r.busy != ""
	this, _ := p.rulesScope()
	title, hint := "添加 Skill", "保存到"+this+"的 "+product.ManagedSkillDirectory+"。"
	if f.original != "" {
		title, hint = "编辑 Skill", "保存时先归档旧版本（含附带文件），失败会自动恢复。"
	}
	settingsGroup(c, "rules-skill-editor", title, hint, func() {
		kit.Field(c, kit.FieldProps{Title: "名称", Error: f.errors.For("skill.name"), Disabled: busy, Key: "rules-skill-name"}, func() {
			kit.Input(c, &f.name, kit.InputProps{Label: "Skill name", Placeholder: "例如 release-notes", Key: "input"})
		})
		kit.Field(c, kit.FieldProps{Title: "说明", Error: f.errors.For("skill.description"), Disabled: busy, Key: "rules-skill-description"}, func() {
			in := kit.Input(c, &f.summary, kit.InputProps{Label: "Skill description", Placeholder: "什么时候用这个技能", Key: "input"})
			kit.Tooltip(c, in, "Alva 靠它判断什么时候用这个技能。")
		})
		kit.SettingRow(c, kit.SettingRowProps{Title: "只在明确提到时使用", Key: "rules-skill-explicit"}, func() {
			sw := kit.Switch(c, &f.explicit, "Skill explicit invocation", kit.SwitchProps{Disabled: busy, Key: "switch"})
			kit.Tooltip(c, sw, "打开后不会自动选用，只有在输入框里选择或点名时才读取。")
		})
		kit.Field(c, kit.FieldProps{Title: "正文", Error: f.errors.For("skill.body"), Disabled: busy, Key: "rules-skill-body"}, func() {
			kit.TextArea(c, &f.body, kit.TextAreaProps{Label: "Skill body", MinLines: 8, MaxLines: 16, Key: "input"})
		})
		if message := f.errors.For("skill"); message != "" {
			ui.Text(c, message).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().Danger).Wrap()
		}
	})
}

func (p *NativePage) buildRulesTask(c *ui.Context) {
	r := &p.rules
	t := c.Theme()
	title, help := "当前任务", ""
	if r.project != "" {
		title, help = "项目规则", "项目里的规则文件（如 AGENTS.md、CLAUDE.md）默认不加载。仅已指定兼容配置的任务会加载其中列出的规则。"
	}
	settingsGroup(c, "rules-task", title, help, func() {
		if p.selected == "" {
			ui.Row(c.Key("rules-task-none")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "未选择任务").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).Wrap()
				kit.Button(c, "选择任务", kit.ButtonProps{Key: "settings-choose-session", Disabled: p.busy || p.paneBusy,
					OnClick: func() { p.openWorkspaceSessionChooser("rules") }}).Label("Choose settings session")
			})
			return
		}
		workspace := p.rulesTaskWorkspace()
		if workspace == "" {
			ui.Text(c, "当前任务正在读取…").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
			return
		}
		if r.project != "" && workspace != r.project {
			ui.Row(c.Key("rules-task-elsewhere")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "当前任务「"+p.workspaceTitle()+"」属于另一个"+p.rulesWorkspaceName(workspace)+"。").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).Wrap()
				kit.Button(c, "查看该项目", kit.ButtonProps{Key: "rules-task-project", Disabled: r.busy != "",
					OnClick: func() { p.chooseRulesProject(workspace, true) }}).Label("Show the current task's project")
			})
			return
		}
		task := &r.task
		if !task.read || task.session != p.selected {
			if task.problem != "" {
				ui.Text(c, task.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Danger).Wrap()
				return
			}
			ui.Text(c, "正在读取当前任务的设置…").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
			return
		}
		blocked := task.busy || task.loading || p.inputBlocked()
		ui.Row(c.Key("rules-task-title")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "当前任务").FontSize(workspaceFontBody).LineHeight(1.5).Shrink(0)
			ui.Text(c, p.workspaceTitle()).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine().Tooltip(p.workspaceTitle())
		})
		kit.SettingRow(c, kit.SettingRowProps{Title: "在这个任务里使用项目技能", Key: "rules-task-skills"}, func() {
			on := task.skillsEnabled
			sw := kit.Switch(c, &on, "Toggle project skills", kit.SwitchProps{Disabled: blocked, Key: "switch"}).OnChange(func() { p.setRulesTaskSkills(on) })
			kit.Tooltip(c, sw, "开启后，这个任务会按说明自动选用上面的 Skills；关闭时只使用你在输入框里明确选择的。技能声明的工具不会因此获得额外权限。")
		})
		kit.Field(c, kit.FieldProps{Title: "项目规则兼容配置", Disabled: blocked, Key: "rules-task-compatibility",
			Hint: "可选：项目里的兼容配置 JSON（相对路径），把其中列出的规则文件和 Agent 定义带进这个任务。留空表示关闭；不会全局扫描或运行脚本，Agent 定义还需要开启原生子 Agent。"}, func() {
			ui.Row(c.Key("rules-task-compatibility-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					kit.Input(c, &task.draft, kit.InputProps{Label: "Compatibility configuration file", Placeholder: "例如 .alva/compat.json", Key: "input"})
				})
				kit.Button(c, "应用", kit.ButtonProps{Key: "apply", Disabled: blocked || strings.TrimSpace(task.draft) == task.compatibility,
					OnClick: func() { p.setRulesTaskCompatibility(task.draft) }}).Label("Apply compatibility next turn")
				if task.compatibility != "" {
					kit.Button(c, "关闭", kit.ButtonProps{Kind: kit.Ghost, Key: "disable", Disabled: blocked,
						OnClick: func() { p.setRulesTaskCompatibility("") }}).Label("Disable compatibility")
				}
			})
		})
		if task.compatibility != "" {
			p.buildRulesTaskSources(c, task)
		}
		if task.notice != "" {
			ui.Text(c, task.notice).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Success).Wrap()
		}
		if task.problem != "" {
			ui.Text(c, task.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Danger).Wrap()
		}
	})
}

// buildRulesTaskSources lists the rule files the task's compatibility config
// explicitly enables, read cold from the config without starting anything.
func (p *NativePage) buildRulesTaskSources(c *ui.Context, task *rulesTaskState) {
	t := c.Theme()
	ui.Column(c.Key("rules-task-sources")).Label("Enabled project rules").FillWidth().Gap(2).Children(func() {
		if task.inspect != "" {
			ui.Text(c, "无法读取兼容配置："+task.inspect).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger).Wrap()
			return
		}
		if len(task.rules) == 0 {
			ui.Text(c, "这个配置没有启用规则文件。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
		}
		for _, path := range task.rules {
			detail := "项目规则 · 显式加载"
			if filepath.Base(path) != path {
				detail += " · " + path
			}
			kit.ResourceRow(c, filepath.Base(path), kit.ResourceRowProps{Detail: detail, Key: "rule-" + path})
		}
		if task.skills > 0 || task.agents > 0 {
			ui.Text(c, fmt.Sprintf("配置还带来 %d 个 Skill、%d 个 Agent 定义。", task.skills, task.agents)).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
		}
	})
}
