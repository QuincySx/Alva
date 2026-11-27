// INPUT: TurnService.Subagents/StopSubagent observations read on the page's existing poll, product.ProjectSubagents over the window's blocks and pending requests, the sub-agent conversation, the trace view's typed child path, the shared 对话/轨迹 segments and Alva Kit controls
// OUTPUT: The collapsible "N 个智能体" bar above the composer, one row per current-Turn sub-agent with live status/activity/tokens/elapsed/stop/waiting request, and the sub-agent view (status bar with 对话/轨迹, stop and return; the child's read-only conversation by default, its trace on demand, or the note that its engine keeps no records)
// POS: [L7 Hub UI] Observation only: entering, leaving or switching views never stops anything; only the row's own 停止 calls the product's per-child stop, which joins the child
//go:build desktop

package hubdesktop

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

// workspaceSubagentReturn is what the main column showed before a sub-agent
// view: the conversation (trace false) or a trace kept as it was.
type workspaceSubagentReturn struct {
	trace  bool
	frame  workspaceTraceFrame
	frames []workspaceTraceFrame
}

// workspaceSubagentsState is confined to the UI thread like NativePage.
type workspaceSubagentsState struct {
	session string
	// live is the last kept observation (product.LiveSubagents.Next); blocks
	// the window's last projected blocks.
	live     product.LiveSubagents
	blocks   []product.Block
	panel    product.SubagentPanel
	expanded bool
	// stopping holds the rows whose stop is joining; problem the last failure.
	stopping map[string]bool
	problem  string
	// view is the row whose child the main column shows ("" = none); row is
	// its last known value, kept if the row leaves the panel.
	view string
	row  product.Subagent
	from workspaceSubagentReturn
	// trace says the view shows the child's trace instead of its
	// conversation; each entry starts on the conversation.
	trace bool
	// conversations are the children's conversations kept for this session
	// (at most subagentConversationsKept), so a return restores each one's
	// position; clock orders them by last use.
	conversations map[string]*workspaceSubagentConversation
	clock         uint64
}

// resetSubagents forgets the previous session's panel; a sub-agent view that
// replaced the conversation gives the conversation back.
func (p *NativePage) resetSubagents() {
	if p.subagents.view != "" && !p.subagents.from.trace {
		p.trace.active = false
	}
	p.subagents = workspaceSubagentsState{}
}

// acceptSubagents keeps one poll's observation of the selected session.
func (p *NativePage) acceptSubagents(id string, observed product.LiveSubagents, err error) {
	if p.selected != id {
		return
	}
	if p.subagents.session != id {
		p.resetSubagents()
		p.subagents.session = id
	}
	if err != nil {
		p.subagents.problem = "子智能体状态读取失败：" + err.Error()
		return
	}
	if p.subagents.problem != "" && len(p.subagents.stopping) == 0 {
		p.subagents.problem = ""
	}
	p.subagents.live = p.subagents.live.Next(observed)
	p.projectSubagents(nil)
}

// projectSubagents merges the kept observation with the window's blocks
// (nil reuses the last ones) and the pending requests already read.
func (p *NativePage) projectSubagents(blocks []product.Block) {
	if p.selected == "" {
		return
	}
	if p.subagents.session != p.selected {
		p.resetSubagents()
		p.subagents.session = p.selected
	}
	if blocks != nil {
		p.subagents.blocks = blocks
	}
	live := p.subagents.live
	if live.SessionID != p.selected {
		live = product.LiveSubagents{SessionID: p.selected}
	}
	p.subagents.panel = product.ProjectSubagents(p.subagents.blocks, live, p.pendingInteractions())
	if p.subagents.view != "" {
		if row, ok := p.subagents.panel.Find(p.subagents.view); ok {
			p.subagents.row = row
		} else {
			p.subagents.row.Live, p.subagents.row.CanStop, p.subagents.row.Reply = false, false, ""
		}
		p.refreshSubagentConversation()
	}
	for key := range p.subagents.stopping {
		if row, ok := p.subagents.panel.Find(key); !ok || !row.CanStop {
			delete(p.subagents.stopping, key)
		}
	}
}

// subagentPanel is the selected session's panel, empty for another session.
func (p *NativePage) subagentPanel() product.SubagentPanel {
	if p.selected == "" || p.subagents.session != p.selected {
		return product.SubagentPanel{}
	}
	return p.subagents.panel
}

func (p *NativePage) subagentViewing() bool {
	return p.subagents.view != "" && p.subagents.session == p.selected && p.selected != ""
}

