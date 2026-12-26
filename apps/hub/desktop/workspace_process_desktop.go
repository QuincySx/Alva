//go:build desktop

package hubdesktop

import (
	"fmt"
	"math"
	"strconv"
	"time"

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
	// span is the attempt's committed start→Completed; timed marks the
	// attempt's last process, the one that shows it.
	span  product.TimeSpan
	timed bool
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
		current.status, current.span = b.AttemptStatus, b.AttemptSpan
	}
	// The attempt's elapsed time belongs to its last process, the one above
	// its reply; an earlier one of the same attempt shows only the state.
	lastRun := map[string]*workspaceProcessGroup{}
	for _, run := range runs {
		lastRun[run.attempt] = run
	}
	for _, run := range runs {
		run.timed = lastRun[run.attempt] == run
	}
	state.groups = map[string]*workspaceProcessGroup{}
	state.rowGroups = map[string]string{}
	claimed := map[string]bool{}
	for _, run := range runs {
		if len(run.entries) == 0 {
			continue
		}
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

// workspaceProcessLabel is the process summary: the attempt's actual state
// and, once it ended, its committed elapsed time (on the attempt's last
// process only). Without both commit times the state word stands alone.
func workspaceProcessLabel(group *workspaceProcessGroup) string {
	elapsed := ""
	if d, known := group.span.Duration(); known && group.timed {
		elapsed = workspaceElapsed(d)
	}
	with := func(state string) string {
		if elapsed == "" {
			return state
		}
		return state + " · " + elapsed
	}
	switch group.status {
	case product.BlockStatusRunning:
		return "执行过程"
	case product.BlockStatusCompleted:
		if elapsed != "" {
			return "工作了 " + elapsed
		}
		return "已完成"
	case product.BlockStatusFailed:
		return with("执行失败")
	case product.BlockStatusCancelled:
		return with("已停止")
	case product.BlockStatusInterrupted:
		return with("执行已中断")
	case product.BlockStatusWaiting:
		return "等待处理"
	default:
		return "执行过程"
	}
}

// workspaceElapsed is a process's elapsed time: 12s, 1m 26s, 1h 2m.
func workspaceElapsed(d time.Duration) string {
	if d < time.Second {
		return "<1s"
	}
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m " + strconv.Itoa(int(d%time.Minute/time.Second)) + "s"
	}
	return strconv.Itoa(int(d/time.Hour)) + "h " + strconv.Itoa(int(d%time.Hour/time.Minute)) + "m"
}

// workspaceCallDuration is one call's duration: 0.4s, 1.0s, 12s, 1m 26s.
func workspaceCallDuration(d time.Duration) string {
	switch {
	case d < 100*time.Millisecond:
		return "<0.1s"
	case d < 10*time.Second:
		return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
	}
	return workspaceElapsed(d)
}

// workspaceToolGroupLabel counts a run of calls and its failures; a run cut by
// paging or a missing Turn start says it counts only this page.
func workspaceToolGroupLabel(calls, failures int, page bool) string {
	label := strconv.Itoa(calls) + " 次调用"
	if page {
		label = "本页 " + label
	}
	if failures > 0 {
		label += " · " + strconv.Itoa(failures) + " 次失败"
	}
	return label
}

