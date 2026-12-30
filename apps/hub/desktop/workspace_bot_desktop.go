//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/artideck"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceBotPane         = "bot"
	workspaceBotHeaderHeight = 64
	workspaceBotDefaultWakes = 4
)

// workspaceBotState stores per-page Alva Bot control-center state without
// adding fields to NativePage.
type workspaceBotState struct {
	thread        *workerThreadView
	loaded        bool
	loading       bool
	acting        bool
	publishing    bool
	showAllRoutes bool
	generation    uint64
	lastLeadID    string
	overview      product.BotOverviewSnapshot
	problem       string
	notice        string
	lastRefresh   time.Time
}

var (
	workspaceBotStatesMu sync.Mutex
	workspaceBotStates   = map[*NativePage]*workspaceBotState{}
)

func (p *NativePage) botState() *workspaceBotState {
	workspaceBotStatesMu.Lock()
	defer workspaceBotStatesMu.Unlock()
	if s, ok := workspaceBotStates[p]; ok {
		return s
	}
	s := &workspaceBotState{}
	workspaceBotStates[p] = s
	if p != nil && p.ctx != nil {
		context.AfterFunc(p.ctx, func() {
			workspaceBotStatesMu.Lock()
			delete(workspaceBotStates, p)
			workspaceBotStatesMu.Unlock()
		})
	}
	return s
}

func (p *NativePage) botContext() context.Context {
	if p != nil && p.ctx != nil {
		return p.ctx
	}
	return context.Background()
}

func (p *NativePage) botLeadSessionID() string {
	if v := &p.companions; p.pane == "companions" && v.kind == "profile" {
		// A profile with no private chat has no lead. The main selection
		// can still belong to another bot while the profile is loading.
		if v.profile.ID == "" || v.conversation.CompanionID != v.profile.ID || v.conversation.GroupID != "" {
			return ""
		}
		return v.conversation.SessionID
	}
	if p.selected != "" {
		return p.selected
	}
	if s := p.botState(); s.overview.LeadSessionID != "" {
		return s.overview.LeadSessionID
	}
	if len(p.sessions) > 0 {
		return p.sessions[0].ID
	}
	return ""
}

func (p *NativePage) botWorkspaceRoot(overview product.BotOverviewSnapshot) string {
	if root := p.workspacePluginRoot(); root != "" {
		return root
	}
	if ws := strings.TrimSpace(overview.LeadWorkspace); ws != "" && !p.workspacePrivate(ws) {
		return ws
	}
	if ws := strings.TrimSpace(p.workspace); ws != "" && !p.workspacePrivate(ws) {
		return ws
	}
	return ""
}

func (v *workspaceBotState) closeThread() {
	v.thread.stop()
	v.thread = nil
}

func (p *NativePage) openWorkspaceBot() {
	p.setPane(workspaceBotPane)
	p.reloadWorkspaceBot()
}

func (p *NativePage) visibleBotOverview() product.BotOverviewSnapshot {
	view := p.botState().overview
	if view.LeadSessionID != p.botLeadSessionID() {
		return product.BotOverviewSnapshot{}
	}
	return view
}

// Refresh only a visible, bound lead. Reading progress never wakes a bot.
func (p *NativePage) pollBotOverview() {
	v := p.botState()
	lead := p.botLeadSessionID()
	if v.thread != nil && (p.pane == workspaceBotPane || p.companions.kind == "overview") {
		if v.thread.addr.lead == lead {
			p.pollWorkerThread(v.thread)
		} else {
			v.closeThread()
		}
	}
	if lead == "" || v.acting || v.loading || v.publishing || p.api().Teams() == nil {
		return
	}
	period := 2 * time.Second
	if botOverviewIsActive(v.overview) {
		period = 750 * time.Millisecond
	}
	if lead != v.lastLeadID || time.Since(v.lastRefresh) >= period {
		p.reloadWorkspaceBot()
	}
}

func (p *NativePage) reloadWorkspaceBot() {
	v := p.botState()
	api := p.api()
	leadID := p.botLeadSessionID()
	v.generation++
	gen := v.generation
	if v.overview.LeadSessionID != leadID {
		v.overview = product.BotOverviewSnapshot{}
		v.notice = ""
	}
	if api.Operations == nil || api.Teams() == nil || (leadID == "" && p.pane == "companions" && p.companions.kind == "profile") {
		v.lastLeadID = leadID
		v.lastRefresh = time.Now()
		v.loaded = true
		v.loading = false
		v.problem = ""
		v.overview = product.BotOverviewSnapshot{}
		return
	}
	v.loading = true
	v.problem = ""
	ctx := p.botContext()
	go func() {
		snap, err := api.BotOverview(ctx, leadID)
		p.dispatch(func() {
			if v.generation != gen {
				return
			}
			v.loading = false
			if p.botLeadSessionID() != leadID {
				v.loaded = false
				return
			}
			v.loaded = true
			v.lastLeadID = leadID
			v.lastRefresh = time.Now()
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.overview = snap
			v.problem = ""
		})
	}()
}

