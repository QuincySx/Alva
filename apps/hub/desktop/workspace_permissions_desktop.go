// INPUT: Page-local explicit home policy, the committed application default tier and committed native session settings.
// OUTPUT: Real Ask/Auto/Full menu with shared truthful tier lines, explicit Full scope confirmation and successful-save-only UI updates.
// POS: [L7 Hub UI] Home follows the application default until chosen explicitly; the product service owns persistence and next-Turn enforcement.
//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

// nativePermissionTiers are the three product tiers, each with one line that
// matches bootstrap enforcement; the composer menu and Settings share them.
var nativePermissionTiers = []struct {
	policy            hub.PermissionPolicy
	title, icon, hint string
}{
	{hub.PermissionAsk, "每次询问", "shield-check", "读取不询问；写文件、运行命令、联网和其他操作逐次询问。"},
	{hub.PermissionAuto, "自动审批", "sparkles", "工作区内的文件写入自动批准；命令、网络、MCP 和未知效果仍逐次询问。"},
	{hub.PermissionFull, "完全访问", "triangle-alert", "已启用的能力自动执行；会计费的操作仍询问，工作区边界和敏感路径限制不变。"},
}

// nativeFullConfirmation is the scope question asked before any Full choice.
const nativeFullConfirmation = "允许已启用能力在当前工作区内自动执行？会计费的操作仍询问，敏感路径、越界限制和独立宿主批准仍有效。"

func nativePermissionTitle(policy hub.PermissionPolicy) string {
	for _, tier := range nativePermissionTiers {
		if tier.policy == policy.Effective() {
			return tier.title
		}
	}
	return string(policy)
}

func (p *NativePage) workspacePermissionPolicy() hub.PermissionPolicy {
	if p.selected == "" {
		if policy, ok := p.workspaceHomePermission(); ok {
			return policy
		}
		return p.permissionDefault.policy.Effective()
	}
	return p.permissionPolicies[p.workspacePlanKey()].Effective()
}

// workspaceHomePermission is the explicit home choice for the current project
// and route; ok is false while a new task follows the application default.
func (p *NativePage) workspaceHomePermission() (hub.PermissionPolicy, bool) {
	policy, ok := p.permissionPolicies[""]
	if !ok || p.homePermissionScope != p.workspacePermissionScope() {
		return "", false
	}
	return policy.Effective(), true
}

// resetWorkspaceHomePermission returns home to the application default and
// reads that default again.
func (p *NativePage) resetWorkspaceHomePermission() {
	delete(p.permissionPolicies, "")
	p.homePermissionScope = ""
	p.permissionDefault.stale = true
}

func (p *NativePage) workspacePermissionScope() string {
	return p.workspace + "\x00" + hub.RouteKey(p.workspaceComposerTarget())
}

func (p *NativePage) acceptWorkspaceHomePermission(policy hub.PermissionPolicy) {
	if p.permissionPolicies == nil {
		p.permissionPolicies = make(map[string]hub.PermissionPolicy)
	}
	p.permissionPolicies[""] = policy.Effective()
	p.homePermissionScope = p.workspacePermissionScope()
}

func (p *NativePage) acceptWorkspacePermissionSettings(id, branchID string, policy hub.PermissionPolicy) {
	if p.busy || p.selected != id || p.detail.Session.ID != id || p.detail.Session.ActiveBranchID != branchID {
		return
	}
	if p.permissionPolicies == nil {
		p.permissionPolicies = make(map[string]hub.PermissionPolicy)
	}
	p.permissionPolicies[workspacePlanCacheKey(id, branchID)] = policy.Effective()
}

// nativePermissionEngine reports whether the product Ask/Auto/Full tiers
// apply; other engines run under their own declared approval behaviour.
func nativePermissionEngine(engineID string) bool { return engineID == "alva" }

