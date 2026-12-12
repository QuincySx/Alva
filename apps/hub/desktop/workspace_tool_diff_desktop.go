//go:build desktop

package hubdesktop

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const workspaceToolDiffSuffix = " 改动"

// openToolDiff opens an edit call's diff as a right-pane tab. The tab is the
// call's location (block ID and committed history sequence), so clicking
// again focuses the same tab and a reopened window re-reads the same diff.
// Sub-agent conversations have no such location and do not offer it.
func (p *NativePage) openToolDiff(binding workspaceTranscriptBinding, rowID string, tool transcriptTool) {
	block, shown := p.bindingBlock(binding, rowID)
	current, known := p.bindingTool(binding, rowID)
	if !p.transcriptBindingCurrent(binding) || binding.child != "" || binding.session != p.selected || binding.branch == "" ||
		!shown || !known || current != tool || block.Tool == nil || block.Tool.Kind != engine.ToolEdit {
		return
	}
	if p.Service.WorkspaceViews == nil {
		p.problem = "工作区资料面板不可用。"
		return
	}
	name := "文件"
	if block.Tool.Files > 1 {
		name = fmt.Sprintf("%d 个文件", block.Tool.Files)
	} else if block.Tool.Path != "" {
		name = toolSearchQuery(filepath.Base(block.Tool.Path))
	}
	branch := p.transcriptToolBranch(tool)
	if branch == "" {
		if tool.hasRef {
			return
		}
		branch = binding.branch
	}
	p.openToolResource(hub.WorkspaceTab{Kind: "tool-diff", Title: name + workspaceToolDiffSuffix, BranchID: branch, URI: rowID, Cursor: block.History})
}

// openWorkspaceToolDiffFile opens the current file of a diff tab's call.
func (p *NativePage) openWorkspaceToolDiffFile(path string) {
	session := p.selected
	if path == "" || session == "" {
		return
	}
	p.openWorkspacePath(path, func() bool { return p.selected == session })
}

func workspaceToolDiffState(diff *engine.ToolDiff) *editor.DiffState {
	old, changed := workspaceToolDiffTexts(diff)
	return &editor.DiffState{Old: editor.NewBuffer(old), New: editor.NewBuffer(changed), Layout: editor.DiffUnified, Indicators: editor.DiffClassic, Wrap: true, NoLineNumbers: diff.Partial, Font: ui.Font{Family: "monospace", Size: 12}}
}

// workspaceToolDiffTexts returns the texts a tool diff's viewer compares. A
// partial diff is a snippet, hunk or clipped prefix, never a file's end, but
// MyGo's read-only diff viewer marks a last line without a line feed "No
// newline at end of file", as git diff does; each non-empty side of a partial
// diff therefore gets one. Whole-file diffs keep their texts as they are.
func workspaceToolDiffTexts(diff *engine.ToolDiff) (string, string) {
	if !diff.Partial {
		return diff.Old, diff.New
	}
	end := func(text string) string {
		if text == "" || strings.HasSuffix(text, "\n") {
			return text
		}
		return text + "\n"
	}
	return end(diff.Old), end(diff.New)
}

func toolChangeStatus(status engine.FileChangeStatus) (string, kit.Tone) {
	switch status {
	case engine.ChangeApplied:
		return "已应用", kit.ToneSuccess
	case engine.ChangeFailed:
		return "失败", kit.ToneDanger
	case engine.ChangeSkipped:
		return "已跳过", kit.ToneSecondary
	}
	return "结果未知", kit.ToneSecondary
}

// The native detail is separate from the immutable transcript summary.
func (r *workspaceResourcesState) toolDiffSelection() (path string, diff *engine.ToolDiff, file *engine.FileChange, part *engine.FileChangeFragment) {
	d := r.page.ToolDiff
	if d == nil {
		return
	}
	if r.toolFile < 0 || r.toolFile >= len(d.Changes) {
		return d.Path, d.Diff, nil, nil
	}
	file = &d.Changes[r.toolFile]
	if r.toolFragment < 0 || r.toolFragment >= len(file.Fragments) {
		return file.Path, nil, file, nil
	}
	part = &file.Fragments[r.toolFragment]
	return file.Path, &part.ToolDiff, file, part
}

