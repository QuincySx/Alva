//go:build desktop

package hubdesktop

import (
	"fmt"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// workspaceTranscriptBinding names the Message Stream a row action came
// from: the conversation (child "") or a sub-agent's read-only conversation
// (child is its panel row key).
type workspaceTranscriptBinding struct {
	session, branch string
	generation      uint64
	child           string
}

// Result references and native ownership remain separate from each other and
// row text. The value is comparable so stale UI actions can be rejected.
type transcriptTool struct {
	sessionID string
	nativeID  string
	name      string
	reference engine.Reference
	hasRef    bool
}

func transcriptToolOf(block product.Block) transcriptTool {
	tool := transcriptTool{sessionID: block.SessionID, nativeID: block.NativeSessionID, name: block.Name}
	if block.Ref != nil {
		tool.reference, tool.hasRef = *block.Ref, true
	}
	return tool
}

// transcriptRow keeps the established row roles; the shared view and this
// renderer still branch on them while blocks carry the typed facts.
func transcriptRow(block product.Block) view.Message {
	row := view.Message{ID: block.ID, RunID: block.AttemptID, Text: block.Text, Status: view.Status(block.Status)}
	if block.Usage != nil {
		row.Role = "Usage"
		return row
	}
	if block.Context != nil {
		row.Role, row.Text = "Context", workspaceContextStatusText(block)
		return row
	}
	switch block.Kind {
	case product.BlockKindUser:
		row.Role = "You"
	case product.BlockKindReply:
		row.Role = "Alva"
	case product.BlockKindReasoning:
		row.Role = "Thinking"
	case product.BlockKindContent:
		row.Role = "Content · " + block.Name
	case product.BlockKindTool:
		row.Role = "Tool · " + block.Name
	case product.BlockKindInteraction:
		row.Role = "Interaction"
	case product.BlockKindActivity:
		row.Role = "Execution activity · " + block.Name
	case product.BlockKindTimeline:
		row.Role, row.RunID = "Notice", ""
	default:
		row.Role = "Status"
		switch block.Name {
		case "retry":
			row.Role = "Retry warning"
		case "notice", "fallback_notice", product.BlockNameSavepointSkipped:
			row.Role = "Notice"
		}
	}
	return row
}

// workspaceConversationText is what the conversation shows for a block, or
// false when it shows nothing. Product timeline records are internal (the
// handoff index delivered to an engine, route audit, fallback bookkeeping):
// only the few a person can act on become a short Chinese notice. A
// settlement's own text is product bookkeeping too, so it becomes a line by
// outcome, and a Stop's settlement is left to the stopped notice under the
// reply. The original records stay in history, the trace and the handoff pane.
func workspaceConversationText(block product.Block) (string, bool) {
	switch block.Kind {
	case product.BlockKindTimeline:
		switch block.Name {
		case "execution_owner_failure":
			return "这一轮没有确认正常结束，不会自动重做。", true
		case hub.TimelineWaitResumed:
			return "已从等待点继续。", true
		case hub.TimelineWaitAbandoned:
			return "已放弃这个等待点；之前的结果和改动都保留。", true
		case "worker_outcome":
			return "协作成员的任务有了结果，详情见「协作」。", true
		case "worker_worktree", "worker_adoption":
			return "协作成员的工作区有更新，详情见「协作」。", true
		}
		return "", false
	case product.BlockKindStatus:
		if block.Name == "error" {
			return workspaceErrorText(block.Text), true
		}
		if block.Name != "settlement" {
			break
		}
		switch block.Status {
		case product.BlockStatusInterrupted:
			return "这一轮被中断了，结果未知，不会自动重做。", true
		case product.BlockStatusFailed:
			return "这一轮没有正常结束，不会自动重做。", true
		}
		return "", false
	}
	return block.Text, true
}

func (p *NativePage) resetTranscript() {
	p.interactionCards.rows = nil
	p.transcript = product.NewTranscriptWindow(0)
	p.transcriptRows, p.transcriptBlocks, p.transcriptTools, p.transcriptSkipped = nil, nil, nil, nil
	p.turnScrubber.reset()
}

// projectTranscript turns the window's blocks, with the pending requests
// placed among them, into shared message rows.
func (p *NativePage) projectTranscript() {
	blocks := p.bindInteractionBlocks(p.transcript.Blocks())
	rows := make([]view.Message, 0, len(blocks))
	p.transcriptBlocks = make(map[string]product.Block, len(blocks))
	p.transcriptTools = make(map[string]transcriptTool)
	p.transcriptSkipped = nil
	for _, block := range blocks {
		text, shown := workspaceConversationText(block)
		if !shown {
			continue
		}
		// Copy and the row read the shown line, never the internal record.
		block.Text = text
		if block.Kind == product.BlockKindStatus && block.Name == product.BlockNameSavepointSkipped && block.TurnID != "" {
			if p.transcriptSkipped == nil {
				p.transcriptSkipped = map[string]bool{}
			}
			p.transcriptSkipped[block.TurnID] = true
		}
		rows = append(rows, transcriptRow(block))
		p.transcriptBlocks[block.ID] = block
		if block.Kind == product.BlockKindTool {
			p.transcriptTools[block.ID] = transcriptToolOf(block)
		}
	}
	rows = p.projectWorkspaceProcessRows(rows)
	p.transcriptRows = rows
	p.markWaitingCardRow()
	// Pending requests change rows without a detail refresh.
	p.model.Messages = rows
	p.turnScrubber.rebuild(rows)
	p.refreshToolBlocks()
	p.projectSubagents(blocks)
}

// A partial Turn may project hundreds of records into one collapsed row.
// Its first visible row cannot express upward scrolling intent; use one explicit
// bounded Older action rather than repeatedly draining history during Build.
func (p *NativePage) workspacePartialProcessHead() bool {
	return len(p.model.Messages) > 0 && p.model.Messages[0].Role == "Work trace"
}

// followTranscriptScroll pages by what the last frame showed: near the top it
// loads earlier blocks, near the bottom of a trimmed window it reloads the latest.
func (p *NativePage) followTranscriptScroll() {
	first, last := p.chat.VisibleRows()
	if last < first || p.selected == "" || p.polling || p.busy {
		return
	}
	if first < 5 && p.transcript.MoreBefore() && !p.workspacePartialProcessHead() {
		p.older()
		return
	}
	if p.transcript.MoreAfter() && last >= len(p.model.Messages)-5 {
		p.loadTail()
	}
}

func (p *NativePage) buildWorkspaceTranscript(c *ui.Context) {
	p.syncToolBlocks() // Scope cleanup also runs while process parents are collapsed.
	p.followTranscriptScroll()
	_, p.chat.MessageGap, _ = p.readingPreferences().ReadingMetrics()
	ui.Column(c).Label("Conversation transcript").Grow(1).MinHeight(0).FillWidth().Padding(16, 0, 0, 0).Children(func() {
		p.buildWorkspaceForkBanner(c)
		if p.transcript.MoreBefore() && p.workspacePartialProcessHead() {
			kit.Button(c, "加载更早记录", kit.ButtonProps{Key: "earlier-process", Kind: kit.Ghost, Disabled: p.polling || p.busy, OnClick: p.older}).Label("Load earlier process history").AlignSelf(ui.Start)
		}
		ui.Column(c.Key("transcript-stage")).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Bind(&p.turnScrubber.stage).Children(func() {
			p.chat.BuildMessages(c)
			p.buildWorkspaceTurnScrubber(c)
		})
		p.captureNavigationAttentionFrame()
		p.buildWorkspaceContinue(c)
	})
}

func (p *NativePage) transcriptBinding() workspaceTranscriptBinding {
	return workspaceTranscriptBinding{p.selected, p.detail.Session.ActiveBranchID, p.generation, ""}
}

// transcriptBindingCurrent reports that a row action's stream is still the
// one shown for the same session, branch and generation.
func (p *NativePage) transcriptBindingCurrent(binding workspaceTranscriptBinding) bool {
	current := p.transcriptBinding()
	current.child = binding.child
	return binding == current && (binding.child == "" || p.subagentConversation(binding.child) != nil)
}

// bindingBlock is the block a binding's stream shows under id.
func (p *NativePage) bindingBlock(binding workspaceTranscriptBinding, id string) (product.Block, bool) {
	if binding.child == "" {
		block, ok := p.transcriptBlocks[id]
		return block, ok
	}
	if conversation := p.subagentConversation(binding.child); conversation != nil {
		block, ok := conversation.blocks[id]
		return block, ok
	}
	return product.Block{}, false
}

// bindingTool is the tool identity a binding's stream shows under id.
func (p *NativePage) bindingTool(binding workspaceTranscriptBinding, id string) (transcriptTool, bool) {
	if binding.child == "" {
		tool, ok := p.transcriptTools[id]
		return tool, ok
	}
	if conversation := p.subagentConversation(binding.child); conversation != nil {
		tool, ok := conversation.tools[id]
		return tool, ok
	}
	return transcriptTool{}, false
}

// workspaceConversationWidth returns the active conversation column's maximum
// width from preferences (760 narrow, 960 wide, or 0 for full width).
func (p *NativePage) workspaceConversationWidth() float32 {
	return p.displayPreferences(false).ReadingMaxWidth()
}

func (p *NativePage) applyWorkspaceConversationColumn(el ui.Element) ui.Element {
	el.FillWidth().MinWidth(0).AlignSelf(ui.Center)
	if width := p.workspaceConversationWidth(); width > 0 {
		el.MaxWidth(width)
	}
	return el
}

// Tool blocks keep per-block expansion within the currently observed
// session/branch/generation (workspaceToolBlocks). All actual rows and reading
// anchors remain owned by the shared NativeView.
func newWorkspaceTranscriptRenderer(p *NativePage, options *markdown.Options) func(*ui.Context, view.Message) bool {
	return func(c *ui.Context, row view.Message) bool {
		width := p.workspaceConversationWidth()
		if p.pane == "companions" {
			width = 760
		}
		col := ui.Column(c).FillWidth().MinWidth(0).AlignSelf(ui.Center)
		if width > 0 {
			col.MaxWidth(width)
		}
		col.Children(func() {
			p.buildWorkspaceTranscriptRow(c, row, options)
		})
		return true
	}
}

func (p *NativePage) renderPluginRow(c *ui.Context, b product.Block, row view.Message, current workspaceTranscriptBinding) bool {
	scope := documentScope(MiddleSurfaceTranscript, current, row.ID, row.Text, row.Status == view.Running || row.Status == view.Stopping)
	for _, v := range p.middlePluginRegistry.plugins {
		if !p.disabled[v.ID] && v.Surfaces&scope.Surface != 0 && v.RenderRow != nil && v.RenderRow(c, b, scope) {
			return true
		}
	}
	return false
}

func (p *NativePage) buildWorkspaceTranscriptRow(c *ui.Context, row view.Message, options *markdown.Options) {
	current := p.transcriptBinding()
	if b, ok := p.bindingBlock(current, row.ID); ok {
		if p.renderPluginRow(c, b, row, current) {
			return
		}
	}
	if row.Role == "Work trace" {
		p.buildWorkspaceProcess(c, row.ID, options)
		return
	}
	if row.Role == "You" {
		user := ui.Column(c).FillWidth()
		if len(p.model.Messages) > 0 && row.ID != p.model.Messages[0].ID && p.transcriptBlocks[row.ID].Name != "interjection" {
			_, within, between := p.readingPreferences().ReadingMetrics()
			user.Padding(between-within, 0, 0, 0)
		}
		user.Children(func() { p.buildWorkspaceUserTurn(c, row) })
		return
	}
	if block, shown := p.transcriptBlocks[row.ID]; shown {
		switch {
		case block.Kind == product.BlockKindInteraction:
			// Pending controls live above the composer. Settled decisions stay in history.
			if _, pending := p.syncInteractionCards().actions[row.ID]; !pending {
				p.buildWorkspaceInteractionCard(c, row, block)
			}
			return
		case block.Usage != nil:
			buildWorkspaceUsageLine(c, row.ID, *block.Usage)
			return
		case block.Context != nil:
			p.buildWorkspaceContextStatus(c, row.ID, block)
			return
		}
	}
	tool, exists := p.transcriptTools[row.ID]
	if !exists {
		p.buildWorkspaceTranscriptMessage(c, row, current, options)
		return
	}
	p.buildWorkspaceToolBlock(c, row, tool, current)
}

func (p *NativePage) transcriptAuthor(row view.Message) (string, string) {
	// The block carries only its attempt's unambiguous committed origin.
	block, exists := p.transcriptBlocks[row.ID]
	if !exists || block.SessionID != p.selected || block.NativeSessionID == "" {
		return "", ""
	}
	var target hub.Target
	found := false
	for _, branch := range p.detail.Branches {
		if branch.SessionID != block.SessionID || branch.NativeSessionID != block.NativeSessionID {
			continue
		}
		if found && hub.RouteKey(target) != hub.RouteKey(branch.Target) {
			return "", ""
		}
		target, found = branch.Target, true
	}
	if !found {
		return "", ""
	}
	author := hub.LocalEngineName(target.EngineID)
	if p.api().Operations != nil && p.api().LocalEngines() != nil {
		author = p.api().LocalEngines().EngineName(target.EngineID)
	}
	if author == "" || author == "alva" {
		author = "Alva"
	}
	model := target.ModelID
	if model == "engine-default" {
		model = ""
	}
	return author, model
}

func (p *NativePage) copyTranscriptMessage(c *ui.Context, binding workspaceTranscriptBinding, id string) {
	if !p.transcriptBindingCurrent(binding) {
		return
	}
	if block, exists := p.bindingBlock(binding, id); exists && block.Text != "" {
		c.WriteClipboard(block.Text)
		c.Announce("已复制消息")
	}
}

func (p *NativePage) buildWorkspaceTranscriptMessage(c *ui.Context, row view.Message, binding workspaceTranscriptBinding, options *markdown.Options) {
	// A sub-agent's conversation is read-only: no regenerate, versions or source menu.
	own := binding.child == ""
	assistant := row.Role == "Alva" && own
	block, _ := p.bindingBlock(binding, row.ID)
	ui.Column(c).Label("Message turn " + row.ID).FillWidth().MinWidth(0).Gap(8).Children(func() {
		ui.Column(c).Label("Message content " + row.ID).FillWidth().MinWidth(0).Gap(4).Children(func() {
			streaming := row.Status == view.Running || row.Status == view.Stopping
			scope := documentScope(MiddleSurfaceTranscript, binding, row.ID, row.Text, streaming)
			p.withMiddleScope(scope, func() { p.buildWorkspaceTranscriptMarkdown(c, row, options) })
			if block.Truncated {
				ui.Text(c, "内容较长，这里只显示开头部分；完整内容保存在原始记录中。").Label("Message truncated " + row.ID).
					FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
			}
			if row.Text != "" {
				ui.Row(c).Label("Message content actions " + row.ID).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
					workspaceIconAction(c, "message-copy", "Copy message "+row.ID, "copy").Tooltip("复制消息").OnClick(func() {
						p.copyTranscriptMessage(c, binding, row.ID)
					})
					if assistant {
						p.buildWorkspaceReplyActions(c, block)
					} else if own && block.Kind == product.BlockKindStatus && block.Name == "error" {
						p.buildWorkspaceFailureActions(c, binding, block)
					}
					workspaceIconAction(c, "message-more", "Message actions "+row.ID, "ellipsis").Menu(func(m *ui.Menu) {
						key := fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%s\x00copy", binding.session, binding.branch, binding.generation, binding.child, row.ID)
						if m.Item("复制消息").ID(key).Chosen() {
							p.copyTranscriptMessage(c, binding, row.ID)
						}
						if !own {
							return
						}
						author, model := p.transcriptAuthor(row)
						if author != "" {
							m.Item("来源：" + author).Disabled(true)
						}
						if model != "" {
							m.Item("模型：" + model).Disabled(true)
						}
						p.html.replyMenu(c, m, binding, row.ID)
					})
				})
			}
		})
	})
}

