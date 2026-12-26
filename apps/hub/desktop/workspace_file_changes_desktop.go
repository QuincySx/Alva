//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const (
	workspaceFileGitPoll     = 2 * time.Second
	workspaceFileGitSlowPoll = 10 * time.Second
	workspaceFileGitTimeout  = 8 * time.Second
)

type workspaceFileChange struct {
	Label   string
	Badge   string
	Tone    kit.BadgeTone
	Missing bool
	CanDiff bool
}

type workspaceFileGitScope struct {
	session, branch, workspace string
}

type workspaceFileGitSelection struct {
	scope    workspaceFileGitScope
	id, path string
}

type workspaceFileGitRead struct {
	ctx       context.Context
	cancel    context.CancelFunc
	discarded bool
}

func newWorkspaceFileGitRead(ctx context.Context) *workspaceFileGitRead {
	ctx, cancel := context.WithTimeout(ctx, workspaceFileGitTimeout)
	return &workspaceFileGitRead{ctx: ctx, cancel: cancel}
}

func (r *workspaceFileGitRead) stop() {
	if r != nil {
		r.discarded = true
		r.cancel()
	}
}

type workspaceFileGitDiff struct {
	selection        workspaceFileGitSelection
	overridden, open bool
	side             string
	request          hub.GitDiffRequest
	after            time.Time
	loaded           bool
	hunkCount        int
	value            hub.GitFileDiff
	view             *editor.DiffState
	images           *workspaceGitImages
	problem          string
}

type workspaceFileChangesState struct {
	scope                workspaceFileGitScope
	files                map[string]hub.GitChangedFile
	filesRevision        uint64
	directories          map[string]bool
	added, removed       []string
	after                time.Time
	statusReady          bool
	statusProblem        string
	omitted              int
	statusPath           string
	selectedChecked      bool
	statusRead, diffRead *workspaceFileGitRead
	diff                 workspaceFileGitDiff
}

func (p *NativePage) workspaceFileChangeScope() workspaceFileGitScope {
	if p.api().Operations == nil || p.api().GitReview() == nil || p.isWorkspaceSettings() || !p.workspaceResourcesVisible() {
		return workspaceFileGitScope{}
	}
	session := p.detail.Session
	if session.ID != p.selected || session.DeletedAt != 0 || session.ActiveBranchID == "" || !filepath.IsAbs(session.Workspace) {
		return workspaceFileGitScope{}
	}
	return workspaceFileGitScope{session.ID, session.ActiveBranchID, session.Workspace}
}

func (p *NativePage) workspaceFileChangesActive() workspaceFileGitScope {
	scope := p.workspaceFileChangeScope()
	if scope.session == "" || p.ctx.Err() != nil || p.window != nil && !p.window.IsVisible() {
		return workspaceFileGitScope{}
	}
	if tab := p.workspaceActiveResource(); tab != nil && tab.BranchID == scope.branch {
		switch tab.Kind {
		case "files", "file", "git-file":
			return scope
		}
	}
	return workspaceFileGitScope{}
}

func (s *workspaceFileChangesState) resetDiff(selection workspaceFileGitSelection) {
	s.diffRead.stop()
	s.diff = workspaceFileGitDiff{selection: selection}
}

func (p *NativePage) stopWorkspaceFileChanges() {
	s := &p.resources.fileChanges
	s.statusRead.stop()
	s.after = time.Time{}
	s.resetDiff(workspaceFileGitSelection{})
}

func (p *NativePage) refreshWorkspaceFileChanges() {
	s := &p.resources.fileChanges
	s.statusRead.stop()
	s.diffRead.stop()
	s.after, s.diff.after = time.Time{}, time.Time{}
	p.pollWorkspaceFileChanges()
}

// pollWorkspaceFileChanges shares the window's observation tick. Each read
// slot holds its admission until the service call actually returns.
func (p *NativePage) pollWorkspaceFileChanges() {
	s := &p.resources.fileChanges
	scope := p.workspaceFileChangesActive()
	if scope.session == "" {
		if s.diff.selection != (workspaceFileGitSelection{}) || s.statusRead != nil {
			p.stopWorkspaceFileChanges()
		}
		return
	}
	if s.scope != scope {
		p.stopWorkspaceFileChanges()
		s.scope, s.files, s.directories, s.added, s.removed = scope, nil, nil, nil, nil
		s.filesRevision++
		s.statusReady, s.statusProblem = false, ""
		s.omitted, s.statusPath, s.selectedChecked = 0, "", false
	}
	now := time.Now()
	selected := p.workspaceFileDiffSelection(scope).path
	if s.statusRead == nil && (!now.Before(s.after) || s.omitted > 0 && selected != s.statusPath) {
		p.readWorkspaceFileChanges(s, scope, selected)
	}
	p.pollWorkspaceFileDiff(s, scope, now)
}

