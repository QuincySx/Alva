//go:build desktop

package hubdesktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/extension/translate"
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

func stripCompanionProfileHeader(text string) string {
	const prefix = "[Explicit companion Profile: "
	if !strings.HasPrefix(text, prefix) {
		return text
	}
	const endTag = "\n[/Explicit companion Profile]\n\n"
	if _, rest, ok := strings.Cut(text, endTag); ok && strings.TrimSpace(rest) != "" {
		return rest
	}
	// Legacy stored messages without the explicit closing tag: strip profile
	// block and any trailing confirmed-experience injection paragraph.
	_, rest, ok := strings.Cut(text, "\n\n")
	if !ok || strings.TrimSpace(rest) == "" {
		return text
	}
	for strings.HasPrefix(rest, "[Confirmed personal experience and work summaries") {
		_, next, found := strings.Cut(rest, "\n\n")
		if !found || strings.TrimSpace(next) == "" {
			break
		}
		rest = next
	}
	return rest
}

// workspaceConversationText is what the conversation shows for a block, or
// false when it shows nothing. Product timeline records are internal (the
// handoff index delivered to an engine, route audit, fallback bookkeeping):
// only the few a person can act on become a short Chinese notice. A
// settlement's own text is product bookkeeping too, so it becomes a line by
// outcome, and a Stop's settlement is left to the stopped notice under the
// reply. The original records stay in history, the trace and the handoff pane.
func workspaceConversationText(block product.Block) (string, bool) {
	if block.Kind == product.BlockKindUser {
		return stripCompanionProfileHeader(block.Text), true
	}
	// The local fixture echoes the entire prepared prompt as its reply.
	// Limit redaction to that exact envelope. Live replies remain intact.
	if block.Kind == product.BlockKindReply {
		const demo = "[Local demo, not a live model] Tool result: "
		if body, ok := strings.CutPrefix(block.Text, demo); ok {
			return demo + stripCompanionProfileHeader(body), true
		}
	}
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
	p.transcriptRows, p.transcriptBlocks, p.transcriptTools, p.transcriptSkipped, p.rawMarkdownRows = nil, nil, nil, nil, nil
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
		p.transcriptBlocks[block.ID] = block
		if block.Usage != nil {
			// Usage telemetry lives inside the turn's ⋯ menu rather than as a standalone stream row.
			continue
		}
		rows = append(rows, transcriptRow(block))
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
	first, last := p.chat.VisibleRows()
	atTop := last < first || first == 0
	ui.Column(c).Label("Conversation transcript").Grow(1).MinHeight(0).FillWidth().Padding(4, 0, 0, 0).
		HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputScroll && ev.DY < 0 && atTop && p.transcript.MoreBefore() && p.workspacePartialProcessHead() && !p.polling && !p.busy {
				p.older()
			}
			return false
		}).Children(func() {
		p.buildWorkspaceForkBanner(c)
		if atTop && p.transcript.MoreBefore() && p.workspacePartialProcessHead() {
			ui.Row(c.Key("earlier-process-row")).FillWidth().Justify(ui.Center).Padding(0, 0, 4, 0).Children(func() {
				if p.polling {
					ui.Text(c, "正在加载更早记录…").Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
				} else {
					kit.Button(c, "加载更早记录", kit.ButtonProps{
						Key:      "earlier-process",
						Kind:     kit.Ghost,
						Disabled: p.busy,
						OnClick: func() {
							if !p.polling && !p.busy {
								p.older()
							}
						},
					}).Label("Load earlier process history")
				}
			})
		}
		ui.Column(c.Key("transcript-stage")).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Bind(&p.turnScrubber.stage).Children(func() {
			p.chat.BuildMessagesInGutter(c, theme.Space6)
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
// width from preferences (820 balanced single-pane / 760 split default, 760
// legacy narrow, 960 wide, or 0 for full width).
func (p *NativePage) workspaceConversationWidth() float32 {
	width := p.displayPreferences(false).ReadingMaxWidth()
	if width == 820 && p.workspaceResourcesVisible() {
		return 760
	}
	return width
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

func (p *NativePage) isAssistantTurnStart(rowID string) bool {
	if p.process.rowGroups[rowID] != "" {
		return false
	}
	for i, m := range p.model.Messages {
		if m.ID != rowID {
			continue
		}
		if i == 0 {
			return true
		}
		prev := p.model.Messages[i-1]
		return prev.Role == "You"
	}
	return false
}

func (p *NativePage) assistantTurnAnchorLabel(row view.Message) string {
	var author string
	if row.Role == "Work trace" {
		if g := p.process.groups[row.ID]; g != nil && len(g.entries) > 0 {
			author, _ = p.transcriptAuthor(view.Message{ID: g.entries[0]})
		}
	} else {
		author, _ = p.transcriptAuthor(row)
	}
	if author == "" || author == "Alva" {
		return ""
	}
	return author
}

func (p *NativePage) buildAssistantTurnAnchor(c *ui.Context, row view.Message) {
	author := p.assistantTurnAnchorLabel(row)
	if author == "" {
		return
	}
	ui.Row(c.Key("assistant-turn-anchor")).Label("Assistant turn header "+row.ID).AlignItems(ui.Center).Margin(0, 0, 2, 0).Children(func() {
		ui.Text(c, author).FontSize(11.5).FontWeight(500).LineHeight(1.3).TextColor(c.Theme().TextMuted).SingleLine()
	})
}

func (p *NativePage) buildWorkspaceTranscriptRow(c *ui.Context, row view.Message, options *markdown.Options) {
	current := p.transcriptBinding()
	if b, ok := p.bindingBlock(current, row.ID); ok {
		if p.renderPluginRow(c, b, row, current) {
			return
		}
	}
	if row.Role == "Work trace" {
		if p.isAssistantTurnStart(row.ID) {
			p.buildAssistantTurnAnchor(c, row)
		}
		p.buildWorkspaceProcess(c, row.ID)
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
		case block.Kind == product.BlockKindTimeline:
			// Render timeline markers (e.g. "已从等待点继续。") as quiet compact
			// event lines instead of full assistant message blocks with copy/more bars.
			t := c.Theme()
			ui.Row(c.Key("timeline-"+row.ID)).Label("Timeline "+row.ID).FillWidth().Padding(2, 4).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon("clock")).Size(12, 12).TextColor(t.TextMuted).Shrink(0)
				ui.Text(c, block.Text).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).Wrap().MinWidth(0).Grow(1)
			})
			return
		case block.Context != nil:
			p.buildWorkspaceContextStatus(c, row.ID, block)
			return
		}
	}
	tool, exists := p.transcriptTools[row.ID]
	if !exists {
		if row.Role == "Alva" && p.isAssistantTurnStart(row.ID) {
			p.buildAssistantTurnAnchor(c, row)
		}
		p.buildWorkspaceTranscriptMessage(c, row, current, options)
		return
	}
	if p.isAssistantTurnStart(row.ID) {
		p.buildAssistantTurnAnchor(c, row)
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

const workspaceMessageCopiedFor = 1500 * time.Millisecond

func (p *NativePage) markMessageCopied(c *ui.Context, id string) {
	p.thread.copiedID, p.thread.copiedAt = id, c.Now()
	c.After(workspaceMessageCopiedFor)
}

func (p *NativePage) isMessageCopied(c *ui.Context, id string) bool {
	if p.thread.copiedID != id {
		return false
	}
	if left := workspaceMessageCopiedFor - c.Now().Sub(p.thread.copiedAt); left > 0 {
		c.After(left)
		return true
	}
	p.thread.copiedID = ""
	return false
}

func workspaceMessageIconButton(c *ui.Context, key, label, iconName, tip string) ui.Element {
	t := c.Theme()
	button := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(tip).Size(24, 24).
		Padding(0).Radius(6).AlignItems(ui.Center).Justify(ui.Center).TextColor(t.TextMuted)
	if button.Pressed() {
		button.Background(workspaceToolbarPressFill(c)).TextColor(t.Text)
	} else if button.Hovered() || button.FocusVisible() {
		button.Background(workspaceToolbarHoverFill(c)).TextColor(t.Text)
	}
	button.Children(func() { ui.Icon(c, workspaceIcon(iconName)).Size(14, 14) })
	return button
}

func (p *NativePage) copyTranscriptMessage(c *ui.Context, binding workspaceTranscriptBinding, id string) {
	if !p.transcriptBindingCurrent(binding) {
		return
	}
	if block, exists := p.bindingBlock(binding, id); exists && block.Text != "" {
		c.WriteClipboard(block.Text)
		c.Announce("已复制消息")
		p.markMessageCopied(c, id)
	}
}

func (p *NativePage) copyTranscriptText(c *ui.Context, binding workspaceTranscriptBinding, id, text, notice string) {
	if !p.transcriptBindingCurrent(binding) || text == "" {
		return
	}
	c.WriteClipboard(text)
	c.Announce(notice)
	p.markMessageCopied(c, id)
}

// stripMarkdownToPlainText removes common Markdown syntax so copied text pastes
// cleanly into chat apps, email, or plain documents.
func stripMarkdownToPlainText(src string) string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	fenceChar := byte(0)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inFence && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			inFence = true
			fenceChar = trimmed[0]
			continue
		}
		if inFence {
			if len(trimmed) >= 3 && trimmed[0] == fenceChar && strings.Trim(trimmed, string(fenceChar)) == "" {
				inFence = false
				continue
			}
			out = append(out, line)
			continue
		}
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			continue
		}
		clean := line
		// Strip leading blockquote markers and ATX heading prefixes.
		for {
			s := strings.TrimLeft(clean, " \t")
			if strings.HasPrefix(s, "> ") {
				clean = s[2:]
			} else if strings.HasPrefix(s, ">") {
				clean = s[1:]
			} else {
				break
			}
		}
		s := strings.TrimLeft(clean, " \t")
		if strings.HasPrefix(s, "#") {
			i := 0
			for i < len(s) && s[i] == '#' {
				i++
			}
			if i <= 6 && i < len(s) && s[i] == ' ' {
				clean = strings.TrimSpace(s[i+1:])
			}
		}
		clean = stripInlineMarkdown(clean)
		out = append(out, clean)
	}
	res := strings.Join(out, "\n")
	for strings.Contains(res, "\n\n\n") {
		res = strings.ReplaceAll(res, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(res)
}

func stripInlineMarkdown(s string) string {
	// Replace Markdown links/images [label](url) -> label.
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '!' && i+1 < len(s) && s[i+1] == '[' {
			i++
		}
		if s[i] == '[' {
			if closeBracket := strings.IndexByte(s[i+1:], ']'); closeBracket >= 0 {
				after := i + 1 + closeBracket + 1
				if after < len(s) && s[after] == '(' {
					if closeParen := strings.IndexByte(s[after+1:], ')'); closeParen >= 0 {
						b.WriteString(s[i+1 : i+1+closeBracket])
						i = after + 1 + closeParen + 1
						continue
					}
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	s = b.String()
	for _, tok := range []string{"**", "__", "~~", "`"} {
		s = strings.ReplaceAll(s, tok, "")
	}
	return s
}

func extractMarkdownCodeBlocks(src string) []string {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var blocks []string
	inFence := false
	fenceChar := byte(0)
	var cur []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inFence && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			inFence = true
			fenceChar = trimmed[0]
			cur = cur[:0]
			continue
		}
		if inFence {
			if len(trimmed) >= 3 && trimmed[0] == fenceChar && strings.Trim(trimmed, string(fenceChar)) == "" {
				inFence = false
				if content := strings.Join(cur, "\n"); strings.TrimSpace(content) != "" {
					blocks = append(blocks, content)
				}
				continue
			}
			cur = append(cur, line)
		}
	}
	return blocks
}

func formatTurnQA(prompt, reply string) string {
	quoted := "> " + strings.ReplaceAll(strings.TrimSpace(prompt), "\n", "\n> ")
	return quoted + "\n\n" + strings.TrimSpace(reply)
}

func (p *NativePage) transcriptUsageFor(block product.Block) (engine.Usage, bool) {
	if block.AttemptID == "" && block.TurnID == "" {
		return engine.Usage{}, false
	}
	var fallback *engine.Usage
	for _, candidate := range p.transcriptBlocks {
		if candidate.Usage == nil {
			continue
		}
		if block.AttemptID != "" && candidate.AttemptID == block.AttemptID {
			return *candidate.Usage, true
		}
		if block.TurnID != "" && candidate.TurnID == block.TurnID {
			u := *candidate.Usage
			fallback = &u
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return engine.Usage{}, false
}

func (p *NativePage) transcriptPulseLabel(block product.Block) string {
	d, hasDur := p.transcriptDurationFor(block)
	usage, hasUsage := p.transcriptUsageFor(block)
	var parts []string
	if hasDur && d >= 100*time.Millisecond {
		if d < time.Minute {
			if d < 10*time.Second {
				parts = append(parts, fmt.Sprintf("%.1f 秒", d.Seconds()))
			} else {
				parts = append(parts, fmt.Sprintf("%d 秒", int(d.Round(time.Second)/time.Second)))
			}
		} else {
			mins := int(d / time.Minute)
			secs := int((d % time.Minute) / time.Second)
			parts = append(parts, fmt.Sprintf("%d 分 %d 秒", mins, secs))
		}
	}
	if hasUsage && usage.OutputTokens > 0 && hasDur && d.Seconds() >= 0.2 {
		tps := float64(usage.OutputTokens) / d.Seconds()
		parts = append(parts, fmt.Sprintf("%.1f tok/s", tps))
	}
	return strings.Join(parts, " · ")
}

func (p *NativePage) transcriptDurationFor(block product.Block) (time.Duration, bool) {
	if d, ok := block.AttemptSpan.Duration(); ok {
		return d, true
	}
	if d, ok := block.Span.Duration(); ok {
		return d, true
	}
	for _, candidate := range p.transcriptBlocks {
		if block.AttemptID != "" && candidate.AttemptID == block.AttemptID {
			if d, ok := candidate.AttemptSpan.Duration(); ok {
				return d, true
			}
		}
	}
	return 0, false
}

func menuUsageText(usage engine.Usage) string {
	text := "输入 " + formatTokens(usage.InputTokens) + " · 输出 " + formatTokens(usage.OutputTokens)
	if usage.CachedInputTokens != nil && usage.InputTokens > 0 {
		pct := (*usage.CachedInputTokens*100 + usage.InputTokens/2) / usage.InputTokens
		text += fmt.Sprintf("（缓存 %d%%）", pct)
	}
	return text
}

func (p *NativePage) buildWorkspaceTranscriptMessage(c *ui.Context, row view.Message, binding workspaceTranscriptBinding, options *markdown.Options) {
	// A sub-agent's conversation is read-only: no regenerate, versions or source menu.
	own := binding.child == ""
	assistant := row.Role == "Alva" && own
	block, _ := p.bindingBlock(binding, row.ID)
	commentary := own && block.Kind == product.BlockKindReply && block.Phase == engine.MessageCommentary
	turn := ui.Column(c).Label("Message turn " + row.ID).FillWidth().MinWidth(0).Gap(8)
	turn.Children(func() {
		ui.Column(c).Label("Message content " + row.ID).FillWidth().MinWidth(0).Gap(4).Children(func() {
			streaming := row.Status == view.Running || row.Status == view.Stopping
			rawKey := binding.session + "\x00" + binding.branch + "\x00" + binding.child + "\x00" + row.ID
			rawShown := assistant && !commentary && p.rawMarkdownRows[rawKey]
			var translatedText, translateErr string
			var translating, needsENToZH, showingTranslation bool
			if assistant && !commentary && !streaming && row.Text != "" {
				needsENToZH = translate.NeedsTranslation(row.Text, translate.DirENToZH)
				if needsENToZH {
					trigger := p.translateEnabledForTarget(p.workspaceComposerTarget()) || p.translate.rowManualOn[rawKey]
					translatedText, translating, translateErr = p.lookupOrRequestOutputTranslation(rawKey, row.Text, trigger)
					showingTranslation = translatedText != "" && !p.translate.rowShowOriginal[rawKey]
				}
			}
			displayRow := row
			if showingTranslation {
				displayRow.Text = translatedText
			}
			scope := documentScope(MiddleSurfaceTranscript, binding, row.ID, displayRow.Text, streaming)
			body := func() {
				if rawShown {
					t := c.Theme()
					ui.Column(c.Key("raw-markdown-"+row.ID)).Label("Raw markdown "+row.ID).FillWidth().MinWidth(0).
						Padding(10, 12).Radius(theme.RadiusCtrl).Background(workspacePalette(c).subtle).Children(func() {
						ui.Text(c, displayRow.Text).Font(workspaceCodeFont).FontSize(13).LineHeight(1.5).TextColor(t.Text).Wrap().Selectable().FillWidth()
					})
					return
				}
				p.withMiddleScope(scope, func() { p.buildWorkspaceTranscriptMarkdown(c, displayRow, options, commentary) })
			}
			if commentary && row.Text != "" {
				// Keep the hover action beside the commentary, without another toolbar.
				ui.Row(c).FillWidth().MinWidth(0).Gap(4).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Children(body)
					more := workspaceMessageIconButton(c, "note-more", "Message actions "+row.ID, "ellipsis", "更多操作").
						Menu(func(m *ui.Menu) {
							p.messageTraceMenu(m, binding, block)
							if m.Item("复制纯文本").ID(fmt.Sprintf("note-plain:%q:%q:%d:%q", binding.session, binding.branch, binding.generation, row.ID)).Chosen() {
								p.copyTranscriptText(c, binding, row.ID, stripMarkdownToPlainText(block.Text), "已复制纯文本")
							}
						})
					if !turn.Hovered() && !turn.FocusWithin() {
						more.Opacity(0)
					}
				})
			} else {
				body()
			}
			if block.Truncated {
				ui.Text(c, "内容较长，这里只显示开头部分；完整内容保存在原始记录中。").Label("Message truncated " + row.ID).
					FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
			}
			if row.Text != "" && !commentary {
				pulse := ""
				if assistant && row.Status != view.Running && row.Status != view.Stopping {
					pulse = p.transcriptPulseLabel(block)
				}
				hideActions := assistant && !rawShown && !showingTranslation && !translating && translateErr == "" && !turn.Hovered() && !turn.FocusWithin()
				ui.Row(c).Label("Message footer " + row.ID).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					if pulse != "" {
						ui.Text(c, pulse).FontSize(11).TextColor(c.Theme().TextMuted.Alpha(.72)).SingleLine().Shrink(0)
					}
					actionsRow := ui.Row(c).Label("Message content actions " + row.ID).Grow(1).Gap(2).AlignItems(ui.Center)
					if hideActions {
						actionsRow.Opacity(0)
					}
					actionsRow.Children(func() {
						copied := p.isMessageCopied(c, row.ID)
						copyIcon, copyTip := "copy", "复制 Markdown"
						if copied {
							copyIcon, copyTip = "check", "已复制"
						}
						copyBtn := workspaceMessageIconButton(c, "message-copy", "Copy message "+row.ID, copyIcon, copyTip).OnClick(func() {
							p.copyTranscriptMessage(c, binding, row.ID)
						})
						if copied {
							copyBtn.TextColor(c.Theme().Success)
						}
						if assistant {
							rawTip := "查看原文"
							if rawShown {
								rawTip = "查看渲染"
							}
							rawBtn := workspaceMessageIconButton(c, "message-raw", "Toggle raw markdown "+row.ID, "code-xml", rawTip).OnClick(func() {
								if p.rawMarkdownRows == nil {
									p.rawMarkdownRows = make(map[string]bool)
								}
								p.rawMarkdownRows[rawKey] = !p.rawMarkdownRows[rawKey]
							})
							if rawShown {
								rawBtn.TextColor(c.Theme().Accent)
							}
							if translating {
								kit.Text(c, "翻译中…", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "msg-tr-busy-" + row.ID}).Padding(0, 4)
							} else if translatedText != "" {
								trTip := "查看中文译文"
								if showingTranslation {
									trTip = "查看英文原文"
								}
								trBtn := workspaceMessageIconButton(c, "message-translate", "Toggle translation "+row.ID, "globe", trTip).OnClick(func() {
									if p.translate.rowShowOriginal == nil {
										p.translate.rowShowOriginal = map[string]bool{}
									}
									p.translate.rowShowOriginal[rawKey] = showingTranslation
								})
								if showingTranslation {
									trBtn.TextColor(c.Theme().Accent)
								}
							} else if needsENToZH {
								trTip := "翻译为中文"
								if translateErr != "" {
									trTip = "翻译失败，点击重试：" + translateErr
								}
								trBtn := workspaceMessageIconButton(c, "message-translate", "Translate message "+row.ID, "globe", trTip).OnClick(func() {
									if p.translate.rowManualOn == nil {
										p.translate.rowManualOn = map[string]bool{}
									}
									if p.translate.rowShowOriginal != nil {
										delete(p.translate.rowShowOriginal, rawKey)
									}
									delete(p.translate.rowErrors, rawKey)
									p.translate.rowManualOn[rawKey] = true
									p.lookupOrRequestOutputTranslation(rawKey, row.Text, true)
								})
								if translateErr != "" {
									trBtn.TextColor(c.Theme().Danger)
								}
							}
							p.buildWorkspaceReplyActions(c, block)
						} else if own && block.Kind == product.BlockKindStatus && block.Name == "error" {
							p.buildWorkspaceFailureActions(c, binding, block)
						}
						workspaceMessageIconButton(c, "message-more", "Message actions "+row.ID, "ellipsis", "更多操作").Menu(func(m *ui.Menu) {
							p.messageTraceMenu(m, binding, block)
							prefix := fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%s\x00", binding.session, binding.branch, binding.generation, binding.child, row.ID)
							if m.Item("复制纯文本").ID(prefix + "plain").Chosen() {
								p.copyTranscriptText(c, binding, row.ID, stripMarkdownToPlainText(block.Text), "已复制纯文本")
							}
							if own && block.TurnID != "" {
								if user, ok := p.workspaceUserBlockOf(block.TurnID); ok && user.Text != "" {
									if m.Item("复制本轮问答").ID(prefix + "qa").Chosen() {
										p.copyTranscriptText(c, binding, row.ID, formatTurnQA(user.Text, block.Text), "已复制本轮问答")
									}
								}
							}
							if codeBlocks := extractMarkdownCodeBlocks(block.Text); len(codeBlocks) > 0 {
								codeLabel := "复制全部代码块"
								if len(codeBlocks) == 1 {
									codeLabel = "复制代码块"
								}
								if m.Item(codeLabel).ID(prefix + "code").Chosen() {
									p.copyTranscriptText(c, binding, row.ID, strings.Join(codeBlocks, "\n\n"), "已复制代码块")
								}
							}
							if !own {
								return
							}
							hasTurnAction := block.TurnID != ""
							if hasTurnAction {
								m.Separator()
								forkReason := p.workspaceVersionReason(block)
								if m.Item("从此处分叉新会话").ID(prefix + "fork").Disabled(forkReason != "").Chosen() {
									p.forkFromTurn(block.TurnID)
								}
							}
							p.html.replyMenu(c, m, binding, row.ID)
							author, model := p.transcriptAuthor(row)
							usage, hasUsage := p.transcriptUsageFor(block)
							dur, hasDur := p.transcriptDurationFor(block)
							modelLine := ""
							switch {
							case model != "" && author != "":
								modelLine = "模型：" + model + " · " + author
							case model != "":
								modelLine = "模型：" + model
							case author != "":
								modelLine = "来源：" + author
							}
							if modelLine != "" || hasUsage || hasDur {
								m.Separator()
								if modelLine != "" {
									m.Item(modelLine).Disabled(true)
								}
								if hasUsage {
									m.Item(menuUsageText(usage)).Disabled(true)
								}
								if hasDur {
									m.Item("耗时：" + workspaceCallDuration(dur)).Disabled(true)
								}
							}
						})
					})
				})
			}
		})
	})
}

