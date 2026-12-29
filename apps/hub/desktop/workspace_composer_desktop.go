//go:build desktop

package hubdesktop

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type modelSwitchGuard struct {
	open         bool
	forCompanion bool
	sessionID    string
	target       hub.Target
	usedTokens   uint64
	windowTokens uint64
}

type workspaceComposerState struct {
	handoff                                         bool
	addOpen, permissionOpen, targetOpen, folderOpen bool
	target                                          hub.Target
	targetFocus, editor                             ui.Handle
	targetActive, context                           string
	confirmFull                                     bool
	settingsSaving                                  bool
	modelPicker                                     workspaceModelPickerState
	targetCopy                                      workspaceModelTargetCopy
	contextOpen                                     bool // context meter popover (M4)
	switchGuard                                     modelSwitchGuard
}

func (s *workspaceComposerState) closePopovers() {
	s.addOpen, s.permissionOpen, s.targetOpen, s.folderOpen = false, false, false, false
	s.handoff = false
	s.targetActive = ""
	s.confirmFull = false
	s.targetFocus.CancelFocus()
	s.modelPicker.searchFocus.CancelFocus()
	s.modelPicker.open = false
	s.contextOpen = false
}

func (p *NativePage) workspaceComposerTarget() hub.Target {
	if p.selected != "" && p.detail.Session.ID == p.selected {
		if branch, err := product.ActiveBranch(p.detail); err == nil {
			return branch.Target
		}
	}
	// An explicit home choice keeps its route. Without one, the new task
	// follows the live new-task route, so it adopts the first route that
	// appears and shows an unavailable default instead of replacing it.
	if p.composer.target.EngineID != "" {
		return p.composer.target
	}
	return p.api().NewTaskRoute().Target
}

// workspaceHomeDefaultUnavailable reports the explicit application default the
// unchosen home composer shows when that default no longer resolves.
func (p *NativePage) workspaceHomeDefaultUnavailable() (hub.Target, bool) {
	if p.selected != "" || p.composer.target.EngineID != "" {
		return hub.Target{}, false
	}
	route := p.api().NewTaskRoute()
	return route.Target, route.Unavailable
}

// workspaceHomeTarget is the route to remember for a home draft: only an
// explicit choice. The connections-only placeholder is never a choice, so a
// draft saved before any route existed adopts the first route later.
func workspaceHomeTarget(target hub.Target) hub.Target {
	if hub.IsUnconfiguredTarget(target) {
		return hub.Target{}
	}
	return target
}

func (p *NativePage) workspaceComposerRunning() bool {
	return p.model.ActiveRunID != "" || p.selected != "" && p.detail.Session.ID == p.selected && p.detail.Session.Status == hub.Running
}

func (p *NativePage) workspaceComposerLoading() bool {
	if p.workspaces.loading || p.workspaceDeveloperEmpty() {
		return true
	}
	return p.selected != "" && (p.detail.Session.ID != p.selected || p.chat.Busy && !p.busy && !p.workspaceComposerRunning() && p.detail.Session.Status != engine.Waiting)
}

// workspaceComposerKey is the composer's text-key owner. Enter sends and
// Shift+Enter breaks the line; the platform Cmd/Ctrl+Enter still sends. Three
// guards keep Enter from sending: an input method composing (Enter picks a
// candidate there), an open completion menu (Enter picks an entry), and a
// composer that cannot send right now (the draft is kept and Enter keeps its
// old line-break meaning; a blank draft takes no stray newline).
func (p *NativePage) workspaceComposerKey(k ui.TextKey) bool {
	if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == 0 && !p.picker.open) {
		if p.picker.open || p.picker.composing {
			return true
		}
		// TextKey includes input queued before this key. Do not send the
		// previous frame's draft or clear text before the real receipt.
		draft := k.Text()
		if k.Mods == 0 && strings.TrimSpace(draft) == "" {
			return true // Enter on a blank draft neither sends nor adds a line
		}
		p.model.Draft = draft
		p.markWorkspaceDraftEdited()
		if p.workspaceRunningInput() {
			// While the Turn runs, Enter queues the message and Cmd+Enter
			// interjects it (the service queues it instead when the engine
			// cannot take it).
			p.submitRunningDraft(k.Mods == ui.Cmd)
			return true
		}
		if p.workspaceComposerSendProblem() == "" {
			p.sendWorkspaceDraft()
			return true
		}
		return k.Mods == ui.Cmd // a blocked Enter stays a line break; a blocked Cmd+Enter is taken
	}
	return p.workspacePickerKey(k)
}

