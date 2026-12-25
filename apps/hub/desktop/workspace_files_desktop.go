//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/egoist/mygo/ui"
)

const (
	// workspaceFilesStep is how many entries of a folder show at first and
	// each 「显示更多」 adds, without reading the folder again.
	workspaceFilesStep = 200
	// workspaceFilesResultsStep is how many search results show at a time.
	workspaceFilesResultsStep = 50
)

func (p *NativePage) bindWorkspaceFilesPanel() workspacePanel {
	return workspacePanel{
		entries: []workspacePanelEntry{{kind: "files", title: "项目文件", icon: icon.Folder}},
		views: []workspacePanelView{
			{kind: "files", icon: "folder", reader: true, load: p.loadWorkspaceFilesPanel, reopen: p.reopenWorkspaceFilesPanel,
				build: func(c *ui.Context, tab *hub.WorkspaceTab) {
					p.buildWorkspaceFiles(c, p.workspaceResourceSession(), tab)
				}},
			{kind: "file", reader: true, load: p.loadWorkspaceFilePanel, build: p.buildWorkspaceFilePanel,
				describe: p.describeWorkspaceFileTab, match: sameWorkspaceFileTab},
			{kind: "git-file", reader: true, load: p.loadWorkspaceFilePanel, build: p.buildWorkspaceFilePanel,
				describe: p.describeWorkspaceFileTab, match: sameWorkspaceFileTab, reopen: reopenWorkspaceGitFileTab},
		},
		observe: func() {
			p.pollWorkspaceFileChanges()
			active := p.workspaceActiveFileTree()
			if p.resources.fileRefresh.fileWatch.stop != nil && p.workspaceVisibleFilePreview() == nil {
				p.resources.fileRefresh.fileWatch.close()
			}
			for _, tree := range p.resources.files {
				w := &tree.directoryPoll
				if w.stop != nil && (active != tree || tree.hidden || p.isWorkspaceSettings() || !p.workspaceResourcesVisible()) {
					w.stopWatch()
					if w.cancel != nil {
						w.cancel()
					}
				}
			}
		},
		stop: func() {
			p.stopWorkspaceFiles()
			p.stopWorkspaceFileChanges()
		},
		reset: func(bool) {
			p.resources.files, p.resources.filePages = nil, nil
			p.resources.fileImage = workspaceFileImage{}
			p.resources.recentImages = workspaceImageCache{}
		},
		forget: func(id string) {
			p.forgetWorkspaceFiles(id)
			delete(p.resources.filePages, id)
		},
	}
}

func (p *NativePage) reopenWorkspaceFilesPanel(open *hub.WorkspaceTab, next hub.WorkspaceTab) bool {
	if next.Query == "" {
		return false
	}
	tree := p.workspaceFileTree(open)
	tree.query, tree.hidden = next.Query, false
	if open.Query == next.Query {
		return false
	}
	open.Query, open.After = next.Query, ""
	return true
}

func (p *NativePage) loadWorkspaceFilesPanel(tab *hub.WorkspaceTab) {
	if !p.workspaceFileTree(tab).hidden {
		p.ensureWorkspaceFiles(tab)
	}
	p.pollWorkspaceFileChanges()
	p.loadWorkspaceFile(false, false, false)
}

// Rows of the tree that are not entries: their keys start with NUL, which
// no project path holds, then the kind and the folder they belong to.
const (
	workspaceFileRowLoading = "\x00loading\x00"
	workspaceFileRowEmpty   = "\x00empty\x00"
	workspaceFileRowError   = "\x00error\x00"
	workspaceFileRowMore    = "\x00more\x00"
	workspaceFileRowCap     = "\x00cap\x00"
)

// workspaceFileFolder is one level of a files tab: its listing as last read
// and the rows it shows.
type workspaceFileFolder struct {
	listing         projectfiles.DirectoryListing
	entries         []projectfiles.DirectoryEntry
	loaded, loading bool
	missing         bool // Only Git's removed paths may give this folder rows.
	problem         string
	shown           int
	seq             uint64
	cancel          context.CancelFunc
	rows            []string
}

// workspaceFileTree is a files tab's window-memory view: listed levels, the
// folders open and the row chosen, and its search. None of it is saved; the
// tab's saved query is its only durable part (hub.WorkspaceTab.Query).
type workspaceFileTree struct {
	session, branch string
	folders         map[string]*workspaceFileFolder
	entries         map[string]projectfiles.DirectoryEntry
	added           []string
	removed         []string
	removedChildren map[string]map[string]projectfiles.DirectoryEntry
	directoryPoll   workspaceDirectoryPoll
	diskRevision    uint64
	listedRevision  uint64
	outline         ui.OutlineState[string]
	generation      uint64
	selected        int
	selectedPath    string
	// reveal is a path to choose and show once its row is in the tree.
	reveal       string
	focusVisible bool
	refreshing   bool
	refresh      context.CancelFunc
	refreshSeq   uint64
	// seq numbers every request: a result is taken only by the request
	// still waiting for it.
	seq       uint64
	notice    string
	hidden    bool
	preview   *hub.WorkspaceTab
	peek      workspaceKeyboardPreview
	pinSeq    uint64
	pinCancel context.CancelFunc
	// Search: the index is built on the first search and kept until refresh.
	query        string
	index        *projectfiles.Index
	indexing     bool
	indexProblem string
	indexSeq     uint64
	indexCancel  context.CancelFunc
	search       *workspaceSearchJob
	matches      []projectfiles.FileMatch
	matched      string
	matchesStale bool
	matchAfter   time.Time
	openFirst    bool
	shownMatches int
	results      ui.ListState
	result       int

	onlyChanges         bool
	matchedGit          uint64 // zero when using the complete project index
	changesTree         workspaceChangedTreeOutline
	changesActive       string
	changesFocusVisible bool
}

func (t *workspaceFileTree) next() uint64 {
	t.seq++
	return t.seq
}

// changed recomputes the rows of folder dir and tells the outline.
func (t *workspaceFileTree) changed(dir string) {
	f := t.folders[dir]
	if f == nil {
		return
	}
	old := f.entries
	f.entries = f.listing.Entries
	if f.loaded {
		f.entries = projectfiles.MergeDirectoryEntries(f.entries, t.removedChildren[dir])
	}
	// Keep common runs intact. Single-file insertions, removals and updates
	// only touch the affected keys, even in a large sorted directory.
	added := f.entries
	for len(old) > 0 && len(added) > 0 && old[0] == added[0] {
		old, added = old[1:], added[1:]
	}
	for len(old) > 0 && len(added) > 0 && old[len(old)-1] == added[len(added)-1] {
		old, added = old[:len(old)-1], added[:len(added)-1]
	}
	for _, entry := range old {
		delete(t.entries, entry.Path)
	}
	for _, entry := range added {
		t.entries[entry.Path] = entry
	}
	switch {
	case f.problem != "" && !f.loaded:
		f.rows = []string{workspaceFileRowError + dir}
	case !f.loaded && len(f.entries) == 0:
		f.rows = []string{workspaceFileRowLoading + dir}
	case len(f.entries) == 0:
		f.rows = []string{workspaceFileRowEmpty + dir}
	default:
		shown := min(f.shown, len(f.entries))
		f.rows = make([]string, 0, shown+1)
		for _, entry := range f.entries[:shown] {
			f.rows = append(f.rows, entry.Path)
		}
		switch {
		case !f.loaded:
			f.rows = append(f.rows, workspaceFileRowLoading+dir)
		case shown < len(f.entries):
			f.rows = append(f.rows, workspaceFileRowMore+dir)
		case f.listing.Truncated:
			f.rows = append(f.rows, workspaceFileRowCap+dir)
		}
	}
	t.generation++
}

