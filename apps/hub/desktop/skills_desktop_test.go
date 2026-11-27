// INPUT: Real product SQLite fixtures with saved project workspaces, an imported repository with counted fake Git facts and worktree-tab tasks, the headless native window and env-gated PNG output
// OUTPUT: Settings › 规则与 Skills with no project, a project and no task, a selected task, a worktree-tab task and a repository-only list; add/edit/toggle/archive/restore/search flows
// POS: [L7 Hub UI tests] Proves the page manages a project's or worktree's own .alva/skills without a task, lists Git entries without running Git and keeps per-task switches separate
//go:build desktop

package hubdesktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

// saveRulesScreenshot writes a PNG when ALVA_F1_SCREENSHOT_DIR is set.
func saveRulesScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	saveRulesScreenshotTo(t, "ALVA_F1_SCREENSHOT_DIR", tester, name)
}

// saveRulesScreenshotTo writes a PNG to the directory env names, if it is set.
func saveRulesScreenshotTo(t *testing.T, env string, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv(env)
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

// rulesSettled is true once no project, list, mutation or task read is pending.
func rulesSettled(p *NativePage) bool {
	r := &p.rules
	if p.pane != "settings-rules" || !r.projectsLoaded || r.projectsLoading || r.busy != "" || r.loading || r.stale || r.project != "" && !r.loaded {
		return false
	}
	if p.selected != "" && p.detail.Session.ID == p.selected && (r.project == "" || r.project == p.detail.Session.Workspace) {
		return r.task.session == p.selected && r.task.read && !r.task.loading && !r.task.busy && !r.task.stale
	}
	return true
}

func openRulesPage(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	p.openWorkspaceSettingsCategory("rules")
	waitWorkspace(t, p, tester, func() bool { return rulesSettled(p) })
}

func waitRules(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	tester.Frame()
	waitWorkspace(t, p, tester, func() bool { return rulesSettled(p) })
}

func rulesClick(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(label, err)
	}
}

func rulesMenu(t *testing.T, p *NativePage, tester *ui.Tester, trigger, item string) {
	t.Helper()
	rulesClick(t, tester, trigger)
	if err := tester.ChooseMenuItem(item); err != nil {
		t.Fatal(trigger, item, err)
	}
	waitRules(t, p, tester)
}

