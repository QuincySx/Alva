//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) buildWorkspaceRouting(c *ui.Context) {
	ui.Text(c, "执行路由").FontSize(workspaceFontHeading).FontWeight(600)
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(16).Children(func() {
			ui.Text(c, "会话分支").FontWeight(600)
			for _, branch := range p.detail.Branches {
				branch := branch
				label := "Use " + branch.Target.EngineID + " · " + branch.Target.ModelID
				if branch.ID == p.detail.Session.ActiveBranchID {
					label = "Active: " + branch.Target.EngineID + " · " + branch.Target.ModelID
				}
				active := branch.ID == p.detail.Session.ActiveBranchID
				kit.ListRow(c, branch.Target.EngineID+" · "+branch.Target.ModelID, kit.ListRowProps{
					Key: "branch-" + branch.ID, Selected: active, Disabled: p.busy || p.inputBlocked(),
					OnClick: func() {
						if !active {
							p.selectSavedBranch(branch.ID)
						}
					},
					Trailing: func() {
						if active {
							ui.Text(c, "当前").FontSize(workspaceFontCaption).TextColor(c.Theme().Accent)
						}
					},
				}).Label(label)

			}
			ui.Text(c, "故障切换 · 启动失败或限流").FontWeight(600)
			if len(p.detail.Fallback) == 0 {
				ui.Text(c, "未启用自动故障切换").TextColor(c.Theme().TextMuted)
			}
			for _, target := range p.detail.Fallback {
				ui.Text(c, "已批准："+workspaceTargetLabel(target)+" · "+target.AccountSource+" · "+target.BillingRoute)
			}
			for i, target := range p.targets {
				target := target
				ui.Row(c.Key(i)).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, workspaceTargetLabel(target)+" · "+target.AccountSource+" · "+target.BillingRoute).FontSize(workspaceFontBody).Grow(1).MinWidth(0).Wrap()
					workspaceControlButton(c, "approve-fallback", "允许此账户计费", "secondary", p.busy || p.inputBlocked()).Label("Approve fallback: " + target.EngineID + " · " + target.AccountSource + " · " + target.BillingRoute).
						Tooltip("允许使用此账户计费。可能已产生副作用时不会自动切换。").
						OnClick(func() { p.setFallback(&target) })
				})
			}
			workspaceControlButton(c, "disable-fallback", "关闭自动故障切换", "ghost", p.busy || p.inputBlocked() || len(p.detail.Fallback) == 0).Label("Disable automatic fallback").OnClick(func() { p.setFallback(nil) })
		})
	})
}