// Pointer and editor shortcuts share this view-level readiness check. Durable
// admission remains in the existing product service and execution owner.
func (p *NativePage) workspaceComposerSendProblem() string {
	if p.workspaceDeveloperEmpty() {
		return "请先新建或恢复一个会话。"
	}
	if p.workspaces.loading {
		return "正在读取 Worktree 会话。"
	}
	if p.api().ComposerDrafts() != nil {
		e := p.durableDrafts.entries[p.workspaceComposerDraftScope()]
		if e != nil && e.loading {
			return "正在载入共享草稿，请稍候。"
		}
		if e != nil && e.problem != "" {
			return e.problem
		}
	}
	switch {
	case p.composer.settingsSaving:
		return "正在保存下一轮设置，完成后可发送。"
	case p.busy:
		return "正在提交或导入附件，等待真实接收回执。"
	case p.workspaceComposerRunning():
		return "等待任务完成或停止任务。"
	case p.inputBlocked():
		return "任务正在等待回应，请先处理等待中的问题或审批。"
	case p.workspaceComposerLoading():
		if problem := p.workspaceSessionModelOptionsProblem(); p.sessionModelOptions.problem != "" && problem != "" && !p.polling {
			return problem
		}
		return "正在加载当前会话，完成后可发送。"
	case p.voice.recorder != nil:
		return "请先结束录音并确认文字，再发送。"
	}
	if problem := p.workspaceAttachmentProblem(); problem != "" {
		return problem
	}
	if problem := p.workspaceTargetProblem(); problem != "" {
		return problem
	}
	if len(p.model.Draft) > view.MaxDraftBytes {
		return "消息超过 32 KiB，请缩短内容或添加文件。"
	}
	if !p.model.CanSend() {
		return "请输入消息后发送；Shift+Enter 换行。"
	}
	return ""
}

func (p *NativePage) workspaceComposerStatus() string {
	if p.modelStopping() {
		return "正在停止…"
	}
	if p.workspaceComposerRunning() {
		// Alva broker requests and an external engine's own requests both
		// pause the Turn on the person; an approval outranks a question.
		permissions, questions := p.pendingInteractionCounts()
		if permissions != 0 {
			return "等待你的确认"
		}
		if questions != 0 {
			return "等待你的回应"
		}
	}
	if p.selected != "" && p.detail.Session.ID == p.selected && p.detail.Session.Status == engine.Waiting {
		return "等待你的回应"
	}
	if p.workspaceComposerRunning() {
		return "正在工作…"
	}
	if p.composer.settingsSaving {
		return "正在保存设置…"
	}
	if p.busy {
		return "正在提交…"
	}
	if p.selected != "" && (p.detail.Session.ID != p.selected || p.chat.Busy) {
		if p.sessionModelOptions.problem != "" && !p.polling {
			return ""
		}
		return "正在加载…"
	}
	status := p.model.Status
	if p.selected != "" && p.detail.Session.ID == p.selected {
		status = view.Status(p.detail.Session.Status)
	}
	switch status {
	case view.Completed:
		return "已完成"
	case view.Cancelled:
		return "已停止，已保留部分输出"
	case view.Failed, view.Status(engine.Interrupted):
		return "执行失败"
	}
	return ""
}

// Animate only the painted dot, without polling the session or rebuilding the layout.
func (p *NativePage) buildWorkingDot(c *ui.Context, status string) {
	reduced := p.reducedMotion(c)
	color := c.Theme().Accent
	ui.Box(c.Key("activity")).Label("Composer activity").Description(status).Tooltip(status).Role(ui.RoleProgress).Size(20, 14).Shrink(0).Draw(func(paint *ui.Painter, r ui.Rect) {
		alpha := float32(1)
		if !reduced {
			phase := float64(paint.Now().UnixMilli()%1600) * 2 * math.Pi / 1600
			alpha = .66 + .34*float32(math.Cos(phase))
			paint.After(60 * time.Millisecond)
		}
		paint.Fill(ui.Rect{X: r.X + 6, Y: r.Y + 3, W: 8, H: 8}, color.Alpha(alpha), 4)
	})
}

