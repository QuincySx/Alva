// INPUT: Explicit report paths, completed Agent audit snapshots and shared report comparison.
// OUTPUT: Native save/load controls and side-by-side comparable settings, outcomes and original artifacts.
// POS: [L7 Hub UI] Opens only selected reports and keeps each comparison side frozen until replaced.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type developerAuditHistorySlot struct {
	path, source, problem string
	loading               bool
	report                *developer.Report
}

var developerAuditFilters = []mygo.FileFilter{{Name: "审计报告（JSON）", Extensions: []string{"json"}}}

func developerAuditReportAvailable(s developer.Snapshot) bool {
	return s.ID != 0 && s.Report.Audit != nil && s.State != "running" && s.State != "failed"
}

func (p *NativePage) buildDeveloperAuditSave(c *ui.Context) {
	a := &p.developer.audit
	developerDisclosure(c, "developer-audit-save-open", "保存审计报告", &a.saveOpen)
	if a.saveOpen {
		file := kit.Input(c, &a.savePath, kit.InputProps{Key: "developer-audit-save-path", Label: "审计报告保存路径", Placeholder: "JSON 文件路径", Disabled: a.saving})
		kit.Tooltip(c, file, "选择新文件。报告包含任务输入、补充消息和交付物原件。")
		ui.Row(c).FillWidth().Gap(theme.Space2).Wrap().Children(func() {
			kit.Button(c, "选择保存位置…", kit.ButtonProps{Key: "developer-audit-save-choose", Icon: icon.Folder, Disabled: p.window == nil || a.saving, OnClick: func() { p.saveDeveloperAudit(true) }})
			kit.Button(c, "保存到此路径", kit.ButtonProps{Key: "developer-audit-save-confirm", Kind: kit.Primary, Busy: a.saving, Disabled: strings.TrimSpace(a.savePath) == "", OnClick: func() { p.saveDeveloperAudit(false) }})
		})
	}
	if a.saveProblem != "" {
		kit.Text(c, a.saveProblem, kit.TextProps{Tone: kit.ToneDanger, Role: kit.RoleCaption}).Role(ui.RoleStatus)
	}
	if a.saved != "" {
		kit.Text(c, a.saved, kit.TextProps{Tone: kit.ToneSuccess, Role: kit.RoleCaption}).Role(ui.RoleStatus)
	}
}

func (p *NativePage) saveDeveloperAudit(choose bool) {
	d := &p.developer
	a, snapshot := &d.audit, d.snapshot
	if a.saving || !developerAuditReportAvailable(snapshot) {
		return
	}
	path, parent := strings.TrimSpace(a.savePath), p.window
	a.saving, a.saveProblem, a.saved = true, "", ""
	go func() {
		var err error
		if choose {
			if path == "" {
				path = "alva-agent-audit-" + time.Now().Format("20060102-150405") + ".json"
			}
			path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, Title: "保存 Agent 审计报告", DefaultPath: path, ButtonLabel: "保存新报告", Filters: developerAuditFilters})
		}
		if err == nil && path != "" {
			err = developer.SaveAuditReport(path, snapshot.Report)
		}
		p.dispatch(func() {
			a.saving = false
			if path != "" {
				a.savePath = path
			}
			if err != nil {
				a.saveProblem = "保存失败 · " + err.Error()
			} else if path != "" {
				a.saved = fmt.Sprintf("第 %d 次评估已保存到 %s", snapshot.ID, path)
			}
		})
	}()
}

func (p *NativePage) loadDeveloperAudit(side int, choose bool) {
	a := &p.developer.audit
	slot := &a.history[side]
	if slot.loading {
		return
	}
	path, parent := strings.TrimSpace(slot.path), p.window
	slot.loading, slot.problem = true, ""
	go func() {
		var err error
		if choose {
			var paths []string
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: "打开 Agent 审计报告", DefaultPath: path, Filters: developerAuditFilters})
			path = ""
			if len(paths) > 0 {
				path = paths[0]
			}
		}
		var report developer.Report
		if err == nil && path != "" {
			report, err = developer.LoadAuditReport(path)
		}
		p.dispatch(func() {
			slot.loading = false
			if path != "" {
				slot.path = path
			}
			if err != nil {
				slot.problem = "加载失败 · " + err.Error()
			} else if path != "" {
				slot.report, slot.source = &report, path
				a.compareReports()
			}
		})
	}()
}