// applyRemovedPaths adds names from the Git snapshot to existing directory
// listings. An actual entry always wins over one inferred from a removed path.
func (t *workspaceFileTree) applyRemovedPaths(removed []string) bool {
	if slices.Equal(t.removed, removed) {
		return false
	}
	before := t.removedChildren
	t.removed = slices.Clone(removed)
	t.removedChildren = projectfiles.RemovedChildren(removed)
	for dir, folder := range t.folders {
		if before[dir] == nil && t.removedChildren[dir] == nil {
			continue
		}
		t.changed(dir)
		if folder.missing && t.removedChildren[dir] == nil {
			t.discardFolder(dir)
			t.outline.Open.Remove(dir)
		}
	}
	t.matched = "\x00"
	return true
}

// children is the outline's view of the tree: an entry folder's rows (a
// loader until it is listed, so its chevron shows), nil for the rest.
func (t *workspaceFileTree) children(key string) []string {
	entry, ok := t.entries[key]
	if !ok || !entry.Directory || entry.Unavailable != "" {
		return nil
	}
	if f := t.folders[key]; f != nil {
		return f.rows
	}
	return []string{workspaceFileRowLoading + key}
}

// workspaceFileRowKind splits a row key into its kind and folder.
func workspaceFileRowKind(key string) (kind, dir string) {
	if !strings.HasPrefix(key, "\x00") {
		return "", ""
	}
	parts := strings.SplitN(key[1:], "\x00", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

// workspaceFileDepth is how deep a row is: entries by their path, other
// rows one below their folder.
func workspaceFileDepth(key string) int {
	if kind, dir := workspaceFileRowKind(key); kind != "" {
		if dir == "." {
			return 0
		}
		return strings.Count(dir, "/") + 1
	}
	return strings.Count(key, "/")
}

func (p *NativePage) workspaceFileTree(tab *hub.WorkspaceTab) *workspaceFileTree {
	r := &p.resources
	if r.files == nil {
		r.files = make(map[string]*workspaceFileTree)
	}
	t := r.files[tab.ID]
	if t == nil || t.session != p.selected || t.branch != tab.BranchID {
		if t != nil {
			t.stop()
		}
		t = &workspaceFileTree{session: p.selected, branch: tab.BranchID, folders: map[string]*workspaceFileFolder{}, entries: map[string]projectfiles.DirectoryEntry{}, selected: -1, query: tab.Query, result: 0}
		t.generation = 1
		t.outline.List.Selected = &t.selected
		t.outline.Prefix = func(ui.OutlineRow) {} // TreeRow draws the indent and chevron
		t.results.Selected = &t.result
		r.files[tab.ID] = t
	}
	return t
}

func (t *workspaceFileTree) discardFolder(dir string) {
	for _, entry := range t.folders[dir].entries {
		delete(t.entries, entry.Path)
	}
	delete(t.folders, dir)
}

// stop cancels the tree's reads. A level, refresh or index read stopped
// before its result counts as never read, and is read again when shown.
func (t *workspaceFileTree) stop() {
	t.cancelSearch()
	t.directoryPoll.stopWatch()
	if t.directoryPoll.cancel != nil {
		t.directoryPoll.cancel()
	}
	t.peek = workspaceKeyboardPreview{}
	t.cancelPin()
	t.openFirst = false
	for dir, f := range t.folders {
		if f.loading {
			f.cancel()
			f.loading, f.cancel = false, nil
			f.seq = 0
			if !f.loaded && f.problem == "" {
				t.discardFolder(dir)
			}
		}
	}
	if t.refreshing {
		t.refresh()
		t.refreshing, t.refresh = false, nil
	}
	if t.indexing {
		t.indexCancel()
		t.indexing, t.indexCancel = false, nil
	}
	t.next()
	t.generation++
}

func (t *workspaceFileTree) cancelPin() {
	if t.pinCancel != nil {
		t.pinCancel()
		t.pinCancel = nil
		t.pinSeq = 0
	}
}

// stopWorkspaceFiles stops every files tab's reads: closing, collapsing or
// leaving a tab only cancels listing, never Stop.
func (p *NativePage) stopWorkspaceFiles() {
	for _, t := range p.resources.files {
		t.stop()
	}
}

// forgetWorkspaceFiles drops a closed tab's view.
func (p *NativePage) forgetWorkspaceFiles(id string) {
	if t := p.resources.files[id]; t != nil {
		t.stop()
		delete(p.resources.files, id)
	}
}

// ensureWorkspaceFiles lists the root and the open folders not listed yet,
// as when the tab opens or shows again; Build only reads the snapshot.
func (p *NativePage) ensureWorkspaceFiles(tab *hub.WorkspaceTab) {
	t := p.workspaceFileTree(tab)
	if f := t.folders["."]; f == nil || !f.loaded && !f.loading && f.problem == "" {
		p.listWorkspaceFolder(tab.ID, t, ".")
	}
	for dir := range t.outline.Open.All() {
		if f := t.folders[dir]; f == nil {
			p.listWorkspaceFolder(tab.ID, t, dir)
		}
	}
	if (t.query != "" || t.onlyChanges) && t.index == nil && !t.indexing && t.indexProblem == "" {
		p.indexWorkspaceFiles(tab.ID, t)
	}
}

// listWorkspaceFolder reads one level of dir off the UI thread.
func (p *NativePage) listWorkspaceFolder(tabID string, t *workspaceFileTree, dir string) {
	if p.api().WorkspaceViews() == nil {
		return
	}
	f := t.folders[dir]
	if f == nil {
		f = &workspaceFileFolder{}
		t.folders[dir] = f
	}
	if f.loading {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	seq := t.next()
	f.loading, f.problem, f.seq, f.cancel = true, "", seq, cancel
	t.changed(dir)
	session, branch := t.session, t.branch
	go func() {
		listing, err := p.api().ListWorkspaceDirectoryProgress(ctx, session, branch, dir, workspaceFilesStep, func(part projectfiles.DirectoryListing) {
			p.dispatch(func() {
				if ctx.Err() != nil || p.resources.files[tabID] != t || t.folders[dir] != f || f.seq != seq || f.loaded {
					return
				}
				f.listing, f.shown = part, workspaceFilesStep
				t.changed(dir)
			})
		})
		p.dispatch(func() {
			cancel()
			if p.resources.files[tabID] != t || t.folders[dir] != f || f.seq != seq {
				return // closed, refreshed, collapsed or left meanwhile
			}
			f.loading, f.cancel = false, nil
			if err != nil {
				if dir != "." && errors.Is(err, fs.ErrNotExist) && len(t.removedChildren[dir]) > 0 {
					f.missing = true
					p.acceptWorkspaceFolder(t, dir, f, projectfiles.DirectoryListing{Path: dir})
					return
				}
				if !f.loaded {
					f.listing = projectfiles.DirectoryListing{}
				}
				f.problem = workspaceFolderProblem(err)
				t.changed(dir)
				return
			}
			f.missing = false
			p.acceptWorkspaceFolder(t, dir, f, listing)
		})
	}()
}

func (p *NativePage) acceptWorkspaceFolder(t *workspaceFileTree, dir string, f *workspaceFileFolder, listing projectfiles.DirectoryListing) {
	f.listing, f.loaded, f.problem = listing, true, ""
	if f.shown < workspaceFilesStep {
		f.shown = workspaceFilesStep
	}
	t.changed(dir)
	// A listing may reveal a protected or conflicting entry excluded from the index.
	if !f.missing && len(t.removedChildren[dir]) > 0 {
		t.matchesStale = true
	}
}

// retryWorkspaceFolder reads one level again after it failed; the other
// listed levels stay as they are.
func (p *NativePage) retryWorkspaceFolder(tabID string, t *workspaceFileTree, dir string) {
	if f := t.folders[dir]; f != nil && !f.loading {
		f.problem = ""
		p.listWorkspaceFolder(tabID, t, dir)
	}
}

// refreshWorkspaceFiles lists the root and every open folder again, keeps
// the old tree until all are read, then replaces it at once; the chosen
// path stays chosen when it still exists, else its nearest listed parent.
func (p *NativePage) refreshWorkspaceFiles(tabID string, t *workspaceFileTree) {
	p.refreshWorkspaceFileChanges()
	p.rereadWorkspaceFiles(tabID, t)
}

func (p *NativePage) rereadWorkspaceFiles(tabID string, t *workspaceFileTree) {
	if p.api().WorkspaceViews() == nil || t.refreshing {
		return
	}
	for _, f := range t.folders {
		if f.loading {
			f.cancel()
			f.loading, f.cancel, f.seq = false, nil, 0
		}
	}
	if t.indexing {
		t.indexCancel()
		t.indexing, t.indexCancel = false, nil
	}
	dirs := []string{"."}
	for dir := range t.outline.Open.All() {
		dirs = append(dirs, dir)
	}
	ctx, cancel := context.WithCancel(p.ctx)
	seq := t.next()
	t.refreshing, t.refresh, t.refreshSeq, t.notice = true, cancel, seq, ""
	revision := t.diskRevision
	session, branch, searching := t.session, t.branch, t.query != "" || t.onlyChanges
	go func() {
		listings := make(map[string]projectfiles.DirectoryListing, len(dirs))
		problems := make(map[string]error)
		for _, dir := range dirs {
			listing, err := p.api().ListWorkspaceDirectory(ctx, session, branch, dir)
			if ctx.Err() != nil {
				break
			}
			if err != nil {
				problems[dir] = err
				continue
			}
			listings[dir] = listing
		}
		var index projectfiles.Index
		var indexErr error
		if searching && ctx.Err() == nil {
			index, indexErr = p.api().WorkspaceSearchIndex(ctx, session, branch)
		}
		p.dispatch(func() {
			defer cancel()
			if p.resources.files[tabID] != t || t.refreshSeq != seq || !t.refreshing || ctx.Err() != nil {
				return
			}
			t.refreshing, t.refresh = false, nil
			t.listedRevision = revision
			p.applyWorkspaceRefresh(t, dirs, listings, problems)
			t.index, t.indexProblem, t.matched = nil, "", "\x00"
			if searching {
				if indexErr != nil {
					t.indexProblem = workspaceFolderProblem(indexErr)
				} else {
					t.index = &index
				}
			} else if t.query != "" || t.onlyChanges {
				p.indexWorkspaceFiles(tabID, t)
			}
		})
	}()
}

func (p *NativePage) applyWorkspaceRefresh(t *workspaceFileTree, dirs []string, listings map[string]projectfiles.DirectoryListing, problems map[string]error) {
	old := t.folders
	t.folders = map[string]*workspaceFileFolder{}
	t.entries = map[string]projectfiles.DirectoryEntry{}
	for _, dir := range dirs {
		if dir != "." && !t.workspaceFolderStillListed(listings, dir) {
			// A folder gone since is no longer open.
			t.outline.Open.Remove(dir)
			continue
		}
		f := &workspaceFileFolder{}
		if previous := old[dir]; previous != nil {
			f.shown = previous.shown
		}
		t.folders[dir] = f
		if err, failed := problems[dir]; failed {
			if dir != "." && errors.Is(err, fs.ErrNotExist) {
				if len(t.removedChildren[dir]) > 0 {
					f.missing = true
					p.acceptWorkspaceFolder(t, dir, f, projectfiles.DirectoryListing{Path: dir})
					continue
				}
				t.discardFolder(dir)
				t.outline.Open.Remove(dir)
				continue
			}
			f.problem = workspaceFolderProblem(err)
			t.changed(dir)
			continue
		}
		p.acceptWorkspaceFolder(t, dir, f, listings[dir])
	}
	// Keep the choice where its path still is, else on its nearest parent.
	target := t.selectedPath
	for target != "" && target != "." {
		if _, ok := t.entries[target]; ok {
			break
		}
		target = path.Dir(target)
	}
	if target == "." {
		target = ""
	}
	t.reveal = target
	t.generation++
}

// workspaceFolderStillListed reports whether a refresh still finds folder
// dir: in its parent's new listing when the parent was listed again (an
// open folder below a closed one), else by its own listing.
func (t *workspaceFileTree) workspaceFolderStillListed(listings map[string]projectfiles.DirectoryListing, dir string) bool {
	parentDir := path.Dir(dir)
	parent, ok := listings[parentDir]
	if !ok {
		return true // its own listing, or failure, decides
	}
	for _, entry := range parent.Entries {
		if entry.Path == dir {
			return entry.Directory && entry.Unavailable == ""
		}
	}
	return t.removedChildren[parentDir][path.Base(dir)].Directory
}

// indexWorkspaceFiles builds the search index once, off the UI thread.
func (p *NativePage) indexWorkspaceFiles(tabID string, t *workspaceFileTree) {
	if p.api().WorkspaceViews() == nil || t.indexing || t.refreshing {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	seq := t.next()
	t.indexing, t.indexProblem, t.indexSeq, t.indexCancel = true, "", seq, cancel
	session, branch := t.session, t.branch
	readIndex := p.api().WorkspaceFileIndex
	if t.query != "" || t.onlyChanges {
		readIndex = p.api().WorkspaceSearchIndex
	}
	go func() {
		index, err := readIndex(ctx, session, branch)
		p.dispatch(func() {
			cancel()
			if p.resources.files[tabID] != t || t.indexSeq != seq || !t.indexing {
				return
			}
			t.indexing, t.indexCancel = false, nil
			if err != nil {
				t.indexProblem = workspaceFolderProblem(err)
				return
			}
			t.index, t.matched = &index, "\x00"
		})
	}()
}

// workspaceFolderProblem is what a failed listing says, in the pane's words.
func workspaceFolderProblem(err error) string {
	var denied *security.DeniedError
	switch {
	case errors.As(err, &denied):
		return "受保护，不能列出"
	case errors.Is(err, fs.ErrPermission):
		return "没有读取权限"
	case errors.Is(err, fs.ErrNotExist):
		return "已被移动或删除"
	case errors.Is(err, product.ErrWorkspaceReferenceChanged):
		return "任务已切换到别的分支，请重新打开项目文件"
	}
	return "无法列出：" + err.Error()
}

// workspaceFilesTitle is the project name, or the project folder's name.
func (p *NativePage) workspaceFilesTitle() string {
	workspace := p.detail.Session.Workspace
	if p.detail.Session.ID != p.selected || workspace == "" {
		return "项目文件"
	}
	for _, repo := range p.workspaces.repositories {
		for _, tree := range p.workspaces.worktrees[repo.ID] {
			if tree.Path == workspace {
				return repo.Name
			}
		}
	}
	return filepath.Base(workspace)
}

func (p *NativePage) buildWorkspaceFiles(c *ui.Context, s *workspaceResourceSession, tab *hub.WorkspaceTab) {
	p.buildWorkspaceFilePreview(c, s, p.workspaceActiveFilePreview(), tab)
}

func (p *NativePage) toggleWorkspaceFileTree(tab *hub.WorkspaceTab, t *workspaceFileTree) {
	t.hidden = !t.hidden
	if t.hidden {
		t.stop()
		return
	}
	p.ensureWorkspaceFiles(tab)
}

func (p *NativePage) showWorkspaceFileTree() {
	branch := p.detail.Session.ActiveBranchID
	current := p.workspaceActiveResource()
	keepCurrent := current != nil && current.BranchID == branch && (current.Kind == "file" || current.Kind == "git-file")
	tab := p.openWorkspaceResourceTab(hub.WorkspaceTab{Kind: "files", Title: "项目文件", BranchID: branch}, !keepCurrent)
	if tab != nil {
		p.workspaceFileTree(tab).hidden = false
		p.ensureWorkspaceFiles(tab)
	}
}

func (p *NativePage) buildWorkspaceFilesBrowser(c *ui.Context, tab *hub.WorkspaceTab, t *workspaceFileTree) {
	if t.applyRemovedPaths(p.workspaceRemovedFiles()) {
		t.diskRevision++
	}
	if added := p.workspaceAddedFiles(); !slices.Equal(t.added, added) {
		t.added = slices.Clone(added)
		t.diskRevision++
	}
	root := t.folders["."]
	if root != nil && root.loaded && t.diskRevision != t.listedRevision {
		p.rereadWorkspaceFiles(tab.ID, t)
	}
	git := &p.resources.fileChanges
	changedFiles := git.files
	if !git.statusReady || git.statusProblem != "" || git.scope.session == "" || git.scope != p.workspaceFileChangesActive() || len(changedFiles) == 0 {
		changedFiles = nil
		t.onlyChanges = false
	}
	ui.Column(c.Key("files-project")).Label("Project files header").Description(p.workspaceFilesTitle()).FillWidth().Shrink(0).Children(func() {
		ui.Row(c.Key("files-search")).Label("Project files search").FillWidth().Shrink(0).Padding(theme.Space2).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			queryBox := ui.Column(c.Key("files-query-box")).Grow(1).MinWidth(0)
			const fullSearchWidth = 4*theme.FontSizeBody + theme.IconSmall + 3*theme.Space2
			fullSearch := queryBox.Bounds().W >= fullSearchWidth
			placeholder := "筛选"
			var clearQuery func()
			if fullSearch {
				placeholder = "筛选文件"
				clearQuery = func() { p.searchWorkspaceFiles(c, tab, t) }
			}
			queryBox.DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
				if (bounds.W >= fullSearchWidth) != fullSearch {
					c.AnimationFrame()
				}
			}).Children(func() {
				input := kit.Input(c, &t.query, kit.InputProps{Label: "Search project files", Placeholder: placeholder, Leading: icon.Search, Key: "files-query",
					OnClear: clearQuery})
				kit.Tooltip(c, input, "按文件名或路径筛选。回车打开首项，Esc 清除。")
				input.OnShortcut(0, ui.KeyEscape, func() {
					if t.query != "" {
						t.query = ""
						p.searchWorkspaceFiles(c, tab, t)
					}
				})
				input.OnShortcut(0, ui.KeyDown, func() {
					if t.onlyChanges && t.query == "" {
						t.changesTree.outline.List.Focus(c)
					} else if t.matched == t.query && len(t.matches) > 0 {
						t.results.Focus(c)
					}
				})
				input.OnSubmit(func() {
					if t.query != "" {
						t.openFirst = true
						c.AnimationFrame()
					}
				})
				if input.Changed() {
					p.searchWorkspaceFiles(c, tab, t)
				}
			})
			if changedFiles != nil {
				tooltip := "只显示 Git 已列出的改动"
				if t.onlyChanges {
					tooltip = "显示全部文件"
				}
				workspaceFileIconButton(c, icon.Filter, "只看改动", kit.IconButtonProps{Key: "files-only-changes", Tooltip: tooltip, Selected: t.onlyChanges,
					OnClick: func() {
						t.peek = workspaceKeyboardPreview{}
						t.onlyChanges = !t.onlyChanges
						t.openFirst = false
						if t.onlyChanges && t.index == nil {
							p.indexWorkspaceFiles(tab.ID, t)
						}
					}}).Description(tooltip)
			}
		})
	})
	if t.notice != "" {
		kit.Text(c, t.notice, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "files-notice"}).Padding(0, 8, 8, 8).Role(ui.RoleStatus)
	}
	if p.workspaceFileChangesOmitted() {
		kit.Text(c, "部分 Git 状态未显示", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "files-git-limited"}).
			Padding(0, 8, 8, 8).Tooltip("仓库改动较多，部分 Git 状态未显示").Role(ui.RoleStatus)
	}
	ui.Column(c.Key("files-body")).Label("Project files body").FillWidth().Grow(1).MinHeight(0).Children(func() {
		if t.onlyChanges || t.query != "" {
			if !t.onlyChanges {
				changedFiles = nil
			}
			p.buildWorkspaceFileResults(c, tab, t, changedFiles)
			return
		}
		p.buildWorkspaceFileTree(c, tab, t)
	})
}

