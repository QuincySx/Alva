// INPUT: product.HubService RuntimeCount/RuntimeSnapshot/RuntimeAction read on the page's existing poll, the workspace shell, sub-agent view and Settings navigation, Alva Kit components and design tokens
// OUTPUT: The sidebar 运行状态 indicator, the 运行状态 main view (58: stoppable tasks, sub-agents and background commands; engines, MCP servers and background work; 58c empty states) and the 58b stop-task confirmation
// POS: [L7 Hub UI] Observation only: opening, refreshing or leaving the view stops nothing; only 停止/停用 call the product, and a stop shows 已停止 only after the owner's real cleanup
//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/egoist/mygo/ui"
)

// runtimeStatusPane is the pane name of the 运行状态 view.
const runtimeStatusPane = "runtime"

// runtimeRefreshInterval spaces the view's snapshot reads on the existing
// poll; the indicator's in-memory count follows every poll.
const runtimeRefreshInterval = time.Second

// runtimeRevealWindow bounds how long a navigation keeps looking for the
// sub-agent, tool call or request it should land on.
const runtimeRevealWindow = 10 * time.Second

// workspaceRuntimeReveal is where an 打开 lands once the conversation loaded.
type workspaceRuntimeReveal struct {
	session, child, call string
	interaction          bool
	generation           uint64
	at                   time.Time
}

// workspaceRuntimeState is confined to the UI thread like NativePage.
type workspaceRuntimeState struct {
	count    int
	counting bool
	snapshot product.RuntimeSnapshot
	loaded   bool
	loading  bool
	readAt   time.Time
	problem  string
	epoch    uint64
	// stopping holds rows whose stop or disable is joining its owner.
	stopping map[string]bool
	// actionProblem is the last failed stop or disable.
	actionProblem string
	// confirm opens 58b for confirmTurn.
	confirm     bool
	confirmTurn product.RuntimeTurn
	reveal      workspaceRuntimeReveal
}

// openRuntimeStatus replaces the main area with the view and reads it now.
func (p *NativePage) openRuntimeStatus() {
	p.setPane(runtimeStatusPane)
	p.refreshRuntimeStatus()
}

func (p *NativePage) closeRuntimeStatus() {
	p.runtimeStatus.confirm = false
	p.setPane("")
}

// pollRuntimeStatus runs on the page's existing poll: the indicator's count
// from memory, the open view's snapshot at most once a second, and a pending
// 打开 landing. Leaving the view stops its reads.
func (p *NativePage) pollRuntimeStatus() {
	v := &p.runtimeStatus
	p.observeRuntimeReveal()
	if !v.counting {
		v.counting = true
		go func() {
			n := p.Service.RuntimeCount()
			p.dispatch(func() { v.counting, v.count = false, n })
		}()
	}
	if p.pane == runtimeStatusPane && !v.loading && time.Since(v.readAt) >= runtimeRefreshInterval {
		p.refreshRuntimeStatus()
	}
}

func (p *NativePage) refreshRuntimeStatus() {
	v := &p.runtimeStatus
	v.epoch++
	epoch := v.epoch
	v.loading = true
	go func() {
		snapshot, err := p.Service.RuntimeSnapshot(p.ctx)
		p.dispatch(func() {
			if v.epoch != epoch {
				return
			}
			v.loading, v.readAt = false, time.Now()
			if err != nil {
				v.problem = "运行状态读取失败：" + err.Error()
				return
			}
			v.problem, v.snapshot, v.loaded, v.count = "", snapshot, true, snapshot.Count()
		})
	}()
}

// runtimeAct runs one row action off the UI thread; stop/disable keep the row
// busy until the owner returned, then the view reads again.
func (p *NativePage) runtimeAct(kind, id, action, expected string) {
	v := &p.runtimeStatus
	busy := action == product.RuntimeActionStop || action == product.RuntimeActionDisable
	key := kind + "|" + id
	if busy {
		if v.stopping[key] {
			return
		}
		if v.stopping == nil {
			v.stopping = map[string]bool{}
		}
		v.stopping[key] = true
		v.actionProblem = ""
	}
	go func() {
		target, err := p.Service.RuntimeAction(p.ctx, kind, id, action, expected)
		p.dispatch(func() {
			if busy {
				delete(v.stopping, key)
				p.refreshRuntimeStatus()
			}
			if err != nil && !errors.Is(err, product.ErrRuntimeItemGone) {
				if kind == product.RuntimeKindTurn && action == product.RuntimeActionStop && p.stopRequests[id] == expected {
					// Like the conversation's own Stop: the request stays, a retry is offered.
					if p.stopRetry == nil {
						p.stopRetry = make(map[string]bool)
					}
					p.stopRetry[id] = true
				}
				prefix := "操作失败："
				switch action {
				case product.RuntimeActionStop:
					prefix = "停止失败："
				case product.RuntimeActionDisable:
					prefix = "停用失败："
				}
				v.actionProblem = prefix + err.Error()
				return
			}
			if err == nil && !busy {
				p.navigateRuntimeTarget(target)
			}
		})
	}()
}

