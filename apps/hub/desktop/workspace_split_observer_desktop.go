//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func (v *workspaceSplitChatState) draftKey() splitChatDraftKey {
	return splitChatDraftKey{v.ownerID, v.tabID, v.sessionID, v.newBot}
}

func (v *workspaceSplitChatState) stashDraft() {
	if v.tabID == "" {
		return
	}
	if v.prompt == "" && v.targetKey == "" {
		delete(v.drafts, v.draftKey())
		return
	}
	if v.drafts == nil {
		v.drafts = make(map[splitChatDraftKey]splitChatDraft)
	}
	v.drafts[v.draftKey()] = splitChatDraft{v.prompt, v.targetKey, v.problem}
}

// Detaching releases a reader. The session, its execution and its approvals
// continue to belong to their original owner.
func (p *NativePage) detachSplitChat() {
	v := &p.splitChat
	v.stashDraft()
	p.stopSplitChatObserver()
	v.ownerID, v.tabID, v.sessionID, v.liveID = "", "", "", ""
	v.approved, v.newBot, v.binding = false, "", product.SplitChatTarget{}
	v.thread, v.workerHistory = nil, false
	v.prompt, v.targetKey, v.problem, v.readProblem = "", "", "", ""
	v.detail, v.detailLoaded = hub.Detail{}, false
	v.window, v.blocks, v.rawRows = nil, nil, nil
	v.scroll = ui.ScrollState{}
	v.paused, v.unseen, v.follow = false, false, false
	v.nextPoll = time.Time{}
}

func (p *NativePage) loadSplitChatTab(tab *hub.WorkspaceTab) {
	if tab == nil || tab.Kind != splitChatPanelKind {
		return
	}
	v := &p.splitChat
	if !v.companionsBusy && p.api().Companions() != nil {
		p.loadSplitChatCompanions()
	}
	if id, ok := strings.CutPrefix(tab.URI, splitChatBotPrefix); ok {
		p.openCompanionInSplitChat(tab, hub.CompanionProfile{ID: id})
		return
	}
	target := splitChatSessionFromURI(tab.URI)
	if v.tabID == tab.ID && v.ownerID == p.selected && v.sessionID == target && v.thread != nil && !v.workerHistory {
		p.pollWorkerThread(v.thread)
		return
	}
	if v.tabID == tab.ID && v.ownerID == p.selected && v.sessionID == target && v.detailLoaded && v.window != nil {
		p.refreshSplitChat(false)
		return
	}
	p.selectSplitChatSession(tab, target, tab.Title)
}

func (p *NativePage) selectSplitChatSession(tab *hub.WorkspaceTab, id, title string) {
	p.detachSplitChat()
	if tab == nil || tab.Kind != splitChatPanelKind {
		return
	}
	v := &p.splitChat
	v.ownerID, v.tabID, v.sessionID = p.selected, tab.ID, id
	draft := v.drafts[v.draftKey()]
	v.prompt, v.targetKey, v.problem = draft.prompt, draft.target, draft.problem
	if id == "" || splitChatSessionFromURI(tab.URI) != id {
		p.splitChatPersistTarget(tab, id, title)
	}
	if id != "" {
		p.pollSplitChat()
	}
}

func (p *NativePage) tickSplitChatTab(tab *hub.WorkspaceTab) {
	v := &p.splitChat
	if tab == nil || tab.ID != v.tabID || v.ownerID != p.selected || v.sessionID == "" {
		return
	}
	if v.thread != nil {
		p.pollWorkerThread(v.thread)
		if !v.workerHistory {
			return
		}
	}
	if v.loading || v.polling || v.sending || v.stopping || !v.detailLoaded {
		return
	}
	if !v.follow && time.Now().Before(v.nextPoll) {
		return
	}
	p.refreshSplitChat(false)
}

func (p *NativePage) pollSplitChat() { p.refreshSplitChat(true) }