func (p *NativePage) workspaceFileTreeRefreshable(tab *hub.WorkspaceTab, tree *workspaceFileTree) bool {
	active := p.workspaceFileTreeTab()
	if active == nil || active.ID != tab.ID || p.workspaceActiveFileTree() != tree || tree.hidden || tree.refreshing || !p.workspaceResourcesVisible() {
		return false
	}
	root := tree.folders["."]
	return root == nil || !root.loading || root.loaded
}

func (p *NativePage) refreshWorkspaceFileTree(tab *hub.WorkspaceTab, tree *workspaceFileTree) {
	if p.workspaceFileTreeRefreshable(tab, tree) {
		p.refreshWorkspaceFiles(tab.ID, tree)
	}
}

func (p *NativePage) buildWorkspaceFileTreeMenu(m *ui.Menu, tab *hub.WorkspaceTab, tree *workspaceFileTree) {
	key := p.workspaceResourceReadingMenuKey(tab) + "refresh-tree"
	if m.Item("刷新项目文件").ID(key).Disabled(!p.workspaceFileTreeRefreshable(tab, tree)).Chosen() {
		p.refreshWorkspaceFileTree(tab, tree)
	}
}

// searchWorkspaceFiles follows the query: it keeps it on the tab, builds
// the index on the first search and leaves the tree as it was.
func (p *NativePage) searchWorkspaceFiles(c *ui.Context, tab *hub.WorkspaceTab, t *workspaceFileTree) {
	t.peek = workspaceKeyboardPreview{}
	t.cancelSearch()
	t.matchAfter = c.Now().Add(55 * time.Millisecond)
	t.openFirst = false
	if len(t.query) > 256 {
		t.query = toolSearchQuery(t.query[:256])
	}
	if tab.Query != t.query {
		tab.Query = t.query
		tab.After = ""
		p.changedWorkspaceResources()
	}
	if (t.query != "" || t.onlyChanges) && t.index == nil && !t.indexing {
		t.indexProblem = ""
		p.indexWorkspaceFiles(tab.ID, t)
	}
}

