//go:build desktop

package hubdesktop

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	groupPanelTabAttention = "attention"
	groupPanelTabGitHub    = "github"
	groupRightPanelWidth   = 320
)

type workspaceCompanionPanelState struct {
	open               bool
	initialized        bool
	userToggled        bool
	tab                string // "attention" | "github"
	groupID            string
	loading            bool
	refreshing         bool
	reloadAfterRefresh bool
	acting             bool
	editingConfig      bool
	reposInput         string
	hostApproved       bool
	mergeMethod        hub.PullRequestMergeMethod
	confirmMergeID     string
	selectedPRID       string
	attention          hub.AttentionSnapshot
	prs                hub.PullRequestSnapshot
	preflight          map[string]hub.PullRequestConflictPreflight
	problem            string
	notice             string
	loadGen            uint64
	actGen             uint64
}

func (s *workspaceCompanionPanelState) ensureDefaults() {
	if !s.initialized {
		s.initialized = true
		s.open = true
	}
	if s.tab == "" {
		s.tab = groupPanelTabAttention
	}
	if s.mergeMethod == "" {
		s.mergeMethod = hub.PRMergeSquash
	}
}

func (s *workspaceCompanionPanelState) bindGroup(groupID string) {
	s.ensureDefaults()
	if s.groupID == groupID {
		return
	}
	s.groupID = groupID
	s.loading, s.refreshing, s.reloadAfterRefresh = false, false, false
	s.syncConfigForm(hub.PullRequestConfig{}, groupID)
	s.acting = false
	s.editingConfig = false
	s.confirmMergeID = ""
	s.selectedPRID = ""
	s.attention = hub.AttentionSnapshot{}
	s.prs = hub.PullRequestSnapshot{}
	s.preflight = nil
	s.problem = ""
	s.notice = ""
	s.loadGen++
	s.actGen++
}

func (s *workspaceCompanionPanelState) syncConfigForm(cfg hub.PullRequestConfig, groupID string) {
	s.reposInput = strings.Join(cfg.GroupRepos[groupID], ", ")
	s.hostApproved = cfg.Enabled && cfg.HostAccessApproved
	if cfg.DefaultMergeMethod != "" {
		s.mergeMethod = cfg.DefaultMergeMethod
	} else {
		s.mergeMethod = hub.PRMergeSquash
	}
}

func (p *NativePage) toggleWorkspaceGroupPanelVisible(currentlyVisible bool) {
	v := &p.companions
	v.panel.ensureDefaults()
	v.panel.userToggled = true
	v.panel.open = !currentlyVisible
	if v.panel.open && v.kind == "group" && v.group.ID != "" {
		p.loadWorkspaceGroupPanel(false)
	}
}

func (p *NativePage) toggleWorkspaceGroupPanel() {
	v := &p.companions
	v.panel.ensureDefaults()
	p.toggleWorkspaceGroupPanelVisible(v.panel.open)
}

func (p *NativePage) openWorkspaceGroupPanelTab(tab string) {
	v := &p.companions
	v.panel.ensureDefaults()
	v.panel.userToggled = true
	v.panel.open = true
	v.panel.tab = tab
	if v.kind == "group" && v.group.ID != "" {
		p.loadWorkspaceGroupPanel(false)
	}
}

