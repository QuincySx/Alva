//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func resourcePageFixture(t *testing.T) (*NativePage, hub.Session) {
	t.Helper()
	s, _ := fixture(t)
	port, ok := s.Store.(hub.WorkspaceViewStore)
	if !ok {
		t.Fatal("fixture workspace view capability missing")
	}
	var err error
	s.WorkspaceViews, err = product.NewWorkspaceViewsService(port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.WorkspaceViews.Close(context.Background()) })
	session, err := s.Create(t.Context(), "Resource task", "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.selected = session.ID
	p.detail, err = s.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.acceptWorkspaceNavigationDetail(session.ID, p.generation)
	p.selectWorkspaceResources(session.ID)
	return p, session
}

func resourceTester(p *NativePage, width, height int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations() // This harness checks settled resource geometry and data.
		p.applyPreferences(c)
		p.drainUpdates()
		ui.Row(c).Fill().Children(func() {
			viewport, _ := c.Size()
			split := viewport >= 960 && !p.workspaceResourcesFullWidth()
			if split {
				ui.Box(c).Grow(1).FillHeight()
			}
			p.buildWorkspaceResources(c, split)
			p.buildWorkspaceResourceToggle(c, 0, 0)
		})
	}, width, height)
}

func TestWorkspaceResourcePopupReturnAndPageActionsStayVisible(t *testing.T) {
	for _, width := range []int{960, 1240} {
		t.Run(fmt.Sprintf("width=%d", width), func(t *testing.T) {
			p, session := resourcePageFixture(t)
			tester := resourceTester(p, width, 680)
			settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
			file, err := p.Service.UploadReader(t.Context(), session.ID, "paged.txt", strings.NewReader(strings.Repeat("bounded range\n", 900)))
			if err != nil {
				t.Fatal(err)
			}
			p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifact", Title: "Paged text", URI: file.Reference.URI, BranchID: session.ActiveBranchID})
			settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.HasMore })
			sha := p.resources.page.Body.SHA256
			if sha == "" || tester.HasText("SHA-256 "+sha) {
				t.Fatal("artifact integrity fact is missing or displaces default reading")
			}
			connectionClick(t, tester, "Resource reading options")
			if err := tester.ChooseMenuItem("查看校验信息"); err != nil {
				t.Fatal(err)
			}
			if !tester.HasText("SHA-256 " + sha) {
				t.Fatal("explicit integrity view lost the actual stored artifact SHA")
			}
			start, found := tester.Find("起始位置")
			next, nextFound := tester.Find("下一范围")
			if !found || !nextFound || start.W < 80 || next.W < 80 || next.X < start.X+start.W || next.X+next.W > float32(width) || next.Y+next.H > 680 {
				t.Fatal("pagination lost one of its two complete action targets", start, next)
			}
			connectionClick(t, tester, "下一范围")
			settleResource(t, p, tester, func() bool { return !p.resources.loading && p.workspaceActiveResource().Offset > 0 })
			connectionClick(t, tester, "起始位置")
			settleResource(t, p, tester, func() bool { return !p.resources.loading && p.workspaceActiveResource().Offset == 0 })
			calls := 0
			p.resources.popout = session.ID + "\x00" + p.workspaceActiveResource().ID
			p.returnResourceWindow = func() { calls++ }
			tester.Frame() // Builds the actual popup header and resolves its SVG.
			button, found := tester.Find("Return resource window")
			if !found || button.W != 28 || button.H != 28 || button.X < 0 || button.X+button.W > float32(width) {
				t.Fatal("popup return action is missing or clipped", button)
			}
			connectionClick(t, tester, "Return resource window")
			if calls != 1 || p.selected != session.ID || p.Service.Runtime.HasActive() {
				t.Fatal("popup return did not dispatch its independent window action")
			}
			// Closing its last tab keeps the separate window and its return action.
			popout := p.resources.popout
			connectionClick(t, tester, "Close resource Paged text")
			if !p.workspaceResourcesFullWidth() || p.resources.popout != popout || p.workspaceActiveResource() != nil || !tester.HasText("项目文件") {
				t.Fatal("closing the last tab removed the resource window's empty launcher or identity")
			}
			connectionClick(t, tester, "Return resource window")
			if calls != 2 {
				t.Fatal("empty resource window could not return", calls)
			}
		})
	}
}

func TestWorkspaceResourcesSelectedLongTabRevealsCloseAndUsesSurface(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, width := range []int{420, 1240} {
			t.Run(fmt.Sprintf("dark=%v/width=%d", dark, width), func(t *testing.T) {
				p, session := resourcePageFixture(t)
				tester := resourceTester(p, width, 680)
				tester.SetDark(dark)
				settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
				p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "first-long-" + strings.Repeat("name", 25), BranchID: session.ActiveBranchID})
				p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifacts", Title: "second-long-" + strings.Repeat("name", 25), BranchID: session.ActiveBranchID})
				settleResource(t, p, tester, func() bool { return !p.resources.loading })
				title := p.workspaceActiveResource().Title
				close, found := tester.Find("Close resource " + title)
				tabs, tabsFound := tester.Find("Resource tabs")
				header, headerFound := tester.Find("Resource header")
				if !found || !tabsFound || !headerFound || header.H != 36 || tabs.H != 28 || close.W != 20 || close.H != 20 ||
					close.X < tabs.X || close.X+close.W > tabs.X+tabs.W+.5 {
					t.Fatal("active tab reveal excludes its independent close action or adds another header row", header, tabs, close)
				}
				active, found := tester.Find("Select resource " + title)
				panel, panelFound := tester.Find("Resource workspace")
				if !found || !panelFound || active.W < 20 {
					t.Fatal("selected resource lost its activation target", active, panel)
				}
				selected := tester.Image().RGBAAt(int(active.X+active.W/2), int(active.Y+2))
				surface, subtle := ui.Hex("#FFFFFF"), ui.Hex("#F5F6F8")
				if dark {
					surface, subtle = ui.Hex("#1C1F26"), ui.Hex("#252932")
				}
				background := tester.Image().RGBAAt(int(panel.X+panel.W/2), int(panel.Y+panel.H-4))
				if selected.R != surface.R || selected.G != surface.G || selected.B != surface.B ||
					background.R != subtle.R || background.G != subtle.G || background.B != subtle.B {
					t.Fatal("selected tab and resource background lost their independent Foundation roles", selected, background)
				}
				connectionClick(t, tester, "Close resource "+title)
				if len(p.workspaceResourceSession().view.Tabs) != 1 || p.Service.Runtime.HasActive() {
					t.Fatal("visible close did not remove only its observation tab")
				}
			})
		}
	}
}

