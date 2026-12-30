//go:build desktop

package hubdesktop

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

const (
	primaryBotDefaultName  = "Alva 总助"
	privatePanelTabWorkers = "workers"
	privatePanelTabTodos   = "attention"
)

type companionRolePreset struct {
	Key   string
	Label string
	Name  string
	Role  string
}

var workspaceCompanionRolePresets = []companionRolePreset{
	{
		Key:   "coordinator",
		Label: "主 Bot（总助）",
		Name:  primaryBotDefaultName,
		Role:  product.DefaultBotCoordinatorInstructions,
	},
	{
		Key:   "builder",
		Label: "研发",
		Name:  "研发伙伴",
		Role:  "负责代码实现、局部重构与回归测试验证，改动前先读相关上下文，完成后汇报真实测试结果。",
	},
	{
		Key:   "reviewer",
		Label: "代码审查",
		Name:  "审查伙伴",
		Role:  "独立审查代码变更、边界条件、竞态风险与接口契约，优先给出具体文件行号和可验证修复建议。",
	},
	{
		Key:   "security",
		Label: "安全审计",
		Name:  "安全审计伙伴",
		Role:  "专注权限边界、凭据泄露、依赖与命令执行安全检查，绝不跳过审批或在经验中保存敏感密钥。",
	},
}

type workspacePrimarySetupState struct {
	initialized  bool
	showRoleEdit bool
	draft        hub.CompanionProfile
}

type workspacePrivatePanelState struct {
	thread    *workerThreadView
	open      bool
	tab       string // "workers" | "attention"
	loading   bool
	profileID string
	attention hub.AttentionSnapshot
	problem   string
	loadGen   uint64
}

func (s *workspacePrivatePanelState) ensureDefaults() {
	if s.tab == "" {
		s.tab = privatePanelTabWorkers
	}
}

func (s *workspacePrivatePanelState) closeThread() {
	s.thread.stop()
	s.thread = nil
}

func (s *workspacePrivatePanelState) bindProfile(profileID string) {
	s.ensureDefaults()
	if s.profileID == profileID {
		return
	}
	s.closeThread()
	s.profileID = profileID
	s.loading = false
	s.attention = hub.AttentionSnapshot{}
	s.problem = ""
	s.loadGen++
}

// isCoordinatorCompanion identifies a primary coordinator Bot profile without
// introducing rigid wire-schema coupling: any active profile carrying the
// coordinator prompt or primary name qualifies.
func isCoordinatorCompanion(p hub.CompanionProfile) bool {
	if p.Deleted {
		return false
	}
	if strings.Contains(p.Role, "hub_team") {
		return true
	}
	name := strings.TrimSpace(p.Name)
	return strings.EqualFold(name, primaryBotDefaultName) || strings.EqualFold(name, "Alva Bot")
}

func primaryCoordinatorCompanion(profiles []hub.CompanionProfile) (hub.CompanionProfile, bool) {
	for _, p := range profiles {
		if !p.Deleted && p.Enabled && isCoordinatorCompanion(p) {
			return p, true
		}
	}
	for _, p := range profiles {
		if !p.Deleted && isCoordinatorCompanion(p) {
			return p, true
		}
	}
	return hub.CompanionProfile{}, false
}

func hasActiveCompanions(profiles []hub.CompanionProfile) bool {
	for _, p := range profiles {
		if !p.Deleted {
			return true
		}
	}
	return false
}

func companionRoleSummary(p hub.CompanionProfile) string {
	if isCoordinatorCompanion(p) {
		return "创建角色和群聊，分配任务，跟进进度"
	}
	role := strings.TrimSpace(p.Role)
	if role == "" {
		return ""
	}
	if idx := strings.IndexAny(role, "\r\n"); idx >= 0 {
		role = strings.TrimSpace(role[:idx])
	}
	runes := []rune(role)
	if len(runes) > 72 {
		return string(runes[:72]) + "…"
	}
	return role
}

func (p *NativePage) ensurePrimaryBotSetupDraft(force bool) {
	v := &p.companions
	if v.setup.initialized && !force {
		return
	}
	target := p.api().NewTaskRoute().Target
	ws := ""
	if strings.TrimSpace(p.workspace) != "" && !p.workspacePrivate(p.workspace) {
		ws = p.workspace
	}
	v.setup = workspacePrimarySetupState{
		initialized:  true,
		showRoleEdit: false,
		draft: hub.CompanionProfile{
			OwnerID:          hub.LocalCompanionOwner,
			Name:             primaryBotDefaultName,
			Role:             product.DefaultBotCoordinatorInstructions,
			Target:           target,
			PermissionPolicy: hub.PermissionAsk,
			Workspace:        ws,
			Enabled:          true,
		},
	}
}

