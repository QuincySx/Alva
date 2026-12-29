//go:build desktop

package hubdesktop

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kitblocks "github.com/QuincySx/Alva/apps/ui/kit/blocks"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// workspaceInteractionDraft is a question card's unsent answer: chosen
// options by index (a shown label may be clipped) and typed text.
type workspaceInteractionDraft struct {
	choices map[string][]int
	text    map[string]*string
}

// workspaceInteractionRead names the pending read a card's request came
// from, so its draft or error outlives a failed read of that path.
type workspaceInteractionRead uint8

const (
	readApprovals workspaceInteractionRead = iota + 1
	readQuestions
	readNative
)

func interactionRead(item product.Interaction) workspaceInteractionRead {
	if _, ok := item.Approval(); ok {
		return readApprovals
	}
	if _, ok := item.Question(); ok {
		return readQuestions
	}
	return readNative
}

// workspaceInteractionCards is the conversation's card state for one session
// and branch: the actionable request of each waiting block, drafts, in-flight
// responses and errors by request. A session or branch change resets it, so
// a late receipt lands nowhere.
type workspaceInteractionCards struct {
	scope   workspaceToolScope
	epoch   uint64
	actions map[string]product.Interaction
	// rows indexes actionable cards in transcript order;
	// pending is the request set those rows were bound to.
	rows    []int
	pending string
	drafts  map[string]*workspaceInteractionDraft
	busy    map[string]bool
	problem map[string]string
	// reads remembers which pending read each draft or error belongs to.
	reads map[string]workspaceInteractionRead
	// expandedDetails tracks approval cards whose long Detail text is expanded.
	expandedDetails map[string]bool
}

func (p *NativePage) syncInteractionCards() *workspaceInteractionCards {
	current := p.toolScope()
	if p.interactionCards.actions == nil || p.interactionCards.scope != current {
		p.interactionCards = workspaceInteractionCards{scope: current, epoch: p.interactionCards.epoch + 1, actions: map[string]product.Interaction{}, drafts: map[string]*workspaceInteractionDraft{}, busy: map[string]bool{}, problem: map[string]string{}, reads: map[string]workspaceInteractionRead{}, expandedDetails: map[string]bool{}}
	}
	return &p.interactionCards
}

// pendingInteractions combines the existing pending reads of the selected
// session; native requests count only while their observation is current.
func (p *NativePage) pendingInteractions() []product.Interaction {
	if p.selected == "" {
		return nil
	}
	v := p.prepareEngineInteractionScope()
	var native []product.EngineInteraction
	if v.current && v.session == p.selected {
		native = v.items
	}
	return product.CombineInteractions(p.approvals, p.questions, native)
}

// pendingInteractionCounts counts the selected session's pending approvals
// and questions over both paths (Alva broker and external engine requests).
func (p *NativePage) pendingInteractionCounts() (permissions, questions int) {
	for _, item := range p.pendingInteractions() {
		if item.View.Kind == product.InteractionKindPermission {
			permissions++
		} else {
			questions++
		}
	}
	return permissions, questions
}

// pendingSignature names the current pending request set; rows are bound
// again only when it changes.
func (p *NativePage) pendingSignature() string {
	var keys []string
	for _, item := range p.pendingInteractions() {
		keys = append(keys, item.Key())
	}
	return strings.Join(keys, "\x00")
}

// projectInteractionsIfChanged binds rows again after a pending read only
// when the request set it observed differs from the one already bound.
func (p *NativePage) projectInteractionsIfChanged() {
	if p.pendingSignature() != p.syncInteractionCards().pending {
		p.projectTranscript()
	}
}

// readCurrent reports that a path's last pending read succeeded, so a
// request missing from it is really gone.
func (p *NativePage) readCurrent(read workspaceInteractionRead) bool {
	switch read {
	case readApprovals:
		return p.approvalsCurrent
	case readQuestions:
		return p.questionsCurrent
	}
	v := p.prepareEngineInteractionScope()
	return v.current && v.session == p.selected
}

