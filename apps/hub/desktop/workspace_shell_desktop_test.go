//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"image/color"
	"math"
	"path/filepath"
	"slices"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

func workspaceShellTester(page *NativePage, width, height int) *ui.Tester {
	return ui.NewTester(workspaceStaticView(page), width, height)
}

func TestWorkspaceHeaderShowsOnlyRightPanelOnHome(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	tester := workspaceShellTester(p, 1440, 960)
	header, _ := tester.Find("Workspace header")
	panel, panelOK := tester.Find("Open resource workspace")
	more, moreOK := tester.Find("Resource tab actions")
	title, titleOK := tester.Find("Workspace title 新任务")
	ear, earOK := tester.Find("Workspace ear")
	surface, _ := tester.Find("Workspace main surface")
	plus, plusOK := tester.Find("Quick open tab")
	if !earOK || ear.H != 30 || ear.Y != workspaceHeaderInset+tabTop || ear.X != surface.X || ear.Y+ear.H > surface.Y || title.Y+title.H/2 != header.Y+header.H/2 || !plusOK || plus.X != ear.X+ear.W+4 || plus.Y+plus.H/2 != header.Y+header.H/2 {
		t.Fatal("center tab controls cleanly above the main pane", ear, surface, plus)
	}
	if !panelOK || moreOK || !titleOK || panel.W != 28 || panel.H != 28 ||
		panel.X+panel.W != header.X+header.W-workspaceWindowInset || panel.Y != header.Y+4 || title.X != ear.X+10 {
		t.Fatal("closed right pane must leave only its own 28px opener", header, panel, more, title)
	}
	if _, ok := tester.Find("Inspector"); ok {
		t.Fatal("Inspector is still duplicated outside More")
	}
	if !tester.HasText("本地工作台") || tester.HasText("Smallraw") {
		t.Fatal("Footer substituted a sample or host identity for product mode")
	}
	if len(requests) != 0 || service.Runtime.HasActive() {
		t.Fatal("building the formal header executed a model")
	}
}

func TestWorkspaceWelcomeIsColdAndSuggestionsEditDraft(t *testing.T) {
	service, requests := fixture(t)
	page := NewNativePage(service)
	tester := workspaceShellTester(page, 1240, 850)
	if _, brandOK := tester.Find("Welcome brand"); brandOK {
		t.Fatal("purple welcome brand mark should be removed")
	}
	if !tester.HasText("今天，想完成什么？") {
		t.Fatalf("missing formal workspace welcome: %q", tester.Texts())
	}
	for _, removed := range []string{"理解这个项目", "整理资料", "检查代码"} {
		if tester.HasText(removed) {
			t.Fatalf("template suggestion %q should be removed from welcome", removed)
		}
	}
	rows, err := service.Store.ListSessions(context.Background(), 128)
	if err != nil || len(rows) != 0 || service.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("welcome created a session or executed a model")
	}
}

func TestWorkspaceWelcomeUsesCanonicalHeadingGhostAndInsets(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, width := range []int{960, 1240, 1440} {
			t.Run(fmt.Sprintf("dark=%v/width=%d", dark, width), func(t *testing.T) {
				service, _ := fixture(t)
				page := NewNativePage(service)
				tester := workspaceShellTester(page, width, 960)
				tester.SetDark(dark)
				heading, headingOK := tester.Find("今天，想完成什么？")
				composer, composerOK := tester.Find("Task composer")
				message, messageOK := tester.Find("Message")
				add, addOK := tester.Find("Add attachments")
				near := func(a, b float32) bool { return math.Abs(float64(a-b)) < .5 }
				if !headingOK || !composerOK || !messageOK || !addOK || !near(heading.H, 34) || composer.W > 640.5 {
					t.Fatal("centered welcome heading or editor geometry changed", heading, composer)
				}
				if !near(composer.Y-heading.Y-heading.H, 16) {
					t.Fatal("centered welcome gap changed", heading, composer)
				}
				if message.X-composer.X < 10 || message.Y-composer.Y < 10 || composer.Y+composer.H-add.Y-add.H < 6 {
					t.Fatal("inside border consumed the composer content inset", composer, message, add)
				}
				search, searchOK := tester.Find("Search saved sessions")
				automations, automationsOK := tester.Find("Switch to 自动化值守")
				if !searchOK || !automationsOK || automations.Y <= search.Y || !tester.HasText("自动化") || tester.HasText("伙伴与群聊") {
					t.Fatal("sidebar order or real destination label differs from the design", search, automations)
				}
				if err := tester.Click("Message"); err != nil {
					t.Fatal(err)
				}
				caret, active := tester.TextCaret()
				if !active || caret.X-composer.X < 10 || caret.Y-composer.Y < 10 {
					t.Fatal("empty draft caret lost composer inset", composer, caret)
				}
			})
		}
	}
}