func (a *developerAuditPane) compareReports() {
	left, right := a.history[0].report, a.history[1].report
	if left == nil || right == nil {
		return
	}
	a.comparison, a.comparisonProblem, a.comparisonTrial = nil, "", 0
	comparison, err := developer.CompareAuditReports(*left, *right)
	if err != nil {
		a.comparisonProblem = "无法比较 · " + err.Error()
		return
	}
	a.comparison = &comparison
}

func (p *NativePage) buildDeveloperAuditHistory(c *ui.Context) {
	d := &p.developer
	a := &d.audit
	ui.Scroll(c.Key("developer-audit-history-scroll")).Label("审计报告历史对照").Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c).FillWidth().MinWidth(0).Gap(theme.Space4).Children(func() {
			settingsGroup(c, "developer-audit-sources", "审计报告历史对照", "", func() {
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(theme.Space3).Children(func() {
					for side, label := range []string{"左侧", "右侧"} {
						slot := &a.history[side]
						ui.Column(c.Key(side)).Width(0).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
							kit.Text(c, label+"报告", kit.TextProps{Strong: true})
							kit.Input(c, &slot.path, kit.InputProps{Key: "developer-audit-history-path", Label: label + "报告路径", Placeholder: "选择 JSON 文件或粘贴绝对路径", Disabled: slot.loading})
							ui.Row(c).FillWidth().Gap(theme.Space2).Wrap().Children(func() {
								kit.Button(c, "选取报告…", kit.ButtonProps{Key: "developer-audit-history-choose", Icon: icon.Folder, Disabled: p.window == nil || slot.loading, OnClick: func() { p.loadDeveloperAudit(side, true) }}).Label("选取" + label + "报告")
								kit.Button(c, "加载路径", kit.ButtonProps{Key: "developer-audit-history-load", Busy: slot.loading, Disabled: strings.TrimSpace(slot.path) == "", OnClick: func() { p.loadDeveloperAudit(side, false) }}).Label("加载" + label + "报告")
								if developerAuditReportAvailable(d.snapshot) {
									kit.Button(c, "使用本轮结果", kit.ButtonProps{Key: "developer-audit-history-latest", Kind: kit.Ghost, Disabled: slot.loading, OnClick: func() {
										report := d.snapshot.Report
										slot.report, slot.source, slot.problem = &report, fmt.Sprintf("当前窗口的评估 #%d", d.snapshot.ID), ""
										a.compareReports()
									}}).Label("将本轮结果用于" + label)
								}
							})
							if slot.problem != "" {
								kit.Text(c, slot.problem, kit.TextProps{Tone: kit.ToneDanger, Role: kit.RoleCaption}).Role(ui.RoleStatus)
							}
							if slot.report != nil {
								kit.Text(c, "已加载 · "+slot.source, kit.TextProps{Tone: kit.ToneSuccess, Role: kit.RoleCaption}).Role(ui.RoleStatus).FillWidth().Wrap()
							}
						})
					}
				})
			})
			if a.comparisonProblem != "" {
				kit.Notice(c, kit.NoticeProps{Tone: kit.BadgeDanger, Title: a.comparisonProblem})
			}
			if a.comparison != nil {
				a.buildComparison(c)
			}
		})
	})
}

