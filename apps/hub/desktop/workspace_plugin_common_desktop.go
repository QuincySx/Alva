//go:build desktop

package hubdesktop

import (
	"context"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const workspacePluginPollInterval = 2 * time.Second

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

// workspacePluginAutoOpenTracker watches a workspace-scoped plugin digest in
// the background. It establishes a baseline on the first scan so opening an
// existing repository never steals the right pane, then auto-opens the plugin
// tab (without resizing the split pane) whenever a newer digest appears.
type workspacePluginAutoOpenTracker struct {
	kind, title string
	workspace   string
	baselineSet bool
	seen        string
	dismissed   string
	lastPoll    time.Time
	polling     bool
	cancel      context.CancelFunc
}

func (t *workspacePluginAutoOpenTracker) reset(workspace string) {
	t.stop()
	t.workspace = workspace
	t.baselineSet = false
	t.seen = ""
	t.dismissed = ""
	t.lastPoll = time.Time{}
}

func (t *workspacePluginAutoOpenTracker) stop() {
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.polling = false
}

func (t *workspacePluginAutoOpenTracker) forget() {
	if t.seen != "" {
		t.dismissed = t.seen
	}
}

func (t *workspacePluginAutoOpenTracker) markSeen(digest string) {
	if digest == "" {
		return
	}
	t.baselineSet = true
	t.seen = digest
	t.dismissed = ""
}

func (t *workspacePluginAutoOpenTracker) observe(host RightPanelHost, scan func(context.Context, string) (string, error), onChange func(string)) {
	if host == nil {
		return
	}
	root := host.WorkspaceRoot()
	if root == "" {
		if t.workspace != "" {
			t.reset("")
		}
		return
	}
	if root != t.workspace {
		t.reset(root)
	}
	if t.polling || (!t.lastPoll.IsZero() && time.Since(t.lastPoll) < workspacePluginPollInterval) {
		return
	}
	t.lastPoll = time.Now()
	t.polling = true
	ctx, cancel := context.WithTimeout(host.Context(), 2*time.Second)
	t.cancel = cancel
	sessionID := host.SessionID()
	go func() {
		digest, err := scan(ctx, root)
		host.Dispatch(func() {
			cancel()
			if t.workspace != root {
				return
			}
			t.cancel = nil
			t.polling = false
			if err != nil || host.WorkspaceRoot() != root || host.SessionID() != sessionID {
				return
			}
			if !t.baselineSet {
				t.baselineSet = true
				t.seen = digest
				return
			}
			if digest == "" || digest == t.seen {
				return
			}
			if onChange != nil {
				onChange(digest)
			}
			branchID := host.BranchID()
			if host.Unavailable(t.kind) || branchID == "" {
				t.seen = digest
				return
			}
			if digest == t.dismissed {
				t.seen = digest
				return
			}
			if !host.ResourceSessionLoaded() {
				return
			}
			t.seen = digest
			host.OpenTab(hub.WorkspaceTab{
				Kind:     t.kind,
				Title:    t.title,
				BranchID: branchID,
			}, true)
		})
	}()
}

// workspacePluginChip renders a compact, quiet status/type badge matching
// Alva's neutral surface system.
func workspacePluginChip(c *ui.Context, key, label string, bg, fg ui.Color) ui.Element {
	return ui.Row(c.Key(key)).Padding(2, 6).Radius(theme.RadiusSmall).Shrink(0).Background(bg).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(workspaceFontCaption).LineHeight(1.25).TextColor(fg).SingleLine()
	})
}