// loadWorkspaceGroupPanel reads cached group-scoped Attention and PR snapshots.
// When refreshRemote is true, it triggers an explicit on-demand GitHub PR refresh.
func (p *NativePage) loadWorkspaceGroupPanel(refreshRemote bool) {
	v := &p.companions
	if v.kind != "group" || v.group.ID == "" {
		return
	}
	ps := &v.panel
	ps.bindGroup(v.group.ID)

	groupID := v.group.ID
	workspace := v.group.Workspace
	attPort := p.api().Attention()
	prPort := p.api().PullRequests()
	if attPort == nil && prPort == nil {
		return
	}

	// A remote refresh supersedes a stale cache read. While it's running,
	// coalesce local reads and never issue a second remote request.
	if ps.refreshing {
		if !refreshRemote {
			ps.reloadAfterRefresh = true
		}
		return
	}
	ps.loading, ps.refreshing = true, refreshRemote
	ps.problem = ""
	ps.loadGen++
	gen := ps.loadGen

	go func() {
		var (
			attSnap hub.AttentionSnapshot
			prSnap  hub.PullRequestSnapshot
			err     error
		)
		if prPort != nil {
			if refreshRemote {
				prSnap, err = prPort.Refresh(p.ctx, hub.PullRequestQuery{GroupID: groupID})
			} else {
				prSnap, err = prPort.Snapshot(p.ctx, hub.PullRequestQuery{GroupID: groupID})
			}
		}
		if attPort != nil {
			var attErr error
			attSnap, attErr = attPort.Query(p.ctx, hub.AttentionQuery{GroupID: groupID, Workspace: workspace})
			if err == nil {
				err = attErr
			}
		}
		p.dispatch(func() {
			if ps.loadGen != gen || v.group.ID != groupID {
				return
			}
			ps.loading, ps.refreshing = false, false
			reload := ps.reloadAfterRefresh
			ps.reloadAfterRefresh = false
			if reload && err == nil {
				p.loadWorkspaceGroupPanel(false)
				return
			}
			ps.attention = attSnap
			ps.prs = prSnap
			if !ps.editingConfig {
				ps.syncConfigForm(prSnap.Config, groupID)
			}
			if err != nil {
				ps.problem = err.Error()
			} else {
				ps.problem = ""
			}
		})
	}()
}

func (p *NativePage) saveWorkspaceGroupPRConfig() {
	v := &p.companions
	ps := &v.panel
	prPort := p.api().PullRequests()
	if prPort == nil || v.group.ID == "" || ps.acting {
		return
	}
	groupID := v.group.ID
	next := ps.prs.Config
	next.GroupRepos = maps.Clone(next.GroupRepos)
	next.Enabled = ps.hostApproved
	next.HostAccessApproved = ps.hostApproved
	next.DefaultMergeMethod = ps.mergeMethod
	if next.GroupRepos == nil {
		next.GroupRepos = make(map[string][]string)
	}
	var repos []string
	for _, part := range strings.Split(ps.reposInput, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			repos = append(repos, part)
		}
	}
	if len(repos) == 0 {
		delete(next.GroupRepos, groupID)
	} else {
		next.GroupRepos[groupID] = repos
	}

	ps.acting = true
	ps.problem = ""
	ps.notice = ""
	ps.actGen++
	gen := ps.actGen
	go func() {
		saved, err := prPort.SaveConfig(p.ctx, next)
		p.dispatch(func() {
			if ps.actGen != gen || v.group.ID != groupID {
				return
			}
			ps.acting = false
			if err != nil {
				ps.problem = err.Error()
				return
			}
			ps.prs.Config = saved
			ps.editingConfig = false
			ps.syncConfigForm(saved, groupID)
			ps.notice = "已保存仓库配置"
			p.loadWorkspaceGroupPanel(false)
		})
	}()
}

func (p *NativePage) mergeWorkspaceGroupPR(pr hub.PullRequestItem) {
	v := &p.companions
	ps := &v.panel
	prPort := p.api().PullRequests()
	if prPort == nil || v.group.ID == "" || ps.acting {
		return
	}
	groupID := v.group.ID
	method := ps.prs.Config.DefaultMergeMethod
	if method == "" {
		method = hub.PRMergeSquash
	}
	req := hub.PullRequestMergeRequest{
		OpID:            fmt.Sprintf("merge:%s:%s:%d", pr.ID, pr.HeadSHA, time.Now().UTC().UnixMilli()),
		Repo:            pr.Repo,
		Number:          pr.Number,
		ExpectedHeadSHA: pr.HeadSHA,
		Method:          method,
	}
	ps.acting = true
	ps.problem = ""
	ps.notice = ""
	ps.actGen++
	gen := ps.actGen
	go func() {
		op, err := prPort.Merge(p.ctx, req)
		p.dispatch(func() {
			if ps.actGen != gen || v.group.ID != groupID {
				return
			}
			ps.acting = false
			ps.confirmMergeID = ""
			if err != nil {
				ps.problem = err.Error()
				return
			}
			ps.notice = op.Message
			p.loadWorkspaceGroupPanel(false)
		})
	}()
}