// navigateRuntimeTarget only navigates: a conversation (and, once it loaded,
// the sub-agent, tool call or waiting request) or a settings category.
func (p *NativePage) navigateRuntimeTarget(target product.RuntimeTarget) {
	if p.pane != runtimeStatusPane {
		return
	}
	switch target.Settings {
	case "":
	case "models":
		if p.Service.Connections != nil {
			p.openConnections()
		}
		return
	default:
		p.openWorkspaceSettingsCategory(target.Settings)
		return
	}
	if target.SessionID == "" {
		return
	}
	interaction := false
	for _, turn := range p.runtimeStatus.snapshot.Turns {
		interaction = interaction || turn.ID == target.SessionID && target.ChildSessionID == "" && target.CallID == "" && turn.State != product.RuntimeTurnWorking
	}
	p.navigateWorkspaceConversationAfter(target.SessionID, func() {
		p.runtimeStatus.reveal = workspaceRuntimeReveal{session: target.SessionID, child: target.ChildSessionID, call: target.CallID, interaction: interaction, generation: p.generation, at: time.Now()}
	})
}

// observeRuntimeReveal lands a navigation on its sub-agent view, the tool
// call that started a shell job or the first waiting request, when the
// conversation holds it; it gives up quietly otherwise.
func (p *NativePage) observeRuntimeReveal() {
	r := &p.runtimeStatus.reveal
	if r.session == "" {
		return
	}
	if p.selected != r.session || p.generation != r.generation || time.Since(r.at) > runtimeRevealWindow || r.child == "" && r.call == "" && !r.interaction {
		*r = workspaceRuntimeReveal{}
		return
	}
	if p.detail.Session.ID != r.session || p.polling || len(p.transcriptRows) == 0 {
		return
	}
	switch {
	case r.child != "":
		for _, row := range p.subagentPanel().Runs {
			if row.ChildSessionID == r.child {
				*r = workspaceRuntimeReveal{}
				p.enterSubagent(row.Key)
				return
			}
		}
	case r.call != "":
		for i, message := range p.transcriptRows {
			if block, ok := p.transcriptBlocks[message.ID]; ok && block.Kind == product.BlockKindTool && strings.HasSuffix(block.ID, "/"+r.call) {
				*r = workspaceRuntimeReveal{}
				p.chat.ScrollToRow(i)
				return
			}
		}
	default:
		if row := p.waitingCardRow(); row >= 0 {
			*r = workspaceRuntimeReveal{}
			p.chat.ScrollToRow(row)
		}
	}
}

// buildRuntimeIndicator is the sidebar's bottom-row entry: an accent pill with
// the number of running tasks and background commands, or only the icon.
func (p *NativePage) buildRuntimeIndicator(c *ui.Context) {
	n := p.runtimeStatus.count
	selected := p.pane == runtimeStatusPane
	if n == 0 {
		kit.IconButton(c, icon.Activity, "运行状态", kit.IconButtonProps{Selected: selected, Key: "runtime-indicator", OnClick: p.openRuntimeStatus})
		return
	}
	label := fmt.Sprintf("运行状态：%d 项运行中", n)
	pl := theme.Of(c)
	kit.Button(c, strconv.Itoa(n), kit.ButtonProps{Kind: kit.Ghost, Icon: icon.Activity, Tooltip: label, Key: "runtime-indicator", OnClick: p.openRuntimeStatus}).
		Selected(selected).Label(label).Height(theme.Space6).Padding(0, theme.Space2).Gap(theme.Space1).Radius(theme.RadiusPill).AlignSelf(ui.Center).
		Background(theme.UI(pl.AccentSoft)).TextColor(theme.UI(pl.Accent))
}

// buildRuntimeHeader is the header row while the view replaces the main area.
func (p *NativePage) buildRuntimeHeader(c *ui.Context) {
	kit.Button(c, "返回工作台", kit.ButtonProps{Kind: kit.Ghost, Icon: icon.ChevronLeft, Key: "runtime-back", OnClick: p.closeRuntimeStatus}).AlignSelf(ui.Center)
}

func runtimeDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + " 秒"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " 分 " + twoDigits(int(d%time.Minute/time.Second)) + " 秒"
	}
	return strconv.Itoa(int(d/time.Hour)) + " 小时 " + twoDigits(int(d%time.Hour/time.Minute)) + " 分"
}

func (p *NativePage) runtimeWorkspaceName(path string) string {
	if path == "" {
		return "私有工作区"
	}
	clean := filepath.Clean(path)
	if p.Service.DataDirectory != "" && filepath.Dir(clean) == filepath.Join(p.Service.DataDirectory, "workspaces") {
		return "私有工作区"
	}
	return filepath.Base(clean)
}