func (p *NativePage) openWorkspaceBotConversation() {
	v := p.botState()
	if leadID := p.botLeadSessionID(); leadID != "" {
		if leadID == p.selected {
			p.setPane("")
			return
		}
		if p.busy {
			return
		}
		p.selectSession(leadID)
		p.setPane("")
		return
	}
	api := p.api()
	if v.acting || api.Operations == nil {
		return
	}
	v.acting = true
	v.problem = ""
	workspace := p.workspace
	ctx := p.botContext()
	go func() {
		session, err := api.Create(ctx, "Alva Bot", workspace)
		p.dispatch(func() {
			v.acting = false
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.lastLeadID = session.ID
			p.refreshSessions()
			p.selectSession(session.ID)
			p.setPane("")
		})
	}()
}

func (p *NativePage) buildBotWakeChoice(c *ui.Context, state product.AutoWakeState, key string, disabled bool) {
	mode := "off"
	if state.Enabled {
		mode = "all"
		if state.ChecksOnly {
			mode = "checks"
		}
	}
	options := []kit.Option[string]{
		{Value: "off", Label: "不自动唤醒"},
		{Value: "checks", Label: "仅成员提问"},
		{Value: "all", Label: "提问和进度"},
	}
	kit.Select(c, &mode, options, kit.SelectProps{Key: key, Label: "主控自动唤醒", Plain: true, Disabled: disabled}).
		Tooltip("选择何时自动请求主控模型。交给主管的问题由主管先答复。进度包括完成和待处理事项。").
		OnChange(func() { p.setWorkspaceBotWake(mode != "off", mode == "checks") })
}

