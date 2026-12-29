//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"math"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func requireSettingsHelp(t *testing.T, tester *ui.Tester, label, text string) {
	t.Helper()
	if tester.HasText(text) {
		t.Fatalf("help for %q is visible before hover", label)
	}
	box, ok := tester.Find(label)
	if !ok || box.W <= 0 || box.H <= 0 {
		t.Fatalf("missing help anchor %q", label)
	}
	tester.Move(box.X+box.W/2, box.Y+box.H/2)
	tester.Advance(700 * time.Millisecond)
	if !tester.HasText(text) {
		t.Fatalf("hover did not reveal the help for %q: %q", label, tester.Texts())
	}
	tester.Move(0, 0)
}

func TestWorkspaceSettingsScopedCategorySelectsExistingOwnerAndUsesRealPolicy(t *testing.T) {
	service := preferenceFixture(t)
	owner, err := service.Create(t.Context(), "Existing settings owner", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.model.Draft = "home draft remains local"
	p.acceptWorkspaceHomePermission(hub.PermissionFull)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	openPreferencePage(t, p, tester)
	connectionClick(t, tester, "Permissions and security")
	if p.pane != "settings-security" || !tester.HasText("尚未选择任务") {
		t.Fatal("session-scoped security pretended to have an owner")
	}
	connectionClick(t, tester, "Choose settings session")
	settleWorkspaceNavigation(t, p, tester)
	if len(p.settingsScope.page.Sessions) != 1 || p.selected != "" {
		t.Fatal("opening chooser changed scope before explicit selection")
	}
	connectionClick(t, tester, "Select scope session "+owner.ID)
	settleWorkspaceNavigation(t, p, tester)
	if p.pane != "settings-scope" || p.detail.Session.ID != owner.ID || p.drafts[""] != "home draft remains local" {
		t.Fatal("scope selection lost its draft or skipped the explicit open step")
	}
	p.loadWorkspaceScopeSessions(hub.SessionCursor{})
	if p.workspaceScopeReady() || p.selected != owner.ID {
		t.Fatal("refresh kept Open bound to an old row or silently switched the workspace")
	}
	settleWorkspaceNavigation(t, p, tester)
	connectionClick(t, tester, "Select scope session "+owner.ID)
	settleWorkspaceNavigation(t, p, tester)
	connectionClick(t, tester, "Open selected scope")
	if p.pane != "settings-security" {
		t.Fatal("explicit scope open did not return to its category")
	}
	connectionClick(t, tester, "Settings permission policy")
	clickComposerMenuItem(t, tester, 1) // 自动审批; the default rows above show the same titles
	settleWorkspaceNavigation(t, p, tester)
	settings, err := service.Store.Settings(t.Context(), owner.ID)
	if err != nil || settings.PermissionPolicy != hub.PermissionAuto || p.permissionPolicies[""] != hub.PermissionFull || service.Runtime.HasActive() {
		t.Fatal("Settings policy did not use the selected real owner or changed home policy", settings, err)
	}
	rows, err := service.Store.ListSessions(t.Context(), 10)
	if err != nil || len(rows) != 1 {
		t.Fatal("scope chooser created another session", rows, err)
	}
}

func TestWorkspaceHomePanelChooserRequiresExplicitExistingScope(t *testing.T) {
	source, owner := resourcePageFixture(t)
	p := NewNativePage(source.Service)
	p.model.Draft = "unsubmitted home draft"
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	connectionClick(t, tester, "Open resource workspace")
	settleWorkspaceNavigation(t, p, tester)
	if p.pane != "" || p.selected != "" || !p.workspaceResourcesVisible() || !tester.HasText("选择任务") || tester.HasText("选择任务后查看资料") {
		t.Fatal("home opener navigated or selected a task instead of revealing an empty pane")
	}
	connectionClick(t, tester, "选择任务")
	settleWorkspaceNavigation(t, p, tester)
	if p.pane != "workspace-scope" || p.selected != "" || p.workspaceResourcesVisible() {
		t.Fatal("explicit task chooser selected a session implicitly")
	}
	connectionClick(t, tester, "Select scope session "+owner.ID)
	settleWorkspaceNavigation(t, p, tester)
	if p.selected != owner.ID || !p.workspaceScopeReady() || p.workspaceResourcesVisible() {
		t.Fatal("selection did not wait for actual detail or opened the resource without confirmation")
	}
	connectionClick(t, tester, "Open selected scope")
	settleResource(t, p, tester, func() bool { return p.workspaceResourcesVisible() })
	if p.pane != "" || p.drafts[""] != "unsubmitted home draft" || p.Service.Runtime.HasActive() {
		t.Fatal("opening existing resources changed the home draft or execution")
	}
	rows, err := p.Service.Store.ListSessions(t.Context(), 10)
	if err != nil || len(rows) != 1 {
		t.Fatal("Panel chooser created an empty session", rows, err)
	}
}

func switchSettingsCategory(t *testing.T, tester *ui.Tester) {
	t.Helper()
	// A build without the separately developed Developer feature has only
	// General. Every category actually present must retain the same origin.
	if _, ok := tester.Find("Developer options"); ok {
		if err := tester.Click("Developer options"); err != nil {
			t.Fatal(err)
		}
		if err := tester.Click("General settings"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWorkspaceSettingsReturnKeepsOriginalPaneAndDrafts(t *testing.T) {
	for _, pane := range []string{"home", "chat", "inspector"} {
		t.Run(pane, func(t *testing.T) {
			service := preferenceFixture(t)
			page := NewNativePage(service)
			if pane != "home" {
				session, err := service.Create(t.Context(), "Original task", "")
				if err != nil {
					t.Fatal(err)
				}
				page.selected = session.ID
				page.detail, err = service.Store.Detail(t.Context(), session.ID)
				if err != nil {
					t.Fatal(err)
				}
				page.applyDetail()
			}
			if pane == "inspector" {
				page.pane = "inspector"
			}
			page.model.Draft = "继续编辑的任务草稿"
			page.inspectQuery, page.inspectLoadedQuery, page.inspectGroup = "draft search", "saved search", "Tools"
			page.inspectBranch, page.inspectURI, page.inspectCursor = "retained-branch", "context://record", 39
			page.inspectPage = product.InspectorPage{NativeID: "retained-child", HighWater: 100, Next: 45, HasMore: true}
			page.inspectPath = []product.ChildHop{{LinkSequence: 17}}
			page.inspectAfter = []uint64{0, 19}
			page.inspectFrames = []InspectorFrame{{Cursor: 19, Query: "parent search"}}
			wantPane, wantID, wantPage := page.pane, page.selected, page.inspectPage
			wantPath, wantAfter, wantFrames := page.inspectPath, page.inspectAfter, page.inspectFrames
			tester, _ := preferenceTester(page)
			openPreferencePage(t, page, tester)
			base := page.preferences.base
			choosePreference(t, tester, "Color theme", "dark")
			switchSettingsCategory(t, tester)
			if err := tester.Click("Back to workspace"); err != nil {
				t.Fatal(err)
			}
			if page.pane != wantPane || page.selected != wantID || page.model.Draft != "继续编辑的任务草稿" || page.preferences.theme != "dark" || page.preferences.base != base {
				t.Fatal("Settings return changed its origin or discarded an unsaved draft", page.pane, page.selected, page.preferences)
			}
			if !reflect.DeepEqual(page.inspectPage, wantPage) || !reflect.DeepEqual(page.inspectPath, wantPath) || !reflect.DeepEqual(page.inspectAfter, wantAfter) || !reflect.DeepEqual(page.inspectFrames, wantFrames) || page.inspectCursor != 39 || page.inspectGroup != "Tools" || page.inspectURI != "context://record" || page.inspectQuery != "draft search" || page.inspectLoadedQuery != "saved search" {
				t.Fatal("return reconstructed Inspector instead of retaining its existing view")
			}
			if service.Preferences.Snapshot() != base || service.Runtime.HasActive() {
				t.Fatal("navigation saved preferences or started execution")
			}
			rows, err := service.Store.ListSessions(t.Context(), 10)
			wantRows := 1
			if pane == "home" {
				wantRows = 0
			}
			if err != nil || len(rows) != wantRows {
				t.Fatal("Settings navigation created another task", rows, err)
			}
		})
	}
}

func TestWorkspaceSettingsBackStaysInMainHeader(t *testing.T) {
	service := preferenceFixture(t)
	for _, size := range []struct{ width, height int }{{1240, 850}, {1000, 720}} {
		page := NewNativePage(service)
		tester := ui.NewTester(workspaceStaticView(page), size.width, size.height)
		openPreferencePage(t, page, tester)
		check := func() {
			t.Helper()
			back, ok := tester.Find("Back to workspace")
			nav, navOK := tester.Find("Settings navigation")
			title, titleOK := tester.Find("设置")
			header, headerOK := tester.Find("Settings header")
			navWidth := float32(208)
			if size.width == 1000 {
				navWidth = 176
			}
			if !ok || !navOK || !titleOK || !headerOK || nav.X != workspaceWindowInset || nav.Y != workspaceTitleBarHeight || nav.W != navWidth ||
				header.X != nav.X+navWidth+workspaceRegionGap || header.Y != workspaceHeaderInset || header.H != 36 || back.X != header.X+workspaceWindowInset || back.Y != header.Y+2 || back.H != 32 ||
				title.X != workspaceWindowInset*2 || title.Y != header.Y+(header.H-title.H)/2 || title.H != 21 || back.X < nav.X+nav.W+workspaceRegionGap {
				t.Fatal("shared Back is not in the main header beside the compact settings navigation", back, nav, title, header)
			}
			if !tester.HasText("返回工作台") || tester.HasText("Back to conversation") || tester.HasText("权限设置") {
				t.Fatal("Settings omitted its shared return", tester.Texts())
			}
			for _, category := range []string{"通用", "模型与连接", "权限与安全", "规则与 Skills", "插件与工具", "数据与存储", "本机 API", "开发者"} {
				if !tester.HasText(category) {
					t.Fatal("formal Settings category missing", category)
				}
			}
			for _, group := range []string{"核心设置", "能力与数据", "高级"} {
				if _, ok := tester.AccessByRole(ui.RoleHeading, group); !ok {
					t.Fatal("settings navigation group is missing", group)
				}
			}
		}
		check()
		switchSettingsCategory(t, tester)
		check()
	}
}

func TestWorkspaceSettingsNavigationSpacingAndShortScroll(t *testing.T) {
	page := NewNativePage(preferenceFixture(t))
	tester := ui.NewTester(workspaceStaticView(page), 960, 680)
	tester.SetTitleBar(ui.TitleBar{Height: 52, Left: 86})
	openPreferencePage(t, page, tester)
	find := func(label string) ui.Rect {
		t.Helper()
		box, ok := tester.Find(label)
		if !ok {
			t.Fatalf("missing %q", label)
		}
		return box
	}
	viewport := find("Settings categories")
	previousBottom, groupGap := viewport.Y, float32(20)
	for _, group := range []struct {
		title string
		rows  []string
	}{
		{"核心设置", []string{"General settings", "Models and connections", "Permissions and security"}},
		{"能力与数据", []string{"Rules and Skills", "Plugins and tools", "Data and storage"}},
		{"高级", []string{"Remote and mobile access", "Gateway settings", "Developer options"}},
	} {
		header := find(group.title)
		if header.Y-previousBottom != groupGap {
			t.Fatalf("unexpected spacing before %q: top=%v previous bottom=%v", group.title, header.Y, previousBottom)
		}
		groupGap = 24
		nextY := header.Y + header.H + 8
		for _, label := range group.rows {
			row := find(label)
			if row.Y != nextY || row.H != 32 || row.Y+row.H > viewport.Y+viewport.H {
				t.Fatalf("unexpected navigation target %q: %+v, want top=%v height=32 within %+v", label, row, nextY, viewport)
			}
			previousBottom = row.Y + row.H
			nextY = previousBottom + 4
		}
	}
	tester.SetSize(960, 352)
	tester.Frame()
	viewport = find("Settings categories")
	toolbar := find("Settings navigation header")
	tester.Scroll(viewport.X+viewport.W/2, viewport.Y+viewport.H/2, 0, 10000)
	developer := find("Developer options")
	if developer.Y < viewport.Y || developer.Y+developer.H > viewport.Y+viewport.H || toolbar != find("Settings navigation header") {
		t.Fatalf("short navigation did not scroll independently: row=%+v viewport=%+v toolbar=%+v", developer, viewport, toolbar)
	}
	if err := tester.Click("Developer options"); err != nil || page.pane != "developer" {
		t.Fatalf("developer row was unreachable after scrolling: pane=%q err=%v", page.pane, err)
	}
}

func TestWorkspaceSettingsCategoryHoverAndSelectionFillRow(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			page := NewNativePage(preferenceFixture(t))
			tester := ui.NewTester(workspaceStaticView(page), 960, 680)
			tester.SetDark(dark)
			openPreferencePage(t, page, tester)
			active, ok := tester.AccessByRole(ui.RoleButton, "General settings")
			if !ok || active.Current != ui.CurrentPage {
				t.Fatal("the active settings category is not exposed as the current page", active)
			}
			row, ok := tester.Find("Gateway settings")
			if !ok || row.W < 150 || row.H != 32 {
				t.Fatal("the compact category row does not reserve its full target", row)
			}
			x, y := row.X+row.W-6, row.Y+row.H/2
			idle := tester.Image().RGBAAt(int(x), int(y))
			tester.Move(x, y)
			hovered := tester.Image().RGBAAt(int(x), int(y))
			if idle == hovered {
				t.Fatal("category hover is invisible over the navigation surface", idle)
			}
			tester.ClickAt(x, y)
			tester.Move(row.X+row.W+6, y)
			selected := tester.Image().RGBAAt(int(x), int(y))
			active, ok = tester.AccessByRole(ui.RoleButton, "Gateway settings")
			if page.pane != "gateway" || !ok || active.Current != ui.CurrentPage || selected == idle || selected == hovered {
				t.Fatal("the row edge did not activate and keep the category selected", page.pane, active, selected)
			}
		})
	}
}

type settingsPlayback struct {
	entered, release chan struct{}
	complete         atomic.Bool
}

func (p *settingsPlayback) Close(ctx context.Context) error {
	close(p.entered)
	select {
	case <-p.release:
		p.complete.Store(true)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (p *settingsPlayback) CleanupComplete() bool { return p.complete.Load() }

func TestWorkspaceSettingsMediaReturnRestoresIndexWithoutBodyOrPlayback(t *testing.T) {
	service := preferenceFixture(t)
	session, err := service.Create(t.Context(), "Media task", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first.wav", "second.wav"} {
		if _, err = service.UploadReader(t.Context(), session.ID, name, bytes.NewReader(canonicalTestWAV())); err != nil {
			t.Fatal(err)
		}
	}
	page := NewNativePage(service)
	page.selected = session.ID
	page.detail, err = service.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	page.applyDetail()
	tester, _ := preferenceTester(page)
	page.openMedia()
	settlePage(t, tester, page)
	if len(page.media.Page.Entries) != 2 {
		t.Fatal("fixture did not load the original metadata index", page.problem)
	}
	page.loadMedia(page.media.Page.Entries[0].Sequence, page.media.Page.HighWater)
	settlePage(t, tester, page)
	if len(page.media.Page.Entries) != 1 {
		t.Fatal("fixture did not retain a later metadata page", page.problem)
	}
	page.media.Back = []uint64{0}
	branch, cursor, highWater, entryID := page.media.Branch, page.media.Cursor, page.media.Page.HighWater, page.media.Page.Entries[0].Info.ID
	page.media.JSON, page.media.PreviewBytes = "private media body", 123
	page.media.Bitmap = ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	player := &settingsPlayback{entered: make(chan struct{}), release: make(chan struct{})}
	page.player, page.playerBusy = player, true
	var release sync.Once
	defer release.Do(func() { close(player.release) })
	openPreferencePage(t, page, tester)
	select {
	case <-player.entered:
	case <-time.After(time.Second):
		t.Fatal("leaving media did not ask its playback owner to join")
	}
	if page.media.Bitmap != nil || page.media.JSON != "" || page.media.PreviewBytes != 0 || page.player != player || !page.playerBusy || !page.playerStopping || player.CleanupComplete() {
		t.Fatal("hidden media body survived or playback cleanup was acknowledged early")
	}
	switchSettingsCategory(t, tester)
	if err = tester.Click("Back to workspace"); err != nil {
		t.Fatal(err)
	}
	settlePage(t, tester, page)
	if page.pane != "media" || page.media.Branch != branch || page.media.Mode != "sources" || page.media.Cursor != cursor || page.media.Page.HighWater != highWater || len(page.media.Page.Entries) != 1 || page.media.Page.Entries[0].Info.ID != entryID || !reflect.DeepEqual(page.media.Back, []uint64{0}) || page.media.Bitmap != nil || page.media.JSON != "" || page.media.PlaybackURI != "" {
		t.Fatal("return lost the metadata location or restored a hidden media body", page.media, page.problem)
	}
	release.Do(func() { close(player.release) })
	awaitPlayback(t, tester, page, func() bool { return !page.playerBusy })
	if !player.CleanupComplete() || page.player != nil || service.Runtime.HasActive() {
		t.Fatal("Settings return leaked playback or started execution")
	}
}

type settingsRunningEngine struct {
	entered, release chan struct{}
	starts, cancels  atomic.Int32
}

func (r *settingsRunningEngine) Execute(ctx context.Context, _ engine.Request, emit func(engine.Event) error) error {
	r.starts.Add(1)
	if err := emit(engine.Event{Kind: engine.SessionStarted, SessionID: "settings-local-run"}); err != nil {
		return err
	}
	close(r.entered)
	outcome := engine.Succeeded
	select {
	case <-r.release:
	case <-ctx.Done():
		outcome = engine.Cancelled
	}
	return emit(engine.Event{Kind: engine.Completed, Outcome: outcome})
}
func (r *settingsRunningEngine) Cancel(context.Context, string) error { r.cancels.Add(1); return nil }
func (*settingsRunningEngine) RespondPermission(context.Context, string, string, engine.PermissionDecision) error {
	return engine.ErrUnsupported
}
func (*settingsRunningEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{Cancel: true}
}

func TestWorkspaceSettingsNavigationKeepsBackgroundExecution(t *testing.T) {
	service := preferenceFixture(t)
	runtime := &settingsRunningEngine{entered: make(chan struct{}), release: make(chan struct{})}
	if err := service.Runtime.Register("alva", runtime); err != nil {
		t.Fatal(err)
	}
	session, err := service.Create(t.Context(), "Running task", "")
	if err != nil {
		t.Fatal(err)
	}
	_, done, err := service.Runtime.Start(t.Context(), session.ID, "explicit local fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { close(runtime.release); <-done }()
	select {
	case <-runtime.entered:
	case <-time.After(time.Second):
		t.Fatal("local run did not start")
	}
	page := NewNativePage(service)
	page.selected = session.ID
	page.detail, err = service.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	page.applyDetail()
	page.model.Draft = "next prompt"
	tester, _ := preferenceTester(page)
	openPreferencePage(t, page, tester)
	switchSettingsCategory(t, tester)
	if err = tester.Click("Back to workspace"); err != nil {
		t.Fatal(err)
	}
	if !service.Runtime.HasActive() || runtime.starts.Load() != 1 || runtime.cancels.Load() != 0 || page.pane != "" || page.selected != session.ID || page.model.Draft != "next prompt" {
		t.Fatal("Settings return stopped/restarted the admitted execution or lost the conversation")
	}
}

func TestWorkspaceSettingsPendingConnectionFormKeepsFixedActions(t *testing.T) {
	for _, size := range []struct {
		width, height int
		bar           ui.TitleBar
	}{
		{1240, 850, ui.TitleBar{}}, {960, 680, ui.TitleBar{}}, {960, 680, ui.TitleBar{Height: 52, Left: 86}}, {960, 680, ui.TitleBar{Height: 52, Right: 138}},
	} {
		for _, source := range []string{"Custom", "Local", "OpenAI"} {
			t.Run(fmt.Sprintf("%dx%d/%s/bar=%v", size.width, size.height, source, size.bar), func(t *testing.T) {
				p, pending := workspaceInteractionPage(t)
				store := &connectionFaultStore{ConnectionsStore: p.Service.Store.(hub.ConnectionsStore)}
				var err error
				p.Service.Connections, err = product.NewConnectionsService(t.Context(), store)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = p.Service.Connections.Close(context.Background()) })
				p.openConnections()
				tester := ui.NewTester(workspaceStaticView(p), size.width, size.height)
				tester.SetTitleBar(size.bar)
				settleConnections(t, p, tester)
				p.chooseConnectionSource(source)
				for i := range 16 {
					p.connections.draft.Models = append(p.connections.draft.Models, hub.ConnectionModel{ID: fmt.Sprintf("pending-model-%02d", i)})
				}
				tester.Frame()
				connectionClick(t, tester, "Manage draft models")
				viewport := func(label string) ui.Rect {
					t.Helper()
					r, ok := tester.Find(label)
					if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > float32(size.width) || r.Y+r.H > float32(size.height) {
						t.Fatalf("%s must retain positive viewport geometry: %+v", label, r)
					}
					return r
				}
				form := viewport("Connection form dialog")
				header := viewport("Connection form header")
				footer := viewport("Connection form footer")
				cancel, save := viewport("Cancel connection draft"), viewport("Save connection")
				details := viewport("Connection form details")
				if form.W != 592 || form.H < 472 || header.Y+header.H > details.Y || details.Y+details.H > footer.Y || cancel.H != 28 || save.H != 36 || footer.Y+footer.H > form.Y+form.H {
					t.Fatalf("form footer overlaps details, shrinks actions or leaves its viewport: details=%+v footer=%+v cancel=%+v save=%+v form=%+v", details, footer, cancel, save, form)
				}
				before, _ := tester.Find("Enable model pending-model-15")
				tester.Scroll(details.X+details.W/2, details.Y+details.H/2, 0, 10000)
				model := viewport("Enable model pending-model-15")
				if before.H > 0 && model.Y >= before.Y || model.Y < details.Y || model.Y+model.H > details.Y+details.H {
					t.Fatalf("connection detail viewport did not scroll to the last draft model: before=%+v model=%+v details=%+v", before, model, details)
				}
				if viewport("Connection form header") != header || viewport("Cancel connection draft") != cancel || viewport("Save connection") != save {
					t.Fatal("scrolling long connection fields moved the header or footer actions")
				}
				connectionClick(t, tester, "Cancel connection draft")
				for _, label := range []string{"Allow native once", "Deny native once", "Send native answers", "Skip native questions"} {
					if _, ok := tester.Find(label); !ok {
						t.Fatal("closing the form lost a pending request", label)
					}
				}
				if pending.questionCalls.Load() != 0 || pending.permissionCalls.Load() != 0 || store.writes.Load() != 0 || len(p.Service.Connections.Snapshot()) != 0 || !p.Service.Runtime.HasActive() {
					t.Fatal("layout or scrolling implicitly answered, saved, or stopped the real pending owner")
				}
			})
		}
	}
}

func TestWorkspaceSettingsConnectionFormFitsContentAndViewport(t *testing.T) {
	for _, size := range []struct{ width, height int }{{1240, 850}, {960, 680}, {960, 352}} {
		for _, source := range []string{"OpenAI", "Custom", "Local"} {
			t.Run(fmt.Sprintf("%dx%d/%s", size.width, size.height, source), func(t *testing.T) {
				service, store := connectionsFixture(t)
				p := NewNativePage(service)
				p.openConnections()
				tester := ui.NewTester(workspaceStaticView(p), size.width, size.height)
				tester.SetTitleBar(ui.TitleBar{Height: 52, Left: 86})
				settleConnections(t, p, tester)
				p.startConnectionCreate()
				tester.Frame()
				sourceFrame, sourceOpen := tester.Find("Connection source dialog")
				if !sourceOpen {
					t.Fatal("source chooser did not open")
				}
				if size.height == 352 && source == "Local" {
					view, ok := tester.Find("Connection sources viewport")
					if !ok {
						t.Fatal("source choices were not scrollable")
					}
					tester.Scroll(view.X+view.W/2, view.Y+view.H/2, 0, 10000)
					connectionClick(t, tester, "Add Local connection")
					fields, fieldsOK := tester.Find("Connection form details")
					name, nameOK := tester.Find("Edit 连接名称")
					if !fieldsOK || !nameOK || name.Y < fields.Y || name.Y+name.H > fields.Y+fields.H {
						t.Fatal("opening a form inherited the chooser's scroll position", fields, name)
					}
				} else {
					p.chooseConnectionSource(source)
					tester.Frame()
				}
				check := func() {
					t.Helper()
					dialog, ok := tester.Find("Connection form dialog")
					if !ok || dialog.W != 536 || dialog.H > min(716, float32(size.height)-120) || dialog.H < 220 || dialog.X*2+dialog.W != sourceFrame.X*2+sourceFrame.W || math.Abs(float64(dialog.Y*2+dialog.H-sourceFrame.Y*2-sourceFrame.H)) > .01 {
						t.Fatalf("form no longer centered on the source chooser or sized to viewport: dialog=%+v source=%+v", dialog, sourceFrame)
					}
				}
				check()
				if size.width == 960 && source == "OpenAI" {
					body, _ := tester.Find("Connection form details")
					backup, _ := tester.Find("Add backup key")
					key, _ := tester.Find("Edit API Key")
					if backup.H < 28 || key.H != 40 || backup.Y < body.Y || key.Y+key.H > body.Y+body.H+.01 {
						t.Fatal("first focused key or backup action was clipped", body, backup, key)
					}
					saveConnectionsScreenshotPair(t, tester, fmt.Sprintf("connection-form-%dx%d", size.width, size.height))
				}
				if source == "OpenAI" {
					connectionClick(t, tester, "Connection details")
					check()
				}
				if store.writes.Load() != 0 || service.Runtime.HasActive() {
					t.Fatal("sizing an untouched form saved or executed")
				}
			})
		}
	}
}

func TestWorkspaceSettingsPendingSourcesKeepEveryChoiceReachable(t *testing.T) {
	const tolerance = .02
	for _, bar := range []ui.TitleBar{{Height: 52, Left: 86}, {Height: 52, Right: 138}} {
		t.Run(fmt.Sprint(bar), func(t *testing.T) {
			p, pending := workspaceInteractionPage(t)
			store := &connectionFaultStore{ConnectionsStore: p.Service.Store.(hub.ConnectionsStore)}
			var err error
			p.Service.Connections, err = product.NewConnectionsService(t.Context(), store)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.Service.Connections.Close(context.Background()) })
			p.openConnections()
			tester := ui.NewTester(workspaceStaticView(p), 960, 680)
			tester.SetTitleBar(bar)
			settleConnections(t, p, tester)
			p.startConnectionCreate()
			tester.Frame()
			for _, source := range []string{"OpenAI", "Anthropic", "Gemini", "Custom", "Local"} {
				view, viewOK := tester.Find("Connection sources viewport")
				dialog, dialogOK := tester.Find("Connection source dialog")
				if !viewOK || !dialogOK || view.H <= 0 || view.X < dialog.X || view.Y < dialog.Y || view.Y+view.H > dialog.Y+dialog.H+tolerance {
					t.Fatal("sources viewport escaped its dialog beside pending requests", view, dialog)
				}
				label := "Add " + source + " connection"
				row, ok := tester.Find(label)
				if !ok {
					t.Fatal("missing source option", source)
				}
				tester.Scroll(view.X+view.W-4, view.Y+view.H/2, 0, row.Y-view.Y-8)
				row, ok = tester.Find(label)
				if !ok || row.X < view.X || row.X+row.W > view.X+view.W+tolerance || row.H < workspaceControlHeight || row.Y < view.Y-tolerance || row.Y+row.H > view.Y+view.H+tolerance {
					t.Fatal("source option is not fully reachable after scrolling", source, row, view)
				}
				connectionClick(t, tester, label)
				if p.connections.mode != "form" || p.connections.source != source {
					t.Fatal("source action was clipped or selected another provider", source, p.connections.mode)
				}
				connectionClick(t, tester, "Back from connection form")
				if p.connections.mode != "sources" {
					t.Fatal("source return lost its original destination")
				}
			}
			connectionClick(t, tester, "Cancel connection sources")
			if p.connections.mode != "" || pending.questionCalls.Load() != 0 || pending.permissionCalls.Load() != 0 || store.writes.Load() != 0 ||
				len(p.Service.Connections.Snapshot()) != 0 || !p.Service.Runtime.HasActive() {
				t.Fatal("scrolling, choosing or returning implicitly answered, saved or stopped the actual pending owner")
			}
			for _, label := range []string{"Send native answers", "Skip native questions", "Allow native once", "Deny native once"} {
				if _, ok := tester.Find(label); !ok {
					t.Fatal("pending action was lost after closing the source dialog", label)
				}
			}
		})
	}
}