// Arrow keys move immediately. Only a settled cursor may start a preview.
// No timer goroutine or queued read survives a change of selection.
type workspaceKeyboardPreview struct {
	moved bool
	file  string
	due   time.Time
}

func (k *workspaceKeyboardPreview) observe(ev ui.InputEvent) {
	if ev.Kind == ui.InputPointerDown {
		*k = workspaceKeyboardPreview{}
		return
	}
	if ev.Kind != ui.InputKeyDown {
		return
	}
	switch ev.Key {
	case ui.KeyDown, ui.KeyUp, ui.KeyLeft, ui.KeyRight, ui.KeyPageDown, ui.KeyPageUp, ui.KeyHome, ui.KeyEnd:
		k.moved = true
	case ui.KeyEnter, ui.KeyEscape:
		*k = workspaceKeyboardPreview{}
	}
}

func (p *NativePage) followFileCursor(c *ui.Context, tab *hub.WorkspaceTab, t *workspaceFileTree, list ui.Element, file string) {
	k := &t.peek
	list.ObserveInput(k.observe)
	if !list.Focused() || file == "" || list.Submitted() || t.refreshing || t.pinCancel != nil || p.resources.pathOpen != nil {
		*k = workspaceKeyboardPreview{}
		return
	}
	if k.moved {
		*k = workspaceKeyboardPreview{file: file, due: c.Now().Add(90 * time.Millisecond)}
	}
	if k.file != file {
		*k = workspaceKeyboardPreview{}
		return
	}
	if c.Now().Before(k.due) {
		c.AnimationFrame()
		return
	}
	*k = workspaceKeyboardPreview{}
	p.selectWorkspaceTreeFile(tab, t, file, false)
	c.AnimationFrame()
}