// subagentBranch is the branch whose native session started the row.
func (p *NativePage) subagentBranch(row product.Subagent) string {
	for _, branch := range p.detail.Branches {
		if branch.NativeSessionID != "" && branch.NativeSessionID == row.ParentNativeID {
			return branch.ID
		}
	}
	return p.detail.Session.ActiveBranchID
}

// enterSubagent shows one sub-agent in the main column: its conversation
// (kept per child, so a return lands where it was left), which follows new
// records while the child runs; 轨迹 shows its typed child trace instead.
// The previous view is kept for the return; nothing is started or stopped.
func (p *NativePage) enterSubagent(key string) {
	row, ok := p.subagentPanel().Find(key)
	if !ok || p.detail.Session.ID != p.selected {
		return
	}
	if p.subagents.view == "" {
		from := workspaceSubagentReturn{trace: p.trace.active}
		if from.trace {
			from.frame = workspaceTraceFrame{target: p.trace.target, window: p.trace.window, selected: p.trace.selected}
			from.frames = p.trace.frames
		}
		p.subagents.from = from
	}
	p.subagents.view, p.subagents.row, p.subagents.trace = key, row, false
	// The conversation is shown; a parent trace kept for the return stops following.
	p.trace.active = false
	p.showSubagentConversationOf(row)
}

// leaveSubagent returns to what the main column showed before, as it was:
// the conversation keeps its own scroll position, a trace its window.
func (p *NativePage) leaveSubagent() {
	if p.subagents.view == "" {
		return
	}
	from := p.subagents.from
	p.subagents.view, p.subagents.row, p.subagents.from, p.subagents.trace = "", product.Subagent{}, workspaceSubagentReturn{}, false
	if !from.trace || from.frame.target.SessionID != p.selected {
		p.resetTrace()
		p.trace.active = false
		return
	}
	p.trace.active = true
	p.trace.epoch++
	p.trace.loading, p.trace.problem, p.trace.pageFailed = false, "", false
	p.trace.target, p.trace.window, p.trace.frames = from.frame.target, from.frame.window, from.frames
	p.clearTraceSearch()
	p.refreshTraceSteps()
	p.clearTraceSelection()
	if from.frame.selected != "" {
		p.selectTraceStep(from.frame.selected)
		p.revealTraceStep(from.frame.selected)
	}
}

// stopSubagent asks the product to stop exactly this child and keeps the row
// busy until the stop joined the child; the parent Turn keeps running.
func (p *NativePage) stopSubagent(key string) {
	row, ok := p.subagentPanel().Find(key)
	executionID := p.subagentPanel().ExecutionID
	if !ok || !row.CanStop || executionID == "" || p.subagents.stopping[key] {
		return
	}
	if p.subagents.stopping == nil {
		p.subagents.stopping = map[string]bool{}
	}
	p.subagents.stopping[key] = true
	p.subagents.problem = ""
	id, child := p.selected, row.ChildSessionID
	go func() {
		err := p.Service.Turns.StopSubagent(p.ctx, id, executionID, child)
		var observed product.LiveSubagents
		var readErr error
		if err == nil || errors.Is(err, product.ErrSubagentNotRunning) {
			observed, readErr = p.Service.Turns.Subagents(p.ctx, id)
		}
		p.dispatch(func() {
			if p.subagents.session != id {
				return
			}
			delete(p.subagents.stopping, key)
			if err != nil && !errors.Is(err, product.ErrSubagentNotRunning) {
				p.subagents.problem = "停止子智能体失败：" + err.Error()
				return
			}
			p.acceptSubagents(id, observed, readErr)
		})
	}()
}

// jumpToSubagentRequest returns to the conversation and scrolls to the card
// of the row's first waiting request.
func (p *NativePage) jumpToSubagentRequest(row product.Subagent) {
	if len(row.Pending) == 0 {
		return
	}
	p.leaveSubagent()
	p.trace.active = false
	if p.pane != "" {
		p.setPane("")
	}
	cards := p.syncInteractionCards()
	for i, message := range p.transcriptRows {
		if item, ok := cards.actions[message.ID]; ok && item.Same(row.Pending[0]) {
			p.chat.ScrollToRow(i)
			return
		}
	}
	p.jumpToInteraction()
}

func subagentStateText(state product.SubagentState) string {
	switch state {
	case product.SubagentRunning:
		return "工作中"
	case product.SubagentWaiting:
		return "等待批准"
	case product.SubagentCompleted:
		return "已完成"
	case product.SubagentFailed:
		return "失败"
	case product.SubagentStopped:
		return "已停止"
	}
	return ""
}