// bindInteractionBlocks places the pending requests among the window's blocks
// and keeps the actionable request of each waiting card. A draft (secret
// input included) or error is dropped only when its own path's read
// succeeded without the request, never because a read failed.
func (p *NativePage) bindInteractionBlocks(blocks []product.Block) []product.Block {
	cards := p.syncInteractionCards()
	pending := p.pendingInteractions()
	bound, actions := product.BindInteractions(blocks, pending)
	cards.actions = actions
	keep := map[string]bool{}
	var keys []string
	for _, item := range pending {
		keep[item.Key()] = true
		keys = append(keys, item.Key())
	}
	cards.pending = strings.Join(keys, "\x00")
	for key, read := range cards.reads {
		if !keep[key] && p.readCurrent(read) {
			delete(cards.drafts, key)
			delete(cards.problem, key)
			delete(cards.reads, key)
		}
	}
	return bound
}

// interactionBusy reports a request in flight from its card or its own
// path's panel, so neither entry can submit it again meanwhile.
func (p *NativePage) interactionBusy(item product.Interaction) bool {
	if p.interactionCards.busy[item.Key()] {
		return true
	}
	if id, ok := item.Approval(); ok {
		return p.approvalSubmitting[id]
	}
	if id, ok := item.Question(); ok {
		return p.questionSubmitting[id]
	}
	handle, _ := item.Engine()
	return p.prepareEngineInteractionScope().submitting[handle.ID()]
}

// buildInteractionReadProblems shows the pending reads' failures where the
// panels that normally show them are hidden, with a retry, so a run waiting
// on an unreadable request always has a visible way forward.
func (p *NativePage) buildInteractionReadProblems(c *ui.Context) {
	var problems []string
	for _, problem := range []string{p.approvalReadProblem, p.questionReadProblem, p.prepareEngineInteractionScope().problem} {
		if problem != "" {
			problems = append(problems, problem)
		}
	}
	if len(problems) == 0 {
		return
	}
	ui.Row(c).Label("Pending request read problems").FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, strings.Join(problems, "；")).Role(ui.RoleStatus).TextColor(c.Theme().Danger).FontSize(workspaceFontCaption).MinWidth(0).Shrink(1)
		workspaceControlButton(c, "interaction-read-retry", "重新读取请求", "secondary", p.polling).Shrink(0).OnClick(func() {
			p.poll()
			p.pollEngineInteractions()
		})
	})
}

// markWaitingCardRow records the actionable rows once per
// projection, so frames never scan the rows.
func (p *NativePage) markWaitingCardRow() {
	cards := p.syncInteractionCards()
	cards.rows = cards.rows[:0]
	if len(cards.actions) == 0 {
		return
	}
	for i, row := range p.transcriptRows {
		if _, actionable := cards.actions[row.ID]; actionable {
			cards.rows = append(cards.rows, i)
		}
	}
}

// waitingCardRow is the first actionable card's row, or -1.
func (p *NativePage) waitingCardRow() int {
	if len(p.interactionCards.rows) == 0 || p.interactionCards.scope != p.toolScope() {
		return -1
	}
	return p.interactionCards.rows[0]
}

// jumpToInteraction returns to the conversation and scrolls to the first
// waiting card without changing which requests are pending.
func (p *NativePage) jumpToInteraction() {
	p.leaveSubagent()
	if p.pane != "" {
		p.setPane("")
	}
	if row := p.waitingCardRow(); row >= 0 {
		p.chat.ScrollToRow(row)
	}
}

// buildInteractionEntry is the one-line entry other views keep: it names how
// many requests wait and returns to their cards in the conversation.
func (p *NativePage) buildInteractionEntry(c *ui.Context) {
	count := len(p.pendingInteractions())
	if count == 0 {
		return
	}
	kit.Button(c, fmt.Sprintf("有 %d 个请求等待处理", count), kit.ButtonProps{Kind: kit.Ghost, Key: "pending-requests", OnClick: p.jumpToInteraction}).Label("Open waiting requests in the conversation")
}

// interactionActivity names what a permission asks to run, by display kind.
func interactionActivity(v product.InteractionView) string {
	if v.Tool != nil {
		switch v.Tool.Kind {
		case engine.ToolCommand:
			if command := firstLine(v.Tool.Command); command != "" {
				return "运行命令 `" + command + "`"
			}
			return "运行命令"
		case engine.ToolEdit:
			if v.Tool.Path != "" {
				return "修改 " + v.Tool.Path
			}
			return "修改文件"
		case engine.ToolRead:
			if v.Tool.Path != "" {
				return "读取 " + v.Tool.Path
			}
			return "读取文件"
		case engine.ToolSearch:
			if v.Tool.Query != "" {
				return "搜索 " + firstLine(v.Tool.Query)
			}
			return "搜索"
		case engine.ToolSubagent:
			if task := firstLine(v.Tool.Task); task != "" {
				return "子 Agent · " + task
			}
			return "子 Agent"
		}
	}
	// Without a display the declared effect says what is asked; the engine's
	// own tool name is never shown.
	switch v.Effect {
	case engine.EffectWrite:
		return "修改文件"
	case engine.EffectExecute:
		return "运行命令"
	case engine.EffectRead:
		return "读取文件"
	case engine.EffectNetwork:
		return "访问网络"
	}
	return "执行操作"
}

