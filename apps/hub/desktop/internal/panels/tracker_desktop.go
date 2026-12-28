//go:build desktop

package panels

import (
	"context"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

const PollInterval = 2 * time.Second

// Host supplies only the workspace identity and operations needed for auto-open.
type Host interface {
	Context() context.Context
	Dispatch(func())
	WorkspaceRoot() string
	SessionID() string
	BranchID() string
	ResourceSessionLoaded() bool
	Unavailable(string) bool
	OpenTab(hub.WorkspaceTab, bool)
}

func NewTracker(kind, title string) Tracker { return Tracker{kind: kind, title: title} }
func (t *Tracker) HasDigest() bool          { return t.seen != "" }

// Invalidate bypasses the poll delay after a file notification, once a baseline exists.
func (t *Tracker) Invalidate() {
	if t.baselineSet {
		t.lastPoll = time.Time{}
	}
}

// Tracker watches a workspace-scoped plugin digest in
// the background. It establishes a baseline on the first scan so opening an
// existing repository never steals the right pane, then auto-opens the plugin
// tab (without resizing the split pane) whenever a newer digest appears.
type Tracker struct {
	kind, title string
	workspace   string
	baselineSet bool
	seen        string
	dismissed   string
	lastPoll    time.Time
	polling     bool
	cancel      context.CancelFunc
}

func (t *Tracker) Reset(workspace string) {
	t.Stop()
	t.workspace = workspace
	t.baselineSet = false
	t.seen = ""
	t.dismissed = ""
	t.lastPoll = time.Time{}
}

func (t *Tracker) Stop() {
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.polling = false
}

func (t *Tracker) Forget() {
	if t.seen != "" {
		t.dismissed = t.seen
	}
}

func (t *Tracker) MarkSeen(digest string) {
	if digest == "" {
		return
	}
	t.baselineSet = true
	t.seen = digest
	t.dismissed = ""
}

func (t *Tracker) Observe(host Host, scan func(context.Context, string) (string, error), onChange func(string)) {
	if host == nil {
		return
	}
	root := host.WorkspaceRoot()
	if root == "" {
		if t.workspace != "" {
			t.Reset("")
		}
		return
	}
	if root != t.workspace {
		t.Reset(root)
	}
	if t.polling || (!t.lastPoll.IsZero() && time.Since(t.lastPoll) < PollInterval) {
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
