//go:build desktop

package hubdesktop

import (
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
)

func (p *NativePage) startWorkspaceTask() {
	if p.busy {
		return
	}
	if !conversationMode(p.activeMode().ID) {
		p.switchWorkspaceMode(p.modes.chatID)
	}
	p.showConversation()
	p.selectSession("")
	p.detail = hub.Detail{}
	p.chat.Busy = false
	p.model.ActiveRunID = ""
	p.model.Status = view.Idle
	p.model.Notice = ""
	p.composer.addOpen, p.composer.permissionOpen, p.composer.targetOpen = false, false, false
	p.composer.editor.Focus()
}

func (p *NativePage) startWorkspaceTaskInProject(path string) {
	if p.busy || path == "" {
		return
	}
	if p.activeMode().UI.Sidebar != hub.ModeSidebarWorktree {
		p.switchWorkspaceMode(hub.ModeIDCoding)
		if p.activeMode().ID != hub.ModeIDCoding {
			return
		}
	}
	p.startWorkspaceTask()
	if p.selected == "" {
		p.workspace = path
		p.showDeckChat()
		p.problem = ""
	}
}

func (p *NativePage) sendWorkspaceDraft() {
	if !p.allowWorkspaceModeSend(p.selected) {
		return
	}
	if p.selected == "" && p.api().ComposerDrafts() != nil {
		if p.busy || !p.model.CanSend() || p.workspaceAttachmentProblem() != "" || p.workspaceTargetProblem() != "" {
			return
		}
		target, text := p.workspaceComposerTarget(), p.model.Draft
		files := p.captureWorkspaceComposerFiles()
		p.prepareWorkspaceDraftSubmission(func(draft workspaceDraftSubmission) {
			// Saving is asynchronous. Never include later keystrokes or
			// silently submit through a route chosen after Enter.
			current := p.workspaceComposerTarget()
			if p.workspaceComposerDraftScope() != draft.scope || p.workspaceDraftEntry(draft.scope).version != draft.version ||
				p.model.Draft != text || !slices.Equal(files, p.captureWorkspaceComposerFiles()) || hub.RouteKey(current) != hub.RouteKey(target) || current.ProviderID != target.ProviderID {
				p.problem = "草稿或模型已更改，请确认后重新发送。"
				return
			}
			p.sendWorkspaceDraftReady(draft)
		})
		return
	}
	p.sendWorkspaceDraftReady(workspaceDraftSubmission{})
}