func (p *NativePage) buildWorkspaceComposer(c *ui.Context) {
	t := c.Theme()
	running := p.workspaceComposerRunning()
	waiting := p.selected != "" && p.detail.Session.ID == p.selected && p.detail.Session.Status == engine.Waiting
	loading := p.workspaceComposerLoading()
	target := p.workspaceComposerTarget()
	composerContext := p.pane + "\x00" + p.workspace + "\x00" + p.selected + "\x00" + p.detail.Session.ActiveBranchID + "\x00" + hub.RouteKey(target)
	if p.composer.context != composerContext {
		p.composer.closePopovers()
		p.composer.context = composerContext
		if p.selected == "" && p.homePermissionScope != p.workspacePermissionScope() {
			p.resetWorkspaceHomePermission()
		}
	}
	p.flushPendingWorkspacePermission()
	ui.Column(c.Key("workspace-composer")).Label("Workspace composer region").FillWidth().Gap(8).Children(func() {
		p.buildModelSwitchContextGuard(c, false)
		p.buildWorkspaceDraftNotice(c)
		p.buildMCPApprovalNotice(c)
		p.buildSubagentBar(c)
		if !p.buildPinnedRequests(c) {
			status := p.workspaceComposerStatus()
			if status != "" && status != "已完成" && status != "正在工作…" {
				pl := theme.Of(c)
				row := ui.Row(c.Key("status")).Label("Composer status").FillWidth().AlignItems(ui.Center).Gap(8)
				if waiting || len(p.approvals) != 0 {
					row.Padding(8, 12).Radius(theme.RadiusCtrl).Background(theme.UI(pl.WarningBg))
				}
				row.Children(func() {
					icon := "loader-circle"
					iconColor := t.TextMuted
					textColor := t.TextMuted
					switch {
					case waiting || len(p.approvals) != 0:
						icon = "shield-check"
						iconColor = theme.UI(pl.Warning)
						textColor = t.Text
					case status == "已停止，已保留部分输出":
						icon = "square"
					case status == "执行失败":
						icon = "triangle-alert"
						iconColor = t.Danger
					}
					if icon == "loader-circle" {
						p.workspaceLoadingIcon(c.Key("activity"), 16, t.TextMuted)
					} else {
						ui.Icon(c, workspaceIcon(icon)).Size(16, 16).TextColor(iconColor).Shrink(0)
					}
					ui.Text(c, status).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(textColor).Grow(1).MinWidth(0)
					if waiting {
						kit.Button(c, "审阅等待事项", kit.ButtonProps{Key: "review-wait", Kind: kit.Primary,
							Disabled: p.paneBusy, OnClick: p.openWaits}).Label("Review waiting task")
					}
				})
			}
		}
		// Wrap the queue deck and Composer card together with Gap(0) so queued
		// messages tuck directly underneath the Composer's top rounded border.
		ui.Column(c.Key("composer-dock")).FillWidth().Gap(0).Children(func() {
			p.buildWorkspaceQueue(c)
			p.buildWorkspaceComposerCard(c, running, waiting, loading, target)
		})
	})
}

