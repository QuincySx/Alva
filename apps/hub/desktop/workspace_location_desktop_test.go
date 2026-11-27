// INPUT: Real SQLite product fixture, headless native pages and the product last-session location.
// OUTPUT: Relaunch restore of the last shown session, new-task and deleted-session fallbacks and user-navigation precedence regressions.
// POS: [L7 Hub UI testing] Proves restoring is a view location only: no session creation, Turn or engine request.
//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func waitWorkspaceLocation(t *testing.T, tester *ui.Tester, p *NativePage, done func() bool) {
	t.Helper()
	waitNativePage(t, tester, p, func() bool { return !p.location.saving && !p.location.restoring && done() })
}

// relaunchWorkspacePage is the application's first window after a restart.
func relaunchWorkspacePage(t *testing.T, p *NativePage) (*NativePage, *ui.Tester) {
	t.Helper()
	next := NewNativePage(p.Service)
	next.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(next), 1240, 850)
	next.refreshSessions() // as nativeWindows.open does
	next.restoreWorkspaceLocation()
	return next, tester
}

func TestWorkspaceRelaunchReopensTheLastShownSession(t *testing.T) {
	service, requests := fixture(t)
	first, err := service.Create(t.Context(), "First task", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Create(t.Context(), "Second task", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.selectSession(first.ID)
	p.selectSession(second.ID) // latest wins over the write already in flight
	waitWorkspaceLocation(t, tester, p, func() bool { return p.location.known && p.location.saved == second.ID })
	if remembered, ok, err := service.Conversations.LastSession(t.Context()); err != nil || !ok || remembered.ID != second.ID {
		t.Fatal("the shown session was not remembered", remembered.ID, ok, err)
	}

	// G2-13: a cold start reopens it instead of an empty new task.
	restored, restoredTester := relaunchWorkspacePage(t, p)
	waitWorkspaceLocation(t, restoredTester, restored, func() bool {
		return restored.selected == second.ID && restored.detail.Session.ID == second.ID && !restored.chat.Busy && !restored.sessionLoading
	})
	saveChatScreenshot(t, restoredTester, "fx4-relaunch-restored.png")

	// Leaving for the new-task page is remembered too.
	restored.startWorkspaceTask()
	waitWorkspaceLocation(t, restoredTester, restored, func() bool { return restored.location.saved == "" })
	fresh, freshTester := relaunchWorkspacePage(t, restored)
	waitWorkspaceLocation(t, freshTester, fresh, func() bool { return true })
	if fresh.selected != "" {
		t.Fatal("new-task location reopened a session", fresh.selected)
	}

	// A session that no longer exists falls back to a new task.
	p.selectSession(first.ID)
	waitWorkspaceLocation(t, tester, p, func() bool { return p.location.saved == first.ID })
	if err = service.Conversations.Delete(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	gone, goneTester := relaunchWorkspacePage(t, p)
	waitWorkspaceLocation(t, goneTester, gone, func() bool { return true })
	if gone.selected != "" || gone.problem != "" {
		t.Fatal("a deleted session was restored or reported as a problem", gone.selected, gone.problem)
	}

	// Navigation made while the read is in flight wins over the restore.
	gone.selectSession(second.ID)
	waitWorkspaceLocation(t, goneTester, gone, func() bool { return gone.location.saved == second.ID })
	busy := NewNativePage(service)
	busy.ctx = t.Context()
	busyTester := ui.NewTester(workspaceStaticView(busy), 1240, 850)
	busy.restoreWorkspaceLocation()
	busy.startWorkspaceTask()
	waitWorkspaceLocation(t, busyTester, busy, func() bool { return true })
	if busy.selected != "" {
		t.Fatal("restore overrode the user's own navigation", busy.selected)
	}
	if remembered, _, _ := service.Conversations.LastSession(t.Context()); remembered.ID != "" {
		t.Fatal("location did not follow what the window shows", remembered.ID)
	}
	if service.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("restoring a location executed an engine")
	}
}
