// INPUT: Real shared SQLite conversation-tab reads and queued native UI receipts.
// OUTPUT: Optional hierarchy, immutable current snapshots, late-read rejection and bounded sidebar indexes.
// POS: [L7 Hub UI tests] No execution, user files or external accounts.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func sidebarFixtureTab(id string) hub.ConversationTab {
	return hub.ConversationTab{ID: id, DraftID: hub.ConversationTabDraftID(id), Title: id, CreatedAt: 1, SelectedAt: 1}
}
func TestWorkspaceSidebarTabsRejectQueuedOldReadAfterCurrentSnapshot(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	old := sidebarFixtureTab("old")
	if _, err := service.ConversationTabs.Save(t.Context(), hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{old}, ActiveTabID: old.ID}, 0); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.toggleSidebarTabs(scope)
	var receipt func()
	select {
	case receipt = <-p.updates:
	case <-time.After(5 * time.Second):
		t.Fatal("cold read never returned")
	}
	fresh := sidebarFixtureTab("fresh")
	old.Archived = true
	p.workspaces.scope = scope
	p.workspaces.tabs = hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{old, fresh}}
	// Current header is authoritative even while a cold sidebar receipt is queued.
	rows := p.sidebarTabRows(scope)
	if len(rows) != 1 || rows[0].tab.ID != "fresh" {
		t.Fatal("current header was hidden by stale loading", rows)
	}
	p.snapshotCurrentSidebarTabs()
	p.workspaces.scope = hub.WorktreeScope{}
	receipt()
	state := p.workspaces.sidebarTabs[scope]
	if state.loading || state.problem != "" || state.cancel != nil || len(state.tabs) != 1 || state.tabs[0].ID != "fresh" {
		t.Fatal("late read replaced current snapshot", state)
	}
	if service.Runtime.HasActive() {
		t.Fatal("disclosure executed")
	}
}
func TestWorkspaceSidebarTabsStayBoundedAcrossCurrentScopes(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	p.ctx = t.Context()
	var cancelled bool
	var first hub.WorktreeScope
	for i := range 24 {
		current := hub.WorktreeScope{RepositoryID: scope.RepositoryID, Path: fmt.Sprintf("%s/tree-%d", scope.Path, i)}
		p.workspaces.scope = current
		p.workspaces.tabs = hub.ConversationTabSet{Scope: current, Tabs: []hub.ConversationTab{sidebarFixtureTab(fmt.Sprint(i))}}
		p.toggleSidebarTabs(current)
		if i == 0 {
			first = current
			p.workspaces.sidebarTabs[first].cancel = func() { cancelled = true }
		}
		if len(p.workspaces.sidebarTabs) > workspaceSidebarTabReadLimit {
			t.Fatal("current fast path bypassed budget")
		}
		if !p.sidebarTabsOpen(current) {
			t.Fatal("newest current scope was evicted")
		}
	}
	if _, ok := p.workspaces.sidebarTabs[first]; ok || !cancelled {
		t.Fatal("old scope not cancelled/evicted")
	}
	before := len(p.workspaces.sidebarTabs)
	p.toggleSidebarTabs(p.workspaces.scope)
	if len(p.workspaces.sidebarTabs) != before-1 || p.sidebarTabsOpen(p.workspaces.scope) {
		t.Fatal("collapse retained index")
	}
}
func TestWorkspaceSidebarTabsDefaultHiddenAndCurrentOrderMatchesHeader(t *testing.T) {
	service := durableWorkspaceService(t)
	scope := installWorkspaceDeveloperFixture(t, service)
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.workspaces.scope = scope
	a, b, c := sidebarFixtureTab("a"), sidebarFixtureTab("b"), sidebarFixtureTab("c")
	b.Archived = true
	p.workspaces.tabs = hub.ConversationTabSet{Scope: scope, Tabs: []hub.ConversationTab{c, b, a}}
	if len(p.sidebarTabRows(scope)) != 0 {
		t.Fatal("extra hierarchy opened by default")
	}
	p.toggleSidebarTabs(scope)
	rows := p.sidebarTabRows(scope)
	if len(rows) != 2 || rows[0].tab.ID != "c" || rows[1].tab.ID != "a" {
		t.Fatal("sidebar diverged from header order", rows)
	}
	ctx, cancel := context.WithCancel(p.ctx)
	_ = ctx
	p.workspaces.sidebarTabs[scope].cancel = cancel
	p.toggleSidebarTabs(scope)
	if ctx.Err() != context.Canceled || len(p.sidebarTabRows(scope)) != 0 {
		t.Fatal("collapse did not cancel/read-only close")
	}
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if service.Runtime.HasActive() {
		t.Fatal("rendering executed")
	}
	renderDensityReview(t, tester, "sidebar-after-disclosure.png")
}
