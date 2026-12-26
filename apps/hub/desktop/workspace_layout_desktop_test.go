//go:build desktop

package hubdesktop

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceSidebarPointerKeyboardLimitsAndRestore(t *testing.T) {
	service := preferenceFixture(t)
	p := NewNativePage(service)
	p.model.Draft = "保留当前写作内容"
	tester := ui.NewTester(workspaceStaticView(p), 1600, 850)
	edge, found := tester.Find("Resize session navigation")
	if !found {
		t.Fatal("expanded navigation has no accessible splitter")
	}
	tester.Press(edge.X+edge.W/2, edge.Y+320)
	tester.Move(edge.X+edge.W/2+40, edge.Y+320)
	tester.Move(edge.X+edge.W/2+80, edge.Y+320)
	tester.Release(edge.X+edge.W/2+80, edge.Y+320)
	if p.layout.sidebarWidth != 300 {
		t.Fatal("moving the splitter changed its pointer origin", p.layout.sidebarWidth)
	}
	tester.Key(0, ui.KeyRight)
	if p.layout.sidebarWidth != 316 {
		t.Fatal("focused navigation splitter ignored the keyboard", p.layout.sidebarWidth)
	}
	tester.Key(0, ui.KeyEnd)
	if p.layout.sidebarWidth != hub.MaxSidebarWidth {
		t.Fatal("End did not reach the allowed maximum", p.layout.sidebarWidth)
	}
	edge, _ = tester.Find("Resize session navigation")
	tester.Press(edge.X+edge.W/2, edge.Y+320)
	tester.Move(0, edge.Y+320)
	tester.Release(0, edge.Y+320)
	if p.layout.sidebarWidth != hub.MinSidebarWidth {
		t.Fatal("pointer resize escaped the minimum", p.layout.sidebarWidth)
	}
	tester.Key(0, ui.KeyEnd)
	preferred, version := p.layout.sidebarWidth, p.layout.changed
	tester.SetSize(740, 850)
	sidebar, _ := tester.Find("Session navigation")
	composer, _ := tester.Find("Task composer")
	if sidebar.W != 242 || p.layout.sidebarWidth != preferred || p.layout.changed != version || composer.W < workspaceConversationMinWidth {
		t.Fatal("viewport clamp lost the user's width or usable composer", sidebar, composer, p.layout)
	}
	tester.SetSize(1600, 850)
	sidebar, _ = tester.Find("Session navigation")
	if sidebar.W != preferred {
		t.Fatal("widening did not restore the requested width", sidebar)
	}
	connectionClick(t, tester, "Collapse session navigation")
	sidebar, sidebarFound := tester.Find("Session navigation")
	main, mainFound := tester.Find("Workspace main surface")
	if sidebarFound || !mainFound || main.X != workspaceWindowInset || !p.layout.sidebarCollapsed || p.layout.sidebarWidth != preferred {
		t.Fatal("collapse left navigation or lost the expanded width", sidebar, main, p.layout)
	}
	for _, label := range []string{"New session", "Search / refresh sessions", "Companions and groups", "Automations", "Open settings", "Resize session navigation"} {
		if _, ok := tester.Find(label); ok {
			t.Fatal("collapsed navigation retained a layout or focus target", label)
		}
	}
	expand, expandFound := tester.Find("Expand session navigation")
	if !expandFound || expand.W != 28 || expand.H != 28 || expand.X != workspaceWindowInset+3*workspaceRegionGap {
		t.Fatal("header lost the sidebar return", expand)
	}
	connectionClick(t, tester, "Expand session navigation")
	sidebar, _ = tester.Find("Session navigation")
	if sidebar.W != preferred || p.layout.sidebarCollapsed || p.model.Draft != "保留当前写作内容" || service.Runtime.HasActive() {
		t.Fatal("expanding changed the draft or execution", sidebar, p.layout)
	}
	if err := tester.Click("Resize session navigation"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyHome)
	if p.layout.sidebarWidth != 0 {
		t.Fatal("Home did not restore the Foundation default")
	}
	opened := 0
	p.openWindow = func(string) error { opened++; return nil }
	if err := workspaceTestWorkbenchMenu(tester, "新窗口"); err != nil || opened != 1 {
		t.Fatal("new window is no longer reachable from the workbench footer", opened, err)
	}
	openPreferencePage(t, p, tester)
	connectionClick(t, tester, "Developer options")
	if p.pane != "developer" || service.Runtime.HasActive() {
		t.Fatal("developer destination was lost when removed from the Footer")
	}
	connectionClick(t, tester, "Back to workspace")
	if p.pane != "" || p.model.Draft != "保留当前写作内容" {
		t.Fatal("relocated navigation changed its workspace origin or draft")
	}
}

