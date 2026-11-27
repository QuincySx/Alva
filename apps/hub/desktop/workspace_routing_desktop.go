// INPUT: Saved branches, configured route snapshots and existing explicit fallback service actions.
// OUTPUT: Reachable advanced route/history selection and account/billing-aware fallback approval or removal.
// POS: [L7 Hub UI] Keeps prior execution controls available while the everyday workspace stays focused.
//go:build desktop

package hubdesktop

import (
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
				ui.Button(c, label).Disabled(p.busy || p.inputBlocked() || branch.ID == p.detail.Session.ActiveBranchID).OnClick(func() { p.selectSavedBranch(branch.ID) })
			}
			ui.Text(c, "故障切换 · 启动失败或限流").FontWeight(600)
			if len(p.detail.Fallback) == 0 {
				ui.Text(c, "未启用自动故障切换").TextColor(c.Theme().TextMuted)
			}
			for _, target := range p.detail.Fallback {
				ui.Text(c, "已批准："+workspaceTargetLabel(target)+" · "+target.AccountSource+" · "+target.BillingRoute)
			}
			for _, target := range p.targets {
				target := target
				ui.Column(c).Gap(8).Children(func() {
					ui.Text(c, workspaceTargetLabel(target)+" · "+target.AccountSource+" · "+target.BillingRoute).FontSize(workspaceFontBody)
					ui.Button(c, "Approve fallback: "+target.EngineID+" · "+target.AccountSource+" · "+target.BillingRoute).
						Tooltip("允许使用此账户计费。可能已产生副作用时不会自动切换。").
						Disabled(p.busy || p.inputBlocked()).OnClick(func() { p.setFallback(&target) })
				})
			}
			ui.Button(c, "Disable automatic fallback").Disabled(p.busy || p.inputBlocked() || len(p.detail.Fallback) == 0).OnClick(func() { p.setFallback(nil) })
		})
	})
}
