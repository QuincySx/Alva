//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
)

func (p *NativePage) bindWorkspaceTeamPanel() workspacePanel {
	return workspacePanel{
		entries: []workspacePanelEntry{{kind: "tasks", title: "协作", icon: icon.Users, available: func() bool { return p.api().Teams() != nil }}},
		views: []workspacePanelView{
			{kind: "tasks", icon: "users-round", build: p.buildWorkspaceTeamResources, match: sameWorkspaceTeamRoot},
			{kind: "task", icon: "list"},
		},
	}
}

func sameWorkspaceTeamRoot(a, b hub.WorkspaceTab) bool {
	return b.Kind == "tasks" && a.WorkerID == "" && b.WorkerID == "" // The Team belongs to the lead task.
}

func (p *NativePage) buildWorkspaceTeamResources(c *ui.Context, tab *hub.WorkspaceTab) {
	empty := "此任务还没有协作成员。"
	if tab.WorkerID != "" {
		empty = "此成员还没有协作任务。"
	}
	p.buildWorkspaceCommittedResource(c, p.workspaceResourceSession(), tab, empty)
}

func (p *NativePage) selectedWorker() (hub.Worker, bool) {
	for _, w := range p.team.Workers {
		if w.SessionID == p.selected {
			return w, true
		}
	}
	return hub.Worker{}, false
}
func (p *NativePage) openTeam() {
	if p.api().Teams() == nil || p.selected == "" || p.paneBusy {
		return
	}
	lead := p.selected
	if _, ok := p.selectedWorker(); ok {
		lead = p.team.Team.LeadSessionID
	}
	p.setPane("team")
	p.teamLead = lead
	p.teamAdding = false
	p.teamWorker = ""
	p.taskPage = hub.WorkerTaskPage{}
	p.taskBack = nil
	p.taskCursor = 0
	p.focusWorkerQueue(workerAddress{})
	p.loadTeam()
}
func (p *NativePage) loadTeam() {
	if p.paneBusy || p.api().Teams() == nil {
		return
	}
	lead := p.teamLead
	p.paneBusy = true
	go func() {
		d, err := p.api().Teams().TeamForLead(p.ctx, lead)
		p.dispatch(func() {
			p.paneBusy = false
			if p.teamLead != lead || p.pane != "team" {
				return
			}
			if errors.Is(err, hub.ErrNotFound) {
				p.team = hub.TeamDetail{}
				p.problem = ""
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			if p.workerQueueForm.addr.team != "" && p.workerQueueForm.addr.team != d.Team.ID {
				p.focusWorkerQueue(workerAddress{})
				p.teamWorker = ""
				p.taskPage = hub.WorkerTaskPage{}
				p.taskBack, p.taskCursor = nil, 0
			}
			p.team = d
			p.problem = ""
		})
	}()
}
func (p *NativePage) loadWorkerTasks(worker string, after uint64) {
	if p.paneBusy || p.api().Teams() == nil {
		return
	}
	lead, team := p.teamLead, p.team.Team.ID
	if p.teamWorker != worker {
		p.worktreePatch = product.WorktreePatchPage{}
		p.worktreeOffset = 0
		p.worktreeConfirm = ""
		p.worktreePatchID = ""
	}
	p.paneBusy = true
	go func() {
		page, err := p.api().Teams().WorkerTasks(p.ctx, lead, team, worker, after, 8)
		p.dispatch(func() {
			p.paneBusy = false
			if p.teamLead != lead || p.team.Team.ID != team || p.pane != "team" {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.focusWorkerQueue(workerAddress{lead, team, worker})
			p.teamWorker = worker
			p.taskPage = page
			p.taskCursor = after
		})
	}()
}
func (p *NativePage) teamAction(action, id string) {
	if p.paneBusy || p.api().Teams() == nil {
		return
	}
	lead, team, worker := p.teamLead, p.team.Team.ID, p.teamWorker
	if action == "end" {
		if id == "" || id != p.endTeamReview || team != id || lead != p.selected || p.team.Team.LeadSessionID != lead || p.team.Team.Status != "active" || p.pane != "team" {
			return
		}
		p.endTeamReview = ""
	}
	form := p.workerQueueForm
	if action == "enqueue" && (worker == "" || p.pane != "team" || p.team.Team.LeadSessionID != lead || p.team.Team.Status != "active" || form.addr != (workerAddress{lead, team, worker}) || !form.current(p.taskPage)) {
		p.problem = "任务或收件成员已变更，请刷新队列。"
		return
	}
	name, draft, path, edit := p.workerName, form.workerDraft, form.workerPath, form.editTaskID
	if path == "" {
		path = "."
	}
	claims := []hub.ResourceClaim{{Path: path, Write: !form.workerReadOnly}}
	if edit != "" && len(form.editClaims) > 1 {
		claims = append([]hub.ResourceClaim(nil), form.editClaims...)
		claims[0] = hub.ResourceClaim{Path: path, Write: !form.workerReadOnly}
	}
	var target hub.Target
	if p.workerTarget >= 0 && p.workerTarget < len(p.targets) {
		target = p.targets[p.workerTarget]
	}
	p.paneBusy = true
	go func() {
		var err error
		switch action {
		case "create":
			_, err = p.api().Teams().CreateTeam(p.ctx, lead)
		case "add":
			_, err = p.api().AddWorker(p.ctx, lead, team, name, target, true)
		case "enqueue":
			if edit != "" {
				err = p.api().Teams().EditQueuedTask(p.ctx, lead, team, worker, edit, draft, claims)
			} else {
				_, err = p.api().Teams().EnqueueWorker(p.ctx, lead, team, worker, draft, claims)
			}
		case "resume":
			err = p.api().Teams().Resume(p.ctx, lead, team, worker)
		case "stop":
			ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
			defer cancel()
			err = p.api().Teams().Stop(ctx, lead, team, worker)
		case "cancel":
			err = p.api().Teams().CancelQueuedTask(p.ctx, lead, team, worker, id)
		case "active", "hibernated", "archived":
			err = p.api().Teams().SetWorkerLifecycle(p.ctx, lead, team, worker, hub.WorkerLifecycle(action))
		case "end":
			err = p.api().Teams().EndTeam(p.ctx, lead, team)
		default:
			err = errors.New("unknown Team action")
		}
		p.dispatch(func() {
			p.paneBusy = false
			finished := action == "enqueue" || action == "cancel" && edit == id && id != ""
			if err == nil && finished && form.addr == p.workerQueueForm.addr && edit == p.editTaskID && form.workerTaskInput == p.workerTaskInput {
				p.workerQueueForm.finish()
			}
			if p.teamLead != lead || p.team.Team.ID != team || p.teamWorker != worker || p.pane != "team" {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			if action == "add" {
				p.teamAdding, p.workerName = false, ""
			}
			switch action {
			case "enqueue", "cancel", "resume", "stop":
				p.loadWorkerTasks(worker, p.taskCursor)
			default:
				p.loadTeam()
			}
			p.refreshSessions()
		})
	}()
}
func (p *NativePage) sendWorkerDraft(worker hub.Worker, prompt string) {
	p.sendPreparedWorkerDraft(worker, prompt, p.captureWorkspaceSelections(), p.captureWorkspaceReferences())
}
func (p *NativePage) sendPreparedWorkerDraft(worker hub.Worker, prompt string, selections []product.ComposerPreparation, references []product.DraftReferenceSelection) {
	if p.api().ComposerDrafts() != nil {
		p.prepareWorkspaceDraftSubmission(func(draft workspaceDraftSubmission) {
			p.sendPreparedWorkerDraftRevision(worker, prompt, selections, references, draft)
		})
		return
	}
	p.sendPreparedWorkerDraftRevision(worker, prompt, selections, references, workspaceDraftSubmission{})
}

func (p *NativePage) sendPreparedWorkerDraftRevision(worker hub.Worker, prompt string, selections []product.ComposerPreparation, references []product.DraftReferenceSelection, draft workspaceDraftSubmission) {
	p.sendPreparedWorkerFileDraftRevision(worker, prompt, selections, references, p.captureWorkspaceComposerFiles(), draft)
}

func (p *NativePage) sendPreparedWorkerFileDraftRevision(worker hub.Worker, prompt string, selections []product.ComposerPreparation, references []product.DraftReferenceSelection, files []product.ComposerFileSelection, draft workspaceDraftSubmission) {
	if p.busy || p.chat.Busy {
		return
	}
	id, lead, team := p.selected, p.team.Team.LeadSessionID, p.team.Team.ID
	if worker.SessionID != id {
		p.problem = "Worker draft does not belong to the selected session."
		return
	}
	finishReferences := p.referenceOwner.begin()
	if finishReferences == nil {
		return
	}
	p.busy = true
	p.chat.Busy = true
	go func() {
		task, err := p.api().EnqueueComposerWorkerFileDraft(p.ctx, lead, team, worker.ID, prompt, nil, selections, references, files)
		var startErr error
		var draftErr error
		if err == nil {
			if draft.valid {
				_, draftErr = p.api().ComposerDrafts().Consume(p.ctx, draft.scope, draft.revision)
			}
			startErr = p.api().Teams().Resume(p.ctx, lead, team, worker.ID)
		}
		finishReferences()
		p.dispatch(func() {
			p.busy = false
			p.chat.Busy = false
			clearDraft := false
			if err == nil && draft.valid {
				clearDraft = p.finishWorkspaceDraftSubmission(draft)
			}
			if p.selected != id {
				return
			}
			if err != nil {
				if len(files) != 0 {
					p.mediaPreview = nil
				}
				p.problem = err.Error()
				return
			}
			if !draft.valid && p.model.Draft == prompt {
				p.model.Draft = ""
				delete(p.drafts, id)
			}
			if !draft.valid || clearDraft {
				p.consumeWorkspaceSelections(id, selections)
				p.consumeWorkspaceReferences(id, references)
				p.consumeWorkspaceComposerFiles(id, files)
			}
			p.problem = "Queued actual task " + task.ID + "; waiting for its FIFO owner, not claiming completion."
			if startErr != nil {
				p.problem += " Start failed (task retained; do not resend): " + startErr.Error()
			}
			if draftErr != nil {
				p.problem += " Draft receipt failed (task retained; do not resend): " + draftErr.Error()
			}
			p.model.Status = view.Idle
			p.poll()
		})
	}()
}
func excerpt(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	text = text[:limit]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text + "…"
}

func (p *NativePage) buildTeam(c *ui.Context) {
	defer p.buildEndTeamDialog(c)
	team := p.team.Team
	foreign := team.ID != "" && team.LeadSessionID != p.teamLead
	active := team.ID != "" && team.Status == "active"
	adding := active && (p.teamAdding || len(p.team.Workers) == 0)
	ui.Scroll(c.Key("team-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("team-viewport")).FillWidth().AlignItems(ui.Center).Padding(theme.Space4, theme.Space6, theme.Space8).Children(func() {
			ui.Column(c.Key("team-body")).FillWidth().MaxWidth(640).Gap(theme.Space6).Children(func() {
				ui.Row(c.Key("team-header")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Wrap().Children(func() {
					title := "团队协作"
					if adding {
						title = "添加成员"
					}
					kit.Text(c, title, kit.TextProps{Role: kit.RoleHeading, Strong: true}).Grow(1).MinWidth(0).Tooltip(team.ID)
					workspaceIconAction(c, "team-refresh", "Refresh Team", "refresh-cw").Tooltip("刷新").Disabled(p.paneBusy).OnClick(p.loadTeam)
					if foreign || team.ID == "" {
						return
					}
					workspaceControlButton(c, "team-lead", "主会话", "ghost", p.paneBusy).Label("Focus Lead").OnClick(func() { p.selectSession(p.teamLead) })
					if active && p.selected == p.teamLead {
						kit.Button(c, "结束团队…", kit.ButtonProps{Key: "review-end-team", Kind: kit.Ghost, Disabled: p.paneBusy, OnClick: func() { p.endTeamReview = team.ID }})
					}
					if active && !adding {
						workspaceControlAction(c, "team-add", "添加成员", "plus", "secondary", false, func() { p.teamAdding = true }, p.paneBusy).Label("Add team member")
					}
				})
				if foreign {
					return
				}
				if team.ID == "" {
					if p.paneBusy {
						p.workspaceLoadingIcon(c, 16, c.Theme().TextMuted)
						return
					}
					kit.EmptyState(c, kit.EmptyStateProps{Key: "team-empty", Icon: icon.Users, Title: "当前任务还没有团队", Action: func() {
						workspaceControlButton(c, "team-create", "创建团队", "primary", p.paneBusy).Label("Create Team on this Lead").AlignSelf(ui.Center).OnClick(func() { p.teamAction("create", "") })
					}})
					return
				}
				if !active {
					ui.Row(c.Key("team-ended")).FillWidth().AlignItems(ui.Center).Children(func() {
						kit.Text(c, "团队已结束", kit.TextProps{Tone: kit.ToneSecondary}).Grow(1)
						workspaceControlButton(c, "team-create", "创建新团队", "primary", p.paneBusy).Label("Create Team on this Lead").AlignSelf(ui.Center).OnClick(func() { p.teamAction("create", "") })
					})
				}
				if adding {
					p.buildWorkerEditor(c)
					return
				}
				p.buildTeamRoster(c)
				for _, w := range p.team.Workers {
					if w.ID == p.teamWorker {
						p.buildTeamWorker(c, w)
						return
					}
				}
			})
		})
	})
}

func (p *NativePage) buildWorkerEditor(c *ui.Context) {
	ui.Column(c.Key("worker-identity")).Gap(theme.Space2).FillWidth().Children(func() {
		kit.Text(c, "成员名称", kit.TextProps{Tone: kit.ToneSecondary})
		workspaceControlInput(c, "worker-name", &p.workerName).Label("New Worker name").FillWidth().Disabled(p.paneBusy)
	})
	hasTarget := p.workerTarget >= 0 && p.workerTarget < len(p.targets)
	ui.Column(c.Key("worker-target")).FillWidth().Gap(theme.Space2).Children(func() {
		kit.Text(c, "模型与账号", kit.TextProps{Tone: kit.ToneSecondary})
		options := make([]kit.Option[int], len(p.targets))
		for i, t := range p.targets {
			options[i] = kit.Option[int]{Value: i, Label: workspaceTargetLabel(t) + " · " + t.EngineID, Description: t.ProviderID + " · " + t.AccountSource + " · " + t.BillingRoute}
		}
		kit.Select(c, &p.workerTarget, options, kit.SelectProps{Key: "worker-route", Label: "Worker route", Placeholder: "请选择模型", Disabled: p.paneBusy || len(options) == 0, PopupMaxHeight: 320}).FillWidth()
		if hasTarget {
			route := p.targets[p.workerTarget]
			kit.Text(c, "服务商  "+route.ProviderID+"     账号  "+route.AccountSource+"     计费  "+route.BillingRoute, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Wrap().FillWidth()
		}
	})
	ui.Row(c.Key("add-worker-actions")).FillWidth().Wrap().Justify(ui.End).Gap(theme.Space2).Children(func() {
		if len(p.team.Workers) > 0 {
			workspaceControlButton(c, "cancel-add-worker", "取消", "ghost", p.paneBusy).Label("Cancel adding worker").OnClick(func() { p.teamAdding = false })
		}
		workspaceControlButton(c, "add-worker", "确认账号与计费并添加", "primary", p.paneBusy || !hasTarget || strings.TrimSpace(p.workerName) == "" || p.team.Team.Status != "active").Label("Approve route and add Worker").OnClick(func() { p.teamAction("add", "") })
	})
}

func (p *NativePage) buildTeamRoster(c *ui.Context) {
	if len(p.team.Workers) == 0 {
		return
	}
	p.workerList.Key = func(i int) any { return p.team.Workers[i].ID }
	p.workerList.Label = func(i int) string { return p.team.Workers[i].Name }
	ui.List(c.Key("team-workers"), &p.workerList, len(p.team.Workers)).Label("Team members").FillWidth().Gap(0).Height(float32(40 * min(4, len(p.team.Workers)))).Shrink(0).Rows(func(row ui.ListRow) {
		w := p.team.Workers[row.Index]
		selected := w.ID == p.teamWorker
		b := ui.ButtonBase(row.Context.Key(w.ID)).Label(w.Name+" · "+string(w.Lifecycle)).FillWidth().Height(40).AlignItems(ui.Center).Padding(0, theme.Space3).Gap(theme.Space2).Radius(theme.RadiusCtrl).Disabled(p.paneBusy).OnClick(func() { p.taskBack = nil; p.loadWorkerTasks(w.ID, 0) })
		if selected {
			b.Background(workspacePalette(c).selection)
		} else if b.Hovered() {
			b.Background(c.Theme().SurfaceHover)
		}
		b.Children(func() {
			kit.Icon(row.Context, icon.Users, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "icon"})
			kit.Text(row.Context, w.Name, kit.TextProps{Strong: selected, SingleLine: true, Key: "name"}).Grow(1).MinWidth(0)
			state := "可用"
			if w.Lifecycle == hub.WorkerArchived {
				state = "已归档"
			} else if w.Lifecycle == hub.WorkerHibernated {
				state = "休眠"
			}
			kit.Text(row.Context, state, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "state"})
			kit.Icon(row.Context, icon.ChevronRight, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "chevron"})
		})
	})
}