func (p *NativePage) sendWorkspaceDraftReady(firstDraft workspaceDraftSubmission) {
	if p.workspaceDeveloperEmpty() || p.workspaces.loading {
		return
	}
	if p.voice.recorder != nil {
		p.voice.problem = "请先结束录音并确认文字，再发送。"
		return
	}
	if problem := p.workspaceTargetProblem(); problem != "" {
		p.problem = problem
		return
	}
	if problem := p.workspaceAttachmentProblem(); problem != "" {
		p.problem = problem
		return
	}
	if p.selected != "" {
		if p.retryWorkspaceConversationOptions() {
			return
		}
		if p.workspacePendingFiles() {
			p.sendWorkspacePendingFiles()
			return
		}
		p.send()
		return
	}
	if p.busy || !p.model.CanSend() {
		return
	}
	prompt, err := p.model.Prompt()
	if err != nil {
		p.problem = err.Error()
		return
	}
	target := p.workspaceComposerTarget()
	title := product.SessionTitle("", prompt)
	selections := p.captureWorkspaceSelections()
	references := p.captureWorkspaceReferences()
	homePlan := p.workspacePlanEnabled()
	// Without an explicit home choice the new session takes the application
	// default inside its own creation transaction.
	homePolicy, homeExplicit := p.workspaceHomePermission()
	workspace := p.workspace
	files := append([]workspaceSelectedFile(nil), p.workspaceFiles[""]...)
	selectedFiles := p.captureWorkspaceComposerFiles()
	var capturedDraft hub.ComposerDraft
	if firstDraft.valid {
		capturedDraft = hub.CloneComposerDraft(p.workspaceDraftEntry(firstDraft.scope).committed)
	}
	tabScope, tabID, tabRevision := p.workspaces.scope, p.workspaces.tabID, p.workspaces.tabs.Revision
	sourceHome := p.workspaceComposerDraftScope()
	binding := p.captureWorkspaceMode()
	if tabID != "" && (!firstDraft.valid || p.api().ConversationTabs() == nil) {
		p.problem = "Worktree 会话需要耐久草稿与首发绑定服务。"
		return
	}
	finishReferences := p.referenceOwner.begin()
	if finishReferences == nil {
		return
	}
	p.busy, p.chat.Busy = true, true
	go func() {
		// Home preparations are cold-read again before the first durable Create.
		// In particular, a project change must not leave a session that can never
		// accept its Goal, and an external route cannot accept a Plan intent.
		err := validateWorkspaceHomeSelections(p.ctx, p.api(), workspace, target, selections)
		var session hub.Session
		var boundDraft hub.ComposerDraft
		var tabAdmission hub.ConversationTabAdmission
		if err == nil {
			if tabID != "" {
				tabAdmission, err = p.api().ConversationTabs().CreateFirstSession(p.ctx, capturedDraft, title, tabScope, tabID, tabRevision)
				session, boundDraft = tabAdmission.Session, tabAdmission.Draft
			} else if firstDraft.valid {
				session, boundDraft, err = p.api().CreateComposerSession(p.ctx, capturedDraft, title, workspace)
			} else {
				session, err = p.api().Create(p.ctx, title, workspace)
			}
		}
		var bindErr error
		if err == nil {
			bindErr = binding.bind(session.ID)
			err = bindErr
		}
		if err == nil && tabID == "" && hub.RouteKey(target) != hub.RouteKey(p.api().DefaultTarget()) {
			_, err = p.api().SwitchTarget(p.ctx, session.ID, target, "Explicit new-task model selection")
		}
		// A tier choice ends Plan, so it is saved first; Plan keeps the tier.
		if err == nil && homeExplicit {
			err = p.api().SetPermissionPolicy(p.ctx, session.ID, homePolicy, homePolicy == hub.PermissionFull)
		}
		if err == nil && homePlan {
			err = p.api().SetPlanMode(p.ctx, session.ID, true)
		}
		var imported []product.DraftReferenceSelection
		if err == nil {
			imported, err = p.importWorkspaceFiles(session.ID, files)
		}
		finishReferences()
		p.dispatch(func() {
			p.busy, p.chat.Busy = false, false
			if session.ID != "" {
				if bindErr != nil {
					p.recordFailedModeBinding(session.ID, binding)
				}
				if tabID != "" {
					p.workspaces.tabs = tabAdmission.Tabs
				}
				if firstDraft.valid {
					p.bindWorkspaceCreatedDraft(session.ID, boundDraft, imported)
				}
				p.retainWorkspaceReferences(session.ID, imported)
				p.bindWorkspaceVoiceHome(session.ID)
				// Create is durable even if the subsequent explicit route fails.
				// A new edit made while Create/import was in flight belongs to
				// this session too; never replace it with the captured prompt.
				currentDraft := p.model.Draft
				p.drafts[session.ID] = currentDraft
				// selectSession flushes the source home scope. Keep its selected
				// files/commands intact until that flush captures the same version;
				// moving them first would look like a new home edit and prevent
				// the durable PendingSessionID from being cleared after the copy.
				p.selectSession(session.ID)
				if p.composerSelections == nil {
					p.composerSelections = make(map[string][]product.ComposerPreparation)
				}
				p.composerSelections[session.ID] = p.composerSelections[""]
				delete(p.composerSelections, "")
				if p.composerFiles == nil {
					p.composerFiles = make(map[string][]product.ComposerFileSelection)
				}
				p.composerFiles[session.ID] = p.composerFiles[""]
				// The new session inherits this preview. Admission checks
				// the frozen recipients against its effective settings.
				if preview := p.mediaPreview; preview != nil && preview.session == "" && !preview.loading {
					preview.session = session.ID
				}
				delete(p.composerFiles, "")
				if len(files) != 0 {
					p.workspaceFiles[session.ID] = files[len(imported):]
					delete(p.workspaceFiles, "")
				}
				delete(p.permissionPolicies, "")
				p.homePermissionScope = ""
				delete(p.drafts, "")
				delete(p.workspaces.homes, sourceHome)
				p.refreshWorkspaceNavigation()
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			if firstDraft.valid {
				scope := hub.ComposerDraftScope{Kind: "session", ID: session.ID}
				entry := p.workspaceDraftEntry(scope)
				if entry.conflict {
					p.problem = entry.problem
					return
				}
				p.busy, p.chat.Busy = true, true
				copyVersion := entry.version
				p.queueWorkspaceDraftSave(scope, entry.local, copyVersion, func(saved hub.ComposerDraft, saveErr error) {
					if saveErr != nil {
						p.busy, p.chat.Busy = false, false
						p.problem = "会话已创建，未发送输入已保留：" + saveErr.Error()
						return
					}
					token := workspaceDraftSubmission{valid: true, scope: scope, version: firstDraft.version}
					if firstDraft.version == copyVersion {
						token.revision = saved.Revision
						token.homeRevision = p.workspaceLinkedHomeRevision(session.ID, saved)
						token.homeScope = p.workspaceLinkedHomeScope(session.ID)
					}
					p.completeWorkspaceDraftTransfer(saved, copyVersion, func(moveErr error) {
						if moveErr != nil {
							p.busy, p.chat.Busy = false, false
							p.problem = "会话草稿已保存，首页迁移尚未完成；未自动发送：" + moveErr.Error()
							return
						}
						p.scheduleWorkspaceFirstSend(session.ID, prompt, selections, append(references, imported...), selectedFiles, token)
					})
				})
				return
			}
			// Initial Detail must commit to the UI before admission; an older
			// load must never replace the just-admitted Running observation.
			p.pendingFirstSend = session.ID
			p.pendingFirstPrompt = prompt
			p.pendingFirstSelections = selections
			p.pendingFirstReferences = append(references, imported...)
			p.pendingFirstFiles = selectedFiles
		})
	}()
}

func (p *NativePage) workspaceTargetOptions(target hub.Target) hub.ModelOptions {
	var options hub.ModelOptions
	if p.api().Connections() != nil {
		options = p.api().Connections().ModelPreference(target).Options
	}
	if p.selected != "" && p.workspaceSessionModelOptionsProblem() == "" {
		if override, ok := p.sessionModelOptions.value.Options(target); ok {
			options = override
		}
	}
	return options
}

func (p *NativePage) workspaceTargetProblem() string {
	if problem := p.workspaceSessionModelOptionsProblem(); problem != "" {
		return problem
	}
	target := p.workspaceComposerTarget()
	if problem := p.workspaceGoalTargetProblem(target); problem != "" {
		return problem
	}
	if p.workspaceTargetOptions(target).ValidateTarget(target) != nil {
		return "这个 Agent 不支持已保存的模型参数，请在参数设置中调整。"
	}
	if p.api().ValidateTarget(target) == nil {
		return ""
	}
	if _, unavailable := p.workspaceHomeDefaultUnavailable(); unavailable {
		// Never substitute another route for the explicit default.
		return "默认模型「" + p.workspaceRouteName(target) + "」已停用或删除，请选择其他模型，或在设置中更换默认模型。"
	}
	if hub.IsDemoTarget(target) {
		return "该会话使用的演示模型已移除，请选择一个模型。"
	}
	if hub.IsUnconfiguredTarget(target) {
		if len(p.api().AvailableTargets()) == 0 {
			return "还没有可用的模型连接，请先添加模型连接。"
		}
		return "请先选择一个模型再发送。"
	}
	if product.IsConnectionTarget(target) {
		return "模型连接已更改或停用，请重新选择模型。"
	}
	return "模型路由已更改或停用，请重新选择模型。"
}

func (p *NativePage) workspaceGoalTargetProblem(target hub.Target) string {
	if target.EngineID != "alva" && p.workspacePlanEnabled() {
		return "计划模式需要 Alva Agent。请切回 Alva，或关闭计划模式后再发送。"
	}
	for _, selection := range p.composerSelections[p.selected] {
		if target.EngineID != "alva" && selection.Intent == product.ComposerIntentPlan {
			return "计划命令需要 Alva Agent。请切回 Alva，或移除计划引用后再发送。"
		}
	}
	if target.EngineID != "alva" {
		for _, selection := range p.composerSelections[p.selected] {
			if selection.Kind == product.ComposerGoalEntry {
				return "目标引用需要 Alva Agent。请切回 Alva，或移除目标引用后再选择其他 Agent。"
			}
		}
	}
	return ""
}

func (p *NativePage) sendWorkspacePendingFiles() {
	if p.busy || p.chat.Busy || p.detail.Session.ID != p.selected || p.inputBlocked() || !p.model.CanSend() {
		return
	}
	prompt, err := p.model.Prompt()
	if err != nil {
		p.problem = err.Error()
		return
	}
	selections := p.captureWorkspaceSelections()
	references := p.captureWorkspaceReferences()
	id := p.selected
	files := append([]workspaceSelectedFile(nil), p.workspaceFiles[id]...)
	finishReferences := p.referenceOwner.begin()
	if finishReferences == nil {
		return
	}
	// An earlier observation must not overwrite the native binding established
	// by Upload. Reload the actual branch before submitting the captured prompt.
	p.generation++
	p.busy, p.chat.Busy = true, true
	go func() {
		imported, err := p.importWorkspaceFiles(id, files)
		finishReferences()
		p.dispatch(func() {
			p.retainWorkspaceReferences(id, imported)
			p.busy, p.chat.Busy = false, false
			p.workspaceFiles[id] = files[len(imported):]
			if err != nil {
				p.problem = err.Error()
			} else {
				p.pendingFirstSend, p.pendingFirstPrompt = id, prompt
				p.pendingFirstSelections = selections
				p.pendingFirstReferences = append(references, imported...)
			}
			// A partial import may have committed the branch's first native ID.
			// Keep its successful references and refresh even when a later file fails.
			p.loadTail()
		})
	}()
}