func TestWorkspaceResourceFormalCompositionUsesRealFileAndSQLite(t *testing.T) {
	// Native shell: Foundation 25e27c5ec18d7f7f9ff6f42cf002d4bc38869f3a6ebb30eabb8891b6ecd56cc3,
	// Product 2dbf464cac3cfc7a9a61435ffc2690760a5227cd802be39e1e4d3f53e96605f7.
	for _, native := range []struct {
		name string
		bar  ui.TitleBar
		top  float32
	}{{name: "no-native-facts", top: 12}, {name: "mac-native", bar: ui.TitleBar{Height: 52, Left: 86}, top: 8}} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dark=%v", native.name, dark), func(t *testing.T) {
				config := bootstrap.Config{Demo: true, DataDirectory: filepath.Join(t.TempDir(), "private"), OpenStores: bootstrap.LocalStores}
				open := func() *bootstrap.Application {
					app, err := bootstrap.Open(t.Context(), config)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = app.Close(context.Background()) })
					return app
				}
				app := open()
				workspace := t.TempDir()
				content := "# Alva 工作台方案\n\n以对话为中心，让资料、执行与成果各有位置。\n\n## 01 模型连接\n\n选择模型来源，再启用需要的模型。\n\n## 02 长期伙伴\n\n伙伴保留职责、记忆与 Skills。\n"
				if err := os.WriteFile(filepath.Join(workspace, "工作台方案.md"), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
				session, err := app.Service.Create(t.Context(), "整理桌面工作台", workspace)
				if err != nil {
					t.Fatal(err)
				}
				seedWorkspaceResourceConversation(t, app, session)
				p := NewNativePage(app.Service)
				tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
				tester.SetTitleBar(native.bar)
				tester.SetDark(dark)
				p.toggleWorkspaceResources()
				if _, shown := tester.Find("Resource workspace"); shown {
					t.Fatal("homepage toggle created an unowned empty resource pane")
				}
				p.selectSession(session.ID)
				p.refreshWorkspaceNavigation()
				settleResource(t, p, tester, func() bool {
					s := p.workspaceResourceSession()
					return s != nil && s.loaded && p.detail.Session.ID == session.ID && !p.busy &&
						len(p.model.Messages) == 2 && len(p.sessions) == 1 && p.navigation.loaded
				})
				if _, shown := tester.Find("Resource workspace"); shown {
					t.Fatal("a selected session without resource tabs must keep the chat layout")
				}
				openWorkspaceFilesForTest(t, p, tester)
				settleResource(t, p, tester, func() bool { return !p.resources.loading && resourceFilesCount(p) == 1 })
				if p.resources.page.Processing != "" || tester.HasText("metadata") || tester.HasText("Project names") {
					t.Fatal("a complete project list showed a note or English developer text", p.resources.page.Processing)
				}
				search, searchFound := tester.Find("Search project files")
				searchRow, _ := tester.Find("Project files search")
				if !searchFound || search.Y < searchRow.Y || search.Y+search.H > searchRow.Y+searchRow.H {
					t.Fatal("shared resource search control escaped its intrinsic row", searchRow, search)
				}
				doubleClickWorkspaceFile(t, tester, "Open resource 工作台方案.md")
				settleResource(t, p, tester, func() bool {
					return p.workspaceActiveResource().Kind == "file" && !p.resources.loading && p.resources.page.Body.Title != ""
				})
				if string(p.resources.page.Body.Data) != content || !tester.HasText("Alva 工作台方案") {
					t.Fatal("reading view did not render the actual file Markdown")
				}
				panel, found := tester.Find("Resource workspace")
				header, _ := tester.Find("Resource header")
				path, _ := tester.Find("Resource path and find")
				document, _ := tester.Find("Resource document")
				mode, modeFound := tester.Find("查看源码")
				reader, tree := assertWorkspaceFileTreeInsets(t, tester)
				main, mainFound := tester.Find("Workspace main surface")
				pageHeader, pageHeaderFound := tester.Find("Workspace header")
				paperY := b3PaperY(native.bar)
				if !mainFound || main != (ui.Rect{X: 232, Y: paperY, W: 764, H: 960 - paperY - workspaceWindowInset}) ||
					!pageHeaderFound || pageHeader.Y != b3Top(native.bar) || pageHeader.H != 36 ||
					!found || panel != (ui.Rect{X: 1002, Y: b3Top(native.bar), W: 432, H: 960 - b3Top(native.bar) - workspaceWindowInset}) ||
					header.Y != panel.Y || header.H != 36 || path.Y != paperY+1 || path.H != 40 ||
					!modeFound || reader.Y != path.Y+path.H || mode.Y < path.Y || mode.Y+mode.H > path.Y+path.H ||
					document.X != tree.X+tree.W+theme.Space4 || document.Y != reader.Y+theme.Space4 || tree.X+tree.W >= document.X {
					t.Fatal("real page composition diverged from formal22 native-shell geometry", main, pageHeader, panel, header, path, mode, document, tree)
				}
				connectionClick(t, tester, "Collapse session navigation")
				collapsedMain, _ := tester.Find("Workspace main surface")
				collapsedPanel, _ := tester.Find("Resource workspace")
				_, sidebarShown := tester.Find("Session navigation")
				_, splitterShown := tester.Find("Resize session navigation")
				if sidebarShown || splitterShown || collapsedMain != (ui.Rect{X: workspaceWindowInset, Y: paperY, W: 990, H: 960 - paperY - workspaceWindowInset}) || collapsedPanel != panel {
					t.Fatal("collapsed navigation left a rail or changed the formal reading panel", collapsedMain, collapsedPanel)
				}
				connectionClick(t, tester, "Expand session navigation")
				title, titleFound := tester.Find("Alva 工作台方案")
				section, sectionFound := tester.Find("01 模型连接")
				lead, leadFound := tester.Find("以对话为中心，让资料、执行与成果各有位置。")
				if !titleFound || !sectionFound || !leadFound || title.Y != document.Y || title.H <= 0 || section.H <= 0 || lead.Y != title.Y+title.H+24 {
					t.Fatal("Markdown title/lead spacing or content bounds diverged from the reading layout", title, section, lead, document)
				}
				if tester.HasText("SHA-256 " + p.resources.page.Body.SHA256) {
					t.Fatal("byte metadata displaced the default document reading view")
				}
				openWorkspaceFileFind(t, tester)
				tester.Type("伙伴")
				if !tester.HasText("当前载入内容：2 处匹配") || string(p.resources.page.Body.Data) != content || p.resources.loading {
					t.Fatalf("current-range find: query=%q open=%v loading=%v unchanged=%v texts=%q", p.resources.findQuery, p.resources.find, p.resources.loading, string(p.resources.page.Body.Data) == content, tester.Texts())
				}
				connectionClick(t, tester, "Close resource find")
				connectionClick(t, tester, "文件操作")
				if err := tester.ChooseMenuItem("查看校验信息"); err != nil {
					t.Fatal(err)
				}
				bytes := fmt.Sprintf("第 0–%d 字节，共 %d 字节", len(content), len(content))
				if !tester.HasText(bytes) || !tester.HasText(p.resources.page.Body.Processing) {
					t.Fatal("explicit verification action lost actual file range metadata")
				}
				connectionClick(t, tester, "查看源码")
				if _, shown := tester.Find("Actual resource bytes"); !shown || p.resources.code == nil || p.resources.code.Buffer.String() != content {
					t.Fatal("raw view did not preserve the exact loaded Markdown in the code view")
				}
				// Drag explicitly to 512dp. Only explicit user resize changes the width.
				explicit := float32(512)
				edge, edgeFound := tester.Find("Resize resource workspace")
				if !edgeFound {
					t.Fatal("missing resource splitter")
				}
				x, y := edge.X+edge.W/2, edge.Y+80
				tester.Press(x, y)
				tester.Move(x+panel.W-explicit, y)
				tester.Release(x+panel.W-explicit, y)
				settleResource(t, p, tester, func() bool { s := p.workspaceResourceSession(); return !s.saving && s.changed == s.saved })
				if p.workspaceResourceSession().view.Width != explicit {
					t.Fatal("composition resize did not preserve the actual width preference")
				}
				tester.SetSize(960, 680)
				panel, _ = tester.Find("Resource workspace")
				if composer, shown := tester.Find("Task composer"); !shown || composer.W < 384 || panel != (ui.Rect{X: 642, Y: b3Top(native.bar), W: 312, H: 680 - b3Top(native.bar) - workspaceWindowInset}) {
					t.Fatal("narrow expanded navigation lost its split with the conversation", composer, panel)
				}
				if _, shown := tester.Find("Collapse resource workspace"); !shown {
					t.Fatal("narrow resources lost their collapse action")
				}
				connectionClick(t, tester, "Collapse session navigation")
				panel, _ = tester.Find("Resource workspace")
				// At 960px with collapsed sidebar, 960 - 18 (insets) - 464 (conversation min) = 478px clamp while keeping saved 512px.
				if composer, shown := tester.Find("Task composer"); !shown || composer.W < 400 || panel != (ui.Rect{X: 476, Y: b3Top(native.bar), W: 478, H: 680 - b3Top(native.bar) - workspaceWindowInset}) || p.workspaceResourceSession().view.Width != explicit || string(p.resources.page.Body.Data) != content {
					t.Fatal("hiding navigation did not restore the preferred resource width beside the conversation", composer, panel)
				}
				connectionClick(t, tester, "Expand session navigation")
				if _, shown := tester.Find("Task composer"); !shown {
					t.Fatal("expanding navigation hid the conversation")
				}
				connectionClick(t, tester, "Collapse resource workspace")
				if _, shown := tester.Find("Task composer"); !shown || len(p.resources.page.Body.Data) != 0 {
					t.Fatal("collapse failed to return to chat and release the observed body")
				}
				p.toggleWorkspaceResources()
				settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title != "" })
				tester.SetSize(1440, 960)
				panel, _ = tester.Find("Resource workspace")
				if panel.W != explicit || p.resources.metadata || p.resources.raw || p.resources.find {
					t.Fatal("widen/reopen lost the saved width or retained stale transient reading state", panel)
				}
				connectionClick(t, tester, "Close resource 工作台方案.md")
				settleResource(t, p, tester, func() bool {
					s := p.workspaceResourceSession()
					return !p.resources.loading && !s.saving && s.changed == s.saved
				})
				if p.workspaceActiveResource().Kind != "files" || app.Runtime.HasActive() {
					t.Fatal("closing the file changed execution rather than only its observation tab")
				}
				if err := app.Close(context.Background()); err != nil {
					t.Fatal(err)
				}
				reopened := open()
				restored := NewNativePage(reopened.Service)
				restoredTester := ui.NewTester(workspaceStaticView(restored), 1440, 960)
				restoredTester.SetTitleBar(native.bar)
				restoredTester.SetDark(dark)
				restored.selectSession(session.ID)
				settleResource(t, restored, restoredTester, func() bool {
					s := restored.workspaceResourceSession()
					return s != nil && s.loaded && !restored.resources.loading && restored.detail.Session.ID == session.ID
				})
				panel, found = restoredTester.Find("Resource workspace")
				if !found || panel.W != explicit || len(restored.workspaceResourceSession().view.Tabs) != 1 || reopened.Runtime.HasActive() {
					t.Fatal("SQLite reopen lost actual tab/width state or executed", panel, restored.workspaceResourceSession())
				}
			})
		}
	}
}

func TestWorkspaceResourcesSameNamedFilesKeepDistinctRowsAndExactReads(t *testing.T) {
	p, session := resourcePageFixture(t)
	const firstPath = "README.md"
	paths := []string{firstPath, "docs/README.md", "integration/protocol/aep/python/README.md"}
	for _, path := range paths {
		name := filepath.Join(session.Workspace, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("Original from "+path), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && resourceFilesCount(p) > 0 })
	indexID := p.workspaceActiveResource().ID
	connectionClick(t, tester, "Search project files")
	tester.Type("README.md")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool {
		return p.workspaceActiveFileTree() != nil && p.workspaceActiveFileTree().index != nil && p.workspaceActiveFileTree().matched == "README.md"
	})
	if len(p.workspaceActiveFileTree().matches) != len(paths) {
		t.Fatal("metadata search lost same-named sources", p.resources.page)
	}
	viewport, _ := tester.Find("Project file results")
	lastY := viewport.Y
	for _, path := range paths {
		row, found := tester.Find("Open resource " + path)
		if !found || row.Y < lastY || row.Y+row.H > viewport.Y+viewport.H {
			t.Fatal("same-named file row is missing, overlapping or outside the viewport", path, row, viewport)
		}
		lastY = row.Y + row.H
	}
	opened := make(map[string]string, len(paths))
	for _, path := range paths {
		doubleClickWorkspaceFile(t, tester, "Open resource "+path)
		settleResource(t, p, tester, func() bool {
			return p.workspaceActiveResource().Kind == "file" && !p.resources.loading && p.resources.page.Body.Title != ""
		})
		if tab := p.workspaceActiveResource(); tab.File == nil || tab.File.Path != path || string(p.resources.page.Body.Data) != "Original from "+path {
			t.Fatal("same-named row opened another source", path, tab, p.resources.page.Body)
		}
		opened[path] = p.workspaceActiveResource().ID
		p.activateWorkspaceResource(indexID)
		settleResource(t, p, tester, func() bool { return !p.resources.loading && len(p.workspaceActiveFileTree().matches) == len(paths) })
		if p.workspaceActiveResource().Query != "README.md" {
			t.Fatal("returning to the index lost its explicit query")
		}
	}
	p.resources.reveal = opened["docs/README.md"]
	tester.Frame()
	connectionClick(t, tester, "Select resource docs/README.md")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title != "" })
	if p.workspaceActiveResource().ID != opened["docs/README.md"] || string(p.resources.page.Body.Data) != "Original from docs/README.md" {
		t.Fatal("path-labelled tab selected another same-named source")
	}
	connectionClick(t, tester, "Close resource docs/README.md")
	remaining := map[string]bool{}
	for _, tab := range p.workspaceResourceSession().view.Tabs {
		remaining[tab.ID] = true
	}
	if remaining[opened["docs/README.md"]] || !remaining[indexID] || !remaining[opened[firstPath]] || !remaining[opened["integration/protocol/aep/python/README.md"]] || len(remaining) != 3 {
		t.Fatal("path-labelled close removed a different same-named tab", remaining)
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("browsing or explicitly reading a file started execution")
	}
}

