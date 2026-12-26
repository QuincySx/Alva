//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (p *NativePage) bindWorkspaceGitPanel() workspacePanel {
	return workspacePanel{
		entries: []workspacePanelEntry{{kind: "git", title: "Git 改动", icon: icon.Branch}},
		views: []workspacePanelView{{kind: "git", icon: "git-branch", reader: true, match: sameWorkspacePanelKind,
			load:  func(*hub.WorkspaceTab) { p.loadWorkspaceGit(false) },
			build: func(c *ui.Context, _ *hub.WorkspaceTab) { p.buildWorkspaceGit(c) },
		}},
	}
}

// workspaceGitState holds the selected task's Git review within one window.
type workspaceGitState struct {
	session                  string
	status                   hub.GitReviewStatus
	loaded, loading, notRepo bool
	stale                    bool
	problem                  string
	epoch                    uint64
	cancel                   context.CancelFunc
	selection                hub.GitDiffRequest
	diff                     hub.GitFileDiff
	diffView                 *editor.DiffState
	hunkCount                int
	images                   *workspaceGitImages
	diffLoading              bool
	diffProblem              string
	diffEpoch                uint64
	diffCancel               context.CancelFunc
	running                  string // task observed running at the last detail
	tree                     workspaceGitTree
}

// syncWorkspaceGit cancels and forgets the previous task's Git reads.
func (p *NativePage) syncWorkspaceGit() {
	s := &p.git
	if s.session == p.selected {
		return
	}
	for _, cancel := range []context.CancelFunc{s.cancel, s.diffCancel} {
		if cancel != nil {
			cancel()
		}
	}
	*s = workspaceGitState{session: p.selected, running: s.running, epoch: s.epoch + 1, diffEpoch: s.diffEpoch + 1}
}

// workspaceGitVisible reports whether the Git tab is what the user sees now.
func (p *NativePage) workspaceGitVisible() bool {
	tab := p.workspaceActiveResource()
	return p.pane == "" && tab != nil && tab.Kind == "git" && p.workspaceResourcesVisible()
}