func (p *NativePage) openPrimaryBotSetup() {
	v := &p.companions
	v.group, v.groupDraft = hub.CompanionGroup{}, hub.CompanionGroup{}
	v.groupEpoch++
	p.clearWorkspaceCompanionGroupHistory()
	v.kind = "setup"
	v.selected = ""
	v.editor = ""
	v.problem = ""
	v.deleteConfirm = false
	v.knowledge.reset()
	v.experience.open = false
	p.ensurePrimaryBotSetupDraft(false)
}

func (p *NativePage) savePrimaryBotSetup() {
	v := &p.companions
	if v.busy {
		return
	}
	draft := v.setup.draft
	if !p.companionRouteReady(draft.Target) {
		v.problem = "请先选择可用模型"
		return
	}
	if strings.TrimSpace(draft.Name) == "" {
		draft.Name = primaryBotDefaultName
	}
	if strings.TrimSpace(draft.Role) == "" {
		draft.Role = product.DefaultBotCoordinatorInstructions
	}
	draft.OwnerID = hub.LocalCompanionOwner
	draft.Enabled = true
	if draft.PermissionPolicy == "" {
		draft.PermissionPolicy = hub.PermissionAsk
	}

	v.busy = true
	v.problem = ""
	epoch := v.groupEpoch
	go func() {
		saved, err := p.api().SaveCompanionProfile(p.ctx, draft, 0)
		p.finishCompanionWork(func() {
			if v.groupEpoch != epoch || v.kind != "setup" {
				if err == nil {
					p.reloadWorkspaceCompanions()
				}
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.setup.initialized = false
			v.profiles = append([]hub.CompanionProfile{saved}, v.profiles...)
			p.selectWorkspaceCompanion(saved)
			p.reloadWorkspaceCompanions()
		})
	}()
}

func (p *NativePage) toggleWorkspacePrivatePanel() {
	v := &p.companions
	v.privatePanel.ensureDefaults()
	v.privatePanel.open = !v.privatePanel.open
	if !v.privatePanel.open {
		v.privatePanel.closeThread()
	}
	if v.privatePanel.open && v.kind == "profile" && v.profile.ID != "" {
		p.loadWorkspacePrivatePanel()
	}
}

func (p *NativePage) loadWorkspacePrivatePanel() {
	v := &p.companions
	if v.kind != "profile" || v.profile.ID == "" {
		return
	}
	ps := &v.privatePanel
	ps.bindProfile(v.profile.ID)
	if ps.thread != nil {
		if ps.thread.addr.lead == p.botLeadSessionID() {
			p.readWorkerThread(ps.thread, 0, 0)
			return
		}
		ps.closeThread()
	}

	if p.api().Teams() != nil {
		p.reloadWorkspaceBot()
	}

	leadID := p.botLeadSessionID()
	if leadID == "" {
		ps.loadGen++
		ps.loading, ps.attention, ps.problem = false, hub.AttentionSnapshot{}, ""
		return
	}
	attPort := p.api().Attention()
	if attPort == nil {
		return
	}
	profileID := v.profile.ID
	workspace := p.resolvedCompanionWorkspace(v.profile, v.conversation.SessionID)
	ps.loading = true
	ps.problem = ""
	ps.loadGen++
	gen := ps.loadGen

	go func() {
		snap, err := attPort.Query(p.ctx, hub.AttentionQuery{Workspace: workspace})
		p.dispatch(func() {
			if ps.loadGen != gen || v.profile.ID != profileID || p.botLeadSessionID() != leadID {
				return
			}
			ps.loading = false
			ps.attention = snap
			if err != nil {
				ps.problem = err.Error()
			} else {
				ps.problem = ""
			}
		})
	}()
}

func (p *NativePage) workspacePrivatePanelAvailable() bool {
	return p.api().Teams() != nil || p.api().Attention() != nil
}

func (p *NativePage) workspacePrivatePanelVisible() bool {
	v := &p.companions
	if v.kind != "profile" || v.profile.ID == "" || v.editor != "" || v.experience.open || v.knowledge.open {
		return false
	}
	if !p.workspacePrivatePanelAvailable() {
		return false
	}
	return v.privatePanel.open
}

// companionTargetShortLabel returns a concise human-readable label for a model
// target (e.g. "beam-contributor · OpenCode Go") instead of exposing internal
// connection UUIDs or full endpoint URLs.
func (p *NativePage) companionTargetShortLabel(target hub.Target) string {
	if hub.IsDemoTarget(target) {
		return "本地演示"
	}
	if hub.IsUnconfiguredTarget(target) {
		return "未配置模型"
	}
	if short := strings.TrimSpace(workspaceDefaultModelShort(p, target)); short != "" {
		return short
	}
	return workspaceTargetLabel(target)
}

func (p *NativePage) companionTargetOptionLabels(targets []hub.Target) []string {
	base := make([]string, len(targets))
	counts := make(map[string]int, len(targets))
	for i, target := range targets {
		label := p.companionTargetShortLabel(target)
		base[i] = label
		counts[label]++
	}
	labels := make([]string, len(targets))
	used := make(map[string]int, len(targets))
	for i, target := range targets {
		label := base[i]
		if counts[label] > 1 {
			host := target.BillingRoute
			if u, err := url.Parse(strings.TrimSpace(target.BillingRoute)); err == nil && u.Host != "" {
				host = u.Host
			}
			if host != "" {
				label += " (" + host + ")"
			}
		}
		used[label]++
		if used[label] > 1 {
			label = fmt.Sprintf("%s #%d", label, used[label])
		}
		labels[i] = label
	}
	return labels
}

func companionTargetAuditTooltip(target hub.Target) string {
	var parts []string
	if label := strings.TrimSpace(workspaceTargetLabel(target)); label != "" {
		parts = append(parts, label)
	}
	if src := strings.TrimSpace(target.AccountSource); src != "" {
		parts = append(parts, src)
	}
	if route := strings.TrimSpace(target.BillingRoute); route != "" {
		parts = append(parts, route)
	}
	return strings.Join(parts, " · ")
}

func (p *NativePage) setWorkspaceCompanionPermission(policy hub.PermissionPolicy) {
	v := &p.companions
	if v.busy || v.profile.ID == "" || v.profile.Deleted || v.profile.Target.EngineID != "alva" {
		return
	}
	if v.profile.PermissionPolicy.Effective() == policy.Effective() {
		return
	}
	next := v.profile
	next.PermissionPolicy = policy.Effective()
	sessionID := v.conversation.SessionID
	canSyncNow := sessionID != "" && !p.workspaceComposerRunning() && !hub.BlocksInput(p.detail.Session.Status)
	epoch := v.groupEpoch
	v.busy = true
	v.problem = ""
	go func() {
		saved, err := p.api().SaveCompanionProfile(p.ctx, next, next.Revision)
		if err == nil && canSyncNow {
			// Best-effort sync when idle; if the companion is currently running,
			// the saved profile policy takes effect automatically on the next turn.
			_ = p.api().SetPermissionPolicy(p.ctx, sessionID, saved.PermissionPolicy, false)
		}
		p.finishCompanionWork(func() {
			if v.groupEpoch != epoch || v.kind != "profile" || v.profile.ID != next.ID {
				if err == nil {
					p.reloadWorkspaceCompanions()
				}
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.profile = saved
			if v.approved {
				v.approvedProfiles = []hub.CompanionProfile{saved}
			}
			p.reloadWorkspaceCompanions()
		})
	}()
}

func (p *NativePage) switchWorkspaceCompanionModel(target hub.Target) {
	v := &p.companions
	if v.busy || v.profile.ID == "" || v.profile.Deleted {
		return
	}
	if product.ValidateConfiguredTarget(v.profile.Target, []hub.Target{target}) == nil {
		return
	}
	if v.conversation.SessionID != "" && p.selected == v.conversation.SessionID {
		if p.checkModelSwitchContext(target, true) {
			return
		}
	}
	p.applyWorkspaceCompanionModel(target)
}

func (p *NativePage) applyWorkspaceCompanionModel(target hub.Target) {
	v := &p.companions
	if v.busy || v.profile.ID == "" || v.profile.Deleted {
		return
	}
	next := v.profile
	next.Target = target
	if next.Target.EngineID != "alva" {
		next.PermissionPolicy = hub.PermissionAsk
	}
	epoch := v.groupEpoch
	v.busy = true
	v.problem = ""
	go func() {
		saved, err := p.api().SaveCompanionProfile(p.ctx, next, next.Revision)
		p.finishCompanionWork(func() {
			if v.groupEpoch != epoch || v.kind != "profile" || v.profile.ID != next.ID {
				if err == nil {
					p.reloadWorkspaceCompanions()
				}
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.profile = saved
			v.approved = false
			v.approvedProfiles = nil
			p.reloadWorkspaceCompanions()
		})
	}()
}

func (p *NativePage) buildWorkspacePrimaryBotSetup(c *ui.Context) {
	v := &p.companions
	p.ensurePrimaryBotSetupDraft(false)
	t := c.Theme()
	pl := theme.Of(c)

	ui.Scroll(c.Key("primary-bot-setup-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("primary-bot-setup-viewport")).FillWidth().AlignItems(ui.Center).Padding(theme.Space8, companionEditorGutter, theme.Space8).Children(func() {
			ui.Column(c.Key("primary-bot-setup-form")).Label("Primary Bot setup").FillWidth().MaxWidth(480).Gap(20).Children(func() {
				// Compact header: Bot icon + title only (no explanatory wall).
				ui.Row(c.Key("setup-title-row")).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Box(c.Key("setup-bot-icon")).Size(40, 40).Radius(theme.RadiusCard).Shrink(0).
						Background(theme.UI(pl.Subtle)).Center().Children(func() {
						ui.Icon(c, workspaceIcon("bot")).Size(20, 20).TextColor(t.Text)
					})
					kit.Text(c, "创建总助", kit.TextProps{Role: kit.RoleHeading, Strong: true, Key: "title"})
				})

				// Name.
				ui.Column(c.Key("setup-name-field")).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "名称").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
					workspaceControlInput(c, "primary-bot-name", &v.setup.draft.Name).
						Label("Primary Bot name").Placeholder(primaryBotDefaultName).FillWidth().Disabled(v.busy)
				})

				// Model / Account + Permission Policy side-by-side.
				ui.Row(c.Key("setup-route-row")).FillWidth().Gap(16).Wrap().AlignItems(ui.Start).Children(func() {
					ui.Column(c.Key("setup-target-field")).Grow(1).MinWidth(180).Gap(8).Children(func() {
						ui.Text(c, "模型与账号").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
						p.buildCompanionTargetField(c, "primary-bot", "Primary Bot", &v.setup.draft.Target)
					})
					ui.Column(c.Key("setup-policy-field")).Width(148).Shrink(0).Gap(8).Children(func() {
						ui.Text(c, "审批模式").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
						policy := "每次询问"
						if v.setup.draft.PermissionPolicy == hub.PermissionAuto {
							policy = "自动审批"
						}
						workspaceControlSelect(c, "primary-bot-policy", &policy, []string{"每次询问", "自动审批"}).
							Label("Primary Bot permission policy").FillWidth().Disabled(v.busy).OnChange(func() {
							v.setup.draft.PermissionPolicy = hub.PermissionAsk
							if policy == "自动审批" {
								v.setup.draft.PermissionPolicy = hub.PermissionAuto
							}
						})
					})
				})

				// Workspace path.
				ui.Column(c.Key("setup-workspace-field")).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "默认工作区").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
					workspaceControlInput(c, "primary-bot-workspace", &v.setup.draft.Workspace).
						Label("Primary Bot workspace").Placeholder("留空使用独立目录").
						Tooltip("首次会话建立后固定").FillWidth().Disabled(v.busy)
				})

				// Collapsible coordinator prompt editor (kept out of the way by default).
				ui.Column(c.Key("setup-role-section")).FillWidth().Gap(8).Children(func() {
					toggleLabel := "自定义总助职责"
					if v.setup.showRoleEdit {
						toggleLabel = "收起职责编辑"
					}
					kit.Button(c, toggleLabel, kit.ButtonProps{
						Key:     "primary-bot-toggle-role",
						Kind:    kit.Ghost,
						Icon:    kiticon.Sliders,
						OnClick: func() { v.setup.showRoleEdit = !v.setup.showRoleEdit },
					}).AlignSelf(ui.Start).Padding(0)
					if v.setup.showRoleEdit {
						workspaceControlTextArea(c, "primary-bot-role", &v.setup.draft.Role).
							Label("Primary Bot role").FillWidth().Height(112).Disabled(v.busy)
					}
				})

				// Actions.
				ui.Row(c.Key("setup-actions")).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					kit.Button(c, "创建总助", kit.ButtonProps{
						Key:      "primary-bot-create",
						Kind:     kit.Primary,
						Icon:     kiticon.Sparkles,
						Busy:     v.busy,
						Disabled: v.busy || !p.companionRouteReady(v.setup.draft.Target),
						OnClick:  p.savePrimaryBotSetup,
					}).Label("Create primary Bot")
					if p.api().Teams() != nil {
						kit.Button(c, "进入总控台", kit.ButtonProps{
							Key:      "primary-bot-skip-overview",
							Kind:     kit.Ghost,
							Disabled: v.busy,
							OnClick: func() {
								v.kind = "overview"
								v.userChoseOverview = true
								v.editor = ""
								v.selected = ""
								v.problem = ""
								p.reloadWorkspaceBot()
							},
						}).Label("Open bot control center")
					}
				})
			})
		})
	})
}