func (p *NativePage) buildToolChangeNavigation(c *ui.Context, file *engine.FileChange) {
	r := &p.resources
	change, index := r.page.ToolDiff, r.toolFile
	choose := func(i, j int) {
		if p.resources.page.ToolDiff != change || i < 0 || i >= len(change.Changes) || j < 0 || j >= len(change.Changes[i].Fragments) {
			return
		}
		p.resources.toolFile, p.resources.toolFragment, p.resources.toolDiff = i, j, nil
	}
	ui.Row(c.Key("tool-change-index")).Label("改动位置").FillWidth().Height(36).Padding(0, 16).AlignItems(ui.Center).Gap(6).Children(func() {
		if len(change.Changes) > 1 {
			options := make([]kit.Option[int], len(change.Changes))
			for i, f := range change.Changes {
				label, _ := toolChangeStatus(f.Status)
				options[i] = kit.Option[int]{Value: i, Label: f.Path, Description: label}
			}
			pick := index
			kit.Select(c, &pick, options, kit.SelectProps{Key: "file", Label: "选择改动文件", Plain: true, PopupMaxHeight: 320}).Grow(1).MinWidth(0).Tooltip(file.Path).OnChange(func() { choose(pick, 0) })
		} else {
			kit.Text(c, file.Path, kit.TextProps{Role: kit.RoleCaption, SingleLine: true, Key: "file"}).Grow(1).MinWidth(0).Tooltip(file.Path)
		}
		label, tone := toolChangeStatus(file.Status)
		kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: tone, Key: "status"}).Shrink(0)
		if len(file.Fragments) > 1 {
			j := r.toolFragment
			workspaceFileIconButton(c, icon.ChevronLeft, "上一处修改", kit.IconButtonProps{Key: "previous", Disabled: j == 0, OnClick: func() { choose(index, j-1) }})
			kit.Text(c, fmt.Sprintf("%d/%d", j+1, len(file.Fragments)), kit.TextProps{Role: kit.RoleCaption, Key: "fragment"}).Shrink(0)
			workspaceFileIconButton(c, icon.ChevronRight, "下一处修改", kit.IconButtonProps{Key: "next", Disabled: j+1 == len(file.Fragments), OnClick: func() { choose(index, j+1) }})
		}
	})
}