// loadWorkspaceGit reads the status when the tab opens; force re-reads it.
func (p *NativePage) loadWorkspaceGit(force bool) {
	p.syncWorkspaceGit()
	s := &p.git
	if p.api().GitReview() == nil || s.session == "" || s.loading && !force || s.loaded && !s.stale && !force {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	s.cancel = cancel
	s.epoch++
	epoch, session := s.epoch, s.session
	s.loading, s.stale, s.problem = true, false, ""
	go func() {
		status, err := p.api().GitReview().StatusWithStats(ctx, session)
		p.dispatch(func() {
			cancel()
			if s.session != session || s.epoch != epoch {
				return
			}
			s.cancel, s.loading = nil, false
			s.notRepo = errors.Is(err, hub.ErrGitReviewNotRepository)
			if err != nil {
				s.problem = err.Error()
				s.loaded = s.notRepo
				return
			}
			s.status, s.loaded = status, true
			s.tree.setFiles(status.Files)
			if s.selection.Path != "" {
				if file, ok := s.tree.files[s.selection.Path]; ok {
					p.selectWorkspaceGitDiff(workspaceGitDiffRequest(file, s.selection.Side))
				} else {
					p.closeWorkspaceGitDiff()
				}
			}
		})
	}()
}

// observeWorkspaceGitTurn refreshes after the selected task's Turn finishes.
func (p *NativePage) observeWorkspaceGitTurn() {
	s := &p.git
	id := p.detail.Session.ID
	if id == "" || id != p.selected {
		return
	}
	running := p.detail.Session.Status == hub.Running
	finished := s.running == id && !running
	if running {
		s.running = id
	} else if s.running == id {
		s.running = ""
	}
	if !finished || s.session != id {
		return
	}
	s.stale = true
	if p.workspaceGitVisible() {
		p.loadWorkspaceGit(true)
	}
}

func workspaceGitDiffRequest(file hub.GitChangedFile, prefer string) hub.GitDiffRequest {
	request := hub.GitDiffRequest{Path: file.Path}
	switch {
	case file.Conflicted():
	case file.Staged != hub.GitUnchanged && (prefer == hub.GitDiffStaged || file.Unstaged == hub.GitUnchanged):
		request.Side, request.OrigPath = hub.GitDiffStaged, file.OrigPath
	default:
		request.Side = hub.GitDiffUnstaged
	}
	return request
}

func (p *NativePage) selectWorkspaceGitDiff(request hub.GitDiffRequest) {
	if request.Side == "" {
		p.closeWorkspaceGitDiff()
		p.git.selection = request
		return
	}
	p.readWorkspaceGitDiff(request)
}

func (p *NativePage) closeWorkspaceGitDiff() {
	s := &p.git
	if s.diffCancel != nil {
		s.diffCancel()
	}
	s.diffEpoch++
	s.images = nil
	s.selection, s.diff, s.diffView = hub.GitDiffRequest{}, hub.GitFileDiff{}, nil
	s.diffLoading, s.diffProblem, s.diffCancel = false, "", nil
}

func (p *NativePage) readWorkspaceGitDiff(request hub.GitDiffRequest) {
	s := &p.git
	if p.api().GitReview() == nil || s.session == "" {
		return
	}
	if s.diffCancel != nil {
		s.diffCancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	s.diffCancel = cancel
	s.diffEpoch++
	epoch, session := s.diffEpoch, s.session
	if s.selection != request {
		s.images = nil
		s.diff, s.diffView = hub.GitFileDiff{}, nil
	}
	s.selection, s.diffLoading, s.diffProblem = request, true, ""
	cached := s.images
	go func() {
		diff, images, err := readWorkspaceGitComparison(ctx, p.api().GitReview(), session, request, cached)
		p.dispatch(func() {
			cancel()
			if s.session != session || s.diffEpoch != epoch {
				return
			}
			s.diffCancel, s.diffLoading = nil, false
			if err != nil {
				s.diffProblem = err.Error()
				return
			}
			s.images = images
			s.diff = diff
			s.diffView, s.hunkCount = newWorkspaceGitDiffState(diff), 0
		})
	}()
}

// workspaceGitBadge is the one-letter change mark and its tone.
func workspaceGitBadge(change hub.GitChange) (string, kit.BadgeTone) {
	switch change {
	case hub.GitAdded:
		return "A", kit.BadgeSuccess
	case hub.GitDeleted:
		return "D", kit.BadgeDanger
	case hub.GitRenamed:
		return "R", kit.BadgeInfo
	case hub.GitCopied:
		return "C", kit.BadgeInfo
	case hub.GitTypeChanged:
		return "T", kit.BadgeWarning
	case hub.GitUntracked:
		return "U", kit.BadgeNeutral
	case hub.GitConflicted:
		return "!", kit.BadgeDanger
	}
	return "M", kit.BadgeAccent
}

func workspaceGitSize(size int64) string {
	switch {
	case size < 1024:
		return fmt.Sprintf("%d 字节", size)
	case size < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(size)/(1<<20))
}

func (p *NativePage) workspaceGitBranchLabel() string {
	status := p.git.status
	label := status.Branch
	if status.Detached {
		label = "分离的 HEAD"
		if len(status.Head) >= 7 {
			label += " " + status.Head[:7]
		}
	}
	if status.Head == "" && !status.Detached {
		label += " · 尚无提交"
	}
	if status.Upstream != "" {
		label += fmt.Sprintf(" · ↑%d ↓%d", status.Ahead, status.Behind)
	}
	return label
}

// buildWorkspaceGit is the content of an active "git" resource tab.
func (p *NativePage) buildWorkspaceGit(c *ui.Context) {
	p.syncWorkspaceGit()
	s := &p.git
	ui.Column(c.Key("git-review")).Label("Git review").Grow(1).MinHeight(0).FillWidth().Background(c.Theme().Surface).Children(func() {
		headerBorder := c.Theme().Border.Alpha(.65)
		ui.Row(c.Key("git-header")).Label("Git review toolbar").FillWidth().Height(40).Shrink(0).Padding(0, theme.Space3).Gap(theme.Space1).AlignItems(ui.Center).
			DrawOver(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, headerBorder, 0)
			}).Children(func() {
			label := "Git 改动"
			tooltip := ""
			if s.loaded && !s.notRepo {
				tooltip = p.workspaceGitBranchLabel() + "\n" + s.status.Toplevel
				if s.status.Total > 0 {
					label = fmt.Sprintf("%d 个文件有改动", s.status.Total)
				}
			}
			kit.Text(c, label, kit.TextProps{Strong: true, SingleLine: true, Key: "git-summary"}).Grow(1).MinWidth(0).Tooltip(tooltip)
			if s.loaded && !s.notRepo {
				if branch := p.workspaceGitBranchLabel(); branch != "" {
					ui.Row(c.Key("git-branch-badge")).Height(22).Padding(0, 8).Gap(4).Radius(theme.RadiusPill).
						Background(workspacePalette(c).subtle).AlignItems(ui.Center).Shrink(0).Tooltip(s.status.Toplevel).Children(func() {
						kit.Icon(c, icon.Branch, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "icon"})
						kit.Text(c, branch, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "name"}).MaxWidth(160)
					})
				}
			}
			if s.loaded && !s.notRepo && s.status.Staged > 0 {
				label := fmt.Sprintf("已暂存 %d 个文件", s.status.Staged)
				count := ui.Row(c.Key("staged-count")).Label(label).Focusable().FocusRing(true).Shrink(0).Gap(theme.Space1).AlignItems(ui.Center)
				kit.Tooltip(c, count, label)
				count.Children(func() {
					kit.Icon(c, icon.Check, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "indicator"})
					kit.Text(c, fmt.Sprint(s.status.Staged), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "count"})
				})
			}
			if p.api().GitReview() != nil && s.session != "" {
				workspaceFileIconButton(c, icon.Refresh, "刷新 Git 状态", kit.IconButtonProps{Key: "git-refresh", Busy: s.loading, OnClick: func() { p.loadWorkspaceGit(true) }})
			}
			if s.loaded && !s.notRepo && s.status.Total > 0 {
				tooltip := "隐藏改动文件树"
				if s.tree.hidden {
					tooltip = "显示改动文件树"
				}
				workspaceFileIconButton(c, icon.List, "改动文件树", kit.IconButtonProps{Key: "git-tree-toggle", Selected: !s.tree.hidden, Tooltip: tooltip,
					OnClick: func() { s.tree.hidden = !s.tree.hidden }}).Expanded(!s.tree.hidden)
			}
		})
		switch {
		case p.api().GitReview() == nil:
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyUnavailable, Title: "Git 访问未启用", Key: "git-disabled",
				Action: func() {
					ui.Row(c.Key("git-open-settings-row")).FillWidth().Justify(ui.Center).Children(func() {
						kit.Button(c, "打开数据与存储", kit.ButtonProps{Key: "git-open-settings", Tooltip: "在「Git 与改动保存点」启用 Git 访问，然后重启 Alva。",
							OnClick: func() { p.openWorkspaceSettingsCategory("data") }})
					})
				}})
			ui.Spacer(c).Grow(1)
			return
		case s.notRepo:
			kit.EmptyState(c, kit.EmptyStateProps{Title: "不是 Git 仓库", Key: "git-not-repository"})
			ui.Spacer(c).Grow(1)
			return
		case !s.loaded && s.problem != "":
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyError, Title: "无法读取 Git 状态", Description: s.problem, Key: "git-problem",
				Action: func() {
					ui.Row(c.Key("git-retry-row")).FillWidth().Justify(ui.Center).Children(func() {
						kit.Button(c, "重试", kit.ButtonProps{Key: "git-retry", OnClick: func() { p.loadWorkspaceGit(true) }})
					})
				}})
			ui.Spacer(c).Grow(1)
			return
		case !s.loaded && s.loading:
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在读取 Git 状态…", Key: "git-loading"})
			ui.Spacer(c).Grow(1)
			return
		case !s.loaded:
			// Build never starts Git; reading stays an explicit action.
			kit.EmptyState(c, kit.EmptyStateProps{Title: "尚未读取 Git 状态", Key: "git-unread",
				Action: func() {
					ui.Row(c.Key("git-read-row")).FillWidth().Justify(ui.Center).Children(func() {
						kit.Button(c, "读取 Git 状态", kit.ButtonProps{Key: "git-read", OnClick: func() { p.loadWorkspaceGit(true) }})
					})
				}})
			ui.Spacer(c).Grow(1)
			return
		}
		p.buildWorkspaceGitChanges(c)
	})
}