// A workspace can host several independent bots. Keep only the current
// conversation and its own workers, including while the roster is refreshing.
func (p *NativePage) privateAttention() hub.AttentionSnapshot {
	lead := p.botLeadSessionID()
	var scoped hub.AttentionSnapshot
	if lead == "" {
		return scoped
	}
	allowed := map[string]bool{lead: true}
	for _, member := range p.visibleBotOverview().Workers {
		if member.SessionID != "" {
			allowed[member.SessionID] = true
		}
	}
	for _, item := range p.companions.privatePanel.attention.Items {
		if !allowed[item.SessionID] {
			continue
		}
		scoped.Items = append(scoped.Items, item)
		switch item.Severity {
		case hub.AttentionOwnerTurn:
			scoped.OwnerTurnCount++
		case hub.AttentionProblem:
			scoped.ProblemCount++
		}
	}
	return scoped
}

func (p *NativePage) buildWorkspacePrivateRightPanel(c *ui.Context) {
	v := &p.companions
	ps := &v.privatePanel
	ps.ensureDefaults()
	t := c.Theme()
	pl := theme.Of(c)
	bot := p.botState()
	overview := p.visibleBotOverview()

	ui.Box(c.Key("private-panel-divider")).Width(1).FillHeight().Background(t.Border.Alpha(.6))
	panel := ui.Column(c.Key("private-right-panel")).Label("Bot activity right panel").Width(groupRightPanelWidth).Shrink(0).FillHeight().Gap(0)
	if width, _ := c.Size(); p.companionDetailWidth(width) < groupRightPanelWidth+268 {
		panel.Grow(1).Shrink(1).MinWidth(0)
	}
	panel.Children(func() {
		// Top tabs: 协作 / 待办 + Refresh + Close.
		ui.Row(c.Key("private-panel-header")).FillWidth().Height(64).Padding(0, 12).Gap(6).AlignItems(ui.Center).Children(func() {
			if p.api().Teams() != nil {
				activeWorkers := 0
				for _, w := range overview.Workers {
					if w.PumpActive || w.TaskStatus == hub.Running || w.WaitState != "" || w.TaskStatus == engine.Waiting {
						activeWorkers++
					}
				}
				p.buildPrivatePanelTabButton(c, privatePanelTabWorkers, "协作", kiticon.Users, activeWorkers, kit.BadgeAccent)
			}
			if p.api().Attention() != nil {
				p.buildPrivatePanelTabButton(c, privatePanelTabTodos, "待办", kiticon.Task, p.privateAttention().OwnerTurnCount, kit.BadgeDanger)
			}
			ui.Spacer(c)
			kit.IconButton(c, kiticon.Refresh, "Refresh bot activity panel", kit.IconButtonProps{
				Key:     "private-panel-refresh",
				Tooltip: "刷新",
				Busy:    ps.loading || bot.loading,
				OnClick: p.loadWorkspacePrivatePanel,
			}).AlignSelf(ui.Center)
			kit.IconButton(c, kiticon.Close, "Close bot activity panel", kit.IconButtonProps{
				Key:     "private-panel-close",
				Tooltip: "收起面板",
				OnClick: func() { p.toggleWorkspacePrivatePanel() },
			}).AlignSelf(ui.Center)
		})
		ui.Box(c.Key("private-panel-header-line")).Height(1).FillWidth().Background(t.Border.Alpha(.6))

		if ps.problem != "" {
			ui.Row(c.Key("private-panel-error")).FillWidth().Padding(8, 12).Background(theme.UI(pl.DangerBg)).Children(func() {
				ui.Text(c, ps.problem).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap().FillWidth()
			})
		}

		if thread := ps.thread; thread != nil && ps.tab == privatePanelTabWorkers && thread.addr.lead == p.botLeadSessionID() {
			p.buildWorkerThreadHeader(c, thread, ps.closeThread)
			p.buildWorkerThread(c, thread, true)
			return
		}
		ui.Scroll(c.Key("private-panel-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c.Key("private-panel-body")).FillWidth().Padding(12).Gap(10).Children(func() {
				if ps.tab == privatePanelTabTodos && p.api().Attention() != nil {
					p.buildPrivatePanelAttentionTab(c)
				} else if p.api().Teams() != nil {
					p.buildPrivatePanelWorkersTab(c)
				} else {
					p.buildPrivatePanelAttentionTab(c)
				}
			})
		})
	})
}

