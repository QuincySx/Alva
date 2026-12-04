// INPUT: Task-scoped resource tabs, approved Git reads and the shared Git diff renderer.
// OUTPUT: One durable right-pane tab per repository path and comparison side, with a cancellable bounded read of the active tab.
// POS: [L7 Hub UI] Persists only the location and re-reads the selected Git comparison on activation or refresh.
//go:build desktop

package hubdesktop

import (
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type workspaceGitPinnedSelection struct {
	session, workspace, tab string
	request                 hub.GitDiffRequest
}

type workspaceGitPinnedState struct {
	selection workspaceGitPinnedSelection
	read      *workspaceFileGitRead
	loaded    bool
	diff      hub.GitFileDiff
	view      *editor.DiffState
	images    *workspaceGitImages
	problem   string
}

func (s *workspaceGitPinnedState) reset(selection workspaceGitPinnedSelection) {
	s.read.stop()
	*s = workspaceGitPinnedState{selection: selection, read: s.read}
}

func (p *NativePage) bindWorkspaceGitPinnedPanel() workspacePanel {
	return workspacePanel{
		views: []workspacePanelView{{kind: "git-diff", reader: true,
			load: func(*hub.WorkspaceTab) { p.observeWorkspaceGitPinned() }, build: p.buildWorkspaceGitPinned,
			describe: describeWorkspaceGitPinned, reopen: reopenWorkspaceGitPinned,
		}},
		observe: p.observeWorkspaceGitPinned,
		stop:    func() { p.resources.gitPinned.reset(workspaceGitPinnedSelection{}) },
	}
}

func (p *NativePage) openWorkspaceGitPinned(request hub.GitDiffRequest) {
	scope := p.workspaceResourceEntryScope()
	if scope.branch == "" || p.Service.GitReview == nil || !p.workspaceGitVisible() {
		return
	}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "git-diff", BranchID: scope.branch, Title: toolSearchQuery(filepath.Base(request.Path)), GitDiff: &request})
}

func reopenWorkspaceGitPinned(open *hub.WorkspaceTab, next hub.WorkspaceTab) bool {
	if *open.GitDiff == *next.GitDiff {
		return false
	}
	open.GitDiff = next.GitDiff
	return true
}

func describeWorkspaceGitPinned(tab *hub.WorkspaceTab) workspacePanelTab {
	request := tab.GitDiff
	if request == nil {
		return workspacePanelTab{label: tab.Title, kitIcon: icon.FileDiff}
	}
	side := workspaceGitSideLabel(hub.GitChangedFile{}, request.Side)
	return workspacePanelTab{label: request.Path + " · " + side, kitIcon: workspaceGitSideIcon(request.Side)}
}

func (p *NativePage) workspaceGitPinnedSelection() workspaceGitPinnedSelection {
	scope := p.workspaceFileChangeScope()
	if scope.session == "" || p.pane != "" || p.ctx.Err() != nil || p.window != nil && !p.window.IsVisible() {
		return workspaceGitPinnedSelection{}
	}
	if tab := p.workspaceActiveResource(); tab != nil && tab.Kind == "git-diff" && tab.GitDiff != nil {
		return workspaceGitPinnedSelection{scope.session, scope.workspace, tab.ID, *tab.GitDiff}
	}
	return workspaceGitPinnedSelection{}
}

func (p *NativePage) observeWorkspaceGitPinned() {
	s := &p.resources.gitPinned
	selection := p.workspaceGitPinnedSelection()
	if s.selection != selection {
		s.reset(selection)
	}
	if selection.session == "" || s.loaded || s.read != nil {
		return
	}
	// The read keeps its slot until the service returns, even after cancel.
	read := newWorkspaceFileGitRead(p.ctx)
	s.read = read
	service := p.Service.GitReview
	go func() {
		diff, images, err := readWorkspaceGitComparison(read.ctx, service, selection.session, selection.request, nil)
		if err == nil {
			err = read.ctx.Err()
		}
		read.cancel()
		p.dispatch(func() {
			s.read = nil
			if read.discarded || p.workspaceGitPinnedSelection() != selection {
				if s.selection.session != "" {
					p.observeWorkspaceGitPinned()
				}
				return
			}
			s.loaded = true
			if err != nil {
				s.problem = workspaceResourceProblem(err, "无法读取差异：")
				return
			}
			s.images = images
			s.diff, s.view = diff, newWorkspaceGitDiffState(diff)
		})
	}()
}

func (p *NativePage) buildWorkspaceGitPinned(c *ui.Context, tab *hub.WorkspaceTab) {
	request := tab.GitDiff
	if request == nil {
		return
	}
	details := workspaceGitSideLabel(hub.GitChangedFile{}, request.Side)
	if request.OrigPath != "" {
		details += " · 原路径 " + request.OrigPath
	}
	s := &p.resources.gitPinned
	selection := p.workspaceGitPinnedSelection()
	ready := selection.session != "" && s.selection == selection && s.loaded
	ui.Column(c.Key(tab.ID)).Label("Pinned Git diff").Grow(1).MinHeight(0).FillWidth().Gap(theme.Space1).Background(c.Theme().Surface).Children(func() {
		ui.Row(c.Key("git-diff-header")).FillWidth().Height(40).Shrink(0).Padding(0, theme.Space3).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			buildWorkspaceFileBreadcrumb(c, request.Path, details)
			if selection.session != "" {
				workspaceFileIconButton(c, icon.Refresh, "重新读取差异", kit.IconButtonProps{Key: "git-diff-refresh", Busy: !ready, OnClick: p.loadWorkspaceResource})
			}
		})
		switch {
		case p.Service.GitReview == nil:
			workspaceFileDiffNote(c, "Git 访问未启用", kit.ToneSecondary)
		case p.detail.Session.ID == p.selected && !filepath.IsAbs(p.detail.Session.Workspace):
			workspaceFileDiffNote(c, "任务没有项目目录", kit.ToneSecondary)
		case !ready:
			buildWorkspaceGitDiffContent(c, hub.GitFileDiff{}, nil, nil, true, "")
		default:
			buildWorkspaceGitDiffContent(c, s.diff, s.view, s.images, false, s.problem)
		}
	})
}