func TestWorkspacePrivateLocationKeepsInternalIdentityOutOfHeader(t *testing.T) {
	service, _ := fixture(t)
	page := NewNativePage(service)
	private := filepath.Join(service.DataDirectory, "workspaces", "workspace-private-id")
	page.workspace = private
	if got := page.workspaceLocation(); got != "私有工作区" {
		t.Fatal("private workspace exposed its storage identity", got)
	}
	page.workspace = filepath.Join(service.DataDirectory, "projects", "workspace-user-project")
	if got := page.workspaceLocation(); got != "workspace-user-project" {
		t.Fatal("user-selected project was relabeled as private", got)
	}
	page.selected = "session"
	page.detail.Session = hub.Session{ID: "session", Title: "实际任务", Workspace: private}
	tester := workspaceShellTester(page, 1240, 850)
	if tester.HasText("workspace-private-id") {
		t.Fatal("actual session header exposed its private storage identity")
	}
	if _, ok := tester.Find("Workspace title 实际任务"); !ok {
		t.Fatal("session header lost its single visible title")
	}
}

func TestWorkspaceConversationKeepsCanonicalReadingWidth(t *testing.T) {
	service, _ := fixture(t)
	for _, width := range []int{960, 1240, 1440} {
		page := NewNativePage(service)
		page.selected = "session"
		page.detail.Session = hub.Session{ID: "session", Title: "真实任务"}
		tester := ui.NewTester(workspaceStaticView(page), width, 850)
		composer, ok := tester.Find("Task composer")
		// The saved default centers an 820px column within the 24px reading gutters.
		mainX := workspaceWindowInset + workspaceSidebarWidth + workspaceRegionGap
		panelWidth := float32(width) - mainX - workspaceWindowInset
		available := panelWidth - 48
		reading := min(float32(820), available)
		composerLeft := mainX + (panelWidth-reading)/2
		if !ok || math.Abs(float64(composer.W-reading)) > .1 || math.Abs(float64(composer.X-composerLeft)) > .1 {
			t.Fatal("conversation composer escaped the shared 820px reading column", width, composer)
		}
		history, historyOK := tester.Find("Message history")
		if !historyOK || math.Abs(float64(history.W-panelWidth)) > .1 || math.Abs(float64(history.X-mainX)) > .1 || width == 1440 && history.W <= composer.W {
			t.Fatal("reading width must not shrink the transcript scroll viewport", width, history, composer)
		}
	}
}