func (p *NativePage) buildPrivatePanelTabButton(c *ui.Context, tab, label string, icon kiticon.Name, count int, badgeTone kit.BadgeTone) {
	ps := &p.companions.privatePanel
	t := c.Theme()
	selected := ps.tab == tab
	btn := ui.ButtonBase(c.Key("private-panel-tab-"+tab)).Label(label).Height(theme.ControlHeight).Padding(0, 8).Gap(6).
		Radius(theme.RadiusCtrl).AlignItems(ui.Center).Selected(selected).OnClick(func() {
		ps.closeThread()
		ps.tab = tab
		ps.problem = ""
		p.loadWorkspacePrivatePanel()
	})
	if selected {
		btn.Background(workspacePalette(c).selection)
	} else if btn.Hovered() {
		btn.Background(t.SurfaceHover)
	}
	btn.Children(func() {
		tone := kit.ToneSecondary
		textColor := t.TextMuted
		if selected {
			tone = kit.ToneAccent
			textColor = t.Text
		}
		kit.Icon(c, icon, kit.IconProps{Small: true, Tone: tone})
		ui.Text(c, label).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(textColor).SingleLine()
		if count > 0 {
			kit.Badge(c, fmt.Sprintf("%d", count), kit.BadgeProps{Tone: badgeTone, Key: "pb-" + tab}).AlignSelf(ui.Center)
		}
	})
}

