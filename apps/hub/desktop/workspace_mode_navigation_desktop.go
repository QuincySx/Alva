//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

// A destination can temporarily observe a bot or automation session. It must
// not replace the last ordinary conversation or a developer's worktree tabs.
type workspaceModeLocation struct {
	session string
	scope   hub.WorktreeScope
	tabs    hub.ConversationTabSet
	tabID   string
}

func conversationMode(id string) bool {
	return id != hub.ModeIDTeam && id != hub.ModeIDAutomation
}

func (p *NativePage) initialWorkspaceMode() string {
	if p.workspaces.scope.RepositoryID != "" || !p.workspacePrivate(p.workspace) ||
		p.selected != "" && p.detail.Session.ID == p.selected && !p.workspacePrivate(p.detail.Session.Workspace) {
		return hub.ModeIDCoding
	}
	return hub.ModeIDAssistant
}

func (p *NativePage) rememberWorkspaceMode() {
	m := &p.modes
	if m.service == nil || !conversationMode(m.service.ActiveMode().ID) || m.chatID == "" {
		return
	}
	if m.locations == nil {
		m.locations = make(map[string]workspaceModeLocation)
	}
	m.locations[m.chatID] = workspaceModeLocation{
		session: p.selected, scope: p.workspaces.scope,
		tabs: hub.CloneConversationTabSet(p.workspaces.tabs), tabID: p.workspaces.tabID,
	}
}

// Change the draft identity inside selectSessionNavigation, after the old
// home was flushed and before the new home (including attachments) is read.
func (p *NativePage) resumeWorkspaceMode(id string) {
	m := &p.modes
	// Closing a destination and restoring its conversation is one history
	// transition. Do not record the observed Bot session as a chat page.
	before, navigating := p.currentRoute(), p.router.navigating
	p.router.navigating = true
	defer func() {
		p.router.navigating = navigating
		p.recordRouteTransition(before, p.currentRoute())
	}()
	if p.isWorkspaceSettings() {
		p.workspaceReturn = workspaceReturnState{}
	}
	p.showConversation()
	loc := m.locations[id]
	if m.chatID == id && p.selected == loc.session && p.workspaces.scope == loc.scope && p.workspaces.tabID == loc.tabID {
		// Back and Forward restore focus to the original navigation control.
		if !navigating {
			p.composer.editor.Focus()
		}
		return
	}
	p.selectSessionNavigation(loc.session, func() {
		p.leaveWorkspaceDeveloper()
		m.chatID = id
		p.workspaces.scope, p.workspaces.tabs, p.workspaces.tabID = loc.scope, loc.tabs, loc.tabID
		p.workspace = loc.scope.Path
	})
	if loc.session == "" {
		p.detail = hub.Detail{}
		p.chat.Busy = false
		p.model.Notice = ""
		p.composer.editor.Focus()
	}
}

func (p *NativePage) activeMode() hub.ModeProfile {
	return p.ensureModes().service.ActiveMode()
}

func (p *NativePage) activateWorkspaceMode(id string) bool {
	m := p.ensureModes()
	if m.service.ActiveMode().ID == id {
		return true
	}
	p.rememberWorkspaceMode()
	if _, err := m.service.SetActiveMode(id); err != nil {
		p.problem = "无法切换模式，" + err.Error()
		return false
	}
	m.creatorOpen, m.memoryOpen, m.kanbanOpen = false, false, false
	p.composer.closePopovers()
	return true
}

func (p *NativePage) switchWorkspaceMode(id string) {
	if p.busy || p.paneBusy {
		return
	}
	m := p.ensureModes()
	if id == m.service.ActiveMode().ID && conversationMode(id) {
		if p.pane != "" {
			if p.isWorkspaceSettings() {
				p.workspaceReturn = workspaceReturnState{}
			}
			p.showConversation()
			p.showDeckChat()
			p.composer.editor.Focus()
		}
		return
	}
	if !p.activateWorkspaceMode(id) {
		return
	}
	switch id {
	case hub.ModeIDTeam:
		if p.api().Teams() != nil || p.api().Companions() != nil {
			p.openWorkspaceBotUnified()
		} else {
			p.setPane("mode-unavailable")
		}
	case hub.ModeIDAutomation:
		if p.api().Automations() != nil {
			p.openWorkspaceAutomations()
		} else {
			p.setPane("mode-unavailable")
		}
	default:
		p.resumeWorkspaceMode(id)
	}
}

