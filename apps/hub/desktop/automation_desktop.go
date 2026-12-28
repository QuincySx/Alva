//go:build desktop

package hubdesktop

import (
	"fmt"
	"strconv"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type automationPane struct {
	Entries                                   []hub.Automation
	Title, Prompt, Interval, EditID, DeleteID string
	Revision, DeleteRevision                  uint64
	fromScope, creating                       bool
}

func (p *NativePage) openAutomations() {
	if p.selected == "" || p.paneBusy || p.api().Automations() == nil {
		return
	}
	if p.pane == "workspace-scope" && p.settingsScope.destination == "automation" {
		// Explicitly opening a scope starts a new action even if the task did
		// not change. Refreshes within the pane must retain the current draft.
		p.automation = automationPane{fromScope: true, creating: p.settingsScope.newAutomation}
	} else if p.pane != "automations" {
		p.automation.fromScope = false
	}
	p.setPane("automations")
	if p.automation.Interval == "" {
		p.automation.Interval = "60"
	}
	id, generation := p.selected, p.generation
	p.paneBusy = true
	go func() {
		entries, err := p.api().Automations().List(p.ctx, id)
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation || p.pane != "automations" {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.automation.Entries = entries
			if p.automation.DeleteID != "" {
				current := false
				for _, entry := range entries {
					if entry.ID == p.automation.DeleteID && entry.Revision == p.automation.DeleteRevision {
						current = true
						break
					}
				}
				if !current {
					p.automation.DeleteID, p.automation.DeleteRevision = "", 0
				}
			}
		})
	}()
}
func (p *NativePage) automationAction(action string, entry hub.Automation) {
	if p.selected == "" || p.paneBusy || p.api().Automations() == nil {
		return
	}
	minutes, err := strconv.ParseInt(p.automation.Interval, 10, 64)
	draft := hub.AutomationDraft{Title: p.automation.Title, Prompt: p.automation.Prompt, IntervalMinutes: minutes}
	if action == "save" && (err != nil || draft.Validate() != nil) {
		p.problem = "名称需为 1–120 字，指令需为 1 字节至 16 KiB，间隔需为 5–10080 分钟。"
		return
	}
	id, generation, editID, revision := p.selected, p.generation, p.automation.EditID, p.automation.Revision
	p.paneBusy = true
	go func() {
		var err error
		switch action {
		case "save":
			if editID == "" {
				_, err = p.api().Automations().Create(p.ctx, id, draft)
			} else {
				_, err = p.api().Automations().Update(p.ctx, id, editID, revision, draft)
			}
		case "enable":
			_, err = p.api().SetAutomationEnabled(p.ctx, id, entry.ID, entry.Revision, true, true)
		case "pause":
			_, err = p.api().SetAutomationEnabled(p.ctx, id, entry.ID, entry.Revision, false, false)
		case "delete":
			err = p.api().Automations().Delete(p.ctx, id, entry.ID, entry.Revision)
		}
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.automation.DeleteID, p.automation.DeleteRevision = "", 0
			if action == "save" {
				p.automation.creating = false
				p.automation.EditID = ""
				p.automation.Revision = 0
				p.automation.Title = ""
				p.automation.Prompt = ""
				p.automation.Interval = "60"
			}
			if p.pane == "automations" {
				p.openAutomations()
			}
		})
	}()
}

func scheduleInterval(minutes int64) string {
	switch {
	case minutes == 60:
		return "每小时"
	case minutes == 1440:
		return "每天"
	case minutes == 10080:
		return "每周"
	case minutes > 0 && minutes%1440 == 0:
		return fmt.Sprintf("每 %d 天", minutes/1440)
	case minutes > 0 && minutes%60 == 0:
		return fmt.Sprintf("每 %d 小时", minutes/60)
	default:
		return fmt.Sprintf("每 %d 分钟", minutes)
	}
}

func automationStatus(item hub.Automation) (string, kit.BadgeTone) {
	switch {
	case item.LastStatus == "waiting" && item.RunningTurnID != "":
		return "等待处理", kit.BadgeWarning
	case item.RunningTurnID != "":
		return "正在运行", kit.BadgeAccent
	case item.Enabled:
		return "已启用", kit.BadgeSuccess
	default:
		return "已暂停", kit.BadgeNeutral
	}
}