func TestWorkspaceResourceMarkdownHeadingReferencesUseWholeDocument(t *testing.T) {
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{Demo: true, DataDirectory: filepath.Join(t.TempDir(), "private"), OpenStores: bootstrap.LocalStores})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	workspace := t.TempDir()
	content := "# [说明][jump] [^note]\n\n[jump]: #target\n\n" + strings.Repeat("用于滚动的文档正文。\n\n", 36) +
		"## Target\n\n目标内容。\n\n[^note]: 独立注释内容。\n"
	if len(content) > product.WorkspaceResourcePageBytes {
		t.Fatal("reference fixture must fit one actual bounded range")
	}
	if err := os.WriteFile(filepath.Join(workspace, "references.md"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	session, err := app.Service.Create(t.Context(), "标题引用与脚注", workspace)
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(app.Service)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	p.selectSession(session.ID)
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return s != nil && s.loaded && p.workspaceNavigationDetailReady() && !p.busy
	})
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && resourceFilesCount(p) == 1 })
	connectionClick(t, tester, "Open resource references.md")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title != "" })
	viewport, found := tester.Find("Resource contents")
	if !found || !tester.HasText("说明") || tester.HasText("[说明][jump]") {
		t.Fatal("reference-style heading was reparsed without its definition")
	}
	assertTarget := func() bool {
		target, found := tester.Find("Target")
		scroll := p.workspaceResourceSession().scroll[p.workspaceActiveResource().ID]
		return found && scroll.Y > 0 && target.Y >= viewport.Y && target.Y+target.H <= viewport.Y+viewport.H
	}
	connectionClick(t, tester, "说明")
	settleResource(t, p, tester, assertTarget)
	if len(tester.OpenedURLs()) != 0 || p.resources.loading || string(p.resources.page.Body.Data) != content {
		t.Fatal("heading anchor opened an external destination or reread/replaced the observed file")
	}
	// Native footnotes belong to this same document, not to miniature
	// heading views. Compare against another single paragraph so the test
	// does not depend on the tester's label/text duplication convention.
	tester.Scroll(viewport.X+viewport.W/2, viewport.Y+viewport.H/2, 0, 10000)
	texts := tester.Texts()
	count := func(value string) int {
		n := 0
		for _, text := range texts {
			if text == value {
				n++
			}
		}
		return n
	}
	if notes, paragraph := count("独立注释内容。"), count("目标内容。"); notes == 0 || notes != paragraph {
		t.Fatal("heading references lost or duplicated the native document footnotes", notes, paragraph)
	}
	tester.Scroll(viewport.X+viewport.W/2, viewport.Y+viewport.H/2, 0, -10000)
	p.resources.markdown.Anchor = "#target"
	p.resources.markdown.AnchorVersion++
	settleResource(t, p, tester, assertTarget)
	if app.Runtime.HasActive() {
		t.Fatal("reading document anchors started an execution")
	}
}

func TestWorkspaceResourcesDropTargetKeepsVisibleCue(t *testing.T) {
	p, session := resourcePageFixture(t)
	var accent ui.Color
	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations() // This fixture asserts a settled tab drop cue.
		p.applyPreferences(c)
		accent = c.Theme().Accent
		p.drainUpdates()
		ui.Row(c).Fill().Children(func() {
			ui.Box(c).Grow(1).FillHeight()
			p.buildWorkspaceResources(c, true)
			p.buildWorkspaceResourceToggle(c, 0, 0)
		})
	}, 1600, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "Alpha", BranchID: session.ActiveBranchID})
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifacts", Title: "Beta", BranchID: session.ActiveBranchID})
	settleResource(t, p, tester, func() bool { return !p.resources.loading })
	source, sourceFound := tester.Find("Select resource Beta")
	target, targetFound := tester.Find("Select resource Alpha")
	closeTarget, closeFound := tester.Find("Close resource Alpha")
	if !sourceFound || !targetFound || !closeFound {
		t.Fatal("fixture did not expose its two complete resource tabs")
	}
	tester.Press(source.X+20, source.Y+16)
	tester.Move(source.X+8, source.Y+16)
	tester.Move(target.X+20, target.Y+16)
	tester.Frame()
	count := 0
	// Tester.Image converts the whole frame on each call; scan one copy.
	frame := tester.Image()
	for y := int(target.Y); y < int(target.Y+target.H); y++ {
		for x := int(target.X - 8); x < int(closeTarget.X+closeTarget.W+8); x++ {
			pixel := frame.RGBAAt(x, y)
			if pixel.R == accent.R && pixel.G == accent.G && pixel.B == accent.B {
				count++
			}
		}
	}
	tester.Release(target.X+20, target.Y+16)
	if p.workspaceResourceSession().view.Tabs[0].Title != "Beta" || count == 0 {
		t.Fatal("dragging must show its destination before moving the actual tab order", count)
	}
}

func TestWorkspaceResourcesPointerAndKeyboardReorderResizePersistAndClamp(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 1600, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	for _, item := range []struct{ kind, title string }{{"files", "Project"}, {"artifacts", "Originals"}, {"inspector", "Inspector"}} {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: item.kind, Title: item.title, BranchID: session.ActiveBranchID})
	}
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return !p.resources.loading && !s.saving && s.changed == s.saved
	})
	s := p.workspaceResourceSession()
	resourceRevision := s.view.Revision
	active := s.view.Active
	// All three tabs remain accessible in the horizontally scrolling strip.
	// Reveal the first two, drag the second onto the first, then use the
	// focused first tab's keyboard shortcut without changing selection.
	p.resources.reveal = s.view.Tabs[0].ID
	tester.Frame()
	source, ok := tester.Find("Select resource Originals")
	if !ok {
		t.Fatal("missing drag source")
	}
	target, ok := tester.Find("Select resource Project")
	if !ok {
		t.Fatal("missing drop target")
	}
	tester.Press(source.X+20, source.Y+16)
	tester.Move(source.X+8, source.Y+16)
	tester.Move(target.X+20, target.Y+16)
	tester.Release(target.X+20, target.Y+16)
	if s.view.Tabs[0].Title != "Originals" || s.view.Active != active {
		t.Fatal("pointer reorder lost order or active identity", s.view)
	}
	if err := tester.Click("Select resource Originals"); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Alt|ui.Shift, ui.KeyRight)
	if s.view.Tabs[1].Title != "Originals" || p.workspaceActiveResource().Title != "Originals" {
		t.Fatal("keyboard reorder lost tab selection", s.view)
	}
	edge, ok := tester.Find("Resize resource workspace")
	if !ok {
		t.Fatal("split pane has no resize handle")
	}
	panel, _ := tester.Find("Resource workspace")
	if panel.W != theme.SizePanel(false) || s.view.Width != 0 {
		t.Fatal("pane did not use the shared default width", panel)
	}
	tester.Press(edge.X+edge.W/2, edge.Y+80)
	tester.Move(edge.X+edge.W/2-40, edge.Y+80)
	tester.Move(edge.X+edge.W/2-80, edge.Y+80)
	tester.Release(edge.X+edge.W/2-80, edge.Y+80)
	if s.view.Width != panel.W+80 {
		t.Fatal("pointer resize did not preserve actual width", s.view.Width)
	}
	tester.Key(0, ui.KeyLeft)
	preferred := panel.W + 80 + 16
	if s.view.Width != preferred {
		t.Fatal("focused splitter has no keyboard resize", s.view.Width)
	}
	settleResource(t, p, tester, func() bool { return !s.saving && s.saved == s.changed && !p.resources.loading })
	saved, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || saved.Width != 0 || saved.Revision != resourceRevision {
		t.Fatal("resizing or switching tabs changed shared session state", saved, err)
	}
	reopened := NewNativePage(p.Service)
	reopened.selected, reopened.detail = session.ID, p.detail
	reopened.selectWorkspaceResources(session.ID)
	narrower := resourceTester(reopened, 1180, 680)
	settleResource(t, reopened, narrower, func() bool {
		s := reopened.workspaceResourceSession()
		return s != nil && s.loaded && !reopened.resources.loading
	})
	if v := reopened.workspaceResourceSession().view; v.Width != preferred || len(v.Tabs) != 3 || v.Tabs[1].Title != "Originals" || v.Active != v.Tabs[1].ID {
		t.Fatal("desktop did not restore local layout", v)
	}
	// Preferred width survives viewport changes even when display is clamped.
	reopened.workspaceResourceSession().view.Width = 900
	narrower.Frame()
	clamped, _ := narrower.Find("Resource workspace")
	if clamped.W != 472 || reopened.workspaceResourceSession().view.Width != 900 {
		t.Fatal("viewport clamp rewrote preferred width", clamped, reopened.workspaceResourceSession().view.Width)
	}
	wide := resourceTester(reopened, 1800, 680)
	widened, _ := wide.Find("Resource workspace")
	if widened.W != 900 {
		t.Fatal("widening did not restore preferred width", widened)
	}
	if err = wide.Click("Resize resource workspace"); err != nil {
		t.Fatal(err)
	}
	wide.Key(0, ui.KeyHome)
	reset, _ := wide.Find("Resource workspace")
	if reopened.workspaceResourceSession().view.Width != 0 || reset.W != theme.SizePanel(false) {
		t.Fatal("Home did not restore the shared default width", reset)
	}
}

type delayedWorkspaceViewReadStore struct {
	hub.WorkspaceViewStore
	id                         string
	reads                      atomic.Int32
	entered, canceled, release chan struct{}
}

func (s *delayedWorkspaceViewReadStore) WorkspaceView(ctx context.Context, id string) (hub.WorkspaceView, error) {
	view, err := s.WorkspaceViewStore.WorkspaceView(ctx, id)
	if id == s.id && s.reads.Add(1) == 1 {
		close(s.entered)
		<-ctx.Done()
		close(s.canceled)
		<-s.release
	}
	return view, err
}

