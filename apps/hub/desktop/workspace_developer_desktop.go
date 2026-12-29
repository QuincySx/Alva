//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type workspaceHomeTransient struct {
	workspace    string
	pending      []workspaceComposerPendingFile
	files        []workspaceSelectedFile
	text         string
	target       hub.Target
	plan         bool
	policy       hub.PermissionPolicy
	policyScope  string
	preparations []product.ComposerPreparation
	references   []product.DraftReferenceSelection
	captured     []product.ComposerFileSelection
}

type workspaceDeveloperState struct {
	sidebarTabs               map[hub.WorktreeScope]*workspaceSidebarTabs
	sidebarTabSerial          uint64
	importOpen, importFocus   bool
	importPath, importProblem string
	importInput               ui.Handle
	repositories              []hub.DeveloperRepository
	repositoriesLoading       bool
	repositoriesEpoch         uint64
	expanded                  map[string]bool
	worktrees                 map[string][]hub.DeveloperWorktree
	navLoading                bool
	navProblem                string
	navRepository             string
	navAttempted              map[string]bool
	navProblems               map[string]string
	pendingWorktrees          map[string][]hub.DeveloperWorktree
	navEpoch                  uint64
	scope                     hub.WorktreeScope
	tabs                      hub.ConversationTabSet
	tabID                     string
	loading                   bool
	epoch                     uint64
	cancel                    context.CancelFunc
	historyOpen               bool
	historyQuery              string
	homes                     map[hub.ComposerDraftScope]workspaceHomeTransient
}

func (p *NativePage) workspaceDeveloperTab() *hub.ConversationTab {
	for i := range p.workspaces.tabs.Tabs {
		t := &p.workspaces.tabs.Tabs[i]
		if t.ID == p.workspaces.tabID && !t.Archived && !t.Unavailable {
			return t
		}
	}
	return nil
}

func (p *NativePage) workspaceDeveloperEmpty() bool {
	return p.workspaces.scope.RepositoryID != "" && p.workspaceDeveloperTab() == nil
}

func (p *NativePage) workspaceDeveloperOwns(id string) bool {
	tab := p.workspaceDeveloperTab()
	return id != "" && tab != nil && tab.SessionID == id
}

func (p *NativePage) leaveWorkspaceDeveloper() {
	s := &p.workspaces
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.epoch++
	s.scope, s.tabs, s.tabID = hub.WorktreeScope{}, hub.ConversationTabSet{}, ""
	s.loading, s.historyOpen = false, false
}

func (p *NativePage) stashWorkspaceHomeTransient() {
	p.snapshotCurrentSidebarTabs()
	if p.selected != "" || p.workspaceDeveloperEmpty() {
		return
	}
	if p.workspaces.homes == nil {
		p.workspaces.homes = make(map[hub.ComposerDraftScope]workspaceHomeTransient)
	}
	p.workspaces.homes[p.workspaceComposerDraftScope()] = workspaceHomeTransient{
		workspace: p.workspace,
		pending:   append([]workspaceComposerPendingFile(nil), p.composerFilePending[""]...),
		files:     append([]workspaceSelectedFile(nil), p.workspaceFiles[""]...),
		text:      p.model.Draft, target: workspaceHomeTarget(p.composer.target), plan: p.workspacePlanEnabled(), policy: p.workspacePermissionPolicy(), policyScope: p.homePermissionScope,
		preparations: append([]product.ComposerPreparation(nil), p.composerSelections[""]...),
		references:   append([]product.DraftReferenceSelection(nil), p.workspaceReferences[""]...),
		captured:     append([]product.ComposerFileSelection(nil), p.composerFiles[""]...),
	}
}

