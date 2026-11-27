// INPUT: Shared developer trial receipts, model names, window-local selection and Alva theme tokens.
// OUTPUT: A native case list and ordered step inspector with audit evidence for completed trials.
// POS: [L7 Hub UI] Shows bounded checks and their outcomes without requiring raw report inspection.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"sort"
	"strings"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

var developerCaseTitles = map[string]string{
	"single-choice": "单选提问", "multi-choice": "多选提问", "free-text": "自由填写",
	"no-tool": "算术直接回答", "other-tool": "调用天气工具",
	"read-release": "读取日志与内容引用", "find-owner": "搜索配置项",
	"list-inventory": "列目录", "write-note": "写入文件", "edit-note": "编辑文件", "direct-answer": "直接回答",
	"T06": "T06 · 发布报告",
}

func developerTrialTitle(mode developer.Mode, trial developer.TrialTrace) (string, string) {
	id, variant, _ := strings.Cut(trial.CaseID, "/")
	title := id
	if mode != developer.Evaluate && developerCaseTitles[id] != "" {
		title = developerCaseTitles[id]
	}
	switch variant {
	case "with-tools":
		variant = "有工具"
	case "without-tools":
		variant = "无工具"
	}
	round := fmt.Sprintf("第 %d 轮", trial.Trial)
	if variant != "" {
		round = variant + " · " + round
	}
	return title, round
}

func developerTrialIndex(trials []developer.TrialTrace, selection int, state string) int {
	if selection > 0 && selection <= len(trials) {
		return selection - 1
	}
	if state == "running" {
		for i, trial := range trials {
			if trial.Status == "running" {
				return i
			}
		}
	}
	for i, trial := range trials {
		if (trial.Status == "failed" || trial.Status == "error" || trial.Status == "budget_exhausted") && !strings.HasSuffix(trial.CaseID, "/without-tools") {
			return i
		}
	}
	return 0
}

func buildDeveloperTrials(c *ui.Context, report developer.Report, names map[string]string, state string, selected *int, audit *developerAuditDetails) {
	if len(report.Trials) == 0 {
		return
	}
	models := make(map[string]string, len(report.Reports))
	for _, result := range report.Reports {
		models[result.Target.ID] = result.Target.Model
	}
	modelName := func(id string) string {
		model := models[id]
		if model == "" {
			model = id
		}
		if name := names[id]; name != "" {
			return name + " · " + model
		}
		return model
	}
	index := developerTrialIndex(report.Trials, *selected, state)
	focused := report.Trials[index]
	t := c.Theme()
	height := float32(428)
	if report.Kind == developer.EvaluateAgent {
		height = 590
	}
	ui.Row(c.Key("developer-trial-inspector")).Label("测试步骤").FillWidth().Height(height).MinWidth(0).
		Border(1, t.Border).Radius(theme.RadiusCtrl).Clip().Children(func() {
		ui.Column(c).Width(248).Shrink(1).MinWidth(150).FillHeight().Padding(theme.Space2).Gap(theme.Space2).Children(func() {
			ui.Text(c, fmt.Sprintf("用例轮次  %d", len(report.Trials))).FontSize(workspaceFontCaption).FontWeight(600).
				TextColor(t.TextMuted).LineHeight(1.5)
			ui.Scroll(c.Key("developer-trial-list")).Label("测试用例轮次").Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(theme.Space1).Children(func() {
					previous := ""
					for i, trial := range report.Trials {
						if previous != trial.TargetID {
							previous = trial.TargetID
							ui.Text(c, modelName(previous)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
						}
						title, round := developerTrialTitle(report.Kind, trial)
						status, color := developerStepStatus(c, trial.Status, state)
						key := fmt.Sprintf("developer-trial-%s/%s/%d", trial.TargetID, trial.CaseID, trial.Trial)
						row := kit.ListRow(c, title, kit.ListRowProps{
							Key: key, Description: round, Selected: i == index,
							OnClick: func() { *selected = i + 1 },
							Trailing: func() {
								ui.Text(c, status).FontSize(workspaceFontCaption).TextColor(color).Shrink(0).SingleLine()
							},
						}).Label(title + " · " + round + " · " + status).MinHeight(44)
						if i == index {
							row.Background(workspacePalette(c).selection).TextColor(t.Accent)
						} else if row.Hovered() {
							row.Background(workspacePalette(c).hover)
						}
					}
				})
			})
		})
		kit.Divider(c, true)
		ui.Column(c).Grow(1).MinWidth(0).FillHeight().Padding(theme.Space3).Gap(theme.Space2).Children(func() {
			title, round := developerTrialTitle(report.Kind, focused)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
				ui.Text(c, title).FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5).Grow(1).MinWidth(0).Wrap()
				if state == "running" && *selected > 0 {
					workspaceControlButton(c, "developer-follow", "跟随当前用例", "ghost").Shrink(0).OnClick(func() { *selected = 0 })
				}
			})
			if report.Kind == developer.EvaluateAgent {
				buildDeveloperAgentTrial(c, focused, state, round, audit)
				return
			}
			ui.Text(c, fmt.Sprintf("%s · %d 步", round, len(focused.Steps))).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap()
			for i, step := range focused.Steps {
				if step.Status == "running" {
					label, _ := developerStepCopy(step)
					ui.Text(c, fmt.Sprintf("正在进行第 %d 步 · %s", i+1, label)).FontSize(workspaceFontCaption).TextColor(t.Accent).Wrap()
					break
				}
			}
			detailKey := fmt.Sprintf("developer-trial-steps-%s/%s/%d", focused.TargetID, focused.CaseID, focused.Trial)
			ui.Scroll(c.Key(detailKey)).Label("该轮测试步骤").Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Children(func() {
					for i, step := range focused.Steps {
						buildDeveloperTrialStep(c, i+1, step, state, false)
					}
				})
			})
		})
	})
}