func TestWorkspaceResourcesMetadataReadCancelsAndIsolatesSessionABA(t *testing.T) {
	p, a := resourcePageFixture(t)
	tester := resourceTester(p, 420, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	b, err := p.Service.Create(t.Context(), "B", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Service.WorkspaceViews.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	store := &delayedWorkspaceViewReadStore{WorkspaceViewStore: p.Service.Store.(hub.WorkspaceViewStore), id: a.ID, entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	p.Service.WorkspaceViews, err = product.NewWorkspaceViewsService(store)
	if err != nil {
		t.Fatal(err)
	}
	p.resources.sessions = nil
	p.reloadWorkspaceResources()
	<-store.entered
	p.selected = b.ID
	p.selectWorkspaceResources(b.ID)
	select {
	case <-store.canceled:
	case <-time.After(time.Second):
		t.Fatal("leaving session did not cancel its old metadata reader")
	}
	p.selected = a.ID
	p.selectWorkspaceResources(a.ID)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	current := p.workspaceResourceSession()
	close(store.release)
	settleResource(t, p, tester, func() bool { return !hasHeadlessUpdates(p) })
	if p.workspaceResourceSession() != current || current.problem != "" || current.loading || p.resources.session != a.ID {
		t.Fatal("old A read contaminated the replacement A observation", current)
	}
}

func TestWorkspaceResourcesCollapsePendingOpenCancelsWithoutLateReopen(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 1600, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	if err := p.Service.WorkspaceViews.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	store := &delayedWorkspaceViewReadStore{WorkspaceViewStore: p.Service.Store.(hub.WorkspaceViewStore), id: session.ID, entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	var err error
	p.Service.WorkspaceViews, err = product.NewWorkspaceViewsService(store)
	if err != nil {
		t.Fatal(err)
	}
	p.resources.sessions = nil
	p.reloadWorkspaceResources()
	<-store.entered
	p.openWorkspaceResources()
	tester.Frame()
	if err = tester.Click("Collapse resource workspace"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-store.canceled:
	case <-time.After(time.Second):
		t.Fatal("collapse did not cancel pending metadata read")
	}
	if p.workspaceResourcesVisible() || p.resources.openRequested {
		t.Fatal("collapsed pending open remained visible")
	}
	close(store.release)
	// A new explicit open gets a new metadata owner. The canceled initial
	// read must not replace it, reopen itself or publish a stale error.
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return s != nil && s.loaded && !p.resources.loading && len(s.view.Tabs) == 1
	})
	if p.workspaceResourceSession().problem != "" || p.workspaceActiveResource().Kind != "files" {
		t.Fatal("explicit reopen inherited canceled read state", p.workspaceResourceSession())
	}
}

type delayedWorkspaceViewSaveStore struct {
	hub.WorkspaceViewStore
	saves            atomic.Int32
	entered, release chan struct{}
}

func (s *delayedWorkspaceViewSaveStore) SaveWorkspaceView(ctx context.Context, view hub.WorkspaceView, expected uint64) (hub.WorkspaceView, error) {
	if s.saves.Add(1) == 1 {
		close(s.entered)
		<-s.release
	}
	return s.WorkspaceViewStore.SaveWorkspaceView(ctx, view, expected)
}

func TestWorkspaceResourcesOldSaveCannotReplaceNewSessionABAEdits(t *testing.T) {
	p, a := resourcePageFixture(t)
	tester := resourceTester(p, 1600, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	b, err := p.Service.Create(t.Context(), "B", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Service.WorkspaceViews.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	store := &delayedWorkspaceViewSaveStore{WorkspaceViewStore: p.Service.Store.(hub.WorkspaceViewStore), entered: make(chan struct{}), release: make(chan struct{})}
	p.Service.WorkspaceViews, err = product.NewWorkspaceViewsService(store)
	if err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "Project", BranchID: a.ActiveBranchID})
	<-store.entered
	p.selected = b.ID
	p.selectWorkspaceResources(b.ID)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.selected = a.ID
	p.selectWorkspaceResources(a.ID)
	s := p.workspaceResourceSession()
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifacts", Title: "Originals", BranchID: a.ActiveBranchID})
	p.moveWorkspaceResourceTab(s.view.Active, -1)
	p.resizeWorkspaceResources(s, 640, 1600)
	close(store.release)
	settleResource(t, p, tester, func() bool { return !s.saving && s.changed == s.saved && !p.resources.loading })
	saved, err := p.panelLayouts().Bind().Read(t.Context(), p.Service.WorkspaceViews, a.ID)
	if err != nil || len(saved.Tabs) != 2 || saved.Tabs[0].Title != "Originals" || saved.Active != saved.Tabs[0].ID || saved.Width != 640 || saved.Revision != 2 {
		t.Fatal("old accepted save overwrote newer same-session edits", saved, err)
	}
	other, err := p.Service.WorkspaceViews.Read(t.Context(), b.ID)
	if err != nil || other.Revision != 0 || len(other.Tabs) != 0 {
		t.Fatal("old save crossed logical sessions", other, err)
	}
}

type countedWorkspaceArtifactRepository struct {
	storage.Repository
	reads atomic.Int32
	limit atomic.Int32
}

func (r *countedWorkspaceArtifactRepository) ReadArtifact(ctx context.Context, owner, id, uri string, offset int64, limit int) (storage.ArtifactPage, error) {
	r.reads.Add(1)
	r.limit.Store(int32(limit))
	return r.Repository.ReadArtifact(ctx, owner, id, uri, offset, limit)
}

func TestWorkspaceResourcesHiddenLargeOriginalAndBuildNeverReadBody(t *testing.T) {
	p, session := resourcePageFixture(t)
	attachment, err := p.Service.UploadReader(t.Context(), session.ID, "large.txt", strings.NewReader(strings.Repeat("large source line\n", 65536)))
	if err != nil {
		t.Fatal(err)
	}
	repository := &countedWorkspaceArtifactRepository{Repository: p.Service.Repository}
	p.Service.Repository = repository
	tester := resourceTester(p, 420, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifact", Title: "Large original", BranchID: session.ActiveBranchID, URI: attachment.Reference.URI})
	settleResource(t, p, tester, func() bool { return !p.resources.loading })
	if len(p.resources.page.Body.Data) != product.WorkspaceResourcePageBytes || repository.reads.Load() != 1 || repository.limit.Load() != product.WorkspaceResourcePageBytes {
		t.Fatal("opening large original was not a bounded explicit range", repository.reads.Load(), repository.limit.Load())
	}
	for i := 0; i < 12; i++ {
		tester.Frame()
	}
	if repository.reads.Load() != 1 {
		t.Fatal("Build reread resource bodies", repository.reads.Load())
	}
	if err = tester.Click("Collapse resource workspace"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { s := p.workspaceResourceSession(); return !s.saving && s.changed == s.saved })
	if len(p.resources.page.Body.Data) != 0 {
		t.Fatal("collapse retained large original body")
	}
	reopened := NewNativePage(p.Service)
	reopened.selected, reopened.detail = session.ID, p.detail
	reopened.selectWorkspaceResources(session.ID)
	reopenedTester := resourceTester(reopened, 420, 680)
	settleResource(t, reopened, reopenedTester, func() bool { s := reopened.workspaceResourceSession(); return s != nil && s.loaded })
	if reopened.workspaceResourcesVisible() || repository.reads.Load() != 1 {
		t.Fatal("reopening hidden observation read body", repository.reads.Load())
	}
	reopened.openWorkspaceResources()
	settleResource(t, reopened, reopenedTester, func() bool { return !reopened.resources.loading })
	if repository.reads.Load() != 2 || len(reopened.resources.page.Body.Data) != product.WorkspaceResourcePageBytes {
		t.Fatal("explicit reopen did not read one bounded range", repository.reads.Load())
	}
}

func openWorkspaceFilesForTest(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	p.openWorkspaceResources()
	settleResource(t, p, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	if len(p.workspaceResourceSession().view.Tabs) == 0 {
		connectionClick(t, tester, "Open resource tab")
		if err := tester.ChooseMenuItem("项目文件"); err != nil {
			t.Fatal(err)
		}
	}
}

func settleResource(t *testing.T, p *NativePage, tester *ui.Tester, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if done() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("resource did not settle: read=%v error=%s session=%+v", p.resources.loading, p.resources.problem, p.workspaceResourceSession())
}

func TestWorkspaceResourcesActualFilesTabsSwitchCloseAndRestore(t *testing.T) {
	p, session := resourcePageFixture(t)
	content := strings.Repeat("actual project content\n", 7000)
	writeResourceFiles(t, session.Workspace, map[string]string{"source.txt": content})
	tester := resourceTester(p, 420, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	doubleClickWorkspaceFile(t, tester, "Open resource source.txt")
	settleResource(t, p, tester, func() bool {
		return p.workspaceActiveResource().Kind == "file" && !p.resources.loading && p.resources.page.Body.Title == "source.txt"
	})
	first := p.resources.page.Body.NextOffset
	if first <= 0 || first > product.WorkspaceFilePageBytes || string(p.resources.page.Body.Data) != content[:first] {
		t.Fatal("first bounded read differs from original")
	}
	connectionClick(t, tester, "继续读取")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.NextOffset > first })
	shown := p.resources.page.Body.NextOffset
	if p.resources.page.Body.Offset != 0 || string(p.resources.page.Body.Data) != content[:shown] {
		t.Fatal("reading on replaced or corrupted the prefix")
	}
	viewport, _ := tester.Find("Resource code")
	tester.Scroll(viewport.X+viewport.W/2, viewport.Y+viewport.H/2, 0, 128)
	tester.Frame()
	p.observeWorkspaceResources()
	scrolled := p.resources.code.ScrollY()
	if scrolled <= 0 {
		t.Fatal("code did not scroll")
	}
	connectionClick(t, tester, "Select resource 项目文件")
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	connectionClick(t, tester, "Select resource source.txt")
	settleResource(t, p, tester, func() bool { return p.resources.code != nil && p.resources.page.Body.NextOffset == shown })
	if delta := p.resources.code.ScrollY() - scrolled; delta < -0.5 || delta > 0.5 {
		t.Fatal("switching tabs lost the code scroll position", p.resources.code.ScrollY(), scrolled)
	}
	settleResource(t, p, tester, func() bool { v := p.workspaceResourceSession(); return !v.saving && v.saved == v.changed })
	saved, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || len(saved.Tabs) != 2 || saved.Tabs[1].Offset != 0 {
		t.Fatal("saved a suffix as line one", saved, err)
	}
	reopened := NewNativePage(p.Service)
	reopened.selected = session.ID
	reopened.detail = p.detail
	reopened.selectWorkspaceResources(session.ID)
	rt := resourceTester(reopened, 420, 680)
	settleResource(t, reopened, rt, func() bool { return !reopened.resources.loading && reopened.resources.page.Body.Title == "source.txt" })
	if reopened.resources.page.Body.Offset != 0 || reopened.resources.page.Body.NextOffset != first {
		t.Fatal("reopened file did not read from byte zero")
	}
	reopened.closeWorkspaceResources()
	other, err := p.Service.Create(t.Context(), "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	p.selected = other.ID
	p.selectWorkspaceResources(other.ID)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	if p.workspaceResourcesVisible() || len(p.resources.page.Body.Data) != 0 {
		t.Fatal("another session retained source contents")
	}
	p.selected = session.ID
	p.selectWorkspaceResources(session.ID)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "source.txt" })
	connectionClick(t, tester, "Close resource source.txt")
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	if _, err = os.Stat(filepath.Join(session.Workspace, "source.txt")); err != nil {
		t.Fatal("closing removed the original", err)
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("observation executed")
	}
}

func TestWorkspaceResourcesClosingAndCollapsingNeverStopsExecution(t *testing.T) {
	p, session := resourcePageFixture(t)
	owner := &settingsRunningEngine{entered: make(chan struct{}), release: make(chan struct{})}
	if err := p.Service.Runtime.Register("alva", owner); err != nil {
		t.Fatal(err)
	}
	_, done, err := p.Service.Runtime.Start(t.Context(), session.ID, "Explicit local test execution")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { close(owner.release); <-done }()
	<-owner.entered
	tester := resourceTester(p, 420, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return !p.resources.loading })
	if err = tester.Click("Collapse resource workspace"); err != nil {
		t.Fatal(err)
	}
	if p.workspaceResourcesVisible() || !p.Service.Runtime.HasActive() || owner.cancels.Load() != 0 {
		t.Fatal("collapse stopped execution")
	}
	openWorkspaceFilesForTest(t, p, tester)
	connectionClick(t, tester, "Close resource 项目文件")
	if !p.workspaceResourcesVisible() || p.workspaceActiveResource() != nil || !p.Service.Runtime.HasActive() || owner.cancels.Load() != 0 {
		t.Fatal("closing the last tab did not leave an empty observer and the running owner")
	}
}

type delayedWorkspaceArtifactRepository struct {
	storage.Repository
	entered, release, canceled chan struct{}
}

func (r *delayedWorkspaceArtifactRepository) ReadArtifact(ctx context.Context, owner, id, uri string, offset int64, limit int) (storage.ArtifactPage, error) {
	page, err := r.Repository.ReadArtifact(ctx, owner, id, uri, offset, limit)
	close(r.entered)
	<-ctx.Done()
	close(r.canceled)
	<-r.release
	return page, err
}

func TestWorkspaceResourcesLateClosedReadCannotOverwriteAnotherTab(t *testing.T) {
	p, session := resourcePageFixture(t)
	attachment, err := p.Service.UploadReader(t.Context(), session.ID, "original.txt", strings.NewReader("late original must stay hidden"))
	if err != nil {
		t.Fatal(err)
	}
	delayed := &delayedWorkspaceArtifactRepository{Repository: p.Service.Repository, entered: make(chan struct{}), release: make(chan struct{}), canceled: make(chan struct{})}
	p.Service.Repository = delayed
	tester := resourceTester(p, 420, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifact", Title: "original.txt", BranchID: session.ActiveBranchID, URI: attachment.Reference.URI})
	select {
	case <-delayed.entered:
	case <-time.After(time.Second):
		t.Fatal("actual read did not start")
	}
	p.closeWorkspaceResource(p.workspaceActiveResource().ID)
	select {
	case <-delayed.canceled:
	case <-time.After(time.Second):
		t.Fatal("closing did not cancel actual read")
	}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "Project", BranchID: session.ActiveBranchID})
	close(delayed.release)
	settleResource(t, p, tester, func() bool { return !p.resources.loading })
	if len(p.resources.page.Body.Data) != 0 || p.workspaceActiveResource().Kind != "files" || p.resources.problem != "" {
		t.Fatal("late body/read error overwrote replacement tab", p.resources.page, p.resources.problem)
	}
}