func (p *NativePage) setWorkspaceBotWake(enabled, checksOnly bool) {
	v := p.botState()
	api := p.api()
	leadID := p.botLeadSessionID()
	if v.acting || api.Operations == nil || leadID == "" || v.overview.LeadSessionID != leadID {
		return
	}
	maxWakes := v.overview.AutoWake.MaxWakes
	if maxWakes <= 0 {
		maxWakes = workspaceBotDefaultWakes
	}
	v.acting = true
	v.problem = ""
	v.notice = ""
	ctx := p.botContext()
	go func() {
		err := api.ConfigureBotWakePolicy(ctx, leadID, product.AutoWakePolicy{Enabled: enabled, ChecksOnly: checksOnly, MaxWakes: maxWakes})
		p.dispatch(func() {
			v.acting = false
			if p.botLeadSessionID() != leadID || v.overview.LeadSessionID != leadID {
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.overview.AutoWake.Enabled = enabled
			v.overview.AutoWake.ChecksOnly = checksOnly
			v.overview.AutoWake.MaxWakes = maxWakes
			p.reloadWorkspaceBot()
		})
	}()
}

func (p *NativePage) stopWorkspaceBotAll() {
	v := p.botState()
	api := p.api()
	leadID := p.botLeadSessionID()
	if v.acting || api.Operations == nil || leadID == "" || v.overview.LeadSessionID != leadID {
		return
	}
	v.acting = true
	v.problem = ""
	v.notice = ""
	execID := v.overview.LeadExecutionID
	ctx := p.botContext()
	go func() {
		err := api.StopBotWithChildren(ctx, leadID, execID)
		p.dispatch(func() {
			v.acting = false
			if p.botLeadSessionID() != leadID || v.overview.LeadSessionID != leadID {
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.notice = "已停止全部执行"
			p.reloadWorkspaceBot()
		})
	}()
}

func (p *NativePage) botOverviewMatchesLead(v *workspaceBotState, leadID string) bool {
	if v == nil || v.loading || v.problem != "" {
		return false
	}
	if v.overview.LeadSessionID != leadID {
		return false
	}
	return true
}

func (p *NativePage) publishWorkspaceBotReport() {
	v := p.botState()
	leadID := p.botLeadSessionID()
	if v.publishing || !p.botOverviewMatchesLead(v, leadID) {
		return
	}
	root := p.botWorkspaceRoot(v.overview)
	if root == "" {
		v.problem = "未绑定项目工作区"
		return
	}
	overview := v.overview
	v.publishing = true
	v.problem = ""
	v.notice = ""
	go func() {
		raw, err := product.FormatBotReportArtifactJSON(overview)
		var artifact artideck.Artifact
		if err == nil {
			err = json.Unmarshal(raw, &artifact)
		}
		if err == nil {
			_, err = artideck.Write(root, artifact)
		}
		p.dispatch(func() {
			v.publishing = false
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.notice = "已发布到协作工件"
			p.openBotArtideckTab()
		})
	}()
}

func (p *NativePage) openBotArtideckTab() {
	if p.resourcePanels.unavailable(workspaceArtideckViewKind) {
		return
	}
	p.resources.suppressed = false
	branch := p.transcriptBinding().branch
	tab := hub.WorkspaceTab{
		Kind:     workspaceArtideckViewKind,
		Title:    workspaceArtideckPanelName,
		BranchID: branch,
	}
	if s := p.workspaceResourceSession(); s != nil && s.loaded {
		p.openWorkspaceResourceTab(tab, true)
		return
	}
	if p.selected != "" {
		p.openWorkspaceResources()
	}
}

func (p *NativePage) jumpWorkspaceBotSession(sessionID string) {
	if sessionID == "" {
		return
	}
	if sessionID == p.selected {
		p.setPane("")
		return
	}
	if p.busy {
		return
	}
	p.selectSession(sessionID)
	p.setPane("")
}

func (p *NativePage) stageWorkspaceBotDispatch(routeLabel, workspacePath, companionName string) {
	workspaceLabel := ""
	if ws := strings.TrimSpace(workspacePath); ws != "" && !p.workspacePrivate(ws) {
		workspaceLabel = filepath.Base(filepath.Clean(ws))
	}
	prompt := product.FormatBotDispatchPrompt(routeLabel, workspaceLabel, companionName, "")
	p.stageWorkspaceBotPrompt(prompt)
}

func (p *NativePage) stageWorkspaceBotPrompt(prompt string) {
	if p.selected == "" {
		if leadID := p.botLeadSessionID(); leadID != "" {
			p.selectSession(leadID)
		}
	}
	if !p.workspacePluginStageDraft(prompt) {
		if strings.TrimSpace(p.model.Draft) == "" {
			p.model.Draft = prompt
		} else {
			p.model.Draft = strings.TrimRight(p.model.Draft, "\n") + "\n\n" + prompt
		}
		if p.drafts != nil {
			p.drafts[p.selected] = p.model.Draft
		}
	}
	p.setPane("")
}

func botOverviewIsActive(overview product.BotOverviewSnapshot) bool {
	running, queued := botOverviewActivity(overview)
	return running || queued
}

func botOverviewActivity(overview product.BotOverviewSnapshot) (running, queued bool) {
	if overview.LeadActive || overview.LeadStatus == hub.Running {
		return true, false
	}
	for _, w := range overview.Workers {
		if w.PumpActive && w.BlockedOn != "" {
			queued = true
		} else if w.PumpActive || w.TaskStatus == hub.Running {
			return true, queued
		}
	}
	return false, queued
}

func botHeaderStatus(overview product.BotOverviewSnapshot) string {
	running, queued := botOverviewActivity(overview)
	if running {
		return "运行中"
	}
	if queued {
		return "排队中"
	}
	for _, w := range overview.Workers {
		if botNeedsStart(w) {
			return "待启动"
		}
	}
	return "空闲"
}

// Enqueuing never starts a worker. Keep these out of the running count
// and never offer Stop for a team consisting only of unstarted tasks.
func botNeedsStart(w product.BotWorkerItem) bool {
	return w.TaskStatus == hub.TaskQueued && w.Lifecycle == hub.WorkerActive && !w.PumpActive && w.WaitState == "" && w.BlockedOn == "" && w.Error == ""
}

func botWorkerStatusBadge(w product.BotWorkerItem) (string, kit.BadgeTone) {
	switch {
	case w.Error != "" || w.TaskStatus == engine.Failed:
		return "失败", kit.BadgeDanger
	case w.BlockedOn == hub.WorkerBlockResources:
		return "等待资源", kit.BadgeWarning
	case w.BlockedOn == hub.WorkerBlockDependency:
		return "等待前置任务", kit.BadgeWarning
	case w.WaitState == "supervisor_requested":
		return "主管已提问", kit.BadgeAccent
	case w.WaitState == "supervisor_check":
		return "待主管答复", kit.BadgeWarning
	case w.WaitState == "check_requested":
		return "主控已提问", kit.BadgeAccent
	case w.WaitState == "check_in":
		return "待主控答复", kit.BadgeWarning
	case w.WaitState != "" || w.TaskStatus == engine.Waiting:
		return "等待", kit.BadgeWarning
	case w.PumpActive || w.TaskStatus == hub.Running:
		return "运行中", kit.BadgeAccent
	case botNeedsStart(w):
		return "待启动", kit.BadgeInfo
	case w.TaskStatus == engine.Succeeded:
		return "已完成", kit.BadgeSuccess
	case w.Lifecycle == hub.WorkerHibernated:
		return "休眠", kit.BadgeNeutral
	case w.Lifecycle == hub.WorkerArchived:
		return "已归档", kit.BadgeNeutral
	case w.TaskStatus == hub.TaskQueued:
		return "排队", kit.BadgeInfo
	default:
		return "就绪", kit.BadgeNeutral
	}
}

func botPendingKindAndSummary(item product.WorkerPendingInteraction) (string, string) {
	for _, inter := range item.Interactions {
		switch inter.View.Kind {
		case product.InteractionKindPermission:
			summary := strings.TrimSpace(inter.View.Name)
			if detail := strings.TrimSpace(inter.View.Detail); detail != "" {
				if summary != "" {
					summary += " · " + detail
				} else {
					summary = detail
				}
			}
			if summary == "" {
				summary = "权限确认"
			}
			return "审批", summary
		case product.InteractionKindQuestion:
			summary := ""
			if len(inter.View.Questions) > 0 {
				q := inter.View.Questions[0]
				if strings.TrimSpace(q.Header) != "" {
					summary = strings.TrimSpace(q.Header)
				} else {
					summary = strings.TrimSpace(q.Text)
				}
			}
			if summary == "" {
				summary = "等待回复"
			}
			return "问答", summary
		}
	}
	if item.Wait != nil {
		if msg := strings.TrimSpace(item.Wait.ResumeProblem); msg != "" {
			return "等待", msg
		}
		for _, r := range item.Wait.Snapshot.State.Requests {
			if k := strings.TrimSpace(r.Kind); k != "" {
				return "等待", k
			}
		}
	}
	return "等待", "需要确认"
}

func (p *NativePage) buildWorkspaceBot(c *ui.Context) {
	v := p.botState()
	leadID := p.botLeadSessionID()
	if !v.loaded && !v.loading {
		p.reloadWorkspaceBot()
	} else if v.loaded && !v.loading && leadID != "" && leadID != v.lastLeadID {
		p.reloadWorkspaceBot()
	}

	width, _ := c.Size()
	compact := width < 1120
	t := c.Theme()
	overview := p.visibleBotOverview()
	active := botOverviewIsActive(overview)
	canPublish := p.botOverviewMatchesLead(v, leadID) && p.botWorkspaceRoot(overview) != ""
	hasLead := leadID != ""
	opsReady := p.api().Operations != nil && p.api().Teams() != nil
	hasCompanions := p.api().Companions() != nil
	pending := len(overview.PendingInteractions) > 0
	chatKind := kit.Primary
	if pending {
		chatKind = kit.Ghost
	}

	ui.Column(c.Key("workspace-bot")).Label("Alva Bot").Grow(1).FillWidth().MinHeight(0).Gap(0).Children(func() {
		ui.Row(c.Key("bot-header")).Label("Alva Bot header").FillWidth().Height(workspaceBotHeaderHeight).Shrink(0).
			Padding(0, theme.Space6).Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("bot-title-group")).Gap(theme.Space2).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				kit.Text(c, "总控台", kit.TextProps{Role: kit.RoleHeading, Strong: true, SingleLine: true, Key: "title"}).Shrink(0)
				if !pending && !compact {
					statusText := botHeaderStatus(overview)
					ui.Text(c, statusText).FontSize(12).TextColor(t.TextMuted)
				}
				if overview.LeadTitle != "" {
					kit.Text(c, overview.LeadTitle, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "lead"}).MinWidth(0).Shrink(1)
				}
			})

			ui.Row(c.Key("bot-actions")).Gap(theme.Space2).AlignItems(ui.Center).Shrink(0).Children(func() {
				p.buildBotWakeChoice(c, overview.AutoWake, "bot-auto-wake", v.acting || !hasLead || !opsReady)
				if p.botTriggersAvailable() && p.pane != "companions" {
					kit.Button(c, "触发器", kit.ButtonProps{
						Key:     "bot-open-triggers",
						Kind:    kit.Ghost,
						Tooltip: "定时扫描与 Webhook",
						OnClick: p.openWorkspaceBotTriggers,
					}).Label("触发器")
				}
				kit.Button(c, "发布进度", kit.ButtonProps{
					Key:      "bot-publish-report",
					Kind:     kit.Ghost,
					Icon:     kiticon.File,
					IconOnly: compact,
					Tooltip:  "写入 .alva-deck/alva-bot-status.json 并打开协作工件",
					Busy:     v.publishing,
					Disabled: !canPublish || !opsReady,
					OnClick:  p.publishWorkspaceBotReport,
				})
				if active {
					kit.Button(c, "全部停止", kit.ButtonProps{
						Key:      "bot-stop-all",
						Kind:     kit.Danger,
						Icon:     kiticon.Stop,
						IconOnly: compact,
						Disabled: v.acting || !hasLead || !opsReady,
						OnClick:  p.stopWorkspaceBotAll,
					})
				}
				kit.Button(c, "打开对话", kit.ButtonProps{Key: "bot-open-chat", Kind: chatKind, Icon: kiticon.Chat, IconOnly: compact, Busy: v.acting, Disabled: !opsReady, OnClick: p.openWorkspaceBotConversation})
				workspaceIconAction(c, "bot-refresh", "刷新", "refresh-cw").
					Tooltip("刷新").Disabled(v.loading || !opsReady).OnClick(p.reloadWorkspaceBot)
			})
		})

		thread := v.thread
		if thread != nil && (thread.addr.lead != leadID || thread.addr.team != overview.TeamID) {
			thread = nil
		}
		ui.Row(c.Key("bot-content")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			room := p.companionDetailWidth(width)
			if thread == nil || room >= groupRightPanelWidth+510 {
				p.buildBotOverviewContent(c, overview, hasCompanions)
			}
			if thread != nil {
				ui.Box(c.Key("thread-rule")).Width(1).FillHeight().Background(t.Border.Alpha(.6))
				panel := ui.Column(c.Key("overview-thread")).Width(groupRightPanelWidth).FillHeight().MinHeight(0).Shrink(0)
				if room < groupRightPanelWidth+510 {
					panel.Grow(1).Shrink(1).MinWidth(0)
				}
				panel.Children(func() {
					p.buildWorkerThreadHeader(c, thread, v.closeThread)
					p.buildWorkerThread(c, thread, true)
				})
			}
		})
	})
}