func joinFacts(parts ...string) string {
	kept := parts[:0]
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " · ")
}

func runtimeSummary(s product.RuntimeSnapshot) string {
	turns, jobs := len(s.Turns), 0
	for _, job := range s.ShellJobs {
		if job.Running {
			jobs++
		}
	}
	var running string
	switch {
	case turns > 0 && jobs > 0:
		running = fmt.Sprintf("%d 个任务和 %d 条后台命令正在运行。", turns, jobs)
	case turns > 0:
		running = fmt.Sprintf("%d 个任务正在运行。", turns)
	case jobs > 0:
		running = fmt.Sprintf("%d 条后台命令正在运行。", jobs)
	default:
		return "现在没有正在运行的任务或后台命令。"
	}
	return running
}

// buildRuntimeStatus is the main area of 58/58c.
func (p *NativePage) buildRuntimeStatus(c *ui.Context) {
	v := &p.runtimeStatus
	s := v.snapshot
	ui.Scroll(c.Key("runtime-scroll")).Label("Runtime status").Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c.Key("runtime-body")).FillWidth().Padding(theme.Space6).Gap(theme.Space6).Children(func() {
			ui.Column(c.Key("runtime-title")).FillWidth().Gap(theme.Space1).Padding(0, theme.Space1).Children(func() {
				kit.Text(c, "运行状态", kit.TextProps{Role: kit.RoleHeading, Strong: true, Key: "title"}).Role(ui.RoleHeading).Level(1)
				summary := runtimeSummary(s)
				if !v.loaded {
					summary = "正在读取…"
				}
				kit.Text(c, summary, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "summary"})
				for _, problem := range []string{v.problem, v.actionProblem} {
					if problem != "" {
						kit.Text(c, problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "problem-" + problem}).Role(ui.RoleStatus)
					}
				}
			})
			if !v.loaded {
				return
			}
			ui.Row(c.Key("runtime-columns")).FillWidth().Gap(theme.Space6).AlignItems(ui.Start).Children(func() {
				ui.Column(c.Key("runtime-control")).Label("Runtime stoppable work").Basis(0).Grow(1).MinWidth(0).Gap(theme.Space6).Children(func() {
					p.buildRuntimeTurns(c, s)
					p.buildRuntimeSubagents(c, s)
					p.buildRuntimeShellJobs(c, s)
				})
				ui.Column(c.Key("runtime-system")).Label("Runtime infrastructure").Basis(0).Grow(1).MinWidth(0).Gap(theme.Space6).Children(func() {
					p.buildRuntimeEngines(c, s)
					p.buildRuntimeMCP(c, s)
					p.buildRuntimeBackground(c, s)
				})
			})
		})
	})
}

// runtimeSection is one 58 section: title, count, optional contextual help and the
// bordered list card; a failed read shows the failure, never the empty state.
func runtimeSection(c *ui.Context, key, title, count, note, problem string, empty func(), rows int, content func()) {
	if rows == 0 && count != "" {
		count, note = "0", "" // 58c: an empty section keeps only its title and 0.
	}
	ui.Column(c.Key(key)).Label(title).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Column(c.Key("header")).FillWidth().Gap(theme.Space1).Padding(0, theme.Space1).Children(func() {
			ui.Row(c.Key("title-row")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				kit.Text(c, title, kit.TextProps{Role: kit.RoleSubtitle, Strong: true, SingleLine: true, Key: "title"})
				if count != "" {
					kit.Text(c, count, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "count"})
				}
				if note != "" {
					kit.Help(c, title, note)
				}
			})
		})
		pl := theme.Of(c)
		ui.Column(c.Key("list")).Label(title+" list").FillWidth().Gap(theme.Space1).Padding(theme.Space1).Radius(theme.RadiusCard).
			Background(theme.UI(pl.Surface)).Border(1, theme.UI(pl.Border)).Children(func() {
			if rows == 0 && problem != "" {
				runtimeEmptyRow(c, icon.Warning, "读取失败："+problem, kit.ToneDanger, nil)
				return
			}
			if rows == 0 {
				empty()
				return
			}
			content()
			if problem != "" {
				runtimeEmptyRow(c, icon.Warning, "部分读取失败："+problem, kit.ToneDanger, nil)
			}
		})
	})
}

// runtimeEmptyRow is 58c's one-line empty state with an optional action.
func runtimeEmptyRow(c *ui.Context, glyph icon.Name, text string, tone kit.Tone, action func()) {
	ui.Row(c.Key("empty")).Label(text).FillWidth().MinHeight(theme.ControlHeight).Gap(theme.Space2).Padding(0, theme.Space1, 0, theme.Space3).AlignItems(ui.Center).Children(func() {
		kit.Icon(c, glyph, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "icon"})
		kit.Text(c, text, kit.TextProps{Role: kit.RoleCaption, Tone: tone, Key: "text"}).Grow(1).MinWidth(0)
		if action != nil {
			action()
		}
	})
}

