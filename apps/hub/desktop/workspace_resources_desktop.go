//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/viewstate"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

type workspaceResourceSession struct {
	layout                  *viewstate.Binding
	groups                  map[string]*workspaceResourceSession
	batching                bool
	parked                  []hub.WorkspaceTab // Included in the durable view while another window displays them.
	detached                bool
	view                    hub.WorkspaceView
	loaded, loading, saving bool
	changed, saved          uint64
	problem                 string
	scroll                  map[string]*ui.ScrollState
	cancel                  context.CancelFunc
}

type workspaceResourceDrag struct{ session, tab string }

// workspaceProjectFilesRequest is valid only for the selection that made it.
type workspaceProjectFilesRequest struct {
	session, project string
	generation       uint64
}

type workspaceResourcesState struct {
	layouts  *viewstate.Store
	focusTab string
	// Keyboard focus wins over the last pointer hit on a non-focusable surface.
	shellFocus, panelFocus, panelPointer bool
	mediaPreviewTab                      string
	session                              string
	sessions                             map[string]*workspaceResourceSession
	page                                 product.WorkspaceResourcePage
	loading                              bool
	openRequested                        bool
	emptyOpen                            bool
	suppressed                           bool // Explicit advanced navigation hides, but does not close, saved tabs.
	problem, query                       string
	tabNotice                            string
	reveal                               string
	popout                               string
	epoch                                uint64
	cancel                               context.CancelFunc
	resize                               workspaceSplitterState
	raw, metadata     bool
	find, findFocus   bool
	findQuery         string
	findCaseSensitive bool
	findIndex         int
	findTotal         int
	findJumpPending   bool
	gotoOpen          bool
	gotoFocus         bool
	gotoQuery         string
	codeWrap          bool
	codeFormatted     bool
	decodeOpen        bool
	decodeSelected    int
	decodeResults     []decodedPayload
	decodeEditor      *editor.State
	decodeEditorText  string
	markdown          markdown.Options
	// A path jump first resolves the file, then waits for the tab view if needed.
	pathOpen *workspacePathOpen
	pending  *workspacePendingResource
	// projectFiles is a sidebar 「项目文件」 request waiting for its task's
	// Detail: the files tab binds the task's active branch.
	projectFiles workspaceProjectFilesRequest
	// toolDiff views the active "tool-diff" page; notFound marks a read that
	// found no such source in scope (a tool call no longer in history).
	toolDiff               *editor.DiffState
	toolFile, toolFragment int
	notFound               bool
	activity               workspaceResourceActivity
	// code views the loaded range as code (workspaceResourceCode), built
	// again when the range's text or name changes.
	code               *editor.State
	codeText, codeName string
	codeLine           int // One-based, only until an explicit source jump is shown.
	codeScrollPending  bool
	codeScrollY        float64
	files              map[string]*workspaceFileTree
	filePages          map[string]workspaceFileRead
	fileImage          workspaceFileImage
	document           *workspaceDocumentView
	fileMode           int
	recentImages       workspaceImageCache
	fileRefresh        workspaceFileFreshness
	fileMedia          workspaceFileMediaState
	fileChanges        workspaceFileChangesState
	gitPinned          workspaceGitPinnedState
}

func (p *NativePage) workspaceResourceSession() *workspaceResourceSession {
	if p.resources.session != p.selected {
		return nil
	}
	return p.resources.sessions[p.selected]
}

func (p *NativePage) workspaceActiveResource() *hub.WorkspaceTab {
	s := p.workspaceResourceSession()
	if s == nil {
		return nil
	}
	for i := range s.view.Tabs {
		if s.view.Tabs[i].ID == s.view.Active {
			return &s.view.Tabs[i]
		}
	}
	return nil
}

func (p *NativePage) selectWorkspaceResources(id string) {
	p.observeWorkspaceResources()
	p.closeWorkspaceResources()
	if p.resources.session != id {
		p.releaseDockReaders()
		p.cancelWorkspaceResourceOpen()
		p.resetWorkspacePanels(true)
		if s := p.resources.sessions[p.resources.session]; s != nil && s.cancel != nil {
			s.cancel()
			delete(p.resources.sessions, p.resources.session)
		}
		p.resources.popout = ""
	}
	p.resources.session = id
	p.resources.openRequested = false
	p.resources.emptyOpen, p.resources.suppressed = false, p.pane != ""
	if id == "" || p.api().WorkspaceViews() == nil {
		return
	}
	if p.resources.sessions == nil {
		p.resources.sessions = make(map[string]*workspaceResourceSession)
	}
	if s := p.resources.sessions[id]; s != nil && s.loaded {
		if !s.view.Collapsed {
			p.loadWorkspaceResource()
		}
		return
	}
	p.reloadWorkspaceResources()
}

// A desktop profile owns its layout, including across windows. Only the
// local desktop uses the on-disk profile and imports pre-split geometry.
func desktopPanelLayouts(dir string) *viewstate.Store {
	if dir != "" {
		dir = filepath.Join(dir, "desktop-core")
	}
	return viewstate.New(dir, dir != "")
}

func (p *NativePage) panelLayouts() *viewstate.Store {
	slot := &p.resources.layouts
	if p.resourceWindows != nil {
		slot = &p.resourceWindows.layouts
	}
	if *slot == nil {
		dir := ""
		if p.client == nil && p.Service != nil {
			dir = p.Service.DataDirectory
		}
		*slot = desktopPanelLayouts(dir)
	}
	return *slot
}

func (p *NativePage) reloadWorkspaceResources() {
	id := p.selected
	if id == "" || p.api().WorkspaceViews() == nil {
		return
	}
	if p.resources.sessions == nil {
		p.resources.sessions = make(map[string]*workspaceResourceSession)
	}
	old := p.resources.sessions[id]
	if old != nil && (old.saving || old.loading) {
		return
	}
	p.releaseDockReaders()
	p.closeWorkspaceResources()
	p.resources.session = id
	p.resetWorkspacePanels(false)
	s := &workspaceResourceSession{view: hub.WorkspaceView{SessionID: id}, loading: true, scroll: make(map[string]*ui.ScrollState)}
	s.layout = p.panelLayouts().Bind()
	ctx, cancel := context.WithCancel(p.ctx)
	s.cancel = cancel
	p.resources.sessions[id] = s
	go func() {
		value, err := s.layout.Read(ctx, p.api().WorkspaceViews(), id)
		p.dispatch(func() {
			cancel()
			if p.resources.sessions[id] != s {
				return
			}
			s.cancel = nil
			s.loading = false
			if err != nil {
				s.problem = workspaceResourceProblem(err, "无法读取资料栏位置：")
				if p.selected == id && p.resources.session == id {
					p.cancelWorkspaceResourceOpen()
				}
				return
			}
			s.view, s.loaded = value, true
			s.restoreGroups()
			if p.selected == id && p.resources.session == id {
				p.resources.reveal = s.view.Active
			}
			for _, tab := range s.view.Tabs {
				s.scroll[tab.ID] = &ui.ScrollState{X: tab.ScrollX, Y: tab.ScrollY}
			}
			if p.selected == id && p.resources.session == id && p.resources.openRequested {
				p.resources.openRequested = false
				p.openWorkspaceResources()
				p.openPendingWorkspaceResource(id)
				return
			}
			if p.selected == id && p.resources.session == id && !value.Collapsed {
				p.loadWorkspaceResource()
			}
		})
	}()
}