func TestWorkspaceSettingsSourcesOverlayPreservesManagerAndFixedClose(t *testing.T) {
	const tolerance = .02
	for _, size := range []struct{ width, height int }{{960, 680}, {960, 352}, {476, 352}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			service := defaultModelFixture(t)
			saveDefaultModelConnection(t, service, "First connection", "first-model")
			second := saveDefaultModelConnection(t, service, "Second connection", "second-model")
			selectedID, _ := hub.ConnectionAccount(second)
			p := NewNativePage(service)
			tester := openConnectionTestPage(t, p, size.width, size.height)
			tester.SetTitleBar(ui.TitleBar{Height: 52, Left: 86})
			connectionClick(t, tester, "Connection Second connection")
			background := map[string]ui.Rect{}
			for _, label := range []string{"Settings navigation", "Connection manager header", "Connection Second connection", "Connection models"} {
				if box, ok := tester.Find(label); ok {
					background[label] = box
				} else {
					t.Fatal("manager is missing", label)
				}
			}
			connectionClick(t, tester, "添加连接")
			for label, before := range background {
				if after, ok := tester.Find(label); !ok || after != before {
					t.Fatalf("opening source choices replaced or moved %q: before=%+v after=%+v", label, before, after)
				}
			}
			dialog, dialogOK := tester.Find("Connection source dialog")
			view, viewOK := tester.Find("Connection sources viewport")
			close, closeOK := tester.Find("Cancel connection sources")
			w, h := float32(size.width), float32(size.height)
			if !dialogOK || !viewOK || !closeOK || dialog.W != min(620, w-48) || dialog.Y < 60 || dialog.H > min(600, h-120) ||
				math.Abs(float64(dialog.X+dialog.W/2-w/2)) > tolerance || math.Abs(float64(dialog.Y+dialog.H/2-h/2)) > tolerance ||
				close.Y < dialog.Y || close.Y+close.H > view.Y || close.W != 28 || close.H != 28 || view.H < 48 {
				t.Fatal("source modal is out of bounds or its close overlaps the scrollable body", dialog, close, view)
			}
			tester.Move(1, 1)
			saveConnectionsScreenshotPair(t, tester, fmt.Sprintf("source-dialog-%dx%d", size.width, size.height))
			tester.Scroll(view.X+view.W/2, view.Y+view.H/2, 0, 10000)
			last, lastOK := tester.Find("Add Local connection")
			if after, ok := tester.Find("Cancel connection sources"); !ok || after != close || !lastOK || last.Y < view.Y-tolerance || last.Y+last.H > view.Y+view.H+tolerance {
				t.Fatal("scrolling to the last source displaced the fixed close action", after, close, view, last)
			}
			connectionClick(t, tester, "Cancel connection sources")
			connectionClick(t, tester, "添加连接")
			tester.Key(0, ui.KeyEscape)
			if p.connections.mode != "" || p.connections.selected != selectedID {
				t.Fatal("Escape lost the selected connection or left the modal open")
			}
			if size.width == 960 && size.height == 680 {
				connectionClick(t, tester, "添加连接")
				gateway, _ := tester.Find("Gateway settings")
				tester.ClickAt(gateway.X+gateway.W/2, gateway.Y+gateway.H/2)
				if p.connections.mode != "" || p.pane != "connections" || p.connections.selected != selectedID {
					t.Fatal("backdrop click activated the underlying settings category")
				}
			}
		})
	}
}

