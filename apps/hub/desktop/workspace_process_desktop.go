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
)

const workspaceProcessPageSize = 32
const workspaceProcessStateLimit = 256

type workspaceProcessGroup struct {
	turn, attempt                     string
	entries                           []string
	status                            product.BlockStatus
	partial, beforeReply              bool
	failures, denied, reads, commands int
	// span is the attempt's committed start→Completed; timed marks the
	// attempt's last process, the one that shows it.
	span  product.TimeSpan
	timed bool
}
type workspaceProcessState struct {
	scope      workspaceToolScope
	expandAll  bool
	groups     map[string]*workspaceProcessGroup
	rowGroups  map[string]string
	expanded   map[string]bool
	anchors    map[string]string
	remembered []string
}

// Keep a view default instead of allocating an expansion entry per record.
// Individual disclosures can still override it in either direction.
func (s *workspaceProcessState) open(id string) bool {
	if v, ok := s.expanded[id]; ok {
		return v
	}
	return s.expandAll
}

func (p *NativePage) setProcessExpansion(expand bool) {
	state := p.syncWorkspaceProcess()
	state.expandAll = expand
	clear(state.expanded)

	// The tool state is also used by child conversations. Leave their choices
	// alone, and keep the current page anchors when changing display mode.
	tools := p.syncToolBlocks()
	for id := range p.transcriptTools {
		delete(tools.expanded, id)
	}
}

func (p *NativePage) syncWorkspaceProcess() *workspaceProcessState {
	if p.process.groups == nil || p.process.scope != p.toolScope() {
		p.process = workspaceProcessState{scope: p.toolScope(), groups: map[string]*workspaceProcessGroup{}, rowGroups: map[string]string{}, expanded: map[string]bool{}, anchors: map[string]string{}}
	}
	return &p.process
}

// Bound the retained disclosure and paging choices across history changes.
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
		// Public progress stays in reading order, even with tools collapsed.
		if b.TurnID == "" || b.Kind != product.BlockKindTool {
			if current != nil && b.Kind == product.BlockKindReply && b.Phase != engine.MessageCommentary && current.turn == b.TurnID && current.attempt == b.AttemptID {
				current.beforeReply = true
			}
			current = nil
			continue
		}
		if current == nil || current.turn != b.TurnID || current.attempt != b.AttemptID {
			current = &workspaceProcessGroup{turn: b.TurnID, attempt: b.AttemptID, partial: !inputs[b.TurnID]}
			runs = append(runs, current)
		}
		current.entries = append(current.entries, b.ID)
		if b.DeniedByUser {
			current.denied++
		} else if b.Status == product.BlockStatusFailed {
			current.failures++
		} else if b.Status == product.BlockStatusCompleted && b.Tool != nil {
			switch b.Tool.Kind {
			case engine.ToolRead:
				current.reads++
			case engine.ToolCommand:
				current.commands++
			}
		}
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

// Derive a stable summary from public call metadata, never from output text.
func (p *NativePage) processSummary(g *workspaceProcessGroup) (label, duration string) {
	count := len(g.entries)
	label = workspaceToolGroupLabel(count, g.failures, g.partial)
	if g.denied > 0 {
		label += " · 已拒绝 " + strconv.Itoa(g.denied) + " 次"
	}
	if g.status != product.BlockStatusCompleted {
		return workspaceProcessLabel(g) + " · " + label, ""
	}
	if d, ok := g.span.Duration(); ok && g.timed {
		duration = "·  本轮 " + workspaceElapsed(d)
	}
	if g.partial || g.reads+g.commands != count {
		return
	}
	if count == 1 && g.reads == 1 {
		b := p.transcriptBlocks[g.entries[0]]
		if b.Tool != nil && b.Tool.Path != "" {
			_, title := toolBlockSummary(b, *b.Tool, p.workspaceToolRoot())
			return "已" + title, duration
		}
	}
	if g.reads > 0 {
		label = fmt.Sprintf("读取文件 %d 次", g.reads)
	}
	if g.commands > 0 {
		cmd := fmt.Sprintf("执行 %d 条命令", g.commands)
		if g.reads == 0 {
			return cmd, duration
		}
		label += "，" + cmd
	}
	return
}

