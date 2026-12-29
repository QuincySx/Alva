//go:build desktop

package hubdesktop

import (
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) companionRouteReady(target hub.Target) bool {
	return !hub.IsUnconfiguredTarget(target) && p.api().ValidateTarget(target) == nil
}

func (p *NativePage) companionTargets() []hub.Target {
	return slices.DeleteFunc(slices.Clone(p.api().AvailableTargets()), func(target hub.Target) bool {
		return hub.IsUnconfiguredTarget(target) || target.Validate() != nil
	})
}

func (p *NativePage) buildCompanionTargetField(c *ui.Context, key, name string, current *hub.Target) {
	targets := p.companionTargets()
	if len(targets) == 0 {
		p.buildAddCompanionConnection(c, key, name)
		return
	}
	labels := p.companionTargetOptionLabels(targets)
	selected := "请选择可用模型"
	for i, target := range targets {
		if product.ValidateConfiguredTarget(*current, []hub.Target{target}) == nil {
			selected = labels[i]
			break
		}
	}
	workspaceControlSelect(c, key+"-target", &selected, labels).
		Label(name + " model and Agent").Tooltip(companionTargetAuditTooltip(*current)).
		FillWidth().Disabled(p.companions.busy).OnChange(func() {
		if i := slices.Index(labels, selected); i >= 0 {
			*current = targets[i]
		}
	})
}

func (p *NativePage) buildAddCompanionConnection(c *ui.Context, key, name string) {
	if p.api().Connections() == nil {
		ui.Text(c, "无可用模型").TextColor(c.Theme().Danger)
		return
	}
	kit.Button(c, "添加模型连接", kit.ButtonProps{
		Key: key + "-add-connection", Kind: kit.Secondary, Icon: kiticon.Plus,
		Disabled: p.companions.busy, OnClick: p.openFirstConnection,
	}).Label("Add model connection for " + name)
}

// Only the participants of this round need a usable route. Never silently
// replace the model of a saved member or consent to its billing account.
func (p *NativePage) buildGroupRouteRepair(c *ui.Context, recipients []hub.CompanionProfile, blocked bool) bool {
	for _, profile := range recipients {
		if !profile.Enabled || profile.Deleted {
			kit.Button(c, profile.Name+" 不可用 · 修改群成员", kit.ButtonProps{
				Key: "group-fix-members", Kind: kit.Ghost, Disabled: blocked, OnClick: p.editWorkspaceCompanionGroup,
			}).Label("Edit unavailable group member")
			return true
		}
		if p.companionRouteReady(profile.Target) {
			continue
		}
		ui.Row(c.Key("group-fix-route-" + profile.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, profile.Name+" 缺少可用模型").TextColor(c.Theme().Danger).FontSize(workspaceFontBody).SingleLine().MinWidth(0).Shrink(1)
			targets := p.companionTargets()
			label := "Set group model for " + profile.Name
			switch len(targets) {
			case 0:
				p.buildAddCompanionConnection(c, "group", profile.Name)
			case 1:
				kit.Button(c, "使用 "+p.companionTargetShortLabel(targets[0]), kit.ButtonProps{
					Key: "group-use-model", Kind: kit.Secondary, Disabled: blocked, Tooltip: companionTargetAuditTooltip(targets[0]),
					OnClick: func() { p.repairGroupCompanionRoute(profile, targets[0]) },
				}).Label(label).MaxWidth(260)
			default:
				labels := p.companionTargetOptionLabels(targets)
				selected := "选择模型"
				workspaceControlSelect(c, "group-select-model", &selected, labels).Label(label).MaxWidth(260).Disabled(blocked).OnChange(func() {
					if i := slices.Index(labels, selected); i >= 0 {
						p.repairGroupCompanionRoute(profile, targets[i])
					}
				})
			}
		})
		return true
	}
	return false
}

func (p *NativePage) repairGroupCompanionRoute(profile hub.CompanionProfile, target hub.Target) {
	v := &p.companions
	if v.busy || p.workspaceCompanionGroupRunning() || v.kind != "group" || !slices.Contains(v.group.Members, profile.ID) || !p.companionRouteReady(target) {
		return
	}
	profile.Target = target
	if target.EngineID != "alva" {
		profile.PermissionPolicy = hub.PermissionAsk
	}
	epoch := v.groupEpoch
	v.approved, v.approvedProfiles = false, nil
	v.busy, v.problem = true, ""
	go func() {
		saved, err := p.api().SaveCompanionProfile(p.ctx, profile, profile.Revision)
		p.finishCompanionWork(func() {
			if err == nil {
				for i := range v.profiles {
					if v.profiles[i].ID == saved.ID {
						v.profiles[i] = saved
					}
				}
			} else if v.groupEpoch == epoch {
				v.problem = err.Error()
			}
			if v.groupReloadPending {
				p.loadWorkspaceCompanionGroup()
			}
		})
	}()
}