func automationTiming(item hub.Automation) string {
	text := scheduleInterval(item.IntervalMinutes)
	if item.Enabled && item.NextRunAt > 0 {
		text += " · 下次 " + time.UnixMilli(item.NextRunAt).Local().Format("01-02 15:04")
	}
	switch item.LastStatus {
	case "skipped_missed":
		text += " · 已跳过错过的时段"
	case "skipped_busy":
		text += " · 上次因任务繁忙跳过"
	case "route_changed":
		text += " · 执行目标已变更"
	case "completed":
		text += " · 上次已完成"
	case "failed":
		text += " · 上次失败"
	case "interrupted":
		text += " · 上次中断"
	}
	return text
}

func (p *NativePage) buildAutomations(c *ui.Context) {
	a := &p.automation
	editing := a.creating || a.EditID != "" || len(a.Entries) == 0
	heading := "自动化"
	if a.EditID != "" {
		heading = "编辑自动化"
	} else if editing {
		heading = "新建自动化"
	}
	ui.Scroll(c.Key("automation-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c.Key("automation-viewport")).FillWidth().AlignItems(ui.Center).Padding(theme.Space4, theme.Space6, theme.Space8).Children(func() {
			ui.Column(c.Key("automation-body")).FillWidth().MaxWidth(600).Gap(theme.Space6).Children(func() {
				ui.Row(c.Key("automation-header")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
					kit.Text(c, heading, kit.TextProps{Role: kit.RoleHeading, Strong: true}).Grow(1)
					workspaceIconAction(c, "automation-refresh", "Refresh saved schedules", "refresh-cw").Tooltip("刷新").Disabled(p.paneBusy).OnClick(p.openAutomations)
					if !editing {
						workspaceControlAction(c, "automation-new", "新建自动化", "plus", "primary", false, func() {
							a.creating = true
							a.DeleteID, a.DeleteRevision = "", 0
						}, p.paneBusy)
					}
				})
				if p.api().Automations().HasError() {
					kit.Text(c, "自动化调度失败，请检查任务状态。", kit.TextProps{Tone: kit.ToneDanger}).Role(ui.RoleStatus)
				}
				if editing {
					p.buildAutomationEditor(c)
					return
				}
				for i, entry := range a.Entries {
					if i > 0 {
						kit.Divider(c, false)
					}
					p.buildAutomationEntry(c, entry)
				}
			})
		})
	})
}

func (p *NativePage) buildAutomationEditor(c *ui.Context) {
	a := &p.automation
	ui.Row(c.Key("automation-name-row")).FillWidth().Gap(theme.Space4).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("name")).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			kit.Text(c, "名称", kit.TextProps{Tone: kit.ToneSecondary})
			workspaceControlInput(c, "automation-title", &a.Title).Label("Automation title").FillWidth().Disabled(p.paneBusy)
		})
		ui.Column(c.Key("interval")).Width(112).Shrink(0).Gap(theme.Space2).Children(func() {
			kit.Text(c, "间隔（分钟）", kit.TextProps{Tone: kit.ToneSecondary})
			workspaceControlInput(c, "automation-interval", &a.Interval).Label("Automation interval minutes").Tooltip("5–10080 分钟").FillWidth().Disabled(p.paneBusy)
		})
	})
	ui.Column(c.Key("automation-instructions")).FillWidth().Gap(theme.Space2).Children(func() {
		kit.Text(c, "执行指令", kit.TextProps{Tone: kit.ToneSecondary})
		workspaceControlTextArea(c, "automation-prompt", &a.Prompt).Label("Automation prompt").FillWidth().Height(144).Disabled(p.paneBusy)
	})
	ui.Row(c.Key("automation-edit-actions")).FillWidth().Justify(ui.End).Gap(theme.Space2).Children(func() {
		if a.EditID != "" || len(a.Entries) > 0 {
			workspaceControlButton(c, "automation-cancel", "取消", "ghost", p.paneBusy).Label("Cancel schedule edit").OnClick(func() {
				a.EditID, a.Revision, a.creating = "", 0, false
				a.Title, a.Prompt, a.Interval = "", "", "60"
			})
		}
		workspaceControlButton(c, "automation-save", "保存并暂停", "primary", p.paneBusy).Label("Save schedule paused").OnClick(func() { p.automationAction("save", hub.Automation{}) })
	})
}

