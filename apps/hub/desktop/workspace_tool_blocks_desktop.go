//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// workspaceToolBody is one bounded body read through the trace reader.
type workspaceToolBody struct {
	uri     string
	loading bool
	text    string
	more    bool
	problem string
}

// workspaceToolDiff keeps a diff viewer for the view value it was built from.
type workspaceToolDiff struct {
	source *product.ToolView
	state  *editor.DiffState
}

// workspaceToolScope is the session and branch tool-block state belongs to.
// Generation (Send, Stop, permission or plan changes) is deliberately not part
// of it: committed blocks and their bodies do not change with it.
type workspaceToolScope struct{ session, branch string }

// workspaceToolBlocks keeps the current observation's per-block UI state:
// expansion by block ID (kept while rows scroll out of the virtual list, across
// earlier-history loads and generation changes), bodies read on demand and diff
// viewers. A session or branch change resets it, so late reads land nowhere.
type workspaceToolBlocks struct {
	scope    workspaceToolScope
	epoch    uint64
	expanded map[string]bool
	bodies   map[string]*workspaceToolBody
	diffs    map[string]workspaceToolDiff
	// copied is the block whose output preview was copied last, at copiedAt;
	// its copy button reads 「已复制」 for toolCopiedFor.
	copied   string
	copiedAt time.Time
}

// workspacePendingResource is a tab requested while its view was loading,
// valid only for the session and active branch it was requested in.
type workspacePendingResource struct {
	session, branch string
	tab             hub.WorkspaceTab
	line            int
}

type workspacePathOpen struct{ cancel context.CancelFunc }

const (
	toolBodyPages = 4 // 2 KiB trace Raw pages per expanded body
	toolTailLines = 40
	toolTailBytes = 8 << 10
	toolCopiedFor = 1500 * time.Millisecond
)

func (p *NativePage) toolScope() workspaceToolScope {
	return workspaceToolScope{p.selected, p.detail.Session.ActiveBranchID}
}

func (p *NativePage) syncToolBlocks() *workspaceToolBlocks {
	current := p.toolScope()
	if p.toolBlocks.expanded == nil || p.toolBlocks.scope != current {
		p.toolBlocks = workspaceToolBlocks{scope: current, epoch: p.toolBlocks.epoch + 1, expanded: map[string]bool{}, bodies: map[string]*workspaceToolBody{}, diffs: map[string]workspaceToolDiff{}}
	}
	return &p.toolBlocks
}

// refreshToolBlocks follows a window update: bodies of blocks that left the
// window are released, and expanded blocks that gained a body source read it.
func (p *NativePage) refreshToolBlocks() {
	p.refreshToolBlocksOf(p.transcriptBinding())
}

// refreshToolBlocksOf follows one stream's window update; blocks a sub-agent
// conversation still shows keep their bodies, and the reverse.
func (p *NativePage) refreshToolBlocksOf(binding workspaceTranscriptBinding) {
	state := p.syncToolBlocks()
	for id := range state.bodies {
		if !p.toolBlockShown(id) {
			delete(state.bodies, id)
		}
	}
	for id := range state.diffs {
		if !p.toolBlockShown(id) {
			delete(state.diffs, id)
		}
	}
	for id := range state.expanded {
		p.loadToolBody(binding, id)
	}
}

// toolBlockShown reports a block held by the conversation or by a kept
// sub-agent conversation; their block IDs never coincide.
func (p *NativePage) toolBlockShown(id string) bool {
	if _, kept := p.transcriptBlocks[id]; kept {
		return true
	}
	for _, conversation := range p.subagents.conversations {
		if _, kept := conversation.blocks[id]; kept {
			return true
		}
	}
	return false
}

// Expanding a conversation reveals existing inline results. Never fan out
// requests for referenced tool bodies or pull in a child transcript.
func (p *NativePage) toolOpen(binding workspaceTranscriptBinding, rowID string, state *workspaceToolBlocks) bool {
	if open, ok := state.expanded[rowID]; ok {
		return open
	}
	if binding.child != "" || !p.process.expandAll || p.process.scope != state.scope || p.process.rowGroups[rowID] == "" {
		return false
	}
	block := p.transcriptBlocks[rowID]
	return block.Tool == nil || block.Tool.Body != product.ToolBodyReference
}

func (p *NativePage) toggleToolBlock(binding workspaceTranscriptBinding, rowID string, tool transcriptTool) {
	if current, ok := p.bindingTool(binding, rowID); !p.transcriptBindingCurrent(binding) || !ok || current != tool {
		return
	}
	state := p.syncToolBlocks()
	if p.toolOpen(binding, rowID, state) {
		if p.process.expandAll && binding.child == "" {
			state.expanded[rowID] = false
		} else {
			delete(state.expanded, rowID)
		}
		return
	}
	state.expanded[rowID] = true
	// A failed read is not cached: expanding again retries it. Window
	// updates never retry, so a failing reference cannot loop every poll.
	if body := state.bodies[rowID]; body != nil && body.problem != "" {
		delete(state.bodies, rowID)
	}
	p.loadToolBody(binding, rowID)
}