// subagentSummaryText is the bar's one line.
func subagentSummaryText(panel product.SubagentPanel) string {
	text := strconv.Itoa(len(panel.Runs)) + " 个智能体 · "
	switch panel.Summary() {
	case product.SubagentRunning:
		return text + "工作中"
	case product.SubagentFailed:
		return text + "有失败"
	}
	return text + "已完成"
}

// subagentTokens is a compact token count: 950, 1.5k, 138k, 1.2M.
func subagentTokens(n uint64) string {
	switch {
	case n < 1000:
		return strconv.FormatUint(n, 10) + " token"
	case n < 10_000:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k token"
	case n < 1_000_000:
		return strconv.FormatUint((n+500)/1000, 10) + "k token"
	}
	return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M token"
}

// subagentElapsed is a compact duration: 41s, 3m41s, 1h02m.
func subagentElapsed(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m" + twoDigits(int(d%time.Minute/time.Second)) + "s"
	}
	return strconv.Itoa(int(d/time.Hour)) + "h" + twoDigits(int(d%time.Hour/time.Minute)) + "m"
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// subagentFacts is a row's measured facts: elapsed time and tokens, each only
// when known.
func subagentFacts(row product.Subagent, now time.Time) []string {
	var facts []string
	if elapsed, ok := row.Elapsed(now); ok {
		facts = append(facts, subagentElapsed(elapsed))
	}
	if row.Usage {
		facts = append(facts, subagentTokens(row.Tokens()))
	}
	return facts
}

// subagentDescription is a row's second line: what it does now, then facts.
func subagentDescription(row product.Subagent, now time.Time) string {
	parts := []string{subagentStateText(row.State)}
	if row.State == product.SubagentRunning && row.Live {
		activity := "思考中"
		if row.Activity != "" {
			activity = row.Activity
		}
		parts = append(parts, activity)
	}
	return strings.Join(append(parts, subagentFacts(row, now)...), " · ")
}

func subagentStatusIcon(c *ui.Context, state product.SubagentState, key string) {
	switch state {
	case product.SubagentRunning:
		kit.Loader(c.Key(key), 14, kit.ToneSecondary)
	case product.SubagentWaiting:
		kit.Icon(c, icon.Pause, kit.IconProps{Small: true, Tone: kit.ToneWarning, Label: "等待批准", Key: key})
	case product.SubagentCompleted:
		kit.Icon(c, icon.Check, kit.IconProps{Small: true, Tone: kit.ToneSuccess, Label: "已完成", Key: key})
	case product.SubagentFailed:
		kit.Icon(c, icon.Close, kit.IconProps{Small: true, Tone: kit.ToneDanger, Label: "失败", Key: key})
	default:
		kit.Icon(c, icon.Stop, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Label: "已停止", Key: key})
	}
}

// buildSubagentBar is the slim bar above the composer (and below a
// sub-agent view): the summary line, and the rows when expanded.
func (p *NativePage) buildSubagentBar(c *ui.Context) {
	panel := p.subagentPanel()
	if len(panel.Runs) == 0 {
		return
	}
	now := time.Now()
	t := c.Theme()
	ui.Column(c.Key("subagent-bar")).Label("Sub-agents").FillWidth().Padding(2, 4).Gap(2).Radius(12).
		Border(1, t.Border).Background(workspacePalette(c).subtle).Children(func() {
		chevron := icon.ChevronUp
		if p.subagents.expanded {
			chevron = icon.ChevronDown
		}
		kit.ListRow(c, subagentSummaryText(panel), kit.ListRowProps{Key: "subagent-summary", Dense: true,
			Leading: func() {
				kit.Icon(c, icon.Agent, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "agents"})
			},
			Trailing: func() { kit.Icon(c, chevron, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "chevron"}) },
			OnClick:  func() { p.subagents.expanded = !p.subagents.expanded }})
		if !p.subagents.expanded {
			return
		}
		for _, row := range panel.Runs {
			p.buildSubagentRow(c, row, now)
		}
	})
	if p.subagents.problem != "" {
		kit.Text(c, p.subagents.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "subagent-problem"})
	}
}

func (p *NativePage) buildSubagentRow(c *ui.Context, row product.Subagent, now time.Time) {
	task := row.Task
	if task == "" {
		task = "子智能体"
	}
	key := row.Key
	props := kit.ListRowProps{Key: "subagent-" + key, Description: subagentDescription(row, now), Selected: key == p.subagents.view && p.subagentViewing(),
		Leading: func() {
			subagentStatusIcon(c, row.State, "state")
			kit.Icon(c, icon.Agent, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "bot"})
		},
		Trailing: func() { p.buildSubagentActions(c, row, "row") },
		OnClick:  func() { p.enterSubagent(key) }}
	// The wrapper names the row apart from the agent card showing the same task.
	ui.Column(c.Key("subagent-row-" + key)).Label("Sub-agent " + task).FillWidth().Children(func() { kit.ListRow(c, task, props) })
}

