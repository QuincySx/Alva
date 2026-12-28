//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/egoist/mygo/ui"
)

type developerPane struct {
	mode                                               developer.Mode
	targets                                            map[string]bool
	names, repeats, maxCalls, timeout, tokens, dataset string
	plan                                               developer.Report
	planBinding                                        string
	targetBinding                                      string
	planText                                           string
	snapshot                                           developer.Snapshot
	reportText                                         string
	problem                                            string
	stopping                                           bool
	planExpanded, reportExpanded                       bool
	toolTotalsExpanded                                 bool
	showConfiguration                                  bool
	planTrial, runTrial                                int
	audit                                              developerAuditPane
	workbench                                          developerWorkbenchPane
}

func (p *NativePage) openDeveloper() {
	p.setPane("developer")
	if p.developer.mode == "" {
		data, _ := json.MarshalIndent(developer.DefaultDataset(), "", "  ")
		p.developer = developerPane{mode: developer.Test, targets: map[string]bool{}, names: "ask_human,AskUserQuestion,request_user_input", repeats: "1", maxCalls: "32", timeout: "30000", tokens: "2048", dataset: string(data)}
		if p.api().Developer() != nil {
			targets := p.api().Developer().Targets()
			if len(targets) > 0 {
				p.developer.targets[targets[0].ID] = true
			}
		}
	}
	p.pollDeveloper()
}

func (p *NativePage) openConnectionModelTest(target hub.Target) {
	if p.api().Developer() == nil {
		return
	}
	p.openDeveloper()
	p.developer.mode, p.developer.repeats = developer.Test, "1"
	p.developer.audit.historyOpen = false
	p.developer.targets = map[string]bool{product.DeveloperConnectionTargetID(target): true}
	p.invalidateDeveloperPlan()
	p.developer.showConfiguration = true
}

func (p *NativePage) invalidateDeveloperPlan() {
	p.developer.planBinding, p.developer.planText, p.developer.problem = "", "", ""
	p.developer.planExpanded = false
	p.developer.planTrial = 0
	p.developer.audit.planExpanded = false
}

func (p *NativePage) developerConnectionNames() map[string]string {
	names := map[string]string{}
	if p.api().Connections() != nil {
		for _, connection := range p.api().Connections().Snapshot() {
			for _, model := range connection.Models {
				names[product.DeveloperConnectionTargetID(connection.Target(model))] = connection.Name
			}
		}
	}
	return names
}
func (p *NativePage) pollDeveloper() {
	if p.api().Developer() == nil {
		return
	}
	if p.pane == "developer" {
		p.refreshDeveloperTargets()
	}
	snapshot := p.api().Developer().Snapshot()
	if snapshot.ID != p.developer.snapshot.ID {
		p.developer.reportExpanded = false
		p.developer.toolTotalsExpanded = false
		p.developer.runTrial = 0
		p.developer.audit.conditionsExpanded = false
		p.developer.audit.result = developerAuditDetails{}
	}
	if snapshot.ID > 0 && snapshot.State != "running" && (snapshot.ID != p.developer.snapshot.ID || snapshot.State != p.developer.snapshot.State) {
		data, _ := json.MarshalIndent(snapshot.Report, "", "  ")
		p.developer.reportText = string(data)
	}
	p.developer.snapshot = snapshot
}