func (p *NativePage) buildWorkspaceProcess(c *ui.Context, id string, options *markdown.Options) {
	state := p.syncWorkspaceProcess()
	group := state.groups[id]
	if group == nil || len(group.entries) == 0 {
		return
	}
	scope := state.scope
	border := c.Theme().Border
	valid := func() bool { return p.toolScope() == scope && p.process.groups[id] != nil }
	open := state.expanded[id]
	chevron := "chevron-right"
	if open {
		chevron = "chevron-down"
	}
	summary := workspaceProcessLabel(group)
	if !open && len(group.entries) > 0 {
		summary += fmt.Sprintf(" · %d 步", len(group.entries))
	}
	ui.Column(c.Key(id)).Label("Execution process " + id).FillWidth().MinWidth(0).Gap(4).Children(func() {
		ui.Row(c.Key("summary-row")).FillWidth().AlignItems(ui.Center).Children(func() {
			t := c.Theme()
			summaryColor := t.TextMuted
			stateIcon := ""
			switch group.status {
			case product.BlockStatusFailed:
				summaryColor, stateIcon = t.Danger, "triangle-alert"
			case product.BlockStatusWaiting:
				summaryColor, stateIcon = t.Warning, "clock"
			case product.BlockStatusCancelled, product.BlockStatusInterrupted:
				summaryColor, stateIcon = t.TextMuted.Alpha(.85), "square"
			}
			trigger := ui.ButtonBase(c.Key("summary")).Label("Toggle execution process "+id).
				Height(22).Padding(0, 6).Gap(4).Radius(6).
				AlignItems(ui.Center).Justify(ui.Start).AlignSelf(ui.Start).
				Background(ui.Transparent).TextColor(summaryColor).
				Expanded(open).OnClick(func() {
				if !valid() {
					return
				}
				p.process.remember(id)
				p.process.expanded[id] = !p.process.expanded[id]
			})
			if trigger.Pressed() {
				trigger.Background(workspacePalette(c).hover)
			} else if trigger.Hovered() || trigger.FocusVisible() {
				trigger.Background(workspacePalette(c).subtle)
			}
			trigger.Children(func() {
				if group.status == product.BlockStatusRunning {
					reduced := p.reducedMotion(c)
					dotColor := t.Accent
					ui.Box(c.Key("activity")).Label("Process activity").Role(ui.RoleProgress).Size(10, 10).Shrink(0).Draw(func(paint *ui.Painter, r ui.Rect) {
						alpha := float32(1)
						if !reduced {
							phase := float64(paint.Now().UnixMilli()%1600) * 2 * math.Pi / 1600
							alpha = .66 + .34*float32(math.Cos(phase))
							paint.After(60 * time.Millisecond)
						}
						paint.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 2, W: 6, H: 6}, dotColor.Alpha(alpha), 3)
					})
				} else if stateIcon != "" {
					ui.Icon(c, workspaceIcon(stateIcon)).Size(12, 12).TextColor(summaryColor).Shrink(0)
				}
				ui.Text(c, summary).FontSize(12).FontFeatures("tnum").TextColor(summaryColor).SingleLine()
				ui.Icon(c, workspaceIcon(chevron)).Size(14, 14).TextColor(t.TextMuted).Shrink(0)
			})
		})
		if !open {
			return
		}
		ui.Column(c.Key("contents")).Label("Execution process contents " + id).FillWidth().MinWidth(0).Padding(2, 0, 6, 18).Gap(4).
			DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
				painter.Fill(ui.Rect{X: bounds.X + 6, Y: bounds.Y, W: 1, H: max(0, bounds.H-6)}, border.Alpha(.55), 0)
			}).Children(func() {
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
				label := workspaceToolGroupLabel(len(calls), failures, group.partial || last > 0)
				groupKey := calls[0]
				toolsKey := id + "/tools/" + groupKey
				buildCalls := func() {
					for _, callID := range calls {
						call, shown := p.transcriptBlocks[callID]
						tool, known := p.transcriptTools[callID]
						if shown && known {
							p.buildWorkspaceToolBlock(c.Key(callID), transcriptRow(call), tool, p.transcriptBinding())
						}
					}
				}
				if len(calls) == 1 {
					// A lone call is its own disclosure: a「1 次调用」group
					// would only add a click. An opened call keeps its group
					// open, so a later call joining the run never hides it.
					if p.toolBlocks.expanded[groupKey] && !state.tools[toolsKey] {
						state.remember(id)
						state.remember(toolsKey)
						state.tools[toolsKey] = true
					}
					ui.Column(c.Key(groupKey)).FillWidth().MinWidth(0).Children(buildCalls)
					i = end
					continue
				}
				toolsOpen := state.tools[toolsKey]
				arrow := icon.ChevronRight
				if toolsOpen {
					arrow = icon.ChevronDown
				}
				ui.Column(c.Key(groupKey)).FillWidth().MinWidth(0).Gap(4).Children(func() {
					kit.Button(c, label, kit.ButtonProps{Key: "tools", Kind: kit.Ghost, Icon: icon.Code, TrailingIcon: arrow, OnClick: func() {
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
					ui.Column(c.Key("calls")).Label("Process calls "+id+" "+groupKey).FillWidth().MinWidth(0).Padding(0, 0, 0, 8).Children(buildCalls)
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