func TestWorkspaceSidebarKeepsGeometryAndFooter(t *testing.T) {
	service, _ := fixture(t)
	for _, size := range []struct{ width, height int }{{1240, 850}, {1000, 720}} {
		page := NewNativePage(service)
		for i := 0; i < 64; i++ {
			page.sessions = append(page.sessions, hub.Session{ID: string(rune('A' + i)), Title: "需要完整保留的长会话标题与项目上下文"})
		}
		tester := workspaceShellTester(page, size.width, size.height)
		sidebar, ok := tester.Find("Session navigation")
		if !ok || sidebar.X != workspaceWindowInset || sidebar.Y != workspaceTitleBarHeight || sidebar.W != workspaceSidebarWidth || sidebar.H != float32(size.height)-workspaceTitleBarHeight-workspaceWindowInset {
			t.Fatalf("sidebar geometry = %+v, present=%v", sidebar, ok)
		}
		newTask, ok := tester.Find("New session")
		if !ok || newTask.W != 28 || newTask.H != 28 || newTask.X != 160 || newTask.Y != workspaceHeaderInset+(workspaceHeaderHeight-28)/2 {
			t.Fatalf("new task should remain the 28px sidebar tool: %+v", newTask)
		}
		settings, ok := tester.Find("Open settings")
		if !ok || settings.Y < float32(size.height)-72 || settings.Y+settings.H > float32(size.height) || settings.W != 28 {
			t.Fatalf("footer escaped the viewport: settings=%+v", settings)
		}
		workbench, workbenchOK := tester.Find("Workbench actions")
		avatar, avatarOK := tester.Find("Local mode avatar")
		_, menuOK := tester.AccessByRole(ui.RoleMenuButton, "Workbench actions")
		if !workbenchOK || !avatarOK || !menuOK || workbench.Y != settings.Y || workbench.H != 28 || avatar != (ui.Rect{X: workbench.X, Y: workbench.Y, W: 28, H: 28}) {
			t.Fatal("workbench menu lost its role or aligned footer geometry", workbench, avatar, settings)
		}
		header, headerOK := tester.Find("Workspace header")
		composer, composerOK := tester.Find("Task composer")
		if !headerOK || header.X != workspaceWindowInset+workspaceSidebarWidth+workspaceRegionGap || header.Y != workspaceHeaderInset || header.H != 36 || !composerOK || composer.H > 128 || composer.W > 760 || composer.X < sidebar.X+sidebar.W+workspaceRegionGap+24 || composer.X+composer.W > float32(size.width)-workspaceWindowInset {
			t.Fatalf("centered welcome escaped its content area: header=%+v composer=%+v", header, composer)
		}
		t.Logf("%dx%d: header=%+v composer=%+v", size.width, size.height, header, composer)
		for _, label := range []string{"Message", "Add attachments", "Permission policy", "Agent and model", "Send"} {
			box, found := tester.Find(label)
			if !found || box.X < sidebar.X+sidebar.W+workspaceRegionGap || box.X+box.W > float32(size.width)-workspaceWindowInset || box.Y < header.Y+header.H || box.Y+box.H > float32(size.height)-workspaceWindowInset {
				t.Fatalf("%s escaped the welcome viewport: %+v", label, box)
			}
		}
		if tester.HasText("Product sessions and native execution records") || tester.HasText("No old Rust data") {
			t.Fatal("engineering explanations returned to the product navigation")
		}
	}
}

// The floating main pane casts a faint shadow outside its rounded corners.
// No part of the lighter surface or its border should spill into this area.
func workspaceCanvasOrShadow(pixel, canvas color.RGBA) bool {
	dimmed := func(got, base uint8) bool { return got <= base && base-got <= 2 }
	return pixel.A == canvas.A && dimmed(pixel.R, canvas.R) && dimmed(pixel.G, canvas.G) && dimmed(pixel.B, canvas.B)
}

func TestWorkspaceFormalShellAndWelcomeBrandMatchSavedNativeLayout(t *testing.T) {
	for _, dark := range []bool{false, true} {
		service, _ := fixture(t)
		page := NewNativePage(service)
		tester := workspaceShellTester(page, 1440, 960)
		tester.SetDark(dark)
		main, mainOK := tester.Find("Workspace main surface")
		sidebar, sidebarOK := tester.Find("Session navigation")
		if _, brandOK := tester.Find("Welcome brand"); brandOK {
			t.Fatal("welcome brand mark should be removed")
		}
		heading, _ := tester.Find("今天，想完成什么？")
		composer, _ := tester.Find("Task composer")
		mainX := workspaceWindowInset + workspaceSidebarWidth + workspaceRegionGap
		if !mainOK || !sidebarOK || main != (ui.Rect{X: mainX, Y: workspaceTitleBarHeight, W: 1440 - mainX - workspaceWindowInset, H: 960 - workspaceTitleBarHeight - workspaceWindowInset}) || sidebar != (ui.Rect{X: workspaceWindowInset, Y: workspaceTitleBarHeight, W: 220, H: 960 - workspaceTitleBarHeight - workspaceWindowInset}) {
			t.Fatal("formal outer padding/gap and fill surface changed", main, sidebar)
		}
		if math.Abs(float64(heading.X+heading.W/2-composer.X-composer.W/2)) > .5 || math.Abs(float64(composer.Y-heading.Y-heading.H-16)) > .5 {
			t.Fatal("centered welcome title should align cleanly above the editor", heading, composer)
		}
		ear, _ := tester.Find("Workspace ear")
		pixels := tester.Image()
		canvas := pixels.RGBAAt(0, 0)
		surface := pixels.RGBAAt(600, 100)
		if surface == canvas ||
			!workspaceCanvasOrShadow(pixels.RGBAAt(int(main.X)+2, int(main.Y)+2), canvas) ||
			!workspaceCanvasOrShadow(pixels.RGBAAt(int(ear.X+ear.W+2), int(main.Y)-2), canvas) ||
			!workspaceCanvasOrShadow(pixels.RGBAAt(int(main.X+main.W)-2, int(main.Y)+2), canvas) ||
			pixels.RGBAAt(int(ear.X+ear.W/2), int(ear.Y)+2) != surface ||
			pixels.RGBAAt(int(main.X)+10, 80) != surface || pixels.RGBAAt(600, int(main.Y)+2) != surface {
			t.Fatal("main surface and floating tab must keep clean rounded corners", dark, canvas, surface)
		}
		saveChatScreenshot(t, tester, fmt.Sprintf("welcome-dark=%v.png", dark))
	}
}