func (a *developerAuditPane) buildComparison(c *ui.Context) {
	comparison := a.comparison
	settingsGroup(c, "developer-audit-comparison", "评估条件", "", func() {
		ui.Row(c).FillWidth().Gap(theme.Space2).Wrap().Children(func() {
			developerAuditComparisonBadge(c, "任务一致", "任务有变化", comparison.SameTask)
			developerAuditComparisonBadge(c, "初始环境与执行约束一致", "初始环境或执行约束有变化", comparison.SameBaseline)
			switch comparison.RuntimeStatus {
			case "same_recorded":
				kit.Badge(c, "已记录的运行环境一致", kit.BadgeProps{Tone: kit.BadgeSuccess})
			case "different":
				kit.Badge(c, "运行环境有变化", kit.BadgeProps{Tone: kit.BadgeWarning})
			default:
				kit.Badge(c, "无法确认运行环境一致", kit.BadgeProps{Tone: kit.BadgeWarning})
			}
		})
		changed := 0
		for _, factor := range comparison.Factors {
			if !factor.Equal {
				changed++
			}
		}
		developerDisclosure(c, "developer-audit-history-factors", fmt.Sprintf("比较条件 · %d 项有差异", changed), &a.factorsExpanded)
		if a.factorsExpanded {
			for _, factor := range comparison.Factors {
				ui.Column(c.Key(factor.Name)).FillWidth().Gap(theme.Space2).Children(func() {
					kit.Divider(c, false)
					ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Wrap().Children(func() {
						label := developerAuditFactorLabels[factor.Name]
						if label == "" {
							label = factor.Name
						}
						kit.Text(c, label, kit.TextProps{Strong: true})
						developerAuditComparisonBadge(c, "相同", "有变化", factor.Equal)
					})
					ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(theme.Space3).Children(func() {
						for side, value := range []string{factor.Left, factor.Right} {
							kit.Text(c.Key(side), value, kit.TextProps{Role: kit.RoleCaption}).Width(0).Grow(1).MinWidth(0).Wrap()
						}
					})
				})
			}
		}
	})
	if len(comparison.Trials) == 0 {
		return
	}
	settingsGroup(c, "developer-audit-comparison-trials", "轮次与交付物", "", func() {
		ui.Row(c).FillWidth().Gap(theme.Space2).Wrap().Children(func() {
			for i, trial := range comparison.Trials {
				label := fmt.Sprintf("%s · 第 %d 轮", trial.CaseID, trial.Trial)
				if trial.TargetID != "" {
					label += " · " + trial.TargetID
				}
				kit.Button(c.Key(i), label, kit.ButtonProps{Kind: kit.Secondary, OnClick: func() { a.comparisonTrial = i }}).Checked(i == a.comparisonTrial)
			}
		})
		trial := comparison.Trials[a.comparisonTrial]
		ui.Row(c).FillWidth().Gap(theme.Space2).Wrap().Children(func() {
			if trial.SameGuidance != nil {
				developerAuditComparisonBadge(c, "补充消息及送达时点一致", "补充消息或送达时点有变化", *trial.SameGuidance)
			}
			if trial.SameArtifact != nil {
				developerAuditComparisonBadge(c, "交付物字节一致", "交付物字节有变化", *trial.SameArtifact)
			}
			if trial.SameFirstArtifact != nil {
				developerAuditComparisonBadge(c, "首次交付物字节一致", "首次交付物字节有变化", *trial.SameFirstArtifact)
			}
		})
		ui.Row(c.Key(a.comparisonTrial)).FillWidth().Gap(theme.Space3).AlignItems(ui.Start).Children(func() {
			for side, outcome := range []*developer.AuditTrialOutcome{trial.Left, trial.Right} {
				ui.Column(c.Key(side)).Width(0).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					a.buildComparisonOutcome(c, side, trial, outcome)
				})
			}
		})
	})
}

func developerAuditComparisonBadge(c *ui.Context, equal, changed string, same bool) {
	if same {
		kit.Badge(c, equal, kit.BadgeProps{Tone: kit.BadgeSuccess})
	} else {
		kit.Badge(c, changed, kit.BadgeProps{Tone: kit.BadgeWarning})
	}
}

