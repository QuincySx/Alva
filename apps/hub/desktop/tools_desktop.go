//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"

	"github.com/QuincySx/Alva/apps/hub/product"
	kitblocks "github.com/QuincySx/Alva/apps/ui/kit/blocks"
	"github.com/QuincySx/Alva/extension/interaction"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) shellJobAction(branch, job string, reset bool) {
	if p.selected == "" || p.paneBusy {
		return
	}
	id, generation := p.selected, p.generation
	p.paneBusy = true
	go func() {
		var err error
		if reset {
			err = p.api().ResetShellOwner(p.ctx, id, branch)
		} else if job != "" {
			err = p.api().StopShellJob(p.ctx, id, branch, job)
		}
		jobs, listErr := p.api().ShellJobs(p.ctx, id)
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation || p.pane != "tools" {
				return
			}
			if err = errors.Join(err, listErr); err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.shellJobs = jobs
		})
	}()
}
func (p *NativePage) buildShellJobs(c *ui.Context) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "后台 Shell 任务").Role(ui.RoleHeading).Level(2).FontSize(settingsGroupFont).FontWeight(600).Grow(1)
		workspaceIconAction(c, "shell-refresh", "Refresh owned Shell jobs", "refresh-cw").Tooltip("刷新后台任务").Disabled(p.paneBusy).OnClick(func() { p.shellJobAction("", "", false) })
	})
	if len(p.shellJobs) == 0 {
		ui.Text(c, "当前没有运行中的后台 Shell 任务").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
	} else {
		p.shellJobList.Key = func(i int) any { return p.shellJobs[i].BranchID + "/" + p.shellJobs[i].Job.Status.Task.ID }
		ui.List(c, &p.shellJobList, len(p.shellJobs), func(i int) {
			entry := p.shellJobs[i]
			status := entry.Job.Status
			ui.Row(c).FillWidth().AlignItems(ui.Center).Height(60).Gap(12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					title := fmt.Sprintf("%s · %s", status.Task.ID, status.Task.Status)
					if status.Reaped {
						title += " · 已回收"
					}
					ui.Text(c, title).FontSize(workspaceFontBody).SingleLine().Tooltip(title)
					detail := fmt.Sprintf("%d 帧输出 · 分支 %s · 来源轮次 %s", entry.Job.Frames, entry.BranchID, entry.Job.RunID)
					ui.Text(c, detail).FontSize(workspaceFontCaption).SingleLine().TextColor(c.Theme().TextMuted).Tooltip(detail)
				})
				workspaceControlButton(c, "stop-"+status.Task.ID, "停止任务", "secondary", p.paneBusy || status.Reaped).Label("Stop owned Shell job " + status.Task.ID).OnClick(func() { p.shellJobAction(entry.BranchID, status.Task.ID, false) })
			})
		}).Height(min(float32(len(p.shellJobs))*64, 180)).Shrink(0)
	}
	if branch, err := product.ActiveBranch(p.detail); err == nil && branch.Target.EngineID == "alva" && branch.NativeSessionID != "" {
		workspaceControlButton(c, "reset-shell", "停止当前分支全部后台任务并重置 Shell", "danger", p.paneBusy || p.inputBlocked()).Label("Stop all jobs in active branch and reset Shell owner").OnClick(func() { p.shellJobAction(branch.ID, "", true) })
	}
}
func (p *NativePage) buildQuestions(c *ui.Context) {
	p.buildEngineQuestions(c)
	if p.questionReadProblem != "" {
		ui.Text(c, p.questionReadProblem).Role(ui.RoleStatus).TextColor(c.Theme().Danger).FontSize(workspaceFontCaption)
	}
	if len(p.questions) == 0 {
		return
	}
	q := p.questions[0]
	submitting := p.questionSubmitting[q.ID]
	if p.questionID != q.ID {
		p.questionID = q.ID
		p.questionText = ""
		p.questionSelected = map[int]bool{}
	}
	ui.Scroll(c.Key("human-question")).Label("Human clarification").Height(240).Gap(4).Children(func() {
		ui.Text(c, "需要确认："+q.Header).TextColor(c.Theme().Accent).FontSize(workspaceFontBody)
		ui.Text(c, q.Prompt).FontSize(16).FontWeight(600).Wrap()
		for i, choice := range q.Options {
			index := i + 1
			label := fmt.Sprintf("%d. %s", index, choice.Label)
			kitblocks.QuestionOption(c, kitblocks.OptionView{Label: label, Multi: q.MultiSelect, Selected: p.questionSelected[index], Disabled: submitting}, func() {
				if !q.MultiSelect {
					p.respondQuestion(q.ID, interaction.Answer{Selected: []int{index}})
					return
				}
				p.questionSelected[index] = !p.questionSelected[index]
			}, fmt.Sprintf("choice-%d", index))
		}
		if q.MultiSelect {
			workspaceControlButton(c, "submit-choices", "提交所选", "primary", submitting).Label("Send selected choices").OnClick(func() {
				var selected []int
				for i := 1; i <= len(q.Options); i++ {
					if p.questionSelected[i] {
						selected = append(selected, i)
					}
				}
				p.respondQuestion(q.ID, interaction.Answer{Selected: selected})
			})
		}
		workspaceControlTextArea(c, q.ID, &p.questionText).Label("Clarification answer").Height(60).Disabled(submitting)
		workspaceControlButton(c, "submit-answer", "提交回答", "secondary", submitting).Label("Send clarification answer").OnClick(func() { text := p.questionText; p.respondQuestion(q.ID, interaction.Answer{Text: &text}) })
	})
}
func (p *NativePage) respondQuestion(question string, answer interaction.Answer) {
	if p.selected == "" || p.questionSubmitting[question] {
		return
	}
	if p.questionSubmitting == nil {
		p.questionSubmitting = make(map[string]bool)
	}
	p.questionSubmitting[question] = true
	p.questionEpoch++ // An earlier observation cannot restore this submitted request.
	id, generation, branch := p.selected, p.generation, p.detail.Session.ActiveBranchID
	go func() {
		err := p.api().RespondQuestion(p.ctx, id, question, answer)
		p.dispatch(func() {
			delete(p.questionSubmitting, question)
			p.questionEpoch++ // Also reject observations begun while the answer was in flight.
			if p.selected != id || p.generation != generation || p.detail.Session.ActiveBranchID != branch {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			if p.questionID == question {
				p.questionID, p.questionText = "", ""
				p.questionSelected = nil
			}
			for i, q := range p.questions {
				if q.ID == question {
					p.questions = append(p.questions[:i], p.questions[i+1:]...)
					break
				}
			}
			p.problem = ""
			p.poll()
		})
	}()
}