func (p *NativePage) workspacePermissionDescription(engineID string) (string, string) {
	if !nativePermissionEngine(engineID) {
		return p.workspaceEnginePermission(engineID)
	}
	switch p.workspacePermissionPolicy() {
	case hub.PermissionAuto:
		return "自动审批", "工作区文件写入自动批准；命令、网络、MCP 和未知效果仍逐次询问。仅影响下一轮。"
	case hub.PermissionFull:
		return "完全访问", "已启用能力在现有工作区范围内自动批准；会计费的操作仍询问，敏感路径、越界限制及独立宿主批准仍有效。仅影响下一轮。"
	default:
		return workspacePermissionPolicy(engineID)
	}
}

func (p *NativePage) setWorkspacePermission(policy hub.PermissionPolicy, confirmed bool) {
	if !p.workspacePlanCanChange() || policy.Validate() != nil || policy == hub.PermissionFull && !confirmed {
		return
	}
	p.composer.permissionOpen, p.composer.confirmFull = false, false
	if p.selected == "" {
		p.acceptWorkspaceHomePermission(policy)
		if p.planModes != nil {
			p.planModes[""] = false
		}
		p.markWorkspaceDraftEdited()
		return
	}
	id, branchID := p.selected, p.detail.Session.ActiveBranchID
	p.generation++
	p.busy, p.composer.settingsSaving = true, true
	go func() {
		err := p.Service.SetPermissionPolicy(p.ctx, id, policy, confirmed)
		p.dispatch(func() {
			p.busy, p.composer.settingsSaving = false, false
			if p.selected != id || p.detail.Session.ActiveBranchID != branchID {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.acceptWorkspacePlanSettings(id, branchID, false)
			p.clearWorkspaceConversationOptions()
			p.acceptWorkspacePermissionSettings(id, branchID, policy)
			p.problem = ""
		})
	}()
}

func (p *NativePage) buildNativePermissionMenu(c *ui.Context, anchor ui.Element) {
	workspaceComposerPopover(c, anchor, &p.composer.permissionOpen, 240, func() {
		if p.composer.confirmFull {
			ui.Text(c, nativeFullConfirmation+"选择只保存下一轮策略。").Label("Full permission scope").FontSize(workspaceFontBody).LineHeight(1.5).Padding(8, 12)
			ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
				workspaceControlButton(c, "cancel-full", "取消", "secondary").Label("Cancel Full permission").OnClick(func() { p.composer.confirmFull = false })
				workspaceControlButton(c, "confirm-full", "确认完全访问", "primary", !p.workspacePlanCanChange()).Label("Confirm Full permission").OnClick(func() { p.setWorkspacePermission(hub.PermissionFull, true) })
			})
			return
		}
		ui.Column(c).FillWidth().Gap(4).FocusGroup(ui.Vertical).Children(func() {
			for _, choice := range nativePermissionTiers {
				selected := !p.workspacePlanEnabled() && p.workspacePermissionPolicy() == choice.policy
				item := workspaceComposerMenuItem(c.Key(string(choice.policy)), choice.title).Role(ui.RoleMenuItemRadio).Checked(selected).
					Tooltip(choice.hint).Disabled(!p.workspacePlanCanChange()).OnClick(func() {
					if choice.policy == hub.PermissionFull {
						p.composer.confirmFull = true
					} else {
						p.setWorkspacePermission(choice.policy, false)
					}
				})
				iconColor := c.Theme().TextMuted
				if selected {
					item.Background(workspacePalette(c).selection).TextColor(c.Theme().Accent)
					iconColor = c.Theme().Accent
				}
				if !p.workspacePlanCanChange() {
					item.TextColor(c.Theme().TextMuted)
					iconColor = c.Theme().TextMuted
				}
				item.Children(func() {
					ui.Icon(c, workspaceIcon(choice.icon)).Size(16, 16).Shrink(0).TextColor(iconColor)
					ui.Text(c, choice.title).FontSize(workspaceFontBody).LineHeight(1.5).SingleLine().Grow(1).MinWidth(0)
					if selected {
						ui.Icon(c, workspaceIcon("check")).Size(16, 16).Shrink(0).TextColor(iconColor)
					}
				})
			}
		})
	})
}