func (p *NativePage) buildWorkspaceProcess(c *ui.Context, id string) {
	state := p.syncWorkspaceProcess()
	group := state.groups[id]
	if group == nil || len(group.entries) == 0 {
		return
	}
	scope := state.scope
	border := c.Theme().Border
	valid := func() bool { return p.toolScope() == scope && p.process.groups[id] != nil }
	open := state.open(id)
	chevron := "chevron-right"
	if open {
		chevron = "chevron-down"
	}
	summary, duration := p.processSummary(group)
	var bottom float32
	if group.beforeReply {
		// The conversation list already inserts the reading paragraph gap.
		_, gap, _ := p.readingPreferences().ReadingMetrics()
		bottom = max(0, 14-gap)
		if open {
			bottom += 8
		}
	}
	ui.Column(c.Key(id)).Label("Execution process "+id).FillWidth().MinWidth(0).Padding(0, 0, bottom, 0).Gap(6).Children(func() {
		ui.Row(c.Key("summary-row")).FillWidth().AlignItems(ui.Center).Children(func() {
			t := c.Theme()
			summaryColor := t.TextMuted.Mix(t.Surface, .055)
			stateIcon := ""
			if group.reads == len(group.entries) {
				stateIcon = "file-text"
			}
			switch group.status {
			case product.BlockStatusFailed:
				summaryColor, stateIcon = t.Danger, "triangle-alert"
			case product.BlockStatusWaiting:
				summaryColor, stateIcon = t.Warning, "clock"
			case product.BlockStatusCancelled, product.BlockStatusInterrupted:
				summaryColor, stateIcon = t.TextMuted.Alpha(.85), "square"
			}
			trigger := ui.ButtonBase(c.Key("summary")).Label("Toggle execution process "+id).
				Height(26).MinWidth(0).MaxWidthPercent(100).Padding(0, 6, 0, 0).Gap(6).Radius(6).
				AlignItems(ui.Center).Justify(ui.Start).AlignSelf(ui.Start).
				Background(ui.Transparent).TextColor(summaryColor).
				Expanded(open).OnClick(func() {
				if !valid() {
					return
				}
				p.process.remember(id)
				p.process.expanded[id] = !open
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
					ui.Icon(c, workspaceIcon(stateIcon)).Size(14, 14).TextColor(summaryColor).Shrink(0)
				} else {
					kit.Icon(c, icon.Terminal, kit.IconProps{Small: true}).Size(14, 14).TextColor(summaryColor).Shrink(0)
				}
				titleColor := summaryColor
				if group.status == product.BlockStatusCompleted && (open || trigger.Hovered() || trigger.FocusVisible()) {
					titleColor = t.Text
				}
				ui.Text(c, summary).FontSize(13.5).FontWeight(500).FontFeatures("tnum").TextColor(titleColor).SingleLine().TruncateMiddle().MinWidth(0).Shrink(1)
				if duration != "" {
					ui.Text(c, duration).FontSize(12).FontFeatures("tnum").TextColor(summaryColor).MarginStart(3).SingleLine().Shrink(0)
				}
				ui.Icon(c, workspaceIcon(chevron)).Size(12, 12).TextColor(t.TextMuted).Shrink(0)
			})
		})
		if !open {
			return
		}
		ui.Column(c.Key("contents")).Label("Execution process contents "+id).FillWidth().MinWidth(0).Padding(1, 0, 1, 14).Gap(3).
			DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
				painter.Fill(ui.Rect{X: bounds.X + 6, Y: bounds.Y, W: 1, H: bounds.H}, border.Alpha(.7), 0)
			}).Children(func() {
			start := workspaceProcessStart(group.entries, state.anchors[id])
			state.anchors[id] = group.entries[start]
			from, to := start, min(start+workspaceProcessPageSize, len(group.entries))
			last := (len(group.entries) - 1) / workspaceProcessPageSize
			page := start / workspaceProcessPageSize

			for _, callID := range group.entries[from:to] {
				call, shown := p.transcriptBlocks[callID]
				tool, known := p.transcriptTools[callID]
				if shown && known {
					p.buildWorkspaceToolBlock(c.Key(callID), transcriptRow(call), tool, p.transcriptBinding())
				}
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