func (p *NativePage) restoreWorkspaceHomeTransient() {
	delete(p.drafts, "")
	delete(p.composerFiles, "")
	delete(p.composerSelections, "")
	delete(p.workspaceReferences, "")
	delete(p.composerFilePending, "")
	delete(p.workspaceFiles, "")
	p.model.Draft = ""
	p.composer.target = hub.Target{}
	delete(p.planModes, "")
	delete(p.permissionPolicies, "")
	p.homePermissionScope = ""
	var saved workspaceHomeTransient
	if !p.workspaceDeveloperEmpty() {
		saved = p.workspaces.homes[p.workspaceComposerDraftScope()]
	}
	if p.workspaces.scope.RepositoryID == "" {
		p.workspace = saved.workspace
	}
	p.model.Draft, p.drafts[""] = saved.text, saved.text
	// Only an explicit choice is kept; an unchosen home follows the new-task route.
	p.composer.target = workspaceHomeTarget(saved.target)
	if p.planModes == nil {
		p.planModes = make(map[string]bool)
	}
	p.planModes[""] = saved.plan
	if p.permissionPolicies == nil {
		p.permissionPolicies = make(map[string]hub.PermissionPolicy)
	}
	p.permissionPolicies[""] = saved.policy
	p.homePermissionScope = saved.policyScope
	if p.composerSelections == nil {
		p.composerSelections = make(map[string][]product.ComposerPreparation)
	}
	p.composerSelections[""] = saved.preparations
	if p.workspaceReferences == nil {
		p.workspaceReferences = make(map[string][]product.DraftReferenceSelection)
	}
	p.workspaceReferences[""] = saved.references
	if p.composerFiles == nil {
		p.composerFiles = make(map[string][]product.ComposerFileSelection)
	}
	p.composerFiles[""] = saved.captured
	if len(saved.pending) != 0 {
		if p.composerFilePending == nil {
			p.composerFilePending = make(map[string][]workspaceComposerPendingFile)
		}
		p.composerFilePending[""] = append([]workspaceComposerPendingFile(nil), saved.pending...)
	}
	if len(saved.files) != 0 {
		if p.workspaceFiles == nil {
			p.workspaceFiles = make(map[string][]workspaceSelectedFile)
		}
		p.workspaceFiles[""] = append([]workspaceSelectedFile(nil), saved.files...)
	}
}

func (p *NativePage) refreshWorkspaceDeveloperRepositories() {
	if p.api().DeveloperWorkspaces() == nil {
		return
	}
	s := &p.workspaces
	s.repositoriesEpoch++
	epoch := s.repositoriesEpoch
	s.repositoriesLoading, s.navProblem = true, ""
	go func() {
		values, err := p.api().DeveloperWorkspaces().Repositories(p.ctx)
		p.dispatch(func() {
			if s.repositoriesEpoch != epoch {
				return
			}
			s.repositoriesLoading = false
			if err != nil {
				s.navProblem = err.Error()
				return
			}
			s.repositories = values
			p.syncExpandedRepositoryProjects()
		})
	}()
}

func (p *NativePage) importWorkspaceDeveloperRepository() {
	if p.busy || p.api().DeveloperWorkspaces() == nil {
		return
	}
	s := &p.workspaces
	s.importOpen, s.importFocus, s.importProblem = true, true, ""
	if s.importPath == "" {
		s.importPath = p.workspace
	}
}

func (p *NativePage) confirmWorkspaceDeveloperImport() {
	s := &p.workspaces
	if p.busy || !s.importOpen || p.api().DeveloperWorkspaces() == nil {
		return
	}
	path := s.importPath
	if !filepath.IsAbs(path) || len(path) > 4096 || strings.ContainsRune(path, 0) {
		s.importProblem = "请输入 Git 仓库的绝对路径。"
		return
	}
	p.busy = true
	s.importProblem = ""
	go func() {
		repository, err := p.api().DeveloperWorkspaces().Import(p.ctx, path)
		var trees []hub.DeveloperWorktree
		if err == nil {
			trees, err = p.api().DeveloperWorkspaces().Worktrees(p.ctx, repository.ID)
		}
		p.dispatch(func() {
			p.busy = false
			if err != nil {
				s.importProblem = err.Error()
				if repository.ID != "" {
					s.importProblem = "仓库已导入，Worktree 读取失败：" + err.Error()
					p.refreshWorkspaceDeveloperRepositories()
				}
				return
			}
			s.importOpen = false
			p.acceptWorkspaceDeveloperTrees(repository.ID, trees)
			p.refreshWorkspaceDeveloperRepositories()
		})
	}()
}