func (p *NativePage) saveWorkspaceResources(s *workspaceResourceSession) {
	if s == nil || !s.loaded || s.saving || s.problem != "" || s.changed == s.saved || p.api().WorkspaceViews() == nil {
		return
	}
	if s.batching {
		return
	}
	if p.dockParent != nil {
		parent := p.dockParent
		home := parent.resources.sessions[s.view.SessionID]
		if home != nil && home.groups[p.dockSide] == s {
			s.saved = s.changed
			home.changed++
			parent.saveWorkspaceResources(home)
		}
		return
	}
	if s.detached {
		s.saved = s.changed
		if p.resourceWindows != nil {
			p.resourceWindows.updateParkedTabs(s)
		}
		return
	}
	s.saving = true
	version := s.changed
	view := s.durableView()
	go func() {
		value, err := s.layout.Save(context.Background(), p.api().WorkspaceViews(), view)
		p.dispatch(func() {
			s.saving = false
			if err != nil {
				s.problem = workspaceResourceProblem(err, "")
				return
			}
			s.view.Revision = value.Revision
			s.saved = version
			p.saveWorkspaceResources(s)
		})
	}()
}

func (p *NativePage) changedWorkspaceResources() {
	s := p.workspaceResourceSession()
	if s == nil {
		return
	}
	s.changed++
	p.saveWorkspaceResources(s)
}

func (p *NativePage) observeWorkspaceResources() {
	for _, panel := range p.resourcePanels {
		if !panel.disabled && panel.observe != nil {
			panel.observe()
		}
	}
	if p.resources.loading || p.resources.problem != "" {
		return
	}
	s := p.workspaceResourceSession()
	tab := p.workspaceActiveResource()
	if s == nil || tab == nil {
		return
	}
	if p.workspaceActiveFilePreview() != nil && p.resources.code != nil && !p.resources.codeScrollPending {
		if scroll := s.scroll[tab.ID]; scroll != nil {
			scroll.Y = float32(p.resources.code.ScrollY())
		}
	}
	if scroll := s.scroll[tab.ID]; tab.Kind != "files" && scroll != nil && (tab.ScrollX != scroll.X || tab.ScrollY != scroll.Y) {
		tab.ScrollX, tab.ScrollY = scroll.X, scroll.Y
		p.changedWorkspaceResources()
	}
}

func (p *NativePage) prepareWorkspaceResourcesClose() bool {
	for _, g := range p.dockReaders {
		g.observeWorkspaceResources()
	}
	p.observeWorkspaceResources()
	for _, s := range p.resources.sessions {
		if s.saving {
			return true
		}
	}
	return false
}

func (p *NativePage) closeWorkspaceResources() {
	for _, panel := range p.resourcePanels {
		if panel.stop != nil {
			panel.stop()
		}
	}
	p.closeWorkspaceResourcePage()
}

func (p *NativePage) closeWorkspaceResourcePage() {
	p.clearWorkspaceDocument()
	p.resources.fileMedia.reset()
	p.resources.fileRefresh.stop()
	p.resources.fileMode = 0
	if p.resources.cancel != nil {
		p.resources.cancel()
		p.resources.cancel = nil
	}
	p.resources.epoch++
	p.resources.page = product.WorkspaceResourcePage{}
	p.resources.problem, p.resources.query = "", ""
	p.resources.tabNotice = ""
	p.resources.loading = false
	p.resources.raw, p.resources.metadata = false, false
	p.resources.closeFileFind()
	p.resources.gotoOpen, p.resources.gotoFocus, p.resources.gotoQuery = false, false, ""
	p.resources.codeFormatted = false
	p.resources.decodeOpen, p.resources.decodeSelected = false, 0
	p.resources.decodeResults, p.resources.decodeEditor, p.resources.decodeEditorText = nil, nil, ""
	p.resources.markdown = markdown.Options{}
	p.resources.toolDiff, p.resources.notFound = nil, false
	p.resources.toolFile, p.resources.toolFragment = 0, 0
	p.resources.code, p.resources.codeText, p.resources.codeName = nil, "", ""
	p.resources.codeScrollPending = false
	p.resources.codeLine = 0
	p.resources.resize.dragging = false
}

func (p *NativePage) openWorkspaceResources() {
	if p.selected == "" || p.api().WorkspaceViews() == nil {
		return
	}
	p.resources.suppressed = false
	if p.resources.session != p.selected {
		p.selectWorkspaceResources(p.selected)
	}
	s := p.workspaceResourceSession()
	if s == nil {
		p.reloadWorkspaceResources()
		s = p.workspaceResourceSession()
	}
	if s == nil || !s.loaded {
		p.resources.openRequested = true
		return
	}
	if s.view.Collapsed || s.view.Revision == 0 && len(s.view.Tabs) == 0 && s.changed == 0 {
		s.view.Collapsed = false
		p.changedWorkspaceResources()
	}
	p.loadWorkspaceResource()
}

func (p *NativePage) toggleWorkspaceResources() {
	if p.selected == "" {
		return
	}
	if p.workspaceResourcesVisible() {
		p.collapseWorkspaceResources()
		return
	}
	p.openWorkspaceResources()
}

func (p *NativePage) collapseWorkspaceResources() {
	p.cancelWorkspaceResourceOpen()
	p.resources.emptyOpen = false
	p.observeWorkspaceResources()
	s := p.workspaceResourceSession()
	p.resources.openRequested = false
	p.closeWorkspaceResources()
	if s == nil {
		return
	}
	if !s.loaded {
		if s.cancel != nil {
			s.cancel()
		}
		delete(p.resources.sessions, p.selected)
		return
	}
	s.view.Collapsed = true
	p.changedWorkspaceResources()
}

func (p *NativePage) workspaceResourceSame(a, b hub.WorkspaceTab) bool {
	if match := p.resourcePanels.view(a.Kind).match; match != nil && match(a, b) {
		return true
	}
	if a.Kind == "tool-diff" && b.Kind == a.Kind && a.ChildPath[0] == 0 && b.ChildPath[0] == 0 {
		return a.URI == b.URI // one diff tab per tool call, whichever branch opened it
	}
	if (a.Kind == "command-output" || a.Kind == "tool-diff") && b.Kind == a.Kind {
		return a.BranchID == b.BranchID && a.URI == b.URI && a.Cursor == b.Cursor && a.ChildPath == b.ChildPath
	}
	if a.Kind == "git-diff" && b.Kind == "git-diff" {
		// Engine branches of the same task share its Git worktree.
		return a.GitDiff != nil && b.GitDiff != nil && a.GitDiff.Path == b.GitDiff.Path && a.GitDiff.Side == b.GitDiff.Side
	}
	if a.Kind != b.Kind || a.BranchID != b.BranchID || a.URI != b.URI || a.TeamID != b.TeamID || a.WorkerID != b.WorkerID || a.TaskID != b.TaskID {
		return false
	}
	if a.File == nil || b.File == nil {
		return a.File == nil && b.File == nil
	}
	return *a.File == *b.File
}

func (p *NativePage) openWorkspaceResource(tab hub.WorkspaceTab) {
	p.openWorkspaceResourceTab(tab, true)
}

