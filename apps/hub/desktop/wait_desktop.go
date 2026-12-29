//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type waitPane struct {
	SessionID     string
	Loading       bool
	View          product.WaitView
	WriteInputs   map[string]string
	Answers       map[string]string
	Confirm       string
	AbandonReview bool
	Epoch         uint64
	Current       bool
	Problem       string
}

// Observation can advance a checkpoint from another window. Keep only drafts
// for the same unresolved request and binding; a new revision needs a new
// abandonment review even when it belongs to the same Turn.
func (p *NativePage) applyWaitView(view product.WaitView) {
	previous := p.wait.View
	answers := map[string]string{}
	if previous.BranchID == view.BranchID && previous.TurnID == view.TurnID {
		for _, request := range view.Snapshot.State.Requests {
			if len(request.Result) != 0 {
				continue
			}
			for _, old := range previous.Snapshot.State.Requests {
				if old.ID == request.ID && old.Binding == request.Binding {
					if answer, ok := p.wait.Answers[request.ID]; ok {
						answers[request.ID] = answer
					}
					break
				}
			}
		}
	}
	if previous.BranchID != view.BranchID || previous.TurnID != view.TurnID || previous.Snapshot.Revision != view.Snapshot.Revision {
		p.wait.WriteInputs = nil
		p.wait.Confirm = ""
		p.wait.AbandonReview = false
	}
	p.wait.View, p.wait.Answers, p.wait.Current = view, answers, true
	p.wait.Problem = ""
}

// ensureInlineWaitReview fetches the active session's durable wait checkpoint
// once so approval and question cards render directly above the composer
// without jumping to a separate waits pane.
func (p *NativePage) ensureInlineWaitReview() {
	if p.selected == "" || p.detail.Session.ID != p.selected || p.detail.Session.Status != engine.Waiting {
		return
	}
	if p.wait.Loading || p.paneBusy {
		return
	}
	if p.wait.SessionID == p.selected && (p.wait.Current || p.wait.Problem != "") {
		return
	}
	p.wait.SessionID = p.selected
	p.wait.Loading = true
	p.wait.Current = false
	p.wait.Problem = ""
	p.wait.Epoch++
	id, generation, epoch := p.selected, p.generation, p.wait.Epoch
	go func() {
		view, inputs, err := p.readWaitReview(id, product.WaitTarget{}, nil)
		p.dispatch(func() {
			p.wait.Loading = false
			if p.selected != id || p.generation != generation || p.wait.Epoch != epoch {
				return
			}
			if err != nil {
				p.wait.Problem = err.Error()
				return
			}
			p.wait.SessionID = id
			p.applyWaitView(view)
			p.wait.WriteInputs = inputs
		})
	}()
}

func (p *NativePage) inputBlocked() bool {
	return p.model.ActiveRunID != "" || p.detail.Session.Status == engine.Waiting
}
func (p *NativePage) openWaits() {
	if p.selected == "" || p.paneBusy {
		return
	}
	p.setPane("waits")
	p.wait.SessionID = p.selected
	p.wait.Epoch++
	p.wait.Current = false
	p.wait.Loading = true
	id, generation := p.selected, p.generation
	p.paneBusy = true
	go func() {
		view, inputs, err := p.readWaitReview(id, product.WaitTarget{}, nil)
		p.dispatch(func() {
			p.paneBusy = false
			p.wait.Loading = false
			if p.selected != id || p.generation != generation {
				return
			}
			if err != nil {
				p.wait.Problem = err.Error()
				return
			}
			p.wait.SessionID = id
			p.applyWaitView(view)
			p.wait.WriteInputs = inputs
		})
	}()
}
func (p *NativePage) waitAction(action func(string) error) {
	p.runWaitAction(false, action)
}