func (p *NativePage) overrideWorkspaceGroupPR(pr hub.PullRequestItem, status hub.PullRequestReviewStatus) {
	v := &p.companions
	ps := &v.panel
	prPort := p.api().PullRequests()
	if prPort == nil || v.group.ID == "" || ps.acting {
		return
	}
	groupID := v.group.ID
	req := hub.PullRequestOverrideRequest{
		Repo:   pr.Repo,
		Number: pr.Number,
		Status: status,
	}
	ps.acting = true
	ps.problem = ""
	ps.notice = ""
	ps.actGen++
	gen := ps.actGen
	go func() {
		op, err := prPort.Override(p.ctx, req)
		p.dispatch(func() {
			if ps.actGen != gen || v.group.ID != groupID {
				return
			}
			ps.acting = false
			if err != nil {
				ps.problem = err.Error()
				return
			}
			ps.notice = op.Message
			p.loadWorkspaceGroupPanel(false)
		})
	}()
}

func (p *NativePage) preflightWorkspaceGroupPRConflicts(pr hub.PullRequestItem) {
	v := &p.companions
	ps := &v.panel
	prPort := p.api().PullRequests()
	if prPort == nil || v.group.ID == "" || ps.acting {
		return
	}
	groupID := v.group.ID
	workspace := v.group.Workspace
	ps.acting = true
	ps.problem = ""
	ps.notice = ""
	ps.actGen++
	gen := ps.actGen
	go func() {
		res, err := prPort.PreflightConflicts(p.ctx, workspace, pr.BaseRef, pr.HeadSHA, pr.Number)
		p.dispatch(func() {
			if ps.actGen != gen || v.group.ID != groupID {
				return
			}
			ps.acting = false
			if ps.preflight == nil {
				ps.preflight = make(map[string]hub.PullRequestConflictPreflight)
			}
			ps.preflight[pr.ID] = res
			if err != nil {
				ps.problem = err.Error()
				return
			}
			if !res.Checked {
				ps.notice = res.Reason
			} else if res.Clean {
				ps.notice = pr.ID + " 本地预检无冲突"
			} else {
				ps.notice = fmt.Sprintf("%s 检测到 %d 处冲突", pr.ID, len(res.ConflictFiles))
			}
		})
	}()
}

func (p *NativePage) stageWorkspaceGroupPRPrompt(pr hub.PullRequestItem) {
	v := &p.companions
	short := pr.HeadSHA
	if len(short) > 9 {
		short = short[:9]
	}
	action := "审阅并给出合并建议"
	if pr.Mergeable == "CONFLICTING" {
		action = "定位并解决合并冲突"
	} else if pr.CI.State == "failed" {
		action = "排查并修复失败的 CI 检查"
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("请处理 PR %s（%s，head %s）：%s。", pr.ID, pr.Title, short, action))
	if pr.URL != "" {
		lines = append(lines, pr.URL)
	}
	if pf, ok := v.panel.preflight[pr.ID]; ok && pf.Checked && !pf.Clean && len(pf.ConflictFiles) > 0 {
		lines = append(lines, "预检冲突文件："+strings.Join(pf.ConflictFiles, ", "))
	}
	if v.prompt != "" {
		v.prompt += "\n\n"
	}
	v.prompt += strings.Join(lines, "\n")
}

const groupPanelAutoOpenMinWidth float32 = 1080