// loadToolBody reads an expanded block's reference body (at most four 2 KiB
// pages) through its own native branch, or a sub-agent's typed child path,
// off the UI thread.
func (p *NativePage) loadToolBody(binding workspaceTranscriptBinding, rowID string) {
	state := p.syncToolBlocks()
	block, shown := p.bindingBlock(binding, rowID)
	tool, known := p.bindingTool(binding, rowID)
	if !shown || !known || !state.expanded[rowID] || block.Tool == nil || block.Tool.Body != product.ToolBodyReference {
		return
	}
	uri := block.Tool.Output
	if body := state.bodies[rowID]; body != nil && body.uri == uri {
		return
	}
	body := &workspaceToolBody{uri: uri, loading: true}
	state.bodies[rowID] = body
	scope, epoch := state.scope, state.epoch
	target, ok := p.toolBodyTarget(binding, tool)
	if !ok || p.api().Traces() == nil {
		body.loading, body.problem = false, "这条工具记录没有可用的原始分支。"
		return
	}
	go func() {
		var text strings.Builder
		more := false
		var err error
		offset := int64(0)
		for page := 0; page < toolBodyPages; page++ {
			result, readErr := p.api().Traces().Raw(p.ctx, target, uri, offset)
			if readErr != nil {
				err = readErr
				break
			}
			text.WriteString(result.Text)
			more = result.Truncated && result.NextOffset > offset
			if !more {
				break
			}
			offset = result.NextOffset
		}
		p.dispatch(func() {
			if p.toolBlocks.epoch != epoch || p.toolScope() != scope || p.toolBlocks.bodies[rowID] != body {
				return
			}
			body.loading, body.text, body.more = false, text.String(), more
			if err != nil {
				body.problem = err.Error()
			}
		})
	}()
}

// toolBodyTarget is where a block's records are read: the tool's own native
// branch, or the sub-agent conversation's typed child path.
func (p *NativePage) toolBodyTarget(binding workspaceTranscriptBinding, tool transcriptTool) (product.TraceTarget, bool) {
	if binding.child != "" {
		conversation := p.subagentConversation(binding.child)
		if conversation == nil || len(conversation.target.Path) == 0 {
			return product.TraceTarget{}, false
		}
		return conversation.target, true
	}
	branch := p.transcriptToolBranch(tool)
	return product.TraceTarget{SessionID: binding.session, BranchID: branch}, branch != ""
}

// openToolFile pins a tool's file in the resource panel. A path the product
// cannot pin (outside the workspace, gone) opens the project file search for
// its name instead.
func (p *NativePage) openToolFile(binding workspaceTranscriptBinding, path string) {
	p.openToolLine(binding, path, 0)
}

func (p *NativePage) openToolLine(binding workspaceTranscriptBinding, path string, line int) {
	if !p.transcriptBindingCurrent(binding) || path == "" || binding.session != p.selected {
		return
	}
	p.openWorkspaceLine(path, line, func() bool { return p.transcriptBindingCurrent(binding) })
}

// openWorkspacePath pins a file while this remains the latest navigation intent.
func (p *NativePage) openWorkspacePath(path string, current func() bool) {
	p.openWorkspaceLine(path, 0, current)
}

func (p *NativePage) openWorkspaceLine(path string, line int, current func() bool) {
	if p.api().WorkspaceViews() == nil {
		p.problem = "工作区资料面板不可用。"
		return
	}
	p.cancelWorkspaceResourceOpen()
	if tree := p.workspaceActiveFileTree(); tree != nil {
		tree.cancelPin()
	}
	scope := p.toolScope()
	ctx, cancel := context.WithCancel(p.ctx)
	request := &workspacePathOpen{cancel: cancel}
	p.resources.pathOpen = request
	go func() {
		defer cancel()
		tab, err := p.api().WorkspaceFileTab(ctx, scope.session, path)
		p.dispatch(func() {
			if p.resources.pathOpen != request {
				return
			}
			p.resources.pathOpen = nil
			if p.ctx.Err() != nil || p.toolScope() != scope || !current() || err == nil && tab.BranchID != scope.branch {
				return
			}
			if err != nil {
				if p.detail.Session.ID != scope.session || scope.branch == "" {
					p.problem = "这个文件不在当前工作区中。"
					return
				}
				tab = hub.WorkspaceTab{Kind: "files", Title: "项目文件", BranchID: scope.branch, Query: toolSearchQuery(filepath.Base(path))}
			}
			p.openToolResourceAt(tab, line)
		})
	}()
}

func (p *NativePage) cancelWorkspaceResourceOpen() {
	if request := p.resources.pathOpen; request != nil {
		request.cancel()
		p.resources.pathOpen = nil
	}
	p.resources.pending = nil
}

func toolSearchQuery(name string) string {
	for len(name) > 256 || !utf8.ValidString(name) {
		name = name[:len(name)-1]
	}
	return name
}

func (p *NativePage) openToolResource(tab hub.WorkspaceTab) {
	p.openToolResourceAt(tab, 0)
}

func (p *NativePage) openToolResourceAt(tab hub.WorkspaceTab, line int) {
	p.cancelWorkspaceResourceOpen()
	p.openWorkspaceResources()
	if s := p.workspaceResourceSession(); s != nil && s.loaded {
		p.revealWorkspaceResource(tab, line)
		return
	}
	p.resources.pending = &workspacePendingResource{session: p.selected, branch: p.detail.Session.ActiveBranchID, tab: tab, line: line}
}

// openPendingWorkspaceResource opens a tab requested before the view loaded,
// unless the session or active branch changed since.
func (p *NativePage) openPendingWorkspaceResource(id string) {
	pending := p.resources.pending
	p.resources.pending = nil
	if pending != nil && pending.session == id && p.selected == id && pending.branch == p.detail.Session.ActiveBranchID {
		p.revealWorkspaceResource(pending.tab, pending.line)
	}
}

func toolStatusText(status view.Status) string {
	switch status {
	case view.Running, view.Stopping:
		return "进行中"
	case view.Failed:
		return "失败"
	case view.Cancelled, view.Status(product.BlockStatusInterrupted):
		return "已停止"
	case view.Status(product.BlockStatusWaiting):
		return "等待中"
	}
	return ""
}