func (p *NativePage) buildWorkspaceTranscriptMarkdown(c *ui.Context, row view.Message, options *markdown.Options) {
	if options == nil {
		options = &markdown.Options{}
	}
	previous := options.Theme
	theme := markdown.Theme{}
	if previous != nil {
		theme = *previous
	}
	theme.FontSize, theme.LineHeight = c.Theme().FontSize, workspaceReadingLineHeight
	if theme.LineHeight == 0 {
		theme.LineHeight = workspaceReadingLineHeight
	}
	lineHeight, paragraphGap, _ := p.readingPreferences().ReadingMetrics()
	theme.LineHeight = lineHeight
	theme.BlockSpacing = paragraphGap / theme.FontSize
	if row.Status == view.Failed {
		theme.Text = c.Theme().Danger
	} else if p.process.rowGroups[row.ID] != "" {
		// A public note inside a work process reads secondary (44 ProcessNote).
		theme.Text = c.Theme().TextMuted
	}
	priorBlock := options.CodeBlock
	p.styleMarkdownCode(c, &theme, options)
	options.Theme = &theme
	defer func() { options.Theme = previous; options.CodeBlock = priorBlock }()
	if row.Text == "" && (row.Status == view.Running || row.Status == view.Stopping) {
		ui.Text(c, "正在整理思路…").FontSize(c.Theme().FontSize).LineHeight(p.readingLineHeight()).TextColor(c.Theme().TextMuted)
	} else if row.Status == view.Running || row.Status == view.Stopping {
		markdown.Stream(c, row.Text, options)
	} else {
		markdown.View(c, row.Text, options)
	}
	if row.Error != "" {
		ui.Text(c, row.Error).TextColor(c.Theme().Danger).FontSize(workspaceFontCaption)
	}
}