func TestWorkspaceResourcesNarrowLongTabsStayBoundedAndCanReorderPopout(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 420, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	long := strings.Repeat("very-long-resource-", 24)
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: long, BranchID: session.ActiveBranchID})
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifacts", Title: "Originals", BranchID: session.ActiveBranchID})
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return !p.resources.loading && !s.saving && s.changed == s.saved
	})
	for _, label := range []string{"Open resource tab", "Collapse resource workspace", "Resource tabs"} {
		r, ok := tester.Find(label)
		if !ok || r.X < 0 || r.X+r.W > 420.5 || r.Y < 0 || r.Y+r.H > 680.5 {
			t.Fatalf("unbounded %s: %+v", label, r)
		}
	}
	if err := tester.Click("Open resource tab"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tester.Menu(), "|"); got != "项目文件|Git 改动|浏览器|轨迹|协作|后台进程|后台 Agent|分屏对话|知识库|设计稿|协作工件" {
		t.Fatalf("resource add menu = %q", got)
	}
	tester.CloseMenu()
	p.moveWorkspaceResourceTab(p.workspaceResourceSession().view.Active, -1)
	if p.workspaceResourceSession().view.Tabs[0].Title != "Originals" {
		t.Fatal("tab reorder did not move active identity")
	}
	var openedSession, openedTab string
	p.openResourceWindow = func(id string, tab hub.WorkspaceTab) error {
		openedSession, openedTab = id, tab.ID
		return nil
	}
	settleResource(t, p, tester, func() bool { s := p.workspaceResourceSession(); return !s.saving && s.changed == s.saved })
	if err := tester.RightClick("Select resource Originals"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("在新窗口打开资料"); err != nil {
		t.Fatal(err)
	}
	if openedSession != session.ID || openedTab != p.workspaceActiveResource().ID {
		t.Fatal("popout changed the session or resource identity", openedSession, openedTab)
	}
}

func TestWorkspaceResourceContextMenuOnlyActsOnItsTab(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 960, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.openWorkspacePanel()
	tester.Frame()
	if _, shown := tester.Find("Resource tab actions"); shown {
		t.Fatal("resource pane left a global tab menu")
	}
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "Files", BranchID: session.ActiveBranchID})
	first := p.workspaceActiveResource().ID
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifacts", Title: "Originals", BranchID: session.ActiveBranchID})
	second := p.workspaceActiveResource().ID
	s := p.workspaceResourceSession()
	settleResource(t, p, tester, func() bool { return !s.saving && s.changed == s.saved })
	ordinaryWindows := 0
	p.openWindow = func(string) error { ordinaryWindows++; return nil }
	if err := tester.RightClick("Select resource Files"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(tester.Menu(), "|"); got != "在新窗口打开资料|-|移到聊天区左侧|移到聊天区上方|移到聊天区下方|左移标签|右移标签|关闭标签|关闭其他标签|关闭全部标签" {
		t.Fatal("right pane menu crossed its tab scope", got)
	}
	if err := tester.ChooseMenuItem("在新窗口打开资料"); err == nil || ordinaryWindows != 0 {
		t.Fatal("resource popout fell back to an unrelated session window", err, ordinaryWindows)
	}
	if err := tester.ChooseMenuItem("右移标签"); err != nil || s.view.Tabs[1].ID != first || s.view.Active != second {
		t.Fatal("relative move did not preserve the active tab", err, s.view)
	}
	if err := tester.RightClick("Select resource Files"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("关闭标签"); err != nil || len(s.view.Tabs) != 1 || s.view.Active != second {
		t.Fatal("close did not select the remaining right-pane tab", err, s.view)
	}
	connectionClick(t, tester, "Collapse resource workspace")
	for _, label := range []string{"Open resource tab", "Resource tab actions"} {
		if _, found := tester.Find(label); found {
			t.Fatal("resource controls escaped the collapsed pane", label)
		}
	}
	if len(s.view.Tabs) != 1 || p.selected != session.ID || p.Service.Runtime.HasActive() {
		t.Fatal("collapsing the resource pane changed its session or remaining tab", s.view)
	}
}

func TestWorkspaceResourceAddOpensOnlyRightSideContent(t *testing.T) {
	p, session := resourcePageFixture(t)
	store := p.Service.Store.(hub.TeamStore)
	p.Service.Teams = product.NewTeamCoordinator(store, p.Service.Runtime)
	team, err := p.Service.Teams.CreateTeam(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	const workerName = "资料栏协作成员"
	worker, err := store.AddWorker(t.Context(), session.ID, team.Team.ID, workerName, p.Service.DefaultTarget)
	if err != nil {
		t.Fatal(err)
	}
	const taskScope = "阅读工作区文件"
	if _, err = p.Service.Teams.EnqueueWorker(t.Context(), session.ID, team.Team.ID, worker.ID, taskScope, nil); err != nil {
		t.Fatal(err)
	}
	p.model.Draft = "保留中间草稿"
	p.setPane("routing")
	tester := resourceTester(p, 1240, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, tester, "Open resource workspace")
	if p.workspaceActiveResource() != nil {
		t.Fatal("opening the right side selected an unsolicited tab")
	}
	for _, entry := range []struct{ label, kind string }{
		{"项目文件", "files"}, {"Git 改动", "git"}, {"浏览器", "browser"}, {"轨迹", "trace"},
		{"协作", "tasks"}, {"后台进程", "processes"}, {"后台 Agent", "agents"},
	} {
		connectionClick(t, tester, "Open resource tab")
		if err := tester.ChooseMenuItem(entry.label); err != nil {
			t.Fatal(err)
		}
		if tab := p.workspaceActiveResource(); tab == nil || tab.Kind != entry.kind || p.pane != "routing" || p.selected != session.ID || p.model.Draft != "保留中间草稿" {
			t.Fatalf("opening %s changed another view or lost the tab: %+v (%s)", entry.label, tab, p.pane)
		}
		if entry.kind == "tasks" {
			settleResource(t, p, tester, func() bool { return !p.resources.loading })
			connectionClick(t, tester, "Open resource "+workerName)
			settleResource(t, p, tester, func() bool { return !p.resources.loading })
			connectionClick(t, tester, "Open resource "+taskScope)
			settleResource(t, p, tester, func() bool { return !p.resources.loading })
			if p.workspaceActiveResource().Kind != "task" || p.pane != "routing" || len(p.resources.page.Body.Data) == 0 {
				t.Fatal("collaboration task details left the right pane or failed to read the owned task", p.resources.problem)
			}
		}
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("resource tabs started execution")
	}
}

func TestWorkspaceResourceEmptyToolsAndAdjacentAddKeepTheConversation(t *testing.T) {
	p, session := resourcePageFixture(t)
	p.ctx = t.Context()
	seedTranscriptTurns(t, p.Service, session.ID, 0, 24)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 850)
	p.loadTail()
	waitTranscript(t, tester, func() bool { return !p.polling && !p.chat.Busy && len(p.model.Messages) > 0 })
	p.model.Draft = "保留当前会话的草稿"
	wheelTranscript(t, tester, -420, func() bool { return !p.chat.AtEnd() })
	first, _ := p.chat.VisibleRows()
	anchor := p.model.Messages[first].ID
	checkConversation := func() {
		t.Helper()
		current, _ := p.chat.VisibleRows()
		if p.pane != "" || p.selected != session.ID || p.model.Draft != "保留当前会话的草稿" ||
			p.chat.AtEnd() || p.model.Messages[current].ID != anchor || p.Service.Runtime.HasActive() {
			t.Fatal("a right-side action moved the current chat, draft or reading anchor")
		}
	}
	connectionClick(t, tester, "Open resource workspace")
	checkConversation()
	if p.workspaceActiveResource() != nil {
		t.Fatal("expanding the empty right pane opened a tool")
	}
	launcher, shown := tester.Find("Resource empty state")
	tools, toolsShown := tester.Find("Resource tools")
	if !shown || !toolsShown || tools.W != 208 ||
		math.Abs(float64(tools.X+tools.W/2-launcher.X-launcher.W/2)) > .5 ||
		math.Abs(float64(tools.Y+tools.H/2-launcher.Y-launcher.H/2)) > .5 {
		t.Fatal("empty panel lacks a compact centered tool launcher", launcher, tools)
	}
	for _, label := range []string{"项目文件", "Git 改动", "浏览器", "轨迹", "协作", "后台进程", "后台 Agent"} {
		row, found := tester.Find(label)
		if !found || row.X != tools.X || row.W != tools.W || row.H != theme.ControlHeight {
			t.Fatalf("empty tool %s does not fill its aligned row: %v within %v", label, row, tools)
		}
	}
	browser, _ := tester.Find("浏览器")
	x, y := browser.X+browser.W-theme.Space2, browser.Y+browser.H/2
	before := tester.Image().RGBAAt(int(x), int(y))
	tester.Move(x, y)
	if after := tester.Image().RGBAAt(int(x), int(y)); before == after {
		t.Fatal("hover is invisible on the trailing part of a launcher row", before, after)
	}
	tester.Move(0, 0)
	saveChatScreenshot(t, tester, "resource-tools-empty.png")
	emptyAdd, _ := tester.Find("Open resource tab")
	connectionClick(t, tester, "浏览器")
	if tab := p.workspaceActiveResource(); tab == nil || tab.Kind != "browser" {
		t.Fatal("the empty tool did not open its right-side tab", tab)
	}
	checkConversation()
	tabs, tabsShown := tester.Find("Resource tabs")
	add, addShown := tester.Find("Open resource tab")
	toggle, toggleShown := tester.Find("Collapse resource workspace")
	if !tabsShown || !addShown || !toggleShown || tabs.X != emptyAdd.X || add.W != theme.ControlIcon ||
		math.Abs(float64(add.X-tabs.X-tabs.W-theme.Space1)) > .5 || add.X+add.W+theme.Space4 > toggle.X {
		t.Fatal("the add button does not sit next to the leading label group, separate from the shell toggle", tabs, add, toggle, emptyAdd)
	}
	saveChatScreenshot(t, tester, "resource-tools-adjacent-add.png")
	connectionClick(t, tester, "Open resource tab")
	if err := tester.ChooseMenuItem("项目文件"); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "Select resource 浏览器")
	checkConversation()
	connectionClick(t, tester, "Close resource 浏览器")
	connectionClick(t, tester, "Close resource 项目文件")
	checkConversation()
	if !p.workspaceResourcesVisible() || p.workspaceActiveResource() != nil || !tester.HasText("后台进程") {
		t.Fatal("closing the last tab did not return to the tool launcher")
	}
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return !s.saving && s.changed == s.saved
	})
	saved, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || saved.Collapsed || len(saved.Tabs) != 0 {
		t.Fatal("closing the last tab saved a collapsed pane", saved, err)
	}
}