func (p *NativePage) buildWorkspaceComposerCard(c *ui.Context, running, waiting, loading bool, target hub.Target) {
	editor := ui.Column(c.Key("editor")).Label("Task composer").FillWidth().Padding(12, 14, 10, 14).Gap(6)
	if p.selected == "" {
		editor.Padding(18, 12, 8, 12).Gap(16)
	}
	dropOver := p.buildWorkspaceComposerDrop(editor)
	editor.Children(func() {
		p.buildWorkspaceAttachments(c)
		minLines := 2
		placeholder := "描述目标，或用 @ 引用文件…"
		if p.selected != "" {
			minLines = 1
			placeholder = "补充问题或下一步…"
		}
		if running {
			placeholder = "补充消息…"
		}
		messageEditor := ui.TextAreaBase(c.Key("workspace-message"), &p.model.Draft).Label("Message").
			Placeholder(placeholder).FillWidth().MinWidth(0).FontSize(15).LineHeight(workspaceFontSubtitle*workspaceReadingLineHeight/15).
			Lines(minLines, 5).Padding(2, 6, 6, 6).Border(0, ui.Transparent).FocusRing(false).Bind(&p.composer.editor).
			Disabled(waiting || loading).OnChange(p.markWorkspaceDraftEdited)
		kit.StyleComposer(c, editor, messageEditor, dropOver)
		if p.workspaceRunningInput() {
			hint := "Enter 排队。"
			if p.thread.caps.Interject {
				hint = "Enter 排队，⌘Enter 插话。"
			}
			messageEditor.Tooltip(hint)
		}
		p.buildWorkspacePicker(c, messageEditor, editor)
		ui.Row(c.Key("controls")).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
			add := workspaceComposerIconButton(c.Key("add"), "plus", "Add attachments", "", workspaceComposerControlHeight).
				Radius(theme.RadiusCtrl).Disabled(p.busy || running || waiting || loading).Expanded(p.composer.addOpen).
				OnClick(func() {
					p.closeWorkspacePicker()
					p.composer.addOpen = !p.composer.addOpen
					p.composer.permissionOpen = false
					p.composer.targetOpen = false
					p.composer.folderOpen = false
					p.composer.contextOpen = false
				})
			if !p.composer.addOpen {
				kit.RichTooltip(c, add, kit.RichTooltipProps{
					Title:    "添加文件与上下文",
					Subtitle: "附加本地文件、图片或代码片段",
				})
			}
			p.buildWorkspaceAttachmentMenu(c, add)
			if p.selected == "" && (p.workspace != "" || p.window != nil || p.workspaces.scope.RepositoryID != "" || len(p.navigation.page.Items) > 0 || len(p.workspaces.repositories) > 0) {
				p.buildWelcomeFolderInline(c, false)
			}
			policy, policyDescription := p.workspacePermissionDescription(target.EngineID)
			policyIcon := "shield-check"
			if target.EngineID == "alva" {
				switch p.workspacePermissionPolicy() {
				case hub.PermissionAuto:
					policyIcon = "sparkles"
				case hub.PermissionFull:
					policyIcon = "triangle-alert"
				}
			}
			if p.workspacePlanEnabled() {
				policy, policyDescription = "只读计划", p.workspacePlanDescription()
				policyIcon = "list"
			}
			permission := workspaceComposerChip(c.Key("permission"), policyIcon, policy, "Permission policy", target.EngineID == "alva").
				Expanded(p.composer.permissionOpen).OnClick(func() {
				p.closeWorkspacePicker()
				p.composer.permissionOpen = !p.composer.permissionOpen
				p.composer.confirmFull = false
				p.composer.addOpen, p.composer.targetOpen, p.composer.folderOpen, p.composer.contextOpen = false, false, false, false
			})
			if !p.composer.permissionOpen {
				kit.RichTooltip(c, permission, kit.RichTooltipProps{
					Title:       policy,
					Subtitle:    policyDescription,
					Description: policyDescription,
				})
			}
			p.buildWorkspacePermissionMenu(c, permission, target)
			trChannelKey := translateChannelKeyForTarget(target)
			trChannelLabel := translateChannelLabel(trChannelKey)
			trPol := p.translateChannelPolicy(trChannelKey)
			trActive := trPol.Any()
			chipIcon, chipText := "globe", "通道辅助"
			switch {
			case trPol.Translate && trPol.PromptEnhance:
				chipIcon, chipText = "sparkles", "中⇄En+润"
			case trPol.Translate:
				chipIcon, chipText = "globe", "中⇄En"
			case trPol.PromptEnhance:
				chipIcon, chipText = "sparkles", "提示词增强"
			}
			translateChip := workspaceComposerChipBase(c.Key("translate-toggle"), "Toggle channel assist").
				Expanded(p.translate.popoverOpen).Disabled(p.busy || loading).OnClick(func() {
				p.closeWorkspacePicker()
				p.translate.popoverOpen = !p.translate.popoverOpen
				p.composer.addOpen, p.composer.permissionOpen, p.composer.targetOpen, p.composer.folderOpen, p.composer.contextOpen = false, false, false, false, false
			}).Children(func() {
				glyphColor := c.Theme().TextMuted
				if trActive {
					glyphColor = c.Theme().Accent
				}
				ui.Icon(c, workspaceIcon(chipIcon)).Size(workspaceComposerGlyphSize, workspaceComposerGlyphSize).Shrink(0).TextColor(glyphColor)
				lbl := composerOptionText(c, chipText)
				if trActive {
					lbl.TextColor(c.Theme().Accent)
				}
			})
			if trActive {
				translateChip.Background(workspacePalette(c).selection)
			}
			if !p.translate.popoverOpen {
				trTitle, trSub := trChannelLabel+" · 通道辅助（已关闭）", "默认关闭；点击按当前 Agent 通道独立开启互译或提示词增强"
				if trActive {
					trTitle = trChannelLabel + " · " + chipText + "（已持久开启）"
					if !p.translateBackendConfigured() {
						trSub = "未配置辅助模型；请点击前往「通道辅助」设置"
					} else {
						trSub = "仅对当前 Agent 通道永久生效，使用有界近期上下文控制费用"
					}
				}
				kit.RichTooltip(c, translateChip, kit.RichTooltipProps{Title: trTitle, Subtitle: trSub})
			}
			workspaceComposerPopover(c, translateChip, &p.translate.popoverOpen, 256, func() {
				ui.Column(c.Key("tr-pop-body")).FillWidth().Padding(6, 8).Gap(8).Children(func() {
					kit.Text(c, trChannelLabel, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true})
					trOn := trPol.Translate
					ui.Row(c.Key("tr-pop-trans")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						kit.Text(c, "中⇄英自动互译", kit.TextProps{SingleLine: true}).Grow(1)
						kit.Switch(c, &trOn, "Toggle auto ZH-EN translation", kit.SwitchProps{Key: "pop-sw-translate"}).OnChange(func() {
							p.setTranslateEnabledForKey(trChannelKey, trOn)
						})
					})
					enhOn := trPol.PromptEnhance
					ui.Row(c.Key("tr-pop-enh")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						kit.Text(c, "提示词增强", kit.TextProps{SingleLine: true}).Grow(1)
						kit.Switch(c, &enhOn, "Toggle prompt enhance", kit.SwitchProps{Key: "pop-sw-enhance"}).OnChange(func() {
							p.setPromptEnhanceEnabledForKey(trChannelKey, enhOn)
						})
					})
					ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border)
					workspaceComposerMenuItem(c.Key("tr-pop-settings"), "配置模型与上下文预算…").OnClick(func() {
						p.translate.popoverOpen = false
						p.openTranslateAddonSettings()
					}).Children(func() {
						ui.Icon(c, workspaceIcon("settings")).Size(workspaceIconSize, workspaceIconSize).Shrink(0).TextColor(c.Theme().TextMuted)
						ui.Text(c, "配置模型与上下文预算…").FontSize(workspaceFontBody).SingleLine()
					})
				})
			})
			ui.Box(c).Grow(1).MinWidth(0)
			p.buildWorkspaceComposerModel(c, target, loading)
			p.buildWorkspaceContextMeter(c)
			if running {
				if p.workspaceRunningInput() && strings.TrimSpace(p.model.Draft) != "" {
					queueHint := "加入排队，当前轮次结束后发送"
					if p.thread.caps.Interject {
						queueHint = "加入排队（⌘Enter 插话）"
					}
					p.workspaceComposerAction(c.Key("queue-send"), "arrow-up", composerQueue, queueHint, p.busy, false, func() {
						p.submitRunningDraft(false)
					})
				}
				hint := "停止任务；等待执行进程和回调清理完成。"
				if p.stopRetry[p.selected] {
					hint = "停止请求失败，可重试；执行仍在收尾。"
				} else if p.modelStopping() {
					hint = "正在停止，等待执行进程和回调清理完成。"
				} else if p.busy {
					hint = "正在提交，等待真实接收回执后可停止。"
				}
				id := p.selected
				executionID, _ := p.api().Turns().Active(id)
				p.workspaceComposerAction(c.Key("stop-"+id+"-"+executionID), "square", composerStop, hint, executionID == "" || p.busy || p.modelStopping() && !p.stopRetry[id], p.modelStopping() && !p.stopRetry[id], func() { p.stopExecution(id, executionID) })
			} else {
				hint, enabled := p.workspaceComposerSendProblem(), false
				if hint == "" {
					hint, enabled = "发送消息；Enter 发送，Shift+Enter 换行。", true
				}
				p.workspaceComposerAction(c.Key("send"), "arrow-up", composerSend, hint, !enabled, p.busy, p.sendWorkspaceDraft)
			}
		})
	})
}