func (p *NativePage) runWaitAction(returnOnSuccess bool, action func(string) error) {
	if p.paneBusy || p.selected == "" {
		return
	}
	id, generation := p.selected, p.generation
	p.wait.Epoch++
	p.wait.Current = false
	p.paneBusy = true
	go func() {
		err := action(id)
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation {
				return
			}
			if err != nil {
				p.problem = err.Error()
			} else {
				p.problem = ""
				p.wait.Confirm = ""
			}
			if p.pane == "waits" && err == nil && returnOnSuccess {
				p.setPane("")
			} else if p.pane == "waits" {
				p.openWaits()
			} else {
				// Inline wait decision finished: clear cached view so if another
				// wait request remains, ensureInlineWaitReview refreshes it in place.
				p.wait.SessionID = ""
				p.wait.Current = false
			}
			p.poll()
		})
	}()
}
func (p *NativePage) waitTarget() product.WaitTarget {
	return waitTargetFor(p.wait.View)
}
func waitTargetFor(view product.WaitView) product.WaitTarget {
	return product.WaitTarget{BranchID: view.BranchID, TurnID: view.TurnID, Revision: view.Snapshot.Revision}
}
func (p *NativePage) resolveWait(id, binding string, result json.RawMessage) {
	target := p.waitTarget()
	p.waitAction(func(session string) error {
		return p.api().ResolveWait(p.ctx, session, product.WaitResolution{Target: target, RequestID: id, Binding: binding, Result: result})
	})
}
func (p *NativePage) buildWaits(c *ui.Context) {
	v := p.wait.View
	blocked := p.paneBusy || !p.wait.Current
	resolvable := !blocked && v.Status == engine.Waiting && v.Snapshot.State.Status == durable.Waiting && p.model.ActiveRunID == ""
	approving := slices.ContainsFunc(v.Snapshot.State.Requests, func(r durable.Request) bool { return r.Kind == "approval" })
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		title := "等待中的任务"
		if approving {
			title = "操作审批"
		}
		settingsPageTitle(c, title, "")
		workspaceIconAction(c, "wait-refresh", "Refresh waiting tasks", "refresh-cw").Tooltip("刷新等待事项").Disabled(p.paneBusy).OnClick(p.openWaits)
		if approving && !v.CanResume {
			return
		}
		workspaceControlButton(c, "wait-continue", "继续这一轮", "primary", blocked || !v.CanResume).Label("Continue this waiting Turn").
			Tooltip("继续处理这一轮，不重复已完成的操作。").OnClick(func() {
			target := p.waitTarget()
			p.runWaitAction(approving, func(id string) error { _, err := p.api().ResumeWait(p.ctx, id, target); return err })
		})
	})
	ui.Scroll(c).Label("Waiting task details").Grow(1).MinHeight(0).Gap(8).Children(func() {
		if !p.wait.Current && p.wait.Problem == "" {
			ui.Text(c, "检查点暂不可用").Role(ui.RoleStatus).FontSize(workspaceFontCaption)
		}
		if p.wait.Problem != "" {
			ui.Text(c, "检查点读取失败："+p.wait.Problem).FontSize(workspaceFontCaption).TextColor(c.Theme().Danger)
		}
		if !v.Supported {
			if p.wait.Current {
				ui.Text(c, "这个引擎不支持持久等待。")
			}
			return
		}
		if v.Snapshot.State.Status == durable.Idle && !p.inputBlocked() {
			label, text := "Enable durable waits next Turn", "下一轮启用持久等待"
			if v.Enabled {
				label, text = "Disable durable waits next Turn", "下一轮停用持久等待"
			}
			workspaceControlButton(c, "wait-durable", text, "secondary").Label(label).Disabled(blocked).OnClick(func() {
				p.waitAction(func(id string) error { return p.api().EnableDurableWaits(p.ctx, id, !v.Enabled) })
			})
		}
		if v.ResumeProblem != "" {
			ui.Text(c, "无法验证原来的执行配置。请检查模型、工具与工作区权限。").Role(ui.RoleStatus).TextColor(c.Theme().Danger).Wrap()
		}
		for _, request := range v.Snapshot.State.Requests {
			r := request
			live := time.Now().Before(r.ExpiresAt)
			canResolve := resolvable && live
			if live {
				ui.Text(c, r.ExpiresAt.Local().Format("2006-01-02 15:04:05")+" 到期").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
			} else {
				ui.Text(c, "请求已过期").Role(ui.RoleStatus).FontSize(workspaceFontCaption)
			}
			switch r.Kind {
			case "approval":
				ui.Column(c.Key("wait-approval-" + r.ID)).Gap(8).Children(func() {
					p.buildWaitApproval(c, r, canResolve)
				})
				continue
			case "question":
				ui.Column(c.Key("wait-question-" + r.ID)).Gap(4).Children(func() {
					p.buildWaitQuestion(c, r, canResolve)
				})
				continue
			}
			payload := string(r.Payload)
			kit.TextArea(c, &payload, kit.TextAreaProps{Key: "wait-payload-" + r.ID, Label: "Complete stored request — untrusted data", ReadOnly: true}).Height(160)
			if len(r.Result) != 0 {
				ui.Text(c, "结果已保存").Role(ui.RoleStatus)
				result := string(r.Result)
				kit.TextArea(c, &result, kit.TextAreaProps{Key: "wait-result-" + r.ID, Label: "Complete saved result — untrusted data", ReadOnly: true}).Height(80)
				continue
			}
			answer := p.wait.Answers[r.ID]
			kit.TextArea(c, &answer, kit.TextAreaProps{Key: "wait-answer-" + r.ID, Label: "Explicit result JSON (at most 16 KiB)", Placeholder: "结果 JSON", Disabled: !canResolve}).Height(100).OnChange(func() { p.wait.Answers[r.ID] = answer })
			workspaceControlButton(c, "wait-save-"+r.ID, "保存结果（不执行）", "primary", !canResolve || len(answer) == 0 || len(answer) > 16<<10).Label("Save bound result without executing").OnClick(func() { p.resolveWait(r.ID, r.Binding, json.RawMessage(answer)) })
		}
		if v.Snapshot.State.Status != durable.Idle || v.Status == engine.Waiting {
			if !p.wait.AbandonReview {
				workspaceControlButton(c, "wait-review-abandon", "放弃这一轮…", "ghost", blocked).Label("Review abandonment").OnClick(func() { p.wait.AbandonReview = true })
				return
			}
			turn := v.TurnID
			kit.Input(c, &turn, kit.InputProps{Key: "wait-turn-id", Label: "Waiting Turn ID", ReadOnly: true})
			ui.Text(c, "放弃不会撤销已发生的操作，也不会取消外部任务。请核实记录并输入上方的轮次 ID。").FontSize(workspaceFontCaption).Wrap()
			kit.Input(c, &p.wait.Confirm, kit.InputProps{Key: "wait-abandon-confirm", Label: "Reviewed Turn ID for abandonment", Placeholder: "轮次 ID", Disabled: blocked})
			workspaceControlButton(c, "wait-abandon", "确认放弃", "danger", blocked || v.TurnID == "" || p.wait.Confirm != v.TurnID || p.model.ActiveRunID != "").Label("Abandon reviewed checkpoint").OnClick(func() {
				target := p.waitTarget()
				p.waitAction(func(id string) error { return p.api().AbandonWait(p.ctx, id, target) })
			})
		}
	})
}