func TestWorkspaceResourceEntriesHideUnavailableCollaboration(t *testing.T) {
	p, _ := resourcePageFixture(t)
	p.Service.Teams = nil
	tester := resourceTester(p, 960, 580)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, tester, "Open resource workspace")
	if _, shown := tester.Find("协作"); shown {
		t.Fatal("empty pane advertised collaboration without its service")
	}
	connectionClick(t, tester, "Open resource tab")
	if got := strings.Join(tester.Menu(), "|"); got != "项目文件|Git 改动|浏览器|轨迹|后台进程|后台 Agent|分屏对话|知识库|设计稿|协作工件" {
		t.Fatal("add menu does not list exactly the available tools", got)
	}
	tester.CloseMenu()
	tester.SetSize(420, 180)
	tools, shown := tester.Find("Resource tools")
	if !shown || tools.H <= theme.ControlHeight || tools.H >= 5*theme.ControlHeight {
		t.Fatal("short window did not bound the launcher viewport", tools)
	}
	tester.Scroll(tools.X+tools.W/2, tools.Y+tools.H/2, 0, 400)
	connectionClick(t, tester, "协作工件")
	if tab := p.workspaceActiveResource(); tab == nil || tab.Kind != workspaceArtideckViewKind {
		t.Fatal("the final launcher action was unreachable after scrolling", tab)
	}
}

func writeResourceFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for path, body := range files {
		name := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// G2-18: the files list showed English developer text above every list. A
// complete list now shows no note; the pane's tooltips, empty and error
// states read in Chinese.
func TestWorkspaceResourceFilesListShowsNoDeveloperText(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{
		"main.go":                       "package main\n\nfunc main() {}\n",
		"README.md":                     "# 说明\n",
		".git/HEAD":                     "ref: refs/heads/main\n",
		"web/node_modules/pad/index.js": "module.exports = 1\n",
	})
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	settleResource(t, p, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && resourceFilesCount(p) >= 2 })
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Frame()
		saveChatScreenshot(t, tester, fmt.Sprintf("fx6-files-dark=%v.png", dark))
	}
	tester.SetDark(false)
	if p.resources.page.Processing != "" {
		t.Fatal("a list that skipped only .git/node_modules claimed to be partial", p.resources.page.Processing)
	}
	for _, english := range []string{"Project names", "metadata", "4 KiB", "refine the query", "Click a file", "partial"} {
		if tester.HasText(english) {
			t.Fatalf("files list shows English developer text %q: %q", english, tester.Texts())
		}
	}
	connectionClick(t, tester, "Open resource main.go")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title != "" })
	options, found := tester.Find("文件操作")
	if !found {
		t.Fatal("missing reading options")
	}
	tester.Move(options.X+options.W/2, options.Y+options.H/2)
	tester.Advance(time.Second)
	if !tester.HasText("更多文件操作") {
		t.Fatalf("reading options has no Chinese tooltip: %q", tester.Texts())
	}
	tester.Move(1, 1)
	tester.Advance(time.Second)
	if err := os.WriteFile(filepath.Join(session.Workspace, "main.go"), []byte("package main\n\n// changed after the tab was opened\n"), 0600); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "文件操作")
	if err := tester.ChooseMenuItem("刷新当前资料"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool {
		return !p.resources.loading && strings.Contains(string(p.resources.page.Body.Data), "changed after")
	})
	if p.resources.problem != "" {
		t.Fatal("explicit reread did not repin the changed source", p.resources.problem)
	}
	connectionClick(t, tester, "Select resource 项目文件")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && resourceFilesCount(p) >= 2 })
	connectionClick(t, tester, "Search project files")
	tester.Type("nothing-here")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool {
		return p.workspaceActiveFileTree().index != nil && p.workspaceActiveFileTree().matched == "nothing-here"
	})
	if !tester.HasText("没有匹配的文件") || tester.HasText("试试更短的文件名或路径片段。") || tester.HasText("当前范围没有已提交资料") {
		t.Fatal("an empty file search does not say so in Chinese", tester.Texts())
	}
}

func TestWorkspaceResourceProblemsAndSizesReadAsChinese(t *testing.T) {
	for _, item := range []struct {
		err  error
		want string
	}{
		{hub.ErrNotFound, "找不到这项资料，它可能已被删除。"},
		{fmt.Errorf("read: %w", product.ErrWorkspaceReferenceChanged), "文件已经变化或不在项目里了，请回到项目文件列表重新打开。"},
		{hub.ErrWorkspaceViewConflict, "资料栏在另一个窗口里改过了，请重新载入。"},
		{&security.DeniedError{Reason: security.ReasonPathDenied}, "这个文件受保护或不在项目文件夹里，不能查看。"},
		{fmt.Errorf("open: %w", os.ErrNotExist), "这个文件已经不存在了。"},
		{fmt.Errorf("open: %w", os.ErrPermission), "系统不允许读取这个文件。"},
		{fmt.Errorf("disk on fire"), "无法读取这项资料：disk on fire"},
	} {
		if got := workspaceResourceProblem(item.err, "无法读取这项资料："); got != item.want {
			t.Fatalf("%v: got %q", item.err, got)
		}
	}
	for n, want := range map[int64]string{0: "0 字节", 1023: "1023 字节", 4096: "4 KB", 4122: "4122 字节", 10 << 10: "10 KB", 16100: "15.7 KB", 3 << 20: "3 MB"} {
		if got := workspaceByteSize(n); got != want {
			t.Fatalf("%d bytes: got %q, want %q", n, got, want)
		}
	}
	// A range saved at an older offset may start inside a character.
	if text := workspaceResourceText([]byte("文x")[1:], 7); text != "x" {
		t.Fatalf("leading bytes of a cut character were drawn: %q", text)
	}
	if text := workspaceResourceText([]byte("xx中"), 0); text != "xx中" {
		t.Fatalf("a whole range lost text: %q", text)
	}
}

// G2-19 replaced proportional file text with a highlighted read-only editor.
// F12 keeps that code face and adds absolute line numbers, horizontal scrolling
// and a single 64 KiB append action; Markdown remains a rendered document.
func TestWorkspaceResourceCodeFilesUseCodeFaceAndSayWhenPartial(t *testing.T) {
	p, session := resourcePageFixture(t)
	source := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tif true {\n\t\tfmt.Println(\"你好\")\n\t}\n}\n"
	source += strings.Repeat("// 中文内容继续显示\n", 3500)
	words := func(word string) string { return strings.TrimSpace(strings.Repeat(word+" ", 120)) }
	writeResourceFiles(t, session.Workspace, map[string]string{"main.go": source, "narrow.txt": words("iiii"), "README.md": "# 说明文档\n\n正文段落。\n"})
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 3 })
	index := p.workspaceActiveResource().ID
	open := func(path string) {
		t.Helper()
		p.activateWorkspaceResource(index)
		settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 3 })
		connectionClick(t, tester, "Open resource "+path)
		settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == path })
	}
	open("main.go")
	code := p.resources.code
	if code == nil || !code.ReadOnly || code.Font.Family != workspaceCodeFont || code.LineNumbers != editor.LineNumbersOn || code.SoftWrap || code.Buffer.Language() == nil || code.Buffer.Language().Name != "Go" {
		t.Fatalf("not a numbered, unwrapped Go view: %+v", code)
	}
	shown := code.Buffer.String()
	if shown != source[:len(shown)] || len(shown) > product.WorkspaceFilePageBytes || !strings.HasSuffix(shown, "\n") {
		t.Fatal("first read lost its whole-line prefix")
	}
	if !tester.HasText("继续读取") || tester.HasText("起始位置") || tester.HasText("下一范围") || tester.HasText("读取下一段") {
		t.Fatal("duplicate paging controls", tester.Texts())
	}
	for _, width := range []int{1440, 1080} {
		tester.SetSize(width, 960)
		footer, hasFooter := tester.Find("File read progress")
		continueButton, hasButton := tester.Find("继续读取")
		if !hasFooter || !hasButton || continueButton.H != 32 || continueButton.X+continueButton.W > footer.X+footer.W-16 ||
			continueButton.Y < footer.Y+8 || continueButton.Y+continueButton.H > footer.Y+footer.H-8 {
			t.Fatal("append action should stay inside the reading footer", width, footer, continueButton)
		}
		if width == 1080 && footer.W > 360 {
			t.Fatal("narrow split must exercise a clamped reading footer", footer)
		}
	}
	tester.SetSize(1440, 960)
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Frame()
		saveChatScreenshot(t, tester, fmt.Sprintf("f12-code-dark=%v.png", dark))
	}
	connectionClick(t, tester, "继续读取")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && !p.resources.page.Body.HasMore })
	if p.resources.code.Buffer.String() != source || p.workspaceActiveResource().Offset != 0 {
		t.Fatal("append lost or replaced the first lines")
	}
	// The code face resolves to a monospaced font in this app: narrow and
	// wide letters take the same width; the body font's do not.
	widths := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).AlignItems(ui.Start).Children(func() {
			for _, item := range []struct{ label, font string }{{"code-i", workspaceCodeFont}, {"code-w", workspaceCodeFont}, {"body-i", ""}, {"body-w", ""}} {
				letter := strings.Repeat("i", 8)
				if strings.HasSuffix(item.label, "w") {
					letter = strings.Repeat("W", 8)
				}
				text := ui.Text(c, letter).Label(item.label).FontSize(13).NoWrap()
				if item.font != "" {
					text.Font(item.font)
				}
			}
		})
	}, 400, 200)
	codeI, _ := widths.Find("code-i")
	codeW, _ := widths.Find("code-w")
	bodyI, _ := widths.Find("body-i")
	bodyW, _ := widths.Find("body-w")
	if codeI.W <= 0 || codeI.W != codeW.W || bodyI.W == bodyW.W {
		t.Fatal("the code face is not monospaced", codeI, codeW, bodyI, bodyW)
	}
	open("narrow.txt")
	if p.resources.code == nil || p.resources.code.Buffer.Language() != nil || p.resources.code.Buffer.String() != words("iiii") {
		t.Fatal("plain text did not open as plain code-face text")
	}
	open("README.md")
	if _, found := tester.Find("Resource document"); !found || !tester.HasText("说明文档") {
		t.Fatal("Markdown lost its rendered reading view")
	}
}