// Only explicit import owns opening a repository; read receipts never change disclosure.
func (p *NativePage) acceptWorkspaceDeveloperTrees(id string, trees []hub.DeveloperWorktree) {
	p.storeWorkspaceDeveloperTrees(id, trees)
	if p.workspaces.expanded == nil {
		p.workspaces.expanded = make(map[string]bool)
	}
	p.workspaces.expanded[id] = true
	p.syncExpandedRepositoryProjects()
}

func (p *NativePage) storeWorkspaceDeveloperTrees(id string, trees []hub.DeveloperWorktree) {
	s := &p.workspaces
	if s.worktrees == nil {
		s.worktrees = make(map[string][]hub.DeveloperWorktree)
	}
	s.worktrees[id] = slices.Clone(trees)
	delete(s.pendingWorktrees, id)
}

func workspaceDeveloperAddedTrees(current, fresh []hub.DeveloperWorktree) int {
	if len(fresh) == 0 {
		return 0
	}
	known := make(map[string]bool, len(current))
	for _, tree := range current {
		known[tree.Path] = true
	}
	added := 0
	for _, tree := range fresh {
		if !known[tree.Path] {
			added++
		}
	}
	return added
}

func (p *NativePage) toggleWorkspaceDeveloperRepository(id string) {
	s := &p.workspaces
	if p.busy || p.api().DeveloperWorkspaces() == nil {
		return
	}
	if s.expanded == nil {
		s.expanded = make(map[string]bool)
	}
	// Membership distinguishes an empty, loaded snapshot from an unread repository.
	_, loaded := s.worktrees[id]
	if loaded || s.navAttempted[id] {
		s.expanded[id] = !s.expanded[id]
		p.syncExpandedRepositoryProjects()
		return
	}
	if s.navLoading {
		return
	}
	s.expanded[id] = true
	p.syncExpandedRepositoryProjects()
	p.refreshWorkspaceDeveloperWorktrees(id)
}

func (p *NativePage) refreshWorkspaceDeveloperWorktrees(id string) {
	s := &p.workspaces
	if p.busy || s.navLoading || p.api().DeveloperWorkspaces() == nil {
		return
	}
	if s.navAttempted == nil {
		s.navAttempted = make(map[string]bool)
	}
	if s.navProblems == nil {
		s.navProblems = make(map[string]string)
	}
	s.navAttempted[id] = true
	delete(s.navProblems, id)
	s.navEpoch++
	epoch := s.navEpoch
	s.navLoading, s.navRepository = true, id
	go func() {
		trees, err := p.api().DeveloperWorkspaces().Worktrees(p.ctx, id)
		p.dispatch(func() {
			if s.navEpoch != epoch {
				return
			}
			s.navLoading = false
			if err != nil {
				s.navProblems[id] = err.Error()
				return
			}
			cached, loaded := s.worktrees[id]
			if loaded && workspaceDeveloperAddedTrees(cached, trees) > 0 {
				if s.pendingWorktrees == nil {
					s.pendingWorktrees = make(map[string][]hub.DeveloperWorktree)
				}
				s.pendingWorktrees[id] = slices.Clone(trees)
				return
			}
			p.storeWorkspaceDeveloperTrees(id, trees)
		})
	}()
}