func (p *NativePage) buildWorkspaceFileTree(c *ui.Context, tab *hub.WorkspaceTab, t *workspaceFileTree) {
	root := t.folders["."]
	switch {
	case root == nil || !root.loaded && len(root.entries) == 0 && root.problem == "":
		ui.Column(c.Key("files-first")).FillWidth().Padding(32, 12, 0, 12).Children(func() {
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在列出项目文件…", Key: "files-listing"}).Label("Listing project files")
		})
		return
	case !root.loaded && len(root.entries) == 0:
		ui.Column(c.Key("files-root-error")).FillWidth().Padding(32, 12, 0, 12).Children(func() {
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyError, Title: "无法列出项目文件", Description: "项目文件夹" + root.problem + "。", Key: "files-root-problem",
				Action: func() {
					kit.Button(c, "重试", kit.ButtonProps{Icon: icon.Refresh, Key: "files-root-retry", OnClick: func() { p.retryWorkspaceFolder(tab.ID, t, ".") }}).AlignSelf(ui.Center)
				}}).Label("Project files problem")
		})
		return
	}
	p.revealWorkspaceFile(c, t)
	t.outline.Generation = t.generation
	t.outline.List.Label = func(i int) string {
		key := t.outline.Item(i)
		if kind, _ := workspaceFileRowKind(key); kind != "" {
			return ""
		}
		return path.Base(key)
	}
	themed := workspaceBrowserOutlineTheme(c)
	var outline ui.Element
	doubleClicked := false
	ui.Themed(c, &themed).Background(ui.Transparent).FillWidth().Grow(1).MinHeight(0).Children(func() {
		outline = ui.Outline(c.Key("files-tree"), &t.outline, root.rows, t.children, func(key string) {
			doubleClicked = p.buildWorkspaceFileRow(c, tab, t, key) || doubleClicked
		}).Label("Project files tree").FillWidth().Grow(1).MinHeight(0).Padding(0, theme.Space1).FocusRing(false)
	})
	outline.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputText || ev.Text == "" {
			return false
		}
		// Native Outline type selection searches every visible depth. A
		// file tree's first-letter jump stays among the chosen row's siblings.
		parent := "."
		if t.selected >= 0 && t.selected < t.outline.Rows() {
			parent = path.Dir(t.outline.Item(t.selected))
		}
		prefix := strings.ToLower(ev.Text)
		for step := 1; step <= t.outline.Rows(); step++ {
			i := (max(t.selected, 0) + step) % t.outline.Rows()
			key := t.outline.Item(i)
			if entry, ok := t.entries[key]; ok && path.Dir(key) == parent && strings.HasPrefix(strings.ToLower(entry.Name), prefix) {
				t.outline.List.Choose(i)
				t.outline.List.ScrollIntoView(i)
				t.selectedPath = key
				break
			}
		}
		return true
	})
	if visible := outline.FocusVisible(); visible != t.focusVisible {
		t.focusVisible = visible
		c.AnimationFrame()
	}
	var candidate string
	if t.selected >= 0 && t.selected < t.outline.Rows() {
		key := t.outline.Item(t.selected)
		if !strings.HasPrefix(key, "\x00") {
			t.selectedPath = key
		}
		if e, ok := t.entries[key]; ok && !e.Directory && e.Unavailable == "" {
			candidate = e.Path
		}
	}
	p.followFileCursor(c, tab, t, outline, candidate)
	if outline.Submitted() && !doubleClicked && t.selected >= 0 && t.selected < t.outline.Rows() {
		p.activateWorkspaceFileRow(tab, t, t.outline.Item(t.selected), true)
		c.AnimationFrame()
	}
	// A folder the outline opened (Right, a click) is listed now; one it
	// closed while listing drops that listing's late result.
	for dir := range t.outline.Open.All() {
		if f := t.folders[dir]; f == nil {
			p.listWorkspaceFolder(tab.ID, t, dir)
		}
	}
	for dir, f := range t.folders {
		if dir != "." && f.loading && !f.loaded && !t.outline.Open.Has(dir) {
			f.cancel()
			t.discardFolder(dir)
			t.generation++
		}
	}
}

// revealWorkspaceFile chooses and shows the pending path once its row is
// in the tree, showing more of its folder when it is past the rows shown,
// or forgets it once its open folders are listed without it.
func (p *NativePage) revealWorkspaceFile(c *ui.Context, t *workspaceFileTree) {
	if t.reveal == "" {
		return
	}
	for dir := path.Dir(t.reveal); ; dir = path.Dir(dir) {
		if dir != "." && !t.outline.Open.Has(dir) {
			t.reveal = ""
			return
		}
		if f := t.folders[dir]; f == nil || f.loading {
			c.AnimationFrame() // still listing its folders
			return
		}
		if dir == "." {
			break
		}
	}
	if f := t.folders[path.Dir(t.reveal)]; f != nil && f.loaded {
		for i, entry := range f.entries {
			if entry.Path == t.reveal && i >= f.shown {
				f.shown = (i/workspaceFilesStep + 1) * workspaceFilesStep
				t.changed(path.Dir(t.reveal))
			}
		}
	}
	if row := t.rowOf(t.reveal); row >= 0 {
		t.outline.List.Choose(row)
		t.outline.List.ScrollIntoView(row)
		t.selectedPath = t.reveal
	}
	t.reveal = ""
}

// rowOf is the row the outline shows key on, as it flattens the tree, or -1.
func (t *workspaceFileTree) rowOf(key string) int {
	row := 0
	var walk func(items []string) int
	walk = func(items []string) int {
		for _, item := range items {
			if item == key {
				return row
			}
			row++
			if kids := t.children(item); kids != nil && t.outline.Open.Has(item) {
				if found := walk(kids); found >= 0 {
					return found
				}
			}
		}
		return -1
	}
	if root := t.folders["."]; root != nil {
		return walk(root.rows)
	}
	return -1
}