func TestWorkspaceLayoutSplitUsesVisibleNavigationAndKeepsResourceReturn(t *testing.T) {
	for _, item := range []struct {
		width                           int
		sidebar, wantSidebar, wantPanel float32
		wantComposer                    float32
		collapsed                       bool
	}{
		{960, 0, 192, 312, 384, false},
		{1000, 0, 192, 320, 408, false},
		{1000, 0, 0, 518, 416, true},
		{1240, 0, 220, 532, 416, false},
		{1240, 432, 432, 320, 416, false},
		{1284, 432, 432, 364, 416, false},
		{1600, 432, 432, 680, 416, false},
	} {
		t.Run(fmt.Sprintf("width=%d/sidebar=%g/collapsed=%v", item.width, item.sidebar, item.collapsed), func(t *testing.T) {
			p, session := resourcePageFixture(t)
			p.acceptWorkspaceNavigationDetail(session.ID, p.generation) // Fixture performed the matching Store.Detail read.
			p.changeWorkspaceSidebar(item.sidebar, item.collapsed)
			p.model.Draft = "打开资料时仍保留的草稿"
			tester := ui.NewTester(workspaceStaticView(p), item.width, 850)
			settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
			p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "项目资料", BranchID: session.ActiveBranchID})
			settleResource(t, p, tester, func() bool { return !p.resources.loading })
			s := p.workspaceResourceSession()
			s.view.Width = 900
			s.view.Focused = true // Older saved views still open alongside the conversation.
			tester.Frame()
			panel, panelFound := tester.Find("Resource workspace")
			sidebar, _ := tester.Find("Session navigation")
			main, mainFound := tester.Find("Workspace main surface")
			if !panelFound || !mainFound || sidebar.W != item.wantSidebar || panel.W != item.wantPanel ||
				panel.X != main.X+main.W+workspaceRegionGap || panel.X+panel.W != float32(item.width)-workspaceWindowInset ||
				panel.Y+panel.H > 850-workspaceWindowInset || s.view.Width != 900 || p.layout.sidebarWidth != item.sidebar {
				t.Fatal("resource display lost its bounds or stored choice", panel, sidebar, s.view.Width)
			}
			composer, composerFound := tester.Find("Task composer")
			if !composerFound || composer.W < item.wantComposer || composer.X+composer.W+24 > panel.X+.5 {
				t.Fatal("split resource width squeezed the composer", composer, panel)
			}
			for _, label := range []string{"Message", "Add attachments", "Permission policy", "Agent and model", "Send"} {
				r, found := tester.Find(label)
				if !found || r.W <= 0 || r.X < composer.X || r.X+r.W > composer.X+composer.W+.5 || r.Y < composer.Y || r.Y+r.H > composer.Y+composer.H+.5 {
					t.Fatal("composer action escaped the usable split width", label, composer, r)
				}
			}
			back, backFound := tester.Find("Collapse resource workspace")
			if !backFound || back.X+back.W != float32(item.width)-workspaceWindowInset-b3RightSafe(ui.TitleBar{}) || back.Y+back.H/2 != b3Top(ui.TitleBar{})+workspaceHeaderHeight/2 {
				t.Fatal("resource view lost its constant return action", panel, back)
			}
			connectionClick(t, tester, "Collapse resource workspace")
			composer, composerFound = tester.Find("Task composer")
			if !composerFound || !s.view.Collapsed || p.model.Draft != "打开资料时仍保留的草稿" || p.selected != session.ID || p.Service.Runtime.HasActive() {
				t.Fatal("return to chat changed draft, session or execution", composer, p.selected)
			}
			connectionClick(t, tester, "Open resource workspace")
			if s.view.Collapsed || !p.workspaceResourcesVisible() {
				t.Fatal("page header could not restore collapsed resources")
			}
		})
	}
}