func (p *NativePage) readWorkspaceFileChanges(s *workspaceFileChangesState, scope workspaceFileGitScope, selected string) {
	read := newWorkspaceFileGitRead(p.ctx)
	s.statusRead = read
	service := p.api().GitReview()
	go func() {
		status, selectedChecked, err := service.StatusIncluding(read.ctx, scope.session, selected)
		var files map[string]hub.GitChangedFile
		var directories map[string]bool
		var added, removed []string
		if err == nil {
			workspace, resolveErr := filepath.EvalSymlinks(scope.workspace)
			if resolveErr != nil {
				err = resolveErr
			} else {
				files, directories, added, removed = projectWorkspaceFileChanges(workspace, status)
			}
		}
		p.dispatch(func() {
			readErr := read.ctx.Err()
			read.cancel()
			s.statusRead = nil
			if read.discarded || errors.Is(readErr, context.Canceled) || scope != p.workspaceFileChangesActive() {
				// The next selection could not use this slot until the old read returned.
				p.pollWorkspaceFileChanges()
				return
			}
			s.statusReady = true
			s.statusPath, s.selectedChecked = selected, selectedChecked
			s.after = time.Now().Add(workspaceFileGitPoll)
			if err == nil {
				s.statusProblem = ""
				if !maps.Equal(s.files, files) {
					s.filesRevision++
				}
				s.files, s.directories, s.added, s.removed = files, directories, added, removed
				s.omitted = status.Hidden()
			} else {
				s.statusProblem = err.Error()
				s.after = time.Now().Add(workspaceFileGitSlowPoll)
				if errors.Is(err, hub.ErrGitReviewNotRepository) {
					s.filesRevision++
					s.files, s.directories, s.added, s.removed, s.omitted = nil, nil, nil, nil, 0
				}
			}
			p.pollWorkspaceFileDiff(s, scope, time.Now())
		})
	}()
}