func (p *NativePage) openWorkspaceResourceTab(tab hub.WorkspaceTab, activate bool) *hub.WorkspaceTab {
	s := p.workspaceResourceSession()
	if s == nil || !s.loaded {
		return nil
	}
	if activate {
		p.cancelWorkspaceResourceOpen()
	}
	p.resources.suppressed = false
	if p.dockParent == nil && !s.detached {
		for side, group := range s.groups {
			for i, open := range group.view.Tabs {
				if p.workspaceResourceSame(open, tab) {
					g := p.dockReader(side)
					if g == nil {
						return nil
					}
					if activate {
						g.activateWorkspaceResource(open.ID)
						g.resources.focusTab = open.ID
					}
					return &group.view.Tabs[i]
				}
			}
		}
		for _, parked := range s.parked {
			if p.workspaceResourceSame(parked, tab) && p.openResourceWindow != nil {
				if activate {
					_ = p.openResourceWindow(p.selected, parked)
				}
				return nil
			}
		}
	}
	p.observeWorkspaceResources()
	for i, open := range s.view.Tabs {
		if p.workspaceResourceSame(open, tab) {
			if reopen := p.resourcePanels.view(open.Kind).reopen; reopen != nil && reopen(&s.view.Tabs[i], tab) {
				p.changedWorkspaceResources()
			}
			if open.Kind == "tool-diff" && tab.Cursor > open.Cursor {
				// A later event of the same call moved its committed position.
				s.view.Tabs[i].Cursor = tab.Cursor
				p.changedWorkspaceResources()
			}
			if s.view.Collapsed {
				s.view.Collapsed = false
				p.changedWorkspaceResources()
			}
			if activate {
				p.activateWorkspaceResource(open.ID)
			}
			return &s.view.Tabs[i]
		}
	}
	if p.workspaceOpenTabCount(s) >= 12 {
		message := "最多打开 12 个资料标签，请先关闭一个。"
		if tree := p.workspaceActiveFileTree(); tree != nil && (tab.Kind == "file" || tab.Kind == "git-file") {
			tree.notice = message
		} else {
			p.resources.tabNotice = message
		}
		return nil
	}
	id, err := hub.NewID("view-")
	if err != nil {
		p.resources.problem = workspaceResourceProblem(err, "无法打开资料：")
		return nil
	}
	tab.ID = id
	if s.detached && p.resourceWindows != nil {
		if owner := p.resourceWindows.resourceReturnTarget(p); owner != nil {
			if home := owner.resources.sessions[s.view.SessionID]; home != nil && home.loaded {
				if len(home.view.Tabs)+len(home.parked) >= 12 {
					p.resources.tabNotice = "最多打开 12 个资料标签，请先关闭一个。"
					return nil
				}
				home.parked = append(home.parked, tab)
				home.changed++
				owner.saveWorkspaceResources(home)
			}
		}
	}
	s.view.Tabs = append(s.view.Tabs, tab)
	s.scroll[id] = &ui.ScrollState{X: tab.ScrollX, Y: tab.ScrollY}
	s.view.Collapsed = false
	if activate {
		p.activateWorkspaceResource(id)
	} else {
		p.changedWorkspaceResources()
	}
	return &s.view.Tabs[len(s.view.Tabs)-1]
}

func (p *NativePage) activateWorkspaceResource(id string) {
	s := p.workspaceResourceSession()
	if s == nil {
		return
	}
	found := false
	for _, tab := range s.view.Tabs {
		found = found || tab.ID == id
	}
	if !found {
		return
	}
	p.cancelWorkspaceResourceOpen()
	p.observeWorkspaceResources()
	changed := s.view.Active != id
	s.view.Active = id
	p.resources.reveal = id
	if changed {
		p.changedWorkspaceResources()
	}
	p.loadWorkspaceResource()
}

func (p *NativePage) closeWorkspaceResource(id string) {
	p.closeWorkspaceResourceTabs(func(tab hub.WorkspaceTab) bool { return tab.ID == id })
}

// Commit one tab selection after every removed tab has released its view state.
func (p *NativePage) closeWorkspaceResourceTabs(remove func(hub.WorkspaceTab) bool) {
	s := p.workspaceResourceSession()
	if s == nil {
		return
	}
	p.observeWorkspaceResources()
	kept := make([]hub.WorkspaceTab, 0, len(s.view.Tabs))
	var removed []string
	nextActive := -1
	for _, tab := range s.view.Tabs {
		if !remove(tab) {
			kept = append(kept, tab)
			continue
		}
		if tab.ID == s.view.Active {
			nextActive = len(kept)
		}
		removed = append(removed, tab.ID)
	}
	if len(removed) == 0 {
		return
	}
	s.view.Tabs = kept
	p.resources.tabNotice = ""
	for _, id := range removed {
		if s.detached && p.resourceWindows != nil {
			p.resourceWindows.releaseClosedTab(p, s.view.SessionID, id)
		}
		delete(s.scroll, id)
		for _, panel := range p.resourcePanels {
			if panel.forget != nil {
				panel.forget(id)
			}
		}
	}
	if nextActive >= 0 {
		p.cancelWorkspaceResourceOpen()
		if len(kept) == 0 {
			s.view.Active = ""
			s.view.Focused = false
			p.closeWorkspaceResources()
		} else {
			s.view.Active = kept[min(nextActive, len(kept)-1)].ID
			p.resources.reveal = s.view.Active
			p.loadWorkspaceResource()
		}
	}
	p.changedWorkspaceResources()
}

func (p *NativePage) moveWorkspaceResourceTab(id string, delta int) {
	s := p.workspaceResourceSession()
	if s == nil {
		return
	}
	for i, tab := range s.view.Tabs {
		if tab.ID == id && i+delta >= 0 && i+delta < len(s.view.Tabs) {
			p.reorderWorkspaceResource(workspaceResourceDrag{p.selected, tab.ID}, s.view.Tabs[i+delta].ID)
			return
		}
	}
}

func (p *NativePage) reorderWorkspaceResource(source workspaceResourceDrag, target string) {
	s := p.workspaceResourceSession()
	if s == nil || source.session != p.selected || source.tab == target {
		return
	}
	from, to := -1, -1
	for i, tab := range s.view.Tabs {
		if tab.ID == source.tab {
			from = i
		}
		if tab.ID == target {
			to = i
		}
	}
	if from < 0 || to < 0 {
		return
	}
	tab := s.view.Tabs[from]
	if from < to {
		copy(s.view.Tabs[from:to], s.view.Tabs[from+1:to+1])
	} else {
		copy(s.view.Tabs[to+1:from+1], s.view.Tabs[to:from])
	}
	s.view.Tabs[to] = tab
	p.resources.reveal = tab.ID
	p.changedWorkspaceResources()
}

func (p *NativePage) loadWorkspaceResource() {
	tab := p.workspaceActiveResource()
	if tab == nil || p.api().WorkspaceViews() == nil {
		return
	}
	p.closeWorkspaceResources()
	if p.resourcePanels.unavailable(tab.Kind) {
		return
	}
	if load := p.resourcePanels.view(tab.Kind).load; load != nil {
		load(tab)
		return
	}
	id, location := p.selected, *tab
	ctx, cancel := context.WithCancel(p.ctx)
	p.resources.cancel = cancel
	p.resources.loading = true
	p.resources.query = location.Query
	epoch := p.resources.epoch
	go func() {
		page, err := p.api().WorkspaceResource(ctx, id, location)
		p.dispatch(func() {
			if p.resources.epoch != epoch || p.selected != id || p.resources.session != id {
				return
			}
			current := p.workspaceActiveResource()
			if current == nil || current.ID != location.ID {
				return
			}
			p.resources.loading = false
			p.resources.cancel = nil
			cancel()
			if err != nil {
				p.resources.problem = workspaceResourceProblem(err, "无法读取这项资料：")
				p.resources.notFound = errors.Is(err, hub.ErrNotFound)
				return
			}
			p.resources.page = page
			if current.HighWater == 0 && page.HighWater != 0 {
				current.HighWater = page.HighWater
				p.changedWorkspaceResources()
			}
		})
	}()
}

func (p *NativePage) pinnedPanels() hub.PinnedPanels {
	if p.api().Preferences() == nil || p.resources.popout != "" || p.dockParent != nil {
		return ""
	}
	return p.api().Preferences().Snapshot().PinnedPanels
}
func (p *NativePage) hasPinnedPanel() bool {
	pins := p.pinnedPanels()
	if pins == "" {
		return false
	}
	for _, entry := range p.resourcePanels.entries() {
		if pins.Contains(entry.kind) {
			return true
		}
	}
	return false
}

func (p *NativePage) workspaceResourcesVisible() bool {
	if p.resources.suppressed {
		return false
	}
	if p.selected == "" || p.api().WorkspaceViews() == nil {
		return p.resources.emptyOpen
	}
	s := p.workspaceResourceSession()
	return s != nil && (s.loaded && !s.view.Collapsed && (len(s.view.Tabs) > 0 || s.view.Revision > 0 || s.changed > 0 || p.hasPinnedPanel()) || p.resources.openRequested && !s.loaded)
}

func (p *NativePage) workspaceResourcesFullWidth() bool {
	return p.resources.popout != "" && p.workspaceResourceSession() != nil && p.workspaceResourcesVisible()
}