func TestWorkspaceOpeningFileAndGitKeepsChatAndHeaderActions(t *testing.T) {
	for _, bar := range []ui.TitleBar{{Height: 52, Left: 86}, {Height: 52, Right: 138}} {
		t.Run(fmt.Sprint(bar), func(t *testing.T) {
			p, session := resourcePageFixture(t)
			writeResourceFiles(t, session.Workspace, map[string]string{"main.go": "package main\n"})
			p.model.Draft = "打开资料后继续输入"
			tester := ui.NewTester(workspaceStaticView(p), 960, 680)
			tester.SetTitleBar(bar)
			settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
			checkSplit := func(resource string) {
				t.Helper()
				main, mainOK := tester.Find("Workspace main surface")
				panel, panelOK := tester.Find("Resource workspace")
				transcript, transcriptOK := tester.Find("Conversation transcript")
				composer, composerOK := tester.Find("Task composer")
				body, bodyOK := tester.Find(resource)
				if !mainOK || !panelOK || !transcriptOK || !composerOK || !bodyOK || panel.W < 300 || composer.W < 384 ||
					main.X+main.W+workspaceRegionGap != panel.X || transcript.X+transcript.W > panel.X ||
					body.X < panel.X || body.X+body.W > panel.X+panel.W ||
					p.model.Draft != "打开资料后继续输入" || p.selected != session.ID || p.pane != "" || p.trace.active {
					t.Fatal("opening a resource moved the conversation or hid its actions", resource, main, panel, transcript, composer, body)
				}
				for _, label := range []string{"Open resource tab", "Collapse resource workspace"} {
					button, found := tester.Find(label)
					if !found || button.W != workspaceIconControlSize || button.X < panel.X || button.X+button.W > 960-bar.Right {
						t.Fatal("resource toolbar clipped an action", label, panel, button)
					}
				}
				navHeader, _ := tester.Find("Sidebar tools")
				for _, label := range []string{"Search saved sessions", "New session", "Collapse session navigation"} {
					button, found := tester.Find(label)
					if !found || button.W != workspaceIconControlSize || button.X < max(navHeader.X, bar.Left) || button.X+button.W > navHeader.X+navHeader.W {
						t.Fatal("compact navigation clipped a toolbar action", label, navHeader, button)
					}
				}
				if actions, found := tester.Find("Current conversation actions"); !found || actions.X < main.X || actions.X+actions.W > main.X+main.W {
					t.Fatal("split layout clipped the conversation actions", main, actions)
				}
			}
			p.openWorkspacePath(filepath.Join(session.Workspace, "main.go"), func() bool { return p.selected == session.ID })
			settleResource(t, p, tester, func() bool {
				tab := p.workspaceActiveResource()
				return tab != nil && tab.Kind == "file" && !p.resources.loading
			})
			checkSplit("Project file preview")
			connectionClick(t, tester, "Collapse resource workspace")
			connectionClick(t, tester, "Open resource workspace")
			connectionClick(t, tester, "Open resource tab")
			if err := tester.ChooseMenuItem("Git 改动"); err != nil {
				t.Fatal(err)
			}
			checkSplit("Git review")
			if p.Service.Runtime.HasActive() {
				t.Fatal("opening resources started execution")
			}
		})
	}
}