func (p *NativePage) buildTeamWorker(c *ui.Context, selected hub.Worker) {
	status := p.api().Teams().Status(selected.ID)
	ui.Column(c.Key("worker-" + selected.ID)).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c.Key("worker-heading")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			kit.Text(c, selected.Name, kit.TextProps{Role: kit.RoleSubtitle, Strong: true, SingleLine: true}).MinWidth(0)
			if status.Active {
				text, tone := botWorkerStatusBadge(product.BotWorkerItem{PumpActive: true, BlockedOn: status.BlockedOn})
				kit.Badge(c, text, kit.BadgeProps{Tone: tone}).Shrink(0)
			}
			ui.Spacer(c)
			if p.selected == p.team.Team.LeadSessionID {
				kit.Button(c, "消息", kit.ButtonProps{Key: "worker-monitor", Kind: kit.Secondary, Icon: icon.Chat, Disabled: p.paneBusy || selected.SessionID == "", OnClick: func() {
					p.openSessionInSplitChat(hub.Session{ID: selected.SessionID, Title: selected.Name})
				}}).Label("Monitor worker in split chat").Tooltip("分屏查看消息和进度")
			}
			workspaceControlButton(c, "worker-history", "成员会话", "ghost").Label("Focus Worker history").OnClick(func() { p.selectSession(selected.SessionID) })
		})
		if status.Error != "" {
			kit.Text(c, workspaceErrorText(status.Error), kit.TextProps{Tone: kit.ToneDanger}).Role(ui.RoleStatus).Wrap()
		}
		ui.Row(c.Key("worker-actions")).FillWidth().Wrap().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			action := func(op, label, text, kind string) ui.Element {
				return workspaceControlButton(c, "worker-"+op, text, kind, p.paneBusy).Label(label).OnClick(func() { p.teamAction(op, "") })
			}
			if selected.Lifecycle == hub.WorkerActive {
				action("resume", "Resume queued tasks", "继续队列", "secondary").Tooltip("按顺序执行已排队的任务")
			}
			action("stop", "Stop Worker and pump", "停止执行", "ghost").Tooltip("停止当前执行及后续调度，保留队列")
			if selected.Lifecycle == hub.WorkerActive {
				action("hibernated", "Hibernate idle", "休眠", "ghost").Tooltip("休眠空闲成员")
			} else {
				action("active", "Restore Worker", "恢复成员", "secondary")
			}
			if selected.Lifecycle != hub.WorkerArchived {
				action("archived", "Archive idle", "归档", "ghost").Tooltip("归档空闲成员")
			}
		})
	})
	p.buildWorkerQueueEditor(c)
	p.buildWorkerQueue(c)
	ui.Column(c.Key("worker-worktree")).FillWidth().Gap(theme.Space3).Children(func() { p.buildWorkerWorktree(c, selected) })
}