// openWorkspaceProjectFiles answers the sidebar 「项目文件」 row with the right
// pane's project files tab, the same tab the 「+」 menu opens. The tab binds a
// task's active branch, so it uses the current task when it belongs to the
// project and otherwise selects the project's most recent listed task; it
// never asks to choose a task.
func (p *NativePage) openWorkspaceProjectFiles(project, latest string) {
	if project == "" || p.busy || p.api().WorkspaceViews() == nil {
		return
	}
	id := latest
	// A selected worktree tab already identifies its owning directory while
	// its Detail is still loading. Do not jump to a sibling task in that gap.
	if p.selected != "" && (p.detail.Session.ID == p.selected && p.detail.Session.Workspace == project ||
		p.workspaceDeveloperOwns(p.selected) && p.workspaces.scope.Path == project) {
		id = p.selected
	}
	if id == "" {
		return
	}
	open := func() {
		if p.selected != id {
			return
		}
		if p.pane != "" {
			p.setPane("")
		}
		p.resources.projectFiles = workspaceProjectFilesRequest{session: id, project: project, generation: p.generation}
		p.openPendingWorkspaceProjectFiles(id, p.generation)
	}
	if p.selected == id {
		open()
		return
	}
	p.navigateWorkspaceConversationAfter(id, open)
}

// openPendingWorkspaceProjectFiles opens a waiting 「项目文件」 request once its
// task's Detail names the active branch. Another selection or generation
// never matches it; leaving the conversation for another pane drops it.
func (p *NativePage) openPendingWorkspaceProjectFiles(id string, generation uint64) {
	request := p.resources.projectFiles
	if request.session == "" || request.session != id || request.generation != generation || !p.workspaceNavigationDetailReady() {
		return
	}
	p.resources.projectFiles = workspaceProjectFilesRequest{}
	if p.pane != "" || p.detail.Session.Workspace != request.project {
		return
	}
	// The matching Detail is what resolves the terminal group. A split
	// terminal stays open, but a single-column terminal must reveal the chat.
	p.showDeckChat()
	p.openToolResource(hub.WorkspaceTab{Kind: "files", Title: "项目文件", BranchID: p.detail.Session.ActiveBranchID})
}

type workspaceResourceEntryScope struct {
	session, branch string
	generation      uint64
}

func (p *NativePage) workspaceResourceEntryScope() workspaceResourceEntryScope {
	s := p.workspaceResourceSession()
	if s == nil || !s.loaded || !p.workspaceResourcesVisible() || p.detail.Session.ID != p.selected {
		return workspaceResourceEntryScope{}
	}
	return workspaceResourceEntryScope{p.selected, p.detail.Session.ActiveBranchID, p.generation}
}

func (p *NativePage) openWorkspaceResourceEntry(scope workspaceResourceEntryScope, entry workspacePanelEntry) {
	if scope.branch != "" && scope == p.workspaceResourceEntryScope() && entry.isAvailable() {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: entry.kind, Title: entry.title, BranchID: scope.branch})
	}
}

func (p *NativePage) buildWorkspaceResourceMenu(m *ui.Menu) {
	scope := p.workspaceResourceEntryScope()
	if scope.branch == "" {
		return
	}
	key := fmt.Sprintf("%s\x00%d\x00%s\x00", scope.session, scope.generation, scope.branch)
	for _, entry := range p.resourcePanels.entries() {
		if m.Item(entry.title).ID(key + entry.kind).Chosen() {
			p.openWorkspaceResourceEntry(scope, entry)
		}
	}
}

func (p *NativePage) buildWorkspaceResourceLauncher(c *ui.Context) {
	const launcherWidth = 208
	scope := p.workspaceResourceEntryScope()
	ui.Column(c.Key("resource-launcher")).Label("Resource empty state").Grow(1).MinHeight(0).FillWidth().Padding(theme.Space4).Center().Children(func() {
		ui.Scroll(c).Label("Resource tools").Width(launcherWidth).MaxWidthPercent(100).MinHeight(0).Shrink(1).Children(func() {
			ui.Column(c).FillWidth().Gap(theme.Space1).Children(func() {
				for _, entry := range p.resourcePanels.entries() {
					row := kit.ListRow(c, entry.title, kit.ListRowProps{
						Key: entry.kind, Disabled: scope.branch == "",
						Leading: func() { kit.Icon(c, entry.icon, kit.IconProps{Tone: kit.ToneSecondary}) },
						OnClick: func() { p.openWorkspaceResourceEntry(scope, entry) },
					})
					if !row.IsDisabled() && row.Hovered() {
						// The plain ListRow hover matches the resource surface.
						row.Background(workspacePalette(c).hover)
					}
				}
			})
		})
	})
}

func (p *NativePage) buildWorkspaceResources(c *ui.Context, split bool) {
	if !p.workspaceResourcesVisible() {
		return
	}
	s := p.workspaceResourceSession()
	width, _ := c.Size()
	panel := ui.Column(c.Key("resource-workspace")).Label("Resource workspace").FillHeight().MinWidth(0).Gap(workspaceHeaderGap)
	p.resources.panelFocus = panel.FocusWithin()
	panel.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown {
			p.resources.panelPointer = true
		}
	})
	if !split {
		panel.Grow(1).FillWidth().Transition(workspacePaneTransition())
	} else {
		preferred := float32(0)
		if s != nil {
			preferred = s.view.Width
		}
		panelWidth := p.workspaceResourceWidth(preferred, width)
		panel.Width(panelWidth).Shrink(0).Transition(ui.ElementTransition{
			Duration: workspacePaneMotionDuration, Position: true, Size: true,
			Enter: &ui.Motion{X: panelWidth, Collapse: true, Opacity: 1},
			Exit:  &ui.Motion{X: panelWidth, Collapse: true, Opacity: 0},
		})
	}
	panel.Children(func() {
		if s != nil && split {
			p.buildWorkspaceResourceResize(c, s, width)
		}
		workspaceColumnToolbar(c, "resource-header", "Resource header", workspaceWindowInset, workspaceRightSafeInset(c), func() {
			ui.Row(c.Key("resource-tab-group")).Label("Resource tab group").MinWidth(0).Shrink(1).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				if p.resources.popout != "" && p.resourceWindows != nil {
					p.buildOtherDetachedTabs(c)
				}
				if s != nil && (len(s.view.Tabs) > 0 || p.hasPinnedPanel()) {
					p.buildWorkspaceResourceTabs(c, s)
				}
				workspaceIconAction(c, "resource-add", "Open resource tab", "plus").Tooltip("打开资料").
					Shrink(0).Disabled(p.workspaceResourceEntryScope().branch == "").Menu(p.buildWorkspaceResourceMenu)
			})
			ui.Spacer(c)
			if p.resources.popout != "" && p.returnResourceWindow != nil {
				workspaceIconAction(c, "resource-return", "Return resource window", "chevron-left").Tooltip("收回资料窗口").OnClick(p.returnResourceWindow)
			}
			ui.Box(c).Size(workspaceIconControlSize, workspaceIconControlSize).Shrink(0) // Fixed shell toggle owns this slot.
		})
		surface := workspaceAuxiliarySurface(c, "resource-surface", "Resource surface").FillWidth().Clip()
		surface.Children(func() {
			if s == nil {
				ui.Column(c).Label("Resource empty state").Grow(1).FillWidth().Padding(16).Gap(12).Children(func() {
					if p.selected != "" && p.api().WorkspaceViews() == nil {
						ui.Text(c, "当前工作台未提供资料服务。").FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
						return
					}
					workspaceControlButton(c, "resource-choose-task", "选择任务", "secondary", false).Tooltip("选择任务后查看资料").OnClick(func() {
						p.collapseWorkspaceResources()
						p.openWorkspaceSessionChooser("resources")
					})
				})
				return
			}
			if !s.loaded {
				ui.Column(c).Grow(1).MinHeight(0).Padding(12).Gap(8).Children(func() {
					if s.loading {
						ui.Text(c, "正在读取资料位置…").Role(ui.RoleStatus).FontSize(workspaceFontCaption)
					} else {
						ui.Text(c, s.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(c.Theme().Danger)
						workspaceAction(c, "resource-retry-load", "重新读取资料位置", "refresh-cw", false).OnClick(p.reloadWorkspaceResources)
					}
				})
				return
			}
			p.buildWorkspaceResourceContents(c, s)
		})
	})
}