type runtimeBadge struct {
	text string
	tone kit.BadgeTone
}

// runtimeRow is one 58 row: icon, title and status badge, a fact line and a
// meta line indented under the title, and trailing ghost actions.
func runtimeRow(c *ui.Context, key, label string, glyph icon.Name, title string, badge runtimeBadge, fact, meta string, actions func()) {
	ui.Row(c.Key(key)).Label(label).FillWidth().Gap(theme.Space2).Padding(theme.Space2, theme.Space1, theme.Space2, theme.Space3).Radius(theme.RadiusCtrl).AlignItems(ui.Center).Children(func() {
		ui.Column(c.Key("copy")).Grow(1).MinWidth(0).Gap(theme.Space1).Children(func() {
			ui.Row(c.Key("title-row")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				kit.Icon(c, glyph, kit.IconProps{Tone: kit.ToneSecondary, Key: "icon"})
				kit.Text(c, title, kit.TextProps{Strong: true, SingleLine: true, Key: "title"}).Shrink(1).MinWidth(0)
				if badge.text != "" {
					kit.Badge(c, badge.text, kit.BadgeProps{Tone: badge.tone, Key: "status"}).AlignSelf(ui.Center)
				}
			})
			ui.Column(c.Key("lines")).FillWidth().PaddingStart(theme.Space6).Children(func() {
				if fact != "" {
					kit.Text(c, fact, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneText, SingleLine: true, Key: "fact"})
				}
				if meta != "" {
					kit.Text(c, meta, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "meta"})
				}
			})
		})
		if actions != nil {
			actions()
		}
	})
}

// runtimeAction is a row's 28px ghost action named for tests and assistive
// technology apart from the other rows' same-looking buttons.
func runtimeAction(c *ui.Context, key, text, label string, glyph icon.Name, busy, disabled bool, onClick func()) {
	kit.Button(c, text, kit.ButtonProps{Kind: kit.Ghost, Icon: glyph, Busy: busy, Disabled: disabled, Key: key, OnClick: onClick}).
		Label(label).Height(theme.ControlRow).AlignSelf(ui.Center).Shrink(0)
}

func (p *NativePage) runtimeBusy(kind, id string) bool {
	return p.runtimeStatus.stopping[kind+"|"+id]
}

func (p *NativePage) buildRuntimeTurns(c *ui.Context, s product.RuntimeSnapshot) {
	runtimeSection(c, "runtime-turns", "正在运行的任务", strconv.Itoa(len(s.Turns)), "", s.Partial[product.RuntimeSectionTurns],
		func() { runtimeEmptyRow(c, icon.Check, "没有正在运行的任务", kit.ToneSecondary, nil) }, len(s.Turns), func() {
			for _, turn := range s.Turns {
				p.buildRuntimeTurn(c, turn, s.TakenAt)
			}
		})
}

func (p *NativePage) runtimeTurnMeta(turn product.RuntimeTurn) string {
	return joinFacts(p.runtimeWorkspaceName(turn.Workspace), turn.EngineName, turn.ModelID)
}

func runtimeElapsed(start, now time.Time) string {
	if start.IsZero() {
		return ""
	}
	return runtimeDuration(now.Sub(start))
}

func (p *NativePage) buildRuntimeTurn(c *ui.Context, turn product.RuntimeTurn, now time.Time) {
	stopping := p.runtimeBusy(product.RuntimeKindTurn, turn.ID)
	badge := runtimeBadge{"工作中", kit.BadgeAccent}
	waiting := ""
	switch turn.State {
	case product.RuntimeTurnApproval:
		badge = runtimeBadge{"等待批准", kit.BadgeWarning}
		waiting = turn.Waiting
	case product.RuntimeTurnQuestion:
		badge = runtimeBadge{"等你回答", kit.BadgeWarning}
		waiting = turn.Waiting
	}
	if stopping {
		badge = runtimeBadge{"正在停止…", kit.BadgeNeutral}
	}
	elapsed := runtimeElapsed(turn.StartedAt, time.Now())
	if elapsed != "" {
		elapsed = "已运行 " + elapsed
	}
	queued := ""
	if turn.Queued > 0 {
		queued = fmt.Sprintf("排队 %d 条", turn.Queued)
	}
	glyph := icon.Code
	if turn.State != product.RuntimeTurnWorking {
		glyph = icon.Shield
	}
	title := turn.Title
	if title == "" {
		title = "未命名任务"
	}
	runtimeRow(c, "turn-"+turn.ID, "Runtime turn "+title, glyph, title, badge, joinFacts(waiting, elapsed, queued), p.runtimeTurnMeta(turn), func() {
		runtimeAction(c, "open", "打开", "Open runtime turn "+title, "", false, false, func() {
			p.runtimeAct(product.RuntimeKindTurn, turn.ID, product.RuntimeActionOpen, "")
		})
		runtimeAction(c, "stop", "停止", "Stop runtime turn "+title, icon.Stop, stopping, turn.ExecutionID == "", func() {
			p.runtimeStatus.confirmTurn, p.runtimeStatus.confirm = turn, true
		})
	})
}