// interactionQuestionText is a question card's one-line subject.
func interactionQuestionText(v product.InteractionView) string {
	if len(v.Questions) == 0 {
		return "提问"
	}
	q := v.Questions[0]
	text := firstLine(q.Text)
	if q.Header != "" && text == "" {
		text = q.Header
	}
	if len(v.Questions) > 1 {
		text += " 等 " + strconv.Itoa(len(v.Questions)) + " 个问题"
	}
	return text
}

// interactionAnswerText summarizes stored answers, e.g. "选择了 B".
func interactionAnswerText(v product.InteractionView) string {
	var parts []string
	for _, answer := range v.Answers {
		switch {
		case len(answer.Choices) > 0:
			parts = append(parts, "选择了 "+strings.Join(answer.Choices, "、"))
		case answer.Text != "":
			parts = append(parts, "回答："+firstLine(answer.Text))
		}
		// An answer kept without its body shows only as answered.
	}
	return strings.Join(parts, "；")
}

func interactionStateText(state product.InteractionState) string {
	switch state {
	case product.InteractionWaiting:
		return "等待处理"
	case product.InteractionAllowed:
		return "已允许"
	case product.InteractionDenied:
		return "已拒绝"
	case product.InteractionAnswered:
		return "已回答"
	case product.InteractionSkipped:
		return "已跳过"
	case product.InteractionExpired:
		return "已过期"
	case product.InteractionCancelled:
		return "已取消"
	}
	return "已处理"
}

// interactionLine is a settled (or not actionable) card's one line.
func interactionLine(v product.InteractionView) string {
	subject := interactionActivity(v)
	if v.Kind == product.InteractionKindQuestion {
		subject = interactionQuestionText(v)
		if answers := interactionAnswerText(v); answers != "" {
			subject = answers
		}
	}
	return interactionStateText(v.State) + " · " + subject
}

// buildWorkspaceInteractionCard renders one approval or question block: a
// waiting actionable request as an accented card with its controls, any
// other one as a single muted line.
func (p *NativePage) buildWorkspaceInteractionCard(c *ui.Context, row view.Message, block product.Block) {
	cards := p.syncInteractionCards()
	v := product.InteractionView{Kind: product.InteractionKindPermission, State: product.InteractionResolved}
	if block.Interaction != nil {
		v = *block.Interaction
	}
	item, actionable := cards.actions[row.ID]
	ui.Row(c.Key("interaction-" + row.ID)).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
		if !actionable || v.State != product.InteractionWaiting {
			line := interactionLine(v)
			t := c.Theme()
			icon, iconColor := "check", t.Success.Alpha(.85)
			switch v.State {
			case product.InteractionDenied:
				icon, iconColor = "x", t.TextMuted
			case product.InteractionExpired:
				icon, iconColor = "clock", t.Warning.Alpha(.88)
			case product.InteractionCancelled:
				icon, iconColor = "square", t.TextMuted
			case product.InteractionWaiting:
				icon, iconColor = "clock", t.Warning
			case product.InteractionSkipped:
				icon, iconColor = "x", t.TextMuted
			}
			ui.Row(c).Label("Interaction "+row.ID).FillWidth().MinWidth(0).MinHeight(workspaceNavigationRowHeight).Padding(4, 8).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon(icon)).Label("Interaction icon "+row.ID).Size(14, 14).TextColor(iconColor).Shrink(0)
				ui.Text(c, line).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).MinWidth(0).Shrink(1).SingleLine()
			})
			return
		}
		key := item.Key()
		busy := p.interactionBusy(item)
		kitblocks.DecisionPanel(c, "decision").Label("Interaction card " + row.ID).Children(func() {
			icon, title := "shield-check", "需要你的允许"
			if v.Kind == product.InteractionKindQuestion {
				icon, title = "circle-question-mark", "需要你的回答"
			}
			ui.Row(c).FillWidth().Height(20).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon(icon)).Label("Interaction icon "+row.ID).Size(15, 15).Shrink(0).TextColor(c.Theme().Accent)
				ui.Text(c, title).FontSize(workspaceFontBody).TextColor(c.Theme().Accent).LineHeight(1.5).MinWidth(0).SingleLine()
				if v.Kind == product.InteractionKindQuestion {
					if len(v.Questions) == 1 {
						q := v.Questions[0]
						if q.Header != "" {
							ui.Text(c, "·").TextColor(c.Theme().TextMuted)
							ui.Text(c, q.Header).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted).SingleLine().MinWidth(0).Shrink(1).Tooltip(q.Header)
						}
						if q.Multiple {
							ui.Box(c).Grow(1)
							n := len(p.interactionDraft(item).choices[q.ID])
							ui.Text(c, fmt.Sprintf("已选 %d / %d", n, len(q.Options))).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).SingleLine().Shrink(0)
						}
					}
				}
			})
			if v.Kind == product.InteractionKindQuestion {
				p.buildInteractionQuestion(c, row.ID, item, v, busy)
			} else {
				p.buildInteractionPermission(c, row.ID, item, v, busy)
			}
			if v.Truncated {
				ui.Text(c, "内容较长，这里只显示开头部分。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
			}
			if problem := cards.problem[key]; problem != "" {
				ui.Text(c, problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().Danger)
			}
		})
	})
}