func (p *NativePage) buildBotOverviewContent(c *ui.Context, overview product.BotOverviewSnapshot, hasCompanions bool) {
	v := p.botState()
	pending := len(overview.PendingInteractions) > 0
	ui.Scroll(c.Key("bot-scroll")).Label("Alva Bot content").Grow(1).MinWidth(0).MinHeight(0).FillHeight().Children(func() {
		ui.Column(c.Key("bot-viewport")).FillWidth().AlignItems(ui.Center).Padding(theme.Space2, theme.Space6, theme.Space8, theme.Space6).Children(func() {
			ui.Column(c.Key("bot-body")).FillWidth().MaxWidth(920).Gap(theme.Space6).Children(func() {
				if v.problem != "" {
					kit.Text(c, v.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "bot-problem"}).Role(ui.RoleStatus)
				} else if v.notice != "" {
					kit.Text(c, v.notice, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "bot-notice"}).Role(ui.RoleStatus)
				}
				if pending {
					p.buildWorkspaceBotPending(c, overview.PendingInteractions, overview.Workers)
				}
				p.buildWorkspaceBotWorkers(c, overview.Workers, overview.Scheduler.ActiveByEngine)
				p.buildWorkspaceBotSchedulerInline(c, overview.Scheduler)
				p.buildWorkspaceBotRoster(c, overview, hasCompanions)
				buildWorkspaceQuickPrompts(c, "bot-quick-prompts", []workspaceQuickPrompt{
					{Key: "new-sec", Label: "新建安全审计伙伴", Prompt: "帮我创建一个「安全审计」伙伴，专注代码与依赖安全审查。"},
					{Key: "new-grp", Label: "拉新项目上架群", Prompt: "帮我建一个「新项目上架」群聊，拉上相关角色并关联提审清单公共规范。"},
					{Key: "exp", Label: "沉淀工作总结", Prompt: "把刚才的工作要点整理成一条草稿经验，方便后续复用。"},
				}, p.stageWorkspaceBotPrompt)

			})
		})
	})
}