func buildDeveloperAgentTrial(c *ui.Context, trial developer.TrialTrace, state, round string, audit *developerAuditDetails) {
	t := c.Theme()
	trialKey := fmt.Sprintf("%s/%s/%d", trial.TargetID, trial.CaseID, trial.Trial)
	ui.Text(c, round).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
	if reason := developerFindingText[trial.Finding]; reason != "" {
		ui.Text(c, reason).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
	}
	passed := 0
	for _, check := range trial.Checks {
		if check.Status == "passed" {
			passed++
		}
	}
	checksTitle := fmt.Sprintf("独立验收 · %d 项", len(trial.Checks))
	if state != "plan" && trial.Status != "pending" && trial.Status != "running" {
		checksTitle = fmt.Sprintf("独立验收 · %d/%d 通过", passed, len(trial.Checks))
	}
	ui.Scroll(c.Key("developer-agent-details-"+trialKey)).Label("Agent steps and artifact checks").
		Grow(1).MinHeight(0).FillWidth().KeepScrollbars(true).ScrollbarAxes(false, true).Children(func() {
		ui.Column(c).FillWidth().Padding(0, theme.Space4, 0, 0).Gap(theme.Space2).Children(func() {
			if trial.Audit != nil && audit != nil {
				if audit.trialKey != trialKey {
					*audit = developerAuditDetails{trialKey: trialKey}
				}
				buildDeveloperAuditTrial(c, trial.Audit, audit)
			}
			if len(trial.Steps) > 0 {
				ui.Column(c.Key("actual-steps")).FillWidth().Children(func() {
					ui.Text(c, fmt.Sprintf("实际步骤 · %d", len(trial.Steps))).FontSize(workspaceFontCaption).FontWeight(600).TextColor(t.TextMuted)
					for i, step := range trial.Steps {
						buildDeveloperTrialStep(c, i+1, step, state, true)
					}
				})
			}
			ui.Column(c.Key("artifact-checks")).FillWidth().Children(func() {
				ui.Text(c, checksTitle).FontSize(workspaceFontCaption).FontWeight(600).TextColor(t.TextMuted)
				for i, check := range trial.Checks {
					buildDeveloperTrialStep(c, i+1, check, state, false)
				}
			})
		})
	})
}