func (p *NativePage) buildAutomationEntry(c *ui.Context, entry hub.Automation) {
	a := &p.automation
	locked := p.paneBusy || entry.RunningTurnID != ""
	review := a.DeleteID == entry.ID && a.DeleteRevision == entry.Revision
	ui.Column(c.Key("plan-" + entry.ID)).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c.Key("title-row")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			kit.Text(c, entry.Title, kit.TextProps{Role: kit.RoleSubtitle, Strong: true}).Grow(1).MinWidth(0)
			status, tone := automationStatus(entry)
			kit.Badge(c, status, kit.BadgeProps{Tone: tone, Key: "status"})
		})
		kit.Text(c, automationTiming(entry), kit.TextProps{Tone: kit.ToneSecondary})
		route := entry.Target
		kit.Text(c, fmt.Sprintf("模型  %s / %s / %s", route.EngineID, route.ProviderID, route.ModelID), kit.TextProps{Role: kit.RoleCaption}).Wrap().FillWidth()
		kit.Text(c, "账号  "+route.AccountSource+"     计费  "+route.BillingRoute, kit.TextProps{Role: kit.RoleCaption}).Wrap().FillWidth()
		kit.Text(c, fmt.Sprintf("分支  %s · 版本 %d", entry.BranchID, entry.Revision), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Wrap().FillWidth().Tooltip(entry.LastStatus)
		if entry.LastError != "" {
			kit.Text(c, entry.LastError, kit.TextProps{Tone: kit.ToneDanger}).Role(ui.RoleStatus).Wrap()
		}
		if review {
			kit.Text(c, "删除此自动化配置？会话与历史记录将保留。", kit.TextProps{Tone: kit.ToneDanger}).Role(ui.RoleStatus)
		}
		ui.Row(c.Key("actions")).FillWidth().Wrap().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			if review {
				workspaceControlButton(c, "cancel-delete-"+entry.ID, "取消", "ghost", p.paneBusy).Label("Cancel schedule deletion").OnClick(func() { a.DeleteID, a.DeleteRevision = "", 0 })
				workspaceControlButton(c, "confirm-delete-"+entry.ID, "确认删除", "danger", locked).Label("Confirm delete config only; keep session/history").OnClick(func() { p.automationAction("delete", entry) })
				return
			}
			if entry.Enabled {
				workspaceControlButton(c, "pause-"+entry.ID, "暂停后续执行", "secondary", p.paneBusy).Label("Pause future intervals (not current Turn)").Tooltip("当前执行不会停止").OnClick(func() { p.automationAction("pause", entry) })
			} else {
				workspaceControlButton(c, "enable-"+entry.ID, "确认账号与计费并启用", "secondary", locked).Label("Confirm pinned account/billing and enable schedule").
					Tooltip("仅在 Alva 打开时执行。跳过错过的时间，停止或失败后自动暂停。").OnClick(func() { p.automationAction("enable", entry) })
			}
			workspaceControlButton(c, "edit-"+entry.ID, "编辑", "ghost", locked).Label("Edit saved schedule").OnClick(func() {
				a.EditID, a.Revision = entry.ID, entry.Revision
				a.Title, a.Prompt, a.Interval = entry.Title, entry.Prompt, strconv.FormatInt(entry.IntervalMinutes, 10)
				a.DeleteID, a.DeleteRevision = "", 0
			})
			workspaceControlButton(c, "delete-"+entry.ID, "删除…", "ghost", locked).Label("Review schedule config deletion").OnClick(func() {
				a.DeleteID, a.DeleteRevision = entry.ID, entry.Revision
			})
		})
	})
}