// toolOutcomeText is an engine outcome word in the interface language.
func toolOutcomeText(status string) string {
	switch status {
	case "succeeded", "completed":
		return "成功"
	case "failed", "nonzero_exit":
		return "失败"
	case "running":
		return "运行中"
	case "cancelled", "canceled":
		return "已停止"
	}
	return status
}

// toolReceiptText summarizes a job receipt without displaying its JSON.
func toolReceiptText(v product.ToolView) string {
	status := ""
	if v.Status != "" {
		status = "状态：" + toolOutcomeText(v.Status)
	}
	if v.ExitCode != nil {
		if status != "" {
			status += " · "
		}
		status += "退出码 " + strconv.Itoa(*v.ExitCode)
	}
	return status
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// workspaceUserHome is read once; it only shortens displayed paths.
var workspaceUserHome = sync.OnceValue(func() string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Clean(home)
})

// workspaceToolRoot is the folder tool paths are shown relative to: the shown
// session's workspace once its detail has been read, else none.
func (p *NativePage) workspaceToolRoot() string {
	if p.selected != "" && p.detail.Session.ID == p.selected {
		return p.detail.Session.Workspace
	}
	return ""
}

// toolDisplayPath shortens an absolute tool path for a block title: relative
// to the task's folder when inside it, ~-abbreviated under the home folder,
// otherwise the base name. A relative path is shown as the engine gave it.
// It is display only; reads, jumps and approvals keep the original path.
func toolDisplayPath(path, root, home string) string {
	if !filepath.IsAbs(path) {
		return path
	}
	clean := filepath.Clean(path)
	within := func(base string) (string, bool) {
		if base == "" || !filepath.IsAbs(base) {
			return "", false
		}
		// macOS reports /tmp and /var through /private; accept either spelling.
		for _, b := range []string{filepath.Clean(base), strings.TrimPrefix(filepath.Clean(base), "/private")} {
			for _, target := range []string{clean, strings.TrimPrefix(clean, "/private")} {
				rel, err := filepath.Rel(b, target)
				if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
					return rel, true
				}
			}
		}
		return "", false
	}
	if rel, ok := within(root); ok {
		return rel
	}
	if rel, ok := within(home); ok {
		return "~" + string(filepath.Separator) + rel
	}
	return filepath.Base(clean)
}

// toolBlockSummary is a collapsed row: icon and one line per type. root is the
// task's folder that read/edit paths are shown relative to. State, exit code
// and duration are the row's receipt (toolBlockReceipt), not part of the line.
func toolBlockSummary(block product.Block, v product.ToolView, root string) (string, string) {
	status := view.Status(block.Status)
	icon, label := "terminal", ""
	switch v.Kind {
	case engine.ToolCommand:
		label = firstLine(v.Command)
		if v.Name == "project_diagnostics" && label != "" {
			label = "项目检查 " + label
		}
		if label == "" {
			label = "运行命令"
		}
	case engine.ToolRead:
		icon, label = "file-text", "读取文件"
		if v.Path != "" {
			label = "读取 " + toolDisplayPath(v.Path, root, workspaceUserHome())
		}
	case engine.ToolEdit:
		icon, label = "pencil", "修改文件"
		if v.Path != "" {
			label = "修改 " + toolDisplayPath(v.Path, root, workspaceUserHome())
		}
		if v.Files > 1 && v.Path == "" {
			label = "修改 " + strconv.Itoa(v.Files) + " 个文件"
		} else if v.Files > 1 {
			label += " 等 " + strconv.Itoa(v.Files) + " 个文件"
		}
		if lines := product.ToolLineSummary(v); lines != "" {
			label += " · " + lines
		}
	case engine.ToolSearch:
		icon, label = "search", "搜索"
		if v.Query != "" {
			label = "搜索 " + firstLine(v.Query)
		}
		if v.Matches != nil {
			label += " · " + strconv.Itoa(*v.Matches) + " 处"
			if v.MoreMatches {
				label += "以上"
			}
		}
	case engine.ToolSkill:
		// Only the skill's name and resource path; its instructions are the
		// result, shown in the expanded body.
		icon, label = "sparkles", "使用 Skill"
		switch {
		case v.Path != "":
			label = "读取 Skill 资源"
			if v.Skill != "" {
				label += " · " + v.Skill + "/" + v.Path
			} else {
				label += " · " + v.Path
			}
		case v.Listing:
			label = "查看 Skill 资源"
			if v.Skill != "" {
				label += " · " + v.Skill
			}
		case v.Skill != "":
			label += " · " + v.Skill
		}
	default:
		label = "工具 · " + v.Name
	}
	switch status {
	case view.Failed:
		icon = "triangle-alert"
	case view.Running, view.Stopping:
		icon = "loader-circle"
	case view.Status(product.BlockStatusWaiting):
		icon = "clock"
	case view.Cancelled, view.Status(product.BlockStatusInterrupted):
		icon = "square"
	}
	return icon, label
}

// toolBlockReceipt is a call row's trailing facts and whether they read as a
// failure: the exit code a command's engine reported (other kinds have none),
// otherwise a state that is not a plain success, then the committed duration
// once the call ended. Nothing is shown for a fact no engine reported.
func toolBlockReceipt(block product.Block, v product.ToolView) (string, bool) {
	status := view.Status(block.Status)
	var parts []string
	switch {
	case v.Kind == engine.ToolCommand && v.ExitCode != nil:
		parts = append(parts, "退出 "+strconv.Itoa(*v.ExitCode))
	case toolStatusText(status) != "":
		parts = append(parts, toolStatusText(status))
	case v.Kind == engine.ToolCommand && v.Status != "" && status == view.Completed:
		parts = append(parts, toolOutcomeText(v.Status))
	}
	if status != view.Running && status != view.Stopping && status != view.Status(product.BlockStatusWaiting) {
		if d, known := block.Span.Duration(); known {
			parts = append(parts, workspaceCallDuration(d))
		}
	}
	return strings.Join(parts, " · "), status == view.Failed
}