func (p *NativePage) transcriptToolBranch(tool transcriptTool) string {
	nativeID := tool.nativeID
	if tool.hasRef && tool.reference.SessionID != "" {
		nativeID = tool.reference.SessionID
	}
	for _, branch := range p.detail.Branches {
		if nativeID != "" && branch.SessionID == tool.sessionID && branch.NativeSessionID == nativeID {
			return branch.ID
		}
	}
	return ""
}

// toolResourceLocation keeps the two cursors separate. A parent row has a
// product history position. A child row has a native sequence reachable
// only through the committed parent links for that conversation.
func (p *NativePage) toolResourceLocation(binding workspaceTranscriptBinding, block product.Block, tool transcriptTool) (hub.WorkspaceTab, bool) {
	if !p.transcriptBindingCurrent(binding) || binding.session != p.selected || binding.branch == "" || block.ID == "" || block.Tool == nil {
		return hub.WorkspaceTab{}, false
	}
	tab := hub.WorkspaceTab{URI: block.ID, Cursor: block.History}
	if binding.child == "" {
		tab.BranchID = p.transcriptToolBranch(tool)
		if tab.BranchID == "" && !tool.hasRef && block.Tool.Kind == engine.ToolEdit {
			tab.BranchID = binding.branch
		}
		return tab, tab.BranchID != "" && !p.subagentViewing()
	}
	child := p.subagentConversation(binding.child)
	if child == nil || !child.located || p.subagents.view != binding.child || p.subagents.trace ||
		child.target.SessionID != binding.session || child.target.BranchID == "" || len(child.target.Path) == 0 || len(child.target.Path) > len(tab.ChildPath) ||
		block.Ref == nil || block.Ref.Sequence == 0 || block.History != block.Ref.Sequence || block.Ref.SessionID != child.row.ChildSessionID || block.NativeSessionID != child.row.ChildSessionID {
		return hub.WorkspaceTab{}, false
	}
	tab.BranchID = child.target.BranchID
	for i, hop := range child.target.Path {
		if hop.LinkSequence == 0 {
			return hub.WorkspaceTab{}, false
		}
		tab.ChildPath[i] = hop.LinkSequence
	}
	return tab, true
}

