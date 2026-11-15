// INPUT: Bounded committed transcript blocks, explicit public message phases and existing typed tool disclosures.
// OUTPUT: Window-local process/tool-group disclosure with paged calls and preserved independent detail selection.
// POS: [L7 Hub UI] Presentation only; opening, closing or paging never executes, retries or stops an Agent.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const workspaceProcessPageSize = 32
const workspaceProcessStateLimit = 256

type workspaceProcessGroup struct {
	turn, attempt string
	entries       []string
	status        product.BlockStatus
	partial       bool
}
type workspaceProcessState struct {
	scope           workspaceToolScope
	groups          map[string]*workspaceProcessGroup
	rowGroups       map[string]string
	expanded, tools map[string]bool
	anchors         map[string]string
	remembered      []string
}

func (p *NativePage) syncWorkspaceProcess() *workspaceProcessState {
	if p.process.groups == nil || p.process.scope != p.toolScope() {
		p.process = workspaceProcessState{scope: p.toolScope(), groups: map[string]*workspaceProcessGroup{}, rowGroups: map[string]string{}, expanded: map[string]bool{}, tools: map[string]bool{}, anchors: map[string]string{}}
	}
	return &p.process
}

// All root AND nested disclosure flags share one bounded recent-key cache.
func (s *workspaceProcessState) remember(id string) {
	for i, saved := range s.remembered {
		if saved == id {
			s.remembered = append(s.remembered[:i], s.remembered[i+1:]...)
			break
		}
	}
	s.remembered = append(s.remembered, id)
	if len(s.remembered) > workspaceProcessStateLimit {
		old := s.remembered[0]
		s.remembered = s.remembered[1:]
		delete(s.expanded, old)
		delete(s.tools, old)
		delete(s.anchors, old)
	}
}

func (p *NativePage) projectWorkspaceProcessRows(rows []view.Message) []view.Message {
	state := p.syncWorkspaceProcess()
	oldRows := state.rowGroups
	inputs := map[string]bool{}
	for _, row := range rows {
		b := p.transcriptBlocks[row.ID]
		if b.Kind == product.BlockKindUser {
			inputs[b.TurnID] = true
		}
	}
	var runs []*workspaceProcessGroup
	var current *workspaceProcessGroup
	for _, row := range rows {
		b := p.transcriptBlocks[row.ID]
		if b.Kind == product.BlockKindReasoning || b.Kind == product.BlockKindActivity {
			continue
		}
		eligible := b.TurnID != "" && (b.Kind == product.BlockKindTool || b.Kind == product.BlockKindReply && b.Phase == engine.MessageCommentary)
		if !eligible {
			current = nil
			continue
		}
		if current == nil || current.turn != b.TurnID || current.attempt != b.AttemptID {
			current = &workspaceProcessGroup{turn: b.TurnID, attempt: b.AttemptID, partial: !inputs[b.TurnID]}
			runs = append(runs, current)
		}
		current.entries = append(current.entries, b.ID)
		current.status = b.AttemptStatus
	}
	state.groups = map[string]*workspaceProcessGroup{}
	state.rowGroups = map[string]string{}
	claimed := map[string]bool{}
	for _, run := range runs {
		id := ""
		// Earlier history or trimming must not replace the existing stable row.
		for _, entry := range run.entries {
			if old := oldRows[entry]; old != "" && !claimed[old] {
				id = old
				break
			}
		}
		if id == "" {
			id = "process/" + run.turn + "/" + run.entries[0]
		}
		claimed[id] = true
		state.groups[id] = run
		for _, entry := range run.entries {
			state.rowGroups[entry] = id
		}
	}
	latestAttempt, lastGroup := "", ""
	for _, row := range rows {
		b := p.transcriptBlocks[row.ID]
		if b.AttemptID != "" {
			latestAttempt = b.AttemptID
		}
		if id := state.rowGroups[row.ID]; id != "" {
			lastGroup = id
		}
		if b.Kind == product.BlockKindInteraction && b.Status == product.BlockStatusWaiting {
			for _, g := range state.groups {
				if g.attempt == b.AttemptID && g.status == "" {
					g.status = product.BlockStatusWaiting
				}
			}
		}
	}
	if !p.transcript.MoreAfter() && product.BlockStatus(p.detail.Session.Status) == product.BlockStatusRunning {
		if g := state.groups[lastGroup]; g != nil && g.attempt == latestAttempt && g.status == "" {
			g.status = product.BlockStatusRunning
		}
	}
	emitted := map[string]bool{}
	out := make([]view.Message, 0, len(rows))
	for _, row := range rows {
		b := p.transcriptBlocks[row.ID]
		if b.Kind == product.BlockKindReasoning || b.Kind == product.BlockKindActivity {
			continue
		}
		id := state.rowGroups[row.ID]
		if id == "" {
			out = append(out, row)
			continue
		}
		if !emitted[id] {
			emitted[id] = true
			out = append(out, view.Message{ID: id, Role: "Work trace", Status: row.Status})
		}
	}
	return out
}