// One outstanding read at a time. Idle panes still notice external turns.
// A bounded Newer page with more data is a backlog to follow. Only explicit
// history browsing may pause appends until the user chooses Latest.
func (p *NativePage) refreshSplitChat(latest bool) {
	v := &p.splitChat
	if v.sessionID == "" || v.loading || v.polling {
		return
	}
	work, transcripts := p.api().Workspace(), p.api().Transcripts()
	if work == nil || transcripts == nil {
		v.readProblem = "会话服务不可用。"
		return
	}
	id := v.sessionID
	owner, api := v.ownerID, p.rawAPI()
	resolving := !v.detailLoaded || latest
	binding, history := v.binding, v.workerHistory
	prev := v.detail.Session
	var after uint64
	if v.window != nil {
		after = v.window.Last()
	}
	paused := v.paused && !latest
	tail := v.window == nil || v.paused && latest
	ctx, cancel := context.WithCancel(p.ctx)
	v.cancel = cancel
	v.loading, v.polling = !v.detailLoaded, v.detailLoaded
	v.epoch++
	epoch := v.epoch
	go func() {
		defer cancel()
		var detail hub.Detail
		var err error
		if resolving {
			binding, err = api.SplitChatTarget(ctx, owner, id)
		}
		// Mail-only supervision never reads a worker's transcript.
		mailOnly := binding.WorkerID != "" && !history
		if err == nil && !mailOnly {
			detail, err = work.Detail(ctx, id)
		}
		var chunk product.TranscriptChunk
		var liveID string
		if err == nil && !mailOnly {
			if detail.Session.ActiveLineID != prev.ActiveLineID || detail.Session.ActiveBranchID != prev.ActiveBranchID {
				tail, paused = true, false
			}
			if !paused {
				if tail {
					chunk, err = transcripts.Tail(ctx, id)
				} else {
					chunk, err = transcripts.Newer(ctx, id, after)
				}
			}
			if hub.BlocksInput(detail.Session.Status) {
				liveID, _ = work.Active(id)
			}
		}
		p.dispatch(func() {
			if v.epoch != epoch || v.sessionID != id {
				return
			}
			v.cancel = nil
			v.loading, v.polling, v.follow = false, false, false
			v.nextPoll = time.Now().Add(1250 * time.Millisecond)
			if err != nil {
				v.readProblem = err.Error()
				v.liveID = ""
				if errors.Is(err, hub.ErrNotFound) {
					v.detail, v.detailLoaded = hub.Detail{}, false
					v.window, v.blocks, v.rawRows = nil, nil, nil
				}
				return
			}
			wasLoaded := v.detailLoaded
			if binding.Profile.ID != v.binding.Profile.ID || binding.Profile.Revision != v.binding.Profile.Revision {
				v.approved = false
			}
			v.binding = binding
			v.readProblem = ""
			if mailOnly {
				v.thread = p.newWorkerThread(owner, binding.TeamID, binding.WorkerID, id, binding.WorkerName)
				return
			}
			v.detail, v.detailLoaded, v.liveID = detail, true, liveID
			v.paused = paused
			if !paused && (tail || chunk.Last > after || v.window.MoreAfter()) {
				atEnd := tail || latest || v.scroll.MaxY-v.scroll.Y < 12
				if tail {
					v.window = product.NewTranscriptWindow(splitChatWindowBytes)
					v.window.Reset(chunk)
					v.rawRows = nil
				} else {
					v.window.ApplyNewer(chunk)
				}
				v.window.Trim(atEnd)
				if atEnd {
					v.scroll.Y = math.MaxFloat32
					v.unseen = false
				} else {
					v.unseen = true
					v.paused = v.window.MoreAfter()
				}
				p.projectSplitChatBlocks()
			}
			if !v.paused && v.window.MoreAfter() {
				v.follow = true
			}
			if hub.BlocksInput(detail.Session.Status) {
				v.nextPoll = time.Now().Add(200 * time.Millisecond)
			}
			if !wasLoaded || prev.Title != detail.Session.Title {
				if active := p.workspaceActiveResource(); active != nil && active.ID == v.tabID {
					p.splitChatPersistTarget(active, id, splitChatSessionTitle(detail.Session))
				}
			}
			if wasLoaded && prev.Status != detail.Session.Status {
				p.refreshWorkspaceNavigation()
			}
		})
	}()
}