func (p *NativePage) refreshDeveloperTargets() {
	targets := p.api().Developer().Targets()
	data, _ := json.Marshal(targets)
	binding := string(data)
	if p.developer.targetBinding != "" && binding != p.developer.targetBinding {
		available := make(map[string]bool, len(targets))
		for _, target := range targets {
			available[target.ID] = true
		}
		for id := range p.developer.targets {
			if !available[id] {
				delete(p.developer.targets, id)
			}
		}
		p.invalidateDeveloperPlan()
	}
	p.developer.targetBinding = binding
}
func (p *NativePage) developerRequest() (developer.Request, string, error) {
	p.refreshDeveloperTargets()
	r := developer.Request{Mode: p.developer.mode}
	for _, target := range p.api().Developer().Targets() {
		if p.developer.targets[target.ID] {
			r.Targets = append(r.Targets, target.ID)
		}
	}
	for _, field := range []struct {
		text  string
		value *int
	}{{p.developer.repeats, &r.Repeats}, {p.developer.maxCalls, &r.MaxCalls}, {p.developer.timeout, &r.TimeoutMS}} {
		n, err := strconv.Atoi(field.text)
		if err != nil {
			return r, "", fmt.Errorf("每题次数、请求上限和超时须填写整数。")
		}
		*field.value = n
	}
	n, err := strconv.ParseUint(p.developer.tokens, 10, 32)
	if err != nil {
		return r, "", fmt.Errorf("输出 token 上限须填写非负整数。")
	}
	r.MaxOutputTokens = uint32(n)
	if r.Mode == developer.Test {
		for _, name := range strings.Split(p.developer.names, ",") {
			r.ToolNames = append(r.ToolNames, strings.TrimSpace(name))
		}
	} else if r.Mode == developer.Evaluate {
		var dataset developer.Dataset
		data := []byte(p.developer.dataset)
		if len(data) > 64<<10 || strictjson.ValidateObject(data, &dataset) != nil || json.Unmarshal(data, &dataset) != nil {
			return r, "", fmt.Errorf("任务集须为带版本的有效 JSON，大小不超过 64 KiB。")
		}
		r.Dataset = &dataset
	} else if r.Mode == developer.EvaluateAgent && p.developer.audit.enabled {
		r.Audit = &developer.AgentAuditOptions{}
		for _, line := range strings.Split(p.developer.audit.preset, "\n") {
			if strings.TrimSpace(line) != "" {
				r.Audit.Guidance = append(r.Audit.Guidance, strings.TrimSuffix(line, "\r"))
			}
		}
	}
	data, _ := json.Marshal(r)
	return r, string(data), nil
}
func (p *NativePage) planDeveloper() {
	request, binding, err := p.developerRequest()
	if err == nil {
		p.developer.plan, err = p.api().Developer().Plan(request)
	}
	if err != nil {
		p.developer.problem = err.Error()
		p.developer.planBinding = ""
		return
	}
	p.developer.problem = ""
	p.developer.planBinding = binding
	p.developer.showConfiguration = false
	data, _ := json.MarshalIndent(p.developer.plan, "", "  ")
	p.developer.planText = string(data)
}
func (p *NativePage) runDeveloper() {
	request, binding, err := p.developerRequest()
	if err == nil && (p.developer.planBinding == "" || binding != p.developer.planBinding) {
		p.developer.problem = "测试计划未就绪。"
		return
	}
	if err == nil {
		err = p.api().Developer().Start(request)
	}
	if err != nil {
		p.developer.problem = err.Error()
		return
	}
	p.developer.problem = ""
	p.developer.planBinding = ""
	p.developer.planExpanded = false
	p.developer.showConfiguration = false
	p.pollDeveloper()
}
func (p *NativePage) cancelDeveloper() {
	if p.developer.stopping {
		return
	}
	p.developer.stopping = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := p.api().Developer().Cancel(ctx)
		p.dispatch(func() {
			p.developer.stopping = false
			if err != nil {
				p.developer.problem = "模型请求仍在停止。"
			}
			p.pollDeveloper()
		})
	}()
}
func (p *NativePage) buildDeveloper(c *ui.Context) {
	t := c.Theme()
	d := &p.developer
	running := d.snapshot.State == "running"
	modeTitle, runLabel := "接入测试", "Run integration tests"
	switch d.mode {
	case developer.Evaluate:
		modeTitle, runLabel = "模型评估", "Run model evaluation"
	case developer.EvaluateTools:
		modeTitle, runLabel = "工具评估", "Run tool evaluation"
	case developer.EvaluateAgent:
		modeTitle, runLabel = "Agent 评估", "Run agent evaluation"
	}
	ui.Column(c).FillWidth().Gap(theme.Space3).Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Justify(ui.SpaceBetween).Wrap().Children(func() {
			settingsPageTitle(c, "模型测试", "")
			ui.Row(c).Gap(theme.Space2).Wrap().Children(func() {
				if d.mode == developer.EvaluateAgent && !running {
					label, glyph := "历史对照", icon.Clock
					if d.audit.historyOpen {
						label, glyph = "返回 Agent 评估", icon.ChevronLeft
					}
					kit.IconButton(c, glyph, label, kit.IconButtonProps{Key: "developer-audit-history", OnClick: func() { d.audit.historyOpen = !d.audit.historyOpen }})
				}
				p.buildDeveloperWorkbenchButton(c, nil)
			})
		})
		p.buildDeveloperWorkbenchStatus(c)
		ui.Row(c).AlignSelf(ui.Start).Padding(theme.Space1).Gap(theme.Space1).Radius(theme.RadiusCtrl).Background(workspacePalette(c).subtle).Wrap().Children(func() {
			for _, item := range []struct {
				mode              developer.Mode
				key, title, label string
				repeats, help     string
			}{
				{developer.Test, "test", "接入测试", "Integration tests", "1", "检查模型识别提问工具及传参的能力。"},
				{developer.Evaluate, "evaluate", "模型评估", "Model evaluation", "3", "在版本化任务集上比较成绩和稳定性。"},
				{developer.EvaluateTools, "tools", "工具评估", "Tool evaluation", "1", "在相同任务上比较有工具和无工具的表现。"},
				{developer.EvaluateAgent, string(developer.EvaluateAgent), "Agent 评估", "Agent evaluation", "1", "在独立工作区生成发布报告并核验实际文件。"},
			} {
				kind := "ghost"
				if d.mode == item.mode {
					kind = "secondary"
				}
				mode := workspaceControlButton(c, "developer-mode-"+item.key, item.title, kind, running).Label(item.label).Checked(d.mode == item.mode).OnClick(func() {
					if d.mode != item.mode {
						d.mode, d.repeats = item.mode, item.repeats
						d.audit.historyOpen = false
						p.invalidateDeveloperPlan()
					}
				})
				p.locateSetting("developer-"+item.key, mode)
				kit.Tooltip(c, mode, item.help)
			}
		})
	})
	if d.mode == developer.EvaluateAgent && d.audit.historyOpen && !running {
		p.buildDeveloperAuditHistory(c)
		return
	}

	hasTargets := p.api().Developer() != nil && len(p.api().Developer().Targets()) > 0
	hasReport := d.snapshot.ID > 0 && (d.snapshot.Report.Kind == d.mode || running)
	hasReview := d.planBinding != "" || hasReport
	showReview := hasReview && (running || !d.showConfiguration || !hasTargets)
	settingsScroll(c, "developer-content", "Developer details").Children(func() {
		ui.Column(c).FillWidth().MinWidth(0).Gap(theme.Space6).Children(func() {
			names := p.developerConnectionNames()
			switch {
			case showReview && !running && d.planBinding != "":
				settingsGroup(c, "developer-preview", "计划中的用例", "", func() {
					if d.plan.Kind == developer.EvaluateAgent {
						kit.Text(c, developerAgentBudget(d.plan), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
					}
					if d.plan.Audit != nil {
						buildDeveloperAuditConditions(c, d.plan, &d.audit.planExpanded, true)
					}
					buildDeveloperTrials(c, d.plan, names, "plan", &d.planTrial, nil)
					developerDisclosure(c, "developer-plan-details", "计划详情（JSON）", &d.planExpanded)
					if d.planExpanded {
						workspaceControlTextArea(c, "developer-plan-text", &d.planText).Label("Cold plan — no requests sent").ReadOnly(true).Height(144).FillWidth()
					}
				})
			case showReview && hasReport:
				p.buildDeveloperReport(c, names, modeTitle)
			case hasTargets:
				p.buildDeveloperOptions(c, names, running)
			default:
				empty := kit.EmptyStateProps{Key: "developer-empty", Title: "还没有可测试的模型", Icon: icon.Plugin}
				if p.api().Connections() != nil {
					empty.Action = func() {
						workspaceControlButton(c, "developer-connections", "去模型与连接", "primary").AlignSelf(ui.Center).OnClick(p.openConnections)
					}
				}
				kit.EmptyState(c, empty).MinHeight(234)
			}
			if p.selected != "" && p.workspaceNavigationDetailReady() {
				p.buildDeveloperDebug(c)
			}
		})
	})

	if hasTargets || running || d.mode == developer.EvaluateAgent && d.audit.guide.text != "" {
		ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
			kit.Divider(c, false)
			if running && d.snapshot.Report.Audit != nil || d.mode == developer.EvaluateAgent && d.audit.guide.text != "" {
				p.buildDeveloperAuditGuide(c)
			}
			if d.problem != "" {
				ui.Text(c, d.problem).Role(ui.RoleStatus).TextColor(t.Danger).FontSize(workspaceFontBody).Wrap()
			}
			ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Wrap().Children(func() {
				if running {
					ui.Spacer(c).Grow(1)
					workspaceControlButton(c, "developer-stop", "停止运行", "danger", d.stopping).Label("Stop developer run").OnClick(p.cancelDeveloper)
					return
				}
				if hasReview && hasTargets {
					label := "编辑配置"
					if d.showConfiguration {
						label = "查看用例"
					}
					workspaceControlButton(c, "developer-config-toggle", label, "ghost").OnClick(func() {
						d.showConfiguration = !d.showConfiguration
					})
				}
				ui.Spacer(c).Grow(1)
				kind, runKind := "primary", "ghost"
				hint := ""
				if d.planBinding != "" {
					kind, runKind = "ghost", "primary"
					hint = fmt.Sprintf("预计最多 %d 次请求，运行会使用所选模型的额度。", d.plan.TotalPlannedCalls)
					kit.Text(c, fmt.Sprintf("最多 %d 次请求 · 使用模型额度", d.plan.TotalPlannedCalls), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "usage"}).Label("Developer planned requests").Role(ui.RoleStatus)
				}
				workspaceControlButton(c, "developer-plan", "预览计划", kind, !hasTargets).Label("Preview developer plan").OnClick(p.planDeveloper)
				run := workspaceControlButton(c, "developer-run", "运行"+modeTitle, runKind, !hasTargets || d.planBinding == "").Label(runLabel).OnClick(p.runDeveloper)
				kit.Tooltip(c, run, hint)
			})
		})
	}
}