func (p *NativePage) buildRuntimeSubagents(c *ui.Context, s product.RuntimeSnapshot) {
	runtimeSection(c, "runtime-subagents", "智能体", strconv.Itoa(len(s.Subagents)), "子智能体随所属任务运行；停止其中一个不会停止任务。", s.Partial[product.RuntimeSectionSubagents],
		func() { runtimeEmptyRow(c, icon.Agent, "没有正在运行的智能体", kit.ToneSecondary, nil) }, len(s.Subagents), func() {
			now := time.Now()
			for _, child := range s.Subagents {
				row := child.Row
				task := row.Task
				if task == "" {
					task = "子智能体"
				}
				stopping := p.runtimeBusy(product.RuntimeKindSubagent, child.ID)
				badge := runtimeBadge{"工作中", kit.BadgeAccent}
				activity := "思考中"
				if row.Activity != "" {
					activity = row.Activity
				}
				if row.State == product.SubagentWaiting {
					badge, activity = runtimeBadge{"等待批准", kit.BadgeWarning}, "等待批准"
				}
				if stopping {
					badge = runtimeBadge{"正在停止…", kit.BadgeNeutral}
				}
				tokens := ""
				if row.Usage {
					tokens = subagentTokens(row.Tokens())
				}
				elapsed := runtimeElapsed(row.StartedAt, now)
				runtimeRow(c, "subagent-"+child.ID, "Runtime sub-agent "+task, icon.Agent, task, badge, joinFacts(activity, tokens, elapsed), "来自「"+child.ParentTitle+"」", func() {
					runtimeAction(c, "open", "打开", "Open runtime sub-agent "+task, "", false, false, func() {
						p.runtimeAct(product.RuntimeKindSubagent, child.ID, product.RuntimeActionOpen, "")
					})
					if row.CanStop {
						runtimeAction(c, "stop", "停止", "Stop runtime sub-agent "+task, icon.Stop, stopping, false, func() {
							p.runtimeAct(product.RuntimeKindSubagent, child.ID, product.RuntimeActionStop, child.ExecutionID)
						})
					}
				})
			}
		})
}

func runtimeShellBadge(job product.RuntimeShellJob) runtimeBadge {
	switch {
	case job.Running:
		return runtimeBadge{"运行中", kit.BadgeAccent}
	case job.State == agentabi.TaskCancelled:
		return runtimeBadge{"已停止", kit.BadgeNeutral}
	case job.ExitCode != nil && *job.ExitCode < 0:
		return runtimeBadge{"被终止", kit.BadgeDanger}
	case job.ExitCode != nil && *job.ExitCode == 0:
		return runtimeBadge{"退出码 0", kit.BadgeNeutral}
	case job.ExitCode != nil:
		return runtimeBadge{"退出码 " + strconv.Itoa(*job.ExitCode), kit.BadgeDanger}
	case job.State == agentabi.TaskFailed:
		return runtimeBadge{"失败", kit.BadgeDanger}
	}
	return runtimeBadge{"已退出", kit.BadgeNeutral}
}

func (p *NativePage) buildRuntimeShellJobs(c *ui.Context, s product.RuntimeSnapshot) {
	running := 0
	for _, job := range s.ShellJobs {
		if job.Running {
			running++
		}
	}
	runtimeSection(c, "runtime-shell-jobs", "后台命令", fmt.Sprintf("%d 条运行中", running), "任务结束后继续运行，直到退出或被你停止。", s.Partial[product.RuntimeSectionShellJobs],
		func() { runtimeEmptyRow(c, icon.Terminal, "没有后台命令", kit.ToneSecondary, nil) }, len(s.ShellJobs), func() {
			now := time.Now()
			for _, job := range s.ShellJobs {
				// The owner's status carries no command line; the job is named by its ID.
				title := "后台命令 " + job.JobID
				timing := runtimeElapsed(job.StartedAt, now)
				if !job.Running {
					timing = ""
					if !job.StartedAt.IsZero() && !job.EndedAt.IsZero() {
						timing = "运行 " + runtimeDuration(job.EndedAt.Sub(job.StartedAt)) + "后退出"
					}
				}
				stopping := p.runtimeBusy(product.RuntimeKindShellJob, job.ID)
				badge := runtimeShellBadge(job)
				if stopping {
					badge = runtimeBadge{"正在停止…", kit.BadgeNeutral}
				}
				runtimeRow(c, "shell-"+job.ID, "Runtime shell job "+job.JobID, icon.Terminal, title, badge, "", joinFacts("来自「"+job.SessionTitle+"」", timing), func() {
					runtimeAction(c, "output", "查看输出", "View runtime shell job output "+job.JobID, "", false, false, func() {
						p.runtimeAct(product.RuntimeKindShellJob, job.ID, product.RuntimeActionOpen, "")
					})
					if job.Running {
						runtimeAction(c, "stop", "停止", "Stop runtime shell job "+job.JobID, icon.Stop, stopping, false, func() {
							p.runtimeAct(product.RuntimeKindShellJob, job.ID, product.RuntimeActionStop, "")
						})
					}
				})
			}
		})
}

