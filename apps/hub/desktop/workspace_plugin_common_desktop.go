//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels"
	"github.com/egoist/mygo/ui"
)

const workspacePluginPollInterval = panels.PollInterval

// workspacePluginRoot returns the active session's workspace directory when
// it is safe and non-private for project-scoped right-panel plugins.
func (p *NativePage) workspacePluginRoot() string {
	if p.selected == "" || p.detail.Session.ID != p.selected {
		return ""
	}
	dir := p.detail.Session.Workspace
	if dir == "" || p.workspacePrivate(dir) {
		return ""
	}
	return dir
}

// workspacePluginStageDraft appends structured feedback text into the active
// session's Composer draft and focuses the editor without auto-sending.
func (p *NativePage) workspacePluginStageDraft(text string) bool {
	if text == "" {
		return false
	}
	bind := p.transcriptBinding()
	if bind.session == "" || bind.child != "" || p.busy || p.workspaces.loading {
		return false
	}
	before := p.model.Draft
	p.stageAction(bind, text)
	return p.model.Draft != before
}

func workspacePluginChip(c *ui.Context, key, label string, bg, fg ui.Color) ui.Element {
	return panels.Chip(c, key, label, bg, fg)
}