// inspectTranscriptTool switches the middle window to the trace of the tool's
// own native branch and selects its step. The block's Turn and history
// position bind the jump; a tool without a reference opens the branch tail.
func (p *NativePage) inspectTranscriptTool(binding workspaceTranscriptBinding, rowID string, tool transcriptTool) {
	p.jumpTranscriptTool(binding, rowID, tool, false)
}

// enterTranscriptToolChild opens an agent call's step like inspectTranscriptTool
// and then enters the child session it started, keeping the parent trace for
// the trace view's existing return.
func (p *NativePage) enterTranscriptToolChild(binding workspaceTranscriptBinding, rowID string, tool transcriptTool) {
	p.jumpTranscriptTool(binding, rowID, tool, true)
}

func (p *NativePage) jumpTranscriptTool(binding workspaceTranscriptBinding, rowID string, tool transcriptTool, child bool) {
	if binding.child != "" {
		p.jumpSubagentTool(binding, rowID, tool, child)
		return
	}
	if binding != p.transcriptBinding() || tool.sessionID != p.selected || p.transcriptTools[rowID] != tool {
		return
	}
	branch := p.transcriptToolBranch(tool)
	if branch == "" {
		p.problem = "这条工具记录没有可用的原始分支。"
		return
	}
	block := p.transcriptBlocks[rowID]
	target := product.TraceTarget{SessionID: binding.session, BranchID: branch}
	p.trace.active = true
	if !sameTraceTarget(p.trace.target, target) || len(p.trace.frames) > 0 {
		p.trace.frames = nil
	}
	if !tool.hasRef || tool.reference.Sequence == 0 {
		p.openTrace(target, 0, product.TraceHint{})
		return
	}
	if child {
		p.trace.childJump = tool.reference.Sequence
	}
	p.openTrace(target, tool.reference.Sequence, product.TraceHint{Turn: block.Turn, History: block.History})
}