func (p *NativePage) buildDeveloperOptions(c *ui.Context, names map[string]string, running bool) {
	d := &p.developer
	settingsGroup(c, "developer-targets", "测试模型", "", func() {
		ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
			for _, target := range p.api().Developer().Targets() {
				selected := d.targets[target.ID]
				name := names[target.ID]
				if name == "" {
					name = target.ID
				}
				label := name + " · " + target.Model
				workspaceControlCheckbox(c, "developer-target-"+target.ID, &selected, label).Disabled(running).
					Tooltip(label + " · " + target.Protocol).OnChange(func() {
					d.targets[target.ID] = selected
					p.invalidateDeveloperPlan()
				})
			}
		})
	})
	settingsGroup(c, "developer-options", "请求与预算", "", func() {
		ui.Row(c).FillWidth().Gap(theme.Space3).Wrap().Children(func() {
			for _, field := range []struct {
				key, title, label string
				value             *string
			}{
				{"developer-repeats", "每题次数", "Trials per case", &d.repeats},
				{"developer-max-calls", "请求上限", "Total call budget", &d.maxCalls},
				{"developer-timeout", "单次超时（毫秒）", "Timeout (ms)", &d.timeout},
				{"developer-tokens", "单次输出上限（Token）", "Output tokens", &d.tokens},
			} {
				ui.Column(c.Key(field.key)).Grow(1).Width(144).MinWidth(132).Gap(6).Children(func() {
					settingsFieldLabel(c, field.title)
					workspaceControlInput(c, field.key, field.value).Label(field.label).FillWidth().Disabled(running).OnChange(p.invalidateDeveloperPlan)
				})
			}
		})
	})
	if d.mode == developer.EvaluateTools {
		return
	}
	ui.Column(c.Key("developer-options-extra")).FillWidth().Gap(6).Children(func() {
		if d.mode == developer.Test {
			settingsFieldLabel(c, "提问工具名")
			input := workspaceControlInput(c, "developer-names", &d.names).Label("Question tool names (comma-separated)").FillWidth().Disabled(running).OnChange(p.invalidateDeveloperPlan)
			kit.Tooltip(c, input, "多个名称用逗号分隔。")
		} else if d.mode == developer.Evaluate {
			settingsFieldLabel(c, "评估任务集（JSON）")
			workspaceControlTextArea(c, "developer-dataset", &d.dataset).Label("Versioned evaluation task set JSON").Height(144).FillWidth().Disabled(running).OnChange(p.invalidateDeveloperPlan)
		} else if d.mode == developer.EvaluateAgent {
			p.buildDeveloperAuditOptions(c, running)
		}
	})
}