func (p *NativePage) buildWorkspaceResourceTabMenu(m *ui.Menu, s *workspaceResourceSession, tab hub.WorkspaceTab) {
	if s != p.workspaceResourceSession() {
		return
	}
	index := slices.IndexFunc(s.view.Tabs, func(open hub.WorkspaceTab) bool { return open.ID == tab.ID })
	if index < 0 {
		return
	}
	// MyGo rebuilds the menu after a selection. Its item IDs bind the selection
	// to the session and tab shown when the menu opened.
	key := s.view.SessionID + "\x00" + tab.ID + "\x00"
	if p.resources.popout == "" {
		unavailable := p.openResourceWindow == nil || s.saving || s.changed != s.saved || s.problem != ""
		if m.Item("在新窗口打开资料").ID(key + "popout").Disabled(unavailable).Chosen() {
			if err := p.openResourceWindow(s.view.SessionID, s.view.Tabs[index]); err != nil {
				p.resources.problem = workspaceResourceProblem(err, "无法在新窗口打开资料：")
			}
		}
		m.Separator()
	}
	if !s.detached {
		p.buildGroupMenu(m, key, tab)
	}
	if p.api().Preferences() != nil && !s.detached {
		for _, entry := range p.resourcePanels.entries() {
			if entry.kind == tab.Kind {
				p.buildPanelPinMenu(m, key, entry.kind)
				break
			}
		}
	}
	if p.resourceWindows != nil {
		for _, target := range p.resourceWindows.destinations(p) {
			label := fmt.Sprintf("移入资料窗 %d", target.resourceWindowNumber)
			if current := target.workspaceActiveResource(); current != nil {
				label += " · " + current.Title
			}
			if m.Item(label).ID(fmt.Sprintf("%swindow-%d", key, target.resourceWindowNumber)).Disabled(s.saving || s.changed != s.saved || s.problem != "" || target.workspaces.loading).Chosen() {
				if err := p.resourceWindows.transferResource(p, target, s.view.SessionID, tab.ID); err != nil {
					p.resources.problem = workspaceResourceProblem(err, "无法移动资料：")
				}
			}
		}
	}
	if m.Item("左移标签").ID(key + "move-left").Disabled(index == 0).Chosen() {
		p.moveWorkspaceResourceTab(tab.ID, -1)
	}
	if m.Item("右移标签").ID(key + "move-right").Disabled(index == len(s.view.Tabs)-1).Chosen() {
		p.moveWorkspaceResourceTab(tab.ID, 1)
	}
	if m.Item("关闭标签").ID(key + "close").Chosen() {
		p.closeWorkspaceResource(tab.ID)
	}
	if m.Item("关闭其他标签").ID(key + "close-others").Disabled(len(s.view.Tabs) < 2).Chosen() {
		p.closeWorkspaceResourceTabs(func(open hub.WorkspaceTab) bool { return open.ID != tab.ID })
	}
	if m.Item("关闭全部标签").ID(key + "close-all").Chosen() {
		p.closeWorkspaceResourceTabs(func(hub.WorkspaceTab) bool { return true })
	}
}

// Take only a middle-button gesture. Primary selection, dragging and the
// secondary-button menu stay with their normal MyGo controls.
func (p *NativePage) bindResourceTabMiddleClick(c *ui.Context, row ui.Element, s *workspaceResourceSession, id string) {
	handle := ui.Local(row, "tab-hit-box", func() ui.Handle { return ui.Handle{} })
	row.Bind(handle).HandleInput(func(ev ui.InputEvent) bool {
		const middleButton = 2
		if ev.Button != middleButton {
			return false
		}
		switch ev.Kind {
		case ui.InputPointerDown:
			return true
		case ui.InputPointerUp:
			bounds := handle.Bounds(c)
			if !ev.Canceled && ev.X >= 0 && ev.X < bounds.W && ev.Y >= 0 && ev.Y < bounds.H && p.workspaceResourceSession() == s {
				p.closeWorkspaceResource(id)
			}
			return true
		}
		return false
	})
}

func (p *NativePage) buildPanelPinMenu(m *ui.Menu, key, kind string) {
	if p.dockParent != nil {
		p = p.dockParent
	}
	pinned := p.pinnedPanels().Contains(kind)
	label := "跨会话固定面板"
	if pinned {
		label = "取消跨会话固定"
	}
	if m.Item(label).ID(key + "pin-" + kind).Disabled(p.uiPluginSettings.saving).Chosen() {
		p.savePanelPreference(hub.PreferenceUpdate{PanelPin: &hub.PanelPin{Kind: kind, Pinned: !pinned}})
	}
}

func (p *NativePage) buildWorkspaceResourceTabs(c *ui.Context, s *workspaceResourceSession) {
	ui.ScrollHorizontal(c.Key("resource-tabs")).Label("Resource tabs").Height(workspaceNavigationRowHeight).Shrink(1).MinWidth(0).Children(func() {
		ui.Row(c).Height(workspaceNavigationRowHeight).Gap(4).Children(func() {
			pins := p.pinnedPanels()
			if pins != "" {
				scope := p.workspaceResourceEntryScope()
				for _, entry := range p.resourcePanels.entries() {
					if !pins.Contains(entry.kind) || slices.ContainsFunc(s.view.Tabs, func(t hub.WorkspaceTab) bool { return t.Kind == entry.kind }) {
						continue
					}
					kit.Button(c, entry.title, kit.ButtonProps{Kind: kit.Ghost, Key: "pin-" + entry.kind, Tooltip: "跨会话固定", Disabled: scope.branch == "", OnClick: func() { p.openWorkspaceResourceEntry(scope, entry) }}).Label("Pinned panel " + entry.title).ContextMenu(func(m *ui.Menu) { p.buildPanelPinMenu(m, "pin-"+entry.kind, entry.kind) })
				}
			}
			// A drop can reorder the slice during this frame. Capture its order
			// so every stable identity is still built exactly once.
			for _, tab := range append([]hub.WorkspaceTab(nil), s.view.Tabs...) {
				tab := tab
				appearance := p.workspacePanelTab(&tab)
				label := appearance.label
				active := s.view.Active == tab.ID
				fill := ui.Transparent
				stroke := ui.Transparent
				if active {
					fill = c.Theme().Surface
					stroke = c.Theme().Border.Alpha(.75)
					if c.Theme().Dark {
						stroke = ui.RGBA(255, 255, 255, .08)
					}
				}
				row := ui.Row(c.Key(tab.ID)).MaxWidth(188).Shrink(0).Height(workspaceNavigationRowHeight).Padding(0, 8).Gap(6).Radius(8).
					Background(fill).AlignItems(ui.Center).ContextMenu(func(m *ui.Menu) { p.buildWorkspaceResourceTabMenu(m, s, tab) })
				p.bindResourceTabMiddleClick(c, row, s, tab.ID)
				if !active && (row.Hovered() || row.FocusWithin()) {
					row.Background(workspaceToolbarHoverFill(c))
				}
				if source, ok := ui.Drop[workspaceResourceDrag](row); ok {
					p.reorderWorkspaceResource(source, tab.ID)
				}
				if source, ok := ui.DragOver[workspaceResourceDrag](row); ok && source.session == p.selected && source.tab != tab.ID {
					stroke = c.Theme().Accent
				}
				row.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					if stroke != ui.Transparent {
						painter.Stroke(r, stroke, 8, 1)
					}
				})
				row.Children(func() {
					button := ui.ButtonBase(c.Key("activate")).Label("Select resource "+label).MinWidth(0).Grow(1).Shrink(1).FillHeight().Padding(0).Gap(6).
						AlignItems(ui.Center).Radius(8).Selected(active).Background(ui.Transparent).TextColor(c.Theme().Text).Drag(workspaceResourceDrag{p.selected, tab.ID}).OnClick(func() { p.activateWorkspaceResource(tab.ID) }).
						OnShortcut(ui.Alt|ui.Shift, ui.KeyLeft, func() { p.moveWorkspaceResourceTab(tab.ID, -1) }).
						OnShortcut(ui.Alt|ui.Shift, ui.KeyRight, func() { p.moveWorkspaceResourceTab(tab.ID, 1) })
					if label != tab.Title {
						button.Tooltip(label)
					}
					if p.resources.focusTab == tab.ID {
						button.Focus()
						p.resources.focusTab = ""
					}
					button.Children(func() {
						if pins.Contains(tab.Kind) {
							ui.Icon(c, workspaceIcon("star")).Size(12, 12)
						}
						if appearance.kitIcon != "" {
							kit.Icon(c, appearance.kitIcon, kit.IconProps{Key: "tab-icon"}).Shrink(0)
						} else {
							ui.Icon(c, workspaceIcon(appearance.icon)).Size(16, 16).Shrink(0)
						}
						color := c.Theme().TextMuted
						weight := 400
						if active {
							color = c.Theme().Text
							weight = theme.FontWeightStrong
						}
						titleEl := ui.Text(c, tab.Title).TextColor(color).FontSize(workspaceFontBody).FontWeight(weight).LineHeight(1.5).MinWidth(0).SingleLine().TruncateMiddle().Shrink(1)
						if label == tab.Title && button.Hovered() {
							w, _ := c.MeasureText(0, ui.Span{Text: tab.Title, Font: c.Theme().Font, Size: workspaceFontBody, Weight: weight})
							if w > titleEl.Bounds().W {
								button.Tooltip(label)
							}
						}
						if appearance.suffix != nil {
							appearance.suffix(c)
						}
					})
					if p.resources.reveal == tab.ID {
						row.ScrollIntoView()
						p.resources.reveal = ""
					}
					close := ui.ButtonBase(c.Key("close")).Label("Close resource "+label).Tooltip("关闭标签").Size(20, 20).Padding(0).Radius(5).AlignItems(ui.Center).Justify(ui.Center).
						OnClick(func() { p.closeWorkspaceResource(tab.ID) })
					if close.Pressed() {
						close.Background(workspaceToolbarPressFill(c)).TextColor(c.Theme().Text)
					} else if close.Hovered() || close.FocusVisible() {
						close.Background(workspaceToolbarHoverFill(c)).TextColor(c.Theme().Text)
					} else {
						close.TextColor(c.Theme().TextMuted.Alpha(.55))
					}
					close.Children(func() { ui.Icon(c, workspaceIcon("x")).Size(13, 13) })
				})
			}
		})
	})
}