func (p *NativePage) buildWorkspaceComposerModel(c *ui.Context, target hub.Target, loading bool) {
	if problem := p.workspaceSessionModelOptionsProblem(); p.sessionModelOptions.problem != "" && problem != "" {
		workspaceComposerIconButton(c.Key("retry-session-options"), "refresh-cw", "Retry session model options", "重新加载会话参数\n"+problem, workspaceIconControlSize).
			TextColor(c.Theme().Danger).Disabled(p.polling || p.busy).OnClick(p.loadTail)
	}
	if p.api().Connections() != nil && len(p.api().AvailableTargets()) == 0 {
		if hub.IsUnconfiguredTarget(target) {
			workspaceControlIconButton(c, "add-first-connection", "添加模型连接", "plus", "primary", p.busy || loading).Label("Add model connection").
				Tooltip("添加模型连接").OnClick(p.openFirstConnection)
			return
		}
		workspaceComposerIconButton(c.Key("add-first-connection"), "plus", "Add model connection", "添加模型连接", workspaceIconControlSize).
			Disabled(p.busy || loading).OnClick(p.openFirstConnection)
	}
	targetLabel, targetSource, fullSource := p.workspaceComposerTargetCopy(target)
	if _, unavailable := p.workspaceHomeDefaultUnavailable(); unavailable {
		targetLabel += "（不可用）"
	}
	effortTag := ""
	if target.ModelID != "" && !hub.IsDemoTarget(target) && !hub.IsUnconfiguredTarget(target) {
		effortTag = composerReasoningEffortTag(p.workspaceTargetOptions(target).Generation.ReasoningEffort)
	}
	leading := "cpu"
	if target.EngineID != "" && target.EngineID != "alva" {
		leading = workspaceBrandIconName(hub.LocalEngineBrand(target.EngineID), "terminal")
	}
	model := workspaceComposerTargetChip(c.Key("target"), leading, targetLabel, targetSource, effortTag).
		Disabled(p.busy || loading).
		Expanded(p.composer.targetOpen).OnClick(func() {
		p.closeWorkspacePicker()
		p.composer.handoff = false
		p.composer.targetOpen = !p.composer.targetOpen
		p.composer.addOpen, p.composer.permissionOpen, p.composer.folderOpen, p.composer.contextOpen = false, false, false, false
		if p.composer.targetOpen {
			p.composer.targetActive = ""
			p.composer.modelPicker.searchFocus.RequestFocus(c)
		}
	})
	model.Value(strings.TrimSpace(targetLabel + " " + fullSource))
	if !p.composer.targetOpen {
		var contextMeta *kit.TooltipMeta
		if meter := p.workspaceContextMeter(); meter.usage != nil && !meter.showChip() {
			used := formatTokens(meter.usage.UsedTokens())
			val := used
			if meter.usage.WindowTokens > 0 {
				val = fmt.Sprintf("%d%% (%s / %s)", uint64(meter.ratio()*100+0.5), used, formatTokens(meter.usage.WindowTokens))
			}
			contextMeta = &kit.TooltipMeta{Label: "上下文", Value: val}
		}
		if target.ModelID == "" || hub.IsDemoTarget(target) || hub.IsUnconfiguredTarget(target) {
			var meta []kit.TooltipMeta
			if contextMeta != nil {
				meta = append(meta, *contextMeta)
			}
			kit.RichTooltip(c, model, kit.RichTooltipProps{
				Title:    targetLabel,
				Subtitle: "点击切换模型与执行器",
				Meta:     meta,
			})
		} else {
			subtitle := ""
			if target.ModelID != "engine-default" && !strings.EqualFold(target.ModelID, targetLabel) {
				subtitle = target.ModelID
			}
			var meta []kit.TooltipMeta
			if fullSource != "" {
				meta = append(meta, kit.TooltipMeta{Label: "来源", Value: fullSource})
			} else if targetSource != "" {
				meta = append(meta, kit.TooltipMeta{Label: "来源", Value: targetSource})
			}
			if target.EngineID != "" {
				meta = append(meta, kit.TooltipMeta{Label: "执行器", Value: hub.LocalEngineShortName(target.EngineID)})
			}
			if product.IsConnectionTarget(target) && target.ProviderID != "" {
				meta = append(meta, kit.TooltipMeta{Label: "协议", Value: connectionProtocolLabel(target.ProviderID)})
			}
			if contextMeta != nil {
				meta = append(meta, *contextMeta)
			}
			kit.RichTooltip(c, model, kit.RichTooltipProps{
				Title:    targetLabel,
				Badge:    effortTag,
				Subtitle: subtitle,
				Meta:     meta,
			})
		}
	}
	if !p.composer.handoff {
		p.buildWorkspaceTargetMenu(c, model, target)
	}
}

