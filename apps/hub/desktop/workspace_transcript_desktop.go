// INPUT: Product TranscriptWindow content blocks, typed native references, the trace view's jump entry and the page's chart block hook.
// OUTPUT: Block-to-row projection (pending requests bound in), scroll-driven paging, reply columns, copy actions, interaction cards, usage lines, context compaction lines and tool blocks that open their trace step or child session record.
// POS: [L7 Hub UI] Keeps product presentation and tool details separate from shared scrolling and Markdown; never model context.
//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

type workspaceTranscriptBinding struct {
	session, branch string
	generation      uint64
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
		row.Role, row.RunID = "Product · "+block.Name, ""
	default:
		row.Role = "Status"
		switch block.Name {
		case "retry":
			row.Role = "Retry warning"
		case "notice", "fallback_notice":
			row.Role = "Notice"
		}
	}
	return row
}

func (p *NativePage) resetTranscript() {
	p.transcript = product.NewTranscriptWindow(0)
	p.transcriptRows, p.transcriptBlocks, p.transcriptTools = nil, nil, nil
}

// projectTranscript turns the window's blocks, with the pending requests
// placed among them, into shared message rows.
func (p *NativePage) projectTranscript() {
	blocks := p.bindInteractionBlocks(p.transcript.Blocks())
	rows := make([]view.Message, 0, len(blocks))
	p.transcriptBlocks = make(map[string]product.Block, len(blocks))
	p.transcriptTools = make(map[string]transcriptTool)
	for _, block := range blocks {
		if block.Kind == product.BlockKindTimeline && block.Name == "branch_switch" {
			continue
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
	p.refreshToolBlocks()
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
	_, _, p.chat.MessageGap = p.readingPreferences().ReadingMetrics()
	ui.Column(c).Label("Conversation transcript").Grow(1).MinHeight(0).FillWidth().Padding(16, 0, 0, 0).Children(func() {
		p.buildWorkspaceForkBanner(c)
		if p.transcript.MoreBefore() && p.workspacePartialProcessHead() {
			kit.Button(c, "加载更早记录", kit.ButtonProps{Key: "earlier-process", Kind: kit.Ghost, Disabled: p.polling || p.busy, OnClick: p.older}).Label("Load earlier process history").AlignSelf(ui.Start)
		}
		p.chat.BuildMessages(c)
		p.buildWorkspaceContinue(c)
	})
}

func (p *NativePage) transcriptBinding() workspaceTranscriptBinding {
	return workspaceTranscriptBinding{p.selected, p.detail.Session.ActiveBranchID, p.generation}
}

// Tool blocks keep per-block expansion within the currently observed
// session/branch/generation (workspaceToolBlocks). All actual rows and reading
// anchors remain owned by the shared NativeView.
func newWorkspaceTranscriptRenderer(p *NativePage, options *markdown.Options) func(*ui.Context, view.Message) bool {
	return func(c *ui.Context, row view.Message) bool {
		current := p.transcriptBinding()
		if row.Role == "Work trace" {
			p.buildWorkspaceProcess(c, row.ID, options)
			return true
		}
		if row.Role == "You" {
			p.buildWorkspaceUserTurn(c, row)
			return true
		}
		if block, shown := p.transcriptBlocks[row.ID]; shown {
			switch {
			case block.Kind == product.BlockKindInteraction:
				p.buildWorkspaceInteractionCard(c, row, block)
				return true
			case block.Usage != nil:
				buildWorkspaceUsageLine(c, row.ID, *block.Usage)
				return true
			case block.Context != nil:
				p.buildWorkspaceContextStatus(c, row.ID, block)
				return true
			}
		}
		tool, exists := p.transcriptTools[row.ID]
		if !exists {
			p.buildWorkspaceTranscriptMessage(c, row, current, options)
			return true
		}
		p.buildWorkspaceToolBlock(c, row, tool, current)
		return true
	}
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
	author := target.EngineID
	switch author {
	case "alva":
		author = "Alva"
	case "codex":
		author = "Codex"
	case "claude":
		author = "Claude"
	case "pi":
		author = "Pi"
	}
	if author == "" {
		author = "Alva"
	}
	model := target.ModelID
	if model == "engine-default" {
		model = ""
	}
	return author, model
}

func (p *NativePage) copyTranscriptMessage(c *ui.Context, binding workspaceTranscriptBinding, id string) {
	if binding != p.transcriptBinding() {
		return
	}
	if block, exists := p.transcriptBlocks[id]; exists && block.Text != "" {
		c.WriteClipboard(block.Text)
		c.Announce("已复制消息")
	}
}

func (p *NativePage) buildWorkspaceTranscriptMessage(c *ui.Context, row view.Message, binding workspaceTranscriptBinding, options *markdown.Options) {
	assistant := row.Role == "Alva"
	ui.Column(c).Label("Message turn " + row.ID).FillWidth().MinWidth(0).Gap(8).Children(func() {
		ui.Column(c).Label("Message content " + row.ID).FillWidth().MinWidth(0).Gap(8).Children(func() {
			p.charts.scope(binding.session, row.ID, row.Text, row.Status == view.Running || row.Status == view.Stopping, func() {
				p.buildWorkspaceTranscriptMarkdown(c, row, options)
			})
			if p.transcriptBlocks[row.ID].Truncated {
				ui.Text(c, "内容较长，这里只显示开头部分；完整内容保存在原始记录中。").Label("Message truncated " + row.ID).
					FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
			}
			if row.Text != "" {
				ui.Row(c).Label("Message content actions " + row.ID).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					workspaceIconAction(c, "message-copy", "Copy message "+row.ID, "copy").Tooltip("复制消息").OnClick(func() {
						p.copyTranscriptMessage(c, binding, row.ID)
					})
					if assistant {
						p.buildWorkspaceReplyActions(c, p.transcriptBlocks[row.ID])
					}
					workspaceIconAction(c, "message-more", "Message actions "+row.ID, "ellipsis").Menu(func(m *ui.Menu) {
						if m.Item("复制消息").Chosen() {
							p.copyTranscriptMessage(c, binding, row.ID)
						}
						author, model := p.transcriptAuthor(row)
						if author != "" {
							m.Item("来源：" + author).Disabled(true)
						}
						if model != "" {
							m.Item("模型：" + model).Disabled(true)
						}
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
	}
	options.Theme = &theme
	defer func() { options.Theme = previous }()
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
	turn := ui.Row(c).Label("User turn " + row.ID).FillWidth().Justify(ui.End)
	hovered := turn.Hovered()
	turn.Children(func() {
		ui.Column(c).Label("User message column " + row.ID).FillWidth().MaxWidth(560).Gap(4).Children(func() {
			if interjected {
				kit.Text(c, "插话", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "interjection-label"}).AlignSelf(ui.End)
			}
			textWidth, _ := c.MeasureText(0, ui.Span{Text: row.Text, Font: c.Theme().Font, Size: c.Theme().FontSize, Weight: 400})
			ui.Column(c).Label("User message "+row.ID).Width(min(textWidth+24, 560)).MaxWidthPercent(100).MinWidth(0).AlignSelf(ui.End).Padding(8, 12).Radius(16).Background(workspacePalette(c).subtle).Children(func() {
				ui.Text(c, row.Text).FontSize(c.Theme().FontSize).FontWeight(400).LineHeight(p.readingLineHeight())
			})
			if !interjected {
				p.buildWorkspaceUserActions(c, block, hovered)
			}
		})
	})
}