func (p *NativePage) buildWorkspaceFileRow(c *ui.Context, tab *hub.WorkspaceTab, t *workspaceFileTree, key string) (doubleClicked bool) {
	depth := workspaceFileDepth(key)
	selected := t.selected >= 0 && t.selected < t.outline.Rows() && t.outline.Item(t.selected) == key
	props := kit.TreeRowProps{Kind: kit.TreeFile, Compact: true, Level: depth, Selected: selected, Focused: selected && t.focusVisible, Key: "row"}
	if kind, dir := workspaceFileRowKind(key); kind != "" {
		f := t.folders[dir]
		props.Tone = kit.ToneSecondary
		props.Leading = func() {}
		var label string
		switch kind {
		case "loading":
			label = "正在列出…"
			props.Leading = func() { kit.Loader(c, theme.IconSmall, kit.ToneSecondary) }
		case "empty":
			label = "空文件夹"
		case "error":
			if f != nil {
				label = f.problem
			}
			props.Tone = kit.ToneDanger
			props.Leading = func() { kit.Icon(c, icon.Warning, kit.IconProps{Small: true, Tone: kit.ToneDanger, Key: "warning"}) }
			props.Trailing = func() {
				kit.IconButton(c, icon.Refresh, "重试", kit.IconButtonProps{Key: "retry", OnClick: func() { p.retryWorkspaceFolder(tab.ID, t, dir) }}).Shrink(0)
			}
		case "more":
			if f != nil {
				label = fmt.Sprintf("还有 %d 项未显示", len(f.entries)-min(f.shown, len(f.entries)))
			}
			props.Trailing = func() {
				kit.Button(c, "显示更多", kit.ButtonProps{Kind: kit.Ghost, Key: "show-more", OnClick: func() { p.showMoreWorkspaceFiles(t, dir) }}).Height(theme.ControlRow).AlignSelf(ui.Center)
			}
		case "cap":
			label = fmt.Sprintf("此文件夹超过 %d 项，只列出了其中 %d 项", product.WorkspaceDirectoryReadLimit, product.WorkspaceDirectoryReadLimit)
			props.Leading = func() { kit.Icon(c, icon.Info, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "info"}) }
		}
		kit.TreeRow(c, label, props).Background(ui.Transparent).Tooltip(label)
		return false
	}
	entry := t.entries[key]
	if entry.Directory {
		props.Kind = kit.TreeFolder
		props.Expanded = t.outline.Open.Has(key)
	} else {
		props.Icon = workspaceFileIcon(entry.Name)
	}
	props.Unavailable = entry.Unavailable != ""
	if !entry.Skipped {
		props.Meta = entry.Unavailable
	}
	change := p.workspaceFileChange(entry.Path, entry.Directory)
	if change.Missing {
		props.Tone = kit.ToneSecondary
	}
	if !props.Unavailable && change.Badge != "" {
		props.Trailing = func() { workspaceFileChangeMark(c, change, entry.Directory, selected) }
	}
	// Outline paints the neutral state across the hit target, outside the inner row.
	row := kit.TreeRow(c, entry.Name, props).Background(ui.Transparent).Label("Open resource " + entry.Path).Tooltip(entry.Path)
	if props.Meta != "" {
		row.Tooltip(props.Meta)
	} else if !props.Unavailable && change.Label != "" {
		row.Tooltip(entry.Path + " · " + change.Label)
	}
	if entry.Directory {
		if clicks := row.Clicks(); clicks > 0 {
			for range clicks {
				p.activateWorkspaceFileRow(tab, t, key, false)
			}
			if idx := t.rowOf(key); idx >= 0 {
				t.outline.List.Choose(idx)
				t.outline.List.Focus(c)
			}
		}
	} else {
		if row.RowClicked() {
			p.activateWorkspaceFileRow(tab, t, key, false)
		}
		doubleClicked = row.RowDoubleClicked()
		if doubleClicked {
			p.activateWorkspaceFileRow(tab, t, key, true)
		}
	}
	row.ContextMenu(func(m *ui.Menu) { p.buildWorkspaceFileMenu(c, m, entry.Path) })
	return doubleClicked
}

func workspaceFileIcon(name string) icon.Name {
	switch strings.ToLower(path.Ext(name)) {
	case ".go", ".rs", ".c", ".h", ".cpp", ".swift", ".java", ".kt", ".js", ".jsx", ".ts", ".tsx", ".py", ".rb", ".sh", ".html", ".css", ".sql":
		return icon.Code
	case ".json", ".jsonc", ".yaml", ".yml", ".toml", ".ini", ".xml", ".mod", ".sum", ".env":
		return icon.Settings
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".svg", ".avif":
		return icon.Image
	default:
		return icon.File
	}
}

func workspaceFileChangeMark(c *ui.Context, change workspaceFileChange, directory, selected bool) {
	text := change.Badge
	if directory {
		text = "•"
	}
	tone := kit.ToneSecondary
	switch {
	case selected:
		tone = kit.ToneInherit
	case change.Tone == kit.BadgeAccent:
		tone = kit.ToneAccent
	case change.Tone == kit.BadgeSuccess:
		tone = kit.ToneSuccess
	case change.Tone == kit.BadgeWarning:
		tone = kit.ToneWarning
	case change.Tone == kit.BadgeDanger:
		tone = kit.ToneDanger
	}
	kit.Text(c, text, kit.TextProps{Role: kit.RoleCaption, Tone: tone, Strong: true, SingleLine: true, Key: "file-change"}).
		Label(change.Label).Tooltip(change.Label).Shrink(0)
}

// activateWorkspaceFileRow previews a file on click and opens its own tab on
// double-click or Enter. Folder and status rows handle their own actions.
func (p *NativePage) activateWorkspaceFileRow(tab *hub.WorkspaceTab, t *workspaceFileTree, key string, pin bool) {
	if kind, dir := workspaceFileRowKind(key); kind != "" {
		switch kind {
		case "more":
			p.showMoreWorkspaceFiles(t, dir)
		case "error":
			p.retryWorkspaceFolder(tab.ID, t, dir)
		}
		return
	}
	entry, ok := t.entries[key]
	if !ok || entry.Unavailable != "" {
		return
	}
	if entry.Directory {
		if t.outline.Open.Has(key) {
			t.outline.Open.Remove(key)
		} else {
			t.outline.Open.Add(key)
			if t.folders[key] == nil {
				p.listWorkspaceFolder(tab.ID, t, key)
			}
		}
		return
	}
	p.selectWorkspaceTreeFile(tab, t, entry.Path, pin)
}

func (p *NativePage) showMoreWorkspaceFiles(t *workspaceFileTree, dir string) {
	if f := t.folders[dir]; f != nil && f.loaded {
		f.shown += workspaceFilesStep
		t.changed(dir)
	}
}