type composerAction string

const (
	composerSend  composerAction = "Send"
	composerStop  composerAction = "Stop"
	composerQueue composerAction = "Queue message"
)

func composerActionRichTooltip(kind composerAction, hint string, disabled bool) kit.RichTooltipProps {
	props := kit.RichTooltipProps{Subtitle: hint, Description: hint}
	switch kind {
	case composerSend:
		if disabled {
			props.Title = "暂不可发送"
		} else {
			props.Title = "发送消息"
			props.Shortcut = "↩"
		}
	case composerStop:
		props.Title = "停止任务"
		props.Shortcut = "Esc"
	case composerQueue:
		props.Title = "加入排队"
		props.Shortcut = "⌘↩"
	default:
		props.Title = string(kind)
	}
	return props
}

const (
	workspaceComposerControlHeight float32 = 26
	workspaceComposerActionSize    float32 = 28
	workspaceComposerGlyphSize     float32 = theme.IconSize
)

// Disabled native controls do not receive tooltips. Their fixed-size parent
// exposes the reason to pointer and keyboard users while the action stays disabled.
func (p *NativePage) workspaceComposerAction(c *ui.Context, icon string, kind composerAction, hint string, disabled, loading bool, action func()) {
	label := string(kind)
	tip := composerActionRichTooltip(kind, hint, disabled && !loading)
	slotCtx := c
	if disabled && !loading {
		slotCtx = c.Key(hint)
	}
	actionSize := workspaceComposerActionSize
	if kind == composerQueue {
		actionSize = workspaceComposerControlHeight
	}
	slot := ui.Box(slotCtx).Size(actionSize, actionSize)
	if disabled && !loading {
		slot.Label(label + " unavailable").Focusable()
		kit.RichTooltip(slotCtx, slot, tip)
	}
	slot.Children(func() {
		t := c.Theme()
		palette := theme.Of(c)
		fill, foreground := t.Text, t.Surface
		switch {
		case kind == composerQueue:
			fill, foreground = theme.UI(palette.Hover), t.TextMuted
		case kind == composerSend && !loading:
			fill, foreground = theme.UI(palette.Brand), theme.UI(palette.OnBrand)
			if disabled {
				fill, foreground = theme.UI(palette.Hover), t.TextMuted
			}
		}
		var button ui.Element
		if kind == composerStop && !loading {
			button = ui.ButtonBase(c.Key("control")).Label(label).Size(actionSize, actionSize).Padding(0).Radius(actionSize / 2).
				AlignItems(ui.Center).Justify(ui.Center).Background(fill).TextColor(foreground).
				Disabled(disabled).OnClick(func() {
				if !disabled {
					action()
				}
			})
			button.Children(func() {
				ui.Box(c.Key("stop-glyph")).Size(9, 9).Radius(2).Background(foreground)
			})
		} else {
			button = workspaceComposerIconButtonState(c.Key("control"), icon, label, "", actionSize, loading, foreground, p.reducedMotion(c)).
				Radius(actionSize / 2).Background(fill).TextColor(foreground).Disabled(disabled && !loading).OnClick(func() {
				if !disabled {
					action()
				}
			})
		}
		if disabled && !loading {
			button.Description(hint)
		} else {
			kit.RichTooltip(c, button, tip)
		}
	})
}