// buildSubagentActions is a row's or the view bar's own controls: the jump to
// a waiting request (in the view, to its card in the child's conversation)
// and the per-child stop.
func (p *NativePage) buildSubagentActions(c *ui.Context, row product.Subagent, place string) {
	if len(row.Pending) > 0 {
		ui.Row(c.Key(place + "-request")).Label("Answer sub-agent request " + row.Task).Shrink(0).Children(func() {
			kit.Button(c, "去批准", kit.ButtonProps{Kind: kit.Ghost, Icon: icon.Shield, Key: "answer", OnClick: func() {
				if place == "view" && p.revealSubagentRequest() {
					return
				}
				p.jumpToSubagentRequest(row)
			}})
		})
	}
	if row.CanStop {
		ui.Row(c.Key(place + "-stop")).Label("Stop sub-agent " + row.Task).Shrink(0).Children(func() {
			kit.Button(c, "停止", kit.ButtonProps{Kind: kit.Ghost, Icon: icon.Stop, Busy: p.subagents.stopping[row.Key], Key: "stop", OnClick: func() { p.stopSubagent(row.Key) }})
		})
	}
}

// buildSubagentView is the main column while a sub-agent is shown: its status
// bar with 对话/轨迹, stop and return; the child's read-only conversation (or
// its trace, or the note that its engine keeps no records); the read-only
// note in place of the composer; then the bar to switch sub-agents.
func (p *NativePage) buildSubagentView(c *ui.Context) {
	row := p.subagents.row
	now := time.Now()
	t := c.Theme()
	conversation := p.subagentConversation(p.subagents.view)
	unsupported := conversation != nil && conversation.unsupported
	ui.Row(c.Key("subagent-view-bar")).Label("Sub-agent view").FillWidth().Padding(8, 12).Gap(8).Radius(12).AlignItems(ui.Center).
		Border(1, t.Border).Background(workspacePalette(c).subtle).Children(func() {
		subagentStatusIcon(c, row.State, "view-state")
		kit.Icon(c, icon.Agent, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "view-agent"})
		ui.Column(c.Key("view-copy")).Grow(1).MinWidth(0).Children(func() {
			task := row.Task
			if task == "" {
				task = "子智能体"
			}
			kit.Text(c, task, kit.TextProps{Strong: true, SingleLine: true, Key: "view-task"})
			status := strings.Join(append([]string{subagentStateText(row.State)}, subagentFacts(row, now)...), " · ")
			kit.Text(c, status, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "view-status"})
		})
		if !unsupported {
			buildWorkspaceViewSegments(c, workspaceViewSegments{key: "subagent-view-switch-mode", label: "Sub-agent view mode", conversationLabel: "Show sub-agent conversation", traceLabel: "Show sub-agent trace",
				conversation: !p.subagents.trace, trace: p.subagents.trace, onConversation: p.showSubagentConversation, onTrace: p.showSubagentTrace})
		}
		p.buildSubagentActions(c, row, "view")
		kit.Button(c, "返回主会话", kit.ButtonProps{Kind: kit.Ghost, Icon: icon.ChevronLeft, Key: "view-back", OnClick: p.leaveSubagent})
	})
	switch {
	case unsupported:
		ui.Column(c.Key("subagent-view-unsupported")).Label("Sub-agent records unavailable").Grow(1).MinHeight(0).FillWidth().Padding(24, 0).Children(func() {
			kit.Text(c, "该引擎未提供子会话记录", kit.TextProps{Tone: kit.ToneSecondary, Key: "unsupported"})
		})
	case p.subagents.trace:
		ui.Column(c.Key("subagent-view-trace")).Grow(1).MinHeight(0).FillWidth().Children(func() { p.buildWorkspaceTrace(c) })
	default:
		p.buildSubagentConversation(c, conversation)
	}
	if !p.subagents.trace || unsupported {
		ui.Row(c.Key("subagent-view-readonly")).Label("Sub-agent read-only note").FillWidth().MinWidth(0).MaxWidth(960).AlignSelf(ui.Start).Padding(6, 12).Gap(8).AlignItems(ui.Center).Children(func() {
			kit.Icon(c, icon.Agent, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "readonly-icon"})
			kit.Text(c, "子智能体由主会话驱动，不能直接发送消息", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "readonly"})
		})
	}
	ui.Column(c.Key("subagent-view-switch")).FillWidth().MinWidth(0).MaxWidth(960).AlignSelf(ui.Start).Children(func() { p.buildSubagentBar(c) })
}
