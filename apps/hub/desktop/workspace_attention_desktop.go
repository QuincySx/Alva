//go:build desktop

package hubdesktop

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/integration/engine"
)

type sessionAttention struct {
	Status                                               engine.Outcome
	Unread, Approval, Question, Waiting, Running, Failed bool
}

type worktreeAttention struct {
	Tasks, Unread, Approval, Question, Waiting, Running, Failed int
	Next                                                        string
}

type navigationAttentionEntry struct {
	status               engine.Outcome
	updatedAt            int64
	result               uint64
	attempt              string
	pendingReadFailed    bool
	approvals, questions int
}

type navigationAttentionWorktree struct {
	tasks    int
	sessions []string
}

type navigationReplyIdentity struct {
	session  string
	sequence uint64
}

// The UI thread owns viewed. Only the pending queue is shared with the app
// writer. An exact reply identity preserves unread replies on other versions.
type navigationAttentionReads struct {
	baseline uint64
	viewed   map[navigationReplyIdentity]struct{}
	mu       sync.Mutex
	pending  []uint64
}

func (r *navigationAttentionReads) markViewed(reply navigationReplyIdentity) {
	if _, seen := r.viewed[reply]; seen {
		return
	}
	if r.viewed == nil {
		r.viewed = make(map[navigationReplyIdentity]struct{})
	}
	r.viewed[reply] = struct{}{}
	r.mu.Lock()
	r.pending = append(r.pending, reply.sequence)
	r.mu.Unlock()
}

// flush has a single app-owned caller. The UI can add receipts while the
// store writes a copied batch. Keep that batch queued after a failed write.
func (r *navigationAttentionReads) flush(ctx context.Context, service desktopapi.ConversationsPort) (bool, error) {
	r.mu.Lock()
	batch := slices.Clone(r.pending[:min(512, len(r.pending))])
	r.mu.Unlock()
	if len(batch) == 0 {
		return false, nil
	}
	if err := service.MarkNavigationRepliesRead(ctx, batch); err != nil {
		return true, err
	}
	r.mu.Lock()
	r.pending = r.pending[len(batch):]
	remaining := len(r.pending) > 0
	if !remaining {
		r.pending = nil
	}
	r.mu.Unlock()
	return remaining, nil
}

func (r *navigationAttentionReads) writeReceipts(ctx context.Context, service desktopapi.ConversationsPort) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			for {
				more, err := r.flush(closeCtx, service)
				if err != nil || !more {
					return
				}
			}
		case <-ticker.C:
			_, _ = r.flush(ctx, service)
		}
	}
}

type navigationAttentionFrame struct {
	session    string
	generation uint64
	rows       []view.Message
	blocks     map[string]product.Block
}

type workspaceAttentionState struct {
	reads     *navigationAttentionReads
	sessions  map[string]navigationAttentionEntry
	worktrees map[hub.WorktreeScope]navigationAttentionWorktree
	frame     navigationAttentionFrame
	lastPoll  time.Time
	polling   bool
}

func (p *NativePage) sessionAttention(session hub.Session) sessionAttention {
	entry, found := p.attention.sessions[session.ID]
	status := p.sessionStatus(session)
	updatedAt := session.UpdatedAt
	if session.ID == p.selected && p.detail.Session.ID == session.ID {
		updatedAt = max(updatedAt, p.detail.Session.UpdatedAt)
	}
	if !found || updatedAt > entry.updatedAt {
		if status != entry.status || status != hub.Running && status != engine.Waiting {
			entry.approvals, entry.questions = 0, 0
		}
		entry.status = status
	}
	return p.attention.project(session.ID, entry)
}

func (p *NativePage) worktreeTabAttention(tab hub.ConversationTab) sessionAttention {
	if tab.Archived || tab.Unavailable || tab.SessionID == "" {
		return sessionAttention{}
	}
	return p.sessionAttention(hub.Session{ID: tab.SessionID})
}

