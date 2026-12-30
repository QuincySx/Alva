//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// Only Lead and Vote assign a final speaker to synthesize the group result.
// Preserve every visible reply on incomplete pages, failed runs, review gates,
// and independent opinions. Never infer a winner from arrival order.
func groupHasSynthesis(r hub.CompanionRound, replies []hub.CompanionMessage) bool {
	if r.ID == "" || r.Status != "completed" || r.Error != "" || len(r.Members) < 3 || len(replies) != len(r.Members) {
		return false
	}
	mode := r.ContextMode
	if mode == hub.CompanionContextAuto && r.SelectionSource == "model" {
		mode = r.SelectedMode
	}
	if mode != hub.CompanionContextLead && mode != hub.CompanionContextVote {
		return false
	}
	for i, m := range replies {
		if m.Status != "completed" || strings.TrimSpace(m.Text) == "" ||
			m.RoundID != r.ID || m.GroupID != r.GroupID || m.GroupRevision != r.GroupRevision ||
			m.CompanionID == "" || m.CompanionID != r.Members[i].CompanionID ||
			m.SessionID == "" || m.SessionID != r.Members[i].SessionID {
			return false
		}
	}
	return true
}

func (p *NativePage) buildGroupTranscript(c *ui.Context, running bool) {
	v := &p.companions
	// Messages and rounds are paged independently. Join only the loaded
	// rows and keep unmatched status/recovery controls reachable.
	rounds := make(map[string]hub.CompanionRound, len(v.rounds))
	replies := make(map[string][]hub.CompanionMessage)
	last := make(map[string]int)
	for _, r := range v.rounds {
		rounds[r.ID] = r
	}
	for i, m := range v.messages {
		last[m.RoundID] = i
		if m.CompanionID != "" {
			replies[m.RoundID] = append(replies[m.RoundID], m)
		}
	}
	summaries := make(map[string]bool)
	for id, round := range rounds {
		if i, ok := last[id]; ok && !v.group.Deleted && v.messages[i].CompanionID != "" {
			summaries[id] = groupHasSynthesis(round, replies[id])
		}
	}
	for i, m := range v.messages {
		synthesis := m.CompanionID != "" && summaries[m.RoundID]
		if synthesis && last[m.RoundID] != i {
			continue
		}
		p.buildGroupMessage(c, m, running, synthesis)
		if r, ok := rounds[m.RoundID]; ok && last[m.RoundID] == i {
			var discussion []hub.CompanionMessage
			if synthesis {
				discussion = replies[m.RoundID][:len(replies[m.RoundID])-1]
			}
			p.buildGroupRoundStatus(c, r, discussion, running)
			delete(rounds, m.RoundID)
		}
	}
	for _, r := range v.rounds {
		if _, ok := rounds[r.ID]; ok {
			p.buildGroupRoundStatus(c, r, nil, running)
		}
	}
}

func (p *NativePage) buildGroupMessage(c *ui.Context, m hub.CompanionMessage, running, synthesis bool) {
	v, t, pl := &p.companions, c.Theme(), theme.Of(c)
	if m.CompanionID == "" {
		ui.Row(c.Key(m.ID)).FillWidth().Justify(ui.End).Children(func() {
			ui.Column(c.Key("ub-"+m.ID)).Padding(8, 12).Radius(theme.RadiusCard).Background(theme.UI(pl.Subtle)).MaxWidth(680).Children(func() {
				ui.Text(c, m.Text).FontSize(15).LineHeight(theme.LineReading).TextColor(t.Text).Wrap()
			})
		})
	} else {
		ui.Column(c.Key(m.ID)).FillWidth().Gap(2).Children(func() {
			ui.Row(c.Key("mh-" + m.ID)).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				companionAgentAvatar(c, "mav-"+m.ID, m.Author, 24)
				author := m.Author
				if synthesis {
					author += " · 本轮汇总"
				}
				ui.Text(c, author).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
				if !v.group.Deleted && !running {
					kit.IconButton(c, kiticon.More, "Group message actions "+m.ID, kit.IconButtonProps{
						Key:      "msg-more-" + m.ID,
						Tooltip:  "更多操作",
						Disabled: v.knowledge.busy,
					}).AlignSelf(ui.Center).Menu(func(menu *ui.Menu) {
						if menu.Item("保存为候选").Chosen() {
							p.proposeWorkspaceCompanionKnowledgeMessage(m)
						}
					})
				}
			})
			ui.Column(c.Key("reply-"+m.ID)).FillWidth().Padding(0, 4, 0, 34).Children(func() {
				ui.Text(c, m.Text).FontSize(15).LineHeight(theme.LineReading).TextColor(t.Text).Wrap().FillWidth()
			})
		})
	}
}

