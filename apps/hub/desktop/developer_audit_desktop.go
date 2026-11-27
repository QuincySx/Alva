// INPUT: Opt-in Agent evaluation plans, active trial identity and bounded audit receipts.
// OUTPUT: Native audit configuration, comparable conditions, live guidance and retained artifact evidence.
// POS: [L7 Hub UI] Uses shared evaluation facts and never redirects a guidance draft to a different trial.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type developerAuditPane struct {
	enabled                          bool
	preset                           string
	planExpanded, conditionsExpanded bool
	guide                            developerAuditDraft
	result                           developerAuditDetails
	historyOpen                      bool
	saveOpen                         bool
	saving                           bool
	savePath, saved, saveProblem     string
	history                          [2]developerAuditHistorySlot
	comparison                       *developer.AuditComparison
	comparisonProblem                string
	comparisonTrial                  int
	factorsExpanded                  bool
}

type developerAuditDraft struct {
	job                     uint64
	target, label           string
	trial                   int
	text, lastSent, problem string
}

type developerAuditDetails struct {
	trialKey                                  string
	guidance, firstArtifact, artifact, writes bool
}

func (p *NativePage) buildDeveloperAuditOptions(c *ui.Context, running bool) {
	a := &p.developer.audit
	kit.Divider(c, false)
	enable := kit.Checkbox(c, &a.enabled, "启用 Agent 评估审计", kit.CheckboxProps{Key: "developer-audit-enable", Disabled: running}).OnChange(p.invalidateDeveloperPlan)
	kit.Tooltip(c, enable, "记录请求、补充消息和交付物，保存时导出。")
	if a.enabled {
		kit.Text(c, "预置补充消息（可选）", kit.TextProps{Strong: true})
		preset := kit.TextArea(c, &a.preset, kit.TextAreaProps{Key: "developer-audit-preset", Label: "预置补充消息", MinLines: 2, MaxLines: 4, Disabled: running}).FillWidth().OnChange(p.invalidateDeveloperPlan)
		kit.Tooltip(c, preset, "每行一条，各轮按顺序发送。")
	}
}

