// INPUT: This window's committed session selection and the product ConversationService last-session location.
// OUTPUT: Latest-wins remembering of the shown session and one bounded cold restore for the application's first window.
// POS: [L7 Hub UI] A view location only: restoring reuses guarded navigation, never creates, resumes or runs a session.
//go:build desktop

package hubdesktop

import (
	"context"
	"time"
)

// workspaceLocationRestoreTimeout bounds the launch read; a slow store leaves
// the window on the new-task page rather than moving it later.
const workspaceLocationRestoreTimeout = 2 * time.Second

// workspaceLocationState is UI-thread state. One write is in flight at a
// time; a newer selection made meanwhile is written next (latest wins).
type workspaceLocationState struct {
	want, saved   string
	known, saving bool
	restoring     bool
}

// rememberWorkspaceLocation records the session this window now shows so the
// next cold start reopens it. Failures are ignored: it is a convenience and
// never blocks or reverses navigation.
func (p *NativePage) rememberWorkspaceLocation(id string) {
	s := &p.location
	s.want = id
	if s.saving || s.restoring || p.Service == nil || p.Service.Conversations == nil || s.known && s.saved == id {
		return
	}
	s.saving = true
	ctx := p.ctx
	go func() {
		err := p.Service.Conversations.RememberSession(ctx, id)
		p.dispatch(func() {
			s.saving = false
			if err == nil {
				s.saved, s.known = id, true
			}
			if err == nil && s.want != id {
				p.rememberWorkspaceLocation(s.want)
			}
		})
	}()
}

// restoreWorkspaceLocation reopens the session the last window showed, once,
// at application launch. A session that no longer exists, a failed or slow
// read, or any navigation the user made meanwhile keeps the new-task page.
func (p *NativePage) restoreWorkspaceLocation() {
	if p.Service == nil || p.Service.Conversations == nil {
		return
	}
	s := &p.location
	s.restoring = true
	generation, pane := p.generation, p.pane
	ctx, cancel := context.WithTimeout(p.ctx, workspaceLocationRestoreTimeout)
	go func() {
		defer cancel()
		session, ok, err := p.Service.Conversations.LastSession(ctx)
		p.dispatch(func() {
			s.restoring = false
			untouched := p.generation == generation && p.pane == pane && p.selected == "" && p.workspaces.scope.RepositoryID == "" && !p.busy
			if err == nil && ok && untouched {
				p.navigateWorkspaceConversation(session.ID)
				return
			}
			// Keep the location in step with what the window actually shows; a
			// failed read alone leaves the stored location for the next start.
			if err == nil || !untouched {
				p.rememberWorkspaceLocation(p.selected)
			}
		})
	}()
}