func (p *NativePage) selectWorkspaceTreeFile(treeTab *hub.WorkspaceTab, t *workspaceFileTree, file string, pin bool) {
	t.peek = workspaceKeyboardPreview{}
	p.cancelWorkspaceResourceOpen()
	t.cancelPin()
	t.notice = ""
	active := p.workspaceActiveResource()
	if active == nil {
		return
	}
	missing := p.workspaceFileChange(file, false).Missing && hub.ValidGitReviewPath(file)
	if !pin {
		if active.ID != treeTab.ID && workspacePreviewPath(active) == file {
			return
		}
		id := treeTab.ID
		if previous := t.preview; previous == nil || workspacePreviewPath(previous) != file || previous.Kind == "git-file" && !missing {
			p.observeWorkspaceResources()
			delete(p.resources.filePages, id)
			p.workspaceResourceSession().scroll[id] = &ui.ScrollState{}
			t.preview = &hub.WorkspaceTab{ID: id, Kind: "file", BranchID: t.branch, Title: file}
			if missing {
				t.preview.Kind, t.preview.URI, t.preview.Title = "git-file", file, path.Base(file)
			}
			if active.ID == id {
				p.closeWorkspaceResourcePage()
				p.loadWorkspaceFile(false, false, false)
				return
			}
		}
		if active.ID != id {
			p.activateWorkspaceResource(id)
		}
		return
	}
	if p.detail.Session.ID == t.session && p.detail.Session.ActiveBranchID != t.branch {
		return
	}
	for _, tab := range p.workspaceResourceSession().view.Tabs {
		if tab.BranchID == t.branch && tab.Kind == "file" && workspacePreviewPath(&tab) == file {
			p.activateWorkspaceResource(tab.ID)
			return
		}
	}
	if missing {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: "git-file", BranchID: t.branch, URI: file, Title: path.Base(file)})
		return
	}

	session := t.session
	ctx, cancel := context.WithCancel(p.ctx)
	seq := t.next()
	t.pinCancel, t.pinSeq = cancel, seq
	go func() {
		defer cancel()
		tab, err := p.api().WorkspaceFileTab(ctx, session, file)
		if err == nil && tab.BranchID != t.branch {
			err = product.ErrWorkspaceReferenceChanged
		}
		p.dispatch(func() {
			if p.selected != session || p.resources.session != session || p.workspaceActiveFileTree() != t || t.pinSeq != seq {
				return
			}
			t.pinCancel, t.pinSeq = nil, 0
			if p.detail.Session.ID == session && p.detail.Session.ActiveBranchID != t.branch {
				return
			}
			if err != nil {
				t.notice = workspaceResourceProblem(err, "无法打开这个文件：")
				return
			}
			p.openWorkspaceResource(tab)
		})
	}()
}

// buildWorkspaceFileMenu is a row's read-only menu: copy its paths, or show
// it in Finder. Nothing opens or runs it.
func (p *NativePage) buildWorkspaceFileMenu(c *ui.Context, m *ui.Menu, relative string) {
	absolute := filepath.Join(p.detail.Session.Workspace, filepath.FromSlash(relative))
	if m.Item("复制路径").Chosen() {
		c.WriteClipboard(absolute)
	}
	if m.Item("复制相对路径").Chosen() {
		c.WriteClipboard(relative)
	}
	if m.Item("在 Finder 中显示").Chosen() {
		if err := p.dataShowItem(absolute); err != nil {
			if t := p.workspaceActiveFileTree(); t != nil {
				t.notice = err.Error()
			}
		}
	}
}

func (p *NativePage) workspaceActiveFileTree() *workspaceFileTree {
	if tab := p.workspaceFileTreeTab(); tab != nil {
		return p.resources.files[tab.ID]
	}
	return nil
}

// workspaceFileTreeTab finds the same tree while browsing a temporary or
// pinned preview in the current branch.
func (p *NativePage) workspaceFileTreeTab() *hub.WorkspaceTab {
	tab := p.workspaceActiveResource()
	if tab == nil || tab.Kind == "files" {
		return tab
	}
	if tab.Kind != "file" && tab.Kind != "git-file" || p.detail.Session.ID == p.selected && p.detail.Session.ActiveBranchID != tab.BranchID {
		return nil
	}
	view := &p.workspaceResourceSession().view
	for i := range view.Tabs {
		if t := &view.Tabs[i]; t.Kind == "files" && t.BranchID == tab.BranchID {
			return t
		}
	}
	return nil
}

func (p *NativePage) buildWorkspaceFileResults(c *ui.Context, tab *hub.WorkspaceTab, t *workspaceFileTree, changedFiles map[string]hub.GitChangedFile) {
	switch {
	case t.indexProblem != "":
		ui.Column(c.Key("files-index-error")).FillWidth().Padding(32, 12, 0, 12).Children(func() {
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyError, Title: "无法搜索项目文件", Description: t.indexProblem, Key: "files-index-problem",
				Action: func() {
					kit.Button(c, "重试", kit.ButtonProps{Icon: icon.Refresh, Key: "files-index-retry", OnClick: func() { p.indexWorkspaceFiles(tab.ID, t) }}).AlignSelf(ui.Center)
				}}).Label("Project search problem")
		})
		return
	case t.index == nil || (t.index.Limited && !t.index.Expanded):
		if t.index != nil && !t.indexing && !t.refreshing {
			p.indexWorkspaceFiles(tab.ID, t)
		}
		ui.Column(c.Key("files-indexing")).FillWidth().Padding(32, 12, 0, 12).Children(func() {
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在查找…", Key: "files-index-loading"}).Label("Searching project files")
		})
		return
	}
	var gitRevision uint64
	if changedFiles != nil {
		gitRevision = p.resources.fileChanges.filesRevision
	}
	browseChanges := changedFiles != nil && t.query == ""
	activePath := ""
	if browseChanges {
		if current := p.workspaceActiveFilePreview(); current != nil {
			activePath = workspacePreviewPath(current)
		}
	}
	rebuildMatches := t.matchesStale || t.matched != t.query || t.matchedGit != gitRevision
	if rebuildMatches {
		if t.matched != t.query && !t.openFirst && c.Now().Before(t.matchAfter) {
			c.AnimationFrame()
			return
		}
		selectedPath := ""
		if t.result >= 0 && t.result < len(t.matches) && t.matched == t.query {
			selectedPath = t.matches[t.result].Path
		}
		matches, ready := p.workspaceMatches(t, gitRevision, changedFiles)
		if !ready {
			return
		}
		t.matches = matches
		t.matched, t.matchedGit, t.shownMatches = t.query, gitRevision, workspaceFilesResultsStep
		t.matchesStale = false
		if browseChanges {
			paths := make([]string, len(t.matches))
			for i, match := range t.matches {
				paths[i] = match.Path
			}
			t.changesTree.update(paths)
		} else if selected := slices.IndexFunc(t.matches, func(match projectfiles.FileMatch) bool { return match.Path == selectedPath }); selected >= 0 {
			t.shownMatches = max(t.shownMatches, (selected/workspaceFilesResultsStep+1)*workspaceFilesResultsStep)
			t.results.Choose(selected)
			t.results.ScrollIntoView(selected)
		} else {
			t.results.Choose(0)
			t.results.ScrollTo(0, ui.Start)
		}
	}
	if t.openFirst {
		t.openFirst = false
		if len(t.matches) > 0 && !t.matches[0].Skipped {
			p.openWorkspaceFileResult(c, tab, t, 0, false)
			return
		}
	}
	limited := "只在前 " + fmt.Sprint(projectfiles.SearchNodes) + " 项中筛选"
	if len(t.matches) == 0 {
		title := "没有匹配的文件"
		description := ""
		if changedFiles != nil {
			title = "没有匹配的改动"
			if t.query == "" {
				title = "没有可显示的改动"
			}
		}
		if t.index.Limited {
			description += limited + "。"
		}
		ui.Column(c.Key("files-no-results")).FillWidth().Padding(32, 12, 0, 12).Children(func() {
			kit.EmptyState(c, kit.EmptyStateProps{Icon: icon.Filter, Title: title, Description: description, Key: "files-none"}).Label("No matching project files")
		})
		return
	}
	if browseChanges {
		p.buildWorkspaceChangedFilesTree(c, tab, t, activePath)
		if t.index.Limited {
			kit.Text(c, limited, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "partial-text"}).Label("Partial search")
		}
		return
	}
	shown := min(t.shownMatches, len(t.matches))
	rows := shown
	if shown < len(t.matches) {
		rows++ // 显示更多结果
	}
	if t.index.Limited {
		rows++ // the partial note
	}
	t.results.Key = func(i int) any {
		if i < shown {
			return t.matches[i].Path
		}
		return fmt.Sprint("\x00", i-shown)
	}
	t.results.Label = func(i int) string {
		if i < shown {
			return t.matches[i].Name
		}
		return ""
	}
	themed := *c.Theme()
	themed.Accent, themed.InactiveAccent, themed.AccentText, themed.SurfaceHover = ui.Transparent, ui.Transparent, theme.UI(theme.Of(c).Text), ui.Transparent
	var list ui.Element
	doubleClicked := false
	ui.Themed(c, &themed).Background(ui.Transparent).FillWidth().Grow(1).MinHeight(0).Children(func() {
		list = ui.List(c.Key("files-results"), &t.results, rows).Label("Project file results").FillWidth().Grow(1).MinHeight(0).Padding(0, theme.Space1).FocusRing(false).Rows(func(row ui.ListRow) {
			i := row.Index
			switch {
			case i < shown:
				doubleClicked = p.buildWorkspaceFileResult(row.Context, tab, t, i, row.Selected(), row.Selected() && row.ListFocused()) || doubleClicked
			case i == shown && shown < len(t.matches):
				ui.Row(row.Context.Key("more")).FillWidth().Padding(4, 8).Children(func() {
					kit.Button(row.Context, "显示更多结果", kit.ButtonProps{Kind: kit.Ghost, Key: "more-results", OnClick: func() { t.shownMatches += workspaceFilesResultsStep }}).Height(theme.ControlRow)
				})
			default:
				ui.Row(row.Context.Key("partial")).Label("Partial search").FillWidth().Padding(8).Gap(8).AlignItems(ui.Center).Children(func() {
					kit.Icon(row.Context, icon.Info, kit.IconProps{Small: true, Key: "info"})
					kit.Text(row.Context, limited, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "partial-text"}).Grow(1).MinWidth(0)
				})
			}
		})
	})
	var candidate string
	if t.result >= 0 && t.result < shown {
		if m := t.matches[t.result]; !m.Directory && !m.Skipped {
			candidate = m.Path
		}
	}
	p.followFileCursor(c, tab, t, list, candidate)
	// MyGo also reports a row's double click as a list submission. Only
	// the independent keyboard submission should request a preview here.
	if list.Submitted() && !doubleClicked {
		p.openWorkspaceFileResult(c, tab, t, t.result, false)
	}
}

