//go:build desktop

package hubdesktop

import (
	"fmt"
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// A terminal member may leave the round open for review. Only replace the
// composer when the review belongs to that exact turn and has no live wait.
func (v *workspaceCompanionState) failedGroupMember(r hub.CompanionRound) bool {
	if r.Status != "unknown" || r.Stage != "unknown" || v.running || r.NextMember < 0 || r.NextMember >= len(r.Members) ||
		r.GroupID != v.group.ID || v.group.Deleted || r.GroupRevision != v.scope || v.scope != v.group.ScopeRevision {
		return false
	}
	review := v.roundReviews[r.ID]
	for _, item := range review.Pending {
		if item.Checkpoint {
			return false
		}
	}
	w := review.Wait
	return review.Problem == "" && review.Round.Revision == r.Revision && w != nil && w.TurnID == r.ActiveTurnID &&
		w.BranchID == r.ActiveBranchID && w.Snapshot.State.Status == durable.Idle &&
		(w.Status == engine.Failed || w.Status == engine.Cancelled || w.Status == engine.Interrupted)
}

func (v *workspaceCompanionState) groupFailure() (hub.CompanionRound, bool) {
	for _, r := range v.rounds {
		if v.failedGroupMember(r) {
			return r, true
		}
	}
	return hub.CompanionRound{}, false
}

// Independent replies run serially. Other collaboration modes can fan out,
// revisit a member or depend on previous steps, so their cursor alone cannot
// prove which recipients have yet to receive the prompt.
func (v *workspaceCompanionState) unsentGroupMembers(r hub.CompanionRound) []string {
	if !v.failedGroupMember(r) || r.ContextMode != hub.CompanionContextIndependent ||
		v.group.ContextMode != r.ContextMode || (v.prompt != "" && v.prompt != r.Prompt) ||
		v.draftKey != (companionDraftKey{group: r.GroupID, scope: r.GroupRevision}) {
		return nil
	}
	seen := make(map[string]bool)
	var ids []string
	for i, m := range r.Members {
		if m.CompanionID == "" || seen[m.CompanionID] || !slices.Contains(v.group.Members, m.CompanionID) {
			return nil
		}
		seen[m.CompanionID] = true
		if i > r.NextMember {
			ids = append(ids, m.CompanionID)
		}
	}
	return ids
}

func (p *NativePage) buildGroupFailure(c *ui.Context, r hub.CompanionRound) {
	v := &p.companions
	member := r.Members[r.NextMember]
	busy := v.busy || v.running
	ui.Column(c.Key("group-failure-"+r.ID)).FillWidth().Radius(theme.RadiusCard).Background(c.Theme().SurfaceHover).Padding(12, 14).Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, fmt.Sprintf("%d/%d 人已回复", r.NextMember, len(r.Members))).Role(ui.RoleStatus).FontSize(workspaceFontBody).Shrink(0)
			ui.Text(c, member.Profile.Name+" · 结果待确认").FontSize(workspaceFontBody).SingleLine().TruncateMiddle().Grow(1).MinWidth(0).Tooltip(member.Profile.Name)
		})
		if v.terminationRound == r.ID && v.terminationRevision == r.Revision {
			ui.Text(c, "保留已有回复。结束后不会重发，也不会撤销已执行的操作。").FontSize(workspaceFontCaption).Wrap()
			ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
				kit.Button(c, "取消", kit.ButtonProps{Key: "cancel", Kind: kit.Ghost, OnClick: func() { v.terminationRound = "" }}).Label("Cancel group round termination " + r.ID)
				workspaceControlButton(c, "end", "仅结束本轮", "secondary", busy).Label("Confirm group round termination " + r.ID).OnClick(func() { p.terminateWorkspaceCompanionRound(r, false) })
				if n := len(v.unsentGroupMembers(r)); n > 0 {
					workspaceControlButton(c, "prepare", fmt.Sprintf("结束并选中未发送的 %d 人", n), "primary", busy).
						Label("Prepare unsent group recipients " + r.ID).Tooltip("只准备新草稿，跳过已回复和结果待确认的成员").OnClick(func() { p.terminateWorkspaceCompanionRound(r, true) })
				}
			})
			return
		}
		if r.Error != "" {
			ui.Text(c, workspaceErrorText(r.Error)).FontSize(workspaceFontCaption).TextColor(c.Theme().Danger).Wrap().Tooltip(r.Error)
		}
		ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
			workspaceControlButton(c, "details", "查看成员记录", "secondary", busy).Label("Inspect interrupted group member " + r.ID).OnClick(func() {
				v.memberHistory = member.SessionID
				p.bindCompanionSession(member.SessionID)
			})
			workspaceControlButton(c, "review", "结束本轮…", "secondary", busy).Label("Review group round termination " + r.ID).OnClick(func() {
				v.terminationRound, v.terminationRevision = r.ID, r.Revision
			})
		})
	})
}
