//go:build desktop

package hubdesktop

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (p *NativePage) openCommandOutput(binding workspaceTranscriptBinding, rowID string, tool transcriptTool) {
	block, shown := p.bindingBlock(binding, rowID)
	current, known := p.bindingTool(binding, rowID)
	branch := p.transcriptToolBranch(tool)
	if !p.transcriptBindingCurrent(binding) || binding.child != "" || binding.session != p.selected || branch == "" ||
		!shown || !known || current != tool || block.Tool == nil || block.Tool.Kind != engine.ToolCommand || !block.Tool.OutputInTrace || block.History == 0 || block.Ref == nil {
		return
	}
	p.openToolResource(hub.WorkspaceTab{Kind: "command-output", Title: "命令输出", BranchID: branch, URI: rowID, Cursor: block.History})
}

// Only the history location and page cursors survive a tab switch. After is
// a bounded stack of earlier artifact positions; no output or shell input.
func (p *NativePage) moveCommandOutput(id string, page *product.WorkspaceCommand, step int) {
	tab := p.workspaceActiveResource()
	if tab == nil || tab.Kind != "command-output" || tab.ID != id || page != p.resources.page.Command || p.resources.loading {
		return
	}
	switch {
	case step > 0:
		if page == nil || !page.Output.More || page.Output.Next <= uint64(tab.Offset) || page.Output.Next > tab.HighWater {
			return
		}
		tab.After += strconv.FormatInt(tab.Offset, 10) + ","
		tab.Offset = int64(page.Output.Next)
	case step < 0:
		values := strings.TrimSuffix(tab.After, ",")
		split := strings.LastIndexByte(values, ',') + 1
		previous, err := strconv.ParseInt(values[split:], 10, 64)
		if err != nil || previous < 0 || previous >= tab.Offset {
			previous, split = 0, 0
		}
		tab.After, tab.Offset = values[:split], previous
	default:
		tab.Offset, tab.HighWater, tab.After = 0, 0, ""
	}
	p.changedWorkspaceResources()
	p.loadWorkspaceResource()
}

func commandStatus(page *product.WorkspaceCommand) (string, kit.Tone) {
	if page == nil {
		return "", kit.ToneSecondary
	}
	if code := page.Status.ExitCode; code != nil {
		tone := kit.ToneSuccess
		if *code != 0 {
			tone = kit.ToneDanger
		}
		return fmt.Sprintf("退出码 %d", *code), tone
	}
	if !page.Owned && !page.Status.Reaped {
		return "状态未知", kit.ToneSecondary
	}
	return runtimeShellBadge(product.RuntimeShellJob{State: page.Status.Task.Status, Running: !page.Status.Reaped}).text, kit.ToneSecondary
}

func (p *NativePage) buildWorkspaceCommandOutput(c *ui.Context, tab *hub.WorkspaceTab) {
	r := &p.resources
	page, id := r.page.Command, tab.ID
	label, tone := commandStatus(page)
	ui.Column(c.Key("command-output")).Label("命令输出面板").FillWidth().MinWidth(0).Grow(1).MinHeight(0).Padding(0, theme.Space3, theme.Space3, theme.Space3).Gap(theme.Space2).Children(func() {
		ui.Row(c.Key("nav")).Height(40).Shrink(0).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			kit.Icon(c, icon.Terminal, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "icon"})
			kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: tone, SingleLine: true, Key: "status"}).Grow(1).MinWidth(0)
			if page != nil && len(page.Output.Lines) > 0 {
				p.buildWorkspaceExcerptButton(c, "将这页输出加入对话", func() (product.WorkspaceExcerpt, error) {
					if page != p.resources.page.Command {
						return product.WorkspaceExcerpt{}, product.ErrExcerptScope
					}
					return page.Excerpt(), nil
				})
			}
			if page != nil && (page.Output.More || tab.Offset != 0) {
				workspaceFileIconButton(c, icon.ChevronLeft, "上一页输出", kit.IconButtonProps{Key: "previous", Disabled: tab.Offset == 0, OnClick: func() { p.moveCommandOutput(id, page, -1) }})
				kit.Text(c, strconv.Itoa(strings.Count(tab.After, ",")+1), kit.TextProps{Role: kit.RoleCaption, Key: "page"}).Role(ui.RoleStatus)
				workspaceFileIconButton(c, icon.ChevronRight, "下一页输出", kit.IconButtonProps{Key: "next", Disabled: !page.Output.More, OnClick: func() { p.moveCommandOutput(id, page, 1) }})
			}
			workspaceFileIconButton(c, icon.Refresh, "重新读取命令输出", kit.IconButtonProps{Key: "refresh", Busy: r.loading, OnClick: func() { p.moveCommandOutput(id, page, 0) }})
		})
		switch {
		case r.problem != "":
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyError, Title: "无法读取命令输出", Description: r.problem, Key: "problem"})
		case r.loading || page == nil:
			kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在读取输出…", Key: "loading"})
		default:
			if page.Command != "" {
				kit.Text(c, page.Command, kit.TextProps{Role: kit.RoleCaption, SingleLine: true, Key: "command"}).Tooltip(page.Command).FillWidth()
			}
			if len(page.Output.Lines) == 0 {
				kit.EmptyState(c, kit.EmptyStateProps{Title: "暂无输出", Key: "empty"})
				return
			}
			p.buildCommandLocations(c, tab, page)
			if r.code == nil {
				r.code = &editor.State{Buffer: editor.NewBuffer(page.Text()), ReadOnly: true, Label: "命令输出内容", NoActiveLine: true, NoScrollPastEnd: true, SoftWrap: true, LineNumbers: editor.LineNumbersOff, NoFolding: true}
			}
			r.code.Theme = workspaceSyntaxTheme(c.Theme())
			r.code.Font = ui.Font{Family: workspaceCodeFont, Size: theme.FontSizeBody}
			r.code.LineHeight = theme.LineReading
			editor.View(c.Key("log"), r.code).FillWidth().MinWidth(0).MinHeight(0).Grow(1)
		}
	})
}