func (a *workspaceAttentionState) project(id string, entry navigationAttentionEntry) sessionAttention {
	var viewed bool
	if a.reads != nil {
		_, viewed = a.reads.viewed[navigationReplyIdentity{id, entry.result}]
	}
	return sessionAttention{
		Status: entry.status, Unread: entry.result != 0 && !viewed,
		Approval: entry.approvals > 0, Question: entry.questions > 0,
		Waiting: entry.status == engine.Waiting, Running: entry.status == hub.Running,
		Failed: entry.status == engine.Failed || entry.status == engine.Interrupted,
	}
}

func (p *NativePage) worktreeAttention(scope hub.WorktreeScope) worktreeAttention {
	group, found := p.attention.worktrees[scope]
	if scope == p.workspaces.scope {
		// The current tab-set receipt already reflects a just-completed archive,
		// restore or first Send before the independent activity read arrives.
		group = navigationAttentionWorktree{}
		for _, tab := range p.workspaces.tabs.Tabs {
			if tab.Archived || tab.Unavailable {
				continue
			}
			group.tasks++
			if tab.SessionID != "" {
				group.sessions = append(group.sessions, tab.SessionID)
			}
		}
	} else if !found {
		return worktreeAttention{}
	}
	summary := worktreeAttention{Tasks: group.tasks}
	// Walk in tab order, starting just after the selected session. A turn
	// that needs input takes priority over a failed or interrupted turn.
	start := slices.Index(group.sessions, p.selected) + 1
	var failed string
	for i := range group.sessions {
		id := group.sessions[(start+i)%len(group.sessions)]
		entry := p.attention.sessions[id]
		projected := p.sessionAttention(hub.Session{ID: id})
		if summary.Next == "" && (projected.Approval || projected.Question || projected.Waiting) {
			summary.Next = id
		}
		if projected.Failed {
			summary.Failed++
			if failed == "" {
				failed = id
			}
		}
		if projected.Unread {
			summary.Unread++
		}
		if projected.Approval {
			summary.Approval += entry.approvals
		}
		if projected.Question {
			summary.Question += entry.questions
		}
		if projected.Waiting {
			summary.Waiting++
		}
		if projected.Running {
			summary.Running++
		}
	}
	if summary.Next == "" {
		summary.Next = failed
	}
	return summary
}

func (p *NativePage) captureNavigationAttentionFrame() {
	if p.attention.reads != nil && p.workspaceNavigationDetailReady() {
		p.attention.frame = navigationAttentionFrame{p.selected, p.generation, p.model.Messages, p.transcriptBlocks}
	}
}

func (p *NativePage) acknowledgeNavigationAttention(focused bool) {
	a := &p.attention
	frame := a.frame
	if !focused || a.reads == nil || frame.session == "" || p.selected != frame.session || p.generation != frame.generation ||
		p.pane != "" || p.trace.active || p.subagentViewing() || p.resources.popout != "" {
		return
	}
	first, last := p.chat.VisibleRows()
	for i := max(0, first); i <= min(last, len(frame.rows)-1); i++ {
		b := frame.blocks[frame.rows[i].ID]
		if b.Kind != product.BlockKindReply || b.Status != product.BlockStatusCompleted || b.Phase == engine.MessageCommentary || b.History <= a.reads.baseline ||
			(strings.TrimSpace(b.Text) == "" && b.Ref == nil) {
			continue
		}
		a.reads.markViewed(navigationReplyIdentity{frame.session, b.History})
	}
}

func (p *NativePage) pollNavigationAttention() {
	a := &p.attention
	if a.reads == nil {
		return
	}
	if p.window != nil {
		p.acknowledgeNavigationAttention(p.window.IsFocused() && p.window.IsVisible())
	}
	if a.polling || time.Since(a.lastPoll) < time.Second {
		return
	}
	query := p.navigationAttentionQuery()
	if len(query.Sessions) == 0 && len(query.Scopes) == 0 {
		return
	}
	a.lastPoll, a.polling = time.Now(), true
	go func() {
		snapshot, err := p.api().Conversations().NavigationAttention(p.ctx, query)
		var sessions map[string]navigationAttentionEntry
		var worktrees map[hub.WorktreeScope]navigationAttentionWorktree
		if err == nil {
			sessions, worktrees = readNavigationAttention(p.ctx, p.api(), snapshot)
		}
		p.dispatch(func() {
			a.polling = false
			if err == nil {
				a.acceptNavigationAttention(sessions, worktrees)
			}
		})
	}()
}