var developerAuditFactorLabels = map[string]string{
	"dataset_id": "任务集", "dataset_version": "任务集版本", "case_id": "用例", "case_version": "用例版本",
	"task_prompt_sha256": "初始用户任务 SHA-256", "fixture_sha256": "任务与验收 SHA-256", "baseline_sha256": "初始环境 SHA-256",
	"recipe_version": "评估配方版本", "workspace_policy": "工作区规则", "system_prompt_sha256": "系统提示词 SHA-256",
	"configured_routes": "模型路由", "total_planned_calls": "总请求上限", "max_calls_per_trial": "单轮请求上限",
	"max_output_tokens_per_call": "单次输出 token 上限", "per_call_timeout": "单次请求超时", "preset_guidance": "预置补充消息",
	"runtime_environment": "运行环境", "go_version": "Go 版本", "host_os": "操作系统", "host_arch": "处理器架构",
	"build_version": "构建版本", "build_revision": "源码版本", "build_modified": "构建时的工作树改动",
	"tools_sha256": "工具和参数 SHA-256", "artifact_path": "交付物路径", "artifact_max_bytes": "交付物体积上限",
	"max_response_bytes": "模型回复体积上限", "reference_storage_bytes": "引用存储上限", "max_concurrent_tools": "并发工具上限",
}

func (a *developerAuditPane) buildComparisonOutcome(c *ui.Context, side int, trial developer.AuditTrialComparison, outcome *developer.AuditTrialOutcome) {
	kit.Text(c, []string{"左侧报告", "右侧报告"}[side], kit.TextProps{Strong: true, Role: kit.RoleSubtitle})
	if outcome == nil {
		kit.Text(c, "此报告没有对应轮次。", kit.TextProps{Tone: kit.ToneSecondary})
		return
	}
	kit.Text(c, outcome.Model+" · "+outcome.Protocol+" · "+outcome.TargetID, kit.TextProps{Role: kit.RoleCaption}).FillWidth().Wrap()
	status, color := developerStepStatus(c, outcome.Status, "completed")
	kit.Text(c, fmt.Sprintf("%s · %d 次模型请求", status, outcome.ModelRequests), kit.TextProps{Strong: true}).TextColor(color)
	if outcome.Finding != "" {
		why := developerFindingText[outcome.Finding]
		if why == "" {
			why = outcome.Finding
		}
		kit.Text(c, why, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger})
	}
	if n := len(outcome.Guidance); n > 0 {
		latest := outcome.Guidance[n-1]
		kit.Text(c, fmt.Sprintf("补充消息 · %d 条 · %s", n, developerAuditGuidanceStatus(latest)), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		kit.Text(c, latest.Text, kit.TextProps{Key: "guidance-preview"}).Selectable().FillWidth().MinWidth(0).Wrap().MaxLines(3)
	} else {
		kit.Text(c, "没有补充消息。", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
	}
	sideLabel := []string{"左侧", "右侧"}[side]
	for _, trace := range a.history[side].report.Trials {
		if trace.TargetID != outcome.TargetID || trace.CaseID != trial.CaseID || trace.Trial != trial.Trial || trace.Audit == nil {
			continue
		}
		if artifact := trace.Audit.Artifact; artifact != nil {
			kit.Text(c, "最终交付物 · "+artifact.Path, kit.TextProps{Strong: true})
			buildDeveloperAuditArtifact(c, "final", artifact, true, sideLabel+"交付物原文")
		} else {
			kit.Text(c, "没有最终交付物记录。", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		}
		if artifact := trace.Audit.FirstArtifact; artifact != nil {
			if trace.Audit.Artifact != nil && artifact.SHA256 == trace.Audit.Artifact.SHA256 {
				kit.Text(c, "首次写入与最终交付物字节一致", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
			} else {
				kit.Text(c, "首次写入的交付物 · "+artifact.Path, kit.TextProps{Strong: true})
				buildDeveloperAuditArtifact(c, "first", artifact, true, sideLabel+"首次交付物原文")
			}
		}
		break
	}
	kit.Text(c, "独立验收", kit.TextProps{Strong: true})
	for i, check := range outcome.Checks {
		label, _ := developerStepCopy(check)
		state, checkColor := developerStepStatus(c, check.Status, "completed")
		kit.Text(c.Key(i), label+" · "+state, kit.TextProps{Role: kit.RoleCaption}).TextColor(checkColor)
	}
	if len(outcome.Guidance) > 0 {
		kit.Text(c, "补充消息回执", kit.TextProps{Strong: true})
		ui.Column(c.Key("guidance")).FillWidth().Gap(theme.Space2).Children(func() { buildDeveloperAuditGuidance(c, outcome.Guidance) })
	}
}