const (
	toolProcessInset    = 8
	toolDisclosureInset = 6
	toolDisclosureIcon  = 14
	toolDisclosureGap   = 8
)

// buildWorkspaceToolBlock renders one tool block by its presentation type.
func (p *NativePage) buildWorkspaceToolBlock(c *ui.Context, row view.Message, tool transcriptTool, binding workspaceTranscriptBinding) {
	state := p.syncToolBlocks()
	block, _ := p.bindingBlock(binding, row.ID)
	v := product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolOther}, Name: tool.name, Body: product.ToolBodyText, Jump: product.ToolJumpTrace}
	if block.Tool != nil {
		v = *block.Tool
	}
	open := p.toolOpen(binding, row.ID, state)
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
		item := ui.Column(c).Label("Tool content " + row.ID).FillWidth().MinWidth(0).Gap(3)
		compact := p.process.rowGroups[row.ID] != "" && v.Kind != engine.ToolSubagent && v.Kind != engine.ToolTodo
		if compact {
			item.Gap(2)
		}
		item.Children(func() {
			switch v.Kind {
			case engine.ToolSubagent:
				p.buildToolAgentCard(c, row, block, v, tool, binding, open)
			case engine.ToolTodo:
				p.buildToolTodo(c, row, block, v, tool, binding, open)
			default:
				icon, label := toolBlockSummary(block, v, p.workspaceToolRoot())
				tooltip := ""
				if (v.Kind == engine.ToolRead || v.Kind == engine.ToolEdit) && filepath.IsAbs(v.Path) {
					tooltip = v.Path // the title shows it shortened
				} else if v.Kind == engine.ToolCommand && len(label) > 32 {
					tooltip = label
				}
				receipt, failed := toolBlockReceipt(block, v)
				if block.DeniedByUser {
					receipt, failed = "已拒绝", false
				}
				var preview string
				if open {
					preview = p.toolPreview(block, v)
				}
				title := func() {
					p.buildToolDisclosure(c, row.ID, icon, label, tooltip, receipt, view.Status(block.Status), failed, tool, binding, open)
				}
				if compact && open {
					ui.Row(c.Key("title")).FillWidth().Gap(2).AlignItems(ui.Center).Children(func() {
						title()
						ui.Spacer(c).Grow(1)
						p.buildToolOutputActions(c, row.ID, preview, item.Hovered() || item.FocusWithin(), true, func() {
							p.buildToolJumps(c, row.ID, block, v, tool, binding, true)
						})
					})
				} else {
					title()
				}
				if open {
					inset, bottom := float32(toolDisclosureIcon+toolDisclosureGap+toolDisclosureInset), float32(0)
					if compact {
						inset, bottom = toolProcessInset, 6
					}
					ui.Column(c.Key("detail")).FillWidth().MinWidth(0).Padding(0, 0, bottom, inset).Gap(6).Children(func() {
						p.buildToolDetail(c, row, block, v, tool, binding, preview, compact)
					})
				}
			}
		})
	})
}

// buildToolDisclosure is one call row (44 ToolCallList): icon and line, the
// receipt (exit code, state, duration) before the chevron; failed calls keep the command legible
// and highlight the icon and receipt.
func (p *NativePage) buildToolDisclosure(c *ui.Context, rowID, icon, label, tooltip, receipt string, status view.Status, failed bool, tool transcriptTool, binding workspaceTranscriptBinding, open bool) {
	t := c.Theme()
	button := ui.ButtonBase(c.Key("tool-disclosure")).Label("Tool activity " + rowID).
		Expanded(open)
	if tooltip != "" {
		button.Tooltip(tooltip)
	}
	iconColor := t.TextMuted
	labelColor := t.Text.Alpha(.86)
	receiptColor := t.TextMuted
	switch {
	case failed:
		iconColor, receiptColor = t.Danger, t.Danger
	case status == view.Running || status == view.Stopping:
		iconColor, labelColor, receiptColor = t.Accent, t.Text, t.Accent
	case status == view.Status(product.BlockStatusWaiting):
		iconColor, labelColor, receiptColor = t.Warning, t.Text, t.Warning
	case status == view.Cancelled || status == view.Status(product.BlockStatusInterrupted):
		iconColor, labelColor, receiptColor = t.TextMuted, t.TextMuted, t.TextMuted.Alpha(.78)
	}
	compact := p.process.rowGroups[rowID] != ""
	button.AlignSelf(ui.Start).MaxWidthPercent(100).MinWidth(0).MinHeight(24).Padding(2, toolDisclosureInset).Gap(toolDisclosureGap).Radius(6).
		AlignItems(ui.Center).Justify(ui.Start).Background(ui.Transparent).
		TextColor(labelColor).FontSize(13).FontWeight(400).LineHeight(1.4)
	if compact {
		button.Height(24).Padding(0, toolProcessInset).Gap(6).Shrink(1)
	}
	if button.Pressed() {
		button.Background(workspacePalette(c).hover)
	} else if button.Hovered() || button.FocusVisible() {
		button.Background(workspacePalette(c).subtle)
	}
	button.OnClick(func() { p.toggleToolBlock(binding, rowID, tool) }).Children(func() {
		glyph := func() {
			ui.Icon(c, workspaceIcon(icon)).Label("Tool activity icon "+rowID).Size(toolDisclosureIcon, toolDisclosureIcon).TextColor(iconColor).Shrink(0)
		}
		if !compact {
			glyph()
		}
		ui.Text(c, label).TextColor(labelColor).MinWidth(0).Shrink(1).SingleLine().TruncateMiddle()
		// Keep alerts and skill markers without offsetting the title from its output.
		if compact && (failed || icon == "sparkles") {
			glyph()
		}
		if receipt != "" {
			ui.Text(c, receipt).FontSize(12).FontFeatures("tnum").LineHeight(1.4).TextColor(receiptColor).SingleLine().Shrink(0)
		}
		chevron := "chevron-right"
		if open {
			chevron = "chevron-down"
		}
		ui.Icon(c, workspaceIcon(chevron)).Label("Tool disclosure icon "+rowID).Size(14, 14).Shrink(0).TextColor(t.TextMuted.Alpha(.75))
	})
}