// Scheduler counters follow the workers whose capacity they describe.
func (p *NativePage) buildWorkspaceBotSchedulerInline(c *ui.Context, sched product.SchedulerSnapshot) {
	maxGlobal := sched.Caps.MaxGlobal
	if maxGlobal <= 0 {
		maxGlobal = product.DefaultSchedulerMaxGlobal
	}
	reserve := sched.Caps.InteractiveReserve
	if reserve <= 0 {
		reserve = product.DefaultInteractiveReserve
	}
	cooling := len(sched.CoolingKeys)
	ui.Row(c.Key("bot-scheduler")).Label("Scheduler metrics").FillWidth().Gap(theme.Space4).AlignItems(ui.Center).Padding(0, theme.Space1).Children(func() {
		botMetricChip(c, "active", "活跃", fmt.Sprintf("%d/%d", sched.ActiveGlobal, maxGlobal), false)
		botMetricChip(c, "background", "后台", fmt.Sprintf("%d", sched.ActiveBackground), false)
		botMetricChip(c, "reserve", "预留", fmt.Sprintf("%d", reserve), false)
		botMetricChip(c, "cooling", "429 冷却", fmt.Sprintf("%d", cooling), cooling > 0)
	})
}

func botMetricChip(c *ui.Context, key, label, value string, warn bool) {
	pl := theme.Of(c)
	row := ui.Row(c.Key("metric:" + key)).Gap(theme.Space2).AlignItems(ui.Center).Shrink(0)
	if warn {
		row.Padding(2, theme.Space2).Radius(theme.RadiusPill).Background(theme.UI(pl.WarningBg))
	}
	row.Children(func() {
		labelTone := kit.ToneSecondary
		var valTone kit.Tone
		if warn {
			labelTone = kit.ToneWarning
			valTone = kit.ToneWarning
		}
		kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: labelTone, SingleLine: true, Key: "label"})
		kit.Text(c, value, kit.TextProps{Role: kit.RoleMono, Tone: valTone, Strong: true, SingleLine: true, Key: "value"})
	})
}