func TestWorkspaceResourceSplitterDragAndViewportClampPreserveWidth(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := ui.NewTester(workspaceStaticView(p), 1600, 850)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, tester, "Open resource workspace")
	s := p.workspaceResourceSession()
	panel, panelOK := tester.Find("Resource workspace")
	edge, edgeOK := tester.Find("Resize resource workspace")
	if !panelOK || !edgeOK || panel.W != 432 || edge.X+edge.W != panel.X {
		t.Fatal("resource splitter must sit in the gap beside the default pane", edge, panel)
	}
	x, y := edge.X+edge.W/2, edge.Y+320
	tester.Press(x, y)
	tester.Move(x-40, y)
	tester.Move(x-80, y)
	tester.Release(x-80, y)
	if s.view.Width != 512 {
		t.Fatal("dragging did not follow the window-space pointer", s.view.Width)
	}
	tester.Key(0, ui.KeyRight)
	if s.view.Width != 496 {
		t.Fatal("focused splitter did not adjust with arrow key", s.view.Width)
	}
	version := s.changed
	tester.SetSize(960, 680)
	panel, _ = tester.Find("Resource workspace")
	if panel.W != 312 || s.view.Width != 496 || s.changed != version {
		t.Fatal("temporary compact geometry overwrote the saved preference", panel, s.view.Width, s.changed)
	}
	tester.SetSize(1600, 850)
	panel, _ = tester.Find("Resource workspace")
	if panel.W != 496 {
		t.Fatal("widening did not restore the preferred resource width", panel)
	}
	connectionClick(t, tester, "Resize resource workspace")
	tester.Key(0, ui.KeyHome)
	if s.view.Width != 0 {
		t.Fatal("Home did not restore the default resource width", s.view.Width)
	}
	connectionClick(t, tester, "Open resource tab")
	if err := tester.ChooseMenuItem("项目文件"); err != nil {
		t.Fatal(err)
	}
	panel, _ = tester.Find("Resource workspace")
	if panel.W != theme.SizePanel(false) || s.view.Width != 0 {
		t.Fatal("opening a file tab must not auto-widen the split", panel, s.view.Width)
	}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "browser", Title: "浏览器", BranchID: session.ActiveBranchID})
	tester.Frame()
	panel, _ = tester.Find("Resource workspace")
	if panel.W != theme.SizePanel(false) || s.view.Width != 0 {
		t.Fatal("switching away from an open file tab changed the split", panel, s.view.Width)
	}
	connectionClick(t, tester, "Select resource 项目文件")
	if after, _ := tester.Find("Resource workspace"); after != panel {
		t.Fatal("returning to the file tab changed the split", panel, after)
	}
	connectionClick(t, tester, "Close resource 项目文件")
	panel, _ = tester.Find("Resource workspace")
	if panel.W != theme.SizePanel(false) || s.view.Width != 0 {
		t.Fatal("closing the last file tab changed the split", panel, s.view.Width)
	}
}

func TestWorkspaceResourceMenuAndFeatureSwitchesPreserveExactBounds(t *testing.T) {
	p, _ := resourcePageFixture(t)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 900)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })

	// Open the right-hand empty launcher menu: default width stays at 432px and
	// never stretches beyond the 1440px viewport.
	connectionClick(t, tester, "Open resource workspace")
	s := p.workspaceResourceSession()
	basePanel, okPanel := tester.Find("Resource workspace")
	baseMain, okMain := tester.Find("Workspace main surface")
	baseEdge, okEdge := tester.Find("Resize resource workspace")
	if !okPanel || !okMain || !okEdge || basePanel.W != theme.SizePanel(false) || basePanel.X+basePanel.W > 1440 || s.view.Width != 0 {
		t.Fatalf("launcher opened with unexpected geometry: panel=%v main=%v edge=%v width=%v", basePanel, baseMain, baseEdge, s.view.Width)
	}

	assertUnchanged := func(step string, wantPanel, wantMain, wantEdge ui.Rect, wantSaved float32) {
		t.Helper()
		panel, okP := tester.Find("Resource workspace")
		main, okM := tester.Find("Workspace main surface")
		edge, okE := tester.Find("Resize resource workspace")
		if !okP || !okM || !okE || panel != wantPanel || main != wantMain || edge != wantEdge || s.view.Width != wantSaved {
			t.Fatalf("%s changed layout: panel=%v (want %v) main=%v (want %v) edge=%v (want %v) savedWidth=%v (want %v)",
				step, panel, wantPanel, main, wantMain, edge, wantEdge, s.view.Width, wantSaved)
		}
	}

	// Selecting features from the launcher / + menu must NEVER auto-resize the pane or window.
	connectionClick(t, tester, "项目文件")
	tester.Frame()
	assertUnchanged("launcher -> 项目文件", basePanel, baseMain, baseEdge, 0)

	for _, title := range []string{"Git 改动", "浏览器", "协作", "后台进程", "后台 Agent"} {
		connectionClick(t, tester, "Open resource tab")
		if err := tester.ChooseMenuItem(title); err != nil {
			t.Fatalf("choose %s: %v", title, err)
		}
		tester.Frame()
		assertUnchanged("menu -> "+title, basePanel, baseMain, baseEdge, 0)
	}

	// Switching back across opened feature tabs keeps identical bounds.
	for _, tab := range append([]hub.WorkspaceTab(nil), s.view.Tabs...) {
		p.activateWorkspaceResource(tab.ID)
		tester.Frame()
		assertUnchanged("tab -> "+tab.Title, basePanel, baseMain, baseEdge, 0)
	}

	// Only explicit user dragging changes the split width, and subsequent
	// feature switches/closures strictly preserve that user-chosen width.
	x, y := baseEdge.X+baseEdge.W/2, baseEdge.Y+200
	tester.Press(x, y)
	tester.Move(x-108, y)
	tester.Release(x-108, y)
	tester.Frame()
	customPanel, _ := tester.Find("Resource workspace")
	customMain, _ := tester.Find("Workspace main surface")
	customEdge, _ := tester.Find("Resize resource workspace")
	wantCustom := theme.SizePanel(false) + 108
	if customPanel.W != wantCustom || s.view.Width != wantCustom {
		t.Fatalf("user drag failed: panel=%v saved=%v want=%v", customPanel, s.view.Width, wantCustom)
	}
	for _, tab := range append([]hub.WorkspaceTab(nil), s.view.Tabs...) {
		p.activateWorkspaceResource(tab.ID)
		tester.Frame()
		assertUnchanged("custom tab -> "+tab.Title, customPanel, customMain, customEdge, wantCustom)
	}
	p.closeWorkspaceResource(s.view.Tabs[0].ID)
	tester.Frame()
	assertUnchanged("close first tab at custom width", customPanel, customMain, customEdge, wantCustom)
}