// Page starts are stable record IDs, so prepending history does not change
// what the reader is viewing. A missing trimmed anchor returns to loaded data.
func workspaceProcessStart(entries []string, anchor string) int {
	for i, id := range entries {
		if id == anchor {
			return i
		}
	}
	return 0
}
func (p *NativePage) shiftWorkspaceProcessPage(id string, scope workspaceToolScope, direction int) {
	if p.toolScope() != scope {
		return
	}
	state := p.syncWorkspaceProcess()
	g := state.groups[id]
	if g == nil || len(g.entries) == 0 {
		return
	}
	start := workspaceProcessStart(g.entries, state.anchors[id])
	target := max(0, min(start+direction*workspaceProcessPageSize, len(g.entries)-1))
	state.remember(id)
	state.anchors[id] = g.entries[target]
}

func workspaceProcessLabel(status product.BlockStatus) string {
	switch status {
	case product.BlockStatusRunning:
		return "正在工作…"
	case product.BlockStatusCompleted:
		return "已完成"
	case product.BlockStatusFailed:
		return "执行失败"
	case product.BlockStatusCancelled:
		return "已停止"
	case product.BlockStatusInterrupted:
		return "执行已中断"
	case product.BlockStatusWaiting:
		return "等待处理"
	default:
		return "执行过程"
	}
}

func (p *NativePage) buildWorkspaceProcess(c *ui.Context, id string, options *markdown.Options) {
	state := p.syncWorkspaceProcess()
	group := state.groups[id]
	if group == nil {
		return
	}
	scope := state.scope
	valid := func() bool { return p.toolScope() == scope && p.process.groups[id] != nil }
	open := state.expanded[id]
	chevron := icon.ChevronRight
	if open {
		chevron = icon.ChevronDown
	}
	ui.Column(c.Key(id)).Label("Execution process " + id).FillWidth().MinWidth(0).Gap(4).Children(func() {
		kit.Button(c, workspaceProcessLabel(group.status), kit.ButtonProps{Key: "summary", Kind: kit.Ghost, Icon: chevron, OnClick: func() {
			if !valid() {
				return
			}
			p.process.remember(id)
			p.process.expanded[id] = !p.process.expanded[id]
		}}).Label("Toggle execution process " + id).Height(workspaceNavigationRowHeight).Expanded(open).AlignSelf(ui.Start)
		if !open {
			return
		}
		ui.Column(c.Key("contents")).Label("Execution process contents " + id).FillWidth().MinWidth(0).Gap(4).Children(func() {
			start := workspaceProcessStart(group.entries, state.anchors[id])
			state.anchors[id] = group.entries[start]
			from, to := start, min(start+workspaceProcessPageSize, len(group.entries))
			last := (len(group.entries) - 1) / workspaceProcessPageSize
			page := start / workspaceProcessPageSize

			entries := group.entries[from:to]
			for i := 0; i < len(entries); {
				block, exists := p.transcriptBlocks[entries[i]]
				if !exists {
					i++
					continue
				}
				if block.Kind != product.BlockKindTool {
					p.buildWorkspaceTranscriptMessage(c.Key(block.ID), transcriptRow(block), p.transcriptBinding(), options)
					i++
					continue
				}
				end := i + 1
				for end < len(entries) && p.transcriptBlocks[entries[end]].Kind == product.BlockKindTool {
					end++
				}
				calls := entries[i:end]
				failures := 0
				for _, callID := range calls {
					if p.transcriptBlocks[callID].Status == product.BlockStatusFailed {
						failures++
					}
				}
				label := fmt.Sprintf("工具 %d 次", len(calls))
				if group.partial || last > 0 {
					label = fmt.Sprintf("本页工具 %d 次", len(calls))
				}
				if failures > 0 {
					label += fmt.Sprintf(" · %d 失败", failures)
				}
				groupKey := calls[0]
				toolsKey := id + "/tools/" + groupKey
				toolsOpen := state.tools[toolsKey]
				arrow := icon.ChevronRight
				if toolsOpen {
					arrow = icon.ChevronDown
				}
				ui.Column(c.Key(groupKey)).FillWidth().MinWidth(0).Gap(4).Children(func() {
					kit.Button(c, label, kit.ButtonProps{Key: "tools", Kind: kit.Ghost, Icon: arrow, OnClick: func() {
						if !valid() {
							return
						}
						p.process.remember(id)
						p.process.remember(toolsKey)
						p.process.tools[toolsKey] = !p.process.tools[toolsKey]
					}}).Label("Toggle process tools " + id + " " + groupKey).Height(workspaceNavigationRowHeight).Expanded(toolsOpen).AlignSelf(ui.Start)
					if !toolsOpen {
						return
					}
					for _, callID := range calls {
						call, shown := p.transcriptBlocks[callID]
						tool, known := p.transcriptTools[callID]
						if shown && known {
							p.buildWorkspaceToolBlock(c.Key(callID), transcriptRow(call), tool, p.transcriptBinding())
						}
					}
				})
				i = end
			}
			if last > 0 {
				ui.Row(c.Key("pages")).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
					kit.IconButton(c, icon.ChevronLeft, "Previous process records "+id, kit.IconButtonProps{Key: "previous", Disabled: start == 0, OnClick: func() {
						if valid() {
							p.shiftWorkspaceProcessPage(id, scope, -1)
						}
					}})
					ui.Text(c, fmt.Sprintf("%d / %d", page+1, last+1)).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
					kit.IconButton(c, icon.ChevronRight, "Next process records "+id, kit.IconButtonProps{Key: "next", Disabled: to == len(group.entries), OnClick: func() {
						if valid() {
							p.shiftWorkspaceProcessPage(id, scope, 1)
						}
					}})
				})
			}
		})
	})
}