// buildWorkspaceUserTurn draws a user message: the bubble with its version
// switcher and hover actions, the editor while it is being edited, or the
// compact note of a message interjected while the Turn ran.
func (p *NativePage) buildWorkspaceUserTurn(c *ui.Context, row view.Message) {
	block := p.transcriptBlocks[row.ID]
	interjected := block.Name == "interjection"
	if p.thread.editTurn != "" && p.thread.editTurn == block.TurnID && !interjected {
		ui.Row(c).Label("User turn " + row.ID).FillWidth().Justify(ui.End).Children(func() {
			p.buildWorkspaceVersionEditor(c, block)
		})
		return
	}
	if interjected {
		p.buildWorkspaceUserBubble(c, row, "插话", nil)
		return
	}
	p.buildWorkspaceUserBubble(c, row, "", func(visible bool) {
		p.buildWorkspaceUserActions(c, block, visible)
	})
}

// The bubble leads from the right. Its actions share the line when they fit,
// and wrap below a wide bubble without changing geometry on hover or focus.
func (p *NativePage) buildWorkspaceUserBubble(c *ui.Context, row view.Message, caption string, actions func(visible bool)) {
	t := c.Theme()
	bubbleEdge := t.Accent.Alpha(.24)
	bubbleText := t.Text.Mix(t.Accent, .22)
	turn := ui.Column(c).Label("User turn " + row.ID).FillWidth().Gap(4).AlignItems(ui.End)
	turn.Children(func() {
		if caption != "" {
			kit.Text(c, caption, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "interjection-label"})
		}
		ui.Row(c).Label("User message column " + row.ID).FillWidth().Reverse().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
			textWidth, _ := c.MeasureText(0, ui.Span{Text: row.Text, Font: t.Font, Size: t.FontSize, Weight: 400})
			ui.Column(c).Label("User message "+row.ID).Width(min(textWidth+24, 560)).MaxWidthPercent(100).MinWidth(0).
				Padding(8, 12).Radius(workspacePaneRadius).Background(workspacePalette(c).subtle).
				DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Stroke(r, bubbleEdge, workspacePaneRadius, 1)
				}).Children(func() {
				ui.Text(c, row.Text).TextColor(bubbleText).FontSize(t.FontSize).FontWeight(400).LineHeight(p.readingLineHeight())
			})
			if actions != nil {
				actions(turn.Hovered() || turn.FocusWithin())
			}
		})
	})
}