// workspaceToolErrorText is the line a failed tool block shows. Common file
// refusals arrive as the model-facing English reason the engine returned (the
// model keeps reading that); a person reads them in Chinese, and a task
// without a project folder says so. Other failures keep their own text.
func workspaceToolErrorText(text string, project bool) string {
	switch strings.TrimSpace(text) {
	case security.ReasonPathMissing:
		if !project {
			return "这个任务没有项目文件夹，找不到这个路径。"
		}
		return "这个路径不存在。"
	case security.ReasonPathAccess:
		return "没有权限访问这个路径。"
	case security.ReasonPathDenied:
		if !project {
			return "这个任务没有项目文件夹，不能访问这个路径。"
		}
		return "这个路径不在工作区内，或受保护。"
	case security.ReasonUserDeclined:
		return "你拒绝了这次调用。"
	case security.ReasonRuleDenied:
		return "权限规则不允许这次调用。"
	case security.ReasonPlanMode:
		return "计划模式下不能写入。"
	}
	return text
}

// toolResultText is a tool block's result as the conversation shows it.
func (p *NativePage) toolResultText(block product.Block) string {
	if block.Status != product.BlockStatusFailed {
		return block.Text
	}
	return workspaceToolErrorText(block.Text, p.workspaceHasProject())
}

func (p *NativePage) buildToolText(c *ui.Context, text string, failed bool) {
	if text == "" {
		return
	}
	color := c.Theme().TextMuted
	if failed {
		color = c.Theme().Danger
	}
	ui.Text(c, text).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(color)
}

func buildToolMono(c *ui.Context, rowID, text string) {
	if text == "" {
		return
	}
	ui.Column(c).Label("Tool output " + rowID).FillWidth().MinWidth(0).Padding(12).Radius(8).Background(workspacePalette(c).subtle).Children(func() {
		ui.Text(c, text).Font("monospace").FontSize(workspaceFontBody).LineHeight(workspaceReadingLineHeight).TextColor(c.Theme().Text)
	})
}

func toolHeaderAction(c *ui.Context, key, text, label string, glyph kiticon.Name, disabled bool, onClick func()) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Label(label).Height(22).Padding(0, 6).Gap(4).Radius(6).
		AlignItems(ui.Center).Justify(ui.Center).Background(ui.Transparent).Disabled(disabled).OnClick(onClick)
	fg := c.Theme().TextMuted
	if disabled {
		fg = fg.Alpha(.45)
	} else if b.Pressed() {
		b.Background(workspacePalette(c).hover)
		fg = c.Theme().Text
	} else if b.Hovered() || b.FocusVisible() {
		b.Background(workspacePalette(c).hover.Alpha(.75))
		fg = c.Theme().Text
	}
	b.TextColor(fg).Children(func() {
		if glyph != "" {
			kit.Icon(c, glyph, kit.IconProps{Small: true, Tone: kit.ToneInherit, Key: "icon"}).Size(12, 12).Shrink(0)
		}
		ui.Text(c, text).FontSize(12).TextColor(fg).SingleLine()
	})
	return b
}

func (p *NativePage) buildToolOutputActions(c *ui.Context, rowID, text string, visible, compact bool, extraActions func()) {
	state := p.syncToolBlocks()
	copied := false
	if state.copied == rowID {
		if left := toolCopiedFor - c.Now().Sub(state.copiedAt); left > 0 {
			copied = true
			c.After(left)
		} else {
			state.copied = ""
		}
	}
	scope := state.scope
	copyLabel, copyGlyph := "复制", kiticon.Copy
	if copied {
		copyLabel, copyGlyph = "已复制", kiticon.Check
	}
	actions := ui.Row(c.Key("actions")).Label("Tool actions " + rowID).AlignItems(ui.Center).Gap(2).Shrink(0)
	if !copied && !visible {
		actions.Opacity(0)
	}
	actions.Children(func() {
		if extraActions != nil {
			extraActions()
		}
		if text == "" {
			return
		}
		copyText := func() {
			if p.toolScope() != scope {
				return
			}
			c.WriteClipboard(text)
			c.Announce("已复制输出")
			p.toolBlocks.copied, p.toolBlocks.copiedAt = rowID, c.Now()
		}
		if compact {
			kit.IconButton(c, copyGlyph, copyLabel, kit.IconButtonProps{Key: "copy", Tooltip: copyLabel + "输出", OnClick: copyText}).Size(22, 22)
		} else {
			toolHeaderAction(c, "copy", copyLabel, copyLabel, copyGlyph, false, copyText)
		}
	})
}

