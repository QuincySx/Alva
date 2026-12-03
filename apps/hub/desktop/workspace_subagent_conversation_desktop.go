// INPUT: product.SubagentTranscripts pages (Locate/Tail/Older/Newer) into a product TranscriptWindow, product.ProjectSubagentConversation with the page's pending requests, the shared Message Stream row builders (user bubble, reply Markdown, tool blocks, interaction cards) and the trace view's typed child path
// OUTPUT: The sub-agent view's read-only conversation: one kept window, row set and list (scroll position) per child, scroll-driven older pages, the follow read issued by the page's existing poll, tool jumps into the child's trace and the jump to an inline request
// POS: [L7 Hub UI] Presentation of a child's own records through the same blocks and renderers as the conversation; reads only through the product service and never sends, starts or stops anything
//go:build desktop

package hubdesktop

import (
	"errors"
	"math"

	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

const (
	// subagentConversationsKept bounds the children whose conversation (and
	// scroll position) a session keeps; the least recently shown goes first.
	subagentConversationsKept = 8
	// subagentConversationBytes bounds each kept child window.
	subagentConversationBytes = 4 << 20
)

// workspaceSubagentConversation is one child's conversation: its typed child
// target once located, its window and the rows drawn from it, and its own
// list so returning to it restores where it was left.
type workspaceSubagentConversation struct {
	key     string
	row     product.Subagent
	located bool
	target  product.TraceTarget
	window  *product.TranscriptWindow
	chat    *view.NativeView
	blocks  map[string]product.Block
	tools   map[string]transcriptTool
	// loading is one read in flight (locate+tail, older or newer); epoch
	// names it so a superseded result lands nowhere.
	loading     bool
	epoch       uint64
	problem     string
	unsupported bool
	// follow asks the next poll for newer records: set on entry and while the
	// child runs, so the read after it ends still lands.
	follow bool
	// pageFailed stops scroll paging after an error until the next poll.
	pageFailed bool
	used       uint64
}

// workspaceSubagentFollow is one poll's newer read of the shown child.
type workspaceSubagentFollow struct {
	conversation *workspaceSubagentConversation
	key          string
	epoch, after uint64
	target       product.TraceTarget
}

// subagentConversation is the kept conversation of a panel row of the
// selected session, nil when none is kept.
func (p *NativePage) subagentConversation(key string) *workspaceSubagentConversation {
	if key == "" || p.subagents.session != p.selected {
		return nil
	}
	return p.subagents.conversations[key]
}

func (p *NativePage) subagentBinding(key string) workspaceTranscriptBinding {
	binding := p.transcriptBinding()
	binding.child = key
	return binding
}

// keepSubagentConversation returns the row's conversation, creating it and
// dropping the least recently shown one beyond the bound.
func (p *NativePage) keepSubagentConversation(row product.Subagent) *workspaceSubagentConversation {
	if p.subagents.conversations == nil {
		p.subagents.conversations = map[string]*workspaceSubagentConversation{}
	}
	p.subagents.clock++
	conversation := p.subagents.conversations[row.Key]
	if conversation == nil {
		key := row.Key
		chat := view.NewNativeView(view.NewModel(false))
		chat.RenderMessage = func(c *ui.Context, message view.Message) bool { return p.buildSubagentConversationRow(c, key, message) }
		conversation = &workspaceSubagentConversation{key: key, chat: chat}
		p.subagents.conversations[key] = conversation
		for len(p.subagents.conversations) > subagentConversationsKept {
			oldest := ""
			for k, kept := range p.subagents.conversations {
				if k != key && (oldest == "" || kept.used < p.subagents.conversations[oldest].used) {
					oldest = k
				}
			}
			delete(p.subagents.conversations, oldest)
		}
	}
	conversation.row, conversation.used = row, p.subagents.clock
	return conversation
}

// showSubagentConversationOf shows the row's conversation: a kept one as it
// was (one newer read catches up), a new one from its tail.
func (p *NativePage) showSubagentConversationOf(row product.Subagent) {
	conversation := p.keepSubagentConversation(row)
	conversation.follow, conversation.pageFailed = true, false
	if conversation.window == nil && !conversation.loading && !conversation.unsupported {
		p.loadSubagentConversation(conversation)
		return
	}
	if conversation.window != nil {
		p.projectSubagentConversation(conversation)
	}
}

// showSubagentConversation is the view's 对话 choice.
func (p *NativePage) showSubagentConversation() {
	if !p.subagentViewing() {
		return
	}
	p.subagents.trace = false
	p.trace.active = false
}

// showSubagentTrace is the view's 轨迹 choice: the child's typed trace,
// opened once the conversation located the child.
func (p *NativePage) showSubagentTrace() {
	p.openSubagentTrace(0, false)
}

// openSubagentTrace shows the child's trace, selecting the record at focus
// (and entering the child it started when child is set).
func (p *NativePage) openSubagentTrace(focus uint64, child bool) {
	conversation := p.subagentConversation(p.subagents.view)
	if !p.subagentViewing() || conversation == nil || conversation.unsupported {
		return
	}
	p.subagents.trace = true
	p.trace.active = true
	if !conversation.located {
		// Opened once the conversation has located the child.
		p.trace.window, p.trace.frames, p.trace.problem = nil, nil, "正在定位子会话记录…"
		return
	}
	if !sameTraceTarget(p.trace.target, conversation.target) || len(p.trace.frames) > 0 {
		p.trace.frames = nil
		p.trace.window = nil
	}
	if child && focus != 0 {
		p.trace.childJump = focus
	}
	if focus == 0 && p.trace.window != nil && sameTraceTarget(p.trace.target, conversation.target) {
		return // the trace already shown keeps its position
	}
	p.openTrace(conversation.target, focus, product.TraceHint{})
}

// refreshSubagentConversation follows a panel update: the shown child's
// draft, state and pending requests change its rows, and a child that could
// not be located yet is tried again once its link is known.
func (p *NativePage) refreshSubagentConversation() {
	conversation := p.subagentConversation(p.subagents.view)
	if conversation == nil {
		return
	}
	previous := conversation.row
	conversation.row = p.subagents.row
	if !conversation.located && !conversation.loading && conversation.problem != "" && previous.ChildLink == 0 && conversation.row.ChildLink != 0 {
		p.loadSubagentConversation(conversation)
		return
	}
	if conversation.window != nil {
		p.projectSubagentConversation(conversation)
	}
}

// loadSubagentConversation locates the child (once) and reads its tail.
func (p *NativePage) loadSubagentConversation(conversation *workspaceSubagentConversation) {
	if p.Service.SubagentTranscripts == nil {
		conversation.problem = "子会话读取服务不可用。"
		return
	}
	conversation.loading, conversation.problem = true, ""
	conversation.epoch++
	epoch, key, row := conversation.epoch, conversation.key, conversation.row
	parent := product.TraceTarget{SessionID: p.selected, BranchID: p.subagentBranch(row)}
	located, target := conversation.located, conversation.target
	near := uint64(0)
	if block, ok := p.transcriptBlocks[row.BlockID]; ok && block.Ref != nil {
		near = block.Ref.Sequence
	}
	go func() {
		var err error
		if !located {
			target, err = p.Service.SubagentTranscripts.Locate(p.ctx, parent, row, near)
		}
		var chunk product.TranscriptChunk
		if err == nil {
			chunk, err = p.Service.SubagentTranscripts.Tail(p.ctx, target)
		}
		p.dispatch(func() {
			if p.subagentConversation(key) != conversation || conversation.epoch != epoch {
				return
			}
			conversation.loading = false
			switch {
			case errors.Is(err, product.ErrSubagentTranscriptUnsupported):
				conversation.unsupported = true
				if p.subagents.view == key {
					p.subagents.trace, p.trace.active = false, false
				}
				return
			case err != nil:
				conversation.problem = "子会话记录读取失败：" + err.Error()
				return
			}
			conversation.located, conversation.target = true, target
			conversation.window = product.NewTranscriptWindow(subagentConversationBytes)
			conversation.window.Reset(chunk)
			conversation.window.Trim(true)
			p.projectSubagentConversation(conversation)
			conversation.chat.ScrollToEnd()
			if p.subagents.view == key && p.subagents.trace && !located {
				p.openSubagentTrace(0, false) // 轨迹 was chosen before the child was located
			}
		})
	}()
}

// subagentConversationOlder prepends the child's earlier records.
func (p *NativePage) subagentConversationOlder(conversation *workspaceSubagentConversation) {
	w := conversation.window
	if w == nil || conversation.loading || !w.MoreBefore() || w.First() == 0 {
		return
	}
	conversation.loading = true
	conversation.epoch++
	epoch, key, target, before := conversation.epoch, conversation.key, conversation.target, w.First()
	go func() {
		chunk, err := p.Service.SubagentTranscripts.Older(p.ctx, target, before)
		p.dispatch(func() {
			if p.subagentConversation(key) != conversation || conversation.epoch != epoch {
				return
			}
			conversation.loading = false
			if err != nil {
				conversation.problem, conversation.pageFailed = "更早的子会话记录读取失败："+err.Error(), true
				return
			}
			conversation.window.ApplyOlder(chunk)
			conversation.window.Trim(conversation.chat.AtEnd())
			p.projectSubagentConversation(conversation)
		})
	}()
}

// subagentFollow claims the shown child's newer read for this poll: on entry
// and while the child runs, never for a window whose newest end was trimmed.
func (p *NativePage) subagentFollow() (workspaceSubagentFollow, bool) {
	if !p.subagentViewing() || p.Service.SubagentTranscripts == nil {
		return workspaceSubagentFollow{}, false
	}
	conversation := p.subagentConversation(p.subagents.view)
	if conversation == nil {
		return workspaceSubagentFollow{}, false
	}
	conversation.pageFailed = false // a new tick allows one more scroll page
	row := p.subagents.row
	running := row.Live && (row.State == product.SubagentRunning || row.State == product.SubagentWaiting)
	if conversation.window == nil || conversation.loading || !conversation.located || conversation.window.MoreAfter() || !running && !conversation.follow {
		return workspaceSubagentFollow{}, false
	}
	conversation.loading = true
	conversation.epoch++
	return workspaceSubagentFollow{conversation: conversation, key: conversation.key, epoch: conversation.epoch, after: conversation.window.Last(), target: conversation.target}, true
}

// acceptSubagentNewer applies a poll's newer records; it always ends that
// read, and keeps following only while the child runs.
func (p *NativePage) acceptSubagentNewer(follow workspaceSubagentFollow, chunk product.TranscriptChunk, err error) {
	conversation := follow.conversation
	if p.subagentConversation(follow.key) != conversation || conversation.epoch != follow.epoch {
		return
	}
	conversation.loading = false
	if err != nil {
		conversation.problem = "子会话记录读取失败：" + err.Error()
		return
	}
	conversation.problem = ""
	row := conversation.row
	conversation.follow = row.Live && (row.State == product.SubagentRunning || row.State == product.SubagentWaiting)
	conversation.window.ApplyNewer(chunk)
	conversation.window.Trim(conversation.chat.AtEnd())
	p.projectSubagentConversation(conversation)
}

// projectSubagentConversation draws the window's blocks, completed with the
// child's draft, end and inline requests, as rows of the shared renderers.
func (p *NativePage) projectSubagentConversation(conversation *workspaceSubagentConversation) {
	if conversation.window == nil {
		return
	}
	blocks, _ := product.ProjectSubagentConversation(conversation.window.Blocks(), conversation.row, p.pendingInteractions())
	rows := make([]view.Message, 0, len(blocks))
	conversation.blocks = make(map[string]product.Block, len(blocks))
	conversation.tools = map[string]transcriptTool{}
	for _, block := range blocks {
		switch block.Kind {
		case product.BlockKindReasoning, product.BlockKindActivity, product.BlockKindTimeline:
			continue
		case product.BlockKindTool:
			conversation.tools[block.ID] = transcriptToolOf(block)
		}
		text, shown := workspaceConversationText(block)
		if !shown {
			continue
		}
		block.Text = text
		rows = append(rows, transcriptRow(block))
		conversation.blocks[block.ID] = block
	}
	conversation.chat.Model.Messages = rows
	p.refreshToolBlocksOf(p.subagentBinding(conversation.key))
}

// followSubagentConversationScroll loads earlier records near the top and
// reloads the tail at the bottom of a window whose newest end was trimmed.
func (p *NativePage) followSubagentConversationScroll(conversation *workspaceSubagentConversation) {
	w := conversation.window
	if w == nil || conversation.loading || conversation.pageFailed {
		return
	}
	first, last := conversation.chat.VisibleRows()
	if last < first {
		return
	}
	if first < 5 && w.MoreBefore() {
		p.subagentConversationOlder(conversation)
		return
	}
	if w.MoreAfter() && last >= len(conversation.chat.Model.Messages)-5 {
		p.loadSubagentConversation(conversation)
	}
}

// buildSubagentConversation is the view's 对话: the child's rows in its own
// list, the same reading column as the conversation.
func (p *NativePage) buildSubagentConversation(c *ui.Context, conversation *workspaceSubagentConversation) {
	if conversation == nil {
		return
	}
	p.syncToolBlocks()
	p.followSubagentConversationScroll(conversation)
	chat := conversation.chat
	_, _, chat.MessageGap = p.readingPreferences().ReadingMetrics()
	chat.MessageMaxWidth, chat.AlignMessagesStart = p.workspaceConversationWidth(), false
	if chat.MessageMaxWidth == 0 {
		chat.MessageMaxWidth = math.MaxFloat32
	}
	t := c.Theme()
	ui.Column(c.Key("subagent-conversation")).Label("Sub-agent conversation").Grow(1).MinHeight(0).FillWidth().Padding(16, 0, 0, 0).Gap(8).Children(func() {
		if conversation.problem != "" {
			ui.Row(c).Label("Sub-agent conversation problem").FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, conversation.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Danger).MinWidth(0).Shrink(1)
				workspaceControlButton(c, "subagent-conversation-retry", "重新读取", "secondary", conversation.loading).Shrink(0).OnClick(func() {
					conversation.pageFailed = false
					if conversation.window == nil {
						p.loadSubagentConversation(conversation)
					} else {
						conversation.follow = true
					}
				})
			})
		}
		switch {
		case conversation.window == nil && conversation.problem == "":
			kit.Text(c, "正在读取子会话记录…", kit.TextProps{Tone: kit.ToneSecondary, Key: "subagent-conversation-loading"})
		case conversation.window != nil && len(chat.Model.Messages) == 0:
			kit.Text(c, "子智能体还没有记录。", kit.TextProps{Tone: kit.ToneSecondary, Key: "subagent-conversation-empty"})
		}
		chat.BuildMessages(c)
	})
}