func (p *NativePage) buildWorkspaceBotPending(c *ui.Context, items []product.WorkerPendingInteraction, workers []product.BotWorkerItem) {
	pl := theme.Of(c)
	task := make(map[string]string, len(workers))
	for _, worker := range workers {
		if worker.ID != "" {
			task[worker.ID] = worker.Snippet
		}
	}
	ui.Column(c.Key("bot-pending")).Label("Pending worker interactions").FillWidth().Gap(theme.Space3).
		Padding(theme.Space4).Radius(theme.RadiusCtrl).Background(theme.UI(pl.WarningBg)).Children(func() {
		ui.Row(c.Key("pending-header")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			kit.Icon(c, kiticon.Warning, kit.IconProps{Tone: kit.ToneWarning, Key: "icon"})
			ui.Text(c, fmt.Sprintf("待我处理 %d", len(items))).FontSize(theme.FontSizeSubtitle).FontWeight(theme.FontWeightStrong).TextColor(theme.UI(pl.Warning))
		})
		primarySet := false
		for _, item := range items {
			kind, summary := botPendingKindAndSummary(item)
			action := kit.Secondary
			if !primarySet && item.SessionID != "" {
				action = kit.Primary
				primarySet = true
			}
			rowKey := item.WorkerID
			if rowKey == "" {
				rowKey = item.SessionID
			}
			ui.Row(c.Key("pending:" + rowKey)).Label("Pending " + item.WorkerName).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
				ui.Column(c.Key("request")).Grow(1).MinWidth(0).Gap(theme.Space1).Children(func() {
					if snippet := strings.TrimSpace(task[item.WorkerID]); snippet != "" && snippet != summary {
						ui.Text(c, snippet).FontSize(theme.FontSizeSubtitle).FontWeight(theme.FontWeightStrong).Wrap().FillWidth()
					}
					ui.Text(c, item.WorkerName+" · "+kind+" · "+summary).FontSize(theme.FontSizeBody).TextColor(theme.UI(pl.Text)).Wrap().FillWidth()
				})
				kit.Button(c, "前往处理", kit.ButtonProps{
					Key:      "jump-" + rowKey,
					Kind:     action,
					Disabled: item.SessionID == "",
					OnClick:  func() { p.jumpWorkspaceBotSession(item.SessionID) },
				})
			})
		}
	})
}

type botReviewRow struct {
	product.BotWorkerItem
	review string
	child  bool
}

// Group only the bounded current task rows. A new assignment on the same
// worker must never take over a previous task's reports.
func reviewAssignmentRows(workers []product.BotWorkerItem) []botReviewRow {
	supervisors := make(map[string]bool)
	for _, w := range workers {
		if w.Supervise && w.TaskID != "" {
			supervisors[w.TaskID] = true
		}
	}
	children := make(map[string][]product.BotWorkerItem)
	for _, w := range workers {
		if !w.Supervise && supervisors[w.SupervisorTaskID] {
			children[w.SupervisorTaskID] = append(children[w.SupervisorTaskID], w)
		}
	}
	out := make([]botReviewRow, 0, len(workers))
	for _, w := range workers {
		if !w.Supervise && supervisors[w.SupervisorTaskID] {
			continue
		}
		row := botReviewRow{BotWorkerItem: w}
		if w.Supervise {
			row.review = "主管"
			if n := len(children[w.TaskID]); n > 0 {
				row.review = fmt.Sprintf("主管 · %d 人", n)
			}
		} else if w.SupervisorTaskID != "" {
			row.review = "主管核对"
		}
		out = append(out, row)
		if w.Supervise {
			for _, child := range children[w.TaskID] {
				out = append(out, botReviewRow{BotWorkerItem: child, review: "汇报给 " + w.Name, child: true})
			}
		}
	}
	return out
}

func (p *NativePage) buildWorkspaceBotWorkers(c *ui.Context, workers []product.BotWorkerItem, activeByEngine map[string]int) {
	pl := theme.Of(c)
	divider := theme.UI(pl.Border).Alpha(.55)
	ui.Column(c.Key("bot-workers")).Label("Workers").FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c.Key("workers-header")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Padding(0, theme.Space1).Children(func() {
			kit.Text(c, "协作执行", kit.TextProps{Role: kit.RoleSubtitle, Strong: true, SingleLine: true, Key: "title"})
			kit.Text(c, fmt.Sprintf("%d", len(workers)), kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, SingleLine: true, Key: "count"})
			if len(activeByEngine) > 0 {
				ui.Spacer(c)
				engines := make([]string, 0, len(activeByEngine))
				for eng := range activeByEngine {
					engines = append(engines, eng)
				}
				sort.Strings(engines)
				ui.Row(c.Key("bot-engines")).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					for _, eng := range engines {
						count := activeByEngine[eng]
						ui.Row(c.Key("eng:" + eng)).AlignItems(ui.Center).Gap(theme.Space1).Children(func() {
							kit.Text(c, eng, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "name"})
							kit.Text(c, fmt.Sprintf("%d", count), kit.TextProps{Role: kit.RoleMono, Strong: true, SingleLine: true, Key: "val"})
						})
					}
				})
			}
		})
		ui.Column(c.Key("workers-list")).FillWidth().Gap(0).
			DrawOver(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, divider, 0)
			}).Children(func() {
			if len(workers) == 0 {
				ui.Row(c.Key("workers-empty")).FillWidth().MinHeight(44).Padding(0, theme.Space1).AlignItems(ui.Center).Children(func() {
					kit.Text(c, "暂无协作执行", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "text"})
				})
				return
			}
			for i, row := range reviewAssignmentRows(workers) {
				w := row.BotWorkerItem
				if i > 0 {
					ui.Box(c.Key("w-div-" + w.ID)).FillWidth().Height(1).Background(divider)
				}
				badgeText, badgeTone := botWorkerStatusBadge(w)
				indent := float32(theme.Space1)
				if row.child {
					indent += theme.Space4
				}
				ui.Row(c.Key("worker:"+w.ID)).Label("Worker "+w.Name).FillWidth().
					Padding(theme.Space2+2, theme.Space1, theme.Space2+2, indent).Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
					kit.Badge(c, badgeText, kit.BadgeProps{Tone: badgeTone, Key: "status"}).AlignSelf(ui.Center)
					ui.Column(c.Key("meta")).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c.Key("top")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							kit.Text(c, w.Name, kit.TextProps{Role: kit.RoleBody, Strong: true, SingleLine: true, Key: "name"}).MinWidth(0).Shrink(1).Tooltip(w.Name)
							if row.review != "" {
								kit.Text(c, row.review, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "review"}).MinWidth(0).Shrink(1).Tooltip(row.review)
							}
							if w.Route != "" {
								ui.Box(c.Key("route")).MinWidth(0).Shrink(1).Children(func() {
									kit.Text(c, w.Route, kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, SingleLine: true, Key: "t"})
								})
							}
							if w.WorkspaceBase != "" {
								ui.Row(c.Key("ws")).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
									kit.Icon(c, kiticon.Folder, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "i"})
									kit.Text(c, w.WorkspaceBase, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "t"})
								})
							}
						})
						if w.Error != "" {
							kit.Text(c, workspaceErrorText(w.Error), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, SingleLine: true, Key: "err"})
						} else if w.Snippet != "" {
							kit.Text(c, w.Snippet, kit.TextProps{Role: kit.RoleBody, Tone: kit.ToneSecondary, SingleLine: true, Key: "snippet"})
						}
					})
					kit.IconButton(c, kiticon.Chat, "Monitor worker "+w.Name, kit.IconButtonProps{
						Key: "watch-" + w.ID, Tooltip: "查看消息和进度", Disabled: w.SessionID == "",
						OnClick: func() {
							bot := p.botState()
							overview := p.visibleBotOverview()
							if overview.TeamID == "" {
								return
							}
							bot.closeThread()
							bot.thread = p.newWorkerThread(overview.LeadSessionID, overview.TeamID, w.ID, w.SessionID, w.Name)
						},
					}).AlignSelf(ui.Center)
					kit.Button(c, "打开", kit.ButtonProps{
						Key:      "open-" + w.ID,
						Kind:     kit.Ghost,
						Disabled: w.SessionID == "",
						OnClick:  func() { p.jumpWorkspaceBotSession(w.SessionID) },
					})
				})
			}
		})
	})
}