func (p *NativePage) buildPrivatePanelWorkersTab(c *ui.Context) {
	bot := p.botState()
	overview := p.visibleBotOverview()
	t := c.Theme()
	pl := theme.Of(c)
	hasLead := overview.LeadSessionID != ""

	// Compact controls strip: auto-wake + stop all when active.
	if hasLead {
		ui.Row(c.Key("private-workers-controls")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			p.buildBotWakeChoice(c, overview.AutoWake, "private-panel-autowake", bot.acting || p.api().Operations == nil)
			ui.Spacer(c)
			if botOverviewIsActive(overview) {
				kit.Button(c, "全部停止", kit.ButtonProps{
					Key:      "private-panel-stop-all",
					Kind:     kit.Danger,
					Icon:     kiticon.Stop,
					Disabled: bot.acting,
					OnClick:  p.stopWorkspaceBotAll,
				})
			}
		})
	}

	if len(overview.PendingInteractions) > 0 {
		ui.Column(c.Key("private-workers-pending")).FillWidth().Padding(10).Gap(6).Radius(theme.RadiusCard).
			Background(theme.UI(pl.WarningBg)).Children(func() {
			ui.Row(c.Key("pwp-head")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				kit.Icon(c, kiticon.Warning, kit.IconProps{Small: true, Tone: kit.ToneWarning})
				ui.Text(c, fmt.Sprintf("待处理 %d", len(overview.PendingInteractions))).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(theme.UI(pl.Warning))
			})
			for _, item := range overview.PendingInteractions {
				item := item
				kind, summary := botPendingKindAndSummary(item)
				ui.Row(c.Key("pwp-item-" + item.WorkerID)).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, item.WorkerName+" · "+kind+" · "+summary).FontSize(workspaceFontCaption).TextColor(t.Text).Wrap().Grow(1).MinWidth(0)
					kit.Button(c, "处理", kit.ButtonProps{
						Key:      "pwp-jump-" + item.WorkerID,
						Kind:     kit.Primary,
						Disabled: item.SessionID == "",
						OnClick:  func() { p.jumpWorkspaceBotSession(item.SessionID) },
					})
				})
			}
		})
	}

	if len(overview.Workers) == 0 {
		kit.EmptyState(c, kit.EmptyStateProps{Key: "private-workers-empty", Icon: kiticon.Users, Title: "暂无协作中的 Agent"}).Margin(20, 0, 0, 0)
		return
	}

	for _, row := range reviewAssignmentRows(overview.Workers) {
		w := row.BotWorkerItem
		badgeText, badgeTone := botWorkerStatusBadge(w)
		ui.Column(c.Key("pw-card-" + w.ID)).FillWidth().Padding(10).Gap(6).Radius(theme.RadiusCard).
			Background(theme.UI(pl.Subtle)).Children(func() {
			ui.Row(c.Key("pw-head-" + w.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				kit.Badge(c, badgeText, kit.BadgeProps{Tone: badgeTone, Key: "st-" + w.ID}).AlignSelf(ui.Center)
				ui.Text(c, w.Name).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0).Tooltip(w.Name)
				if row.review != "" {
					kit.Text(c, row.review, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "review"}).MinWidth(0).MaxWidth(124).Shrink(1).Tooltip(strings.TrimSpace(row.review + "  " + w.Route))
				} else if w.EngineID != "" {
					kit.Text(c, w.EngineID, kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, SingleLine: true})
				}
			})
			if snippet := strings.TrimSpace(w.Snippet); snippet != "" && snippet != strings.TrimSpace(w.Error) {
				ui.Text(c, snippet).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap().FillWidth()
			}
			if w.Error != "" {
				ui.Text(c, w.Error).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap().FillWidth()
			}
			ui.Row(c.Key("pw-act-" + w.ID)).FillWidth().Gap(6).Justify(ui.End).Children(func() {
				kit.Button(c, "消息", kit.ButtonProps{Key: "pw-mail-" + w.ID, Kind: kit.Ghost, Icon: kiticon.Chat, Disabled: w.SessionID == "" || overview.TeamID == "", OnClick: func() {
					if p.botLeadSessionID() != overview.LeadSessionID {
						return
					}
					ps := &p.companions.privatePanel
					ps.closeThread()
					ps.thread = p.newWorkerThread(overview.LeadSessionID, overview.TeamID, w.ID, w.SessionID, w.Name)
				}}).Label("Message worker " + w.Name).Tooltip("查看往来消息并留言")
				kit.Button(c, "查看过程", kit.ButtonProps{
					Key:      "pw-open-" + w.ID,
					Kind:     kit.Secondary,
					Disabled: w.SessionID == "",
					OnClick:  func() { p.jumpWorkspaceBotSession(w.SessionID) },
				}).Label("Inspect worker " + w.Name)
			})
		})
	}
}