func (p *NativePage) workspaceResourceReadingMenuKey(tab *hub.WorkspaceTab) string {
	// The reading toolbar survives a tab or file change. MyGo matches an
	// item from the opened menu against its ID in the current frame.
	return fmt.Sprintf("%s\x00%d\x00%s\x00%s\x00", p.selected, p.generation, tab.ID, tab.BranchID)
}

func (p *NativePage) buildWorkspaceResourceContents(c *ui.Context, s *workspaceResourceSession) {
	tab := p.workspaceActiveResource()
	ui.Column(c).Grow(1).MinHeight(0).FillWidth().Gap(0).Children(func() {
		if s.problem != "" {
			ui.Text(c, "资料位置尚未保存："+s.problem).FontSize(workspaceFontCaption).TextColor(c.Theme().Danger)
			ui.Row(c).Gap(8).Children(func() {
				workspaceAction(c, "resource-reload-view", "重新载入已保存位置", "refresh-cw", false).OnClick(p.reloadWorkspaceResources)
			})
		}
		if notice := p.resources.tabNotice; notice != "" {
			kit.Text(c, notice, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "resource-tab-notice"})
		}
		if tab == nil {
			p.buildWorkspaceResourceLauncher(c)
			return
		}
		if p.resourcePanels.unavailable(tab.Kind) {
			ui.Text(c, "面板插件未启用或未安装")
			workspaceIconAction(c, "close-plugin-tab", "关闭标签页", "x").OnClick(func() { p.closeWorkspaceResource(tab.ID) })
			return
		}
		if build := p.resourcePanels.view(tab.Kind).build; build != nil {
			build(c, tab)
			return
		}
		if tab.Kind == "tool-diff" {
			p.buildWorkspaceToolDiff(c, tab)
			return
		}
		p.buildWorkspaceCommittedResource(c, s, tab, "当前范围没有已提交资料。")
	})
}