func TestWorkspaceHeaderMenuUsesSupportedDestinations(t *testing.T) {
	service, requests := fixture(t)
	session, err := service.Create(context.Background(), "真实会话", "")
	if err != nil {
		t.Fatal(err)
	}
	page := NewNativePage(service)
	page.selected = session.ID
	page.detail, err = service.Store.Detail(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	tester := workspaceShellTester(page, 1240, 850)
	if !tester.HasText("真实会话") || tester.HasText("会话设置") {
		t.Fatal("header did not retain the actual title or exposed the advanced controls outside their menu")
	}
	if err := workspaceTestOpenConversationMenu(tester); err != nil {
		t.Fatal(err)
	}
	items := tester.Menu()
	for _, label := range []string{"等待中的任务", "路由与故障切换", "交接记录", "媒体资料", "交接给智能体", "最新消息"} {
		if !slices.Contains(items, label) {
			t.Fatalf("missing real destination %q in %q", label, items)
		}
	}
	for _, label := range []string{"对话", "执行过程", "协作", "自动化", "Inspector", "会话设置", "应用设置", "项目技能", "伙伴与群聊", "模型与连接", "新窗口", "开发者", "Git 改动", "关闭当前标签"} {
		if slices.Contains(items, label) {
			t.Fatalf("redundant or unsupported destination %q should not be in more menu", label)
		}
	}
	if err := tester.ChooseMenuItem("交接记录"); err != nil {
		t.Fatal(err)
	}
	if page.handoffs == nil || page.pane != "" || service.Runtime.HasActive() || len(requests) != 0 {
		t.Fatal("opening the handoff dialog executed or navigated to another destination")
	}
	if page.workspaceResourcesVisible() {
		t.Fatal("session actions opened the resource pane")
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	page.model.Draft = "retain the conversation draft"
	if err := workspaceTestSettingsCategory(tester, "Plugins and tools"); err != nil {
		t.Fatal(err)
	}
	awaitSettingsForm(t, tester, page)
	if !page.settingsForm.view.App || page.settingsForm.view.SessionID != session.ID {
		t.Fatal("application settings lost the selected task's override controls", page.settingsForm.view)
	}
	for _, action := range []string{"Use session-only settings for this task", "Confirm override"} {
		if err := tester.Click(action); err != nil {
			t.Fatal(err)
		}
	}
	awaitSettingsForm(t, tester, page)
	app, err := service.Settings.Load(t.Context(), product.SettingsScope{App: true})
	if err != nil || !app.App || app.Override || page.settingsForm.view.App || !page.settingsForm.view.Override {
		t.Fatal("explicit task override did not stay on the selected session", page.settingsForm.view, app, err)
	}
	if err := tester.Click("Back to workspace"); err != nil {
		t.Fatal(err)
	}
	if page.selected != session.ID || page.handoffs != nil || page.pane != "" || page.model.Draft != "retain the conversation draft" || service.Runtime.HasActive() {
		t.Fatal("returning from application settings changed the originating conversation", page.selected, page.pane, page.model.Draft)
	}
}

func TestWorkspaceHeaderMenuRejectsChoiceAfterConversationReselection(t *testing.T) {
	service, _ := fixture(t)
	session, err := service.Create(t.Context(), "reselected conversation", "")
	if err != nil {
		t.Fatal(err)
	}
	page := NewNativePage(service)
	page.selected = session.ID
	page.detail, err = service.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	tester := workspaceShellTester(page, 1240, 850)
	if err := workspaceTestOpenConversationMenu(tester); err != nil {
		t.Fatal(err)
	}
	page.selectSession(session.ID)
	if err := tester.ChooseMenuItem("交接记录"); err != nil {
		t.Fatal(err)
	}
	if page.handoffs != nil || page.pane != "" || page.selected != session.ID {
		t.Fatal("menu choice from the previous selection changed the new view", page.pane, page.selected)
	}
	waitWorkspace(t, page, tester, func() bool { return !page.polling })
	if err := workspaceTestMenu(tester, "交接记录"); err != nil || page.handoffs == nil || page.pane != "" {
		t.Fatal("current selection could not open its own handoff pane", page.pane, err)
	}
}

func TestSessionPaneBackReturnsToItsConversationOrTrace(t *testing.T) {
	for _, pane := range []struct{ menu, id string }{
		{"等待中的任务", "waits"}, {"路由与故障切换", "routing"},
		{"媒体资料", "media"}, {"协作", "team"}, {"自动化", "automations"},
	} {
		t.Run(pane.id, func(t *testing.T) {
			p, _, _ := transcriptPageFixture(t, false, false)
			session := p.selected
			p.model.Draft = "未发送的消息"
			tester := workspaceShellTester(p, 960, 680)
			for _, trace := range []bool{false, true} {
				back := "返回对话"
				if trace {
					openTraceView(t, tester, p)
					settleTrace(t, tester, p)
				}
				window, selectedStep := p.trace.window, p.trace.selected
				switch pane.id {
				case "team":
					p.openTeam()
					tester.Frame()
				case "automations":
					p.openAutomations()
					tester.Frame()
				default:
					if err := workspaceTestMenu(tester, pane.menu); err != nil {
						t.Fatal(err)
					}
				}
				settlePage(t, tester, p)
				if _, found := tester.Find(back); !found || p.pane != pane.id {
					t.Fatal("missing return control in", p.pane, back)
				}
				if trace {
					tester.Key(0, ui.KeyEscape)
				} else {
					connectionClick(t, tester, back)
				}
				tester.Frame()
				if p.pane != "" || p.trace.active != trace || p.selected != session || p.model.Draft != "未发送的消息" {
					t.Fatal("return changed the view, session or draft", p.pane, p.trace.active)
				}
				if trace {
					if _, ok := tester.Find("Execution trace"); !ok || p.trace.window != window || p.trace.selected != selectedStep {
						t.Fatal("lost the original trace or its selected step")
					}
				} else if !tester.HasText("User paragraph") {
					t.Fatal("missing original conversation")
				}
				if !tester.Focused("Current conversation actions") {
					t.Fatal("focus did not return to the menu that opened the pane")
				}
			}
		})
	}
}

func TestSessionPaneEscapeClosesDialogFirstAndKeepsReadingPosition(t *testing.T) {
	p, tester, _ := transcriptScrollPage(t, 40)
	wheelTranscript(t, tester, -240, func() bool {
		first, last := p.chat.VisibleRows()
		return last >= first && first > 0 && first < len(p.model.Messages)-20 && !p.chat.AtEnd()
	})
	first, last := p.chat.VisibleRows()
	var anchor string
	var before ui.Rect
	for _, row := range p.model.Messages[first : last+1] {
		if rect, ok := tester.Find(row.Text); ok && rect.H > 10 {
			anchor, before = row.Text, rect
			break
		}
	}
	if anchor == "" {
		t.Fatal("missing visible reading anchor")
	}
	if err := workspaceTestMenu(tester, "路由与故障切换"); err != nil {
		t.Fatal(err)
	}
	if err := workspaceTestMenu(tester, "交接记录"); err != nil || p.handoffs == nil {
		t.Fatal("handoff dialog did not open", err)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.handoffs != nil || p.pane != "routing" {
		t.Fatal("Escape closed the pane behind its dialog")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	after, found := tester.Find(anchor)
	if p.pane != "" || !found || before.Y != after.Y || p.chat.AtEnd() {
		t.Fatal("return lost the original reading position", anchor, before, after)
	}
}

func TestSessionPaneBackWhileWaitActionFinishes(t *testing.T) {
	p, _, _ := transcriptPageFixture(t, false, false)
	tester := workspaceShellTester(p, 960, 680)
	if err := workspaceTestMenu(tester, "等待中的任务"); err != nil {
		t.Fatal(err)
	}
	settlePage(t, tester, p)
	release := make(chan struct{})
	p.waitAction(func(string) error {
		select {
		case <-release:
			return nil
		case <-t.Context().Done():
			return t.Context().Err()
		}
	})
	connectionClick(t, tester, "返回对话")
	close(release)
	settlePage(t, tester, p)
	if p.pane != "" || !tester.HasText("User paragraph") {
		t.Fatal("completed action reopened the dismissed wait pane")
	}
}