// buildWorkspaceFileResult is one result: the name with the hit in the
// accent, the parent folder below with its hit only when the name has none.
func (p *NativePage) buildWorkspaceFileResult(c *ui.Context, tab *hub.WorkspaceTab, t *workspaceFileTree, i int, selected, focused bool) (doubleClicked bool) {
	match := t.matches[i]
	pl := theme.Of(c)
	fill := theme.UI(pl.Transparent)
	if selected && !match.Skipped {
		fill = theme.UI(pl.Border)
	}
	glyph := workspaceFileIcon(match.Name)
	if match.Directory {
		glyph = icon.Folder
	}
	parent := match.Parent
	if parent == "" {
		parent = "根目录"
	}
	row := ui.Row(c.Key("result")).Label("Open resource "+match.Path).FillWidth().MinWidth(0).
		Padding(theme.Space1, theme.Space2).Gap(theme.Space2).Radius(theme.RadiusSmall).AlignItems(ui.Center).Background(fill)
	accent := theme.UI(pl.Accent)
	nameColor := theme.UI(pl.Text)
	pathColor := theme.UI(pl.Secondary)
	hitColor := accent
	iconTone := kit.ToneSecondary
	if selected && !match.Skipped {
		pathColor, hitColor = nameColor, nameColor
		iconTone = kit.ToneInherit
	}
	var change workspaceFileChange
	if match.Skipped {
		nameColor = theme.UI(pl.Secondary)
		row.Disabled(true).Tooltip(match.Path)
	} else {
		row.Cursor(ui.CursorPointer)
		if !selected && row.Hovered() {
			row.Background(theme.UI(pl.Hover))
		}
		change = p.workspaceFileChange(match.Path, match.Directory)
		if change.Label != "" {
			row.Tooltip(match.Path + " · " + change.Label)
		}
	}
	row.DrawOver(func(pt *ui.Painter, r ui.Rect) {
		if focused && !match.Skipped {
			kit.InlineFocus(pt, r, theme.RadiusSmall, accent)
		}
	})
	row.Children(func() {
		kit.Icon(c, glyph, kit.IconProps{Small: true, Tone: iconTone, Key: "g"})
		ui.Column(c.Key("copy")).Label(match.Path).Grow(1).MinWidth(0).Children(func() {
			workspaceFileHitText(c, "name", match.Name, match.NameHit, match.NameMatch && !match.Skipped, theme.FontSizeBody, nameColor, hitColor)
			hit := match.ParentHit
			workspaceFileHitText(c, "path", parent, hit, !match.Skipped && !match.NameMatch && hit[1] > hit[0], theme.FontSizeCaption, pathColor, hitColor).TruncateStart()
		})
		if change.Badge != "" {
			workspaceFileChangeMark(c, change, match.Directory, selected)
		}
	})
	if row.RowClicked() {
		p.openWorkspaceFileResult(c, tab, t, i, false)
	}
	doubleClicked = row.RowDoubleClicked()
	if doubleClicked && !match.Directory {
		p.openWorkspaceFileResult(c, tab, t, i, true)
	}
	row.ContextMenu(func(m *ui.Menu) { p.buildWorkspaceFileMenu(c, m, match.Path) })
	return doubleClicked
}

// workspaceFileHitText applies emphasis to the matched span of a single line.
func workspaceFileHitText(c *ui.Context, key, text string, hit [2]int, highlight bool, size float32, color, accent ui.Color) ui.Element {
	return ui.RichText(c.Key(key)).FontSize(size).LineHeight(theme.LineNormal).TextColor(color).SingleLine().MinWidth(0).Children(func() {
		if !highlight || hit[0] < 0 || hit[1] > len(text) || hit[0] >= hit[1] {
			ui.Text(c, text)
			return
		}
		if hit[0] > 0 {
			ui.Text(c, text[:hit[0]])
		}
		ui.Text(c, text[hit[0]:hit[1]]).FontWeight(theme.FontWeightStrong).TextColor(accent)
		if hit[1] < len(text) {
			ui.Text(c, text[hit[1]:])
		}
	})
}

// openWorkspaceFileResult previews or pins a match. A folder clears the
// search and reveals the folder in the tree with its parents open.
func (p *NativePage) openWorkspaceFileResult(c *ui.Context, tab *hub.WorkspaceTab, t *workspaceFileTree, i int, pin bool) {
	if t.query == "" && !t.onlyChanges || t.index == nil || t.matched != t.query || i < 0 || i >= min(t.shownMatches, len(t.matches)) {
		return
	}
	match := t.matches[i]
	if match.Skipped {
		return
	}
	if !match.Directory {
		p.selectWorkspaceTreeFile(tab, t, match.Path, pin)
		return
	}
	t.query = ""
	p.searchWorkspaceFiles(c, tab, t)
	for dir := path.Dir(match.Path); dir != "."; dir = path.Dir(dir) {
		t.outline.Open.Add(dir)
	}
	t.reveal = match.Path
	p.ensureWorkspaceFiles(tab)
	t.outline.List.Focus(c)
}