func (p *NativePage) buildWorkspaceCommittedResource(c *ui.Context, s *workspaceResourceSession, tab *hub.WorkspaceTab, empty string) {
	pathHeight := float32(32)
	if tab.Kind == "inspector" {
		pathHeight = 36 // The shared search control keeps its own size.
	}
	ui.Row(c).Label("Resource path and find").FillWidth().Height(pathHeight).Shrink(0).Padding(0, 24).Gap(8).AlignItems(ui.Center).Children(func() {
		if tab.Kind == "inspector" {
			input := workspaceControlInput(c, "resource-query", &p.resources.query).Label("Search resource names or evidence").Placeholder("搜索").Grow(1).MinWidth(0)
			if input.Submitted() {
				tab.Query = p.resources.query
				tab.Cursor, tab.HighWater = 0, 0
				tab.After = ""
				p.changedWorkspaceResources()
				p.loadWorkspaceResource()
			}
		} else {
			path := tab.Title
			if tab.File != nil {
				path = tab.File.Path
			}
			ui.Text(c, path).Label("Resource path").Tooltip(path).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).SingleLine().MinWidth(0).Grow(1)
		}
		if p.resources.page.Body.Title != "" {
			workspaceIconAction(c, "resource-find", "Find in loaded resource content", "search").Tooltip("查找当前载入内容").OnClick(func() {
				p.resources.find = !p.resources.find
			})
		}
		workspaceIconAction(c, "resource-reading-options", "Resource reading options", "ellipsis").Tooltip("阅读选项").Menu(func(m *ui.Menu) {
			key := p.workspaceResourceReadingMenuKey(tab)
			if m.Item("刷新当前资料").ID(key + "refresh").Chosen() {
				tab.Offset = 0
				tab.Cursor, tab.HighWater = 0, 0
				tab.After = ""
				tab.ScrollX, tab.ScrollY = 0, 0
				s.scroll[tab.ID] = &ui.ScrollState{}
				p.changedWorkspaceResources()
				p.loadWorkspaceResource()
			}
			if p.resources.page.Body.Title != "" {
				m.Separator()
				label := "查看原始内容"
				if p.resources.raw {
					label = "返回阅读视图"
				}
				if m.Item(label).ID(key + label).Chosen() {
					p.resources.raw = !p.resources.raw
				}
				label = "查看校验信息"
				if p.resources.metadata {
					label = "收起校验信息"
				}
				if m.Item(label).ID(key + label).Chosen() {
					p.resources.metadata = !p.resources.metadata
				}
			}
		})
	})
	openCommittedFind := func() {
		if p.resources.page.Body.Title != "" && !p.resources.page.Body.Binary {
			p.resources.find, p.resources.findFocus = true, true
		}
	}
	c.OnShortcut(ui.Cmd, ui.KeyF, openCommittedFind)
	c.OnShortcut(ui.Ctrl, ui.KeyF, openCommittedFind)
	if p.resources.find {
		r := &p.resources
		buildCodeFindBar(c, codeFindBarProps{
			Key:           "resource-find-bar",
			InputLabel:    "Find in currently loaded content",
			Placeholder:   "查找当前载入内容",
			CloseLabel:    "Close resource find",
			Query:         &r.findQuery,
			Focus:         &r.findFocus,
			CaseSensitive: &r.findCaseSensitive,
			Index:         r.findIndex,
			Total:         r.findTotal,
			OnChange: func() {
				r.findIndex = 0
				r.findJumpPending = true
			},
			OnStep: func(delta int) {
				if r.findTotal <= 0 {
					return
				}
				r.findIndex = (r.findIndex + delta + r.findTotal) % r.findTotal
				r.findJumpPending = true
			},
			OnClose: r.closeFileFind,
		})
	}
	if p.resources.loading {
		ui.Text(c, "正在读取资料…").Role(ui.RoleStatus).FontSize(workspaceFontBody).Padding(16)
		ui.Spacer(c).Grow(1)
		return
	}
	if p.resources.problem != "" {
		ui.Column(c).Padding(16).Gap(12).Children(func() {
			ui.Text(c, p.resources.problem).Role(ui.RoleStatus).TextColor(c.Theme().Danger).FontSize(workspaceFontBody)
			workspaceAction(c, "resource-retry-read", "重新读取资料", "refresh-cw", false).OnClick(p.loadWorkspaceResource)
		})
		ui.Spacer(c).Grow(1)
		return
	}
	scroll := s.scroll[tab.ID]
	if scroll == nil {
		scroll = &ui.ScrollState{}
		s.scroll[tab.ID] = scroll
	}
	ui.Scroll(c.Key(tab.ID)).Label("Resource contents").TrackScroll(scroll).Grow(1).MinHeight(0).FillWidth().Padding(16).Gap(16).Children(func() {
		page := p.resources.page
		if page.Processing != "" && (page.Body.Title == "" || p.resources.metadata) {
			ui.Text(c, page.Processing).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		}
		for _, entry := range page.Entries {
			entry := entry
			location := entry.Location
			key := strings.Join([]string{location.Kind, location.BranchID, location.URI, location.TeamID, location.WorkerID, location.TaskID}, "\x00")
			label := location.Title
			if location.File != nil {
				key += "\x00" + location.File.ID
				label = location.File.Path
			}
			ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(4).Children(func() {
				workspaceAction(c, "open", location.Title, "file-text", false).Label("Open resource " + label).OnClick(func() { p.openWorkspaceResource(location) })
				ui.Text(c, entry.Detail).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
			})
		}
		if page.Body.Title != "" {
			p.buildWorkspaceResourceBody(c, s, tab, page)
		} else if !p.resources.loading && p.resources.problem == "" && len(page.Entries) == 0 {
			ui.Text(c, empty).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		}
	})
	page := p.resources.page
	if !page.HasMore && !page.Body.HasMore && tab.Offset == 0 && tab.Cursor == 0 && tab.After == "" ||
		page.Body.Binary && !p.resources.raw { // the status card shows no range to page through
		return
	}
	ui.Row(c).FillWidth().Padding(0, 24, 12, 24).Gap(8).Shrink(0).Children(func() {
		workspaceControlIconButton(c, "resource-start", "起始位置", "chevron-left", "ghost", p.resources.loading || tab.Offset == 0 && tab.Cursor == 0 && tab.After == "").Grow(1).MinWidth(0).Height(32).OnClick(func() {
			p.moveWorkspaceResourceRange(s, tab, page, false)
		})
		workspaceControlIconButton(c, "resource-next", "下一范围", "chevron-right", "ghost", p.resources.loading || !page.HasMore && !page.Body.HasMore).Grow(1).MinWidth(0).Height(32).OnClick(func() {
			p.moveWorkspaceResourceRange(s, tab, page, true)
		})
	})
}

// moveWorkspaceResourceRange reads another bounded range of the active tab:
// the one after the loaded page, or the start again. Each read stays one
// bounded range; nothing loads a whole resource.
func (p *NativePage) moveWorkspaceResourceRange(s *workspaceResourceSession, tab *hub.WorkspaceTab, page product.WorkspaceResourcePage, next bool) {
	switch {
	case !next:
		tab.Offset, tab.Cursor, tab.After = 0, 0, ""
	case page.Body.Title != "":
		tab.Offset = page.Body.NextOffset
	default:
		tab.Cursor, tab.After = page.Next, page.After
	}
	tab.ScrollX, tab.ScrollY = 0, 0
	s.scroll[tab.ID] = &ui.ScrollState{}
	p.changedWorkspaceResources()
	p.loadWorkspaceResource()
}

// workspaceResourceProblem is what the pane says about a failed read or
// save: common causes in the words a person reads; any other failure keeps
// its own text after lead.
func workspaceResourceProblem(err error, lead string) string {
	var denied *security.DeniedError
	switch {
	case errors.Is(err, hub.ErrNotFound):
		return "找不到这项资料，它可能已被删除。"
	case errors.Is(err, product.ErrWorkspaceReferenceChanged):
		return "文件已经变化或不在项目里了，请回到项目文件列表重新打开。"
	case errors.Is(err, hub.ErrWorkspaceViewConflict):
		return "资料栏在另一个窗口里改过了，请重新载入。"
	case errors.As(err, &denied):
		return "这个文件受保护或不在项目文件夹里，不能查看。"
	case errors.Is(err, fs.ErrNotExist):
		return "这个文件已经不存在了。"
	case errors.Is(err, fs.ErrPermission):
		return "系统不允许读取这个文件。"
	}
	return lead + err.Error()
}

// workspaceCodeFont is the design's code face (Foundation font.mono, which
// the workspace assets register), or the system's monospaced font.
const workspaceCodeFont = theme.FontMono + ", monospace"

// workspaceResourceText is a text range as shown. The product ends each
// range on a whole UTF-8 character (and decides text or bytes, Binary); a
// range saved at an older offset may still start inside a character, and
// those leading bytes are left out rather than drawn as broken glyphs.
func workspaceResourceText(data []byte, offset int64) string {
	start := 0
	for i := 0; offset > 0 && i < utf8.UTFMax-1 && start < len(data) && !utf8.RuneStart(data[start]); i++ {
		start++
	}
	return string(data[start:])
}

// workspaceByteSize is a size as a person reads it: whole kilobytes, exact
// bytes below 10 KB (so a 4122-byte file never reads as "4 KB" next to the
// 4 KB range shown), then kilobytes or megabytes to one place.
func workspaceByteSize(n int64) string {
	switch {
	case n > 0 && n%1024 == 0 && n < 1<<20:
		return fmt.Sprintf("%d KB", n>>10)
	case n < 10<<10:
		return fmt.Sprintf("%d 字节", n)
	case n < 1<<20:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/(1<<10)), ".0") + " KB"
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/(1<<20)), ".0") + " MB"
}