func (p *NativePage) buildWorkspaceTranscriptMarkdown(c *ui.Context, row view.Message, options *markdown.Options, commentary bool) {
	if options == nil {
		options = &markdown.Options{}
	}
	previous := options.Theme
	mdTheme := markdown.Theme{}
	if previous != nil {
		mdTheme = *previous
	}
	mdTheme.Font, mdTheme.FontSize = c.Theme().Font, c.Theme().FontSize
	lineHeight, paragraphGap, _ := p.readingPreferences().ReadingMetrics()
	ink := c.Theme()
	mdTheme.Text = ink.Text.Mix(ink.Surface, .12)
	mdTheme.Strong = ink.Text
	mdTheme.StrongWeight = 500
	mdTheme.Code = ink.Text
	mdTheme.CodeBackground = ink.Text.Alpha(.085)
	mdTheme.LineHeight = lineHeight
	mdTheme.BlockSpacing = paragraphGap / mdTheme.FontSize
	mdTheme.ItemSpacing = mdTheme.BlockSpacing * .65
	mdTheme.ListIndent = 1.65
	mdTheme.Muted = c.Theme().TextMuted
	mdTheme.TableCellPadding = [2]float32{.9, .58}
	mdTheme.TableHeader = workspacePalette(c).subtle
	mdTheme.TableBorder = c.Theme().Border.Alpha(.7)
	for i, ratio := range [...]float32{1.35, 1.21, 1.08, 1.02, 1, 1} {
		mdTheme.Headings[i] = markdown.HeadingStyle{Size: ratio, Weight: 600, Color: ink.Text, Top: 1.32, Bottom: .54}
	}
	if row.Status == view.Failed {
		mdTheme.Text = c.Theme().Danger
	} else if commentary {
		mdTheme.Text = c.Theme().TextMuted
	}
	priorBlock := options.CodeBlock
	p.styleMarkdownCode(c, &mdTheme, options)
	options.Theme = &mdTheme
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
	if child == nil || !child.located || p.subagents.view != binding.child ||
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
	for _, b := range p.detail.Branches {
		if b.ID == branch && slices.Contains(hub.LocalEngineVendors, b.Target.EngineID) {
			p.revealTrace(target, block.History, product.TraceHint{Turn: block.Turn, History: block.History}, false)
			return
		}
	}
	if !tool.hasRef || tool.reference.Sequence == 0 {
		p.revealTrace(target, 0, product.TraceHint{}, false)
		return
	}
	p.revealTrace(target, tool.reference.Sequence, product.TraceHint{Turn: block.Turn, History: block.History}, child)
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
		p.buildWorkspaceUserBubble(c, row, "插话", block.Files, p.traceBubbleActions(c, p.transcriptBinding(), block))
		return
	}
	p.buildWorkspaceUserBubble(c, row, "", block.Files, func(visible bool) {
		p.buildWorkspaceUserActions(c, block, visible)
	})
}