// G2-21: a 4 KiB range boundary inside a Chinese character made the whole
// range look like bytes, so a Chinese Markdown file showed as hex on every
// page. Each range now ends on a whole character and still reads as the
// document. A raster file opens as an image with a separate byte viewer.
func TestWorkspaceResourceChineseRangesStayTextAndImageOpens(t *testing.T) {
	p, session := resourcePageFixture(t)
	var doc strings.Builder
	doc.WriteString("# 中文说明\n\n")
	for i := 0; doc.Len() < 140000; i++ {
		fmt.Fprintf(&doc, "第%03d段：资料、执行与成果各有位置。\n\n", i)
	}
	writeResourceFiles(t, session.Workspace, map[string]string{"说明.md": doc.String(), "logo.png": string(projectImageFixture(t))})
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	settleResource(t, p, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && resourceFilesCount(p) == 2 })
	index := p.workspaceActiveResource().ID
	connectionClick(t, tester, "Open resource 说明.md")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "说明.md" })
	var read strings.Builder
	for pages := 0; ; pages++ {
		body := p.resources.page.Body
		if body.Binary || !utf8.Valid(body.Data) || tester.HasText("这段内容不是文本") || tester.HasText("二进制文件") {
			t.Fatalf("Chinese range %d showed as bytes", pages)
		}
		if _, found := tester.Find("Resource document"); !found {
			t.Fatalf("Chinese range %d lost the Markdown reading view", pages)
		}
		read.Reset()
		read.Write(body.Data)
		if !body.HasMore {
			break
		}
		offset := body.NextOffset
		connectionClick(t, tester, "继续读取")
		settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.NextOffset > offset })
	}
	if read.String() != doc.String() {
		t.Fatal("reading range by range lost or repeated characters at the boundaries")
	}
	p.activateWorkspaceResource(index)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && resourceFilesCount(p) == 2 })
	connectionClick(t, tester, "Open resource logo.png")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "logo.png" })
	if !p.resources.page.Body.Binary || len(p.resources.page.Body.Data) != 0 || !tester.HasText("查看二进制") || !tester.HasText("logo.png") {
		t.Fatalf("the image did not keep original bytes behind an explicit action: %q", tester.Texts())
	}
	if _, found := tester.Find("Actual resource bytes"); found || p.resources.filePages[index].binary != nil {
		t.Fatal("binary file showed its bytes before the person asked")
	}
	assertWorkspaceFileBinaryInHeader(t, tester, "查看二进制", false)
	assertProjectImageAspect(t, tester)
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-file-image-preview.png")
	bitmap := p.resources.fileImage.bitmap
	connectionClick(t, tester, "查看二进制")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.raw })
	assertWorkspaceFileBinaryInHeader(t, tester, "返回图片", true)
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-file-image-binary.png")
	viewBefore := p.resources.filePages[index].binary
	connectionClick(t, tester, "返回图片")
	assertProjectImageAspect(t, tester)
	if p.resources.fileImage.bitmap != bitmap || p.resources.filePages[index].binary != viewBefore || p.resources.loading {
		t.Fatal("returning to the image discarded the decoded preview or its raw range")
	}
	doubleClickWorkspaceFile(t, tester, "Open resource logo.png")
	settleResource(t, p, tester, func() bool {
		return !p.resources.loading && p.workspaceActiveResource().Kind == "file" && p.resources.page.Body.Title == "logo.png"
	})
	assertProjectImageAspect(t, tester)
	if p.resources.fileImage.bitmap != bitmap {
		t.Fatal("pinning the same revision decoded another bitmap")
	}
	assertWorkspaceFileBinaryInHeader(t, tester, "查看二进制", false)
	connectionClick(t, tester, "查看二进制")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && len(p.resources.page.Body.Data) > 0 })
	table, found := tester.Find("Actual resource bytes")
	ascii, foundASCII := tester.Find(".PNG")
	if !foundASCII {
		ascii, foundASCII = tester.Find(".PNG....")
	}
	if !found || !foundASCII || ascii.X+ascii.W > table.X+table.W || p.resources.code != nil || !tester.HasText("89 50 4e 47") {
		t.Fatal("explicit raw view did not show the exact bytes as hex and ASCII", tester.Texts())
	}
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-file-binary-hex.png")
	assertWorkspaceFileBinaryInHeader(t, tester, "查看文件结构", false)
	if _, old := tester.AccessByRole(ui.RoleButton, "结构字段"); old || tester.HasText("已读 ") {
		t.Fatal("the byte viewer kept its old toolbar", tester.Texts())
	}
	connectionClick(t, tester, "查看文件结构")
	assertWorkspaceFileBinaryInHeader(t, tester, "返回十六进制", true)
	for _, label := range []string{"Binary format fields", "Width", "00000010", "字节数", "值"} {
		if !tester.HasText(label) {
			t.Fatal("PNG inspection did not show its parsed fields", label, tester.Texts())
		}
	}
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-file-binary-fields.png")
	connectionClick(t, tester, "Interlace method")
	view := p.resources.filePages[p.workspaceActiveFilePreview().ID].binary
	assertWorkspaceFileBinaryInHeader(t, tester, "查看文件结构", false)
	beforeRowBytes := view.hexRowBytes
	if view.selectedOffset != 28 || beforeRowBytes <= 0 || view.selectedHexRow != 28/beforeRowBytes || !tester.HasText(fmt.Sprintf("%08X", (28/beforeRowBytes)*beforeRowBytes)) {
		t.Fatal("the structure field did not jump to its byte row", beforeRowBytes, view.selectedOffset, view.selectedHexRow, tester.Texts())
	}
	connectionClick(t, tester, "项目文件树")
	if view.hexRowBytes <= beforeRowBytes || view.selectedOffset != 28 || view.selectedHexRow != 28/view.hexRowBytes || !tester.HasText(fmt.Sprintf("%08X", (28/view.hexRowBytes)*view.hexRowBytes)) {
		t.Fatal("hiding the tree lost the field's selected offset", view.hexRowBytes, view.selectedOffset, view.selectedHexRow)
	}
	tester.SetZoom(2)
	selected := 28 / view.hexRowBytes
	first, last := view.hex.Visible()
	if view.selectedOffset != 28 || view.selectedHexRow != selected || selected < first || selected > last {
		t.Fatal("zoom lost the selected byte offset", view.hexRowBytes, view.selectedOffset, view.selectedHexRow, first, last)
	}
}

func TestWorkspaceCloseOtherTabsKeepsMenuTargetAcrossReopen(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 960, 680)
	s := p.workspaceResourceSession()
	settleResource(t, p, tester, func() bool { return s.loaded })
	p.openWorkspacePanel()
	for _, item := range []struct{ kind, title string }{{"files", "Files"}, {"artifacts", "Originals"}, {"processes", "Processes"}} {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: item.kind, Title: item.title, BranchID: session.ActiveBranchID})
	}
	keep := s.view.Tabs[1].ID
	settleResource(t, p, tester, func() bool { return !s.saving && s.changed == s.saved && !p.resources.loading })
	before := s.view.Revision
	if err := tester.RightClick("Select resource Originals"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("关闭其他标签"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { return !s.saving && s.changed == s.saved })
	saved, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || len(saved.Tabs) != 1 || saved.Tabs[0].ID != keep || saved.Active != keep || saved.Revision != before+1 {
		t.Fatal("unexpected persisted tabs", saved, err)
	}
	if err := tester.RightClick("Select resource Originals"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("关闭其他标签"); err == nil {
		t.Fatal("single tab offered close others")
	}
}

func TestWorkspaceCloseAllTabsReleasesViewsAndKeepsDraft(t *testing.T) {
	p, session := resourcePageFixture(t)
	p.model.Draft = "未发送的工作说明"
	tester := resourceTester(p, 960, 680)
	s := p.workspaceResourceSession()
	settleResource(t, p, tester, func() bool { return s.loaded })
	p.openWorkspacePanel()
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "Files", BranchID: session.ActiveBranchID})
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifacts", Title: "Originals", BranchID: session.ActiveBranchID})
	settleResource(t, p, tester, func() bool { return !p.resources.loading && !s.saving && s.changed == s.saved })
	before := s.view.Revision
	forgotten := map[string]int{}
	for _, tab := range s.view.Tabs {
		s.scroll[tab.ID] = &ui.ScrollState{}
		forgotten[tab.ID] = 0
	}
	p.resourcePanels = append(p.resourcePanels, workspacePanel{forget: func(id string) { forgotten[id]++ }})
	if err := tester.RightClick("Select resource Files"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("关闭全部标签"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { return !s.saving && s.changed == s.saved })
	for id, count := range forgotten {
		if count != 1 || s.scroll[id] != nil {
			t.Fatal("retained closed view", id, count)
		}
	}
	saved, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || saved.Active != "" || len(saved.Tabs) != 0 || saved.Focused || saved.Collapsed || saved.Revision != before+1 {
		t.Fatal("unexpected persisted tabs", saved, err)
	}
	if _, ok := tester.Find("Resource empty state"); !ok || p.model.Draft != "未发送的工作说明" || p.selected != session.ID {
		t.Fatal("close all changed the conversation or hid the launcher")
	}
	connectionClick(t, tester, "项目文件")
	if active := p.workspaceActiveResource(); active == nil || active.Kind != "files" {
		t.Fatal("pane cannot reopen after closing tabs")
	}
}