func developerDisclosure(c *ui.Context, key, text string, expanded *bool) {
	icon := "chevron-right"
	if *expanded {
		icon = "chevron-down"
	}
	workspaceControlIconButton(c, key, text, icon, "ghost").Checked(*expanded).OnClick(func() {
		*expanded = !*expanded
	})
}

func (p *NativePage) buildDeveloperReport(c *ui.Context, names map[string]string, modeTitle string) {
	d := &p.developer
	report, state := d.snapshot.Report, d.snapshot.State
	title := modeTitle + "结果"
	status := "已完成"
	switch state {
	case "running":
		title = "运行状态"
		status = "正在运行"
	case "failed":
		status = "启动失败，模型连接已更改。请打开「模型与连接」核对设置，再返回「开发者」重新预览。"
	case "canceled":
		status = "已停止"
	case "completed_with_failures":
		status = "已完成，有未通过的用例或请求错误"
		if report.Kind == developer.EvaluateAgent {
			status = "评估已结束，有轮次未完成或未通过"
		}
	}

	settingsGroup(c, "developer-results", title, "", func() {
		requests := fmt.Sprintf("发出 %d 次请求", d.snapshot.StartedCalls)
		if state == "running" {
			requests = fmt.Sprintf("已发出 %d 次请求，最多 %d 次", d.snapshot.StartedCalls, report.TotalPlannedCalls)
		}
		summary := status + "  ·  " + requests
		if report.DatasetID != "" && report.DatasetVersion != "" {
			summary += "  ·  " + report.DatasetID + " v" + report.DatasetVersion
		}
		ui.Text(c, summary).Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted).Wrap()
		if report.Kind == developer.EvaluateAgent {
			ui.Text(c, developerAgentBudget(report)).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).Wrap()
		}
		if report.Audit != nil {
			buildDeveloperAuditConditions(c, report, &d.audit.conditionsExpanded, false)
			if developerAuditReportAvailable(d.snapshot) {
				p.buildDeveloperAuditSave(c)
				p.buildDeveloperWorkbenchButton(c, &report)
			}
		}
		buildDeveloperTrials(c, report, names, state, &d.runTrial, &d.audit.result)
		if state == "running" || state == "failed" {
			return
		}
		if len(report.ToolScores) > 0 {
			developerDisclosure(c, "developer-tool-totals", "工具汇总", &d.toolTotalsExpanded)
		}
		for _, result := range report.Reports {
			if report.Kind == developer.EvaluateTools && !d.toolTotalsExpanded && result.Errors == 0 {
				continue
			}
			name := result.Target.Model
			if connection := names[result.Target.ID]; connection != "" {
				name += " · " + connection
			}
			stats := fmt.Sprintf("通过 %d   未通过 %d   请求错误 %d", result.Passed, result.Failed, result.Errors)
			if report.Kind == developer.EvaluateAgent {
				budgetExhausted := 0
				for _, trial := range report.Trials {
					if trial.TargetID == result.Target.ID && trial.Status == "budget_exhausted" {
						budgetExhausted++
					}
				}
				stats = fmt.Sprintf("通过 %d   未通过 %d   预算用尽 %d   执行故障 %d", result.Passed, result.Failed, budgetExhausted, result.Errors-budgetExhausted)
			}
			for _, score := range report.Scores {
				if result.Target.ID == score.TargetID && score.WeightedScore != nil {
					stats = fmt.Sprintf("得分 %.1f%%   稳定通过 %d/%d 题   请求错误 %d", *score.WeightedScore, score.ConsistentTaskPasses, score.TotalTasks, score.ExecutionErrors)
				}
			}
			ui.Column(c.Key(result.Target.ID)).FillWidth().Gap(theme.Space2).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Wrap().Children(func() {
					ui.Text(c, name).FontSize(workspaceFontBody).FontWeight(600).Wrap()
					if report.Kind != developer.EvaluateTools || result.Errors > 0 {
						if report.Kind == developer.EvaluateTools {
							stats = fmt.Sprintf("请求错误 %d", result.Errors)
						}
						ui.Text(c, stats).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).Wrap()
					}
				})
				if report.Kind == developer.EvaluateTools && d.toolTotalsExpanded {
					buildDeveloperToolTable(c, result.Target.ID, report.ToolScores)
				}
			})
		}
		if d.reportText != "" {
			developerDisclosure(c, "developer-report-details", "完整报告（JSON）", &d.reportExpanded)
			if d.reportExpanded {
				workspaceControlTextArea(c, "developer-report", &d.reportText).Label("Latest developer report JSON").ReadOnly(true).Height(240).FillWidth()
			}
		}
	})
}

