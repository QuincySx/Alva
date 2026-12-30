//go:build desktop

package hubdesktop

import (
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
)

type workerTaskInput struct {
	workerDraft, workerPath string
	workerReadOnly          bool
}

type workerQueueForm struct {
	workerTaskInput
	addr                      workerAddress
	saved                     workerTaskInput
	editTaskID, originalScope string
	editClaims                []hub.ResourceClaim
}

// A queued edit is never a new submission. Keep both the unsent draft and
// the task identity with their recipient even across a trip to another lead.
func (p *NativePage) focusWorkerQueue(addr workerAddress) {
	prev := p.workerQueueForm
	if prev.addr == addr {
		return
	}
	if prev.addr.worker != "" && (prev.workerTaskInput != (workerTaskInput{}) || prev.editTaskID != "") {
		if p.workerQueueDrafts == nil {
			p.workerQueueDrafts = make(map[workerAddress]workerQueueForm)
		}
		p.workerQueueDrafts[prev.addr] = prev
	}
	p.workerQueueForm = p.workerQueueDrafts[addr]
	delete(p.workerQueueDrafts, addr)
	p.workerQueueForm.addr = addr
}

func (form *workerQueueForm) editQueued(task hub.WorkerTask) {
	if task.Status != hub.TaskQueued || task.WorkerID != form.addr.worker || task.TeamID != form.addr.team || form.editTaskID != "" {
		return
	}
	form.saved = form.workerTaskInput
	form.editTaskID, form.originalScope = task.ID, task.Scope
	form.editClaims = slices.Clone(task.Claims)
	form.workerTaskInput = workerTaskInput{workerDraft: task.Scope}
	if len(task.Claims) > 0 {
		form.workerPath = task.Claims[0].Path
		form.workerReadOnly = !task.Claims[0].Write
	}
}

func (form *workerQueueForm) finish() {
	*form = workerQueueForm{addr: form.addr, workerTaskInput: form.saved}
}

func (form *workerQueueForm) current(page hub.WorkerTaskPage) bool {
	if form.editTaskID == "" {
		return true
	}
	for _, task := range page.Tasks {
		if task.ID == form.editTaskID {
			return task.TeamID == form.addr.team && task.WorkerID == form.addr.worker && task.Status == hub.TaskQueued &&
				task.Scope == form.originalScope && slices.Equal(task.Claims, form.editClaims)
		}
	}
	return false
}