func (p *NativePage) buildInteractionPermission(c *ui.Context, rowID string, item product.Interaction, v product.InteractionView, busy bool) {
	title := interactionActivity(v)
	ui.Text(c, title).FontSize(15).FontWeight(theme.FontWeightStrong).LineHeight(1.5).Wrap()
	cards := p.syncInteractionCards()
	expanded := cards.expandedDetails[rowID]
	// BindInteractions attaches a bounded display from the matching native
	// call. Never reconstruct proposed file contents from chat or disk.
	preview := v.Tool != nil && v.Tool.Kind == engine.ToolEdit && v.Tool.Diff != nil && v.Effect == engine.EffectWrite
	if v.Tool != nil && v.Tool.Kind == engine.ToolEdit && v.Tool.Path != "" && v.Detail == v.Tool.Path && strings.Contains(title, v.Tool.Path) {
		v.Detail = ""
	}
	longDetail := strings.Count(v.Detail, "\n") >= 4 || len(v.Detail) > 220
	if preview && expanded {
		buildApprovalPreview(c, rowID, v.Tool.Diff)
	}
	if v.Detail != "" {
		ui.Column(c).FillWidth().MinWidth(0).Padding(10, 12).Radius(theme.RadiusCtrl).Background(workspacePalette(c).subtle).Children(func() {
			detail := ui.Text(c, v.Detail).Font(workspaceCodeFont).FontSize(13).LineHeight(1.5).TextColor(c.Theme().Text).Wrap()
			if longDetail && !expanded {
				detail.MaxLines(4)
			}
		})
	}
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Justify(ui.End).Wrap().Children(func() {
		if preview || longDetail {
			toggleLabel, glyph := "展开完整内容", icon.ChevronDown
			if preview {
				toggleLabel = "预览改动"
			}
			if expanded {
				toggleLabel, glyph = "收起", icon.ChevronUp
			}
			kit.Button(c, toggleLabel, kit.ButtonProps{Key: "interaction-detail-toggle", Icon: glyph, Kind: kit.Ghost}).
				Label("Toggle approval detail " + rowID).Expanded(expanded).OnClick(func() {
				if cards.expandedDetails == nil {
					cards.expandedDetails = make(map[string]bool)
				}
				cards.expandedDetails[rowID] = !expanded
			})
			ui.Spacer(c)
		}
		p.workspaceControlAction(c, "interaction-deny", "拒绝", "", "ghost", busy, func() {
			p.respondInteractionCard(rowID, item, product.InteractionResponse{Allow: false})
		})
		p.workspaceControlAction(c, "interaction-allow", "允许一次", "", "primary", busy, func() {
			p.respondInteractionCard(rowID, item, product.InteractionResponse{Allow: true})
		}).Label("允许").Tooltip("只允许这一次调用；不会自动批准后续请求。")
	})
}