func buildDeveloperAuditConditions(c *ui.Context, report developer.Report, expanded *bool, preview bool) {
	a := report.Audit
	ui.Column(c.Key("developer-audit-conditions")).FillWidth().MinWidth(0).Gap(theme.Space2).Children(func() {
		kit.Text(c, fmt.Sprintf("审计 · %s v%s · %d 个初始文件 · %d 项工具 · %d 条预置消息", report.DatasetID, report.DatasetVersion, len(a.Files), len(a.Tools), len(a.Guidance)), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		if preview {
			kit.Text(c, "初始用户任务", kit.TextProps{Strong: true})
			developerAuditReadOnly(c, "task-preview", "初始用户任务", a.TaskPrompt, 4)
		}
		developerDisclosure(c, "developer-audit-condition-toggle", "初始环境与评估条件", expanded)
		if !*expanded {
			return
		}
		if !preview {
			kit.Text(c, "初始用户任务", kit.TextProps{Strong: true})
			developerAuditReadOnly(c, "task-receipt", "初始用户任务", a.TaskPrompt, 4)
		}
		kit.Text(c, "模型路由与轮次", kit.TextProps{Strong: true})
		for _, result := range report.Reports {
			kit.Text(c.Key(result.Target.ID), fmt.Sprintf("%s · %s · %s · %d 轮", result.Target.Model, result.Target.Protocol, result.Target.ID, result.Repeats), kit.TextProps{Role: kit.RoleCaption})
		}
		kit.Text(c, "工作区目录："+strings.Join(a.Directories, " / "), kit.TextProps{})
		kit.Text(c, a.WorkspacePolicy, kit.TextProps{Role: kit.RoleCaption})
		kit.Text(c, fmt.Sprintf("要求交付 %s，最多 %d 字节", a.ArtifactPath, a.MaxArtifactBytes), kit.TextProps{})
		kit.Text(c, fmt.Sprintf("每轮最多 %d 次请求 · 输出 %d token/次 · 超时 %s/次 · 并发工具上限 %d",
			a.MaxCallsPerTrial, a.MaxOutputTokens, time.Duration(a.PerCallTimeoutNS), a.MaxConcurrentTools), kit.TextProps{Role: kit.RoleCaption})
		environment := a.Environment
		kit.Text(c, fmt.Sprintf("运行环境 · 配方 v%d · %s/%s · %s · 构建 %s", a.RecipeVersion, environment.OS, environment.Arch, environment.GoVersion, environment.BuildVersion), kit.TextProps{Role: kit.RoleCaption})
		if environment.Revision != "" {
			kit.Text(c, "源码版本 · "+environment.Revision+" · 工作树改动 "+environment.Modified, kit.TextProps{Role: kit.RoleCaption}).FillWidth().Wrap()
		}
		developerAuditSHA(c, "任务与验收", a.FixtureSHA256)
		developerAuditSHA(c, "起始环境", a.BaselineSHA256)
		for _, file := range a.Files {
			ui.Column(c.Key(file.Path)).FillWidth().Gap(theme.Space1).Children(func() {
				developerAuditSHA(c, file.Path, file.SHA256)
				developerAuditReadOnly(c, "file", file.Path, file.Text, 5)
			})
		}
		kit.Text(c, "初始系统提示词", kit.TextProps{Strong: true})
		developerAuditReadOnly(c, "system-prompt", "初始系统提示词", a.SystemPrompt, 4)
		kit.Text(c, "可用工具", kit.TextProps{Strong: true})
		for _, tool := range a.Tools {
			kit.Text(c.Key(tool.Name), tool.Name+" · "+tool.Description, kit.TextProps{Role: kit.RoleCaption})
		}
		for i, message := range a.Guidance {
			kit.Text(c.Key(i), fmt.Sprintf("预置消息 %d · %s", i+1, message), kit.TextProps{})
		}
	})
}

func developerAuditReadOnly(c *ui.Context, key, label, value string, lines int) {
	height := float32(lines)*theme.FontSizeBody*theme.LineNormal + theme.Space6
	ui.Scroll(c.Key(key)).Label(label).FillWidth().MinWidth(0).Height(height).KeepScrollbars(true).
		ScrollbarAxes(false, true).Border(1, c.Theme().Border).Radius(theme.RadiusCtrl).Children(func() {
		ui.Column(c).FillWidth().MinWidth(0).Padding(theme.Space3).Children(func() {
			kit.Text(c, value, kit.TextProps{}).Selectable().FillWidth().MinWidth(0).Wrap()
		})
	})
}

func developerAuditSHA(c *ui.Context, label, digest string) {
	if digest != "" {
		kit.Text(c, label+" · SHA-256", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		kit.Text(c, digest, kit.TextProps{Role: kit.RoleMono}).FillWidth().MinWidth(0).Wrap()
	}
}

func developerAuditActiveTrial(snapshot developer.Snapshot) (int, bool) {
	if snapshot.State == "running" && snapshot.Report.Audit != nil {
		for i, trial := range snapshot.Report.Trials {
			if trial.Status == "running" && trial.Audit != nil {
				return i, true
			}
		}
	}
	return 0, false
}

func (p *NativePage) buildDeveloperAuditGuide(c *ui.Context) {
	d := &p.developer
	guide := &d.audit.guide
	index, running := developerAuditActiveTrial(d.snapshot)
	current := running && guide.job == d.snapshot.ID && guide.target == d.snapshot.Report.Trials[index].TargetID && guide.trial == d.snapshot.Report.Trials[index].Trial
	if !current && guide.text == "" {
		*guide = developerAuditDraft{}
	}
	if guide.job == 0 {
		kit.Button(c, "补充当前轮次", kit.ButtonProps{Key: "developer-audit-guide-open", Disabled: !running || d.stopping, OnClick: func() {
			trial := d.snapshot.Report.Trials[index]
			label := trial.TargetID
			for _, result := range d.snapshot.Report.Reports {
				if result.Target.ID == trial.TargetID {
					label = result.Target.Model + " · " + label
					break
				}
			}
			*guide = developerAuditDraft{job: d.snapshot.ID, target: trial.TargetID, trial: trial.Trial, label: fmt.Sprintf("%s · %s · 第 %d 轮", label, trial.CaseID, trial.Trial)}
			d.runTrial = index + 1
		}})
		return
	}
	kit.Text(c, "补充消息 · "+guide.label, kit.TextProps{Strong: true})
	message := guide.lastSent
	if !current {
		message = "此轮已结束"
	}
	if message != "" {
		kit.Text(c, message, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Role(ui.RoleStatus)
	}
	if guide.problem != "" {
		kit.Text(c, guide.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger}).Role(ui.RoleStatus)
	}
	input := kit.TextArea(c, &guide.text, kit.TextAreaProps{Key: "developer-audit-live-guidance", Label: "给当前轮次的补充消息", MinLines: 2, MaxLines: 4}).FillWidth()
	if current {
		kit.Tooltip(c, input, "提交后将在此轮的下一次可用模型请求中尝试送达。")
	}
	ui.Row(c).FillWidth().Gap(theme.Space2).Wrap().Children(func() {
		kit.Button(c, "提交补充消息", kit.ButtonProps{Key: "developer-audit-guide-submit", Kind: kit.Primary, Disabled: !current || d.stopping || strings.TrimSpace(guide.text) == "", OnClick: func() {
			_, err := p.Service.Developer.Guide(guide.job, guide.target, guide.trial, guide.text)
			if err != nil {
				guide.problem = err.Error()
				p.pollDeveloper()
				return
			}
			guide.text, guide.problem = "", ""
			guide.lastSent = "已提交"
			d.runTrial = index + 1
			p.pollDeveloper()
		}})
		kit.Button(c, "关闭消息输入", kit.ButtonProps{Key: "developer-audit-guide-close", Kind: kit.Ghost, OnClick: func() { *guide = developerAuditDraft{} }})
	})
}

func developerAuditGuidanceStatus(message developer.AgentGuidance) string {
	switch message.Status {
	case "delivered":
		return fmt.Sprintf("已送达第 %d 次请求", message.RequestIndex)
	case "not_delivered":
		return "未送达"
	default:
		return "等待送达"
	}
}

func buildDeveloperAuditGuidance(c *ui.Context, messages []developer.AgentGuidance) {
	for i, message := range messages {
		source := "运行中补充"
		if message.Source == "preset" {
			source = "预置"
		}
		ui.Column(c.Key(i)).FillWidth().Gap(theme.Space1).Children(func() {
			kit.Text(c, fmt.Sprintf("%s · %s", source, developerAuditGuidanceStatus(message)), kit.TextProps{Strong: true})
			kit.Text(c, message.Text, kit.TextProps{}).FillWidth().Wrap()
			if message.DeliveredAt != nil {
				kit.Text(c, "送达 · "+message.DeliveredAt.Local().Format("2006-01-02 15:04:05 MST"), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
			}
			if message.SubmittedAt != nil {
				kit.Text(c, "提交 · "+message.SubmittedAt.Local().Format("2006-01-02 15:04:05 MST"), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
			}
			if message.Finding != "" {
				kit.Text(c, message.Finding, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
			}
		})
	}
}

func buildDeveloperAuditTrial(c *ui.Context, trial *developer.AgentAuditTrial, state *developerAuditDetails) {
	ui.Column(c.Key("audit-evidence")).FillWidth().MinWidth(0).Gap(theme.Space2).Children(func() {
		if len(trial.Guidance) > 0 {
			last := trial.Guidance[len(trial.Guidance)-1]
			developerDisclosure(c, "developer-audit-guidance-receipts", fmt.Sprintf("补充消息 · %d 条", len(trial.Guidance)), &state.guidance)
			if state.guidance {
				buildDeveloperAuditGuidance(c, trial.Guidance)
			} else {
				kit.Text(c, "最新消息 · "+developerAuditGuidanceStatus(last), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Role(ui.RoleStatus)
			}
		}
		if artifact := trial.Artifact; artifact != nil {
			developerDisclosure(c, "developer-audit-artifact", "最终交付物 · "+artifact.Path, &state.artifact)
			buildDeveloperAuditArtifact(c, "final", artifact, state.artifact, "交付物原文")
		}
		if artifact := trial.FirstArtifact; artifact != nil {
			developerDisclosure(c, "developer-audit-first-artifact", "首次写入的交付物", &state.firstArtifact)
			if state.firstArtifact {
				buildDeveloperAuditArtifact(c, "first", artifact, true, "首次交付物原文")
			}
		}
		if len(trial.Writes) > 0 {
			developerDisclosure(c, "developer-audit-writes", fmt.Sprintf("交付物写入记录 · %d 次", len(trial.Writes)), &state.writes)
			if state.writes {
				for _, write := range trial.Writes {
					ui.Column(c.Key(write.StepIndex)).FillWidth().Gap(theme.Space1).Children(func() {
						kit.Text(c, fmt.Sprintf("步骤 %d", write.StepIndex), kit.TextProps{Strong: true})
						kit.Text(c, "写入前 · "+developerAuditArtifactStatus(write.Before.Status), kit.TextProps{})
						developerAuditSHA(c, "写入前", write.Before.SHA256)
						kit.Text(c, "写入后 · "+developerAuditArtifactStatus(write.After.Status), kit.TextProps{})
						developerAuditSHA(c, "写入后", write.After.SHA256)
					})
				}
			}
		}
		if trial.OmittedWrites > 0 {
			kit.Text(c, fmt.Sprintf("另有 %d 次写入超出记录上限。", trial.OmittedWrites), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		}
	})
}

func developerAuditArtifactStatus(status string) string {
	switch status {
	case "present":
		return "已留存"
	case "invalid":
		return "验收格式无效"
	case "missing":
		return "未生成"
	case "unavailable":
		return "无法读取"
	default:
		return status
	}
}

func buildDeveloperAuditArtifact(c *ui.Context, key string, artifact *developer.AgentArtifact, expanded bool, label string) {
	ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(theme.Space1).Children(func() {
		kit.Text(c, fmt.Sprintf("%s · %d 字节", developerAuditArtifactStatus(artifact.Status), artifact.Bytes), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		developerAuditSHA(c, "文件原件", artifact.SHA256)
		if artifact.Finding != "" {
			kit.Text(c, artifact.Finding, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		}
		if expanded && artifact.SHA256 != "" {
			if !utf8.Valid(artifact.Data) {
				kit.Text(c, "此交付物含有非 UTF-8 字节，原件保存在审计报告中。", kit.TextProps{})
				return
			}
			original := string(artifact.Data)
			lines := min(20, max(5, strings.Count(original, "\n")+1))
			developerAuditReadOnly(c, "artifact-original", label, original, lines)
			kit.Button(c, "复制原文", kit.ButtonProps{Key: "developer-audit-copy-artifact", Kind: kit.Ghost, OnClick: func() { c.WriteClipboard(original) }}).Label("复制" + label)
		}
	})
}