func (p *NativePage) buildPrivatePanelAttentionTab(c *ui.Context) {
	attention := p.privateAttention()
	t := c.Theme()
	pl := theme.Of(c)

	if len(attention.Items) == 0 {
		kit.EmptyState(c, kit.EmptyStateProps{Key: "private-att-empty", Icon: kiticon.Check, Title: "无待办"}).Margin(20, 0, 0, 0)
		return
	}
	for _, item := range attention.Items {
		item := item
		ui.Column(c.Key("patt-card-" + item.ID)).FillWidth().Padding(10).Gap(6).Radius(theme.RadiusCard).
			Background(theme.UI(pl.Subtle)).Children(func() {
			ui.Row(c.Key("patt-head-" + item.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				kindLabel, tone := attentionKindBadge(item)
				kit.Badge(c, kindLabel, kit.BadgeProps{Tone: tone, Key: "pk-" + item.ID})
				ui.Text(c, item.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0).Tooltip(item.Title)
			})
			if item.Summary != "" {
				ui.Text(c, item.Summary).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap().FillWidth()
			}
			if item.SessionID != "" {
				ui.Row(c.Key("patt-act-" + item.ID)).FillWidth().Justify(ui.End).Children(func() {
					kit.Button(c, "查看", kit.ButtonProps{
						Key:  "patt-open-" + item.ID,
						Kind: kit.Secondary,
						OnClick: func() {
							p.selectSession(item.SessionID)
							p.setPane("")
						},
					}).Label("Open session " + item.SessionID)
				})
			}
		})
	}
}