func buildApprovalPreview(c *ui.Context, id string, diff *engine.ToolDiff) {
	t := c.Theme()
	ui.Scroll(c.Key("approval-preview-" + id)).Label("Proposed file changes").FillWidth().MaxHeight(146).Shrink(0).Children(func() {
		ui.Column(c).FillWidth().MinWidth(0).Padding(8, 12).Gap(4).Radius(theme.RadiusCtrl).Background(workspacePalette(c).subtle).Children(func() {
			section := func(label, body string, ink ui.Color) {
				ui.Text(c, label).FontSize(12).TextColor(ink)
				if body == "" {
					ui.Text(c, "（空）").FontSize(12).TextColor(t.TextMuted)
					return
				}
				ui.Text(c, body).Font(workspaceCodeFont).FontSize(13).LineHeight(1.5).FillWidth().Wrap().Selectable().TextColor(t.Text)
			}
			if diff.Old != "" {
				section("移除", diff.Old, t.Danger)
				section("替换为", diff.New, t.Success)
			} else {
				section("拟写入内容", diff.New, t.TextMuted)
			}
			if diff.Partial {
				ui.Text(c, "局部预览").FontSize(12).TextColor(t.TextMuted)
			}
		})
	})
}

func (p *NativePage) interactionDraft(item product.Interaction) *workspaceInteractionDraft {
	cards := p.syncInteractionCards()
	key := item.Key()
	if cards.drafts[key] == nil {
		cards.drafts[key] = &workspaceInteractionDraft{choices: map[string][]int{}, text: map[string]*string{}}
		cards.reads[key] = interactionRead(item)
	}
	return cards.drafts[key]
}

// interactionResponse is the draft's answer, or why it cannot be sent yet.
func (d *workspaceInteractionDraft) response(v product.InteractionView) (product.InteractionResponse, bool) {
	response := product.InteractionResponse{Answers: map[string]product.InteractionAnswer{}}
	for _, q := range v.Questions {
		answer := product.InteractionAnswer{QuestionID: q.ID, Options: append([]int(nil), d.choices[q.ID]...)}
		for _, index := range answer.Options {
			answer.Choices = append(answer.Choices, q.Options[index])
		}
		if len(answer.Choices) == 0 {
			if text := d.text[q.ID]; text != nil && q.Other {
				answer.Text = *text
			}
		}
		if len(answer.Choices) == 0 && strings.TrimSpace(answer.Text) == "" {
			return response, false
		}
		response.Answers[q.ID] = answer
	}
	return response, true
}

func (p *NativePage) buildInteractionQuestion(c *ui.Context, rowID string, item product.Interaction, v product.InteractionView, busy bool) {
	draft := p.interactionDraft(item)
	var inlineAnswer func()
	for _, question := range v.Questions {
		q := question
		ui.Column(c.Key("interaction-question-" + q.ID)).FillWidth().Gap(6).Children(func() {
			if len(v.Questions) > 1 && q.Header != "" {
				ui.Text(c, q.Header).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5)
			}
			ui.Text(c, q.Text).FontSize(15).FontWeight(theme.FontWeightStrong).LineHeight(1.5).Wrap()
			if len(q.Options) > 0 {
				ui.Column(c).FillWidth().Gap(1).Children(func() {
					for i, option := range q.Options {
						index := i
						chosen := false
						for _, value := range draft.choices[q.ID] {
							chosen = chosen || value == index
						}
						kitblocks.QuestionOption(c, kitblocks.OptionView{
							Label: option, Selected: chosen, Disabled: busy, Multi: q.Multiple,
						}, func() { draft.choose(q, index) }, "interaction-choice-"+strconv.Itoa(index))
					}
				})
			}
			if q.Other {
				if draft.text[q.ID] == nil {
					text := ""
					draft.text[q.ID] = &text
				}
				label := "自由回答"
				if len(q.Options) == 0 {
					label = "回答"
				}
				text := draft.text[q.ID]
				answerField := func() {
					input := workspaceControlInput(c, "interaction-answer", text).Label(label+" · "+rowID).MinWidth(0).Padding(0, 10).Disabled(busy).OnChange(func() {
						if strings.TrimSpace(*text) != "" {
							delete(draft.choices, q.ID)
						}
					})
					if len(q.Options) > 0 {
						input.Placeholder("或输入自定义回答")
						kit.Tooltip(c, input, "输入自定义回答会清除已选项，再次选择会清除输入。")
					}
					if q.Secret {
						input.Password()
					}
					if len(v.Questions) == 1 && len(q.Options) > 0 {
						input.Grow(1)
					} else {
						input.FillWidth()
					}
				}
				if len(v.Questions) == 1 && len(q.Options) > 0 {
					inlineAnswer = answerField
				} else {
					answerField()
				}
			}
		})
	}
	response, ready := draft.response(v)
	ui.Row(c).FillWidth().Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
		if inlineAnswer != nil {
			inlineAnswer()
		}
		p.workspaceControlAction(c, "interaction-submit", "提交回答", "", "primary", busy, func() {
			p.respondInteractionCard(rowID, item, response)
		}, !ready).Shrink(0)
		if item.CanSkip {
			p.workspaceControlAction(c, "interaction-skip", "跳过", "", "secondary", busy, func() {
				p.respondInteractionCard(rowID, item, product.InteractionResponse{})
			})
		}
	})
}