func (p *NativePage) buildWorkspaceBotRoster(c *ui.Context, overview product.BotOverviewSnapshot, hasCompanions bool) {
	pl := theme.Of(c)
	divider := theme.UI(pl.Border).Alpha(.55)
	total := len(overview.Companions) + len(overview.Routes)
	ui.Column(c.Key("bot-roster")).Label("Delegatable roster").FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c.Key("roster-header")).FillWidth().Wrap().Gap(theme.Space2).AlignItems(ui.Center).Padding(0, theme.Space1).Children(func() {
			kit.Text(c, "可委派伙伴与引擎", kit.TextProps{Role: kit.RoleSubtitle, Strong: true, SingleLine: true, Key: "title"})
			kit.Text(c, fmt.Sprintf("%d", total), kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, SingleLine: true, Key: "count"})
			ui.Spacer(c)
			if hasCompanions && p.pane != "companions" {
				kit.Button(c, "新建伙伴", kit.ButtonProps{
					Key:     "bot-new-companion",
					Kind:    kit.Secondary,
					Icon:    kiticon.Plus,
					OnClick: p.openNewWorkspaceCompanion,
				}).Label("新建伙伴")
				kit.Button(c, "新建群聊", kit.ButtonProps{
					Key:     "bot-new-group",
					Kind:    kit.Ghost,
					Icon:    kiticon.Users,
					OnClick: p.openNewWorkspaceCompanionGroup,
				}).Label("新建群聊")
			}
		})
		ui.Column(c.Key("roster-list")).FillWidth().Gap(0).
			DrawOver(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, divider, 0)
			}).Children(func() {
			if total == 0 {
				ui.Row(c.Key("roster-empty")).FillWidth().MinHeight(56).Padding(0, theme.Space1).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					kit.Text(c, "还没有伙伴或可用引擎路由", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "text"}).Grow(1)
					if hasCompanions {
						kit.Button(c, "创建主 Bot", kit.ButtonProps{
							Key:     "bot-empty-primary-bot",
							Kind:    kit.Primary,
							Icon:    kiticon.Sparkles,
							OnClick: p.openPrimaryBotSetup,
						})
						kit.Button(c, "新建伙伴", kit.ButtonProps{
							Key:     "bot-empty-new-companion",
							Kind:    kit.Secondary,
							Icon:    kiticon.Plus,
							OnClick: p.openNewWorkspaceCompanion,
						})
					}
				})
				return
			}
			rowIdx := 0
			for _, comp := range overview.Companions {
				comp := comp
				if rowIdx > 0 {
					ui.Box(c.Key("r-div-comp-" + comp.ID)).FillWidth().Height(1).Background(divider)
				}
				rowIdx++
				routeLabel := ""
				if comp.EngineID != "" && comp.ModelID != "" {
					routeLabel = comp.EngineID + "/" + comp.ModelID
				} else if comp.EngineID != "" {
					routeLabel = comp.EngineID
				}
				initial := companionAvatarInitial(comp.Name)
				ui.Row(c.Key("comp:"+comp.ID)).Label("Companion "+comp.Name).FillWidth().
					Padding(theme.Space2+2, theme.Space1).Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
					ui.Box(c.Key("avatar")).Size(28, 28).Radius(14).Shrink(0).
						Background(theme.UI(pl.Hover)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Text(c, initial).FontSize(12).FontWeight(600).TextColor(theme.UI(pl.Secondary)).SingleLine()
					})
					ui.Column(c.Key("meta")).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c.Key("top")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							kit.Text(c, comp.Name, kit.TextProps{Role: kit.RoleBody, Strong: true, SingleLine: true, Key: "name"}).Shrink(0)
							if routeLabel != "" {
								ui.Box(c.Key("route")).MinWidth(0).Shrink(1).Children(func() {
									kit.Text(c, routeLabel, kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, SingleLine: true, Key: "t"})
								})
							}
						})
						if comp.RoleSummary != "" {
							kit.Text(c, comp.RoleSummary, kit.TextProps{Role: kit.RoleBody, Tone: kit.ToneSecondary, SingleLine: true, Key: "role"})
						}
					})
					ws := comp.Workspace
					if ws == "" {
						ws = p.botWorkspaceRoot(overview)
					}
					if hasCompanions {
						kit.Button(c, "配置", kit.ButtonProps{
							Key:     "edit-comp-" + comp.ID,
							Kind:    kit.Ghost,
							OnClick: func() { p.openWorkspaceCompanionByID(comp.ID, true) },
						})
						kit.Button(c, "对话", kit.ButtonProps{
							Key:     "chat-comp-" + comp.ID,
							Kind:    kit.Ghost,
							OnClick: func() { p.openWorkspaceCompanionByID(comp.ID, false) },
						})
					}
					kit.Button(c, "快速派单", kit.ButtonProps{
						Key:     "dispatch-comp-" + comp.ID,
						Kind:    kit.Secondary,
						OnClick: func() { p.stageWorkspaceBotDispatch(routeLabel, ws, comp.Name) },
					})
				})
			}
			const maxDefaultRoutes = 3
			visibleRoutes := overview.Routes
			hiddenRoutes := 0
			if !p.botState().showAllRoutes && len(overview.Routes) > maxDefaultRoutes {
				visibleRoutes = overview.Routes[:maxDefaultRoutes]
				hiddenRoutes = len(overview.Routes) - maxDefaultRoutes
			}
			for i, target := range visibleRoutes {
				target := target
				if rowIdx > 0 {
					ui.Box(c.Key(fmt.Sprintf("r-div-route-%d", i))).FillWidth().Height(1).Background(divider)
				}
				rowIdx++
				routeLabel := target.EngineID
				if target.ModelID != "" {
					routeLabel += "/" + target.ModelID
				}
				key := fmt.Sprintf("route-%d-%s", i, hub.RouteKey(target))
				ui.Row(c.Key(key)).Label("Route "+routeLabel).FillWidth().
					Padding(theme.Space2+2, theme.Space1).Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
					ui.Box(c.Key("icon-wrap")).Size(28, 28).Radius(14).Shrink(0).
						Background(theme.UI(pl.Subtle)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						kit.Icon(c, kiticon.Chip, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "icon"})
					})
					kit.Text(c, routeLabel, kit.TextProps{Role: kit.RoleMono, Strong: true, SingleLine: true, Key: "route"}).Shrink(0)
					if target.ProviderID != "" {
						kit.Text(c, target.ProviderID, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "provider"}).Grow(1).MinWidth(0)
					} else {
						ui.Spacer(c)
					}
					ws := p.botWorkspaceRoot(overview)
					kit.Button(c, "快速派单", kit.ButtonProps{
						Key:     "dispatch-" + key,
						Kind:    kit.Secondary,
						OnClick: func() { p.stageWorkspaceBotDispatch(routeLabel, ws, "") },
					})
				})
			}
			if len(overview.Routes) > maxDefaultRoutes {
				ui.Box(c.Key("r-div-routes-toggle")).FillWidth().Height(1).Background(divider)
				label := fmt.Sprintf("展开全部 %d 个路由", len(overview.Routes))
				if p.botState().showAllRoutes {
					label = "收起部分路由"
				} else if hiddenRoutes > 0 {
					label = fmt.Sprintf("展开其余 %d 个路由", hiddenRoutes)
				}
				ui.Row(c.Key("routes-toggle-row")).FillWidth().Padding(theme.Space1, theme.Space1).Justify(ui.Start).Children(func() {
					kit.Button(c, label, kit.ButtonProps{
						Key:     "bot-toggle-routes",
						Kind:    kit.Ghost,
						OnClick: func() { bs := p.botState(); bs.showAllRoutes = !bs.showAllRoutes },
					})
				})
			}
		})
	})
}

func companionAvatarInitial(name string) string {
	for _, r := range strings.TrimSpace(name) {
		return string(r)
	}
	return "伙"
}