func (p *NativePage) buildWorkerQueueEditor(c *ui.Context) {
	ui.Column(c.Key("worker-task-editor")).FillWidth().Gap(theme.Space3).Children(func() {
		heading, label, save := "分配任务", "Queue task only", "加入队列"
		if p.editTaskID != "" {
			heading, label, save = "编辑任务", "Save queued edit", "保存修改"
		}
		current := p.workerQueueForm.current(p.taskPage)
		ui.Row(c.Key("task-heading")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
			kit.Text(c, heading, kit.TextProps{Role: kit.RoleSubtitle, Strong: true}).Grow(1)
			if p.editTaskID != "" {
				workspaceControlButton(c, "cancel-edit", "取消编辑", "ghost", p.paneBusy).Label("Cancel queued edit").OnClick(func() { p.workerQueueForm.finish() })
			}
		})
		if !current {
			kit.Text(c, "任务已变更或不在本页，无法保存。", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger})
		}
		workspaceControlTextArea(c, "worker-task", &p.workerDraft).Label("Worker task / queued edit (16 KiB)").Height(88).FillWidth().Disabled(p.paneBusy)
		ui.Row(c.Key("worker-resource-row")).FillWidth().Wrap().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
			workspaceControlInput(c, "worker-path", &p.workerPath).Label("Declared workspace-relative resource (blank = whole workspace)").Placeholder("相对路径，留空为整个工作区").MinWidth(150).Grow(1).Disabled(p.paneBusy)
			kit.RadioGroup(c, "资源声明", true, func() {
				kit.Radio(c, &p.workerReadOnly, false, "独占写入", kit.RadioProps{Key: "write", Disabled: p.paneBusy}).Label("Writer claim (default)").Tooltip("写入时独占所选路径，操作仍需按权限审批")
				kit.Radio(c, &p.workerReadOnly, true, "共享读取", kit.RadioProps{Key: "read", Disabled: p.paneBusy}).Label("Reader claim").Tooltip("只读与纯消息任务可共享读取，操作仍需按权限审批")
			}).Gap(theme.Space3)
		})
		for i, claim := range p.editClaims {
			if i == 0 {
				continue
			}
			mode := "共享读取"
			if claim.Write {
				mode = "独占写入"
			}
			ui.Row(c.Key(fmt.Sprintf("resource-%d", i))).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
				kit.Text(c, claim.Path, kit.TextProps{Role: kit.RoleCaption, SingleLine: true, Tone: kit.ToneSecondary, Key: "path"}).MinWidth(0).Grow(1).Tooltip(claim.Path)
				kit.Text(c, mode, kit.TextProps{Role: kit.RoleCaption, SingleLine: true, Key: "mode"}).Shrink(0)
			})
		}
		workspaceControlButton(c, "worker-enqueue", save, "primary", p.paneBusy || !current || p.team.Team.Status != "active" || strings.TrimSpace(p.workerDraft) == "" || len(p.workerDraft) > 16<<10).Label(label).AlignSelf(ui.End).OnClick(func() { p.teamAction("enqueue", "") })
	})
}