// choose toggles an option; a single-choice question keeps only the latest,
// and a chosen option replaces typed text.
func (d *workspaceInteractionDraft) choose(q product.InteractionQuestion, option int) {
	current := d.choices[q.ID]
	for i, value := range current {
		if value == option {
			d.choices[q.ID] = append(append([]int(nil), current[:i]...), current[i+1:]...)
			return
		}
	}
	if q.Multiple {
		d.choices[q.ID] = append(append([]int(nil), current...), option)
	} else {
		d.choices[q.ID] = []int{option}
	}
	if text := d.text[q.ID]; text != nil {
		*text = ""
	}
}

// interactionInFlight marks a request's own path as answering, so its panel
// shows the same busy request and observations begun meanwhile are dropped.
func (p *NativePage) interactionInFlight(item product.Interaction, busy bool) {
	mark := func(flags *map[string]bool, id string) {
		if *flags == nil {
			*flags = map[string]bool{}
		}
		if busy {
			(*flags)[id] = true
		} else {
			delete(*flags, id)
		}
	}
	if id, ok := item.Approval(); ok {
		mark(&p.approvalSubmitting, id)
		p.approvalEpoch++
		return
	}
	if id, ok := item.Question(); ok {
		mark(&p.questionSubmitting, id)
		p.questionEpoch++
		return
	}
	if handle, ok := item.Engine(); ok {
		v := p.prepareEngineInteractionScope()
		mark(&v.submitting, handle.ID())
		v.epoch++
		v.polling = false
	}
}

// removeInteraction drops an answered request from its path's pending list.
func (p *NativePage) removeInteraction(item product.Interaction) {
	if id, ok := item.Approval(); ok {
		for i, request := range p.approvals {
			if request.ID == id {
				p.approvals = append(p.approvals[:i:i], p.approvals[i+1:]...)
				break
			}
		}
	}
	if id, ok := item.Question(); ok {
		for i, q := range p.questions {
			if q.ID == id {
				p.questions = append(p.questions[:i:i], p.questions[i+1:]...)
				break
			}
		}
	}
	if handle, ok := item.Engine(); ok {
		v := p.prepareEngineInteractionScope()
		for i, current := range v.items {
			if current.Handle == handle {
				v.items = append(v.items[:i:i], v.items[i+1:]...)
				break
			}
		}
	}
}

// respondInteractionCard answers through the product's one response method.
// The receipt is kept only for the session and branch it was sent from.
func (p *NativePage) respondInteractionCard(rowID string, item product.Interaction, response product.InteractionResponse) {
	cards := p.syncInteractionCards()
	key := item.Key()
	var current product.Interaction
	var exists bool
	if strings.HasPrefix(rowID, "direct:") {
		for _, candidate := range p.pendingInteractions() {
			if candidate.Same(item) {
				current, exists = candidate, true
				break
			}
		}
	} else {
		current, exists = cards.actions[rowID]
	}
	if p.selected == "" || p.interactionBusy(item) || !exists || !current.Same(item) {
		return
	}
	cards.busy[key] = true
	delete(cards.problem, key)
	p.interactionInFlight(item, true)
	epoch, scope, id := cards.epoch, cards.scope, p.selected
	go func() {
		err := p.api().Workspace().RespondInteraction(p.ctx, id, item, response)
		p.dispatch(func() {
			cards := &p.interactionCards
			current := cards.epoch == epoch && p.toolScope() == scope
			// Broker flags are keyed by request and always end; a native
			// request's flags belong to the scope it was sent from.
			if _, native := item.Engine(); current || !native {
				p.interactionInFlight(item, false)
			}
			if !current {
				return
			}
			delete(cards.busy, key)
			if err != nil {
				cards.problem[key] = err.Error()
				cards.reads[key] = interactionRead(item)
				return
			}
			delete(cards.drafts, key)
			p.removeInteraction(item)
			p.projectTranscript()
			p.applyDetail()
			p.poll()
		})
	}()
}