func (p *NativePage) runtimeSettingsAction(c *ui.Context, kind, id, text, label string) {
	action := product.RuntimeActionSettings
	if kind == product.RuntimeKindCatalog || kind == product.RuntimeKindDeveloper {
		action = product.RuntimeActionOpen
	}
	runtimeAction(c, "settings-"+kind, text, label, "", false, kind == product.RuntimeKindEngine && p.Service.Connections == nil || kind == product.RuntimeKindCatalog && p.Service.Connections == nil, func() {
		p.runtimeAct(kind, id, action, "")
	})
}

func (p *NativePage) buildRuntimeEngines(c *ui.Context, s product.RuntimeSnapshot) {
	runtimeSection(c, "runtime-engines", "引擎与外部进程", fmt.Sprintf("%d 个已启用", len(s.Engines)), "进程随任务启动、随任务结束；要结束进程，请停止对应任务。停用只影响之后的新任务。", s.Partial[product.RuntimeSectionEngines],
		func() {
			runtimeEmptyRow(c, icon.Chip, "还没有启用本机引擎。", kit.ToneSecondary, func() {
				p.runtimeSettingsAction(c, product.RuntimeKindEngine, "", "去设置", "Open engine settings")
			})
		}, len(s.Engines), func() {
			for _, engine := range s.Engines {
				badge := runtimeBadge{"空闲", kit.BadgeNeutral}
				meta := joinFacts("本机账号", engine.Version, engine.Command)
				switch {
				case engine.Running > 0:
					badge = runtimeBadge{"进程运行中", kit.BadgeAccent}
				case engine.State == product.LocalEngineRestart:
					badge = runtimeBadge{"重启后生效", kit.BadgeWarning}
				case engine.State == product.LocalEngineFailed:
					badge = runtimeBadge{"无法启用", kit.BadgeDanger}
				}
				switch engine.State {
				case product.LocalEngineStartup:
					meta = "由启动参数配置"
				case product.LocalEngineRestart:
					meta = "已保存另一份配置，重启 Alva 后使用"
				case product.LocalEngineFailed:
					meta = engine.Problem
				}
				if engine.Running > 1 {
					meta = joinFacts(fmt.Sprintf("%d 个任务在用", engine.Running), meta)
				}
				disabling := p.runtimeBusy(product.RuntimeKindEngine, engine.Vendor)
				runtimeRow(c, "engine-"+engine.Vendor, "Runtime engine "+engine.Name, icon.Chip, engine.Name, badge, "", meta, func() {
					if engine.State != product.LocalEngineStartup {
						runtimeAction(c, "disable", "停用", "Disable runtime engine "+engine.Name, "", disabling, false, func() {
							p.runtimeAct(product.RuntimeKindEngine, engine.Vendor, product.RuntimeActionDisable, strconv.FormatUint(engine.Revision, 10))
						})
					}
					p.runtimeSettingsAction(c, product.RuntimeKindEngine, engine.Vendor, "设置", "Open settings of runtime engine "+engine.Name)
				})
			}
		})
}

func runtimeMCPMeta(server product.RuntimeMCPServer) string {
	check := "本次运行尚未检查"
	if probe := server.Probe; probe != nil {
		switch probe.State {
		case product.MCPProbeConnected:
			check = fmt.Sprintf("上次检查可用，%d 个工具", probe.TotalTools)
		case product.MCPProbeNeedsAuthorization:
			check = "上次检查需要授权"
		default:
			check = "上次检查失败"
		}
	}
	if !server.Enabled {
		check = "未启用"
	}
	return joinFacts("全局", check)
}