// projectWorkspaceFileChanges converts Git's top-level paths to the task's
// relative paths. A rename's former path can still be inspected as a deletion.
func projectWorkspaceFileChanges(workspace string, status hub.GitReviewStatus) (map[string]hub.GitChangedFile, map[string]bool, []string, []string) {
	prefix, err := filepath.Rel(status.Toplevel, workspace)
	if err != nil || !filepath.IsLocal(prefix) {
		return nil, nil, nil, nil
	}
	if prefix == "." {
		prefix = ""
	} else {
		prefix = filepath.ToSlash(prefix) + "/"
	}
	files := make(map[string]hub.GitChangedFile, len(status.Files))
	directories := make(map[string]bool)
	add := func(file hub.GitChangedFile) {
		relative, ok := strings.CutPrefix(file.Path, prefix)
		if !ok || relative == "." || !hub.ValidGitReviewPath(relative) {
			return
		}
		previous := files[relative]
		previous.Path = file.Path
		if file.Staged != hub.GitUnchanged {
			previous.Staged, previous.OrigPath = file.Staged, file.OrigPath
		}
		if file.Unstaged != hub.GitUnchanged {
			previous.Unstaged = file.Unstaged
		}
		previous.Submodule = previous.Submodule || file.Submodule
		files[relative] = previous
		for dir := path.Dir(relative); dir != "."; dir = path.Dir(dir) {
			directories[dir] = true
		}
	}
	for _, file := range status.Files {
		add(file)
		if file.Staged == hub.GitRenamed && file.OrigPath != "" {
			add(hub.GitChangedFile{Path: file.OrigPath, Staged: hub.GitDeleted})
		}
	}
	var added, removed []string
	for relative, file := range files {
		switch {
		case workspaceFileGitMissing(file):
			removed = append(removed, relative)
		case file.Unstaged == hub.GitUntracked || file.Staged == hub.GitAdded || file.Staged == hub.GitRenamed || file.Staged == hub.GitCopied:
			added = append(added, relative)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	return files, directories, added, removed
}

func workspaceFileGitMissing(file hub.GitChangedFile) bool {
	return file.Unstaged == hub.GitDeleted || file.Staged == hub.GitDeleted && file.Unstaged == hub.GitUnchanged
}

func (p *NativePage) workspaceFileChange(relative string, directory bool) workspaceFileChange {
	s := &p.resources.fileChanges
	if s.scope.session == "" || s.scope != p.workspaceFileChangeScope() {
		return workspaceFileChange{}
	}
	if directory {
		if s.directories[relative] {
			return workspaceFileChange{Badge: "M", Label: "目录内有 Git 改动", Tone: kit.BadgeAccent}
		}
		return workspaceFileChange{}
	}
	file, ok := s.files[relative]
	if !ok {
		return workspaceFileChange{}
	}
	if file.Conflicted() {
		return workspaceFileChange{Badge: "!", Label: "Git 冲突", Tone: kit.BadgeDanger}
	}
	change := file.Unstaged
	if change == hub.GitUnchanged {
		change = file.Staged
	}
	badge, tone := workspaceGitBadge(change)
	label := ""
	if file.Staged != hub.GitUnchanged {
		label = "已暂存 · " + workspaceFileGitChangeName(file.Staged)
	}
	if file.Unstaged != hub.GitUnchanged {
		if label != "" {
			label += " ／ "
		}
		if file.Unstaged == hub.GitUntracked {
			label += "未跟踪"
		} else {
			label += "未暂存 · " + workspaceFileGitChangeName(file.Unstaged)
		}
	}
	return workspaceFileChange{Badge: badge, Label: label, Tone: tone, Missing: workspaceFileGitMissing(file), CanDiff: true}
}

func workspaceFileGitChangeName(change hub.GitChange) string {
	switch change {
	case hub.GitAdded:
		return "新增"
	case hub.GitDeleted:
		return "删除"
	case hub.GitRenamed:
		return "重命名"
	case hub.GitCopied:
		return "复制"
	case hub.GitTypeChanged:
		return "类型变化"
	default:
		return "修改"
	}
}

func (p *NativePage) workspaceRemovedFiles() []string {
	s := &p.resources.fileChanges
	if s.scope.session == "" || s.scope != p.workspaceFileChangesActive() {
		return nil
	}
	return s.removed
}

func (p *NativePage) workspaceAddedFiles() []string {
	s := &p.resources.fileChanges
	if s.scope.session == "" || s.scope != p.workspaceFileChangesActive() {
		return nil
	}
	return s.added
}

func (p *NativePage) workspaceFileChangesOmitted() bool {
	s := &p.resources.fileChanges
	return s.scope.session != "" && s.scope == p.workspaceFileChangesActive() && s.omitted > 0
}

func (s *workspaceFileChangesState) checkedPath(path string) bool {
	return s.statusReady && s.statusProblem == "" && (s.omitted == 0 || s.selectedChecked && s.statusPath == path)
}

func (p *NativePage) workspaceFileDiffSelection(scope workspaceFileGitScope) workspaceFileGitSelection {
	if scope.session != "" {
		if tab := p.workspaceActiveFilePreview(); tab != nil && tab.BranchID == scope.branch {
			relative := workspacePreviewPath(tab)
			if relative != "." && hub.ValidGitReviewPath(relative) {
				return workspaceFileGitSelection{scope, tab.ID, relative}
			}
		}
	}
	return workspaceFileGitSelection{}
}

func (p *NativePage) workspaceFileDiffOpen() bool {
	selection := p.workspaceFileDiffSelection(p.workspaceFileChangesActive())
	if selection.id == "" {
		return false
	}
	s := &p.resources.fileChanges
	file, found := s.files[selection.path]
	if s.scope == selection.scope && !found && s.checkedPath(selection.path) {
		return false
	}
	if s.diff.selection == selection && s.diff.overridden {
		return s.diff.open
	}
	tab := p.workspaceActiveFilePreview()
	if s.scope != selection.scope || !s.statusReady || !found {
		return tab.Kind == "git-file"
	}
	return workspaceFileGitMissing(file)
}

func (p *NativePage) toggleWorkspaceFileDiff() {
	scope := p.workspaceFileChangesActive()
	selection := p.workspaceFileDiffSelection(scope)
	if selection.id == "" {
		return
	}
	s := &p.resources.fileChanges
	open := !p.workspaceFileDiffOpen()
	s.resetDiff(selection)
	s.diff.overridden, s.diff.open = true, open
	p.syncWorkspaceFileMedia()
	p.pollWorkspaceFileDiff(s, scope, time.Now())
}

func (p *NativePage) selectWorkspaceFileDiffSide(side string) {
	s := &p.resources.fileChanges
	if s.diff.side != side {
		s.diff.side = side
		p.pollWorkspaceFileDiff(s, p.workspaceFileChangesActive(), time.Now())
	}
}

func (p *NativePage) pollWorkspaceFileDiff(s *workspaceFileChangesState, scope workspaceFileGitScope, now time.Time) {
	selection := p.workspaceFileDiffSelection(scope)
	if s.diff.selection != selection {
		s.resetDiff(selection)
	}
	if s.scope != scope || selection.id == "" {
		return
	}
	file, found := s.files[selection.path]
	if !found && s.checkedPath(selection.path) {
		s.resetDiff(selection)
		return
	}
	if !p.workspaceFileDiffOpen() || s.statusProblem != "" {
		return
	}
	staged, unstaged := file.Staged != hub.GitUnchanged, file.Unstaged != hub.GitUnchanged
	request := hub.GitDiffRequest{}
	if found && !file.Conflicted() {
		request = hub.GitDiffRequest{Path: file.Path, Side: hub.GitDiffUnstaged}
		if staged && (!unstaged || s.diff.side == hub.GitDiffStaged) {
			request.Side, request.OrigPath = hub.GitDiffStaged, file.OrigPath
		}
	}
	if s.diff.request != request {
		s.diffRead.stop()
		s.diff.request, s.diff.after = request, time.Time{}
		s.diff.images = nil
		s.diff.loaded, s.diff.value, s.diff.view, s.diff.problem, s.diff.hunkCount = false, hub.GitFileDiff{}, nil, "", 0
	}
	if request.Path == "" || s.diffRead != nil || now.Before(s.diff.after) {
		return
	}
	read := newWorkspaceFileGitRead(p.ctx)
	s.diffRead = read
	service := p.api().GitReview()
	cached := s.diff.images
	go func() {
		diff, images, err := readWorkspaceGitComparison(read.ctx, service, scope.session, request, cached)
		p.dispatch(func() {
			readErr := read.ctx.Err()
			read.cancel()
			s.diffRead = nil
			if read.discarded || errors.Is(readErr, context.Canceled) || s.diff.selection != selection || s.diff.request != request ||
				p.workspaceFileDiffSelection(p.workspaceFileChangesActive()) != selection || !p.workspaceFileDiffOpen() {
				p.pollWorkspaceFileChanges()
				return
			}
			s.diff.after = time.Now().Add(workspaceFileGitPoll)
			if err != nil {
				s.diff.problem = err.Error()
				return
			}
			s.diff.problem = ""
			if s.diff.loaded && s.diff.value == diff && s.diff.images == images {
				return
			}
			s.diff.images = images
			s.diff.loaded, s.diff.value, s.diff.view, s.diff.hunkCount = true, diff, nil, 0
			if !diff.TooLarge && !diff.Binary && diff.Old != diff.New {
				s.diff.view = newWorkspaceGitDiffState(diff)
			}
		})
	}()
}

func (p *NativePage) buildWorkspaceFileDiff(c *ui.Context) {
	s := &p.resources.fileChanges
	selection := p.workspaceFileDiffSelection(p.workspaceFileChangesActive())
	file, found := s.files[selection.path]
	diff := s.diff
	if diff.selection != selection {
		diff = workspaceFileGitDiff{}
	}
	ui.Column(c.Key("file-git-diff")).Label("项目文件 Git 差异").Grow(1).MinHeight(0).FillWidth().Children(func() {
		if s.scope != selection.scope || !s.statusReady {
			workspaceFileDiffNote(c, "正在读取 Git 改动…", kit.ToneSecondary)
			return
		}
		if s.statusProblem != "" {
			workspaceFileDiffNote(c, s.statusProblem, kit.ToneDanger)
			return
		}
		if !found {
			if s.checkedPath(selection.path) {
				workspaceFileDiffNote(c, "这个文件目前没有 Git 改动。", kit.ToneSecondary)
			} else if s.statusPath == selection.path && s.statusRead == nil {
				workspaceFileDiffNote(c, "这个文件未列入当前 Git 改动列表。", kit.ToneSecondary)
			} else {
				workspaceFileDiffNote(c, "正在核对这个文件的 Git 改动…", kit.ToneSecondary)
			}
			return
		}
		if file.Conflicted() {
			workspaceFileDiffNote(c, "这个文件有合并冲突，请在 Git 中处理。", kit.ToneWarning)
			return
		}
		if file.Staged != hub.GitUnchanged && file.Unstaged != hub.GitUnchanged {
			ui.Row(c.Key("sides")).Label("File diff sides").Padding(0, theme.Space3).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				buildWorkspaceGitDiffSides(c, file, diff.request.Side, p.selectWorkspaceFileDiffSide)
			})
		}
		value := diff.value
		switch {
		case diff.problem != "":
			workspaceFileDiffNote(c, diff.problem, kit.ToneDanger)
		case !diff.loaded:
			workspaceFileDiffNote(c, "正在读取差异…", kit.ToneSecondary)
		case value.TooLarge:
			workspaceFileDiffNote(c, "文件差异超过预览上限。", kit.ToneSecondary)
		case diff.images != nil:
			diff.images.build(c)
		case value.Binary:
			workspaceFileDiffNote(c, "二进制文件无法显示文本差异。", kit.ToneSecondary)
		case diff.view == nil:
			workspaceFileDiffNote(c, "文件文本没有变化。", kit.ToneSecondary)
		default:
			if value.Symlink {
				workspaceFileDiffNote(c, "比较符号链接的目标。", kit.ToneSecondary)
			}
			if value.Submodule {
				workspaceFileDiffNote(c, "比较子模块记录的提交。", kit.ToneSecondary)
			}
			p.buildWorkspaceDiffView(c, diff.view, &s.diff.hunkCount, "view", "Resource diff contents")
		}
	})
}