func projectSkills(t *testing.T, s *product.HubService, workspace string) product.ProjectSkills {
	t.Helper()
	view, err := s.ProjectSkills(context.Background(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// savedProject creates one task in a fresh folder; the folder becomes a saved project.
func savedProject(t *testing.T, s *product.HubService, title string) hub.Session {
	t.Helper()
	session, err := s.Create(t.Context(), title, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond) // distinct last-active times
	return session
}

func TestRulesSettingsWithoutProjectsShowsAddProject(t *testing.T) {
	s, requests := fixture(t)
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openRulesPage(t, p, tester)
	for _, text := range []string{"规则与 Skills", "先添加一个项目", "添加项目", "当前任务", "未选择任务"} {
		if !tester.HasText(text) {
			t.Fatal("empty rules page is missing", text, tester.Texts())
		}
	}
	if add, ok := tester.Find("Add skill"); !ok || add.W == 0 {
		t.Fatal("Add skill is not shown")
	}
	if p.rules.project != "" || tester.HasText("Skills 保存在这个项目") {
		t.Fatal("a project was invented without a saved workspace")
	}
	saveRulesScreenshot(t, tester, "01-no-project.png")
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("rules page executed work")
	}
}

func TestRulesSettingsManagesProjectSkillsWithoutATask(t *testing.T) {
	s, requests := fixture(t)
	older := savedProject(t, s, "older project task")
	recent := savedProject(t, s, "recent project task")
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 1200)
	openRulesPage(t, p, tester)
	if p.rules.project != recent.Workspace {
		t.Fatal("without a task the most recently used project is not chosen", p.rules.project, recent.Workspace)
	}
	for _, text := range []string{"项目", filepath.Base(recent.Workspace), "这个项目还没有 Skill", "项目规则", "未选择任务"} {
		if !tester.HasText(text) {
			t.Fatal("project page is missing", text, tester.Texts())
		}
	}
	// Add the first Skill: the managed directory is created in the chosen project only.
	rulesClick(t, tester, "Add skill")
	rulesClick(t, tester, "Skill name")
	tester.Type("release-notes")
	rulesClick(t, tester, "Skill description")
	tester.Type("Write release notes")
	rulesClick(t, tester, "Skill body")
	tester.Type("Use the changelog.")
	saveRulesScreenshot(t, tester, "02-add-skill-form.png")
	rulesClick(t, tester, "Save skill")
	waitRules(t, p, tester)
	if p.rules.problem != "" || p.rules.form.open || !tester.HasText("release-notes") || !tester.HasText("已保存「release-notes」") {
		t.Fatal("saved Skill not listed", p.rules.problem, p.rules.form.errors, tester.Texts())
	}
	if view := projectSkills(t, s, recent.Workspace); len(view.Skills) != 1 || view.Skills[0].Meta.Name != "release-notes" {
		t.Fatal("Skill not stored in the chosen project", view)
	}
	if _, err := os.Stat(filepath.Join(older.Workspace, ".alva")); !os.IsNotExist(err) {
		t.Fatal("another project got a Skill directory")
	}
	saveRulesScreenshot(t, tester, "03-project-without-task.png")

	// Turning the switch off archives the Skill; on restores the same version.
	rulesClick(t, tester, "Enable skill release-notes")
	waitRules(t, p, tester)
	view := projectSkills(t, s, recent.Workspace)
	if len(view.Skills) != 0 || len(view.Archives) != 1 || !tester.HasText("已停用 · 归档") {
		t.Fatal("switch off did not archive", view, p.rules.problem)
	}
	saveRulesScreenshot(t, tester, "04-skill-disabled.png")
	rulesClick(t, tester, "Enable skill "+view.Archives[0].Receipt)
	waitRules(t, p, tester)
	if view = projectSkills(t, s, recent.Workspace); len(view.Skills) != 1 || len(view.Archives) != 0 {
		t.Fatal("switch on did not restore", view, p.rules.problem)
	}

	// Edit through the ⋯ menu keeps the old version under 旧版本.
	rulesMenu(t, p, tester, "Skill actions release-notes", "编辑")
	if !p.rules.form.open || p.rules.form.body != "Use the changelog." {
		t.Fatal("edit did not load the Skill", p.rules.form, p.rules.problem)
	}
	rulesClick(t, tester, "Skill body")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("Use the changelog, newest first.")
	rulesClick(t, tester, "Save skill")
	waitRules(t, p, tester)
	view = projectSkills(t, s, recent.Workspace)
	if len(view.Skills) != 1 || len(view.Archives) != 1 || !tester.HasText("旧版本") {
		t.Fatal("edit did not keep the old version", view, p.rules.problem)
	}
	form, err := s.ProjectSkillForm(t.Context(), recent.Workspace, "release-notes")
	if err != nil || form.Body != "Use the changelog, newest first." {
		t.Fatal("edit not saved", form, err)
	}
	if _, ok := tester.Find("Enable skill " + view.Archives[0].Receipt); !ok {
		t.Fatal("old version row missing")
	}
	saveRulesScreenshot(t, tester, "04b-edited-with-old-version.png")

	// ⋯ › 停用并归档, then search narrows the list by name.
	rulesMenu(t, p, tester, "Skill actions release-notes", "停用并归档")
	if view = projectSkills(t, s, recent.Workspace); len(view.Skills) != 0 || len(view.Archives) != 2 {
		t.Fatal("archive from the menu did not move the Skill aside", view)
	}
	rulesClick(t, tester, "Search skills")
	tester.Type("nothing-like-this")
	tester.Frame()
	if !tester.HasText("没有名称或说明包含「nothing-like-this」的 Skill。") {
		t.Fatal("search did not filter", tester.Texts())
	}

	// Choosing the other project shows its own (empty) Skills.
	rulesClick(t, tester, "Rules project")
	rulesClick(t, tester, filepath.Base(older.Workspace))
	waitRules(t, p, tester)
	if p.rules.project != older.Workspace || !p.rules.picked || !tester.HasText("这个项目还没有 Skill") {
		t.Fatal("project selector did not switch", p.rules.project)
	}
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("rules page executed work")
	}
}