// workspaceResourceCode is the read-only code view of the loaded range, the
// way mojian shows a text file: MyGo's editor, highlighted in its language.
// Project file previews start at byte zero, so their line numbers are
// absolute and their code scrolls horizontally; other resource ranges wrap.
func (p *NativePage) workspaceResourceCode(c *ui.Context, text, name string, matches []editor.TextBackground) {
	r := &p.resources
	file := p.workspaceActiveFilePreview()
	if r.code == nil || r.codeText != text || r.codeName != name {
		buffer := editor.NewBuffer(text)
		if language := workspaceSourceLanguage(name, text); language != nil {
			buffer.SetLanguage(language)
		}
		numbers := editor.LineNumbersOff
		if file != nil {
			numbers = editor.LineNumbersOn
		}
		r.code = &editor.State{Buffer: buffer, ReadOnly: true, FitContent: file == nil, SoftWrap: file == nil || r.codeWrap, LineNumbers: numbers,
			NoFolding: file == nil, NoActiveLine: true, NoScrollPastEnd: true, Label: "Resource code"}
		r.codeText, r.codeName = text, name
		if file != nil {
			if s := p.workspaceResourceSession(); s != nil {
				if scroll := s.scroll[file.ID]; scroll != nil {
					r.codeScrollY = float64(scroll.Y)
					r.codeScrollPending = scroll.Y > 0
				}
			}
		}
	}
	r.code.SoftWrap = file == nil || r.codeWrap
	r.code.OnInput = func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputKeyDown {
			return false
		}
		if (ev.Mods == ui.Cmd || ev.Mods == ui.Ctrl) && ev.Key == ui.KeyF {
			p.openWorkspaceFileFind()
			return true
		}
		if (ev.Mods == ui.Cmd || ev.Mods == ui.Ctrl) && ev.Key == ui.KeyG {
			r.gotoOpen, r.gotoFocus = true, true
			return true
		}
		if (ev.Mods == ui.Cmd|ui.Shift || ev.Mods == ui.Ctrl|ui.Shift) && ev.Key == ui.KeyD {
			p.triggerWorkspaceFileDecode()
			return true
		}
		return false
	}
	r.code.ContextMenu = func(m *ui.Menu) {
		if m.Item("在文件中查找… (⌘F)").Chosen() {
			p.openWorkspaceFileFind()
		}
		if m.Item("跳转到行… (⌘G)").Chosen() {
			r.gotoOpen, r.gotoFocus = true, true
		}
		if m.Item("解码选中 / 内容 (⌘⇧D)").Chosen() {
			p.triggerWorkspaceFileDecode()
		}
		fmtLabel := "格式化代码"
		if r.codeFormatted {
			fmtLabel = "恢复原始格式"
		}
		if m.Item(fmtLabel).Chosen() {
			r.codeFormatted = !r.codeFormatted
			r.code = nil
		}
		wrapLabel := "开启自动换行"
		if r.codeWrap {
			wrapLabel = "关闭自动换行"
		}
		if m.Item(wrapLabel).Chosen() {
			r.codeWrap = !r.codeWrap
		}
		if m.Item("复制全文").Chosen() {
			c.WriteClipboard(text)
			c.Toast("已复制全文")
		}
	}
	style := *p.codeStyle(c)
	style.Background = workspacePalette(c).subtle
	if file != nil {
		style.Background = c.Theme().Surface
	}
	r.code.Theme = &style
	r.code.Font = ui.Font{Family: workspaceCodeFont, Size: c.Theme().FontSize}
	r.code.LineHeight = theme.LineReading
	r.code.TextBackgrounds = matches
	if file != nil && r.codeLine > 0 && !r.loading && !r.page.Body.Binary {
		p.revealWorkspaceLine()
	}
	ui.Column(c).Label("Actual resource bytes").FillWidth().MinWidth(0).Grow(1).MinHeight(0).Children(func() {
		editor.View(c, r.code).FillWidth().Grow(1).MinHeight(0)
	})
	if r.codeScrollPending {
		if r.code.ViewportHeight() > 0 {
			r.code.SetScrollY(r.codeScrollY)
			r.codeScrollPending = false
		}
		c.AnimationFrame()
	}
}

// buildWorkspaceResourceRange says above a range that it is only part of the
// file, with the pane's own way to read on.
func (p *NativePage) buildWorkspaceResourceRange(c *ui.Context, s *workspaceResourceSession, tab *hub.WorkspaceTab, page product.WorkspaceResourcePage) {
	if tab.Kind == "file" || tab.Kind == "git-file" {
		return
	}
	body := page.Body
	if body.Offset == 0 && !body.HasMore {
		return
	}
	action := "读取下一段"
	if !body.HasMore {
		action = "回到开头"
	}
	ui.Row(c.Key("resource-range")).Label("Resource range notice").FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
		value := fmt.Sprintf("%s–%s / %s", workspaceByteSize(body.Offset), workspaceByteSize(body.NextOffset), workspaceByteSize(body.TotalBytes))
		kit.Text(c, value, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "range"}).Grow(1)
		kit.Button(c, action, kit.ButtonProps{Key: "resource-range-action", Kind: kit.Ghost, OnClick: func() {
			p.moveWorkspaceResourceRange(s, tab, page, body.HasMore)
		}})
	})
}

func buildWorkspaceResourceVerification(c *ui.Context, tab *hub.WorkspaceTab, body product.WorkspaceResourceBody) {
	ui.Column(c).Label("Resource verification details").FillWidth().Gap(8).Children(func() {
		ui.Text(c, fmt.Sprintf("第 %d–%d 字节，共 %d 字节", body.Offset, body.NextOffset, body.TotalBytes)).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		if body.MediaType != "" {
			ui.Text(c, "类型 "+body.MediaType).FontSize(workspaceFontCaption)
		}
		if body.SHA256 != "" {
			ui.Text(c, "SHA-256 "+body.SHA256).FontSize(workspaceFontCaption).FillWidth().Selectable()
		}
		if note := body.Processing; note != "" {
			if tab.Kind == "artifact" {
				note = "原件保存时的处理记录：" + note // the artifact's own record, as models read it
			}
			ui.Text(c, note).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		}
	})
}

func (p *NativePage) buildWorkspaceResourceBody(c *ui.Context, s *workspaceResourceSession, tab *hub.WorkspaceTab, page product.WorkspaceResourcePage) {
	body := page.Body
	if p.resources.metadata {
		buildWorkspaceResourceVerification(c, tab, body)
	}
	if body.Binary && !p.resources.raw {
		// As mojian shows a file it cannot preview: what it is and how big,
		// not its bytes; the bytes stay one explicit action away.
		kit.EmptyState(c, kit.EmptyStateProps{Title: "二进制文件 · " + workspaceByteSize(body.TotalBytes),
			Key: "resource-binary",
			Action: func() {
				ui.Row(c.Key("resource-binary-row")).FillWidth().Justify(ui.Center).Children(func() {
					kit.Button(c, "查看原始内容", kit.ButtonProps{Key: "resource-binary-raw", OnClick: func() { p.resources.raw = true }})
				})
			}}).Label("Binary resource")
		return
	}
	name := body.Title
	if tab.File != nil {
		name = tab.File.Path
	}
	text := workspaceResourceText(body.Data, body.Offset)
	if body.Binary {
		text, name = hex.Dump(body.Data), ""
	}
	if text == "" {
		ui.Text(c, "此范围没有内容。").Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
		return
	}
	p.buildWorkspaceResourceRange(c, s, tab, page)
	if body.Binary {
		ui.Text(c, "这段内容不是文本，按十六进制显示。").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
	}
	if !body.Binary && p.resources.codeFormatted {
		if formatted, lang, changed := formatCodeText(name, text); changed {
			text = formatted
			if name == "" && lang != "" {
				name = "formatted." + lang
			}
		}
	}
	if p.resources.find && p.resources.findQuery != "" {
		query := p.resources.findQuery
		count, found := findCodeMatches(text, query, p.resources.findCaseSensitive, 128)
		p.resources.findTotal = len(found)
		if len(found) == 0 {
			p.resources.findIndex = 0
		} else if p.resources.findIndex < 0 || p.resources.findIndex >= len(found) {
			p.resources.findIndex = 0
		}
		label := fmt.Sprintf("当前载入内容：%d 处匹配", count)
		if count > 128 {
			label += "；高亮前 128 处"
		}
		ui.Text(c, label).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		// At most 128 highlighted matches over the raw text in the code
		// view; neither search nor rendering loads another range.
		matches := buildCodeMatchHighlights(c, found, p.resources.findIndex)
		p.workspaceResourceCode(c, text, name, matches)
		if p.resources.findJumpPending && len(found) > 0 && p.resources.code != nil {
			targetLine := found[p.resources.findIndex].Line
			if targetLine > 0 {
				p.resources.code.ScrollTo(targetLine - 1)
			}
			p.resources.findJumpPending = false
		}
		return
	}
	p.resources.findTotal = 0
	if !p.resources.raw && workspaceFileMarkdown(name, body) {
		p.buildWorkspaceResourceMarkdown(c, tab, name, text)
		return
	}
	// Code, plain text, raw Markdown and bytes: the design's code block type
	// (mono body at the reading line height) in the read-only editor, which
	// keeps tabs in the text it selects and copies.
	p.workspaceResourceCode(c, text, name, nil)
}