func developerAgentBudget(report developer.Report) string {
	var timeoutMS int64
	if len(report.Reports) > 0 {
		timeoutMS = report.Reports[0].TimeoutMS
	}
	return fmt.Sprintf("最多 %d 次请求 · 每轮最多 %d 次 · 每次最多输出 %d token · 单次超时 %d 毫秒",
		report.TotalPlannedCalls, report.MaxCallsPerTrial, report.MaxTokensPerCall, timeoutMS)
}

func buildDeveloperToolTable(c *ui.Context, targetID string, scores []developer.ToolScore) {
	t := c.Theme()
	ratio := func(n, total int) string {
		if total == 0 {
			return "–"
		}
		return fmt.Sprintf("%d/%d", n, total)
	}
	row := func(key, name, detail string, values []string, heading bool) {
		r := ui.Row(c.Key(key)).Role(ui.RoleRow).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center)
		nameRole, cellRole := ui.RoleRowHeader, ui.RoleCell
		if heading {
			r.Background(workspacePalette(c).subtle).Radius(theme.RadiusSmall)
			nameRole, cellRole = ui.RoleColumnHeader, ui.RoleColumnHeader
		}
		r.Children(func() {
			ui.Column(c).Role(nameRole).Label(name).Width(0).MinWidth(0).Grow(3).Gap(theme.Space1).Children(func() {
				ui.Text(c, name).FontSize(workspaceFontBody).FontWeight(600).SingleLine()
				if detail != "" {
					ui.Text(c, detail).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap()
				}
			})
			for _, value := range values {
				cell := ui.Text(c, value).Role(cellRole).Width(0).MinWidth(0).Grow(1).FontSize(workspaceFontBody)
				if heading {
					cell.FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap()
				}
			}
		})
	}
	ui.Column(c).Role(ui.RoleTable).Label("Tool evaluation results").FillWidth().Gap(0).Children(func() {
		row("head", "工具", "", []string{"选对工具", "参数正确", "执行成功", "有工具通过", "无工具通过"}, true)
		for _, score := range scores {
			if score.TargetID != targetID {
				continue
			}
			name := score.Tool
			if name == "direct_answer" {
				name = "直接回答"
			}
			var calls []string
			for tool, count := range score.ObservedCalls {
				calls = append(calls, fmt.Sprintf("%s ×%d", tool, count))
			}
			for tool, count := range score.AnswerToolCalls {
				calls = append(calls, fmt.Sprintf("续答 %s ×%d", tool, count))
			}
			sort.Strings(calls)
			detail := ""
			if len(calls) > 0 {
				detail = "调用 " + strings.Join(calls, " · ")
			}
			row(score.Tool, name, detail, []string{
				ratio(score.Selected, score.Opportunities),
				ratio(score.ValidArguments, score.Selected),
				ratio(score.Executed, score.ValidArguments),
				ratio(score.WithToolsPassed, score.WithToolsGraded),
				ratio(score.WithoutToolsPassed, score.WithoutToolsGraded),
			}, false)
			kit.Divider(c, false)
		}
	})
}

// buildDeveloperDebug collects the task debugging views that ordinary settings
// pages no longer show. Each opens the existing read-only owner.
func (p *NativePage) buildDeveloperDebug(c *ui.Context) {
	settingsGroup(c, "developer-debug", "调试", "", func() {
		ui.Row(c).Gap(8).Wrap().Children(func() {
			workspaceControlIconButton(c, "developer-debug-records", "会话记录与导出", "file-text", "secondary", p.paneBusy).Label("View and export session records").OnClick(p.openInspector)
			workspaceControlIconButton(c, "developer-debug-waits", "等待中的任务", "clock", "secondary", p.paneBusy).Label("Open waiting tasks").OnClick(p.openWaits)
			workspaceControlIconButton(c, "developer-debug-routing", "路由与故障切换", "git-branch", "secondary", p.paneBusy).Label("Open routing and fallback").OnClick(func() { p.setPane("routing") })
			workspaceControlIconButton(c, "developer-debug-handoffs", "交接记录", "list", "secondary", p.paneBusy).Label("Open handoff records").OnClick(func() { p.openHandoffs("") })
		})
	})
}