func (p *NativePage) workspaceGroupPanelVisible(viewportWidth float32) bool {
	v := &p.companions
	if v.kind != "group" || v.group.ID == "" || v.editor != "" || v.experience.open || v.knowledge.open {
		return false
	}
	if p.api().Attention() == nil && p.api().PullRequests() == nil {
		return false
	}
	if v.panel.userToggled {
		return v.panel.open
	}
	// Auto-fold on narrow windows (<1080px) so the center group chat keeps full room;
	// on wide windows open by default alongside the group conversation.
	if viewportWidth > 0 && viewportWidth < groupPanelAutoOpenMinWidth {
		return false
	}
	return v.panel.open || !v.panel.initialized
}

func (p *NativePage) buildWorkspaceGroupRightPanel(c *ui.Context) {
	v := &p.companions
	ps := &v.panel
	ps.ensureDefaults()
	t := c.Theme()
	pl := theme.Of(c)

	ui.Box(c.Key("group-panel-divider")).Width(1).FillHeight().Background(t.Border.Alpha(.6))
	ui.Column(c.Key("group-right-panel")).Label("Group right panel").Width(groupRightPanelWidth).Shrink(0).FillHeight().Gap(0).Children(func() {
		// Top tab bar: 待办 / GitHub + Refresh + Close.
		ui.Row(c.Key("group-panel-header")).FillWidth().Height(workspaceBotHeaderHeight).Padding(0, 12).Gap(6).AlignItems(ui.Center).Children(func() {
			p.buildGroupPanelTabButton(c, groupPanelTabAttention, "待办", kiticon.Task, ps.attention.OwnerTurnCount, kit.BadgeDanger)
			if p.api().PullRequests() != nil {
				readyCount := countReadyPRs(ps.prs.Items)
				p.buildGroupPanelTabButton(c, groupPanelTabGitHub, "GitHub", kiticon.Branch, readyCount, kit.BadgeSuccess)
			}
			ui.Spacer(c)
			if ps.tab == groupPanelTabGitHub && p.api().PullRequests() != nil {
				kit.IconButton(c, kiticon.Sliders, "Configure group GitHub repos", kit.IconButtonProps{
					Key:     "group-pr-config-toggle",
					Tooltip: "仓库配置",
					OnClick: func() {
						ps.editingConfig = !ps.editingConfig
						ps.syncConfigForm(ps.prs.Config, v.group.ID)
					},
				}).AlignSelf(ui.Center)
			}
			kit.IconButton(c, kiticon.Refresh, "Refresh group panel", kit.IconButtonProps{
				Key:      "group-panel-refresh",
				Tooltip:  "刷新",
				Busy:     ps.refreshing || (ps.loading && ps.tab != groupPanelTabGitHub),
				Disabled: ps.acting,
				OnClick: func() {
					p.loadWorkspaceGroupPanel(ps.tab == groupPanelTabGitHub)
				},
			}).AlignSelf(ui.Center)
			kit.IconButton(c, kiticon.Close, "Close group panel", kit.IconButtonProps{
				Key:     "group-panel-close",
				Tooltip: "收起面板",
				OnClick: func() {
					ps.userToggled = true
					ps.open = false
				},
			}).AlignSelf(ui.Center)
		})
		ui.Box(c.Key("group-panel-header-line")).Height(1).FillWidth().Background(t.Border.Alpha(.6))

		if ps.problem != "" {
			ui.Row(c.Key("group-panel-error")).FillWidth().Padding(8, 12).Background(theme.UI(pl.DangerBg)).Children(func() {
				ui.Text(c, ps.problem).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap().FillWidth()
			})
		}
		if ps.notice != "" {
			ui.Row(c.Key("group-panel-notice")).FillWidth().Padding(6, 12).Background(theme.UI(pl.Subtle)).Children(func() {
				ui.Text(c, ps.notice).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap().FillWidth()
			})
		}

		ui.Scroll(c.Key("group-panel-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c.Key("group-panel-body")).FillWidth().Padding(12).Gap(10).Children(func() {
				if ps.tab == groupPanelTabGitHub && p.api().PullRequests() != nil {
					p.buildGroupPanelGitHubTab(c)
				} else {
					p.buildGroupPanelAttentionTab(c)
				}
			})
		})
	})
}

