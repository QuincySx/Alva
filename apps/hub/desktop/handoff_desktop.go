// INPUT: Handoff identities of timeline blocks in the loaded message window and owner-scoped durable product snapshots
// OUTPUT: Explicit read-only engine/Team handoff detail without native-log or runtime restoration
// POS: [L7 Hub product] Presentation shows exact saved redacted handoff; it never switches, cancels or replays execution
//go:build desktop

package hubdesktop

import (
	"encoding/json"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) readHandoff(handoffID string) {
	if p.selected == "" || p.paneBusy {
		return
	}
	id, generation := p.selected, p.generation
	p.paneBusy = true
	p.handoffText = ""
	go func() {
		value, err := p.Service.Conversations.Handoff(p.ctx, id, handoffID)
		var raw []byte
		if err == nil {
			raw, err = json.MarshalIndent(value, "", "  ")
		}
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation || p.pane != "handoffs" {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.handoffText = string(raw)
		})
	}()
}

func (p *NativePage) buildWorkspaceHandoff(c *ui.Context) {
	if p.selected == "" || p.detail.Session.ID != p.selected || p.transcript == nil {
		return
	}
	branch, err := product.ActiveBranch(p.detail)
	if err != nil {
		return
	}
	block := p.transcriptHandoffs[branch.ID]
	if block.HandoffID != "" {
		workspaceControlAction(c, "handoff-current", "查看历史交接", "list", "secondary", p.paneBusy, func() {
			p.setPane("handoffs")
			p.readHandoff(block.HandoffID)
		}).Label("View context handoff")
	} else if block.Name == "branch_switch" && branch.NativeSessionID != "" {
		ui.Text(c, "将续接原会话").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
	}
}

func (p *NativePage) buildHandoffs(c *ui.Context) {
	ui.Scroll(c).Grow(1).MinHeight(0).Gap(8).Children(func() {
		ui.Text(c, "Exact saved handoff evidence").Bold()
		count := 0
		// Handoffs are internal records the conversation never shows, so the
		// list reads the loaded window's blocks rather than its rows.
		for _, block := range p.transcript.Blocks() {
			if block.Kind != product.BlockKindTimeline || block.HandoffID == "" {
				continue
			}
			id := block.HandoffID
			count++
			ui.Button(c.Key(id), "Read handoff "+id).Tooltip("Open the saved snapshot from this handoff.").
				Disabled(p.paneBusy).OnClick(func() { p.readHandoff(id) })
		}
		if count == 0 {
			ui.Text(c, "No handoffs in the loaded message range.").Role(ui.RoleStatus).FontSize(11)
		}
		if p.handoffText != "" {
			var handoff hub.Handoff
			if json.Unmarshal([]byte(p.handoffText), &handoff) == nil && len(handoff.History) > 0 {
				ui.Text(c, "已选入的历史").Bold()
				for _, entry := range handoff.History {
					label := map[string]string{"user": "用户", "assistant": "助手", "command": "命令结果"}[entry.Role]
					ui.Text(c, label).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
					ui.Text(c, entry.Text).Selectable()
				}
			}
			ui.Text(c, p.handoffText).FontSize(11)
		}
	})
}