func TestWorkspaceSidebarSettingsReturnRetainsLayoutAndDraft(t *testing.T) {
	service := preferenceFixture(t)
	p := NewNativePage(service)
	p.model.Draft = "设置前的手稿"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.changeWorkspaceSidebar(348, true)
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyComma)
	settlePreferences(t, p, tester)
	connectionClick(t, tester, "Back to workspace")
	sidebar, found := tester.Find("Session navigation")
	if found || p.layout.sidebarWidth != 348 || !p.layout.sidebarCollapsed || p.model.Draft != "设置前的手稿" || service.Runtime.HasActive() {
		t.Fatal("Settings return reset the current layout or draft", sidebar, p.layout)
	}
}

func TestWorkspaceSidebarLayoutAndNavigationKeepActualExecutionOwner(t *testing.T) {
	service := preferenceFixture(t)
	owner := &settingsRunningEngine{entered: make(chan struct{}), release: make(chan struct{})}
	if err := service.Runtime.Register("alva", owner); err != nil {
		t.Fatal(err)
	}
	first, err := service.Create(t.Context(), "正在执行的会话", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := service.Create(t.Context(), "另一个会话", "")
	if err != nil {
		t.Fatal(err)
	}
	_, done, err := service.Runtime.Start(t.Context(), first.ID, "explicit local layout fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { close(owner.release); <-done }()
	select {
	case <-owner.entered:
	case <-time.After(time.Second):
		t.Fatal("local owner did not start")
	}
	identity, active := service.Runtime.ActiveExecution(first.ID)
	if !active {
		t.Fatal("started owner has no execution identity")
	}
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.selectSession(first.ID)
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == first.ID && !p.chat.Busy })
	p.model.Draft = "执行中会话的下一条草稿"
	connectionClick(t, tester, "Collapse session navigation")
	tester.Key(ui.Cmd, ui.KeyComma)
	settlePreferences(t, p, tester)
	connectionClick(t, tester, "Back to workspace")
	p.selectSession(other.ID)
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == other.ID && !p.chat.Busy })
	p.model.Draft = "另一个会话的草稿"
	p.selectSession(first.ID)
	waitWorkspace(t, p, tester, func() bool { return p.detail.Session.ID == first.ID && !p.chat.Busy })
	connectionClick(t, tester, "Expand session navigation")
	if err := tester.Click("Resize session navigation"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyRight)
	current, active := service.Runtime.ActiveExecution(first.ID)
	if !active || current != identity || owner.starts.Load() != 1 || owner.cancels.Load() != 0 || p.model.Draft != "执行中会话的下一条草稿" || p.layout.sidebarWidth != 236 {
		t.Fatal("layout/settings/session navigation changed the execution owner or draft", current, p.model.Draft, p.layout)
	}
}