func (p *NativePage) buildGroupPanelTabButton(c *ui.Context, tab, label string, icon kiticon.Name, count int, badgeTone kit.BadgeTone) {
	ps := &p.companions.panel
	t := c.Theme()
	selected := ps.tab == tab
	btn := ui.ButtonBase(c.Key("group-panel-tab-"+tab)).Label(label).Height(theme.ControlHeight).Padding(0, 8).Gap(6).
		Radius(theme.RadiusCtrl).AlignItems(ui.Center).Selected(selected).OnClick(func() {
		ps.tab = tab
		ps.problem = ""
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
			kit.Badge(c, fmt.Sprintf("%d", count), kit.BadgeProps{Tone: badgeTone, Key: "b-" + tab})
		}
	})
}

func (p *NativePage) buildGroupPanelAttentionTab(c *ui.Context) {
	v := &p.companions
	ps := &v.panel
	t := c.Theme()
	pl := theme.Of(c)

	if len(ps.attention.Items) == 0 {
		kit.EmptyState(c, kit.EmptyStateProps{Key: "group-att-empty", Icon: kiticon.Check, Title: "无待办"}).Margin(24, 0, 0, 0)
		return
	}
	for _, item := range ps.attention.Items {
		item := item
		ui.Column(c.Key("att-card-" + item.ID)).FillWidth().Padding(10).Gap(6).Radius(theme.RadiusCard).
			Background(theme.UI(pl.Subtle)).Children(func() {
			ui.Row(c.Key("att-head-" + item.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				kindLabel, tone := attentionKindBadge(item)
				kit.Badge(c, kindLabel, kit.BadgeProps{Tone: tone, Key: "k-" + item.ID})
				ui.Text(c, item.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0).Tooltip(item.Title)
			})
			if item.Summary != "" {
				ui.Text(c, item.Summary).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap().FillWidth()
			}
			ui.Row(c.Key("att-act-" + item.ID)).FillWidth().Gap(6).Justify(ui.End).Children(func() {
				if item.Kind == hub.AttentionKindPullReview {
					kit.Button(c, "处理", kit.ButtonProps{
						Key:  "att-open-pr-" + item.ID,
						Kind: kit.Secondary,
						OnClick: func() {
							ps.tab = groupPanelTabGitHub
							ps.selectedPRID = item.TargetID
						},
					}).Label("Open pull request " + item.TargetID)
				} else if item.SessionID != "" {
					kit.Button(c, "查看", kit.ButtonProps{
						Key:  "att-open-sess-" + item.ID,
						Kind: kit.Secondary,
						OnClick: func() {
							p.selectSession(item.SessionID)
							p.setPane("")
						},
					}).Label("Open session " + item.SessionID)
				}
			})
		})
	}
}