func (p *NativePage) buildRuntimeMCP(c *ui.Context, s product.RuntimeSnapshot) {
	runtimeSection(c, "runtime-mcp", "MCP 服务", fmt.Sprintf("%d 个已配置", len(s.MCP)), "在任务需要时启动、任务结束时停止；目前无法显示哪些正在运行。", s.Partial[product.RuntimeSectionMCP],
		func() {
			runtimeEmptyRow(c, icon.Plugin, "还没有配置 MCP 服务。", kit.ToneSecondary, func() {
				p.runtimeSettingsAction(c, product.RuntimeKindMCP, "", "去设置", "Open MCP settings")
			})
		}, len(s.MCP), func() {
			for _, server := range s.MCP {
				name := server.Name
				if name == "" {
					name = server.ID
				}
				runtimeRow(c, "mcp-"+server.ID, "Runtime MCP server "+name, icon.Plugin, name, runtimeBadge{}, "", runtimeMCPMeta(server), func() {
					p.runtimeSettingsAction(c, product.RuntimeKindMCP, server.ID, "设置", "Open settings of runtime MCP server "+name)
				})
			}
		})
}

func runtimeThousands(n uint64) string {
	text := strconv.FormatUint(n, 10)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

func (p *NativePage) buildRuntimeMessageIndex(c *ui.Context, b product.RuntimeBackground) {
	progress := b.Index
	pl := theme.Of(c)
	percent := float32(100)
	fill := pl.Success
	counts := runtimeThousands(progress.Total) + " 条 · 已完成"
	note := ""
	switch {
	case b.IndexProblem != "":
		fill, note = pl.Danger, "消息索引已暂停，下次打开会继续；较早的消息可能暂时搜不到"
		counts = runtimeThousands(progress.Scanned) + " / " + runtimeThousands(progress.Total) + " · 已暂停"
		percent = runtimeIndexPercent(progress.Scanned, progress.Total)
	case !progress.Done:
		fill, note = pl.Accent, "正在为已有消息建立索引，较早的消息可能暂时搜不到"
		percent = runtimeIndexPercent(progress.Scanned, progress.Total)
		counts = runtimeThousands(progress.Scanned) + " / " + runtimeThousands(progress.Total) + " · " + strconv.Itoa(int(percent)) + "%"
	}
	ui.Row(c.Key("background-index")).Label("Runtime message index").FillWidth().Gap(theme.Space2).Padding(theme.Space2, theme.Space3).Radius(theme.RadiusCtrl).AlignItems(ui.Start).Children(func() {
		kit.Icon(c, icon.Search, kit.IconProps{Tone: kit.ToneSecondary, Key: "icon"})
		ui.Column(c.Key("copy")).Grow(1).MinWidth(0).Gap(theme.Space1).Children(func() {
			ui.Row(c.Key("head")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
				kit.Text(c, "消息索引", kit.TextProps{Strong: true, SingleLine: true, Key: "title"}).Grow(1).MinWidth(0)
				kit.Text(c, counts, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "counts"})
				if note != "" {
					kit.Help(c, "消息索引", note)
				}
			})
			ui.Row(c.Key("track")).Role(ui.RoleProgress).Label("消息索引进度").Value(strconv.Itoa(int(percent)) + "%").FillWidth().Height(theme.Space1).Radius(theme.RadiusPill).
				Background(theme.UI(pl.Subtle)).Clip().Children(func() {
				ui.Box(c.Key("fill")).WidthPercent(percent).Height(theme.Space1).Background(theme.UI(fill))
			})
		})
	})
}

func runtimeIndexPercent(scanned, total uint64) float32 {
	if total == 0 {
		return 0
	}
	return float32(min(scanned, total) * 100 / total)
}

func (p *NativePage) buildRuntimeBackground(c *ui.Context, s product.RuntimeSnapshot) {
	b := s.Background
	rows := 0
	if b.IndexAvailable {
		rows++
	}
	if b.Savepoints != "" {
		rows++
	}
	if b.CatalogAvailable {
		rows++
	}
	if b.Developer != nil {
		rows++
	}
	if rows == 0 {
		return
	}
	runtimeSection(c, "runtime-background", "后台作业", "", "", s.Partial[product.RuntimeSectionBackground], nil, rows, func() {
		if b.IndexAvailable {
			p.buildRuntimeMessageIndex(c, b)
		}
		if b.Savepoints != "" {
			badge, meta := runtimeBadge{"已关闭", kit.BadgeNeutral}, ""
			switch b.Savepoints {
			case product.TurnChangesOn:
				badge = runtimeBadge{"已开启", kit.BadgeSuccess}
			case product.TurnChangesStartup:
				badge, meta = runtimeBadge{"已开启", kit.BadgeSuccess}, "由启动参数开启"
			case product.TurnChangesUnsupported:
				badge, meta = runtimeBadge{"不可用", kit.BadgeNeutral}, "当前存储不保存改动保存点"
			}
			runtimeRow(c, "background-savepoints", "Runtime savepoints", icon.Database, "改动保存点", badge, "", meta, func() {
				p.runtimeSettingsAction(c, product.RuntimeKindSavepoints, "savepoints", "设置", "Open savepoint settings")
			})
		}
		if b.CatalogAvailable {
			last := "还没有测试记录"
			if test := b.Catalog; test != nil {
				last = "最近一次 " + test.Name + " 测试失败"
				if test.OK {
					last = fmt.Sprintf("最近一次 %s 测试成功，%d ms", test.Name, test.LatencyMS)
				}
			}
			runtimeRow(c, "background-catalog", "Runtime connection tests", icon.Cloud, "连接测试与模型目录", runtimeBadge{}, "", last, func() {
				p.runtimeSettingsAction(c, product.RuntimeKindCatalog, "catalog", "打开", "Open connection tests")
			})
		}
		if job := b.Developer; job != nil {
			title := "接入测试"
			if job.Report.Kind == developer.Evaluate {
				title = "模型评估"
			} else if job.Report.Kind == developer.EvaluateTools {
				title = "工具评估"
			} else if job.Report.Kind == developer.EvaluateAgent {
				title = "Agent 评估"
			}
			runtimeRow(c, "background-developer", "Runtime developer job", icon.Target, title, runtimeBadge{"运行中", kit.BadgeAccent}, "",
				fmt.Sprintf("已发起 %d 次调用", job.StartedCalls), func() {
					p.runtimeSettingsAction(c, product.RuntimeKindDeveloper, "developer", "打开", "Open developer job")
				})
		}
	})
}