func workspaceComposerIconButton(c *ui.Context, icon, label, hint string, size float32) ui.Element {
	return workspaceComposerIconButtonState(c, icon, label, hint, size, false, c.Theme().TextMuted, c.Preferences().ReduceMotion)
}

func workspaceComposerIconButtonState(c *ui.Context, icon, label, hint string, size float32, loading bool, activityColor ui.Color, reduced bool) ui.Element {
	b := kit.ComposerControl(c, label).Size(size, size).Padding(0)
	if hint != "" {
		kit.Tooltip(c, b, hint)
	}
	b.Children(func() {
		if loading {
			workspaceLoadingIconMotion(c.Key("activity"), workspaceComposerGlyphSize, activityColor, reduced)
		} else {
			ui.Icon(c, workspaceIcon(icon)).Size(workspaceComposerGlyphSize, workspaceComposerGlyphSize)
		}
	})
	return b
}

func workspaceComposerChipBase(c *ui.Context, label string) ui.Element {
	return kit.ComposerControl(c, label).Height(workspaceComposerControlHeight).Padding(0, 5).Gap(5)
}

func composerOptionText(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(workspaceFontBody).FontWeight(theme.FontWeightRegular).
		LineHeight(theme.LineNormal).
		SingleLine().MinWidth(0).Shrink(1)
}

func workspaceComposerChip(c *ui.Context, icon, text, label string, selectable bool) ui.Element {
	return workspaceComposerChipBase(c, label).Children(func() {
		ui.Icon(c, workspaceIcon(icon)).Size(workspaceComposerGlyphSize, workspaceComposerGlyphSize).Shrink(0)
		composerOptionText(c, text)
		if selectable {
			ui.Icon(c, workspaceIcon("chevron-down")).Size(11, 11).Shrink(0)
		}
	})
}

func workspaceComposerTargetChip(c *ui.Context, icon, name, source, effort string) ui.Element {
	nameMaxW := float32(236)
	if source != "" {
		nameMaxW = 164
	}
	return workspaceComposerChipBase(c, "Agent and model").MinWidth(0).Shrink(1).Children(func() {
		if icon != "cpu" {
			ui.Icon(c, workspaceIcon(icon)).Size(workspaceComposerGlyphSize, workspaceComposerGlyphSize).Shrink(0)
		}
		composerOptionText(c, name).TextColor(c.Theme().Text.Mix(c.Theme().TextMuted, .25)).TruncateMiddle().MaxWidth(nameMaxW)
		if effort != "" {
			ui.Text(c, effort).FontSize(12).LineHeight(theme.LineNormal).TextColor(c.Theme().TextMuted).Shrink(0)
		}
		if source != "" {
			ui.Text(c, "·").FontSize(workspaceFontCaption).Shrink(0)
			ui.Text(c, source).FontSize(12).LineHeight(theme.LineNormal).SingleLine().TruncateMiddle().MinWidth(0).MaxWidth(104).Shrink(1)
		}
		ui.Icon(c, workspaceIcon("chevron-down")).Size(11, 11).Shrink(0)
	})
}

func workspaceComposerPopover(c *ui.Context, anchor ui.Element, open *bool, width float32, content func()) {
	_, height := c.Size()
	bounds := anchor.Bounds()
	available := max(0, max(bounds.Y, height-bounds.Y-bounds.H)-10)
	kit.Popover(c, anchor, open, kit.PopoverProps{Label: "Composer menu", Width: width, Configure: func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorTopLeft, ui.AnchorBottomLeft).MaxWidthPercent(95).MaxHeight(available).Margin(0, 0, 6, 0)
	}}, func() {
		ui.Scroll(c).Label("Composer menu contents").Column().FocusGroup(ui.Vertical).FillWidth().Gap(0).MaxHeight(max(0, available-2*theme.Space2)).Children(content)
	})
}

// Single-line MenuItem and SelectOption use the normal 28px row and
// symmetric vertical padding. Highlighting the row keeps the layout fixed.
func workspaceComposerMenuItem(c *ui.Context, label string) ui.Element {
	item := ui.ButtonBase(c).Label(label).FillWidth().MinHeight(workspaceNavigationRowHeight).Padding(4, 8).Gap(8).Radius(8).
		AlignItems(ui.Center).Justify(ui.Start).TextColor(c.Theme().Text).
		FontSize(workspaceFontBody).FontWeight(400).LineHeight(1.5).FocusRing(false)
	if item.Pressed() {
		item.Background(workspacePalette(c).hover)
	} else if item.Hovered() || item.FocusVisible() {
		item.Background(workspacePalette(c).subtle)
	}
	if item.FocusVisible() && c.Preferences().HighContrast {
		item.FocusRing(true)
	}
	return item
}