func (p *NativePage) buildWorkerQueue(c *ui.Context) {
	ui.Column(c.Key("worker-queue")).FillWidth().Gap(theme.Space3).Children(func() {
		ui.Row(c.Key("worker-pagination")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			kit.Text(c, "任务队列", kit.TextProps{Role: kit.RoleSubtitle, Strong: true}).Grow(1)
			workspaceIconAction(c, "worker-prev", "Previous tasks", "chevron-left").Tooltip("上一页").Disabled(p.paneBusy || len(p.taskBack) == 0).OnClick(func() {
				last := len(p.taskBack) - 1
				cursor := p.taskBack[last]
				p.taskBack = p.taskBack[:last]
				p.loadWorkerTasks(p.teamWorker, cursor)
			})
			workspaceIconAction(c, "worker-next", "More tasks", "chevron-right").Tooltip("下一页").Disabled(p.paneBusy || !p.taskPage.HasMore).OnClick(func() {
				p.taskBack = append(p.taskBack, p.taskCursor)
				p.loadWorkerTasks(p.teamWorker, p.taskPage.Next)
			})
			workspaceIconAction(c, "worker-reload", "Refresh task page", "refresh-cw").Tooltip("刷新队列").Disabled(p.paneBusy).OnClick(func() { p.loadWorkerTasks(p.teamWorker, p.taskCursor) })
		})
		if len(p.taskPage.Tasks) == 0 {
			kit.Text(c, "暂无任务", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
			return
		}
		p.teamList.Key = func(i int) any { return p.taskPage.Tasks[i].ID }
		ui.List(c.Key("worker-tasks"), &p.teamList, len(p.taskPage.Tasks), func(i int) {
			task := p.taskPage.Tasks[i]
			ui.Column(c.Key("task-"+task.ID)).FillWidth().Gap(theme.Space1).Padding(theme.Space2, 0).Children(func() {
				label := toolOutcomeText(string(task.Status))
				if task.Status == hub.TaskQueued {
					label = "排队中"
				}
				if task.Status == engine.Waiting {
					label = "等待确认"
				}
				kit.Text(c, label+" · "+excerpt(task.Scope, 160), kit.TextProps{Strong: true}).Wrap().FillWidth().Tooltip(task.ID)
				if task.RequiredBranchID != "" {
					kit.Text(c, "固定分支  "+task.RequiredBranchID, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Focusable().Tooltip("执行前请切回此分支")
				}
				if task.Outcome != nil {
					kit.Text(c, task.Outcome.Summary+"\n"+task.Outcome.Processing, kit.TextProps{Role: kit.RoleCaption}).Wrap().FillWidth()
				}
				if task.Status == hub.TaskQueued {
					ui.Row(c.Key("actions")).Gap(theme.Space2).Children(func() {
						workspaceControlButton(c, "edit-"+task.ID, "编辑", "ghost", p.paneBusy || p.editTaskID != "").Label("Edit queued").OnClick(func() {
							p.workerQueueForm.editQueued(task)
						})
						workspaceControlButton(c, "cancel-"+task.ID, "取消排队", "ghost", p.paneBusy).Label("Cancel queued").OnClick(func() { p.teamAction("cancel", task.ID) })
					})
				}
			})
		}).FillWidth().Height(220).Shrink(0)
	})
}

func (p *NativePage) buildEndTeamDialog(c *ui.Context) {
	id := p.endTeamReview
	if id == "" {
		return
	}
	if p.team.Team.ID != id || p.team.Team.Status != "active" || p.selected != p.team.Team.LeadSessionID {
		p.endTeamReview = ""
		return
	}
	n := 0
	for _, worker := range p.team.Workers {
		if worker.Lifecycle != hub.WorkerArchived {
			n++
		}
	}
	closeDialog := func() { p.endTeamReview = "" }
	open := true
	props := kit.DialogProps{Label: "结束团队确认", OnDismiss: closeDialog}
	props.Header = func() { kit.DialogHeader(c, "结束团队？", "", closeDialog) }
	props.Footer = func() {
		kit.DialogFooter(c, func() {
			kit.Button(c, "取消", kit.ButtonProps{Key: "team-end-cancel", OnClick: closeDialog}).AutoFocus()
			kit.Button(c, "结束团队", kit.ButtonProps{Key: "team-end-confirm", Kind: kit.Danger, Disabled: p.paneBusy, OnClick: func() { p.teamAction("end", id) }})
		})
	}
	kit.Dialog(c.Key("team-end-"+id), &open, props, func() {
		kit.Text(c, fmt.Sprintf("「%s」的团队将结束，所有未归档成员（当前 %d 名）将归档。成员的会话和历史记录会保留。", p.workspaceTitle(), n), kit.TextProps{})
	})
}