func (p *NativePage) buildToolOutput(c *ui.Context, rowID, text string, compact bool, extraActions func()) bool {
	if text == "" {
		return false
	}
	output := ui.Column(c.Key("tool-output")).Label("Tool output " + rowID).FillWidth().MinWidth(0).
		Radius(10).Background(workspacePalette(c).subtle).Clip()
	if compact {
		output.Radius(6)
	}
	output.Children(func() {
		if !compact {
			ui.Row(c.Key("head")).FillWidth().Height(26).Padding(0, 6, 0, 12).Gap(6).AlignItems(ui.Center).Children(func() {
				kit.Text(c, "输出", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "lang"}).FontSize(12).TextColor(c.Theme().TextMuted).Grow(1)
				p.buildToolOutputActions(c, rowID, text, output.Hovered() || output.FocusWithin(), false, extraActions)
			})
		}
		ui.Scroll(c.Key("body")).FillWidth().MaxHeight(280).Children(func() {
			code := kit.Text(c, text, kit.TextProps{Role: kit.RoleMono, Key: "code"}).Selectable()
			if compact {
				code.Padding(6, 8)
			} else {
				code.Padding(theme.Space2, theme.Space3, theme.Space3)
			}
		})
	})
	return true
}

func (p *NativePage) buildToolReferenceBody(c *ui.Context, rowID string, compact bool, extraActions func()) bool {
	body := p.toolBlocks.bodies[rowID]
	switch {
	case body == nil || body.loading:
		ui.Text(c, "正在读取…").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(c.Theme().TextMuted)
		return false
	case body.problem != "":
		ui.Text(c, body.problem).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(c.Theme().Danger)
		return false
	default:
		placed := p.buildToolOutput(c, rowID, body.text, compact, extraActions)
		if body.more {
			ui.Text(c, "这里只显示开头部分；完整内容可在轨迹中查看。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
		}
		return placed
	}
}

func (p *NativePage) buildToolDiff(c *ui.Context, rowID string, block product.Block, extraActions func()) {
	cached, exists := p.toolBlocks.diffs[rowID]
	if !exists || cached.source != block.Tool {
		diff := block.Tool.Diff
		old, changed := workspaceToolDiffTexts(diff)
		cached = workspaceToolDiff{source: block.Tool, state: &editor.DiffState{Old: editor.NewBuffer(old), New: editor.NewBuffer(changed), Layout: editor.DiffUnified, Indicators: editor.DiffClassic, FitContent: true, Wrap: true, NoLineNumbers: diff.Partial, Font: ui.Font{Family: "monospace", Size: 12}}}
		p.toolBlocks.diffs[rowID] = cached
	}
	headerBorder := c.Theme().Border.Alpha(.45)
	if header := (extraActions != nil); header {
		ui.Column(c).Label("Tool diff "+rowID).FillWidth().MinWidth(0).Radius(theme.RadiusCtrl).Border(1, c.Theme().Border).Clip().Children(func() {
			ui.Row(c.Key("diff-head")).FillWidth().Height(26).Padding(0, 6, 0, 12).Gap(6).AlignItems(ui.Center).
				Background(workspacePalette(c).subtle).
				DrawOver(func(pt *ui.Painter, r ui.Rect) {
					pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, headerBorder, 0)
				}).Children(func() {
				kit.Text(c, "差异", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "lang"}).FontSize(12).TextColor(c.Theme().TextMuted).Grow(1)
				ui.Row(c.Key("actions")).Label("Tool actions " + rowID).AlignItems(ui.Center).Gap(2).Shrink(0).Children(extraActions)
			})
			ui.Box(c.Key("diff-body")).FillWidth().Padding(4, 0).Children(func() {
				editor.DiffView(c, cached.state).FillWidth()
			})
		})
		return
	}
	ui.Column(c).Label("Tool diff "+rowID).FillWidth().MinWidth(0).Radius(theme.RadiusCtrl).Border(1, c.Theme().Border).Padding(4, 0).Clip().Children(func() {
		editor.DiffView(c, cached.state).FillWidth()
	})
}

// Copy always uses exactly the preview that is displayed, including tail limits.
func (p *NativePage) toolPreview(block product.Block, v product.ToolView) string {
	switch v.Kind {
	case engine.ToolCommand:
		if v.OutputInTrace {
			return ""
		}
		return product.ToolTail(p.toolResultText(block), toolTailLines, toolTailBytes)
	case engine.ToolEdit, engine.ToolSearch:
		return ""
	case engine.ToolRead:
		if v.Body == product.ToolBodyReference {
			if body := p.toolBlocks.bodies[block.ID]; body != nil && !body.loading && body.problem == "" {
				return body.text
			}
			return ""
		}
	}
	if block.Status == product.BlockStatusFailed {
		return ""
	}
	return block.Text
}

func (p *NativePage) buildToolJumps(c *ui.Context, rowID string, block product.Block, v product.ToolView, tool transcriptTool, binding workspaceTranscriptBinding, compact bool) {
	action := func(key, tip, label string, glyph kiticon.Name, disabled bool, run func()) {
		if compact {
			kit.IconButton(c, glyph, label, kit.IconButtonProps{Key: key, Tooltip: tip, Disabled: disabled, OnClick: run}).Size(22, 22)
		} else {
			toolHeaderAction(c, key, tip, label, glyph, disabled, run)
		}
	}
	traceLabel := "完整输出"
	if compact {
		traceLabel = "在轨迹中查看"
	}
	_, located := p.toolResourceLocation(binding, block, tool)
	if v.Kind == engine.ToolCommand && v.OutputInTrace && located && block.Ref != nil && block.History != 0 && !block.Truncated {
		traceLabel = "调用记录"
		action("command-output", "命令输出", "Open command output "+rowID, kiticon.Terminal, false, func() { p.openCommandOutput(binding, rowID, tool) })
	}
	action("tool-trace-jump", traceLabel, "Inspect tool result "+rowID, kiticon.Activity, p.trace.loading, func() { p.openToolFullOutput(binding, rowID, tool) })
	if v.Kind == engine.ToolEdit && located && (v.Diff != nil || (v.Files > 0 && block.Ref != nil)) {
		action("tool-diff-jump", "在右栏查看差异", "Open tool diff "+rowID, kiticon.Diff, false, func() { p.openToolDiff(binding, rowID, tool) })
	}
	if v.Jump == product.ToolJumpFile {
		path := v.Path
		action("tool-file-jump", "在右栏打开", "Open tool file "+rowID, kiticon.File, false, func() { p.openToolFile(binding, path) })
	}
}