// The displayed immutable batch is captured by each UI action, so an old button
// cannot silently accept a newer snapshot the user has not seen.
func (p *NativePage) acceptWorkspaceDeveloperPending(id string, displayed []hub.DeveloperWorktree) {
	s := &p.workspaces
	if p.busy || s.navLoading || len(displayed) == 0 || !slices.Equal(s.pendingWorktrees[id], displayed) {
		return
	}
	p.storeWorkspaceDeveloperTrees(id, displayed)
}

func (p *NativePage) openWorkspaceDeveloper(scope hub.WorktreeScope, tabID string, reopen bool) {
	// Returning from another pane to the mounted conversation is a focus
	// change. Do not disable navigation or write a new revision for it.
	// Keep explicit refreshes from chat, restores and other targets on the
	// normal read path so an external tab change can still be discovered.
	s := &p.workspaces
	if !p.busy && !s.loading && !reopen && !p.sidebarShowsChat() &&
		s.scope == scope && (tabID == "" || tabID == s.tabID) {
		if tab := p.workspaceDeveloperTab(); tab != nil && tab.ID == s.tabs.ActiveTabID && tab.SessionID == p.selected {
			s.historyOpen = false
			p.revealWorkspaceConversation()
			return
		}
	}
	p.openWorkspaceDeveloperAfter(scope, tabID, reopen, nil)
}

func (p *NativePage) openWorkspaceDeveloperAfter(scope hub.WorktreeScope, tabID string, reopen bool, after func()) {
	p.openWorkspaceDeveloperTarget(scope, workspaceConversationSelection{tab: tabID, reopen: reopen}, after)
}

type workspaceConversationSelection struct {
	tab, session string
	reopen       bool
	newTab       bool
}

func (p *NativePage) openWorkspaceDeveloperTarget(scope hub.WorktreeScope, target workspaceConversationSelection, after func()) {
	if p.busy || p.api().ConversationTabs() == nil {
		return
	}
	s := &p.workspaces
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	s.cancel, s.loading = cancel, true
	s.epoch++
	epoch := s.epoch
	generation, pane := p.generation, p.pane
	go func() {
		defer cancel()
		tabs, err := p.api().ConversationTabs().Read(ctx, scope)
		if err == nil && target.newTab {
			err = appendWorkspaceConversationTab(&tabs)
		} else if err == nil && (target.tab != "" || target.session != "") {
			found := false
			for i := range tabs.Tabs {
				tab := &tabs.Tabs[i]
				if target.tab != "" && tab.ID != target.tab || target.session != "" && tab.SessionID != target.session {
					continue
				}
				found = true
				if tab.Unavailable || tab.Archived && !target.reopen {
					err = hub.ErrNotFound
					break
				}
				tab.Archived, tab.SelectedAt = false, time.Now().UnixMilli()
				tabs.ActiveTabID = tab.ID
			}
			if !found {
				err = hub.ErrNotFound
			}
		}
		if err == nil && (target.newTab || target.tab != "" || target.session != "") {
			tabs, err = p.api().ConversationTabs().Save(ctx, tabs, tabs.Revision)
		}
		p.dispatch(func() {
			if s.epoch != epoch {
				return
			}
			s.loading, s.cancel = false, nil
			if p.generation != generation || p.pane != pane {
				return
			}
			if err != nil {
				if target.session != "" && errors.Is(err, hub.ErrNotFound) {
					p.problem = "这个任务已归档或不在当前工作树中"
				} else {
					p.problem = err.Error()
				}
				return
			}
			p.showWorkspaceDeveloper(tabs)
			if target.newTab && !p.sidebarTabsOpen(scope) {
				p.toggleSidebarTabs(scope)
			}
			if after != nil {
				after()
			} else {
				p.revealWorkspaceConversation()
			}
		})
	}()
}

// A sidebar click can reselect the same tab from a different pane. Restore
// the chat without reloading its draft or disturbing a split terminal.
// Recovery and background tab updates own their own presentation.
func (p *NativePage) revealWorkspaceConversation() {
	p.showConversation()
	p.showDeckChat()
	if p.workspaceDeveloperTab() != nil {
		p.composer.editor.Focus()
	}
}