func TestRulesSettingsCurrentTaskSection(t *testing.T) {
	s, requests := fixture(t)
	other := savedProject(t, s, "other project task")
	task := savedProject(t, s, "current task")
	if err := s.SaveProjectSkillForm(t.Context(), task.Workspace, "", product.SkillForm{Name: "review", Description: "Review code", Body: "Check tests."}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.Workspace, "compat.json"), []byte(`{"version":1,"rules":["agents"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(task.Workspace, "AGENTS.md"), []byte("Project rule"), 0600); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.selected = task.ID
	var err error
	if p.detail, err = s.Store.Detail(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 1200)
	openRulesPage(t, p, tester)
	if p.rules.project != task.Workspace {
		t.Fatal("the current task's project is not the default", p.rules.project)
	}
	for _, text := range []string{"review", "当前任务", "在这个任务里使用项目技能", "项目规则兼容配置", filepath.Base(task.Workspace) + "（当前任务）"} {
		if !tester.HasText(text) {
			t.Fatal("task page is missing", text, tester.Texts())
		}
	}
	// The per-task switch writes only this session's setting.
	rulesClick(t, tester, "Toggle project skills")
	waitRules(t, p, tester)
	settings, err := s.SessionSettings(t.Context(), task.ID)
	if err != nil || !settings.SkillsEnabled || !p.rules.task.skillsEnabled {
		t.Fatal("task switch not saved", err, p.rules.task.problem)
	}
	if otherSettings, _ := s.SessionSettings(t.Context(), other.ID); otherSettings.SkillsEnabled {
		t.Fatal("task switch changed another task")
	}
	// Project rules: the compatibility config lists the rule files it enables.
	rulesClick(t, tester, "Compatibility configuration file")
	tester.Type("compat.json")
	rulesClick(t, tester, "Apply compatibility next turn")
	waitRules(t, p, tester)
	if p.rules.task.problem != "" || p.rules.task.compatibility != "compat.json" || !tester.HasText("AGENTS.md") || !tester.HasText("项目规则 · 显式加载") {
		t.Fatal("compatibility not applied or its rules not listed", p.rules.task.problem, tester.Texts())
	}
	saveRulesScreenshot(t, tester, "05-task-selected.png")
	// Viewing another project keeps the task's switches with the task's own project.
	rulesClick(t, tester, "Rules project")
	rulesClick(t, tester, filepath.Base(other.Workspace))
	waitRules(t, p, tester)
	if !tester.HasText("属于另一个项目") || tester.HasText("在这个任务里使用项目技能") {
		t.Fatal("another project's page showed the task's switches", tester.Texts())
	}
	saveRulesScreenshot(t, tester, "06-task-other-project.png")
	rulesClick(t, tester, "Show the current task's project")
	waitRules(t, p, tester)
	if p.rules.project != task.Workspace || !tester.HasText("在这个任务里使用项目技能") {
		t.Fatal("could not return to the task's project", p.rules.project)
	}
	rulesClick(t, tester, "Disable compatibility")
	waitRules(t, p, tester)
	if settings, err = s.SessionSettings(t.Context(), task.ID); err != nil || settings.CompatibilityFile != "" {
		t.Fatal("compatibility not disabled", err)
	}
	if s.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("rules page executed work")
	}
}

func TestRulesSettingsOpensTheSelectedTasksProject(t *testing.T) {
	s, _ := fixture(t)
	savedProject(t, s, "recent other project")
	task, err := s.Create(t.Context(), "private task", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.selected = task.ID
	if p.detail, err = s.Store.Detail(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	p.applyDetail()
	tester := ui.NewTester(workspaceStaticView(p), 1400, 1400)
	if err := workspaceTestSettingsCategory(tester, "Rules and Skills"); err != nil {
		t.Fatal(err)
	}
	waitRules(t, p, tester)
	// A private task workspace is not in the project list but is still the task's place for Skills.
	if p.pane != "settings-rules" || p.rules.project != task.Workspace || !tester.HasText("当前任务的私有工作区") || p.rules.problem != "" {
		t.Fatal("rules settings did not open the task's own workspace", p.pane, p.rules.project, p.rules.problem)
	}
	if !strings.Contains(strings.Join(tester.Texts(), "\n"), "在这个任务里使用项目技能") {
		t.Fatal("task section missing")
	}
}

func TestRulesSkillMenuRejectsChoiceAfterProjectChanges(t *testing.T) {
	s, _ := fixture(t)
	other := savedProject(t, s, "other project")
	current := savedProject(t, s, "current project")
	for _, project := range []hub.Session{current, other} {
		if err := s.SaveProjectSkillForm(t.Context(), project.Workspace, "", product.SkillForm{Name: "review", Description: "Review code", Body: project.Title}); err != nil {
			t.Fatal(err)
		}
	}
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1400, 1400)
	if err := workspaceTestSettingsCategory(tester, "Rules and Skills"); err != nil {
		t.Fatal(err)
	}
	waitRules(t, p, tester)
	if p.rules.project != current.Workspace {
		t.Fatal("rules settings did not open on the recent project", p.rules.project)
	}
	rulesClick(t, tester, "Skill actions review")
	p.chooseRulesProject(other.Workspace, true)
	waitRules(t, p, tester)
	if err := tester.ChooseMenuItem("停用并归档"); err != nil {
		t.Fatal(err)
	}
	waitRules(t, p, tester)
	for _, project := range []hub.Session{current, other} {
		if skills := projectSkills(t, s, project.Workspace); len(skills.Skills) != 1 || len(skills.Archives) != 0 {
			t.Fatal("stale choice changed a project with the same Skill name", project.Title, skills)
		}
	}
	rulesMenu(t, p, tester, "Skill actions review", "停用并归档")
	if skills := projectSkills(t, s, other.Workspace); len(skills.Skills) != 0 || len(skills.Archives) != 1 {
		t.Fatal("current choice did not archive its own Skill", skills)
	}
}

// rulesWorktreeSource is the approved Git owner of one repository with a main
// checkout and two linked worktrees; it counts every call.
type rulesWorktreeSource struct {
	root, login, spare string
	calls              *atomic.Int32
}

func (s rulesWorktreeSource) InspectDeveloperRepository(context.Context, string) (hub.DeveloperRepositoryIdentity, error) {
	s.calls.Add(1)
	return hub.DeveloperRepositoryIdentity{Path: s.root, CommonDir: filepath.Join(s.root, ".git")}, nil
}

func (s rulesWorktreeSource) ListDeveloperWorktrees(_ context.Context, id, _ string) ([]hub.DeveloperWorktree, error) {
	s.calls.Add(1)
	return []hub.DeveloperWorktree{
		{RepositoryID: id, Path: s.root, Name: filepath.Base(s.root), Branch: "main", Head: strings.Repeat("a", 40), Main: true},
		{RepositoryID: id, Path: s.login, Name: filepath.Base(s.login), Branch: "feature/login", Head: strings.Repeat("b", 40)},
		{RepositoryID: id, Path: s.spare, Name: filepath.Base(s.spare), Branch: "spare", Head: strings.Repeat("c", 40)},
	}, nil
}

// installRulesWorktreeFixture imports the repository through the real product
// services; the import itself is the only Git use it needs.
func installRulesWorktreeFixture(t *testing.T, service *product.HubService) (rulesWorktreeSource, hub.DeveloperRepository) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := rulesWorktreeSource{root: filepath.Join(base, "alva-app"), login: filepath.Join(base, "alva-app-login"), spare: filepath.Join(base, "alva-app-spare"), calls: &atomic.Int32{}}
	for _, directory := range []string{source.root, source.login, source.spare} {
		if err = os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	workspaces, err := product.NewDeveloperWorkspacesService(service.Store.(hub.DeveloperRepositoryStore), source)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := workspaces.Import(t.Context(), source.root)
	if err != nil {
		t.Fatal(err)
	}
	tabs, err := product.NewConversationTabsService(service.Store.(hub.ConversationTabStore), service.DefaultTarget, service.ComposerDrafts, workspaces)
	if err != nil {
		t.Fatal(err)
	}
	service.DeveloperWorkspaces, service.ConversationTabs = workspaces, tabs
	t.Cleanup(func() { _ = tabs.Close(context.Background()); _ = workspaces.Close(context.Background()) })
	return source, repository
}

func TestRulesSettingsWorktreeTaskManagesItsOwnCheckout(t *testing.T) {
	s := durableWorkspaceService(t)
	ordinary := savedProject(t, s, "ordinary task")
	source, repository := installRulesWorktreeFixture(t, s)
	scope := hub.WorktreeScope{RepositoryID: repository.ID, Path: source.login}
	bound := createWorkspaceDeveloperSession(t, s, scope, "rules-login")
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 1000)
	// The sidebar read the repository's worktrees once, as after expanding it,
	// then the worktree tab's task was opened.
	p.refreshWorkspaceDeveloperRepositories()
	waitWorkspace(t, p, tester, func() bool { return !p.workspaces.repositoriesLoading && len(p.workspaces.repositories) == 1 })
	p.toggleWorkspaceDeveloperRepository(repository.ID)
	waitWorkspace(t, p, tester, func() bool { return !p.workspaces.navLoading && len(p.workspaces.worktrees[repository.ID]) == 3 })
	p.navigateWorkspaceConversation(bound.Session.ID)
	waitWorkspace(t, p, tester, func() bool {
		return !p.workspaces.loading && p.selected == bound.Session.ID && p.detail.Session.ID == bound.Session.ID && p.workspaces.scope == scope
	})
	gitCalls := source.calls.Load()

	// The worktree task's own checkout is the default and is manageable.
	openRulesPage(t, p, tester)
	if p.rules.project != source.login || p.rules.problem != "" || p.rules.projectsProblem != "" {
		t.Fatal("the worktree task's checkout is not the default project", p.rules.project, p.rules.problem, p.rules.projectsProblem)
	}
	managed := filepath.Join(source.login, product.ManagedSkillDirectory)
	for _, text := range []string{"feature/login（当前任务）", "管理的目录：" + managed, "这个 Worktree 还没有 Skill", "在这个任务里使用项目技能"} {
		if !tester.HasText(text) {
			t.Fatal("worktree page is missing", text, tester.Texts())
		}
	}
	requireSettingsHelp(t, tester, "项目的说明", "这个 Worktree 自己的 .alva/skills")
	if tester.HasText("不是已保存的项目") || tester.HasText("属于另一个项目") {
		t.Fatal("the worktree task's workspace was treated as unsaved or foreign", tester.Texts())
	}

	// The selector groups saved projects and the Git repository with its
	// worktrees; a worktree without a task is not offered.
	rulesClick(t, tester, "Rules project")
	tester.Frame()
	for _, label := range []string{filepath.Base(ordinary.Workspace), repository.Name, "feature/login（当前任务）"} {
		if _, ok := tester.Find(label); !ok {
			t.Fatal("selector is missing", label, tester.Texts())
		}
	}
	for _, text := range []string{"项目 · " + ordinary.Workspace, "Git 仓库 · " + source.root, "Git 仓库 alva-app 的 Worktree · " + source.login} {
		if !tester.HasText(text) {
			t.Fatal("selector group description is missing", text, tester.Texts())
		}
	}
	if _, ok := tester.Find("spare"); ok {
		t.Fatal("a worktree without a task was offered")
	}
	saveRulesScreenshotTo(t, "ALVA_G108_SCREENSHOT_DIR", tester, "01-worktree-selector.png")
	rulesClick(t, tester, "feature/login（当前任务）")
	waitRules(t, p, tester)

	// Adding a Skill writes the worktree's own files only.
	rulesClick(t, tester, "Add skill")
	requireSettingsHelp(t, tester, "添加 Skill的说明", "保存到这个 Worktree 的 .alva/skills。")
	rulesClick(t, tester, "Skill name")
	tester.Type("login-review")
	rulesClick(t, tester, "Skill description")
	tester.Type("Review the login branch")
	rulesClick(t, tester, "Skill body")
	tester.Type("Check the session tests.")
	rulesClick(t, tester, "Save skill")
	waitRules(t, p, tester)
	if p.rules.problem != "" || !tester.HasText("已保存「login-review」，这个 Worktree 里的任务从下一轮起使用新内容。") {
		t.Fatal("worktree Skill not saved", p.rules.problem, p.rules.form.errors, tester.Texts())
	}
	if _, err := os.Stat(filepath.Join(managed, "login-review", "SKILL.md")); err != nil {
		t.Fatal("Skill not stored in the worktree's own .alva/skills", err)
	}
	for _, other := range []string{source.root, source.spare, ordinary.Workspace} {
		if _, err := os.Stat(filepath.Join(other, ".alva")); !os.IsNotExist(err) {
			t.Fatal("another checkout or project got a Skill directory", other, err)
		}
	}
	saveRulesScreenshotTo(t, "ALVA_G108_SCREENSHOT_DIR", tester, "02-worktree-skills.png")

	// The repository's main checkout is a separate project with its own Skills.
	rulesClick(t, tester, "Rules project")
	rulesClick(t, tester, repository.Name)
	waitRules(t, p, tester)
	if p.rules.project != source.root || !tester.HasText("这个仓库主目录还没有 Skill") || !tester.HasText("属于另一个 Worktree「feature/login」") {
		t.Fatal("the repository's main checkout did not show its own Skills", p.rules.project, tester.Texts())
	}
	requireSettingsHelp(t, tester, "项目的说明", "每个 Worktree 是独立的检出")
	saveRulesScreenshotTo(t, "ALVA_G108_SCREENSHOT_DIR", tester, "03-repository-main.png")
	if got := source.calls.Load(); got != gitCalls {
		t.Fatalf("the rules page called Git %d times", got-gitCalls)
	}
	if s.Runtime.HasActive() {
		t.Fatal("rules page executed work")
	}
}

func TestRulesSettingsImportedRepositoryIsAProjectWithoutTasks(t *testing.T) {
	s := durableWorkspaceService(t)
	source, repository := installRulesWorktreeFixture(t, s)
	imported := source.calls.Load()
	p := NewNativePage(s)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openRulesPage(t, p, tester)
	// An explicit import is enough: no folder task is needed and the
	// worktrees without tasks are not offered.
	if p.rules.project != source.root || tester.HasText("先添加一个项目") || !tester.HasText(repository.Name) || !tester.HasText("这个仓库主目录还没有 Skill") {
		t.Fatal("an imported repository is not a manageable project", p.rules.project, tester.Texts())
	}
	if len(p.rules.projects.Repositories) != 1 || source.calls.Load() != imported {
		t.Fatal("listing offered task-less worktrees or ran Git", p.rules.projects.Repositories, source.calls.Load())
	}
}