// The bubble leads from the right. Its actions share the line when they fit,
// and wrap below a wide bubble without changing geometry on hover or focus.
func (p *NativePage) buildWorkspaceUserBubble(c *ui.Context, row view.Message, caption string, files []product.TranscriptFile, actions func(visible bool)) {
	t := c.Theme()
	bubbleText := t.Text.Mix(t.Surface, .05)
	userKey := "user\x00" + p.selected + "\x00" + row.ID
	enPrompt, hasEN := p.lookupUserEnglishTranslation(row.Text)
	showEN := hasEN && p.translate.rowShowOriginal[userKey]
	displayText := row.Text
	if showEN {
		displayText = enPrompt
	}
	turn := ui.Column(c).Label("User turn " + row.ID).FillWidth().Gap(4).AlignItems(ui.End)
	turn.Children(func() {
		if len(files) > 0 {
			ui.Row(c.Key("sent-files-" + row.ID)).FillWidth().MaxWidth(560).Wrap().Justify(ui.End).Gap(10).Children(func() {
				for i, file := range files {
					tip := file.Name + " · " + formatWorkspaceFileSize(file.Bytes)
					ui.Row(c.Key(fmt.Sprintf("file-%d", i))).Tooltip(tip).MaxWidthPercent(100).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
						kit.Icon(c, workspaceAttachmentIcon(file.Kind), kit.IconProps{Small: true}).Size(14, 14).TextColor(t.TextMuted).Shrink(0)
						ui.Text(c, file.Name).MinWidth(0).Shrink(1).SingleLine().TruncateMiddle().FontSize(workspaceFontCaption).TextColor(navigationSecondary(c))
					})
				}
			})
		}
		if caption != "" || hasEN {
			ui.Row(c.Key("user-meta-" + row.ID)).Gap(6).AlignItems(ui.Center).Children(func() {
				if caption != "" {
					kit.Text(c, caption, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "interjection-label"})
				}
				if hasEN {
					lbl := "已译为英文发送 · 查看英文"
					if showEN {
						lbl = "发给模型的英文 · 查看中文原文"
					}
					btn := ui.ButtonBase(c.Key("user-tr-"+row.ID)).Label("Toggle sent English "+row.ID).
						Padding(1, 6).Radius(6).TextColor(t.TextMuted).OnClick(func() {
						if p.translate.rowShowOriginal == nil {
							p.translate.rowShowOriginal = map[string]bool{}
						}
						p.translate.rowShowOriginal[userKey] = !showEN
					})
					if showEN {
						btn.TextColor(t.Accent)
					} else if btn.Hovered() || btn.FocusVisible() {
						btn.TextColor(t.Text)
					}
					if btn.Pressed() {
						btn.Background(workspaceToolbarPressFill(c))
					} else if btn.Hovered() || btn.FocusVisible() {
						btn.Background(workspaceToolbarHoverFill(c))
					}
					btn.Children(func() {
						ui.Text(c, lbl).FontSize(11.5).LineHeight(1.3).SingleLine()
					})
				}
			})
		}
		ui.Row(c).Label("User message column " + row.ID).FillWidth().Reverse().Wrap().Gap(4).AlignItems(ui.Center).Children(func() {
			textWidth, _ := c.MeasureText(0, ui.Span{Text: displayText, Font: t.Font, Size: t.FontSize, Weight: 400})
			// Give a short second line more of the message when a single line just overflows.
			const inset = 13
			const maxBody = 560 - 2*inset
			if textWidth > maxBody && !strings.ContainsRune(displayText, '\n') {
				textWidth *= .64
			}
			ui.Column(c).Label("User message "+row.ID).Width(min(textWidth, maxBody)+2*inset).MaxWidthPercent(100).MinWidth(0).
				Padding(7, inset).Radius(14).Background(workspacePalette(c).subtle.Mix(t.Text, .034)).Children(func() {
				ui.Text(c, displayText).Selectable().TextColor(bubbleText).FontSize(t.FontSize).FontWeight(400).LineHeight(p.readingLineHeight())
			})
			if actions != nil {
				actions(turn.Hovered() || turn.FocusWithin())
			}
		})
	})
}