func (p *NativePage) buildToolDetail(c *ui.Context, row view.Message, block product.Block, v product.ToolView, tool transcriptTool, binding workspaceTranscriptBinding, preview string, compact bool) {
	if block.DeniedByUser {
		p.buildToolText(c, "你拒绝了这次调用。", false)
		return
	}
	failed := block.Status == product.BlockStatusFailed
	result := p.toolResultText(block)
	var renderActions func()
	if !compact {
		renderActions = func() { p.buildToolJumps(c, row.ID, block, v, tool, binding, false) }
	}
	actionsPlaced := false
	switch v.Kind {
	case engine.ToolCommand:
		if v.OutputInTrace {
			// The result is a job receipt; show its status, not the raw JSON.
			p.buildToolText(c, toolReceiptText(v), failed)
			break
		}
		actionsPlaced = p.buildToolOutput(c, row.ID, preview, compact, renderActions)
	case engine.ToolRead:
		switch {
		case v.Body == product.ToolBodyReference:
			actionsPlaced = p.buildToolReferenceBody(c, row.ID, compact, renderActions)
		case failed:
			p.buildToolText(c, result, true)
		default:
			actionsPlaced = p.buildToolOutput(c, row.ID, preview, compact, renderActions)
		}
	case engine.ToolEdit:
		if r := v.FileReceipt; r != nil {
			// Skip redundant "已应用 N" when every file succeeded and the header already counts files.
			if r.FailedPath != "" || (v.Diff == nil && v.Files <= 1) {
				summary := "已应用 " + strconv.Itoa(r.Applied)
				if r.FailedPath != "" {
					summary += " · 失败 1"
					if skipped := v.Files - r.Applied - 1; skipped > 0 {
						summary += " · 已跳过 " + strconv.Itoa(skipped)
					}
				}
				p.buildToolText(c, summary, false)
			}
			if r.FailedPath != "" {
				message := toolDisplayPath(r.FailedPath, p.detail.Session.Workspace, workspaceUserHome())
				if r.Failure != "" {
					message += " · " + r.Failure
				}
				p.buildToolText(c, message, true)
			}
		} else if failed {
			p.buildToolText(c, result, true)
		}
		if v.Diff != nil {
			p.buildToolDiff(c, row.ID, block, renderActions)
			actionsPlaced = true
		} else if !failed && v.FileReceipt == nil {
			p.buildToolText(c, block.Text, false)
		}
	case engine.ToolSearch:
		if failed || len(v.Results) == 0 {
			p.buildToolText(c, result, failed)
			break
		}
		ui.Column(c).Label("Tool results " + row.ID).FillWidth().MinWidth(0).
			Radius(theme.RadiusCtrl).Background(workspacePalette(c).subtle).Clip().Children(func() {
			ui.Row(c.Key("search-head")).FillWidth().Height(26).Padding(0, 6, 0, 12).Gap(6).AlignItems(ui.Center).Children(func() {
				kit.Text(c, "搜索结果", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "lang"}).FontSize(12).TextColor(c.Theme().TextMuted).Grow(1)
				if !compact {
					ui.Row(c.Key("actions")).Label("Tool actions " + row.ID).AlignItems(ui.Center).Gap(2).Shrink(0).Children(renderActions)
				}
			})
			ui.Column(c.Key("rows")).FillWidth().MinWidth(0).Padding(4, 4).Gap(1).Children(func() {
				for i, match := range v.Results {
					label := match.Path
					if match.Line > 0 {
						label += ":" + strconv.Itoa(match.Line)
					}
					if text := firstLine(strings.TrimSpace(match.Text)); text != "" {
						label += " · " + text
					}
					path := match.Path
					rowBtn := ui.ButtonBase(c.Key("tool-result-"+strconv.Itoa(i))).Label("Open search result "+row.ID+" "+strconv.Itoa(i)).
						FillWidth().MinHeight(24).Padding(2, 6).Radius(6).AlignItems(ui.Center).Justify(ui.Start).Background(ui.Transparent).
						TextColor(c.Theme().Text).FontSize(12).Disabled(path == "").
						OnClick(func() { p.openToolLine(binding, path, match.Line) })
					if rowBtn.Hovered() || rowBtn.FocusVisible() {
						rowBtn.Background(workspacePalette(c).hover.Alpha(.7))
					}
					rowBtn.Children(func() {
						ui.Text(c, label).Font("monospace").FontSize(12).TextColor(c.Theme().Text).FillWidth().MinWidth(0).Shrink(1).SingleLine()
					})
				}
			})
		})
		actionsPlaced = true
	default:
		if failed {
			p.buildToolText(c, result, true)
		} else {
			actionsPlaced = p.buildToolOutput(c, row.ID, preview, compact, renderActions)
		}
	}
	if block.Truncated {
		ui.Text(c, "结果已截断，完整内容可在轨迹中查看。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
	}
	if !actionsPlaced && !compact {
		ui.Row(c).Label("Tool actions " + row.ID).FillWidth().Gap(4).Wrap().Children(renderActions)
	}
}

