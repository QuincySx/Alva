//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) bindWorkspaceActivityPanel() workspacePanel {
	return workspacePanel{
		entries: []workspacePanelEntry{
			{kind: "processes", title: "后台进程", icon: icon.Terminal},
			{kind: "agents", title: "后台 Agent", icon: icon.Agent},
		},
		views: []workspacePanelView{
			{kind: "command-output", icon: "terminal", reader: true, build: p.buildWorkspaceCommandOutput},
			{kind: "processes", icon: "terminal", load: p.loadWorkspaceResourceActivity, tick: p.pollWorkspaceResourceActivity, match: sameWorkspacePanelKind,
				build: func(c *ui.Context, tab *hub.WorkspaceTab) {
					p.buildWorkspaceResourceActivity(c, tab, p.buildWorkspaceResourceProcesses)
				}},
			{kind: "agents", icon: "bot", load: p.loadWorkspaceResourceActivity, tick: p.pollWorkspaceResourceActivity, match: sameWorkspacePanelKind,
				build: func(c *ui.Context, tab *hub.WorkspaceTab) {
					p.buildWorkspaceResourceActivity(c, tab, p.buildWorkspaceResourceAgents)
				}},
		},
		stop: func() { p.resources.activity = workspaceResourceActivity{} },
	}
}

type workspaceResourceActivity struct {
	snapshot product.SessionActivity
	read     func(context.Context) (product.SessionActivity, error)
	readAt   time.Time
	loading  bool
	problem  string
	expanded string
	checks   workspaceCheckOptions
	command  string
}

func (p *NativePage) pollWorkspaceResourceActivity(tab *hub.WorkspaceTab) {
	if time.Since(p.resources.activity.readAt) >= runtimeRefreshInterval {
		p.loadWorkspaceResourceActivity(tab)
	}
}

func (p *NativePage) loadWorkspaceResourceActivity(tab *hub.WorkspaceTab) {
	activity := &p.resources.activity
	if activity.loading {
		return
	}
	activity.loading = true
	ctx, cancel := context.WithCancel(p.ctx)
	p.resources.cancel = cancel
	session, epoch, tabID := p.selected, p.resources.epoch, tab.ID
	branch := p.detail.Session.ActiveBranchID
	checks := activity.checks
	refreshChecks := tab.Kind == "processes" && (checks.branch != branch || time.Since(checks.observed) > 10*time.Second)
	if activity.read == nil {
		activity.read = p.api().ObserveSessionActivity(session)
	}
	read := activity.read
	go func() {
		defer cancel()
		snapshot, err := read(ctx)
		if refreshChecks && err == nil {
			settings, settingsErr := p.api().EffectiveSettings(ctx, session)
			checks = availableWorkspaceChecks(branch, settings, settingsErr)
		}
		slices.SortStableFunc(snapshot.Agents, func(a, b product.Subagent) int {
			return workspaceActivityAgentPriority(a) - workspaceActivityAgentPriority(b)
		})
		p.dispatch(func() {
			current := p.workspaceActiveResource()
			if p.selected != session || p.resources.epoch != epoch || current == nil || current.ID != tabID {
				return
			}
			p.resources.cancel = nil
			activity.loading, activity.readAt = false, time.Now()
			if err != nil {
				activity.snapshot = product.SessionActivity{}
				activity.problem = workspaceResourceProblem(err, "无法读取会话活动：")
				return
			}
			activity.snapshot, activity.problem = snapshot, ""
			if refreshChecks && p.detail.Session.ActiveBranchID == branch {
				if activity.checks.branch != branch {
					activity.command = ""
				}
				activity.checks = checks
			}
		})
	}()
}

func (p *NativePage) buildWorkspaceResourceActivity(c *ui.Context, tab *hub.WorkspaceTab, build func(*ui.Context, product.SessionActivity)) {
	activity := &p.resources.activity
	ui.Scroll(c.Key(tab.ID)).Label(tab.Title).TrackScroll(p.workspaceResourceSession().scroll[tab.ID]).Grow(1).MinHeight(0).FillWidth().Padding(12).Gap(8).Children(func() {
		if activity.problem != "" {
			workspaceActivityStatus(c, "problem", activity.problem)
			return
		}
		if activity.readAt.IsZero() {
			workspaceActivityStatus(c, "loading", "正在读取"+tab.Title+"…")
			return
		}
		build(c, activity.snapshot)
	})
}