// File previews, Git and pinned comparisons must agree on the active hunk.
func (p *NativePage) buildWorkspaceDiffView(c *ui.Context, view *editor.DiffState, hunks *int, key, label string) {
	style := *p.codeStyle(c)
	style.Background, style.Added, style.Deleted = c.Theme().Surface, c.Theme().Success, c.Theme().Danger
	view.Theme = &style
	view.Font = ui.Font{Family: workspaceCodeFont, Size: theme.FontSizeBody}
	view.LineHeight = theme.LineReading
	hunkBorder := c.Theme().Border.Alpha(.5)
	navigation := ui.Row(c.Key("file-diff-hunks")).Label("File diff navigation").FillWidth().Height(26).Shrink(0).
		Padding(0, theme.Space3).Gap(theme.Space1).AlignItems(ui.Center).Justify(ui.End).
		Background(workspacePalette(c).subtle.Alpha(.38)).
		DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, hunkBorder, 0)
		})
	editor.DiffView(c.Key(key), view).Label(label).FillWidth().Grow(1).MinHeight(0)
	// DiffView registers its buffers with MyGo before we count hunks.
	// For large comparisons it will request a new frame after completion.
	if *hunks == 0 && !view.Comparing() {
		*hunks = len(view.Hunks())
		if *hunks > 0 {
			view.GoToHunk(0)
		}
	}
	count := *hunks
	if count < 2 {
		navigation.Hidden(true)
		return
	}
	navigation.Children(func() {
		current, inside := view.CurrentHunk()
		previous := current
		if inside {
			previous--
		}
		next := current + 1
		jump := func(to int) {
			view.SetSelectedLines(editor.DiffLineRange{}, false)
			view.GoToHunk(to)
		}
		workspaceFileIconButton(c, icon.ChevronUp, "上一处改动", kit.IconButtonProps{
			Key: "previous", Disabled: previous < 0, OnClick: func() { jump(previous) },
		})
		position := fmt.Sprintf("–/%d", count)
		if inside {
			position = fmt.Sprintf("%d/%d", current+1, count)
		}
		kit.Text(c, position, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "position"}).
			FontSize(11.5).FontFeatures("tnum").Role(ui.RoleStatus)
		workspaceFileIconButton(c, icon.ChevronDown, "下一处改动", kit.IconButtonProps{
			Key: "next", Disabled: next >= count, OnClick: func() { jump(next) },
		})
	})
}

func workspaceFileDiffNote(c *ui.Context, text string, tone kit.Tone) {
	kit.Text(c, text, kit.TextProps{Role: kit.RoleCaption, Tone: tone, Key: "note"}).FillWidth().Padding(theme.Space2, theme.Space3)
}