// formatTokens groups digits by thousands.
func formatTokens(n uint64) string {
	text := strconv.FormatUint(n, 10)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// usageText is the attempt's faint usage line. The cache hit rate shows only
// when the engine reported cache counts; unreported is not 0%.
func usageText(usage engine.Usage) string {
	text := "输入 " + formatTokens(usage.InputTokens) + " · 输出 " + formatTokens(usage.OutputTokens)
	if usage.CachedInputTokens != nil && usage.InputTokens > 0 {
		text += " · 缓存命中 " + strconv.FormatUint((*usage.CachedInputTokens*100+usage.InputTokens/2)/usage.InputTokens, 10) + "%"
	}
	return text
}

func buildWorkspaceUsageLine(c *ui.Context, rowID string, usage engine.Usage) {
	ui.Row(c).Label("Usage " + rowID).FillWidth().Gap(12).Children(func() {
		ui.Text(c, usageText(usage)).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(workspacePalette(c).controlBorder).SingleLine()
	})
}

// Keep the decision controls outside the virtualized transcript. Reuse its
// session/branch-bound actions and in-flight guards, including native requests.
// If pending interactions have not yet bound to a transcript row, still render
// them directly above the composer so the user never has to hunt for approvals.
func (p *NativePage) buildPinnedRequests(c *ui.Context) bool {
	if p.selected == "" {
		return false
	}
	_, h := c.Size()
	if p.waitingCardRow() >= 0 {
		rows := p.interactionCards.rows
		ui.Scroll(c.Key("pinned-approval-" + p.transcriptRows[rows[0]].ID)).Label("Pending approval").FocusRing(false).FillWidth().MaxHeight(max(180, h*.46)).Shrink(0).Children(func() {
			ui.Column(c).FillWidth().Padding(2, 0, 6, 0).Gap(12).Children(func() {
				for _, i := range rows {
					row := p.transcriptRows[i]
					p.buildWorkspaceInteractionCard(c, row, p.transcriptBlocks[row.ID])
				}
			})
		})
		return true
	}
	pending := p.pendingInteractions()
	if len(pending) > 0 {
		ui.Scroll(c.Key("pinned-approval-direct-" + pending[0].Key())).Label("Pending approval").FocusRing(false).FillWidth().MaxHeight(max(180, h*.46)).Shrink(0).Children(func() {
			ui.Column(c).FillWidth().Padding(2, 0, 6, 0).Gap(12).Children(func() {
				for _, item := range pending {
					item := item
					rowID := "direct:" + item.Key()
					p.buildWorkspaceDirectInteractionCard(c, rowID, item)
				}
			})
		})
		return true
	}
	return p.buildInlineWaitPanel(c)
}

func (p *NativePage) buildInlineWaitPanel(c *ui.Context) bool {
	if p.selected == "" || p.detail.Session.ID != p.selected || p.detail.Session.Status != engine.Waiting {
		return false
	}
	p.ensureInlineWaitReview()
	if p.wait.SessionID != p.selected || !p.wait.Current {
		return false
	}
	v := p.wait.View
	if !v.Supported || len(v.Snapshot.State.Requests) == 0 {
		return false
	}
	_, h := c.Size()
	blocked := p.paneBusy || !p.wait.Current
	resolvable := !blocked && v.Status == engine.Waiting && v.Snapshot.State.Status == durable.Waiting && p.model.ActiveRunID == ""
	ui.Scroll(c.Key("pinned-wait-" + v.TurnID)).Label("Pending approval").FocusRing(false).FillWidth().MaxHeight(max(200, h*.48)).Shrink(0).Children(func() {
		ui.Column(c).FillWidth().Padding(2, 0, 6, 0).Gap(10).Children(func() {
			rendered := 0
			for _, request := range v.Snapshot.State.Requests {
				r := request
				if len(r.Result) != 0 && len(v.Snapshot.State.Requests) > 1 {
					continue
				}
				rendered++
				live := time.Now().Before(r.ExpiresAt)
				canResolve := resolvable && live
				kitblocks.DecisionPanel(c, "inline-wait-"+r.ID).Label("Inline wait request " + r.ID).Children(func() {
					ui.Row(c.Key("iw-head-" + r.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Spacer(c)
						if !live {
							ui.Text(c, "请求已过期").FontSize(workspaceFontCaption).TextColor(c.Theme().Danger)
						}
						kit.Button(c, "详情", kit.ButtonProps{
							Key:      "iw-details-" + r.ID,
							Kind:     kit.Ghost,
							Tooltip:  "查看完整检查点或放弃本轮",
							Disabled: p.paneBusy,
							OnClick:  p.openWaits,
						}).Label("Review waiting task")
					})
					switch r.Kind {
					case "approval":
						p.buildWaitApproval(c, r, canResolve)
					case "question":
						p.buildWaitQuestion(c, r, canResolve)
					default:
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "任务正在等待外部处理").FontSize(workspaceFontBody).Grow(1)
							kit.Button(c, "前往处理", kit.ButtonProps{Key: "iw-open-" + r.ID, Kind: kit.Primary, Disabled: p.paneBusy, OnClick: p.openWaits}).Label("Review waiting task")
						})
					}
					if v.CanResume && len(r.Result) != 0 {
						ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
							target := p.waitTarget()
							kit.Button(c, "继续这一轮", kit.ButtonProps{
								Key:      "iw-resume-" + r.ID,
								Kind:     kit.Primary,
								Disabled: blocked,
								OnClick: func() {
									p.runWaitAction(false, func(id string) error { _, err := p.api().ResumeWait(p.ctx, id, target); return err })
								},
							}).Label("Continue this waiting Turn")
						})
					}
				})
			}
			if rendered == 0 {
				kitblocks.DecisionPanel(c, "inline-wait-summary-"+v.TurnID).Label("Inline wait summary").Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "等待项已全部处理，可继续本轮。").FontSize(workspaceFontBody).Grow(1)
						kit.Button(c, "详情", kit.ButtonProps{
							Key:      "iw-summary-details",
							Kind:     kit.Ghost,
							Disabled: p.paneBusy,
							OnClick:  p.openWaits,
						}).Label("Review waiting task")
						if v.CanResume {
							target := p.waitTarget()
							kit.Button(c, "继续这一轮", kit.ButtonProps{
								Key:      "iw-summary-resume",
								Kind:     kit.Primary,
								Disabled: blocked,
								OnClick: func() {
									p.runWaitAction(false, func(id string) error { _, err := p.api().ResumeWait(p.ctx, id, target); return err })
								},
							}).Label("Continue this waiting Turn")
						}
					})
				})
			}
		})
	})
	return true
}

