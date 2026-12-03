// INPUT: Explicit panel bindings and the real native resource pane, views store and window constructor.
// OUTPUT: Contract regressions for launcher and saved-kind dispatch and window-owned observation shutdown.
// POS: [L7 Hub UI tests] Drives the resource pane without creating an OS window or making an external request.
//go:build desktop

package hubdesktop

import (
	"context"
	"slices"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

func TestWorkspacePanelsBuiltinViewsHaveMatchingEntries(t *testing.T) {
	p, _ := resourcePageFixture(t)
	var kinds, ids []string
	seen := map[string]bool{}
	for _, panel := range p.resourcePanels {
		if panel.id == "" || panel.name == "" {
			t.Fatalf("builtin panel missing plugin identity: %+v", panel)
		}
		ids = append(ids, panel.id)
		for _, view := range panel.views {
			if view.kind == "" || seen[view.kind] || view.icon == "" && view.describe == nil {
				t.Fatalf("invalid or duplicate panel view %q", view.kind)
			}
			seen[view.kind] = true
		}
		for _, entry := range panel.entries {
			if !slices.ContainsFunc(panel.views, func(view workspacePanelView) bool { return view.kind == entry.kind }) {
				t.Fatalf("entry %q has no view in its panel", entry.kind)
			}
			kinds = append(kinds, entry.kind)
		}
	}
	if want := []string{"right.files", "right.git", "right.git-pinned", "right.browser", "right.team", "right.activity"}; !slices.Equal(ids, want) {
		t.Fatalf("plugin registration order is %v, want %v", ids, want)
	}
	descriptors := p.RightPanelPlugins()
	if len(descriptors) != len(ids) {
		t.Fatalf("RightPanelPlugins returned %d descriptors, want %d", len(descriptors), len(ids))
	}
	for i, descriptor := range descriptors {
		if descriptor.ID != ids[i] || !descriptor.Enabled {
			t.Fatalf("descriptor %d = %+v, want enabled %s", i, descriptor, ids[i])
		}
	}
	if want := []string{"files", "git", "browser", "tasks", "processes", "agents"}; !slices.Equal(kinds, want) {
		t.Fatalf("launcher order is %v, want %v", kinds, want)
	}
	for _, kind := range []string{"file", "git-file", "git-diff", "task"} {
		if !seen[kind] {
			t.Fatalf("saved detail %q has no registered view", kind)
		}
	}
}

func TestWorkspacePanelsDispatchBothLaunchersAndRestoreInAnotherWindow(t *testing.T) {
	const title = "读取样例"
	const tabLabel = "样例资料标签"
	const contents = "样例面板正文"
	p, session := resourcePageFixture(t)
	var live context.Context
	var cancel context.CancelFunc
	var opened []hub.WorkspaceTab
	p.resourcePanels = workspacePanelDirectory{{
		entries: []workspacePanelEntry{{kind: "browser", title: title, icon: icon.Globe}},
		views: []workspacePanelView{{kind: "browser",
			load: func(tab *hub.WorkspaceTab) {
				opened = append(opened, *tab)
				live, cancel = context.WithCancel(t.Context())
			},
			build: func(c *ui.Context, _ *hub.WorkspaceTab) { ui.Text(c, contents) },
			describe: func(*hub.WorkspaceTab) workspacePanelTab {
				return workspacePanelTab{label: tabLabel, icon: "globe"}
			},
		}},
		stop: func() {
			if cancel != nil {
				cancel()
			}
		},
	}}
	tester := resourceTester(p, 1000, 600)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, tester, "Open resource workspace")
	connectionClick(t, tester, title)
	if len(opened) != 1 || opened[0].BranchID != p.detail.Session.ActiveBranchID || !tester.HasText(contents) || p.webReader.tab != "" {
		t.Fatalf("empty launcher bypassed its panel binding: tabs=%+v, body=%v", opened, tester.HasText(contents))
	}
	first := live
	connectionClick(t, tester, "Close resource "+tabLabel)
	if first.Err() != context.Canceled {
		t.Fatal("closing a registered panel did not cancel its read")
	}
	connectionClick(t, tester, "Open resource tab")
	if menu := tester.Menu(); !slices.Equal(menu, []string{title}) {
		t.Fatalf("add menu bypassed the window's panel entries: %v", menu)
	}
	if err := tester.ChooseMenuItem(title); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 2 || opened[1].ID == opened[0].ID || !tester.HasText(contents) {
		t.Fatalf("menu failed to reopen its panel: %+v", opened)
	}
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return !s.saving && s.changed == s.saved
	})

	// Resource windows use the same constructor and load the same saved kind.
	// The origin's adapter and in-flight read stay in the origin window.
	popup := NewNativePage(p.Service)
	popup.selected, popup.detail = session.ID, p.detail
	popup.selectWorkspaceResources(session.ID)
	popup.resources.popout = session.ID + "\x00" + opened[1].ID
	popup.returnResourceWindow = func() {}
	pt := resourceTester(popup, 720, 560)
	settleResource(t, popup, pt, func() bool { return popup.webReader.tab == opened[1].ID })
	if _, found := pt.Find("Website address"); !found || !popup.workspaceResourcesFullWidth() || pt.HasText(contents) {
		t.Fatal("restored resource window did not use its own browser binding")
	}
	popup.closeWorkspaceResources()
	if err := live.Err(); err != nil || p.workspaceActiveResource().ID != opened[1].ID {
		t.Fatalf("closing the restored window affected the origin: %v", err)
	}
	p.closeWorkspaceResources()
}