func (p *NativePage) showWorkspaceDeveloper(tabs hub.ConversationTabSet) {
	var selected string
	for _, tab := range tabs.Tabs {
		if tab.ID == tabs.ActiveTabID {
			selected = tab.SessionID
			break
		}
	}
	if p.workspaces.scope == tabs.Scope && p.workspaces.tabID == tabs.ActiveTabID && p.selected == selected {
		p.workspaces.tabs, p.workspaces.historyOpen = tabs, false
		p.snapshotCurrentSidebarTabs()
		return
	}
	modeID := hub.ModeIDCoding
	if id := p.ensureModes().service.SessionModeID(selected); id != "" {
		modeID = id
	} else if active := p.activeMode(); active.UI.Sidebar == hub.ModeSidebarWorktree {
		modeID = active.ID
	}
	if !p.activateWorkspaceMode(modeID) {
		return
	}
	p.selectSessionNavigation(selected, func() {
		p.modes.chatID = modeID
		p.workspaces.scope, p.workspaces.tabs, p.workspaces.tabID = tabs.Scope, tabs, tabs.ActiveTabID
		p.workspaces.historyOpen = false
		p.workspace = tabs.Scope.Path
		p.snapshotCurrentSidebarTabs()
	})
	if selected == "" {
		p.chat.Busy = false
	}
}

