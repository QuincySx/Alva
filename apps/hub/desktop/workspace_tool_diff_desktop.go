// INPUT: Message Stream edit tool blocks, the resource panel's durable tabs and bounded reads, product WorkspaceToolDiff pages, Alva Kit text/notice/empty states and MyGo editor.DiffView.
// OUTPUT: openToolDiff (one "tool-diff" right-pane tab per edit call) and the tab's content: path, contextual partial-diff indicator with 「打开当前文件」, the diff viewer the Git tab uses, and workspaceToolDiffTexts (partial snippets end in a line feed, shared with the inline edit block).
// POS: [L7 Hub UI] Shows an edit call's displayed diff in the right pane; saves only the call's location and re-reads committed history, never the diff.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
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
	if block.Tool.Path != "" {
		name = toolSearchQuery(filepath.Base(block.Tool.Path))
	}
	p.openToolResource(hub.WorkspaceTab{Kind: "tool-diff", Title: name + workspaceToolDiffSuffix, BranchID: binding.branch, URI: rowID, Cursor: block.History})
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

// buildWorkspaceToolDiff is the content of an active "tool-diff" tab.
func (p *NativePage) buildWorkspaceToolDiff(c *ui.Context, tab *hub.WorkspaceTab) {
	change := p.resources.page.ToolDiff
	path := strings.TrimSuffix(tab.Title, workspaceToolDiffSuffix)
	if change != nil && change.Path != "" {
		path = change.Path
	}
	openFile := func() {
		if change != nil {
			p.openWorkspaceToolDiffFile(change.Path)
		}
	}
	ui.Column(c.Key("tool-diff")).Label("Tool diff tab").Grow(1).MinHeight(0).FillWidth().Gap(0).Children(func() {
		ui.Row(c.Key("tool-diff-header")).Label("Tool diff path").FillWidth().Height(36).Shrink(0).Padding(0, 16, 0, 24).Gap(8).AlignItems(ui.Center).Children(func() {
			kit.Icon(c, icon.Edit, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "edit-icon"})
			kit.Text(c, path, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "path"}).Grow(1).MinWidth(0).Tooltip(path)
			var details []string
			if change != nil && change.Diff != nil && change.Diff.Partial {
				details = append(details, "只显示改动片段")
			}
			if change != nil && change.Files > 1 {
				details = append(details, fmt.Sprintf("本次修改了 %d 个文件，当前为 %s", change.Files, filepath.Base(change.Path)))
			}
			if len(details) > 0 {
				kit.Help(c, "差异范围", strings.Join(details, "。"))
			}
			kit.IconButton(c, icon.File, "打开当前文件", kit.IconButtonProps{Key: "tool-diff-file", Disabled: change == nil || change.Path == "", OnClick: openFile})
			kit.IconButton(c, icon.Refresh, "重新读取差异", kit.IconButtonProps{Key: "tool-diff-refresh", Busy: p.resources.loading, OnClick: p.loadWorkspaceResource})
		})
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
			case change.Diff == nil:
				kit.EmptyState(c, kit.EmptyStateProps{Title: "这次调用没有记录差异", Key: "tool-diff-none",
					Action: func() {
						ui.Row(c.Key("tool-diff-none-row")).FillWidth().Justify(ui.Center).Children(func() {
							kit.Button(c, "打开当前文件", kit.ButtonProps{Key: "tool-diff-none-file", Disabled: change.Path == "", OnClick: openFile})
						})
					}})
				ui.Spacer(c).Grow(1)
			default:
				if p.resources.toolDiff == nil {
					p.resources.toolDiff = workspaceToolDiffState(change.Diff)
				}
				ui.Column(c.Key("tool-diff-view")).Label("Tool diff view").Grow(1).MinHeight(0).FillWidth().Radius(8).Border(1, c.Theme().Border).Clip().Children(func() {
					editor.DiffView(c, p.resources.toolDiff).FillWidth().Grow(1)
				})
			}
		})
	})
}