func (p *NativePage) modeForSession(session hub.Session) string {
	if id := p.modes.service.SessionModeID(session.ID); id != "" {
		return id
	}
	if p.workspacePrivate(session.Workspace) {
		return hub.ModeIDAssistant
	}
	return hub.ModeIDCoding
}

// Called only for user navigation. Viewing an internal team session uses the
// separate companion destination and leaves the user's conversation intact.
func (p *NativePage) followWorkspaceSessionMode(id string) {
	m := p.ensureModes()
	mode := m.service.SessionModeID(id)
	if mode == "" {
		for _, sess := range p.sessions {
			if sess.ID == id {
				mode = p.modeForSession(sess)
				break
			}
		}
	}
	if mode == "" {
		// Global search can target an unpaged session. Preserve the
		// previous home before this selection takes over its draft.
		p.rememberWorkspaceMode()
		m.pendingSession = id
		mode = m.chatID
	}
	if mode != "" && conversationMode(mode) && p.activateWorkspaceMode(mode) {
		m.chatID = mode
	}
}

// Called only on a matching detail receipt. Never classify an observed Bot
// session, or overwrite the original location with the new selection.
func (p *NativePage) reconcileWorkspaceSessionMode(id string) {
	m := &p.modes
	if m.pendingSession != id || m.service == nil {
		return
	}
	m.pendingSession = ""
	if p.pane != "" || m.service.ActiveMode().ID != m.chatID {
		return
	}
	mode := p.modeForSession(p.detail.Session)
	if mode == m.chatID || !conversationMode(mode) {
		return
	}
	if _, err := m.service.SetActiveMode(mode); err != nil {
		p.problem = "无法切换模式，" + err.Error()
		return
	}
	m.chatID = mode
	m.creatorOpen, m.memoryOpen, m.kanbanOpen = false, false, false
	p.router.history.Replace(p.currentRoute())
}

func (p *NativePage) visibleModeSessions(sessions []hub.Session) []hub.Session {
	m := p.ensureModes()
	if m.showAllHistory || p.sessionQuery != "" {
		return sessions
	}
	id := m.service.ActiveMode().ID
	out := make([]hub.Session, 0, len(sessions))
	for _, sess := range sessions {
		if p.modeForSession(sess) == id {
			out = append(out, sess)
		}
	}
	return out
}

// Capture on the UI thread. Creation can finish after a pane change, and the
// hosted Hub reads the committed binding before assembling its first turn.
type workspaceModeBinding struct {
	service *product.ModeService
	id      string
	err     error
}

func (p *NativePage) captureWorkspaceMode() workspaceModeBinding {
	m := p.ensureModes()
	return workspaceModeBinding{service: m.service, id: m.chatID, err: m.loadErr}
}

func (b workspaceModeBinding) bind(sessionID string) error {
	if b.err != nil {
		return b.err
	}
	if b.service == nil || b.id == "" || !conversationMode(b.id) {
		return errors.New("请先选择对话模式")
	}
	if err := b.service.BindSession(sessionID, b.id); err != nil {
		return fmt.Errorf("无法保存会话模式，%w", err)
	}
	if b.service.SessionModeID(sessionID) != b.id {
		return errors.New("会话已有其他模式，请重新打开会话")
	}
	return nil
}

// A durable Create may succeed before a disk error prevents binding. Keep the
// original intent for a manual retry, without issuing a model request.
func (p *NativePage) recordFailedModeBinding(id string, binding workspaceModeBinding) {
	if p.modes.pendingModes == nil {
		p.modes.pendingModes = make(map[string]workspaceModeBinding)
	}
	p.modes.pendingModes[id] = binding
}
func (p *NativePage) allowWorkspaceModeSend(sessionID string) bool {
	m := p.ensureModes()
	if m.loadErr != nil {
		p.problem = "无法读取会话模式，" + m.loadErr.Error()
		return false
	}
	if b, ok := m.pendingModes[sessionID]; ok {
		if err := b.bind(sessionID); err != nil {
			p.problem = err.Error()
			return false
		}
		delete(m.pendingModes, sessionID)
	}
	return true
}

func (p *NativePage) newWorkspaceModeItem() {
	if p.busy || p.paneBusy {
		return
	}
	switch p.activeMode().ID {
	case hub.ModeIDTeam:
		if p.api().Companions() != nil && !p.companions.busy && !p.companions.running {
			p.openNewWorkspaceCompanion()
		}
	case hub.ModeIDAutomation:
		if p.api().Automations() != nil {
			p.openWorkspaceSessionChooser("automation")
		}
	default:
		p.startWorkspaceTask()
	}
}
