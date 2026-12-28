//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) worktreeAction(action string, w hub.Worker, offset int) {
	if p.paneBusy || !p.api().HasWorktrees() {
		return
	}
	lead, team := p.teamLead, p.team.Team.ID
	p.paneBusy = true
	p.worktreeConfirm = ""
	go func() {
		var err error
		var page product.WorktreePatchPage
		switch action {
		case "isolate":
			_, err = p.api().ProvisionWorkerWorktree(p.ctx, lead, team, w.ID, true)
		case "preview":
			_, err = p.api().PreviewWorkerChanges(p.ctx, lead, team, w.ID)
		case "review-removal":
			_, err = p.api().ReviewWorkerRemoval(p.ctx, lead, team, w.ID)
		case "remove":
			if w.Worktree != nil && w.Worktree.Removal != nil {
				_, err = p.api().RemoveWorkerWorktree(p.ctx, lead, team, w.ID, w.Worktree.Revision, w.Worktree.Removal.WorkerSHA256, true)
			} else {
				err = errors.New("saved removal review required")
			}
		case "raw":
			if w.Worktree != nil && w.Worktree.Evidence != nil {
				page, err = p.api().WorkerPatch(p.ctx, lead, team, w.ID, w.Worktree.Evidence.ID, offset)
			} else {
				err = errors.New("saved evidence required")
			}
		case "adopt":
			if w.Worktree != nil && w.Worktree.Evidence != nil {
				_, err = p.api().AdoptWorkerChanges(p.ctx, lead, team, w.ID, w.Worktree.Evidence.ID, w.Worktree.Revision, true)
			} else {
				err = errors.New("saved evidence required")
			}
		}
		updated, refreshErr := p.api().Teams().Team(p.ctx, lead, team)
		p.dispatch(func() {
			p.paneBusy = false
			if p.teamLead != lead || p.team.Team.ID != team || p.pane != "team" {
				return
			}
			if refreshErr == nil {
				p.team = updated
			}
			if err = errors.Join(err, refreshErr); err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			if p.teamWorker == w.ID {
				if action == "raw" {
					p.worktreePatch = page
					p.worktreePatchID = w.Worktree.Evidence.ID
					p.worktreeOffset = offset
				} else {
					p.worktreePatch = product.WorktreePatchPage{}
					p.worktreePatchID = ""
					p.worktreeOffset = 0
				}
			}
			p.refreshSessions()
		})
	}()
}
func (p *NativePage) buildWorkerWorktree(c *ui.Context, w hub.Worker) {
	kit.Text(c, "成员工作区", kit.TextProps{Role: kit.RoleSubtitle, Strong: true})
	if !p.api().HasWorktrees() {
		kit.Text(c, "工作区隔离未启用", kit.TextProps{Tone: kit.ToneSecondary}).Role(ui.RoleStatus)
		return
	}
	if w.Worktree == nil {
		workspaceControlButton(c, "isolate", "授权 Git 并创建独立工作树", "secondary", p.paneBusy).Label("Approve Git and isolate new Worker").
			Tooltip("首次执行前基于仓库 HEAD 创建。两个工作区都须空闲。").AlignSelf(ui.Start).OnClick(func() { p.worktreeAction("isolate", w, 0) })
		return
	}
	state := w.Worktree
	caption := func(text string) {
		kit.Text(c, text, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).FillWidth().Wrap()
	}
	kit.Text(c, state.Binding.Path, kit.TextProps{}).FillWidth().Wrap()
	summary := fmt.Sprintf("状态  %s · 版本 %d", state.State, state.Revision)
	if state.Adoption != "" {
		summary += " · 采纳状态  " + state.Adoption
	}
	caption(summary + "\n基准提交  " + state.Binding.BaseCommit)
	if state.Problem != "" {
		kit.Text(c, state.Problem, kit.TextProps{Tone: kit.ToneDanger}).Role(ui.RoleStatus).Wrap()
	}
	if state.State != "ready" {
		return
	}
	ui.Row(c.Key("worktree-tools")).FillWidth().Wrap().Gap(theme.Space2).Children(func() {
		workspaceControlButton(c, "preview", "生成变更清单", "secondary", p.paneBusy || state.Adoption != "").Label("Generate exact Worker diff evidence").OnClick(func() { p.worktreeAction("preview", w, 0) })
		workspaceControlButton(c, "review-removal", "检查移除影响…", "ghost", p.paneBusy || state.Adoption == "adopting" || state.Adoption == "unknown").Label("Review managed worktree removal").OnClick(func() { p.worktreeAction("review-removal", w, 0) })
	})
	cancel := func() {
		workspaceControlButton(c, "cancel-confirm", "取消", "ghost", p.paneBusy).OnClick(func() { p.worktreeConfirm = "" })
	}
	if review := state.Removal; review != nil {
		kit.Text(c, fmt.Sprintf("将删除 %s 下的全部 %d 个文件（%d 字节），包括尚未采纳的改动。成员将停用，分支、历史和采纳记录保留。", state.Binding.Path, review.Files, review.Bytes), kit.TextProps{Tone: kit.ToneDanger}).Wrap().FillWidth()
		caption("已检查工作树  " + review.WorkerSHA256 + "\nHEAD  " + review.Head)
		confirmation := fmt.Sprintf("remove/%s/%d/%s", w.ID, state.Revision, review.WorkerSHA256)
		ui.Row(c.Key("removal")).FillWidth().Wrap().Gap(theme.Space2).Children(func() {
			if p.worktreeConfirm != confirmation {
				workspaceControlButton(c, "review-delete", "移除工作树…", "secondary", p.paneBusy).Label("Review deletion confirmation").OnClick(func() { p.worktreeConfirm = confirmation })
				return
			}
			cancel()
			workspaceControlButton(c, "remove", "确认删除并停用成员", "danger", p.paneBusy).Label("Confirm delete reviewed worktree and retire Worker").OnClick(func() { p.worktreeAction("remove", w, 0) })
		})
	}
	e := state.Evidence
	if e == nil {
		return
	}
	kit.Text(c, fmt.Sprintf("%d 项变更 · %d 字节", len(e.Changes), e.PatchBytes), kit.TextProps{Strong: true})
	caption(fmt.Sprintf("清单  %s\n成员快照  %s\n共享快照  %s\n补丁 SHA  %s", e.ID, e.WorkerSHA256, e.SharedSHA256, e.PatchSHA256))
	p.worktreeList.Key = func(i int) any { return e.Changes[i].Path }
	ui.List(c.Key("evidence"), &p.worktreeList, len(e.Changes), func(i int) {
		change := e.Changes[i]
		kit.Text(c, change.Path, kit.TextProps{Strong: true}).FillWidth().Wrap()
		caption(fmt.Sprintf("%s %s → %s %s", change.BeforeMode, change.BeforeSHA256, change.AfterMode, change.AfterSHA256))
	}).FillWidth().Height(130).Shrink(0)
	workspaceControlButton(c, "raw", "读取原始差异（可能包含机密）", "secondary", p.paneBusy).Label("Read raw diff page (may contain project secrets)").AlignSelf(ui.Start).OnClick(func() { p.worktreeAction("raw", w, 0) })
	if p.worktreePatchID == e.ID && p.worktreePatch.Text != "" {
		caption(p.worktreePatch.Processing)
		ui.Scroll(c.Key("patch")).Height(170).FillWidth().Shrink(0).Children(func() { kit.Text(c, p.worktreePatch.Text, kit.TextProps{Role: kit.RoleMono}).Wrap().FillWidth() })
		ui.Row(c.Key("diff-page")).Gap(theme.Space2).Children(func() {
			workspaceControlButton(c, "previous-diff", "上一页", "ghost", p.paneBusy || p.worktreeOffset == 0).Label("Previous diff page").OnClick(func() { p.worktreeAction("raw", w, max(0, p.worktreeOffset-8<<10)) })
			workspaceControlButton(c, "next-diff", "下一页", "ghost", p.paneBusy || !p.worktreePatch.HasMore).Label("More diff bytes").OnClick(func() { p.worktreeAction("raw", w, p.worktreePatch.Next) })
		})
	}
	if state.Adoption == "" {
		confirmation := fmt.Sprintf("%s/%s/%d", w.ID, e.ID, state.Revision)
		if p.worktreeConfirm != confirmation {
			workspaceControlButton(c, "review-adopt", "采纳到共享工作区…", "secondary", p.paneBusy).Label("Review shared-file adoption confirmation").AlignSelf(ui.Start).OnClick(func() { p.worktreeConfirm = confirmation })
			return
		}
		kit.Text(c, fmt.Sprintf("将清单 %s 中的 %d 项变更应用至 %s。若失败，部分文件可能已更改，请先检查再操作。", e.ID, len(e.Changes), state.Binding.Workspace), kit.TextProps{Tone: kit.ToneWarning}).FillWidth().Wrap()
		ui.Row(c.Key("adoption")).FillWidth().Wrap().Gap(theme.Space2).Children(func() {
			cancel()
			workspaceControlButton(c, "adopt", "确认应用变更", "secondary", p.paneBusy).Label("Confirm apply reviewed paths to shared workspace").OnClick(func() { p.worktreeAction("adopt", w, 0) })
		})
	}
}