func (a *workspaceAttentionState) acceptNavigationAttention(sessions map[string]navigationAttentionEntry, worktrees map[hub.WorktreeScope]navigationAttentionWorktree) {
	for id, next := range sessions {
		previous := a.sessions[id]
		if next.pendingReadFailed && next.attempt != "" && next.attempt == previous.attempt && next.status == previous.status {
			next.approvals, next.questions = previous.approvals, previous.questions
			sessions[id] = next
		}
	}
	a.sessions, a.worktrees = sessions, worktrees
}

func (p *NativePage) navigationAttentionQuery() hub.NavigationAttentionQuery {
	query := hub.NavigationAttentionQuery{After: p.attention.reads.baseline}
	sessions := make(map[string]bool)
	addSession := func(id string) {
		if id != "" && !sessions[id] && len(query.Sessions) < 512 {
			sessions[id] = true
			query.Sessions = append(query.Sessions, id)
		}
	}
	addSession(p.selected)
	addSessions := func(items []hub.Session) {
		for _, session := range items {
			addSession(session.ID)
		}
	}
	addSessions(p.sessions)
	addSessions(p.sessionOps.pinned)
	for _, project := range p.navigation.projects {
		if project.open {
			addSessions(project.page.Sessions)
		}
	}
	// Sidebar worktree sections are virtualized. Only the nearby scopes need
	// a live count, while each requested scope includes every open member.
	rows := p.workspaceNavigationRows()
	first, last := p.list.Visible()
	if last < first {
		first, last = 0, 31
	}
	for i := max(0, first-8); i <= min(last+8, len(rows)-1); i++ {
		r := rows[i]
		switch r.kind {
		case "worktree":
			if len(query.Scopes) < 64 {
				query.Scopes = append(query.Scopes, hub.WorktreeScope{RepositoryID: r.worktree.RepositoryID, Path: r.worktree.Path})
			}
		case "worktree-tab":
			addSession(r.tab.SessionID)
		}
	}
	return query
}

func readNavigationAttention(ctx context.Context, service desktopapi.Operations, snapshot hub.NavigationAttentionSnapshot) (map[string]navigationAttentionEntry, map[hub.WorktreeScope]navigationAttentionWorktree) {
	sessions := make(map[string]navigationAttentionEntry, len(snapshot.Sessions))
	for _, item := range snapshot.Sessions {
		entry := navigationAttentionEntry{status: item.Status, updatedAt: item.UpdatedAt, result: item.Reply, attempt: item.AttemptID}
		switch item.Status {
		case hub.Running:
			pending, err := service.PendingInteractions(ctx, item.ID)
			entry.pendingReadFailed = err != nil
			if err == nil {
				for _, interaction := range pending {
					if interaction.View.State == product.InteractionWaiting {
						switch interaction.View.Kind {
						case product.InteractionKindPermission:
							entry.approvals++
						case product.InteractionKindQuestion:
							entry.questions++
						}
					}
				}
			}
		case engine.Waiting:
			waiting, err := service.Waits(ctx, item.ID)
			entry.pendingReadFailed = err != nil
			if err == nil && waiting.Status == engine.Waiting && waiting.Snapshot.State.Status == durable.Waiting {
				for _, request := range waiting.Snapshot.State.Requests {
					if len(request.Result) == 0 && time.Now().Before(request.ExpiresAt) {
						switch request.Kind {
						case "approval":
							entry.approvals++
						case "question":
							entry.questions++
						}
					}
				}
			}
		}
		sessions[item.ID] = entry
	}
	worktrees := make(map[hub.WorktreeScope]navigationAttentionWorktree, len(snapshot.Worktrees))
	for _, item := range snapshot.Worktrees {
		worktrees[item.Scope] = navigationAttentionWorktree{tasks: item.Tabs, sessions: item.Sessions}
	}
	return sessions, worktrees
}