func workspaceActivityStatus(c *ui.Context, key, text string) {
	kit.Text(c, text, kit.TextProps{Key: key, Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Role(ui.RoleStatus)
}

func (p *NativePage) buildWorkspaceResourceAgents(c *ui.Context, snapshot product.SessionActivity) {
	now := time.Now()
	if root := snapshot.Root; root != nil {
		kit.Text(c, "本会话", kit.TextProps{Key: "root-label", Role: kit.RoleCaption, Strong: true})
		state := "运行中"
		if root.NativeSessionID == "" {
			state = "正在准备"
		}
		if root.ExecutionID != "" && p.stopRequests[snapshot.SessionID] == root.ExecutionID {
			state = "正在停止"
		}
		origin := workspaceActivityOrigin(root.TurnSequence, root.EngineID)
		detail := runtimeElapsed(root.StartedAt, now)
		p.buildWorkspaceActivityRow(c, "root\x00"+root.ExecutionID, root.Title, joinFacts(state, origin), detail, icon.Agent, nil)
	}
	if snapshot.AgentProblem != "" {
		workspaceActivityStatus(c, "problem", "部分后台 Agent 状态读取失败："+snapshot.AgentProblem)
	} else if !snapshot.AgentsReported {
		workspaceActivityStatus(c, "coverage", "部分后台 Agent 状态未提供。")
	}
	if len(snapshot.Agents) == 0 {
		if snapshot.AgentsReported && snapshot.AgentProblem == "" {
			workspaceActivityStatus(c, "empty", "此会话没有正在运行的后台 Agent。")
		}
		return
	}
	running := 0
	type agentSource struct{ engine, branch, native string }
	childTitles := make(map[agentSource]string)
	for _, row := range snapshot.Agents {
		if workspaceActivityAgentPriority(row) == 0 {
			running++
		}
		if row.ChildSessionID == "" || row.ChildSessionID == row.ParentNativeID {
			continue
		}
		if root := snapshot.Root; root != nil && row.EngineID == root.EngineID && row.ChildSessionID == root.NativeSessionID {
			continue
		}
		title := row.Task
		if title == "" {
			title = row.ChildSessionID
		}
		childTitles[agentSource{row.EngineID, row.BranchID, row.ChildSessionID}] = title
	}
	if snapshot.AgentsReported || running > 0 {
		workspaceActivityStatus(c, "count", fmt.Sprintf("%d 个子 Agent 正在运行", running))
	}
	for _, row := range snapshot.Agents {
		title := row.Task
		if title == "" {
			title = "子智能体"
		}
		state := subagentStateText(row.State)
		if state == "" {
			state = "状态未提供"
		}
		if row.State == product.SubagentWaiting && len(row.Pending) == 0 {
			state = "等待处理"
		}
		origin := workspaceActivityOrigin(row.TurnSequence, row.EngineID)
		facts := []string{row.Activity}
		if parent := childTitles[agentSource{row.EngineID, row.BranchID, row.ParentNativeID}]; parent != "" && row.ParentNativeID != row.ChildSessionID {
			facts = append(facts, "上级 Agent："+parent)
		}
		if pending := len(row.Pending); pending > 0 {
			facts = append(facts, fmt.Sprintf("待处理请求 %d 项", pending))
		}
		if elapsed, ok := row.Elapsed(now); ok {
			facts = append(facts, runtimeDuration(elapsed))
		}
		if row.Usage {
			facts = append(facts, fmt.Sprintf("输入 %d token · 输出 %d token", row.InputTokens, row.OutputTokens))
		}
		var actions func()
		if target, ok := row.ActivityTarget(); ok && target.SessionID == p.selected && p.resources.popout == "" && p.api().SubagentTranscripts() != nil {
			epoch := p.resources.epoch
			actions = func() {
				ui.Row(c.Key("inspect")).Gap(4).Children(func() {
					workspaceFileIconButton(c, icon.Chat, "查看子任务对话", kit.IconButtonProps{Key: "conversation", OnClick: func() { p.inspectActivityAgent(row, epoch, false) }})
					workspaceFileIconButton(c, icon.Activity, "查看子任务轨迹", kit.IconButtonProps{Key: "trace", OnClick: func() { p.inspectActivityAgent(row, epoch, true) }})
				})
			}
		}
		p.buildWorkspaceActivityRow(c, row.Key, title, joinFacts(state, origin), joinFacts(facts...), icon.Agent, actions)
	}
}

// A session activity row can be from an older turn or a nested child
// outside the current transcript window. Use the latest verified link
// chain in this observation, independently of the current turn's panel.
func (p *NativePage) inspectActivityAgent(observed product.Subagent, epoch uint64, trace bool) {
	target, ok := observed.ActivityTarget()
	a := &p.resources.activity
	if !ok || p.resources.epoch != epoch || a.expanded != observed.Key || target.SessionID != p.selected || a.snapshot.SessionID != p.selected {
		return
	}
	owner := p
	if p.dockParent != nil {
		owner = p.dockParent
	}
	if owner.selected != p.selected || owner.detail.Session.ID != p.selected || owner.subagents.session != p.selected {
		return
	}
	for _, row := range a.snapshot.Agents {
		if row.Key != observed.Key || row.ChildSessionID != observed.ChildSessionID {
			continue
		}
		fresh, ok := row.ActivityTarget()
		if !ok || !sameTraceTarget(target, fresh) {
			return
		}
		// Only the currently owned live row can carry a stop action.
		row.CanStop = false
		for _, live := range owner.subagentPanel().Runs {
			if live.ParentNativeID == row.ParentNativeID && live.CallID == row.CallID && live.ChildSessionID == row.ChildSessionID {
				row.Key, row.CanStop = live.Key, live.CanStop
				break
			}
		}
		if trace {
			owner.revealTrace(fresh, 0, product.TraceHint{}, false)
			return
		}
		owner.showWorkspaceSubagent(row)
		return
	}
}

func workspaceActivityAgentPriority(row product.Subagent) int {
	if row.State == product.SubagentRunning || row.State == product.SubagentWaiting && row.Live {
		return 0
	}
	switch row.State {
	case product.SubagentCompleted, product.SubagentFailed, product.SubagentStopped:
		return 2
	}
	return 1
}

func workspaceActivityOrigin(turn uint64, engineID string) string {
	name := hub.LocalEngineName(engineID)
	if turn == 0 {
		return name
	}
	return joinFacts(fmt.Sprintf("第 %d 轮", turn), name)
}

func workspaceProcessRunning(job product.SessionProcess) bool {
	status := job.Job.Status
	return !status.Reaped && (status.Task.Status == agentabi.TaskPending || status.Task.Status == agentabi.TaskRunning)
}

func (p *NativePage) buildWorkspaceResourceProcesses(c *ui.Context, snapshot product.SessionActivity) {
	p.buildWorkspaceChecks(c, snapshot.SessionID)
	if snapshot.ProcessProblem != "" {
		workspaceActivityStatus(c, "problem", "部分后台进程状态读取失败："+snapshot.ProcessProblem)
	} else if !snapshot.ProcessesReported {
		workspaceActivityStatus(c, "coverage", "部分后台进程状态未提供。")
	}
	if len(snapshot.Processes) == 0 {
		if snapshot.ProcessesReported && snapshot.ProcessProblem == "" {
			workspaceActivityStatus(c, "empty", "此会话没有已记录的后台进程。")
		}
		return
	}
	type processGroup struct {
		key, title, child string
		jobs              []product.SessionProcess
	}
	groups := []processGroup{{key: "main", title: "本会话"}}
	childGroups := make(map[string]int)
	sourceNames := make(map[string]int)
	running := 0
	for _, job := range snapshot.Processes {
		index := 0
		if job.ChildSessionID != "" {
			key := job.BranchID + "\x00" + job.ChildSessionID
			var found bool
			index, found = childGroups[key]
			if !found {
				index = len(groups)
				childGroups[key] = index
				sourceNames[job.ChildTask]++
				groups = append(groups, processGroup{key: key, title: job.ChildTask, child: job.ChildSessionID})
			}
		}
		groups[index].jobs = append(groups[index].jobs, job)
		if workspaceProcessRunning(job) {
			running++
		}
	}
	if snapshot.ProcessesReported || running > 0 {
		workspaceActivityStatus(c, "count", fmt.Sprintf("%d 项运行中", running))
	}
	now := time.Now()
	for _, group := range groups {
		if len(group.jobs) == 0 {
			continue
		}
		ui.Column(c.Key(group.key)).FillWidth().MinWidth(0).Gap(4).Children(func() {
			title, hint := group.title, group.title
			if group.child != "" {
				if title == "" {
					title = "子 Agent " + group.child
					hint = title
				} else {
					hint = joinFacts(title, group.child)
					if sourceNames[title] > 1 || title == groups[0].title {
						title = hint
					}
				}
			}
			kit.Text(c, title, kit.TextProps{Key: "source", Role: kit.RoleCaption, Strong: true}).Tooltip(hint)
			for _, job := range group.jobs {
				p.buildWorkspaceResourceProcess(c, job, now)
			}
		})
	}
}

func (p *NativePage) buildWorkspaceResourceProcess(c *ui.Context, job product.SessionProcess, now time.Time) {
	status := job.Job.Status
	task := status.Task
	running := workspaceProcessRunning(job)
	state := runtimeShellBadge(product.RuntimeShellJob{State: task.Status, Running: running, ExitCode: status.ExitCode}).text
	if !running && !status.Reaped {
		state = "清理未完成"
	}
	duration := ""
	if task.StartedAt != nil {
		if task.EndedAt != nil {
			duration = runtimeDuration(task.EndedAt.Sub(*task.StartedAt))
		} else if running {
			duration = runtimeElapsed(*task.StartedAt, now)
		}
	}
	output := fmt.Sprintf("已记录 %d 帧输出", job.Job.Frames)
	if status.OutputComplete {
		output += " · 采集结束"
	}
	key := job.BranchID + "\x00" + job.NativeSessionID + "\x00" + task.ID
	var actions func()
	if tab, ok := job.OutputTab(); ok {
		id, epoch := p.selected, p.resources.epoch
		actions = func() {
			workspaceFileIconButton(c, icon.Terminal, "查看进程输出", kit.IconButtonProps{Key: "output", OnClick: func() {
				if p.selected == id && p.resources.epoch == epoch && p.resources.activity.expanded == key {
					p.openToolResource(tab)
				}
			}})
		}
	}
	p.buildWorkspaceActivityRow(c, key, "后台进程 "+task.ID, joinFacts(state, duration), output, icon.Terminal, actions)
}

func (p *NativePage) buildWorkspaceActivityRow(c *ui.Context, key, title, summary, detail string, glyph icon.Name, actions func()) {
	activity := &p.resources.activity
	expandable := detail != "" || actions != nil
	open := expandable && key == activity.expanded
	ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(4).Children(func() {
		arrow := icon.ChevronRight
		if open {
			arrow = icon.ChevronDown
		}
		var toggle, disclosure func()
		if expandable {
			disclosure = func() { kit.Icon(c, arrow, kit.IconProps{Tone: kit.ToneSecondary, Key: "disclosure"}) }
			toggle = func() {
				if open {
					activity.expanded = ""
					return
				}
				activity.expanded = key
			}
		}
		kit.ListRow(c, title, kit.ListRowProps{Key: "activity", Description: summary, Selected: open,
			Leading:  func() { kit.Icon(c, glyph, kit.IconProps{Tone: kit.ToneSecondary, Key: "icon"}) },
			Trailing: disclosure,
			OnClick:  toggle}).Expanded(open).Tooltip(title)
		if open && detail != "" {
			kit.Text(c, detail, kit.TextProps{Key: "activity-detail", Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Padding(4, 8)
		}
		if open && actions != nil {
			actions()
		}
	})
}