// runtimeStopsWhat is 58b's first fact: what ends with the task.
func runtimeStopsWhat(turn product.RuntimeTurn) string {
	var parts []string
	if turn.External && turn.EngineName != "" {
		parts = append(parts, "它的 "+turn.EngineName+" 进程")
	}
	if turn.Subagents > 0 {
		parts = append(parts, fmt.Sprintf("%d 个子智能体", turn.Subagents))
	}
	parts = append(parts, "本轮启动的 MCP 服务")
	text := parts[len(parts)-1]
	if len(parts) > 1 {
		text = strings.Join(parts[:len(parts)-1], "、") + "和" + text
	}
	return "会结束这个任务，以及" + text + "。"
}

// buildRuntimeStopDialog is 58b. Cancel, close or a click outside stops
// nothing; 停止任务 asks the owner with the observed identity.
func (p *NativePage) buildRuntimeStopDialog(c *ui.Context) {
	v := &p.runtimeStatus
	if !v.confirm {
		return
	}
	turn := v.confirmTurn
	title := turn.Title
	if title == "" {
		title = "未命名任务"
	}
	elapsed := runtimeElapsed(turn.StartedAt, time.Now())
	if elapsed != "" {
		elapsed = "已运行 " + elapsed
	}
	description := joinFacts(p.runtimeWorkspaceName(turn.Workspace), turn.EngineName, elapsed)
	cancel := func() { v.confirm = false }
	props := kit.DialogProps{Label: "Stop task dialog"}
	props.Header = func() { kit.DialogHeader(c, "停止「"+title+"」？", description, cancel) }
	props.Footer = func() {
		kit.Divider(c, false)
		kit.DialogFooter(c, func() {
			kit.Button(c, "取消", kit.ButtonProps{Key: "runtime-stop-cancel", OnClick: cancel}).AutoFocus()
			kit.Button(c, "停止任务", kit.ButtonProps{Kind: kit.Danger, Key: "runtime-stop-confirm", OnClick: func() { p.confirmRuntimeStop(turn) }})
		})
	}
	kit.Dialog(c.Key("runtime-stop"), &v.confirm, props, func() {
		ui.Column(c.Key("runtime-stop-facts")).FillWidth().Gap(theme.Space3).Children(func() {
			for i, fact := range []struct {
				glyph icon.Name
				text  string
			}{
				{icon.Stop, runtimeStopsWhat(turn)},
				{icon.Loader, "Alva 会等进程退出、清理完成后再显示「已停止」。"},
				{icon.Info, "无法撤销；已生成的内容会保留，可在会话里点「继续」。"},
			} {
				ui.Row(c.Key("fact-" + strconv.Itoa(i))).FillWidth().Gap(theme.Space2).AlignItems(ui.Start).Children(func() {
					kit.Icon(c, fact.glyph, kit.IconProps{Tone: kit.ToneSecondary, Key: "icon"})
					kit.Text(c, fact.text, kit.TextProps{Key: "text"}).Grow(1).MinWidth(0)
				})
			}
		})
	})
}

// confirmRuntimeStop stops exactly the observed execution and keeps the row
// at 正在停止… until the owner exited; the conversation shows Stopping too.
func (p *NativePage) confirmRuntimeStop(turn product.RuntimeTurn) {
	p.runtimeStatus.confirm = false
	if turn.ExecutionID == "" {
		return
	}
	if p.stopRequests == nil {
		p.stopRequests = make(map[string]string)
	}
	p.stopRequests[turn.ID] = turn.ExecutionID
	p.runtimeAct(product.RuntimeKindTurn, turn.ID, product.RuntimeActionStop, turn.ExecutionID)
}