func (p *NativePage) mutateWorkspaceConversationTabs(change func(*hub.ConversationTabSet) error, target ...hub.Target) {
	s := &p.workspaces
	if p.busy || s.loading || s.scope.RepositoryID == "" || p.api().ConversationTabs() == nil {
		return
	}
	next := hub.CloneConversationTabSet(s.tabs)
	if err := change(&next); err != nil {
		p.problem = err.Error()
		return
	}
	if err := next.Validate(); err != nil {
		p.problem = err.Error()
		return
	}
	p.busy = true
	s.epoch++
	epoch := s.epoch
	go func() {
		value, err := p.api().ConversationTabs().Save(p.ctx, next, next.Revision)
		p.dispatch(func() {
			p.busy = false
			if s.epoch != epoch {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.showWorkspaceDeveloper(value)
			if len(target) > 0 && p.workspaces.tabID == value.ActiveTabID {
				p.applyQuickTarget(target[0])
				p.revealWorkspaceConversation()
			}
		})
	}()
}

func (p *NativePage) newConversationInWorktree(scope hub.WorktreeScope) {
	if p.workspaces.loading {
		return
	}
	// Append to the chosen worktree before navigation. Opening its previously
	// active session first would read an unrelated draft and transcript.
	p.openWorkspaceDeveloperTarget(scope, workspaceConversationSelection{newTab: true}, nil)
}

func (p *NativePage) newWorkspaceConversationTab() { p.newConversationWithTarget(hub.Target{}) }
func (p *NativePage) newConversationWithTarget(target hub.Target) {
	p.mutateWorkspaceConversationTabs(appendWorkspaceConversationTab, target)
}

func appendWorkspaceConversationTab(tabs *hub.ConversationTabSet) error {
	id, err := hub.NewID("conversation-")
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	tabs.Tabs = append(tabs.Tabs, hub.ConversationTab{ID: id, DraftID: hub.ConversationTabDraftID(id), Title: fmt.Sprintf("新会话 %d", len(tabs.Tabs)+1), CreatedAt: now, SelectedAt: now})
	tabs.ActiveTabID = id
	return nil
}

func (p *NativePage) selectWorkspaceConversationTab(id string) {
	p.mutateWorkspaceConversationTabs(func(tabs *hub.ConversationTabSet) error {
		for i := range tabs.Tabs {
			if tabs.Tabs[i].ID == id {
				if tabs.Tabs[i].Unavailable {
					return hub.ErrNotFound
				}
				tabs.Tabs[i].Archived, tabs.Tabs[i].SelectedAt = false, time.Now().UnixMilli()
				tabs.ActiveTabID = id
				return nil
			}
		}
		return hub.ErrNotFound
	})
}

func (p *NativePage) closeWorkspaceConversationTab(id string) {
	p.mutateWorkspaceConversationTabs(func(tabs *hub.ConversationTabSet) error {
		found := false
		for i := range tabs.Tabs {
			if tabs.Tabs[i].ID == id {
				tabs.Tabs[i].Archived, found = true, true
			}
		}
		if !found {
			return hub.ErrNotFound
		}
		if tabs.ActiveTabID == id {
			tabs.ActiveTabID = ""
			var latest int64
			for _, tab := range tabs.Tabs {
				if !tab.Archived && (tabs.ActiveTabID == "" || tab.SelectedAt >= latest) {
					tabs.ActiveTabID, latest = tab.ID, tab.SelectedAt
				}
			}
			for i := range tabs.Tabs {
				if tabs.Tabs[i].ID == tabs.ActiveTabID {
					tabs.Tabs[i].SelectedAt = time.Now().UnixMilli()
				}
			}
		}
		return nil
	})
}

// Only explicit navigation (search, notification, chooser) may restore an
// archived owner. Background list/detail updates never call this path.
func (p *NativePage) navigateWorkspaceConversation(id string) {
	p.navigateWorkspaceConversationAfter(id, nil)
}

func (p *NativePage) navigateWorkspaceConversationAfter(id string, after func()) {
	if p.busy {
		return
	}
	if p.api().ConversationTabs() == nil {
		p.selectSession(id)
		if after != nil && p.selected == id {
			after()
		}
		return
	}
	s := &p.workspaces
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	s.cancel = cancel
	s.epoch++
	epoch := s.epoch
	s.loading = true
	generation, pane := p.generation, p.pane
	go func() {
		defer cancel()
		scope, tab, err := p.api().ConversationTabs().LookupSession(ctx, id)
		p.dispatch(func() {
			if s.epoch != epoch {
				return
			}
			s.loading, s.cancel = false, nil
			if p.generation != generation || p.pane != pane {
				return
			}
			if errors.Is(err, hub.ErrNotFound) || errors.Is(err, engine.ErrUnsupported) {
				p.selectSession(id)
				if after != nil && p.selected == id {
					after()
				}
				return
			}
			if err != nil {
				p.problem = err.Error()
				p.pendingAround = 0 // a jump that never navigated must not land on the next selection
				return
			}
			p.openWorkspaceDeveloperAfter(scope, tab.ID, true, after)
		})
	}()
}

func (p *NativePage) workspaceDeveloperRows() []workspaceNavigationRow {
	if p.api().DeveloperWorkspaces() == nil {
		return nil
	}
	s := &p.workspaces
	var rows []workspaceNavigationRow
	if s.repositoriesLoading && len(s.repositories) == 0 {
		rows = append(rows, workspaceNavigationRow{kind: "status", key: "repositories-loading", label: "正在读取仓库…"})
	}
	if s.navProblem != "" {
		rows = append(rows, workspaceNavigationRow{kind: "repository-error", key: "repositories-error", label: s.navProblem + " · 重试"})
	}
	query := strings.ToLower(p.sessionQuery)
	for _, repo := range s.repositories {
		if query != "" && !strings.Contains(strings.ToLower(repo.Name+" "+repo.Path), query) {
			continue
		}
		rows = append(rows, workspaceNavigationRow{kind: "repository", key: "repository:" + repo.ID, label: repo.Name, repository: repo})
		if !s.expanded[repo.ID] {
			continue
		}
		for _, tree := range s.worktrees[repo.ID] {
			label := tree.Branch
			if label == "" {
				label = tree.Name
			}
			rows = append(rows, workspaceNavigationRow{kind: "worktree", key: "worktree:" + repo.ID + ":" + tree.Path, label: label, worktree: tree})
			rows = append(rows, p.sidebarTabRows(hub.WorktreeScope{RepositoryID: repo.ID, Path: tree.Path})...)
		}
	}
	return rows
}

// A committed first-Send identity survives a later route/settings failure.
// Only another explicit Send retries its retained intent, through the same
// product gates; it never creates another session or replays a failed Turn.
func (p *NativePage) retryWorkspaceConversationOptions() bool {
	if !p.workspaceDeveloperOwns(p.selected) || p.api().ComposerDrafts() == nil {
		return false
	}
	scope := p.workspaceComposerDraftScope()
	e := p.durableDrafts.entries[scope]
	if e == nil || e.local.Options == nil {
		return false
	}
	if p.busy {
		return true
	}
	options := hub.CloneComposerDraft(e.local).Options
	if err := p.api().ValidateTarget(options.Target); err != nil {
		p.problem = err.Error()
		return true
	}
	prompt, err := p.model.Prompt()
	if err != nil {
		p.problem = err.Error()
		return true
	}
	id, generation, version := p.selected, p.generation, e.version
	current := p.workspaceComposerTarget()
	preparations, references, files := p.captureWorkspaceSelections(), p.captureWorkspaceReferences(), p.captureWorkspaceComposerFiles()
	p.busy = true
	go func() {
		var err error
		if hub.RouteKey(current) != hub.RouteKey(options.Target) {
			_, err = p.api().SwitchTarget(p.ctx, id, options.Target, "Retry explicit worktree first-Send selection")
		}
		// A tier choice ends Plan, so it is saved first; Plan keeps the tier.
		if err == nil {
			err = p.api().SetPermissionPolicy(p.ctx, id, options.PermissionPolicy, options.PermissionPolicy == hub.PermissionFull)
		}
		if err == nil {
			err = p.api().SetPlanMode(p.ctx, id, options.PlanMode)
		}
		p.dispatch(func() {
			p.busy = false
			if p.selected != id || p.generation != generation {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			value, captureErr := p.captureWorkspaceDurableDraft()
			if captureErr != nil {
				p.problem = captureErr.Error()
				return
			}
			unchanged := e.version == version && value.Text == prompt
			value.Options = nil
			e.version++
			e.local, e.dirty = value, true
			copyVersion := e.version
			p.busy, p.chat.Busy = true, true
			p.queueWorkspaceDraftSave(scope, value, copyVersion, func(saved hub.ComposerDraft, saveErr error) {
				if saveErr != nil {
					p.busy, p.chat.Busy, p.problem = false, false, saveErr.Error()
					return
				}
				token := workspaceDraftSubmission{valid: true, scope: scope, version: version}
				if unchanged {
					token.version, token.revision = copyVersion, saved.Revision
				}
				homeVersion := copyVersion
				if home := p.durableDrafts.entries[p.workspaceLinkedHomeScope(id)]; home != nil {
					homeVersion = home.version
				}
				p.completeWorkspaceDraftTransfer(saved, homeVersion, func(moveErr error) {
					if moveErr != nil {
						p.busy, p.chat.Busy, p.problem = false, false, moveErr.Error()
						return
					}
					p.detail = hub.Detail{}
					p.busy = false
					p.scheduleWorkspaceFirstSend(id, prompt, preparations, references, files, token)
				})
			})
		})
	}()
	return true
}

func (p *NativePage) clearWorkspaceConversationOptions() {
	if !p.workspaceDeveloperOwns(p.selected) {
		return
	}
	if e := p.durableDrafts.entries[p.workspaceComposerDraftScope()]; e != nil && e.local.Options != nil {
		e.local.Options = nil
		e.version++
		e.dirty = true
	}
}