func (p *NativePage) buildGroupRoundStatus(c *ui.Context, r hub.CompanionRound, discussion []hub.CompanionMessage, running bool) {
	v, t, pl := &p.companions, c.Theme(), theme.Of(c)
	failed := v.failedGroupMember(r)
	detailsAvailable := !v.group.Deleted && (r.Status == "completed" || r.Status == "cancelled" || failed)
	ui.Column(c.Key("round-" + r.ID)).FillWidth().Gap(4).Children(func() {
		ui.Row(c.Key("round-meta-" + r.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			status := map[string]string{"completed": "已完成", "running": "执行中", "waiting": "等待处理", "cancelled": "已取消", "interrupted": "已中断", "unknown": "待核对", "failed": "失败"}[r.Status]
			if status == "" {
				status = r.Status
			}
			if r.Status == "completed" {
				kit.Icon(c, kiticon.Check, kit.IconProps{Small: true}).TextColor(theme.UI(pl.Success))
			}
			ui.Text(c, status).FontSize(12).TextColor(t.TextMuted)
			if label := companionRoundModeLabel(r); label != "" {
				ui.Box(c).Width(1).Height(12).Background(t.Border)
				ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).SingleLine()
			}
			ui.Box(c).Grow(1)
			if len(r.Members) > 0 && detailsAvailable {
				open := v.groupDetails == r.ID
				icon := kiticon.ChevronDown
				if open {
					icon = kiticon.ChevronUp
				}
				details := "执行详情"
				if len(discussion) > 0 {
					details = fmt.Sprintf("展开讨论 · %d", len(discussion))
					if open {
						details = "收起讨论"
					}
				}
				kit.Button(c, details, kit.ButtonProps{
					Key: "details-" + r.ID, Kind: kit.Ghost, TrailingIcon: icon,
					OnClick: func() {
						if open {
							v.groupDetails = ""
						} else {
							v.groupDetails = r.ID
						}
					},
				}).Label("Group round details " + r.ID).Expanded(open).AlignSelf(ui.Center)
			}
			if len(r.KnowledgeCitations) > 0 {
				workspacePluginChip(c, "round-kcite-"+r.ID,
					fmt.Sprintf("已引用 %d 条群组知识", len(r.KnowledgeCitations)),
					theme.UI(pl.Subtle), theme.UI(pl.Secondary)).
					Tooltip(companionRoundKnowledgeTooltip(r))
			}
		})
		if r.Error != "" && !failed {
			if r.Error == "explicit termination; prior effects were not undone and unknown outcomes were not replayed" {
				if v.groupDetails == r.ID {
					ui.Text(c, "已手动结束，原有回复和操作保留。").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap()
				}
			} else {
				ui.Text(c, workspaceErrorText(r.Error)).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
			}
		}
		if !v.group.Deleted && !failed {
			p.buildWorkspaceCompanionRoundRecovery(c, r)
		}
		if v.groupDetails == r.ID && len(discussion) > 0 {
			ui.Column(c.Key("discussion-"+r.ID)).FillWidth().Padding(10, 0).Gap(theme.Space4).Children(func() {
				for _, m := range discussion {
					p.buildGroupMessage(c, m, running, false)
				}
			})
		}
		if len(r.Members) > 0 && (v.group.Deleted || !companionRoundUnresolved(r.Status) || failed) && (!detailsAvailable || v.groupDetails == r.ID) {
			ui.Row(c.Key("round-members-" + r.ID)).FillWidth().Gap(8).Wrap().Children(func() {
				for i, member := range r.Members {
					kit.Button(c, companionMemberHistoryLabel(member.Profile.Name, v.group.Deleted), kit.ButtonProps{
						Key:  fmt.Sprintf("group-observe-%s-%d", r.ID, i),
						Kind: kit.Ghost,
						OnClick: func() {
							v.memberHistory = member.SessionID
							p.bindCompanionSession(member.SessionID)
						},
					}).Label("Observe group member " + member.SessionID)
				}
			})
		}
	})
}