// openToolFullOutput opens a call's complete record (44 FullOutput): its own
// trace step on the 预览 tab, which reads the result within the detail budget
// and pages the raw record beyond it. It re-runs and retries nothing.
func (p *NativePage) openToolFullOutput(binding workspaceTranscriptBinding, rowID string, tool transcriptTool) {
	if !p.transcriptBindingCurrent(binding) {
		return
	}
	p.trace.tab = "preview"
	p.inspectTranscriptTool(binding, rowID, tool)
}

func agentStatusText(status view.Status) string {
	switch status {
	case view.Running, view.Stopping:
		return "运行中"
	case view.Completed:
		return "完成"
	case view.Failed:
		return "失败"
	}
	if text := toolStatusText(status); text != "" {
		return text
	}
	return string(status)
}

// buildToolAgentCard renders a sub-Agent call as a card: task and status,
// its result summary when expanded, and entry into the child session record.
func (p *NativePage) buildToolAgentCard(c *ui.Context, row view.Message, block product.Block, v product.ToolView, tool transcriptTool, binding workspaceTranscriptBinding, open bool) {
	status := view.Status(block.Status)
	ui.Column(c).Label("Agent card "+row.ID).FillWidth().MinWidth(0).Padding(12).Gap(8).Radius(12).
		Border(1, c.Theme().Border).Background(workspacePalette(c).subtle).Children(func() {
		header := ui.ButtonBase(c.Key("agent-card")).Label("Tool activity " + row.ID).Expanded(open).
			FillWidth().Height(28).Gap(8).Radius(0).AlignItems(ui.Center).Justify(ui.Start).Background(ui.Transparent).
			TextColor(c.Theme().Text).FontSize(workspaceFontBody).LineHeight(1.5)
		header.OnClick(func() { p.toggleToolBlock(binding, row.ID, tool) }).Children(func() {
			icon := "users-round"
			if status == view.Failed {
				icon = "triangle-alert"
			}
			ui.Icon(c, workspaceIcon(icon)).Label("Tool activity icon "+row.ID).Size(16, 16).Shrink(0)
			task := firstLine(v.Task)
			if task == "" {
				task = "子 Agent"
			}
			ui.Text(c, task).FontWeight(600).MinWidth(0).Shrink(1).SingleLine()
			ui.Box(c).Grow(1)
			color := c.Theme().TextMuted
			if status == view.Failed {
				color = c.Theme().Danger
			}
			ui.Text(c, agentStatusText(status)).FontSize(workspaceFontCaption).TextColor(color).Shrink(0)
		})
		if open {
			if v.Body == product.ToolBodyReference {
				p.buildToolReferenceBody(c, row.ID, false, nil)
			} else {
				p.buildToolText(c, block.Text, status == view.Failed)
			}
		}
		ui.Row(c).Label("Tool actions " + row.ID).FillWidth().Gap(4).Wrap().Children(func() {
			kit.Button(c, "进入子会话", kit.ButtonProps{Key: "child", Kind: kit.Ghost, Disabled: v.Jump != product.ToolJumpChild || p.trace.loading, OnClick: func() { p.enterTranscriptToolChild(binding, row.ID, tool) }}).Label("Enter agent session " + row.ID)
			kit.Button(c, "在轨迹中查看", kit.ButtonProps{Key: "trace", Kind: kit.Ghost, Disabled: p.trace.loading, OnClick: func() { p.inspectTranscriptTool(binding, row.ID, tool) }}).Label("Inspect tool result " + row.ID)
		})
	})
}

// buildToolTodo renders a plan update: the latest of a Turn in full, earlier
// ones as one "updated" line that can still be opened.
func (p *NativePage) buildToolTodo(c *ui.Context, row view.Message, block product.Block, v product.ToolView, tool transcriptTool, binding workspaceTranscriptBinding, open bool) {
	if v.Superseded && !open {
		p.buildToolDisclosure(c, row.ID, "list", "待办已更新", "", "", view.Status(block.Status), false, tool, binding, false)
		return
	}
	ui.Column(c).Label("Todo list "+row.ID).FillWidth().MinWidth(0).Padding(12).Gap(6).Radius(12).
		Border(1, c.Theme().Border).Background(workspacePalette(c).subtle).Children(func() {
		title := "待办清单"
		if text := toolStatusText(view.Status(block.Status)); text != "" {
			title += " · " + text
		}
		if v.Superseded {
			p.buildToolDisclosure(c, row.ID, "list", title+" · 已更新", "", "", view.Status(block.Status), false, tool, binding, true)
		} else {
			ui.Row(c).Label("Tool activity " + row.ID).FillWidth().Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon("list")).Label("Tool activity icon "+row.ID).Size(15, 15).TextColor(c.Theme().TextMuted).Shrink(0)
				ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(600).MinWidth(0).SingleLine()
			})
		}
		t := c.Theme()
		for i, todo := range v.Todos {
			icon, iconColor, textColor := "square", t.TextMuted.Alpha(.75), t.Text
			switch todo.Status {
			case engine.TodoCompleted:
				icon, iconColor, textColor = "check", t.Success.Alpha(.85), t.TextMuted
			case engine.TodoInProgress:
				icon, iconColor, textColor = "loader-circle", t.Accent, t.Text
			}
			ui.Row(c).Label("Todo item " + row.ID + " " + strconv.Itoa(i)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon(icon)).Label("Todo status "+row.ID+" "+strconv.Itoa(i)+" "+string(todo.Status)).Size(14, 14).TextColor(iconColor).Shrink(0)
				ui.Text(c, todo.Text).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(textColor).MinWidth(0).Grow(1)
			})
		}
		if len(v.Todos) == 0 {
			text := v.Plan
			if text == "" {
				text = block.Text
			}
			p.buildToolText(c, text, block.Status == product.BlockStatusFailed)
		}
	})
}
