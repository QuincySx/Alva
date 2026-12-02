// INPUT: Shared durable Team service, explicit user actions and MyGo native controls
// OUTPUT: Collaboration Workers, typed file/Skill FIFO admission, editing/paging and reviewed team archival
// POS: [L7 Hub product] Native Team surface does not invent SDK children, auto-dispatch on observation or duplicate runtime facts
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
)

func (p *NativePage) bindWorkspaceTeamPanel() workspacePanel {
	return workspacePanel{
		entries: []workspacePanelEntry{{kind: "tasks", title: "协作", icon: icon.Users, available: func() bool { return p.Service.Teams != nil }}},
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
	if p.Service.Teams == nil || p.selected == "" || p.paneBusy {
		return
	}
	lead := p.selected
	if _, ok := p.selectedWorker(); ok {
		lead = p.team.Team.LeadSessionID
	}
	p.setPane("team")
	p.teamLead = lead
	p.teamWorker = ""
	p.taskPage = hub.WorkerTaskPage{}
	p.taskBack = nil
	p.taskCursor = 0
	p.editTaskID = ""
	p.loadTeam()
}
func (p *NativePage) loadTeam() {
	if p.paneBusy || p.Service.Teams == nil {
		return
	}
	lead := p.teamLead
	p.paneBusy = true
	go func() {
		d, err := p.Service.Teams.TeamForLead(p.ctx, lead)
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
			p.team = d
			p.problem = ""
		})
	}()
}
func (p *NativePage) loadWorkerTasks(worker string, after uint64) {
	if p.paneBusy || p.Service.Teams == nil {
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
		page, err := p.Service.Teams.WorkerTasks(p.ctx, lead, team, worker, after, 8)
		p.dispatch(func() {
			p.paneBusy = false
			if p.teamLead != lead || p.team.Team.ID != team || p.pane != "team" {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.teamWorker = worker
			p.taskPage = page
			p.taskCursor = after
		})
	}()
}
func (p *NativePage) teamAction(action, id string) {
	if p.paneBusy || p.Service.Teams == nil {
		return
	}
	lead, team, worker := p.teamLead, p.team.Team.ID, p.teamWorker
	if action == "end" {
		if id == "" || id != p.endTeamReview || team != id || lead != p.selected || p.team.Team.LeadSessionID != lead || p.team.Team.Status != "active" || p.pane != "team" {
			return
		}
		p.endTeamReview = ""
	}
	name, draft, path, edit := p.workerName, p.workerDraft, p.workerPath, p.editTaskID
	if path == "" {
		path = "."
	}
	claims := []hub.ResourceClaim{{Path: path, Write: !p.workerReadOnly}}
	if edit != "" && len(p.editClaims) > 1 {
		claims = append([]hub.ResourceClaim(nil), p.editClaims...)
		claims[0] = hub.ResourceClaim{Path: path, Write: !p.workerReadOnly}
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
			_, err = p.Service.Teams.CreateTeam(p.ctx, lead)
		case "add":
			_, err = p.Service.AddWorker(p.ctx, lead, team, name, target, true)
		case "enqueue":
			if edit != "" {
				err = p.Service.Teams.EditQueuedTask(p.ctx, lead, team, worker, edit, draft, claims)
			} else {
				_, err = p.Service.Teams.EnqueueWorker(p.ctx, lead, team, worker, draft, claims)
			}
		case "resume":
			err = p.Service.Teams.Resume(p.ctx, lead, team, worker)
		case "stop":
			ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
			defer cancel()
			err = p.Service.Teams.Stop(ctx, lead, team, worker)
		case "cancel":
			err = p.Service.Teams.CancelQueuedTask(p.ctx, lead, team, worker, id)
		case "active", "hibernated", "archived":
			err = p.Service.Teams.SetWorkerLifecycle(p.ctx, lead, team, worker, hub.WorkerLifecycle(action))
		case "end":
			err = p.Service.Teams.EndTeam(p.ctx, lead, team)
		default:
			err = errors.New("unknown Team action")
		}
		p.dispatch(func() {
			p.paneBusy = false
			if p.teamLead != lead || p.pane != "team" {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			if action == "enqueue" {
				p.workerDraft = ""
				p.editTaskID = ""
			}
			p.loadTeam()
			p.refreshSessions()
		})
	}()
}
func (p *NativePage) sendWorkerDraft(worker hub.Worker, prompt string) {
	p.sendPreparedWorkerDraft(worker, prompt, p.captureWorkspaceSelections(), p.captureWorkspaceReferences())
}
func (p *NativePage) sendPreparedWorkerDraft(worker hub.Worker, prompt string, selections []product.ComposerPreparation, references []product.DraftReferenceSelection) {
	if p.Service.ComposerDrafts != nil {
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
		task, err := p.Service.EnqueueComposerWorkerFileDraft(p.ctx, lead, team, worker.ID, prompt, nil, selections, references, files)
		var startErr error
		var draftErr error
		if err == nil {
			if draft.valid {
				_, draftErr = p.Service.ComposerDrafts.Consume(p.ctx, draft.scope, draft.revision)
			}
			startErr = p.Service.Teams.Resume(p.ctx, lead, team, worker.ID)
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
	ui.Scroll(c).Grow(1).MinHeight(0).Gap(6).Children(func() {
		ui.Text(c, "Collaboration · durable Lead / Workers").Bold()
		foreignTeam := p.team.Team.ID != "" && p.team.Team.LeadSessionID != p.teamLead
		ui.Row(c).Gap(6).Children(func() {
			ui.Button(c, "Refresh Team").Disabled(p.paneBusy).OnClick(p.loadTeam)
			if foreignTeam {
				return
			}
			if p.team.Team.ID == "" || p.team.Team.Status != "active" {
				ui.Button(c, "Create Team on this Lead").Disabled(p.paneBusy).OnClick(func() { p.teamAction("create", "") })
			}
			if p.team.Team.ID != "" {
				ui.Button(c, "Focus Lead").OnClick(func() { p.selectSession(p.teamLead) })
				if p.team.Team.Status == "active" && p.selected == p.teamLead {
					ui.Spacer(c)
					kit.Button(c, "结束团队…", kit.ButtonProps{Key: "review-end-team", Kind: kit.Ghost, Disabled: p.paneBusy, OnClick: func() {
						p.endTeamReview = p.team.Team.ID
					}})
				}
			}
		})
		if foreignTeam || p.team.Team.ID == "" {
			return
		}
		ui.Text(c, p.team.Team.ID+" · "+p.team.Team.Status).FontSize(11)
		ui.TextInput(c.Key("worker-name"), &p.workerName).Label("New Worker name")
		ui.Row(c).Gap(4).Children(func() {
			for i, target := range p.targets {
				i, target := i, target
				label := "Worker route: " + target.EngineID
				if p.workerTarget == i {
					label = "Selected " + target.EngineID
				}
				ui.Button(c.Key(fmt.Sprint(i)), label).OnClick(func() { p.workerTarget = i })
			}
		})
		if p.workerTarget < len(p.targets) {
			route := p.targets[p.workerTarget]
			ui.Text(c, "Adding confirms this actual account/billing route: "+route.ModelID+" · "+route.AccountSource+" · "+route.BillingRoute).FontSize(11)
		}
		ui.Row(c).Gap(6).Children(func() {
			ui.Button(c, "Approve route and add Worker").Disabled(p.paneBusy || strings.TrimSpace(p.workerName) == "" || p.team.Team.Status != "active").OnClick(func() { p.teamAction("add", "") })
		})
		p.workerList.Key = func(i int) any { return p.team.Workers[i].ID }
		ui.List(c, &p.workerList, len(p.team.Workers), func(i int) {
			w := p.team.Workers[i]
			ui.Button(c.Key(w.ID), w.Name+" · "+string(w.Lifecycle)).Disabled(p.paneBusy).OnClick(func() { p.taskBack = nil; p.editTaskID = ""; p.loadWorkerTasks(w.ID, 0) })
		}).Height(110).Shrink(0)
		if p.teamWorker == "" {
			return
		}
		var selected hub.Worker
		for _, w := range p.team.Workers {
			if w.ID == p.teamWorker {
				selected = w
			}
		}
		status := p.Service.Teams.Status(p.teamWorker)
		ui.Text(c, fmt.Sprintf("%s · owner active=%v · %s", selected.Name, status.Active, status.Error)).FontSize(11)
		p.buildWorkerWorktree(c, selected)
		ui.Column(c).Gap(4).Children(func() {
			ui.Button(c, "Focus Worker history").OnClick(func() { p.selectSession(selected.SessionID) })
			for _, entry := range []struct{ label, action string }{{"Resume queued tasks", "resume"}, {"Stop Worker and pump", "stop"}, {"Hibernate idle", "hibernated"}, {"Archive idle", "archived"}, {"Restore Worker", "active"}} {
				entry := entry
				button := ui.Button(c, entry.label).Disabled(p.paneBusy).OnClick(func() { p.teamAction(entry.action, "") })
				if entry.action == "resume" {
					button.Tooltip("Queued work survives restart and resumes on request.")
				}
			}
		})
		ui.TextInput(c.Key("worker-path"), &p.workerPath).Label("Declared workspace-relative resource (blank = whole workspace)")
		ui.Row(c).Gap(4).Children(func() {
			writer := ui.Button(c, "Writer claim (default)").Role(ui.RoleRadio).Checked(!p.workerReadOnly).
				Tooltip("A write claim coordinates queued work. Permissions still apply.").OnClick(func() { p.workerReadOnly = false })
			reader := ui.Button(c, "Reader claim").Role(ui.RoleRadio).Checked(p.workerReadOnly).
				Tooltip("A read claim coordinates queued work. Permissions still apply.").OnClick(func() { p.workerReadOnly = true })
			if p.workerReadOnly {
				reader.Background(workspacePalette(c).selection)
			} else {
				writer.Background(workspacePalette(c).selection)
			}
		})
		ui.TextArea(c.Key("worker-task"), &p.workerDraft).Label("Worker task / queued edit (16 KiB)").Height(70).Disabled(p.paneBusy)
		if p.editTaskID != "" && len(p.editClaims) > 1 {
			ui.Text(c, fmt.Sprintf("Editing claim 1 of %d", len(p.editClaims))).FontSize(11)
		}
		label := "Queue task only"
		if p.editTaskID != "" {
			label = "Save queued edit"
		}
		ui.Button(c, label).Disabled(p.paneBusy || strings.TrimSpace(p.workerDraft) == "" || len(p.workerDraft) > 16<<10).OnClick(func() { p.teamAction("enqueue", "") })
		p.teamList.Key = func(i int) any { return p.taskPage.Tasks[i].ID }
		ui.List(c, &p.teamList, len(p.taskPage.Tasks), func(i int) {
			task := p.taskPage.Tasks[i]
			ui.Column(c).Gap(3).Padding(4).Children(func() {
				ui.Text(c, task.ID+" · "+string(task.Status)+" · "+excerpt(task.Scope, 160)).FontSize(workspaceFontCaption)
				if task.RequiredBranchID != "" {
					ui.Text(c, "Pinned branch: "+task.RequiredBranchID).FontSize(11).
						Focusable().Tooltip("Return to this branch before dispatching the task.")
				}
				if task.Outcome != nil {
					ui.Text(c, task.Outcome.Summary+"\n"+task.Outcome.Processing).FontSize(11)
				}
				if task.Status == hub.TaskQueued {
					ui.Row(c).Gap(4).Children(func() {
						ui.Button(c.Key("edit-"+task.ID), "Edit queued").Disabled(p.paneBusy).OnClick(func() {
							p.editTaskID = task.ID
							p.editClaims = append([]hub.ResourceClaim(nil), task.Claims...)
							p.workerDraft = task.Scope
							if len(task.Claims) > 0 {
								p.workerPath = task.Claims[0].Path
								p.workerReadOnly = !task.Claims[0].Write
							}
						})
						ui.Button(c.Key("cancel-"+task.ID), "Cancel queued").Disabled(p.paneBusy).OnClick(func() { p.teamAction("cancel", task.ID) })
					})
				}
			})
		}).Height(220).Shrink(0)
		ui.Row(c).Gap(6).Children(func() {
			ui.Button(c, "Previous tasks").Disabled(p.paneBusy || len(p.taskBack) == 0).OnClick(func() {
				last := len(p.taskBack) - 1
				cursor := p.taskBack[last]
				p.taskBack = p.taskBack[:last]
				p.loadWorkerTasks(p.teamWorker, cursor)
			})
			ui.Button(c, "More tasks").Disabled(p.paneBusy || !p.taskPage.HasMore).OnClick(func() {
				p.taskBack = append(p.taskBack, p.taskCursor)
				p.loadWorkerTasks(p.teamWorker, p.taskPage.Next)
			})
			ui.Button(c, "Refresh task page").Disabled(p.paneBusy).OnClick(func() { p.loadWorkerTasks(p.teamWorker, p.taskCursor) })
		})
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
