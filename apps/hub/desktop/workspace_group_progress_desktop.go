//go:build desktop

package hubdesktop

import (
	"fmt"
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// Admissions may be recorded without advancing the publication cursor or
// revision. Do not bind an older slot's action to a different execution.
func (v *workspaceCompanionState) currentRoundReview(r hub.CompanionRound) (product.CompanionRoundReview, bool) {
	review, ok := v.roundReviews[r.ID]
	current := review.Round
	if !ok || current.ID != r.ID || current.GroupID != r.GroupID || current.GroupRevision != r.GroupRevision ||
		current.Revision != r.Revision || current.ActiveTurnID != r.ActiveTurnID || !slices.Equal(current.Parallel, r.Parallel) {
		return product.CompanionRoundReview{}, false
	}
	return review, true
}

func (v *workspaceCompanionState) groupOperationActive() bool {
	if v.running {
		return true
	}
	for _, r := range v.rounds {
		if companionRoundUnresolved(r.Status) && v.roundReviews[r.ID].InFlight {
			return true
		}
	}
	return false
}

func groupProgressLabel(r hub.CompanionRound) string {
	started := r.NextMember
	if r.ActiveTurnID != "" {
		started++
	}
	for _, claim := range r.Parallel {
		if claim.TurnID != "" {
			started++
		}
	}
	return fmt.Sprintf("已发起 %d / %d · 已回复 %d", started, len(r.Members), r.NextMember)
}

func groupSlotLabel(r hub.CompanionRound, i int, item product.CompanionSlotReview) string {
	switch {
	case i < r.NextMember:
		return "已回复"
	case item.Mismatch:
		return "待核对"
	case item.Checkpoint:
		return "待处理"
	case item.Status == engine.Succeeded:
		return "待发布"
	case item.Status == engine.Failed:
		return "失败"
	case item.Status == engine.Cancelled:
		return "已取消"
	case item.Status == engine.Interrupted:
		return "已中断"
	case item.Status == hub.Running:
		return "执行中"
	case i == r.NextMember && r.Stage != "ready":
		return "核对中"
	}
	for _, a := range r.Parallel {
		if a.Slot == i {
			return "核对中"
		}
	}
	return "未发起"
}

func (p *NativePage) buildGroupProgress(c *ui.Context, r hub.CompanionRound, review product.CompanionRoundReview) {
	t := c.Theme()
	states := make(map[int]product.CompanionSlotReview, len(review.Pending))
	for _, item := range review.Pending {
		states[item.Slot] = item
	}
	common := len(r.Members) > 1
	for _, m := range r.Members {
		if hub.RouteKey(m.Profile.Target) != hub.RouteKey(r.Members[0].Profile.Target) {
			common = false
			break
		}
	}
	ui.Row(c.Key("progress-" + r.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, groupProgressLabel(r)).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Text)
		if common {
			target := r.Members[0].Profile.Target
			ui.Text(c, p.companionTargetShortLabel(target)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().MinWidth(0).Shrink(1).Tooltip(companionTargetAuditTooltip(target))
		}
	})
	for i, m := range r.Members {
		item := states[i]
		key := fmt.Sprintf("progress-%s-%d", r.ID, i)
		ui.Row(c.Key(key)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			row := ui.ButtonBase(c.Key("observe")).Grow(1).MinWidth(0).Height(theme.ControlHeight).Padding(0, 8, 0, 0).Gap(8).Radius(theme.RadiusCtrl).AlignItems(ui.Center).
				Label("Observe group member " + m.SessionID).Tooltip("查看执行记录 · " + companionTargetAuditTooltip(m.Profile.Target)).OnClick(func() {
				p.companions.memberHistory = m.SessionID
				p.bindCompanionSession(m.SessionID)
			})
			if row.Hovered() {
				row.Background(t.SurfaceHover)
			}
			row.Children(func() {
				companionAgentAvatar(c, "avatar", m.Profile.Name, 24)
				ui.Text(c, m.Profile.Name).FontSize(workspaceFontBody).TextColor(t.Text).SingleLine().MinWidth(0).Shrink(1)
				if !common {
					ui.Text(c, p.companionTargetShortLabel(m.Profile.Target)).TextColor(t.TextMuted).FontSize(workspaceFontCaption).SingleLine().MinWidth(0).Shrink(1)
				}
				ui.Box(c).Grow(1)
				if !item.Checkpoint {
					ui.Text(c, groupSlotLabel(r, i, item)).TextColor(t.TextMuted).FontSize(workspaceFontCaption)
				}
			})
			if item.Checkpoint {
				label := "查看待办"
				if i == r.NextMember && review.Wait != nil && review.Wait.CanResume {
					label = "已处理"
				}
				kit.Button(c, label, kit.ButtonProps{Key: "wait", Kind: kit.Secondary, Disabled: p.busy, OnClick: func() {
					p.selectSession(m.SessionID)
					p.setPane("waits")
				}}).Label("Review group checkpoint " + m.SessionID).Tooltip("查看" + m.Profile.Name + "的待办")
			}
		})
	}
}