func (p *NativePage) buildWorkspaceDirectInteractionCard(c *ui.Context, rowID string, item product.Interaction) {
	v := item.View
	cards := p.syncInteractionCards()
	key := item.Key()
	busy := p.interactionBusy(item)
	kitblocks.DecisionPanel(c, "decision-"+rowID).Label("Interaction card " + rowID).Children(func() {
		glyph, title := "shield-check", "需要你的允许"
		if v.Kind == product.InteractionKindQuestion {
			glyph, title = "circle-question-mark", "需要你的回答"
		}
		ui.Row(c).FillWidth().Height(20).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, workspaceIcon(glyph)).Label("Interaction icon "+rowID).Size(15, 15).Shrink(0).TextColor(c.Theme().Accent)
			ui.Text(c, title).FontSize(workspaceFontBody).TextColor(c.Theme().Accent).LineHeight(1.5).MinWidth(0).SingleLine()
		})
		if v.Kind == product.InteractionKindQuestion {
			p.buildInteractionQuestion(c, rowID, item, v, busy)
		} else {
			p.buildInteractionPermission(c, rowID, item, v, busy)
		}
		if v.Truncated {
			ui.Text(c, "内容较长，这里只显示开头部分。").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().TextMuted)
		}
		if problem := cards.problem[key]; problem != "" {
			ui.Text(c, problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().Danger)
		}
	})
}