func TestWorkspaceMiddleClickClosesOnlyPressedTab(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 1240, 680)
	s := p.workspaceResourceSession()
	settleResource(t, p, tester, func() bool { return s.loaded })
	p.openWorkspacePanel()
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "Files", BranchID: session.ActiveBranchID})
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifacts", Title: "Originals", BranchID: session.ActiveBranchID})
	activeID := s.view.Active
	settleResource(t, p, tester, func() bool { return !s.saving && s.changed == s.saved })
	target, ok := tester.Find("Select resource Files")
	if !ok {
		t.Fatal("missing background tab")
	}
	x, y := target.X+target.W/2, target.Y+target.H/2
	const middle = 2
	tester.PressButton(middle, x, y)
	tester.ReleaseButton(middle, x, y+100)
	tester.PressButton(middle, x, y)
	tester.CancelPress()
	if len(s.view.Tabs) != 2 || s.view.Active != activeID {
		t.Fatal("canceled gesture changed tabs", s.view)
	}
	tester.PressButton(middle, x, y)
	if len(s.view.Tabs) != 2 || s.view.Active != activeID {
		t.Fatal("middle press activated or closed a tab", s.view)
	}
	tester.ReleaseButton(middle, x, y)
	settleResource(t, p, tester, func() bool { return !s.saving && s.changed == s.saved })
	saved, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || len(saved.Tabs) != 1 || saved.Tabs[0].ID != activeID || saved.Active != activeID {
		t.Fatal("middle release did not close just the background tab", saved, err)
	}
}

func TestResourceCloseShortcutUsesCurrentFocus(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := ui.NewTester(func(c *ui.Context) { c.DisableAnimations(); p.Build(c) }, 1280, 740)
	s := p.workspaceResourceSession()
	settleResource(t, p, tester, func() bool { return s.loaded })
	p.openWorkspacePanel()
	for _, kind := range []string{"artifacts", "files"} {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: kind, Title: kind, BranchID: session.ActiveBranchID})
	}
	settleResource(t, p, tester, func() bool { return !s.saving && !p.resources.loading })
	connectionClick(t, tester, "Select resource artifacts")
	tester.Key(ui.Cmd, ui.KeyW)
	if len(s.view.Tabs) != 1 || s.view.Tabs[0].Kind != "files" {
		t.Fatalf("resource shortcut left %+v", s.view.Tabs)
	}
	// An explicit chat focus must override a previous hit in the resource pane.
	p.resources.panelFocus = false
	p.resources.shellFocus = true
	p.resources.panelPointer = true
	p.closeFocusedResourceOrWindow()
	if len(s.view.Tabs) != 1 {
		t.Fatal("chat shortcut removed a resource")
	}
	settleResource(t, p, tester, func() bool { return !s.saving })
}

func TestResourceMoveToChosenWindowAndReturn(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 1240, 740)
	s := p.workspaceResourceSession()
	settleResource(t, p, tester, func() bool { return s.loaded })
	p.openWorkspacePanel()
	for _, item := range []struct{ kind, title string }{{"files", "Files"}, {"artifacts", "Originals"}, {"tasks", "Tasks"}} {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: item.kind, Title: item.title, BranchID: session.ActiveBranchID})
	}
	settleResource(t, p, tester, func() bool { return !s.saving })
	a, b := NewNativePage(p.Service), NewNativePage(p.Service)
	m := &nativeWindows{pages: map[*NativePage]struct{}{p: {}, a: {}, b: {}}, resourceOrigins: map[*NativePage]*NativePage{a: p, b: p}}
	p.resourceWindows = m
	tabs := hub.CloneWorkspaceView(s.view).Tabs
	for i, target := range []*NativePage{a, b} {
		target.selected, target.resources.session = session.ID, session.ID
		target.resources.popout = session.ID + "\x00" + tabs[i].ID
		target.resourceWindows = m
		target.resourceWindowNumber = uint64(i + 2)
		if err := m.transferResource(p, target, session.ID, tabs[i].ID); err != nil {
			t.Fatal(err)
		}
		settleResource(t, p, tester, func() bool { return !s.saving })
	}
	if err := tester.RightClick("Select resource Tasks"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("移入资料窗 3 · Originals"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { return !s.saving })
	if len(s.view.Tabs) != 0 || len(a.workspaceResourceSession().view.Tabs) != 1 || len(b.workspaceResourceSession().view.Tabs) != 2 || b.workspaceActiveResource().ID != tabs[2].ID {
		t.Fatal("move changed the wrong window or tab")
	}
	if v, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID); err != nil || len(v.Tabs) != 3 {
		t.Fatal("restart would discard detached locations", v, err)
	}
	if !m.prepareResourceReturn(b) || m.forgetPage(b) != p || len(s.view.Tabs) != 2 || s.view.Active != tabs[2].ID || len(s.parked) != 1 {
		t.Fatal("return lost the selected tab or stole the other window's tab", s.view, s.parked)
	}
	settleResource(t, p, tester, func() bool { return !s.saving })
}

func TestPinnedPanelFollowsCurrentSessionAndSurvivesRestart(t *testing.T) {
	p, first := resourcePageFixture(t)
	store := p.Service.Store.(hub.PreferencesStore)
	prefs, err := product.NewPreferencesService(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	p.Service.Preferences = prefs
	t.Cleanup(func() { _ = prefs.Close(context.Background()) })
	tester := resourceTester(p, 1240, 740)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	p.openWorkspacePanel()
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "files", Title: "Files", BranchID: first.ActiveBranchID})
	settleResource(t, p, tester, func() bool { return !p.workspaceResourceSession().saving })
	if err := tester.RightClick("Select resource Files"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("跨会话固定面板"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { return !p.uiPluginSettings.saving })
	second, err := p.Service.Create(t.Context(), "second", "")
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := product.NewPreferencesService(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close(context.Background())
	p.Service.Preferences = reopened
	p.selected = second.ID
	p.detail, err = p.Service.Store.Detail(t.Context(), second.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.selectWorkspaceResources(second.ID)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, tester, "Pinned panel 项目文件")
	if tab := p.workspaceActiveResource(); tab == nil || tab.BranchID != second.ActiveBranchID || p.workspaceResourceSession().view.SessionID != second.ID || tab.File != nil {
		t.Fatal("pinned panel carried a foreign source", tab)
	}
	if err := tester.RightClick("Select resource 项目文件"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("取消跨会话固定"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { return !p.uiPluginSettings.saving && !p.workspaceResourceSession().saving })
	if reopened.Snapshot().PinnedPanels.Contains("files") {
		t.Fatal("unpin did not persist")
	}
}

func TestResourceGroupsMoveFocusGeometryAndRestore(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 880)
	s := p.workspaceResourceSession()
	settleResource(t, p, tester, func() bool { return s.loaded })
	p.openWorkspacePanel()
	for _, x := range []struct{ k, title string }{{"artifacts", "A"}, {"processes", "P"}, {"agents", "B"}, {"files", "F"}} {
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: x.k, Title: x.title, BranchID: session.ActiveBranchID})
	}
	settleResource(t, p, tester, func() bool { return !s.saving && !p.resources.loading })
	ids := hub.CloneWorkspaceView(s.view).Tabs
	for i, side := range []string{"left", "top", "bottom"} {
		// Selecting first scrolls it into view if the strip overflowed.
		p.activateWorkspaceResource(ids[i].ID)
		tester.Frame()
		label := "Select resource " + p.workspacePanelTab(&ids[i]).label
		if err := tester.RightClick(label); err != nil {
			t.Fatal(err)
		}
		if err := tester.ChooseMenuItem("移到聊天区" + resourceDocks[i+1].label); err != nil {
			t.Fatal(err)
		}
		settleResource(t, p, tester, func() bool { return !s.saving })
		g := p.dockReaders[side]
		if g == nil || g.workspaceActiveResource().ID != ids[i].ID || !tester.Focused(label) {
			t.Fatalf("lost %s identity or keyboard focus", side)
		}
	}
	check := func(view *ui.Tester, stacked bool) {
		chat, ok := view.Find("Workspace main surface")
		if !ok {
			t.Fatal("chat missing")
		}
		for _, side := range []string{"left", "top", "bottom"} {
			group, ok := view.Find("Resource group " + side)
			if !ok || group.W <= 0 || group.H <= 0 {
				t.Fatal("group missing", side)
			}
			b, c := group, chat
			if side == "left" && !stacked && b.X+b.W > c.X+1 || (side == "top" || side == "left" && stacked) && b.Y+b.H > c.Y+1 || side == "bottom" && b.Y < c.Y+c.H-1 {
				t.Fatalf("%s overlaps chat: group %+v chat %+v", side, b, c)
			}
		}
	}
	check(tester, false)
	narrow := ui.NewTester(workspaceStaticView(p), 900, 680)
	check(narrow, true)
	v, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || len(v.Tabs) != 4 {
		t.Fatal(v, err)
	}
	p.releaseDockReaders()
	p.reloadWorkspaceResources()
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	tester.Frame()
	check(tester, false)
	for i, side := range []string{"left", "top", "bottom"} {
		if q := p.dockReaders[side].workspaceActiveResource(); q == nil || q.ID != ids[i].ID || q.BranchID != session.ActiveBranchID {
			t.Fatal("wrong restored group", side, q)
		}
	}
	p.dockReaders["top"].moveResourceToGroup(ids[1].ID, "")
	settleResource(t, p, tester, func() bool { return !p.workspaceResourceSession().saving })
	if p.workspaceActiveResource().ID != ids[1].ID {
		t.Fatal("return to right failed")
	}
	p.releaseDockReaders()
}

func TestResourceGroupsKeepIndependentEvidenceReaders(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 900)
	s := p.workspaceResourceSession()
	settleResource(t, p, tester, func() bool { return s.loaded })
	p.openWorkspacePanel()
	for _, side := range []string{"left", "bottom"} {
		art, err := p.Service.UploadReader(t.Context(), session.ID, side+".txt", strings.NewReader("contents of "+side))
		if err != nil {
			t.Fatal(err)
		}
		p.openWorkspaceResource(hub.WorkspaceTab{Kind: "artifact", Title: side, URI: art.Reference.URI, BranchID: session.ActiveBranchID})
		p.moveResourceToGroup(p.workspaceActiveResource().ID, side)
	}
	settleResource(t, p, tester, func() bool {
		for _, side := range []string{"left", "bottom"} {
			if got := p.dockReaders[side].resources.page.Body.Data; string(got) != "contents of "+side {
				return false
			}
		}
		return !s.saving
	})
	g := p.dockReaders["left"]
	// Closing one reader must leave the other reader and its original bytes alone.
	g.closeWorkspaceResource(g.workspaceActiveResource().ID)
	settleResource(t, p, tester, func() bool { return !s.saving })
	if got := p.dockReaders["bottom"].resources.page.Body.Data; string(got) != "contents of bottom" {
		t.Fatalf("closing left released the bottom reader: %q", got)
	}
	p.releaseDockReaders()
}