// buildSubagentConversationRow draws one row with the conversation's own
// builders; the child's task is the user message.
func (p *NativePage) buildSubagentConversationRow(c *ui.Context, key string, row view.Message) bool {
	conversation := p.subagentConversation(key)
	if conversation == nil {
		return true
	}
	binding := p.subagentBinding(key)
	block, shown := conversation.blocks[row.ID]
	if shown && p.renderPluginRow(c, block, row, binding) {
		return true
	}
	switch {
	case shown && block.Kind == product.BlockKindUser:
		p.buildWorkspaceUserBubble(c, row, "任务", nil)
	case shown && block.Kind == product.BlockKindInteraction:
		p.buildWorkspaceInteractionCard(c, row, block)
	case shown && block.Usage != nil:
		buildWorkspaceUsageLine(c, row.ID, *block.Usage)
	case shown && block.Kind == product.BlockKindTool:
		p.buildWorkspaceToolBlock(c, row, conversation.tools[row.ID], binding)
	default:
		p.buildWorkspaceTranscriptMessage(c, row, binding, p.transcriptMarkdown)
	}
	return true
}

// jumpSubagentTool is a child tool block's 在轨迹中查看 / 进入子会话: the
// view switches to 轨迹 at the block's record.
func (p *NativePage) jumpSubagentTool(binding workspaceTranscriptBinding, rowID string, tool transcriptTool, child bool) {
	conversation := p.subagentConversation(binding.child)
	if current, ok := p.bindingTool(binding, rowID); !p.transcriptBindingCurrent(binding) || conversation == nil || binding.child != p.subagents.view || !ok || current != tool {
		return
	}
	focus := uint64(0)
	if tool.hasRef {
		focus = tool.reference.Sequence
	}
	p.openSubagentTrace(focus, child)
}

// revealSubagentRequest scrolls the shown conversation to its first waiting
// card; false when the view shows no such card.
func (p *NativePage) revealSubagentRequest() bool {
	conversation := p.subagentConversation(p.subagents.view)
	if conversation == nil || p.subagents.trace {
		return false
	}
	for i, row := range conversation.chat.Model.Messages {
		if block := conversation.blocks[row.ID]; block.Kind == product.BlockKindInteraction && block.Status == product.BlockStatusWaiting {
			conversation.chat.ScrollToRow(i)
			return true
		}
	}
	return false
}