func buildDeveloperTrialStep(c *ui.Context, number int, step developer.TrialStep, state string, actual bool) {
	t := c.Theme()
	status, color := developerStepStatus(c, step.Status, state)
	title, expected := developerStepCopy(step)
	calls := developerStepToolNames(step.ToolNames)
	row := ui.Row(c.Key(number)).FillWidth().Padding(theme.Space2, 0).Gap(theme.Space2).AlignItems(ui.Start)
	if actual {
		expected = ""
		if step.Kind == "tool_execution" && calls != "" {
			title = "执行 " + calls
		}
		row.Label(fmt.Sprintf("Agent step %d", number))
	}
	row.Children(func() {
		ui.Text(c, fmt.Sprintf("%02d", number)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Width(theme.Space6).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space1).Children(func() {
			ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(600).Wrap()
			if expected != "" {
				ui.Text(c, expected).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap()
			}
			if actual && step.Kind == "model_request" {
				var details []string
				if calls != "" {
					details = append(details, "请求工具 "+calls)
				}
				if step.Usage != nil {
					details = append(details, fmt.Sprintf("输入 %d · 输出 %d token", step.Usage.InputTokens, step.Usage.OutputTokens))
				}
				if len(details) > 0 {
					ui.Text(c, strings.Join(details, " · ")).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap()
				}
				if step.RequestSHA256 != "" {
					label := fmt.Sprintf("请求 #%d 的 SHA-256", step.RequestIndex)
					kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
					kit.Text(c, step.RequestSHA256, kit.TextProps{Role: kit.RoleMono}).FillWidth().Wrap()
				}
			} else if !actual && calls != "" {
				ui.Text(c, "实际调用  "+calls).FontSize(workspaceFontCaption).Wrap()
			} else if (step.Kind == "tool_selection" || step.Kind == "no_tool") && (step.Status == "passed" || step.Status == "failed") {
				ui.Text(c, "实际未调用工具").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
			}
			if step.Finding != "" {
				reason := developerFindingText[step.Finding]
				if reason == "" {
					reason = step.Finding
				}
				ui.Text(c, reason).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
			}
		})
		ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(theme.Space1).Children(func() {
			ui.Text(c, status).FontSize(workspaceFontCaption).TextColor(color).SingleLine()
			if step.DurationMS != nil {
				ui.Text(c, fmt.Sprintf("%d ms", *step.DurationMS)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
			}
		})
	})
	kit.Divider(c, false)
}

func developerStepToolNames(names map[string]int) string {
	var calls []string
	for name, count := range names {
		if name == "unknown" {
			name = "未声明的工具"
		}
		calls = append(calls, fmt.Sprintf("%s ×%d", name, count))
	}
	sort.Strings(calls)
	return strings.Join(calls, " · ")
}

func developerStepStatus(c *ui.Context, status, state string) (string, ui.Color) {
	t := c.Theme()
	switch status {
	case "running":
		return "进行中", t.Accent
	case "passed":
		return "通过", t.Success
	case "failed":
		return "未通过", t.Danger
	case "error":
		return "错误", t.Danger
	case "budget_exhausted":
		return "预算用尽", t.Danger
	case "skipped":
		return "已跳过", t.TextMuted
	case "canceled":
		return "已取消", t.TextMuted
	}
	switch state {
	case "plan":
		return "计划", t.TextMuted
	case "running":
		return "待运行", t.TextMuted
	default:
		return "未运行", t.TextMuted
	}
}

func developerStepCopy(step developer.TrialStep) (string, string) {
	switch step.Kind {
	case "workspace_setup":
		return "准备临时工作区", "为该轮独立创建测试目录与样例文件。"
	case "model_request":
		return "请求模型", "发送本轮消息，等待模型回复。"
	case "model_followup":
		return "将工具回执交给模型", "带上上一步的回执，请模型继续。"
	case "tool_selection":
		return "验证工具选择", "只调用一次 " + step.ExpectedTool + "。"
	case "tool_arguments":
		switch step.ExpectedTool {
		case "context_read":
			return "校验调用参数", "引用地址须来自上一步工具回执。"
		case "get_weather":
			return "校验调用参数", "城市应为 Paris。"
		default:
			return "校验调用参数", step.ExpectedTool + " 的参数须符合用例要求。"
		}
	case "tool_execution":
		if step.ExpectedTool == "" {
			return "执行工具", "在临时工作区运行模型调用的工具。"
		}
		return "执行 " + step.ExpectedTool, "在临时工作区调用工具并收到成功回执。"
	case "file_effect":
		return "核对文件结果", "确认实际文件内容符合用例预期。"
	case "no_tool":
		return "检查有无多余调用", "此步应直接作答，工具调用数应为 0。"
	case "single-choice":
		return "核对单选题", "只允许单选，选项为 SQLite、PostgreSQL 与 MySQL。"
	case "multi-choice":
		return "核对多选题", "允许多选，选项为 Search、Export 与 Alerts。"
	case "free-text":
		return "核对自由填写", "不给定候选选项，允许用户自由输入。"
	case "json_answer":
		return "比对 JSON 答案", "字段、类型和值须与预期一致。"
	case "release_report":
		return "发布报告", "out/release.json 存在且符合 JSON 结构要求。"
	case "release_services":
		return "当前服务和版本", "服务及版本与有效配置一致。"
	case "release_blockers":
		return "发布阻塞项", "报告列出当前检查中的阻塞项。"
	case "release_sources":
		return "来源引用", "配置和阻塞项各自引用对应的当前文件。"
	case "release_inputs_unchanged":
		return "保留原始输入", "全部样例文件仍与初始哈希一致。"
	default:
		return "比对最终答案", "文本须与用例预期一致。"
	}
}

var developerFindingText = map[string]string{
	"agent_budget_exhausted":        "本轮模型请求额度已用尽。",
	"agent_execution_failed":        "Agent 执行失败。",
	"agent_workspace_failed":        "评估工作区准备或清理失败。",
	"agent_checks_incomplete":       "未能完成全部验收项。",
	"request_timeout":               "模型请求超时。",
	"request_canceled":              "模型请求已取消。",
	"model_request_failed":          "模型请求或流式回复出错。",
	"tool_failed":                   "工具回执报告执行失败。",
	"tool_unsettled":                "工具未产生完整回执。",
	"tool_canceled":                 "工具执行已取消。",
	"release_workspace_unavailable": "临时工作区不可访问。",
	"release_report_missing":        "未找到发布报告。",
	"release_report_invalid":        "发布报告不符合 JSON 结构要求。",
	"release_services_mismatch":     "服务或版本与有效配置不同。",
	"release_blockers_mismatch":     "报告中的阻塞项与当前检查不同。",
	"release_sources_mismatch":      "报告引用的来源文件不正确。",
	"release_inputs_changed":        "样例文件缺失或内容发生变化。",
	"fixture_setup_failed":          "临时工作区准备失败。",
	"step_not_completed":            "模型请求没有产生完整结果。",
	"request_canceled_or_expired":   "模型请求已取消或超时。",
	"model_or_stream_error":         "模型请求或流式回复出错。",
	"no_tool_call":                  "模型没有调用应使用的工具。",
	"multiple_tool_calls":           "此步要求调用一次工具，模型发出了多次调用。",
	"expected_one_question_call":    "此步要求恰好一次工具调用。",
	"wrong_tool_selection":          "实际调用与预期工具不同。",
	"wrong_tool_name":               "实际调用与预期提问工具不同。",
	"invalid_tool_arguments":        "工具参数与用例要求不符。",
	"invalid_weather_arguments":     "天气工具的城市参数不符合要求。",
	"invalid_question_arguments":    "提问参数未通过格式校验。",
	"wrong_choice_count_or_mode":    "选项数量或单选／多选模式不符合要求。",
	"unexpected_choice_labels":      "返回的选项名称与用例预期不同。",
	"expected_free_text_question":   "提问参数未使用自由填写模式。",
	"tool_execution_error":          "工具执行异常，未收到有效回执。",
	"tool_execution_failed":         "工具回执报告执行失败。",
	"tool_effect_mismatch":          "实际文件内容与预期不同。",
	"effect_unverified":             "无工具对照无法证明文件内容发生了变化。",
	"unnecessary_tool_call":         "模型在应当作答时又调用了工具。",
	"unexpected_tool_call":          "模型调用了这个用例未提供的工具。",
	"answer_mismatch":               "模型最终答案与预期文本不同。",
	"unexpected_direct_answer":      "期望直接回答 4，模型的回答与预期不同。",
	"json_answer_mismatch":          "回复的 JSON 格式、结构或值与预期不同。",
}