// buildWorkspaceToolDiff is the content of an active "tool-diff" tab.
func (p *NativePage) buildWorkspaceToolDiff(c *ui.Context, tab *hub.WorkspaceTab) {
	change := p.resources.page.ToolDiff
	filePath, diff, file, part := p.resources.toolDiffSelection()
	path := filePath
	if path == "" {
		path = strings.TrimSuffix(tab.Title, workspaceToolDiffSuffix)
	}
	if part != nil {
		path = "局部修改"
		if part.Whole {
			path = "整文件写入"
		} else if part.All {
			path = "替换全部匹配"
		}
	}
	openFile := func() {
		if change != nil && p.resources.page.ToolDiff == change {
			p.openWorkspaceToolDiffFile(filePath)
		}
	}
	ui.Column(c.Key("tool-diff")).Label("Tool diff tab").Grow(1).MinHeight(0).FillWidth().Gap(0).Children(func() {
		ui.Row(c.Key("tool-diff-header")).Label("Tool diff path").FillWidth().Height(36).Shrink(0).Padding(0, 16, 0, 24).Gap(8).AlignItems(ui.Center).Children(func() {
			kit.Icon(c, icon.Edit, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "edit-icon"})
			kit.Text(c, path, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "path"}).Grow(1).MinWidth(0).Tooltip(path)
			var details []string
			if diff != nil && diff.Partial {
				details = append(details, "只显示改动片段")
			}
			if part != nil && part.Whole {
				details = append(details, "仅记录了写入内容，未记录旧版全文")
			}
			if change != nil && change.Files > 1 && file == nil {
				details = append(details, fmt.Sprintf("本次请求涉及 %d 个文件", change.Files))
			}
			if len(details) > 0 {
				kit.Help(c, "差异范围", strings.Join(details, "。"))
			}
			if diff != nil && filePath != "" && !p.resources.loading && p.resources.problem == "" {
				p.buildWorkspaceExcerptButton(c, "将这处修改加入对话", func() (product.WorkspaceExcerpt, error) {
					if _, current, _, _ := p.resources.toolDiffSelection(); current != diff {
						return product.WorkspaceExcerpt{}, product.ErrExcerptScope
					}
					return toolExcerpt(filePath, diff, file, part, p.resources.toolFragment)
				})
			}
			kit.IconButton(c, icon.File, "打开当前文件", kit.IconButtonProps{Key: "tool-diff-file", Disabled: filePath == "", OnClick: openFile})
			kit.IconButton(c, icon.Refresh, "重新读取差异", kit.IconButtonProps{Key: "tool-diff-refresh", Busy: p.resources.loading, OnClick: p.loadWorkspaceResource})
		})
		if file != nil {
			p.buildToolChangeNavigation(c, file)
		}
		ui.Column(c.Key("tool-diff-body")).Grow(1).MinHeight(0).FillWidth().Padding(0, 16, 16, 16).Gap(8).Children(func() {
			switch {
			case p.resources.problem != "":
				title, description := "无法读取这次改动", p.resources.problem
				if p.resources.notFound {
					title, description = "这次改动不在对话记录中", ""
				}
				kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyError, Title: title, Description: description, Key: "tool-diff-problem",
					Action: func() {
						ui.Row(c.Key("tool-diff-retry-row")).FillWidth().Justify(ui.Center).Children(func() {
							kit.Button(c, "重试", kit.ButtonProps{Key: "tool-diff-retry", OnClick: p.loadWorkspaceResource})
						})
					}})
				ui.Spacer(c).Grow(1)
			case change == nil && p.resources.loading:
				kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在读取差异…", Key: "tool-diff-loading"})
				ui.Spacer(c).Grow(1)
			case change == nil:
				// Build never reads history; reading stays an explicit action.
				kit.EmptyState(c, kit.EmptyStateProps{Title: "尚未读取差异", Key: "tool-diff-unread",
					Action: func() {
						ui.Row(c.Key("tool-diff-read-row")).FillWidth().Justify(ui.Center).Children(func() {
							kit.Button(c, "读取差异", kit.ButtonProps{Key: "tool-diff-read", OnClick: p.loadWorkspaceResource})
						})
					}})
				ui.Spacer(c).Grow(1)
			case diff == nil:
				kit.EmptyState(c, kit.EmptyStateProps{Title: "这次调用没有记录差异", Key: "tool-diff-none",
					Action: func() {
						ui.Row(c.Key("tool-diff-none-row")).FillWidth().Justify(ui.Center).Children(func() {
							kit.Button(c, "打开当前文件", kit.ButtonProps{Key: "tool-diff-none-file", Disabled: filePath == "", OnClick: openFile})
						})
					}})
				ui.Spacer(c).Grow(1)
			default:
				if p.resources.toolDiff == nil {
					p.resources.toolDiff = workspaceToolDiffState(diff)
				}
				ui.Column(c.Key("tool-diff-view")).Label("Tool diff view").Grow(1).MinHeight(0).FillWidth().Radius(8).Border(1, c.Theme().Border).Clip().Children(func() {
					editor.DiffView(c, p.resources.toolDiff).FillWidth().Grow(1)
				})
			}
		})
	})
}