func (p *NativePage) buildWorkspaceAttachmentMenu(c *ui.Context, anchor ui.Element) {
	workspaceComposerPopover(c, anchor, &p.composer.addOpen, 240, func() {
		target := p.workspaceComposerTarget()
		enabled := p.window != nil && !p.busy && !p.inputBlocked()
		item := workspaceComposerMenuItem(c, "Attach file").Disabled(!enabled).
			OnClick(func() { p.composer.addOpen = false; p.chooseWorkspaceFiles() })
		if !enabled {
			item.TextColor(c.Theme().TextMuted)
		}
		item.Children(func() {
			ui.Icon(c, workspaceIcon("paperclip")).Size(workspaceIconSize, workspaceIconSize).Shrink(0).TextColor(c.Theme().TextMuted)
			ui.Text(c, "文件、图片或视频…").FontSize(workspaceFontBody).LineHeight(1.5).SingleLine().Grow(1).MinWidth(0)
		})
		for _, entry := range []struct{ kind, icon, label string }{
			{"references", "folder", "文件或路径…"},
			{"commands", "code-xml", "命令与 Skills…"},
		} {
			disabled := p.busy || p.inputBlocked()
			button := workspaceComposerMenuItem(c.Key(entry.kind), entry.label).Disabled(disabled).OnClick(func() {
				p.composer.addOpen = false
				p.openWorkspacePicker(entry.kind)
			})
			if disabled {
				button.TextColor(c.Theme().TextMuted)
			}
			button.Children(func() {
				ui.Icon(c, workspaceIcon(entry.icon)).Size(workspaceIconSize, workspaceIconSize).Shrink(0).TextColor(c.Theme().TextMuted)
				ui.Text(c, entry.label).FontSize(workspaceFontBody).LineHeight(1.5).SingleLine().Grow(1).MinWidth(0)
			})
		}
		if target.EngineID != "alva" {
			return
		}
		p.buildWorkspacePlanMenuItem(c)
		if p.api().Goals() == nil {
			return
		}
		disabled := p.busy || p.inputBlocked()
		goal := workspaceComposerMenuItem(c.Key("new-goal"), "New Goal").Disabled(disabled).
			Tooltip("目标引用由 Alva Agent 使用").OnClick(func() { p.composer.addOpen = false; p.openWorkspaceGoal() })
		if disabled {
			goal.TextColor(c.Theme().TextMuted)
		}
		goal.Children(func() {
			ui.Icon(c, workspaceIcon("target")).Size(workspaceIconSize, workspaceIconSize).Shrink(0).TextColor(c.Theme().TextMuted)
			ui.Text(c, "新建或选择目标").FontSize(workspaceFontBody).LineHeight(1.5).SingleLine().Grow(1).MinWidth(0)
		})
	})
}

func workspacePermissionPolicy(engineID string) (string, string) {
	switch engineID {
	case "alva":
		return "每次询问", "读取无需确认；写入、命令、网络及未知效果逐次询问。选择仅影响下一轮，不会立即执行。"
	default:
		return "引擎权限", "权限由此引擎的实际配置决定。当前界面不提供权限切换。"
	}
}

// workspaceEnginePermission describes a non-native engine's approval behaviour
// from its declared capability, never from its name: an engine whose runtime
// forwards permission requests asks through the approval card; any other runs
// under its own fixed limits and never asks.
func (p *NativePage) workspaceEnginePermission(engineID string) (string, string) {
	if p.api().Operations != nil && p.api().Turns() != nil {
		if description, ok := p.api().Turns().Engine(engineID); ok {
			if description.Execution.PermissionCallback {
				return "逐次审批", "引擎请求写入、执行命令或访问网络时，你可以在审批卡上逐次决定。"
			}
			return "此引擎不会询问", "权限由引擎控制，Alva 无法在执行前拦截或询问。"
		}
	}
	return workspacePermissionPolicy(engineID)
}

func (p *NativePage) buildWorkspacePermissionMenu(c *ui.Context, anchor ui.Element, target hub.Target) {
	if target.EngineID == "alva" {
		p.buildNativePermissionMenu(c, anchor)
		return
	}
	workspaceComposerPopover(c, anchor, &p.composer.permissionOpen, 272, func() {
		label, description := p.workspaceEnginePermission(target.EngineID)
		ui.Column(c).Label("Current permission policy").Description(description).FillWidth().Gap(4).Padding(6, 8).Children(func() {
			ui.Text(c, hub.LocalEngineShortName(target.EngineID)+" · "+label).FontSize(workspaceFontBody).FontWeight(550).Wrap()
			ui.Text(c, description).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(navigationSecondary(c)).FillWidth().Wrap()
		})
	})
}
