//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/extension/interaction"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) buildWaitQuestion(c *ui.Context, request durable.Request, enabled bool) {
	var question interaction.Question
	if json.Unmarshal(request.Payload, &question) != nil || question.Validate() != nil {
		ui.Text(c, "无法读取问题，请刷新后重试。").TextColor(c.Theme().Danger)
		return
	}
	if question.Header != "" {
		ui.Text(c, question.Header).Bold()
	}
	ui.Text(c, question.Prompt)
	if len(request.Result) != 0 {
		var answer interaction.Answer
		if json.Unmarshal(request.Result, &answer) == nil {
			if resolved, err := question.Resolve(answer); err == nil {
				workspaceControlTextArea(c, "saved-answer", &resolved.Text).Label("Saved clarification answer").ReadOnly(true).Height(80)
			}
		}
		return
	}
	var answer interaction.Answer
	if draft := p.wait.Answers[request.ID]; draft != "" && json.Unmarshal([]byte(draft), &answer) != nil {
		ui.Text(c, "无法读取回答草稿，请重新打开会话。").TextColor(c.Theme().Danger)
		return
	}
	setDraft := func(value interaction.Answer) {
		data, _ := json.Marshal(value)
		p.wait.Answers[request.ID] = string(data)
	}
	for i, choice := range question.Options {
		index := i + 1
		label := fmt.Sprintf("%d. %s", index, choice.Label)
		if slices.Contains(answer.Selected, index) {
			label = "✓ " + label
		}
		workspaceControlButton(c, fmt.Sprintf("choice-%d", index), label, "secondary", !enabled).OnClick(func() {
			selected := []int{index}
			if question.MultiSelect {
				selected = nil
				for next := 1; next <= len(question.Options); next++ {
					keep := slices.Contains(answer.Selected, next)
					if next == index {
						keep = !keep
					}
					if keep {
						selected = append(selected, next)
					}
				}
			}
			setDraft(interaction.Answer{Selected: selected})
		})
	}
	text := ""
	if answer.Text != nil {
		text = *answer.Text
	}
	label := "Clarification answer"
	if question.Header != "" {
		label += " · " + question.Header
	}
	workspaceControlTextArea(c, "answer-text", &text).Label(label).Height(80).Disabled(!enabled).OnChange(func() {
		setDraft(interaction.Answer{Text: &text})
	})
	data := json.RawMessage(p.wait.Answers[request.ID])
	_, err := question.Resolve(answer)
	if len(data) > 16<<10 {
		ui.Text(c, "回答保存后超过 16 KiB，请缩短内容。").FontSize(workspaceFontCaption)
	}
	blank := answer.Text != nil && strings.TrimSpace(*answer.Text) == ""
	if blank {
		ui.Text(c, "回答不能为空。").FontSize(workspaceFontCaption)
	}
	workspaceControlButton(c, "save-clarification", "保存回答", "primary", !enabled || err != nil || blank || len(data) == 0 || len(data) > 16<<10).
		Label("Save clarification").Tooltip("保存后，点击「继续这一轮」恢复任务。").OnClick(func() {
		p.resolveWait(request.ID, request.Binding, data)
	})
}