func TestSettingsSearchFindsSavepointsAndRestoresNavigation(t *testing.T) {
	p := NewNativePage(preferenceFixture(t))
	tester, _ := preferenceTester(p)
	openPreferencePage(t, p, tester)
	connectionClick(t, tester, "搜索设置")
	tester.Type("Git 保存点")
	tester.Frame()
	if !tester.HasText("Data and storage") || tester.HasText("Rules and Skills") {
		t.Fatal("keywords did not narrow the navigation", tester.Texts())
	}
	connectionClick(t, tester, "Data and storage")
	if p.pane != "settings-data" {
		t.Fatal("search result did not open storage settings")
	}
	connectionClick(t, tester, "搜索设置分类")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("unmatched-zz")
	tester.Frame()
	if !tester.HasText("没有匹配的设置") {
		t.Fatal("missing zero results feedback")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.settingsFind.open || !tester.HasText("General settings") || p.pane != "settings-data" {
		t.Fatal("escape changed the destination or left a filter")
	}
	connectionClick(t, tester, "搜索设置")
	tester.Type("MCP")
	connectionClick(t, tester, "Back to workspace")
	if p.settingsFind.open || p.settingsFind.query != "" {
		t.Fatal("filter survived leaving settings")
	}
}

func TestSettingsControlSearchFocusesExactSwitchWithoutChangingIt(t *testing.T) {
	s := preferenceFixture(t)
	installWorkspaceFeatures(t, s, brewGit, product.WorkspaceFeaturesOptions{})
	p := NewNativePage(s)
	tester, _ := preferenceTester(p)
	openPreferencePage(t, p, tester)
	connectionClick(t, tester, "搜索设置")
	tester.Type("Git 保存点")
	tester.Frame()
	connectionClick(t, tester, "定位改动保存点")
	waitWorkspace(t, p, tester, func() bool { return tester.Focused("Turn savepoints") })
	if p.workspaceTurnChangesVisible() {
		t.Fatal("jump enabled savepoints")
	}
	connectionClick(t, tester, "搜索设置分类")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("字号")
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	waitWorkspace(t, p, tester, func() bool { return tester.Focused("Select Body size") })
}