func (p *NativePage) buildWorkspaceGitChanges(c *ui.Context) {
	s := &p.git
	ui.Column(c.Key("git-changes")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if s.problem != "" {
			ui.Column(c.Key("git-status")).FillWidth().Shrink(0).Padding(0, theme.Space3).Children(func() {
				kit.Notice(c, kit.NoticeProps{Tone: kit.BadgeDanger, Title: "刷新失败，显示的是上次读取的状态", Description: s.problem, Key: "git-refresh-problem"})
			})
		}
		if s.status.Total == 0 {
			kit.EmptyState(c, kit.EmptyStateProps{Icon: icon.Branch, Title: "没有未提交的改动", Key: "git-clean"}).Grow(1)
			return
		}
		ui.Row(c.Key("git-review-split")).Label("Git review surface").FillWidth().Grow(1).MinHeight(0).
			Gap(0).AlignItems(ui.Stretch).Children(func() {
			if !s.tree.hidden {
				workspaceBrowserTreeCard(c, "git-tree", "Git changes tree", func(card ui.Element) ui.Element {
					return card.OnShortcut(0, ui.KeyF5, func() { p.loadWorkspaceGit(true) })
				}, func() { p.buildWorkspaceGitTree(c) })
			}
			ui.Column(c.Key("git-diff-slot")).Label("Git diff preview").Grow(1).MinWidth(0).MinHeight(0).Clip().Children(func() {
				if s.selection.Path == "" {
					kit.EmptyState(c, kit.EmptyStateProps{Icon: icon.FileDiff, Title: "选择文件以查看差异", Key: "git-unselected"}).Grow(1)
					return
				}
				p.buildWorkspaceGitDiff(c)
			})
		})
	})
}