func (p *NativePage) buildGroupPanelGitHubTab(c *ui.Context) {
	v := &p.companions
	ps := &v.panel
	t := c.Theme()
	pl := theme.Of(c)

	boundRepos := ps.prs.Config.GroupRepos[v.group.ID]
	if ps.editingConfig || !ps.prs.Config.Enabled || !ps.prs.Config.HostAccessApproved || len(boundRepos) == 0 {
		ui.Column(c.Key("group-pr-config-form")).FillWidth().Padding(10).Gap(8).Radius(theme.RadiusCard).
			Background(theme.UI(pl.Subtle)).Children(func() {
			ui.Text(c, "GitHub 仓库").FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
			kit.Input(c, &ps.reposInput, kit.InputProps{
				Key:         "group-pr-repos-input",
				Label:       "Group GitHub repositories",
				Placeholder: "owner/repo（多个用逗号分隔）",
			}).FillWidth().Disabled(ps.acting).OnChange(func() { ps.editingConfig = true })
			workspaceControlCheckbox(c, "group-pr-host-approve", &ps.hostApproved, "启用并授权本机 gh 访问").
				FillWidth().Disabled(ps.acting).OnChange(func() { ps.editingConfig = true })
			ui.Row(c.Key("group-pr-cfg-actions")).FillWidth().Gap(6).Justify(ui.End).Children(func() {
				if ps.editingConfig {
					kit.Button(c, "取消", kit.ButtonProps{
						Key:  "group-pr-cfg-cancel",
						Kind: kit.Ghost,
						OnClick: func() {
							ps.editingConfig = false
							ps.syncConfigForm(ps.prs.Config, v.group.ID)
						},
					}).Label("Cancel GitHub repository config")
				}
				kit.Button(c, "保存", kit.ButtonProps{
					Key:      "group-pr-cfg-save",
					Kind:     kit.Primary,
					Disabled: ps.acting || ps.refreshing,
					OnClick:  p.saveWorkspaceGroupPRConfig,
				}).Label("Save GitHub repository config")
			})
		})
		if len(ps.prs.Items) == 0 {
			return
		}
	}

	if len(ps.prs.Items) == 0 {
		kit.EmptyState(c, kit.EmptyStateProps{Key: "group-pr-empty", Icon: kiticon.Branch, Title: "暂无打开的 PR"}).Margin(18, 0, 0, 0)
		return
	}

	for _, pr := range ps.prs.Items {
		pr := pr
		short := pr.HeadSHA
		if len(short) > 9 {
			short = short[:9]
		}
		ui.Column(c.Key("pr-card-" + pr.ID)).FillWidth().Padding(10).Gap(6).Radius(theme.RadiusCard).
			Background(theme.UI(pl.Subtle)).Children(func() {
			ui.Row(c.Key("pr-top-" + pr.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				verdictLabel, verdictTone := prVerdictBadge(pr)
				kit.Badge(c, verdictLabel, kit.BadgeProps{Tone: verdictTone, Key: "v-" + pr.ID})
				if pr.ReviewStale {
					kit.Badge(c, "已更新", kit.BadgeProps{Tone: kit.BadgeWarning, Key: "st-" + pr.ID})
				}
				ui.Text(c, fmt.Sprintf("#%d", pr.Number)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
				ui.Spacer(c)
				ui.Text(c, short).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
			})
			ui.Text(c, pr.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Wrap().FillWidth()
			meta := fmt.Sprintf("%s · %s → %s", pr.Author, pr.HeadRef, pr.BaseRef)
			if pr.CI.State != "" && pr.CI.State != "none" {
				meta += " · CI " + pr.CI.State
			}
			ui.Text(c, meta).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap().FillWidth()

			if pr.Mergeable == "CONFLICTING" || pr.Risks.APIChange || pr.Risks.PerfRegression || pr.LabelUnverified {
				var flags []string
				if pr.Mergeable == "CONFLICTING" {
					flags = append(flags, "有合并冲突")
				}
				if pr.Risks.APIChange {
					flags = append(flags, "公开 API 变更")
				}
				if pr.Risks.PerfRegression {
					flags = append(flags, "性能风险")
				}
				if pr.LabelUnverified {
					flags = append(flags, "Approved 标签未核验")
				}
				ui.Text(c, strings.Join(flags, " · ")).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap().FillWidth()
			}

			if pf, ok := ps.preflight[pr.ID]; ok && pf.Checked && !pf.Clean && len(pf.ConflictFiles) > 0 {
				ui.Text(c, "冲突文件："+strings.Join(pf.ConflictFiles, ", ")).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap().FillWidth()
			}

			if ps.confirmMergeID == pr.ID {
				method := ps.prs.Config.DefaultMergeMethod
				if method == "" {
					method = hub.PRMergeSquash
				}
				ui.Column(c.Key("pr-confirm-" + pr.ID)).FillWidth().Padding(8).Gap(6).Radius(theme.RadiusCtrl).
					Background(theme.UI(pl.DangerBg)).Children(func() {
					ui.Text(c, fmt.Sprintf("确认以 %s 合并 %s @ %s？", method, pr.ID, short)).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap().FillWidth()
					ui.Row(c.Key("pr-confirm-row-" + pr.ID)).FillWidth().Gap(6).Justify(ui.End).Children(func() {
						kit.Button(c, "取消", kit.ButtonProps{
							Key:     "pr-merge-cancel-" + pr.ID,
							Kind:    kit.Ghost,
							OnClick: func() { ps.confirmMergeID = "" },
						})
						kit.Button(c, "确认合并", kit.ButtonProps{
							Key:      "pr-merge-confirm-" + pr.ID,
							Kind:     kit.Danger,
							Disabled: ps.acting,
							OnClick:  func() { p.mergeWorkspaceGroupPR(pr) },
						}).Label("Confirm merge " + pr.ID)
					})
				})
			} else {
				ui.Row(c.Key("pr-actions-" + pr.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					canMerge := !pr.IsDraft && pr.Mergeable != "CONFLICTING"
					kit.Button(c, "合并", kit.ButtonProps{
						Key:      "pr-merge-" + pr.ID,
						Kind:     kit.Primary,
						Disabled: ps.acting || !canMerge,
						OnClick:  func() { ps.confirmMergeID = pr.ID },
					}).Label("Merge " + pr.ID)
					kit.Button(c, "发到群聊", kit.ButtonProps{
						Key:      "pr-stage-" + pr.ID,
						Kind:     kit.Secondary,
						Disabled: v.group.Deleted,
						OnClick:  func() { p.stageWorkspaceGroupPRPrompt(pr) },
					}).Label("Stage PR to group chat " + pr.ID)
					ui.Spacer(c)
					kit.IconButton(c, kiticon.More, "More PR actions "+pr.ID, kit.IconButtonProps{
						Key:      "pr-more-" + pr.ID,
						Tooltip:  "更多操作",
						Disabled: ps.acting,
					}).AlignSelf(ui.Center).Menu(func(m *ui.Menu) {
						if m.Item("改判为已通过").Chosen() {
							p.overrideWorkspaceGroupPR(pr, hub.PRReviewApproved)
						}
						if m.Item("改判为需修改").Chosen() {
							p.overrideWorkspaceGroupPR(pr, hub.PRReviewChangesRequested)
						}
						m.Separator()
						if m.Item("零 Token 本地冲突预检").Chosen() {
							p.preflightWorkspaceGroupPRConflicts(pr)
						}
					})
				})
			}
		})
	}
}

func attentionKindBadge(item hub.AttentionItem) (string, kit.BadgeTone) {
	switch item.Kind {
	case hub.AttentionKindApproval:
		return "审批", kit.BadgeDanger
	case hub.AttentionKindQuestion:
		return "问答", kit.BadgeDanger
	case hub.AttentionKindWait:
		return "等待", kit.BadgeWarning
	case hub.AttentionKindPullReview:
		if item.Severity == hub.AttentionProblem {
			return "PR", kit.BadgeWarning
		}
		return "PR", kit.BadgeDanger
	case hub.AttentionKindOffer:
		return "提案", kit.BadgeDanger
	default:
		return "失败", kit.BadgeWarning
	}
}

func prVerdictBadge(pr hub.PullRequestItem) (string, kit.BadgeTone) {
	if pr.IsDraft {
		return "草稿", kit.BadgeNeutral
	}
	switch pr.ReviewStatus {
	case hub.PRReviewApproved:
		return "已通过", kit.BadgeSuccess
	case hub.PRReviewChangesRequested:
		return "需修改", kit.BadgeDanger
	case hub.PRReviewNeedsDecision:
		return "待拍板", kit.BadgeWarning
	default:
		return "待审", kit.BadgeNeutral
	}
}

func countReadyPRs(items []hub.PullRequestItem) int {
	n := 0
	for _, pr := range items {
		if !pr.IsDraft && pr.ReviewStatus == hub.PRReviewApproved && pr.Mergeable != "CONFLICTING" && !pr.ReviewStale {
			n++
		}
	}
	return n
}
