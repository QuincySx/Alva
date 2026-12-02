// INPUT: Handoff identities of timeline blocks in the loaded message window and owner-scoped durable product snapshots
// OUTPUT: Dismissible, session-scoped handoff list and saved engine/Team detail over the originating workspace
// POS: [L7 Hub product] Presentation shows exact saved redacted handoff; it never switches, cancels or replays execution
//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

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
			p.openHandoffs(block.HandoffID)
		}).Label("View context handoff")
	} else if block.Name == "branch_switch" && branch.NativeSessionID != "" {
		ui.Text(c, "将续接原会话").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
	}
}

type handoffDialog struct {
	open              bool
	session, pane, id string
	generation        uint64
	cancel            context.CancelFunc
	value             *hub.Handoff
	raw, problem      string
	showRaw           bool
}

func (p *NativePage) closeHandoffs() {
	if d := p.handoffs; d != nil && d.cancel != nil {
		d.cancel()
	}
	p.handoffs = nil
}

func (p *NativePage) openHandoffs(id string) {
	p.closeHandoffs()
	d := &handoffDialog{open: true, session: p.selected, pane: p.pane, generation: p.generation, id: id}
	p.handoffs = d
	if id == "" {
		return // The list uses already-loaded transcript metadata.
	}
	ctx, cancel := context.WithCancel(p.ctx)
	d.cancel = cancel
	go func() {
		defer cancel()
		value, err := p.Service.Conversations.Handoff(ctx, d.session, id)
		var raw []byte
		if err == nil {
			raw, err = json.MarshalIndent(value, "", "  ")
		}
		p.dispatch(func() {
			if p.handoffs != d || p.selected != d.session || p.generation != d.generation || p.pane != d.pane {
				return
			}
			if err != nil {
				d.problem = err.Error()
				return
			}
			d.value, d.raw = value, string(raw)
		})
	}()
}

func (p *NativePage) buildHandoffs(c *ui.Context) {
	d := p.handoffs
	if d == nil {
		return
	}
	if p.selected != d.session || p.generation != d.generation || p.pane != d.pane {
		p.closeHandoffs()
		return
	}
	props := kit.DialogProps{Label: "Handoff dialog", Width: 640, MaxHeight: 600, BodyKey: d.id, OnDismiss: p.closeHandoffs}
	props.Header = func() { kit.DialogHeader(c, "交接记录", "", p.closeHandoffs) }
	if d.id != "" {
		props.Footer = func() {
			kit.DialogFooter(c, func() {
				kit.Button(c, "返回记录列表", kit.ButtonProps{Key: "list", Kind: kit.Ghost, OnClick: func() { p.openHandoffs("") }})
			})
		}
	}
	kit.Dialog(c.Key("handoff-dialog"), &d.open, props, func() {
		switch {
		case d.id == "":
			count := 0
			for _, block := range p.transcript.Blocks() {
				if block.Kind != product.BlockKindTimeline || block.HandoffID == "" {
					continue
				}
				id := block.HandoffID
				label := fmt.Sprintf("交接记录 #%d", block.History)
				kit.Button(c, label, kit.ButtonProps{Key: id, Kind: kit.Ghost, OnClick: func() { p.openHandoffs(id) }}).Label("Read handoff " + id)
				count++
			}
			if count == 0 {
				ui.Text(c, "当前消息范围内没有交接记录").Role(ui.RoleStatus)
			}
		case d.problem != "":
			ui.Text(c, d.problem).Role(ui.RoleStatus).Selectable()
			kit.Button(c, "重试", kit.ButtonProps{Key: "retry", OnClick: func() { p.openHandoffs(d.id) }})
		case d.value == nil:
			ui.Text(c, "正在读取交接记录…").Role(ui.RoleStatus)
		default:
			if len(d.value.History) > 0 {
				ui.Text(c, "已选入的历史").Bold()
				for _, entry := range d.value.History {
					role := map[string]string{"user": "用户", "assistant": "助手", "command": "命令结果"}[entry.Role]
					ui.Text(c, role).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
					ui.Text(c, entry.Text).Selectable()
				}
			} else {
				ui.Text(c, fmt.Sprintf("已记录轮次：%d", len(d.value.Entries)))
				if d.value.Team != nil {
					ui.Text(c, fmt.Sprintf("协作成员：%d", len(d.value.Team.Workers)))
				}
			}
			kit.Button(c, "原始记录", kit.ButtonProps{Key: "raw", Kind: kit.Ghost, OnClick: func() { d.showRaw = !d.showRaw }}).Expanded(d.showRaw).AlignSelf(ui.Start)
			if d.showRaw {
				ui.Text(c, d.raw).FontSize(workspaceFontCaption).Selectable()
			}
		}
	})
}