func workspaceGitSideLabel(file hub.GitChangedFile, side string) string {
	if side == hub.GitDiffStaged {
		return "已暂存"
	}
	if file.Unstaged == hub.GitUntracked {
		return "未跟踪"
	}
	return "未暂存"
}

func workspaceGitSideIcon(side string) icon.Name {
	if side == hub.GitDiffStaged {
		return icon.Check
	}
	return icon.Edit
}

func buildWorkspaceGitDiffSides(c *ui.Context, file hub.GitChangedFile, activeSide string, choose func(string)) {
	for _, side := range []string{hub.GitDiffUnstaged, hub.GitDiffStaged} {
		selected := side == activeSide
		label, comparison := workspaceGitSideLabel(file, side), "比较暂存区与工作区"
		if side == hub.GitDiffStaged {
			comparison = "比较 HEAD 与暂存区"
		}
		hint := label + " · " + comparison
		if selected {
			hint = "当前差异 · " + hint
		}
		workspaceFileIconButton(c, workspaceGitSideIcon(side), label, kit.IconButtonProps{Key: side, Selected: selected, Tooltip: hint, OnClick: func() {
			if !selected {
				choose(side)
			}
		}}).Shrink(0)
	}
}

func (p *NativePage) buildWorkspaceGitDiff(c *ui.Context) {
	s := &p.git
	file := s.tree.files[s.selection.Path]
	mixed := file.Staged != hub.GitUnchanged && file.Unstaged != hub.GitUnchanged
	_, stats := workspaceGitFileSide(file, s.selection.Side)
	ui.Column(c.Key("git-diff")).Label("Git file diff").Grow(1).MinHeight(0).FillWidth().Gap(0).Children(func() {
		diffHeaderBorder := c.Theme().Border.Alpha(.5)
		ui.Row(c.Key("git-diff-header")).FillWidth().Height(40).Shrink(0).Padding(0, theme.Space3).Gap(theme.Space1).AlignItems(ui.Center).
			DrawOver(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, diffHeaderBorder, 0)
			}).Children(func() {
			details := workspaceGitSideLabel(file, s.selection.Side)
			if file.Conflicted() {
				details = "合并冲突"
			}
			if s.selection.OrigPath != "" {
				details += " · 原路径 " + s.selection.OrigPath
			}
			buildWorkspaceFileBreadcrumb(c, s.selection.Path, details)
			if !file.Conflicted() && stats != nil {
				workspaceGitLineStats(c, stats)
			}
			if !s.diffLoading && !s.stale && s.diffProblem == "" && !file.Conflicted() {
				p.buildGitExcerptButton(c, s.selection, s.diffView)
			}
			workspaceFileIconButton(c, icon.Close, "关闭差异", kit.IconButtonProps{Key: "git-diff-close", OnClick: p.closeWorkspaceGitDiff})
		})
		if file.Conflicted() {
			buildWorkspaceGitDiffSummary(c, "合并冲突", "在 Git 中解决冲突后可预览差异。", kit.ToneWarning)
			return
		}
		if mixed {
			ui.Row(c.Key("git-diff-sides")).Label("Git diff details").FillWidth().Shrink(0).Padding(theme.Space1, theme.Space3).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				buildWorkspaceGitDiffSides(c, file, s.selection.Side, func(side string) {
					p.selectWorkspaceGitDiff(workspaceGitDiffRequest(file, side))
				})
			})
		}
		p.buildWorkspaceGitDiffContent(c, s.diff, s.diffView, &s.hunkCount, s.images, s.diffLoading, s.diffProblem)
	})
}

func newWorkspaceGitDiffState(diff hub.GitFileDiff) *editor.DiffState {
	if diff.Binary || diff.TooLarge || diff.Old == diff.New {
		return nil
	}
	old, next := editor.NewBuffer(diff.Old), editor.NewBuffer(diff.New)
	old.SetLanguage(workspaceSourceLanguage(diff.Path, diff.Old))
	next.SetLanguage(workspaceSourceLanguage(diff.Path, diff.New))
	return &editor.DiffState{Old: old, New: next, Layout: editor.DiffUnified, Indicators: editor.DiffClassic, Wrap: true}
}

func (p *NativePage) buildWorkspaceGitDiffContent(c *ui.Context, diff hub.GitFileDiff, view *editor.DiffState, hunks *int, images *workspaceGitImages, loading bool, problem string) {
	switch {
	case problem != "":
		workspaceFileDiffNote(c, problem, kit.ToneDanger)
	case loading && view == nil && !diff.Binary && !diff.TooLarge:
		workspaceFileDiffNote(c, "正在读取差异…", kit.ToneSecondary)
	case diff.TooLarge:
		buildWorkspaceGitDiffSummary(c, "差异超过预览上限", fmt.Sprintf("%s → %s。",
			workspaceGitSize(diff.OldSize), workspaceGitSize(diff.NewSize)), kit.ToneSecondary)
	case images != nil:
		images.build(c)
	case diff.Binary:
		buildWorkspaceGitDiffSummary(c, "二进制文件", fmt.Sprintf("修改前 %s，修改后 %s。", workspaceGitSize(diff.OldSize), workspaceGitSize(diff.NewSize)), kit.ToneSecondary)
	default:
		if diff.Symlink {
			buildWorkspaceGitDiffSummary(c, "符号链接", "比较链接目标。", kit.ToneSecondary)
		}
		if diff.Submodule {
			buildWorkspaceGitDiffSummary(c, "子模块", "比较子模块记录的提交。", kit.ToneSecondary)
		}
		if view == nil {
			buildWorkspaceGitDiffSummary(c, "文件内容未改动", "可能只改变了权限或路径。", kit.ToneSecondary)
			return
		}
		p.buildWorkspaceDiffView(c, view, hunks, "git-diff-view", "Git diff contents")
	}
}

func buildWorkspaceGitDiffSummary(c *ui.Context, label, hint string, tone kit.Tone) {
	note := kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: tone, Key: label}).Role(ui.RoleStatus).Padding(theme.Space2, theme.Space3).
		Focusable().FocusRing(true).AlignSelf(ui.Start)
	kit.Tooltip(c, note, hint)
}
