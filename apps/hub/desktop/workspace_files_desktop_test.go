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

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func resourceFilesCount(p *NativePage) int {
	t := p.workspaceActiveFileTree()
	if t == nil {
		return -1
	}
	f := t.folders["."]
	if f == nil || !f.loaded {
		return -1
	}
	return len(f.listing.Entries)
}

func refreshWorkspaceFilesFromTreeMenu(t *testing.T, tester *ui.Tester) {
	t.Helper()
	pane, hasPane := tester.Find("File preview project tree")
	header, hasHeader := tester.Find("Project files search")
	if !hasPane || !hasHeader {
		t.Fatal("missing project tree or its toolbar", pane, header)
	}
	// Use the near edge of the header, away from the text field's own menu.
	tester.RightClickAt(pane.X+theme.Space1, header.Y+header.H/2)
	if err := tester.ChooseMenuItem("刷新项目文件"); err != nil {
		t.Fatal(err)
	}
}

func doubleClickWorkspaceFile(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	tester.Advance(time.Second)
	row, ok := tester.Find(label)
	if !ok || row.W <= 0 || row.H <= 0 {
		t.Fatal("file row is missing", label, row)
	}
	x, y := row.X+row.W/2, row.Y+row.H/2
	tester.Move(x, y)
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if after, ok := tester.Find(label); !ok || x < after.X || x >= after.X+after.W || y < after.Y || y >= after.Y+after.H {
		t.Fatal("previewing moved the row away from the pointer before the second click", label, row, after)
	}
	tester.ClickAt(x, y)
	tester.Frame()
}

func assertWorkspaceFileTreeInsets(t *testing.T, tester *ui.Tester) (ui.Rect, ui.Rect) {
	t.Helper()
	reader, hasReader := tester.Find("Project file reading surface")
	preview, hasPreview := tester.Find("Project file preview")
	tree, hasTree := tester.Find("File preview project tree")
	search, hasSearch := tester.Find("Search project files")
	gap := workspaceRegionGap
	nearGap := func(size, want float32) bool { return math.Abs(float64(size-want)) < .05 }
	if !hasReader || !hasPreview || !hasTree || preview.W <= 0 || preview.Y != reader.Y || preview.H != reader.H ||
		tree.W < 116 || tree.W > theme.SizeNavigation || tree.H <= 0 ||
		!nearGap(tree.X-reader.X, gap) || tree.Y != reader.Y ||
		!nearGap(preview.X-tree.X-tree.W, gap) || !nearGap(reader.X+reader.W-preview.X-preview.W, 0) || !nearGap(reader.Y+reader.H-tree.Y-tree.H, gap) ||
		!hasSearch || !nearGap(search.Y-tree.Y, 1+theme.Space2) {
		t.Fatal("file tree outer or inner spacing diverged from the reading layout", reader, preview, tree, search)
	}
	return reader, tree
}

func assertWorkspaceFileTreePaint(t *testing.T, tester *ui.Tester, reader, tree ui.Rect, dark bool) {
	t.Helper()
	palette := theme.For(dark)
	frame := tester.Image()
	check := func(x, y float32, want theme.Color) {
		t.Helper()
		got := frame.RGBAAt(int(x), int(y))
		if got.R != want.R || got.G != want.G || got.B != want.B {
			t.Fatalf("file tree pixel at %.1f, %.1f dark=%v = %v, want %v", x, y, dark, got, want)
		}
	}
	midX, midY := tree.X+tree.W/2, tree.Y+tree.H/2
	gap := workspaceRegionGap
	for x := tree.X - gap; x < tree.X; x++ {
		check(x, midY, palette.Surface)
	}
	check(midX, reader.Y-1, palette.Surface)
	check(midX, reader.Y+reader.H-gap/2, palette.Surface)
	check(tree.X+tree.W+gap/2, midY, palette.Surface)
	check(tree.X+1, tree.Y+1, palette.Surface)
	check(midX, reader.Y, palette.Border)
	check(midX, tree.Y+tree.H-1, palette.Border)
	check(midX, midY, palette.Subtle)
}

type delayedFileListingStore struct {
	product.ServiceStore
	armed                                atomic.Bool
	entered, canceled, release, returned chan struct{}
}

func (s *delayedFileListingStore) Detail(ctx context.Context, id string) (hub.Detail, error) {
	detail, err := s.ServiceStore.Detail(ctx, id)
	if s.armed.CompareAndSwap(true, false) {
		close(s.entered)
		<-ctx.Done()
		close(s.canceled)
		<-s.release
		close(s.returned)
	}
	return detail, err
}

func TestWorkspaceFilesCanceledListingCannotReplaceReopenedTree(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"main.go": "package main\n"})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	store := &delayedFileListingStore{ServiceStore: p.Service.Store, entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{})}
	store.armed.Store(true)
	p.Service.Store = store
	defer func() {
		p.stopWorkspaceFiles()
		select {
		case <-store.release:
		default:
			close(store.release)
		}
	}()
	openWorkspaceFilesForTest(t, p, tester)
	select {
	case <-store.entered:
	case <-time.After(time.Second):
		t.Fatal("listing did not start")
	}
	old := p.workspaceActiveFileTree().folders["."]
	p.workspaceActiveFileTree().openFirst = true
	p.collapseWorkspaceResources()
	if p.workspaceActiveFileTree().openFirst {
		t.Fatal("collapse retained an unconsumed Enter action")
	}
	select {
	case <-store.canceled:
	case <-time.After(time.Second):
		t.Fatal("collapse did not cancel listing")
	}
	p.openWorkspaceResources()
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	current := p.workspaceActiveFileTree().folders["."]
	close(store.release)
	<-store.returned
	settleResource(t, p, tester, func() bool { return !hasHeadlessUpdates(p) })
	if current == old || p.workspaceActiveFileTree().folders["."] != current || current.problem != "" || !current.loaded {
		t.Fatal("late canceled read replaced the new listing")
	}
}

func TestWorkspaceFilesCanceledPreviewCannotReplaceNewSelection(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"a.txt": "first file", "b.txt": "second file"})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 2 })
	store := &delayedFileListingStore{ServiceStore: p.Service.Store, entered: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{}), returned: make(chan struct{})}
	p.Service.Store = store
	t.Cleanup(func() {
		p.closeWorkspaceResources()
		select {
		case <-store.release:
		default:
			close(store.release)
		}
	})
	store.armed.Store(true)
	connectionClick(t, tester, "Open resource a.txt")
	select {
	case <-store.entered:
	case <-time.After(time.Second):
		t.Fatal("first preview did not start")
	}
	connectionClick(t, tester, "Open resource b.txt")
	select {
	case <-store.canceled:
	case <-time.After(time.Second):
		t.Fatal("second selection did not cancel the old preview")
	}
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "b.txt" })
	close(store.release)
	<-store.returned
	settleResource(t, p, tester, func() bool {
		view := p.workspaceResourceSession()
		return !view.saving && view.changed == view.saved
	})
	if p.resources.problem != "" || string(p.resources.page.Body.Data) != "second file" || p.workspaceActiveFileTree().selectedPath != "b.txt" {
		t.Fatal("a canceled source changed the new selection", p.resources.problem, p.resources.page.Body.Title)
	}
	view, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || len(view.Tabs) != 1 || view.Tabs[0].Kind != "files" || view.Tabs[0].File != nil {
		t.Fatal("temporary file selection entered the saved workspace view", view, err)
	}
}

func TestWorkspaceFilesMoreUsesCachedSortedLevel(t *testing.T) {
	p, session := resourcePageFixture(t)
	files := make(map[string]string)
	for i := 0; i < 205; i++ {
		files[fmt.Sprintf("f%03d.txt", i)] = ""
	}
	writeResourceFiles(t, session.Workspace, files)
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 205 })
	v := p.workspaceActiveFileTree()
	if len(v.folders["."].rows) != 201 {
		t.Fatal("first page did not show 200 names plus more")
	}
	writeResourceFiles(t, session.Workspace, map[string]string{"new.txt": "not yet listed"})
	viewport, _ := tester.Find("Project files tree")
	tester.Scroll(viewport.X+viewport.W/2, viewport.Y+viewport.H/2, 0, 100000)
	connectionClick(t, tester, "显示更多")
	tester.Frame()
	if len(v.folders["."].rows) != 205 || resourceFilesCount(p) != 205 {
		t.Fatal("show more reread the folder or lost cached rows")
	}
	refreshWorkspaceFilesFromTreeMenu(t, tester)
	settleResource(t, p, tester, func() bool { return !v.refreshing && resourceFilesCount(p) == 206 })
}

func TestWorkspaceFilesTreeLazyKeyboardRefreshAndReadOnlyMenu(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"src/a.go": "package a\n", ".git/HEAD": "hidden", "node_modules/lib/x": "hidden", ".env": "never read", "a-other.go": "package other\n"})
	if err := os.Mkdir(filepath.Join(session.Workspace, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 6 })
	tree := p.workspaceActiveFileTree()
	tabID := p.workspaceActiveResource().ID
	if len(tree.folders) != 1 || tester.HasText("a.go") || !tester.HasText("受保护") || tester.HasText("已跳过") {
		t.Fatal("first list must keep protected-file context and omit skipped-directory reasons", tester.Texts())
	}
	skipped, ok := tester.Find("Open resource node_modules")
	if !ok || len(tree.children("node_modules")) != 0 {
		t.Fatal("skipped directory must be visible without children", skipped, tester.Texts())
	}
	nameCount := func() int {
		count := 0
		for _, title := range tester.Texts() {
			if title == "node_modules" {
				count++
			}
		}
		return count
	}
	withoutTooltip := nameCount()
	tester.Move(skipped.X+skipped.W/2, skipped.Y+skipped.H/2)
	tester.Advance(time.Second)
	if nameCount() <= withoutTooltip || tester.HasText("已跳过") {
		t.Fatal("hovering over a skipped directory should show its path only", tester.Texts())
	}
	connectionClick(t, tester, "Open resource node_modules")
	tester.Key(0, ui.KeyRight)
	if tree.outline.Open.Has("node_modules") {
		t.Fatal("click or Right expanded a skipped directory")
	}
	connectionClick(t, tester, "Open resource empty")
	settleResource(t, p, tester, func() bool { return tree.folders["empty"] != nil && tree.folders["empty"].loaded })
	if !tester.HasText("空文件夹") {
		t.Fatal("empty folder has no state")
	}
	connectionClick(t, tester, "Open resource src")
	settleResource(t, p, tester, func() bool { return tree.folders["src"] != nil && tree.folders["src"].loaded })
	if !tester.HasText("a.go") {
		t.Fatal("expanded folder did not list its child")
	}
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Frame()
		saveChatScreenshot(t, tester, fmt.Sprintf("f12-59-tree-dark=%v.png", dark))
	}
	// A Right key on an open directory selects its first child. Enter
	// opens that file; it does not re-run a tool or a model.
	tester.Key(0, ui.KeyRight)
	tester.Frame()
	if tree.selectedPath != "src/a.go" {
		t.Fatal("Right did not enter the folder", tree.selectedPath)
	}
	tester.Type("a")
	tester.Frame()
	if tree.selectedPath != "src/a.go" {
		t.Fatal("type selection escaped its folder", tree.selectedPath)
	}
	tester.Key(0, ui.KeyEnter)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "src/a.go" })
	p.activateWorkspaceResource(tabID)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 6 })
	if !tree.outline.Open.Has("src") {
		t.Fatal("switching tabs lost expansion")
	}
	var revealed string
	p.data.showItem = func(path string) error { revealed = path; return nil }
	if err := tester.RightClick("Open resource src/a.go"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("在 Finder 中显示"); err != nil {
		t.Fatal(err)
	}
	if revealed != filepath.Join(session.Workspace, "src/a.go") {
		t.Fatal("Finder reveal got another path", revealed)
	}
	// Refresh keeps the selected path, and falls back to its nearest
	// existing parent after that file is removed.
	refreshWorkspaceFilesFromTreeMenu(t, tester)
	settleResource(t, p, tester, func() bool { return !tree.refreshing })
	if tree.selectedPath != "src/a.go" {
		t.Fatal("refresh lost selection", tree.selectedPath)
	}
	if err := os.Remove(filepath.Join(session.Workspace, "src/a.go")); err != nil {
		t.Fatal(err)
	}
	refreshWorkspaceFilesFromTreeMenu(t, tester)
	settleResource(t, p, tester, func() bool { return !tree.refreshing })
	tester.Frame()
	if tree.selectedPath != "src" {
		t.Fatal("refresh did not select the existing parent", tree.selectedPath)
	}
	writeResourceFiles(t, session.Workspace, map[string]string{"src/vendor/lib/x": "hidden"})
	connectionClick(t, tester, "Search project files")
	tester.Type("vendor")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool { return tree.matched == "vendor" })
	result, ok := tester.Find("src/vendor")
	if !ok || len(tree.matches) != 1 || tree.matches[0].Path != "src/vendor" || !tree.matches[0].Skipped ||
		tester.HasText("已跳过") || tester.HasText("回车打开首项") {
		t.Fatal("search should show only the disabled directory without reason text", tree.matches, tester.Texts())
	}
	tester.ClickAt(result.X+result.W/2, result.Y+result.H/2)
	connectionClick(t, tester, "Search project files")
	tester.Key(0, ui.KeyEnter)
	if tree.query != "vendor" || tree.outline.Open.Has("src/vendor") || p.workspaceActiveResource().ID != tabID {
		t.Fatal("click or Enter activated a skipped search result")
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("browsing executed")
	}
}

func TestWorkspaceFilesRefreshFromContextAndKeyboardWhileEmpty(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 304, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 0 })
	for _, label := range []string{"Refresh project files", "只看改动"} {
		if _, visible := tester.Find(label); visible {
			t.Fatal("the empty tree showed an unnecessary shortcut", label)
		}
	}
	writeResourceFiles(t, session.Workspace, map[string]string{"found.txt": "one"})
	connectionClick(t, tester, "Search project files")
	tester.Key(0, ui.KeyF5)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	if !tester.Focused("Search project files") || !tester.HasText("found.txt") {
		t.Fatal("keyboard refresh lost the search focus or new file")
	}
	if err := os.Remove(filepath.Join(session.Workspace, "found.txt")); err != nil {
		t.Fatal(err)
	}
	refreshWorkspaceFilesFromTreeMenu(t, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 0 })
	writeResourceFiles(t, session.Workspace, map[string]string{"again.txt": "two"})
	body, shown := tester.Find("Project files body")
	if !shown {
		t.Fatal("the empty project still needs a tree surface", body)
	}
	tester.RightClickAt(body.X+body.W/2, body.Y+body.H-theme.Space4)
	if err := tester.ChooseMenuItem("刷新项目文件"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	if !tester.HasText("again.txt") || p.workspaceActiveFilePreview() != nil {
		t.Fatal("scoped empty-tree refresh replaced the preview or lost the new file")
	}
}

func TestWorkspaceFilesSearchOpensFirstNameMatchAndEscRestoresTree(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"login/z.txt": "path only", "z/login.go": "package z\n", "login.md": "# Login\n"})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 3 })
	id := p.workspaceActiveResource().ID
	connectionClick(t, tester, "Search project files")
	tester.Type("login")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool { v := p.workspaceActiveFileTree(); return v.index != nil && v.matched == "login" })
	v := p.workspaceActiveFileTree()
	if len(v.matches) != 4 || !v.matches[0].NameMatch || v.matches[3].NameMatch {
		t.Fatal("search is not name-first", v.matches)
	}
	if tester.HasText("回车打开首项") {
		t.Fatal("the shortcut must not occupy a search result row")
	}
	tester.Key(0, ui.KeyTab)
	if tester.Focused("Search project files") || tester.HasText("回车打开首项") {
		t.Fatal("search still advertises its shortcut after losing focus")
	}
	connectionClick(t, tester, "Search project files")
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Frame()
		saveChatScreenshot(t, tester, fmt.Sprintf("f12-59b-search-dark=%v.png", dark))
		row, ok := tester.Find("Open resource z/login.go")
		if !ok || row.W <= 16 || row.H <= 8 {
			t.Fatal("search result is missing or clipped", row)
		}
		tester.Move(row.X+row.W-8, row.Y+row.H/2)
		pixel := tester.Image().RGBAAt(int(row.X+row.W-8), int(row.Y+row.H/2))
		hover := theme.For(dark).Hover
		if pixel.R != hover.R || pixel.G != hover.G || pixel.B != hover.B || v.result != 0 {
			t.Fatal("hover should highlight the full result row without changing keyboard selection", pixel, hover, v.result)
		}
	}
	// The input's Enter always opens the first result, even when a
	// previous keyboard interaction selected another result.
	v.result = 3
	tester.Key(0, ui.KeyEnter)
	settleResource(t, p, tester, func() bool {
		return p.workspaceActiveResource().Kind != "files" || p.workspaceActiveFileTree().query == ""
	})
	// The first match is the login directory: tree selection is revealed.
	if p.workspaceActiveResource().ID != id || v.selectedPath != "login" {
		t.Fatal("Enter did not reveal the first folder", v.selectedPath)
	}
	connectionClick(t, tester, "Search project files")
	tester.Type("login.go")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool { return v.matched == "login.go" })
	tester.Key(0, ui.KeyEnter)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "z/login.go" })
	if p.workspaceActiveResource().ID != id || len(p.workspaceResourceSession().view.Tabs) != 1 {
		t.Fatal("Enter in search should preview the first match in the current tab")
	}
	connectionClick(t, tester, "Search project files")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if v.query != "" || v.selectedPath != "login" {
		t.Fatal("Esc lost the tree's chosen path", v.query, v.selectedPath)
	}
}

func TestWorkspaceFilesTreeKeepsHierarchyInNarrowLightAndDarkPanes(t *testing.T) {
	p, session := resourcePageFixture(t)
	const file = "src/ui/tree/row/render/code/widgets/shared/item.go"
	segments := strings.Split(file, "/")
	paths := make([]string, len(segments))
	for i := range paths {
		paths[i] = strings.Join(segments[:i+1], "/")
	}
	writeResourceFiles(t, session.Workspace, map[string]string{
		file: "package row\n", "README.md": "# Project\n", "settings.json": `{}`, "logo.png": "fixture",
	})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 4 })
	for _, dir := range paths[:len(paths)-1] {
		connectionClick(t, tester, "Open resource "+dir)
		settleResource(t, p, tester, func() bool {
			folder := p.workspaceActiveFileTree().folders[dir]
			return folder != nil && folder.loaded
		})
	}
	if _, shown := tester.Find("只看改动"); shown {
		t.Fatal("file options advertised Git without an available Git service")
	}
	if _, found := tester.Find(p.workspaceFilesTitle()); found {
		t.Fatal("file tree shows a duplicate project title", tester.Texts())
	}
	// Keep one preview across all frames. Repeated clicks can pin a second
	// tab when two captures fall within the native double-click interval.
	connectionClick(t, tester, "Open resource "+file)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == file })
	for _, width := range []int{600, 432, 304} {
		tester.SetSize(width, 700)
		step, visibleLevels := theme.Space3, len(paths)-1
		switch width {
		case 432:
			visibleLevels = 5
		case 304:
			step, visibleLevels = theme.Space2, 4
		}
		for _, dark := range []bool{false, true} {
			tester.SetDark(dark)
			tester.Move(1, 1)
			search, hasSearch := tester.Find("Search project files")
			pane, _ := tester.Find("File preview project tree")
			root, _ := tester.Find("Open resource src")
			if !hasSearch || search.W < 2*theme.FontSizeBody || math.Abs(float64(search.X+search.W-pane.X-pane.W+2*theme.Space2+1)) > .5 || search.Y+search.H > root.Y {
				t.Fatal("the input should use all toolbar space when filtering is unavailable", width, dark, search, pane, root)
			}
			palette := theme.For(dark)
			assertPixel := func(x, y float32, want theme.Color) {
				t.Helper()
				got := tester.Image().RGBAAt(int(x), int(y))
				if got.R != want.R || got.G != want.G || got.B != want.B {
					t.Fatalf("tree pixel at %.1f, %.1f at width %d dark=%v = %v, want %v", x, y, width, dark, got, want)
				}
			}
			for i, relative := range paths {
				bounds, found := tester.Find("Open resource " + relative)
				if !found || bounds.H != theme.ControlRow || bounds.X != root.X || bounds.W != root.W || bounds.Y != root.Y+float32(i)*theme.ControlRow {
					t.Fatal("hierarchy rows must stay compact with full-width hit targets", relative, bounds, root)
				}
				for level := range min(i, visibleLevels) {
					x := bounds.X + theme.Space2 + theme.IconSmall/2 + float32(level*step)
					assertPixel(x, bounds.Y+2, palette.Border)
				}
			}
			if len(p.workspaceResourceSession().view.Tabs) != 1 || p.resources.page.Body.Title != file {
				t.Fatal("file preview changed across appearances", width, dark)
			}
			selected, _ := tester.Find("Open resource " + file)
			assertPixel(selected.X+selected.W-8, selected.Y+selected.H/2, palette.Border)
			hover, _ := tester.Find("Open resource settings.json")
			tester.Move(hover.X+hover.W-8, hover.Y+hover.H/2)
			assertPixel(hover.X+hover.W-8, hover.Y+hover.H/2, palette.Hover)
			tester.Move(1, 1)
			saveChatScreenshot(t, tester, fmt.Sprintf("project-files-tree-depth-%d-dark=%v.png", width, dark))
		}
	}
	connectionClick(t, tester, "Search project files")
	tester.Type(file)
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool {
		tree := p.workspaceActiveFileTree()
		return tree.matched == file && len(tree.matches) == 1
	})
	_, pane := assertWorkspaceFileTreeInsets(t, tester)
	search, hasSearch := tester.Find("Search project files")
	result, hasResult := tester.Find("Open resource " + file)
	if !hasSearch || search.X < pane.X || search.X+search.W > pane.X+pane.W || search.W < 2*theme.FontSizeBody ||
		!hasResult || result.X < pane.X || result.X+result.W > pane.X+pane.W || result.Y < search.Y+search.H {
		t.Fatal("long path filtering overflowed the narrow tree card", search, result, pane)
	}
	connectionClick(t, tester, "Open resource "+file)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == file })
}

func TestWorkspaceFilesSearchKeepsPinnedFilesIndependent(t *testing.T) {
	p, session := resourcePageFixture(t)
	const first, second = "notes-a.md", "memo/notes-b.md"
	writeResourceFiles(t, session.Workspace, map[string]string{first: "# First notes\n", second: "# Second notes\n"})
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, tester, "Open resource workspace")
	connectionClick(t, tester, "Open resource tab")
	if err := tester.ChooseMenuItem("项目文件"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 2 })
	projectID := p.workspaceActiveResource().ID
	connectionClick(t, tester, "Search project files")
	tester.Type("notes")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool {
		tree := p.workspaceActiveFileTree()
		return tree.matched == "notes" && len(tree.matches) == 2
	})
	previewed := func(file string) bool {
		return !p.resources.loading && p.resources.page.Body.Title == file
	}
	pinned := func(file string) bool {
		return previewed(file) && p.workspaceActiveResource().Kind == "file"
	}
	doubleClickWorkspaceFile(t, tester, "Open resource "+first)
	settleResource(t, p, tester, func() bool { return pinned(first) })
	firstID := p.workspaceActiveResource().ID

	connectionClick(t, tester, "Open resource "+second)
	settleResource(t, p, tester, func() bool { return previewed(second) })
	if tabs := p.workspaceResourceSession().view.Tabs; p.workspaceActiveResource().ID != projectID || len(tabs) != 2 ||
		tabs[1].ID != firstID || workspacePreviewPath(&tabs[1]) != first {
		t.Fatal("search replaced the fixed file instead of the temporary preview", tabs)
	}
	connectionClick(t, tester, "Select resource "+first)
	settleResource(t, p, tester, func() bool { return pinned(first) })
	if !tester.HasText("First notes") {
		t.Fatal("the original fixed Markdown file is no longer rendered")
	}

	doubleClickWorkspaceFile(t, tester, "Open resource "+second)
	settleResource(t, p, tester, func() bool { return pinned(second) })
	if tabs := p.workspaceResourceSession().view.Tabs; len(tabs) != 3 || tabs[1].ID != firstID ||
		workspacePreviewPath(&tabs[1]) != first || !tester.HasText("Second notes") {
		t.Fatal("double-clicking a search result from a fixed file did not open a separate tab", tabs)
	}
	doubleClickWorkspaceFile(t, tester, "Open resource "+first)
	settleResource(t, p, tester, func() bool { return pinned(first) })
	if len(p.workspaceResourceSession().view.Tabs) != 3 || p.workspaceActiveResource().ID != firstID {
		t.Fatal("double-clicking a fixed search result duplicated its tab")
	}
}

func TestWorkspaceFilesFilterOnlyGitChangesKeepsBrowseAndPreview(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	const clean, updated, removed = "docs/clean.md", "docs/updated.md", "docs/removed.md"
	writeResourceFiles(t, f.repo, map[string]string{clean: "# Clean\n", updated: "# Before\n", removed: "# Deleted\n"})
	f.git(t, "add", "--", "docs")
	f.git(t, "commit", "-m", "add file filter fixtures")
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	openWorkspaceFilesForTest(t, p, tester)
	observeFileGit(t, p, tester, func() bool {
		return p.resources.fileChanges.statusReady && resourceFilesCount(p) > 0
	})
	if _, shown := tester.Find("只看改动"); shown {
		t.Fatal("a clean project offered an empty Git filter")
	}
	connectionClick(t, tester, "Open resource docs")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveFileTree().entries[clean].Name != "" })
	connectionClick(t, tester, "Open resource "+clean)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == clean })
	tree := p.workspaceActiveFileTree()
	f.write(t, updated, "# After\n")
	f.write(t, "outside.txt", "untracked\n")
	if err := os.Remove(filepath.Join(f.repo, removed)); err != nil {
		t.Fatal(err)
	}
	p.refreshWorkspaceFileChanges()
	observeFileGit(t, p, tester, func() bool {
		_, toggle := tester.Find("只看改动")
		return toggle && p.workspaceFileChange(removed, false).Missing && p.workspaceFileChange(updated, false).Badge != ""
	})
	connectionClick(t, tester, "只看改动")
	settleResource(t, p, tester, func() bool { return tree.onlyChanges && len(tree.matches) == 3 })
	if !tester.Focused("只看改动") {
		t.Fatal("the filter icon is missing its keyboard focus stop")
	}
	tester.Key(0, ui.KeySpace)
	if tree.onlyChanges {
		t.Fatal("Space did not turn off the filter icon")
	}
	tester.Key(0, ui.KeyEnter)
	settleResource(t, p, tester, func() bool { return tree.onlyChanges && len(tree.matches) == 3 })
	if _, visible := tester.Find("Open resource " + clean); visible || tree.selectedPath != clean || !tree.outline.Open.Has("docs") || p.resources.page.Body.Title != clean {
		t.Fatal("filtering changed the selected file, expansion or reader", tree.selectedPath, p.resources.page.Body.Title)
	}
	if _, shown := tester.Find("Open resource outside.txt"); !shown {
		t.Fatal("the unfiltered Git result list omitted the root change")
	}
	rowSelection := func(relative string, dark bool) bool {
		t.Helper()
		tester.Move(1, 1)
		row, shown := tester.Find("Open resource " + relative)
		if !shown {
			t.Fatal("missing changed file result", relative)
		}
		pixel := tester.Image().RGBAAt(int(row.X+theme.Space3), int(row.Y+2))
		selected := theme.For(dark).Border
		return pixel.R == selected.R && pixel.G == selected.G && pixel.B == selected.B
	}
	if rowSelection(removed, false) {
		t.Fatal("the changed-files filter marked a different file while the clean file was open")
	}
	// Collapsing a filtered directory must affect only this outline. A
	// second row with the same basename still belongs to its own parent.
	connectionClick(t, tester, "Open resource docs")
	if _, shown := tester.Find("Open resource " + updated); shown || !tree.outline.Open.Has("docs") {
		t.Fatal("collapsing the changes hierarchy altered the full tree or left its children visible")
	}
	connectionClick(t, tester, "Open resource docs")
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Move(1, 1)
		saveChatScreenshot(t, tester, fmt.Sprintf("project-files-only-changes-dark=%v.png", dark))
	}
	tester.SetSize(960, 680)
	tester.Frame()
	search, searchShown := tester.Find("Search project files")
	filter, filterShown := tester.Find("只看改动")
	if !searchShown || !filterShown || search.W < 2*theme.FontSizeBody || filter.W != theme.ControlIcon || filter.H != theme.ControlIcon ||
		search.X+search.W+theme.Space2+theme.Space1 != filter.X || math.Abs(float64(search.Y+search.H/2-filter.Y-filter.H/2)) > .5 {
		t.Fatal("narrow tree lost the readable input or compact filter", search, filter)
	}
	reader, _ := tester.Find("Project file preview")
	tester.ClickAt(reader.X+reader.W/2, reader.Y+reader.H-theme.Space4)
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-files-only-changes-narrow.png")
	connectionClick(t, tester, "Search project files")
	tester.Type("docs")
	if typed, _ := tester.Find("Search project files"); typed.W < 2*theme.FontSizeBody {
		t.Fatal("typing in the narrow tree cut into the text area", typed)
	}
	tester.Key(0, ui.KeyEscape)
	settleResource(t, p, tester, func() bool { return tree.query == "" && len(tree.matches) == 3 })
	tester.SetSize(1440, 960)
	tester.Frame()
	connectionClick(t, tester, "Open resource "+updated)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == updated })
	if !rowSelection(updated, true) || rowSelection(removed, true) {
		t.Fatal("changed-files selection did not follow the active preview")
	}
	saveChatScreenshot(t, tester, "project-files-only-changes-selected.png")
	connectionClick(t, tester, "Search project files")
	tester.Type("DOCS/")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool { return tree.matched == "DOCS/" && len(tree.matches) == 2 })
	if _, visible := tester.Find("Open resource outside.txt"); visible || !tester.HasText("未暂存 · 删除") {
		t.Fatal("path filter did not combine with real Git changes", tester.Texts())
	}
	doubleClickWorkspaceFile(t, tester, "Open resource "+removed)
	observeFileGit(t, p, tester, func() bool {
		tab := p.workspaceActiveResource()
		return tab.Kind == "git-file" && p.resources.fileChanges.diff.loaded && p.resources.fileChanges.diff.value.Path == removed
	})
	pinned := p.workspaceActiveResource().ID
	connectionClick(t, tester, "只看改动")
	settleResource(t, p, tester, func() bool { return !tree.onlyChanges && len(tree.matches) == 3 })
	if _, visible := tester.Find("Open resource " + clean); !visible || p.workspaceActiveResource().ID != pinned || tree.query != "DOCS/" {
		t.Fatal("returning to all files lost the query or the pinned diff", tree.query, p.workspaceActiveResource())
	}
	connectionClick(t, tester, "Search project files")
	tester.Key(0, ui.KeyEscape)
	settleResource(t, p, tester, func() bool { return tree.query == "" && tree.selectedPath == clean && tree.outline.Open.Has("docs") })
	if _, shown := tester.Find("Project files tree"); !shown || p.workspaceActiveResource().ID != pinned {
		t.Fatal("clearing the filter did not restore the tree alongside the pinned diff")
	}
	connectionClick(t, tester, "只看改动")
	settleResource(t, p, tester, func() bool { return tree.onlyChanges && len(tree.matches) == 3 })
	f.write(t, updated, "# Before\n")
	f.write(t, removed, "# Deleted\n")
	if err := os.Remove(filepath.Join(f.repo, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	refreshWorkspaceFilesFromTreeMenu(t, tester)
	observeFileGit(t, p, tester, func() bool {
		_, toggle := tester.Find("只看改动")
		_, outline := tester.Find("Project files tree")
		return !toggle && outline && !tree.onlyChanges && len(p.resources.fileChanges.files) == 0 && !tree.refreshing
	})
	if p.workspaceActiveResource().ID != pinned || !tree.outline.Open.Has("docs") {
		t.Fatal("a clean refresh replaced the pin or directory expansion")
	}
}

func TestWorkspaceFilesDeletedSubtreeStaysVisibleAndExcludedPathsStayOut(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	const removed = "deleted/deep/item.go"
	writeResourceFiles(t, f.repo, map[string]string{
		removed: "package deleted\n", "vendor/cache.go": "package cache\n", ".env.fixture": "PLACEHOLDER=1\n",
	})
	f.git(t, "add", "-f", "--", "deleted", "vendor", ".env.fixture")
	f.git(t, "commit", "-m", "add delete fixtures")

	for _, path := range []string{removed, "deleted/deep", "deleted", "vendor/cache.go", "vendor", ".env.fixture"} {
		if err := os.Remove(filepath.Join(f.repo, path)); err != nil {
			t.Fatal(err)
		}
	}

	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	openWorkspaceFilesForTest(t, p, tester)
	observeFileGit(t, p, tester, func() bool {
		_, visible := tester.Find("Open resource deleted")
		return visible && len(p.workspaceRemovedFiles()) == 3
	})
	tree := p.workspaceActiveFileTree()
	for _, path := range []string{"vendor", ".env.fixture"} {
		if _, visible := tester.Find("Open resource " + path); visible {
			t.Fatalf("tree inferred an excluded entry at %q", path)
		}
	}
	for _, dir := range []string{"deleted", "deleted/deep"} {
		connectionClick(t, tester, "Open resource "+dir)
		settleResource(t, p, tester, func() bool {
			folder := tree.folders[dir]
			return folder != nil && folder.loaded
		})
	}
	if _, visible := tester.Find("Open resource " + removed); !visible {
		t.Fatal("tree did not show the deleted file through inferred parents")
	}

	connectionClick(t, tester, "只看改动")
	settleResource(t, p, tester, func() bool { return tree.onlyChanges && tree.index != nil && tree.matched == "" })
	if len(tree.matches) != 1 || tree.matches[0].Path != removed {
		t.Fatalf("changed filter showed %v, want only %s", tree.matches, removed)
	}
}

func TestWorkspaceFilesStatesAndBoundedMoreRows(t *testing.T) {
	for _, state := range []string{"first-list", "expanding", "empty-folder", "list-error", "search-empty", "binary", "preview-limit", "read-error"} {
		t.Run(state, func(t *testing.T) {
			p, session := resourcePageFixture(t)
			writeResourceFiles(t, session.Workspace, map[string]string{"src/a.go": "package a\n"})
			tester := resourceTester(p, 432, 700)
			settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
			openWorkspaceFilesForTest(t, p, tester)
			settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
			v := p.workspaceActiveFileTree()
			want := ""
			switch state {
			case "first-list":
				v.folders["."] = &workspaceFileFolder{}
				want = "正在列出项目文件…"
			case "expanding", "empty-folder", "list-error":
				v.outline.Open.Add("src")
				f := &workspaceFileFolder{}
				if state == "empty-folder" {
					f.loaded = true
					want = "空文件夹"
				} else if state == "list-error" {
					f.problem = "没有读取权限"
					want = f.problem
				} else {
					want = "正在列出…"
				}
				v.folders["src"] = f
				v.changed("src")
			case "search-empty":
				v.query = "nothing"
				// A limited warmup index is still loading. Exercise the final
				// empty state after explicit search has exhausted its budget.
				v.index = &product.WorkspaceFileIndex{Expanded: true, Limited: true}
				want = "没有匹配的文件"
			default:
				pinned, err := p.Service.WorkspaceFileTab(t.Context(), session.ID, "src/a.go")
				if err != nil {
					t.Fatal(err)
				}
				p.openWorkspaceResource(pinned)
				settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title != "" })
				switch state {
				case "binary":
					p.resources.page.Body.Binary = true
					want = "二进制文件"
				case "preview-limit":
					p.resources.page.Body.HasMore = true
					p.resources.page.Body.Limited = true
					p.resources.page.Body.NextOffset = 1 << 20
					p.resources.page.Body.TotalBytes = 2 << 20
					want = "已达预览上限"
				case "read-error":
					p.resources.problem = "文件已被移动或删除。"
					want = "无法读取这个文件"
				}
			}
			for _, dark := range []bool{false, true} {
				tester.SetDark(dark)
				tester.Frame()
				tester.Frame()
				if state == "search-empty" && !tester.HasText("只在前 131072 项中筛选") {
					t.Fatal("missing search limit", tester.Texts())
				}
				if !tester.HasText(want) {
					t.Fatal("state missing", state, want, tester.Texts())
				}
				saveChatScreenshot(t, tester, fmt.Sprintf("f12-59d-%s-dark=%v.png", state, dark))
			}
		})
	}
}

func TestWorkspaceFilesPreviewSplitAndPin(t *testing.T) {
	p, session := resourcePageFixture(t)
	code := "package b\n" + strings.Repeat("// The preview scrolls horizontally.\n", 2048)
	writeResourceFiles(t, session.Workspace, map[string]string{
		"README.md": "# Project\n", "src/a.go": "package a\n", "src/b.go": code,
	})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 2 })
	projectID := p.workspaceActiveResource().ID
	tree := p.workspaceActiveFileTree()
	if _, visible := tester.Find("File preview project tree"); !visible || tree.folders["src"] != nil || !tester.HasText("选择文件以预览") {
		t.Fatal("the tree should be open by default with unopened directories still unlisted", tester.Texts())
	}
	connectionClick(t, tester, "Open resource README.md")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "README.md" })
	connectionClick(t, tester, "Open resource src")
	settleResource(t, p, tester, func() bool { return tree.folders["src"] != nil && tree.folders["src"].loaded })
	connectionClick(t, tester, "Open resource src/b.go")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "src/b.go" })
	if len(p.workspaceResourceSession().view.Tabs) != 1 || p.workspaceActiveResource().ID != projectID || !tree.outline.Open.Has("src") || tree.selectedPath != "src/b.go" {
		t.Fatal("single-click should replace the temporary preview within the project files tab")
	}
	assertSplit := func(width int) (ui.Rect, ui.Rect) {
		t.Helper()
		tester.SetSize(width, 700)
		tester.Frame()
		_, previewTree := assertWorkspaceFileTreeInsets(t, tester)
		previewBody, hasBody := tester.Find("Resource contents")
		search, hasSearch := tester.Find("Search project files")
		if !hasBody || previewBody.W <= previewTree.W || previewTree.X+previewTree.W > previewBody.X ||
			!hasSearch || search.W <= 0 || search.X < previewTree.X || search.X+search.W > previewTree.X+previewTree.W {
			t.Fatal("preview, tree or its search are clipped or misplaced", width, previewBody, previewTree, search)
		}
		return previewBody, previewTree
	}
	assertSplit(432)
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		saveChatScreenshot(t, tester, fmt.Sprintf("file-preview-tree-dark=%v.png", dark))
	}
	previewBody, _ := assertSplit(304)
	more, canReadMore := tester.Find("继续读取")
	if !canReadMore || more.W == 0 || more.H == 0 || more.X < previewBody.X || more.X+more.W > previewBody.X+previewBody.W {
		t.Fatal("the append button escaped the narrow preview", more, previewBody)
	}
	saveChatScreenshot(t, tester, "file-preview-tree-narrow.png")
	connectionClick(t, tester, "继续读取")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && len(p.resources.page.Body.Data) == len(code) })
	if p.workspaceActiveFileTree() != tree {
		t.Fatal("appending code should keep the tree open")
	}
	connectionClick(t, tester, "项目文件树")
	if _, visible := tester.Find("File preview project tree"); visible || p.workspaceActiveFileTree() != tree || p.resources.page.Body.Title != "src/b.go" {
		t.Fatal("collapsing the tree should keep the current preview")
	}
	full, _ := tester.Find("Resource contents")
	if full.W <= previewBody.W {
		t.Fatal("hiding the tree did not expand the preview", previewBody, full)
	}
	connectionClick(t, tester, "项目文件树")
	if !tester.HasText("b.go") || !tree.outline.Open.Has("src") || tree.selectedPath != "src/b.go" {
		t.Fatal("reopening the tree lost its expanded directory")
	}
	assertSplit(304)
	doubleClickWorkspaceFile(t, tester, "Open resource src/b.go")
	settleResource(t, p, tester, func() bool {
		return !p.resources.loading && p.workspaceActiveResource().Kind == "file" && p.resources.page.Body.Title == "src/b.go"
	})
	fileID := p.workspaceActiveResource().ID
	if len(p.workspaceResourceSession().view.Tabs) != 2 {
		t.Fatal("double-click did not open exactly one file tab")
	}
	assertSplit(304)
	connectionClick(t, tester, "项目文件树")
	if _, visible := tester.Find("File preview project tree"); visible || p.workspaceActiveResource().ID != fileID {
		t.Fatal("hiding the tree should keep the fixed file selected")
	}
	connectionClick(t, tester, "项目文件树")
	assertSplit(304)
	if p.workspaceActiveResource().ID != fileID || p.workspaceActiveFileTree() != tree || !tree.outline.Open.Has("src") {
		t.Fatal("reopening the tree in a fixed file lost the active tab or directory state")
	}
	connectionClick(t, tester, "Select resource 项目文件")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveResource().ID == projectID && !p.resources.loading })
	if string(p.resources.page.Body.Data) != code || !tree.outline.Open.Has("src") || tree.selectedPath != "src/b.go" {
		t.Fatal("returning from a pinned tab lost the browser or its appended preview")
	}
	writeResourceFiles(t, session.Workspace, map[string]string{"src/b.go": "package changed\n"})
	doubleClickWorkspaceFile(t, tester, "Open resource src/b.go")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveResource().ID == fileID && !p.resources.loading })
	if len(p.workspaceResourceSession().view.Tabs) != 2 {
		t.Fatal("opening the same path after a revision change created a duplicate tab")
	}
	connectionClick(t, tester, "Open resource src/a.go")
	settleResource(t, p, tester, func() bool {
		return p.workspaceActiveResource().ID == projectID && p.resources.page.Body.Title == "src/a.go"
	})
	if len(p.workspaceResourceSession().view.Tabs) != 2 || p.resources.filePages[fileID].page.Body.Title != "src/b.go" {
		t.Fatal("single click replaced a fixed preview instead of the temporary preview")
	}
}

func TestWorkspaceFilesPreviewChangeRequiresExplicitReread(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"big.txt": strings.Repeat("original line\n", 10000)})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	tab, err := p.Service.WorkspaceFileTab(t.Context(), session.ID, "big.txt")
	if err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceResource(tab)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "big.txt" })
	original := string(p.resources.page.Body.Data)
	writeResourceFiles(t, session.Workspace, map[string]string{"big.txt": "replacement\n"})
	connectionClick(t, tester, "继续读取")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.problem != "" })
	if string(p.resources.page.Body.Data) != original || !tester.HasText("文件已变化") {
		t.Fatal("mixed revisions", p.resources.problem)
	}
	connectionClick(t, tester, "重新读取")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.problem == "" })
	if string(p.resources.page.Body.Data) != "replacement\n" {
		t.Fatal("reread kept stale bytes")
	}
	if err = p.Service.WorkspaceViews.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("reading executed")
	}
}

func TestWorkspaceFilesPreviewKeepsConversationVisible(t *testing.T) {
	dir := t.TempDir()
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{Demo: true, DataDirectory: filepath.Join(dir, "private"), OpenStores: bootstrap.LocalStores})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	workspace := filepath.Join(dir, "alva-demo")
	source := `package connections

import "net/url"

type Route struct {
	Provider string
	Model    string
	Endpoint *url.URL
}

func NewRoute(
	provider string,
	model string,
	endpoint string,
) (Route, error) {
	addr, err := url.Parse(endpoint)
	if err != nil {
		return Route{}, err
	}
	return Route{
		Provider: provider,
		Model:    model,
		Endpoint: addr,
	}, nil
}
`
	writeResourceFiles(t, workspace, map[string]string{
		"README.md": "# Alva 工作台方案\n", "go.mod": "module alva-demo\n",
		"docs/plan.md": "# 计划\n", "src/catalog.go": "package connections\n", "src/route.go": source, "src/route_test.go": "package connections\n",
	})
	session, err := app.Service.Create(t.Context(), "整理桌面工作台", workspace)
	if err != nil {
		t.Fatal(err)
	}
	seedWorkspaceResourceConversation(t, app, session)
	p := NewNativePage(app.Service)
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	p.selectSession(session.ID)
	p.refreshWorkspaceNavigation()
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return s != nil && s.loaded && p.workspaceNavigationDetailReady() && !p.busy && len(p.model.Messages) == 2 && p.navigation.loaded
	})
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 4 })
	connectionClick(t, tester, "Open resource src")
	settleResource(t, p, tester, func() bool {
		folder := p.workspaceActiveFileTree().folders["src"]
		return folder != nil && folder.loaded
	})
	connectionClick(t, tester, "Open resource src/route.go")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "src/route.go" })
	for _, size := range [][2]int{{1440, 960}, {960, 680}} {
		tester.SetSize(size[0], size[1])
		tester.Frame()
		chat, hasChat := tester.Find("Workspace main surface")
		panel, hasPanel := tester.Find("Resource workspace")
		code, hasCode := tester.Find("Resource code")
		reader, tree := assertWorkspaceFileTreeInsets(t, tester)
		if !hasChat || !hasPanel || !hasCode || chat.W <= 0 || code.W <= 0 ||
			chat.X+chat.W > tree.X || tree.X+tree.W > code.X || code.X+code.W > float32(size[0]) || string(p.resources.page.Body.Data) != source {
			t.Fatal("chat, code and tree should coexist in the full workspace", size, chat, code, tree)
		}
		if size[0] == 1440 && (panel.W != workspaceFileReaderWidth || code.W < 420 || tree.W != theme.SizeNavigation) ||
			size[0] == 960 && (panel.W != 304 || tree.W != 116) || p.workspaceResourceSession().view.Width != 0 {
			t.Fatal("viewport-dependent reader width lost its available space or saved a default", size, panel, code)
		}
		tester.Move(1, 1)
		assertWorkspaceFileTreePaint(t, tester, reader, tree, false)
		saveChatScreenshot(t, tester, fmt.Sprintf("project-files-workspace-%dx%d.png", size[0], size[1]))
		tester.SetDark(true)
		tester.Frame()
		assertWorkspaceFileTreePaint(t, tester, reader, tree, true)
		saveChatScreenshot(t, tester, fmt.Sprintf("project-files-workspace-dark-%dx%d.png", size[0], size[1]))
		tester.SetDark(false)
		tester.Frame()
		connectionClick(t, tester, "项目文件树")
		wideCode, hasWideCode := tester.Find("Resource code")
		if _, hasTree := tester.Find("File preview project tree"); hasTree || !hasWideCode || wideCode.W <= code.W || string(p.resources.page.Body.Data) != source {
			t.Fatal("hiding the tree did not expand the same file preview", size, wideCode, code)
		}
		tester.Move(1, 1)
		saveChatScreenshot(t, tester, fmt.Sprintf("project-files-workspace-tree-hidden-%dx%d.png", size[0], size[1]))
		connectionClick(t, tester, "项目文件树")
	}
}

func TestWorkspaceFilesGitChangesWorkbench(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	const oldCode = `package connections

import "time"

const DefaultTimeout = 15 * time.Second

type Route struct {
	Provider string
	Model    string
}

func NewRoute(provider, model string) Route {
	return Route{Provider: provider, Model: model}
}
`
	newCode := strings.Replace(oldCode, "15 * time.Second", "30 * time.Second", 1)
	newCode = strings.Replace(newCode, "\tModel    string", "\tModel    string\n\tTimeout  time.Duration", 1)
	newCode = strings.Replace(newCode, "Model: model}", "Model: model, Timeout: DefaultTimeout}", 1)
	const guide = `# 工作台使用指南

在同一侧栏查看项目文件和工作区改动。

## 阅读 Markdown

- **预览**显示段落、列表和表格。
- **源码**保留标记并显示行号。

| 文件 | 用途 |
| --- | --- |
| route.go | 模型连接路由 |
| guide.md | 工作台指南 |
`
	const removed = "archived/2025/notes.txt"
	writeResourceFiles(t, f.repo, map[string]string{
		"src/route.go":  oldCode,
		"docs/guide.md": guide,
		removed:         "Archived implementation notes.\n",
	})
	f.git(t, "add", "--", "src", "docs", "archived")
	f.git(t, "commit", "-m", "add workbench fixtures")
	f.write(t, "src/route.go", newCode)
	for _, relative := range []string{removed, "archived/2025", "archived"} {
		if err := os.Remove(filepath.Join(f.repo, relative)); err != nil {
			t.Fatal(err)
		}
	}
	seedWorkspaceResourceConversation(t, &bootstrap.Application{Service: f.p.Service}, f.session)
	p := f.p
	tester := ui.NewTester(workspaceStaticView(p), 1440, 960)
	p.selectSession(f.session.ID)
	p.refreshWorkspaceNavigation()
	settleResource(t, p, tester, func() bool {
		s := p.workspaceResourceSession()
		return s != nil && s.loaded && p.workspaceNavigationDetailReady() && !p.busy && len(p.model.Messages) == 2 && p.navigation.loaded
	})
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool {
		tree := p.workspaceActiveFileTree()
		return tree != nil && tree.entries["archived"].Directory
	})
	edge, ok := tester.Find("Resize resource workspace")
	before, beforeOK := tester.Find("Resource workspace")
	if !ok || !beforeOK {
		t.Fatal("the workbench is missing its resource splitter")
	}
	const preferredWidth = 680
	x, y := edge.X+edge.W/2, edge.Y+120
	xTo := x + before.W - preferredWidth
	tester.Press(x, y)
	tester.Move(xTo, y)
	tester.Release(xTo, y)
	panel, panelOK := tester.Find("Resource workspace")
	chat, chatOK := tester.Find("Workspace main surface")
	if !panelOK || !chatOK || panel.W != preferredWidth || p.workspaceResourceSession().view.Width != preferredWidth || chat.W <= 0 || chat.X+chat.W > panel.X {
		t.Fatal("the wider reader must preserve the visible conversation", panel, chat)
	}
	if _, hasMark := tester.Find("目录内有 Git 改动"); !hasMark || tester.HasText("列出于") {
		t.Fatal("missing folder change mark or unexpected refresh timestamp", tester.Texts())
	}
	connectionClick(t, tester, "Open resource src")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveFileTree().entries["src/route.go"].Name != "" })
	if _, hasMark := tester.Find("未暂存 · 修改"); !hasMark {
		t.Fatal("modified file has no visible tree status", tester.Texts())
	}
	connectionClick(t, tester, "Open resource src/route.go")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "src/route.go" })
	connectionClick(t, tester, "查看改动")
	settleResource(t, p, tester, func() bool {
		return p.resources.fileChanges.diff.loaded && p.resources.fileChanges.diff.value.New == newCode
	})
	diff, diffShown := tester.Find("Resource diff contents")
	reading, readingShown := tester.Find("Project file preview")
	if !diffShown || !readingShown || diff.X != reading.X || diff.W != reading.W || p.resources.fileChanges.diff.value.Old != oldCode {
		t.Fatal("the Git comparison does not use the same unframed reading surface", diff, reading)
	}
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-files-workbench-diff.png")

	connectionClick(t, tester, "Open resource docs")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveFileTree().entries["docs/guide.md"].Name != "" })
	connectionClick(t, tester, "Open resource docs/guide.md")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "docs/guide.md" })
	if _, diff := tester.Find("查看改动"); diff || !tester.HasText("工作台使用指南") {
		t.Fatal("clean Markdown must show its rendered heading without a Git action", tester.Texts())
	}
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-files-workbench-markdown-preview.png")
	connectionClick(t, tester, "查看源码")
	if _, source := tester.Find("Resource code"); !source {
		t.Fatal("Markdown source does not use the read-only code viewer")
	}
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-files-workbench-markdown-source.png")
	connectionClick(t, tester, "查看预览")
	const markdownEdit = "打开资料时沿用当前工作区。"
	f.write(t, "docs/guide.md", guide+"\n"+markdownEdit+"\n")
	p.refreshWorkspaceFileChanges()
	observeFileGit(t, p, tester, func() bool {
		p.pollWorkspaceFile(time.Now())
		_, hasDiff := tester.Find("查看改动")
		_, hasSource := tester.Find("查看源码")
		return hasDiff && hasSource && tester.HasText(markdownEdit)
	})
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-files-workbench-markdown-changed.png")

	connectionClick(t, tester, "Open resource archived")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveFileTree().entries["archived/2025"].Directory })
	connectionClick(t, tester, "Open resource archived/2025")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveFileTree().entries[removed].Name != "" })
	if _, hasMark := tester.Find("未暂存 · 删除"); !hasMark {
		t.Fatal("removed file has no visible tree status", tester.Texts())
	}
	connectionClick(t, tester, "Search project files")
	tester.Type("notes.txt")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool { return p.workspaceActiveFileTree().matched == "notes.txt" })
	if _, hasMark := tester.Find("未暂存 · 删除"); !hasMark || tester.HasText("1 个结果") {
		t.Fatal("search lost the removed file mark or shows a count", tester.Texts())
	}
	doubleClickWorkspaceFile(t, tester, "Open resource "+removed)
	settleResource(t, p, tester, func() bool {
		active := p.workspaceActiveResource()
		return active.Kind == "git-file" && p.resources.fileChanges.diff.loaded && p.resources.fileChanges.diff.value.Path == removed
	})
	active := p.workspaceActiveResource()
	if active.URI != removed || active.File != nil || len(p.workspaceResourceSession().view.Tabs) != 2 {
		t.Fatal("pinning a deleted file did not preserve its comparison identity", active)
	}
	if !strings.Contains(p.resources.fileChanges.diff.value.Old, "Archived implementation notes.") || p.resources.fileChanges.diff.value.New != "" {
		t.Fatal("pinned deletion did not compare the old file to an empty side", p.resources.fileChanges.diff.value)
	}
	pinnedID := active.ID
	f.git(t, "add", "-u", "--", removed)
	f.git(t, "commit", "-m", "remove archived notes")
	const untracked = "new-folder/notes.txt"
	writeResourceFiles(t, f.repo, map[string]string{untracked: "These notes are untracked.\n"})
	settleResource(t, p, tester, func() bool {
		p.pollWorkspaceFileChanges()
		tree := p.workspaceActiveFileTree()
		return tree.matched == "notes.txt" && len(tree.matches) == 1 && tree.matches[0].Path == untracked &&
			tree.entries["new-folder"].Directory && tree.entries["archived"].Name == ""
	})
	if _, hasMark := tester.Find("未跟踪"); !hasMark {
		t.Fatal("untracked search result has no change mark", tester.Texts())
	}
	connectionClick(t, tester, "Search project files")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	connectionClick(t, tester, "Open resource new-folder")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveFileTree().entries[untracked].Name != "" })
	connectionClick(t, tester, "Open resource "+untracked)
	settleResource(t, p, tester, func() bool {
		return p.workspaceActiveResource().Kind == "files" && p.resources.page.Body.Title == untracked
	})
	if tabs := p.workspaceResourceSession().view.Tabs; len(tabs) != 2 || tabs[1].ID != pinnedID {
		t.Fatal("single click from a pinned diff did not preserve that tab", tabs)
	}
	for _, relative := range []string{untracked, "new-folder"} {
		if err := os.Remove(filepath.Join(f.repo, relative)); err != nil {
			t.Fatal(err)
		}
	}
	settleResource(t, p, tester, func() bool {
		p.pollWorkspaceFileChanges()
		return p.workspaceActiveFileTree().entries["new-folder"].Name == ""
	})
}

func TestWorkspaceFilesTabTitleRemainsWholeAfterManyTabs(t *testing.T) {
	p, session := resourcePageFixture(t)
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 0 })
	id := p.workspaceActiveResource().ID
	for i := 0; i < 8; i++ {
		name := fmt.Sprintf("long-source-name-%02d.go", i)
		writeResourceFiles(t, session.Workspace, map[string]string{name: "package example\n"})
		tab, err := p.Service.WorkspaceFileTab(t.Context(), session.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		p.openWorkspaceResource(tab)
	}
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title != "" })
	p.activateWorkspaceResource(id)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 0 })
	tester.Frame()
	tester.Frame()
	label, ok := tester.Find("项目文件")
	tabs, _ := tester.Find("Resource tabs")
	if !ok || label.X < tabs.X || label.X+label.W > tabs.X+tabs.W || label.W < 48 {
		t.Fatal("the project files label was clipped", label, tabs)
	}
}

func TestWorkspaceFilesReloadUsesChangedSavedSource(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"note.txt": "first version"})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	tab, err := p.Service.WorkspaceFileTab(t.Context(), session.ID, "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceResource(tab)
	settleResource(t, p, tester, func() bool {
		v := p.workspaceResourceSession()
		return !v.saving && v.saved == v.changed && !p.resources.loading && p.resources.page.Body.Title == "note.txt"
	})
	writeResourceFiles(t, session.Workspace, map[string]string{"note.txt": "a different saved source version"})
	updated, err := p.Service.WorkspaceFileTab(t.Context(), session.ID, "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	view, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	view.Tabs[0].File = updated.File
	if _, err = p.Service.WorkspaceViews.Save(t.Context(), view, view.Revision); err != nil {
		t.Fatal(err)
	}
	p.reloadWorkspaceResources()
	settleResource(t, p, tester, func() bool {
		return p.workspaceResourceSession().loaded && !p.resources.loading && p.resources.page.Body.Title == "note.txt"
	})
	if string(p.resources.page.Body.Data) != "a different saved source version" || p.resources.problem != "" {
		t.Fatal("saved source reload reused a stale per-tab preview", p.resources.problem)
	}
}

func TestWorkspaceFilesRapidFolderToggleDoesNotDropClicks(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"src/a.go": "package a\n"})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	tree := p.workspaceActiveFileTree()

	folder, ok := tester.Find("Open resource src")
	if !ok {
		t.Fatal("missing src folder row")
	}
	cx, cy := folder.X+folder.W/2, folder.Y+folder.H/2

	// Click 1: expand src and let its listing settle.
	tester.ClickAt(cx, cy)
	settleResource(t, p, tester, func() bool {
		_, shown := tester.Find("Open resource src/a.go")
		return tree.outline.Open.Has("src") && shown
	})

	// Click 2 immediately (within double-click interval, without moving mouse): must collapse.
	tester.Advance(100 * time.Millisecond)
	tester.ClickAt(cx, cy)
	tester.Frame()
	if _, shown := tester.Find("Open resource src/a.go"); shown || tree.outline.Open.Has("src") {
		t.Fatal("rapid second click on an expanded folder was swallowed or did not repaint")
	}

	// Click 3 immediately (still already selected): must re-expand right away from cache.
	tester.Advance(100 * time.Millisecond)
	tester.ClickAt(cx, cy)
	tester.Frame()
	if _, shown := tester.Find("Open resource src/a.go"); !shown || !tree.outline.Open.Has("src") {
		t.Fatal("rapid third click on a collapsed folder did not re-expand immediately")
	}
}

func TestWorkspaceFilesKeyboardPreviewFollowsLastSelection(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"src/a.txt": "one", "src/b.txt": "two", "src/c.txt": "three"})
	tester := resourceTester(p, 890, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	tree := p.workspaceActiveFileTree()
	connectionClick(t, tester, "Open resource src")
	settleResource(t, p, tester, func() bool { return tree.folders["src"] != nil && tree.folders["src"].loaded })
	tester.Key(0, ui.KeyRight)
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if tree.selectedPath != "src/c.txt" || tree.preview != nil {
		t.Fatal("expected cursor movement without an intermediate read", tree.selectedPath, tree.preview)
	}
	tester.Advance(150 * time.Millisecond)
	tester.Frame()
	if tree.preview == nil || workspacePreviewPath(tree.preview) != "src/c.txt" {
		t.Fatal("no preview of final selection", tree.selectedPath, tree.preview)
	}
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "src/c.txt" })
	if len(p.workspaceResourceSession().view.Tabs) != 1 {
		t.Fatal("navigation pinned a tab")
	}
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	connectionClick(t, tester, "Search project files")
	tester.Advance(time.Second)
	tester.Frame()
	if tree.selectedPath != "src/b.txt" || workspacePreviewPath(tree.preview) != "src/c.txt" {
		t.Fatal("blurred tree replaced preview", tree.selectedPath, tree.preview)
	}

	tester.Type("txt")
	tester.Advance(65 * time.Millisecond)
	settleResource(t, p, tester, func() bool { return tree.matched == "txt" && len(tree.matches) == 3 })
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	tester.Advance(150 * time.Millisecond)
	tester.Frame()
	if tree.result != 1 || workspacePreviewPath(tree.preview) != "src/b.txt" {
		t.Fatal("result preview", tree.result, tree.preview)
	}
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == "src/b.txt" })
}

func TestWorkspaceFilesDirectoryPoll(t *testing.T) {
	p, s := resourcePageFixture(t)
	writeResourceFiles(t, s.Workspace, map[string]string{"src/a.txt": "a"})
	tester := resourceTester(p, 890, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	tree := p.workspaceActiveFileTree()
	connectionClick(t, tester, "Open resource src")
	settleResource(t, p, tester, func() bool { return tree.folders["src"] != nil && tree.folders["src"].loaded })
	now := time.Now()
	poll := func() {
		now = now.Add(3 * time.Second)
		p.pollWorkspaceDirectories(now)
		if tree.directoryPoll.cancel == nil {
			t.Fatal("missing probe")
		}
		settleResource(t, p, tester, func() bool { return tree.directoryPoll.cancel == nil && !tree.refreshing })
	}
	initial := tree.refreshSeq
	poll()
	if tree.refreshSeq != initial {
		t.Fatal("unchanged tree reloaded")
	}
	writeResourceFiles(t, s.Workspace, map[string]string{"src/b.txt": "b"})
	poll()
	if tree.entries["src/b.txt"].Name != "b.txt" {
		t.Fatal("add missed")
	}
	if err := os.Rename(filepath.Join(s.Workspace, "src", "b.txt"), filepath.Join(s.Workspace, "src", "c.txt")); err != nil {
		t.Fatal(err)
	}
	poll()
	if tree.entries["src/b.txt"].Name != "" || tree.entries["src/c.txt"].Name != "c.txt" {
		t.Fatal("rename missed")
	}
	if err := os.Remove(filepath.Join(s.Workspace, "src", "a.txt")); err != nil {
		t.Fatal(err)
	}
	poll()
	if tree.entries["src/a.txt"].Name != "" || !tree.outline.Open.Has("src") {
		t.Fatal("delete missed or expansion lost")
	}
	if tree.refreshSeq != initial {
		t.Fatal("ordinary file changes reloaded the whole tree")
	}
	// Model a burst in between fallback ticks, including duplicate notifications.
	tree.directoryPoll.stopWatch()
	tree.directoryPoll.next = now.Add(time.Minute)
	tree.directoryPoll.retry = now.Add(time.Minute)
	events := make(chan []string, 3)
	tree.directoryPoll.events = events
	tree.directoryPoll.watched = []string{".", "src"}
	events <- []string{"src", "src"}
	events <- []string{"src"}
	writeResourceFiles(t, s.Workspace, map[string]string{"src/live.txt": "live"})
	p.pollWorkspaceDirectories(now)
	settleResource(t, p, tester, func() bool { return tree.directoryPoll.cancel == nil && tree.entries["src/live.txt"].Name != "" })
	if len(events) != 0 || tree.refreshSeq != initial {
		t.Fatal("burst was not coalesced")
	}
	// Closing a failed stream must immediately reconcile missed changes.
	close(events)
	writeResourceFiles(t, s.Workspace, map[string]string{"src/offline.txt": "offline"})
	p.pollWorkspaceDirectories(now)
	settleResource(t, p, tester, func() bool { return tree.directoryPoll.cancel == nil && tree.entries["src/offline.txt"].Name != "" })
	tree.hidden = true
	p.pollWorkspaceDirectories(now.Add(time.Minute))
	if tree.directoryPoll.cancel != nil {
		t.Fatal("hidden tree still polled")
	}
}

func TestWorkspaceFilesExpandWarmIndexOnSearch(t *testing.T) {
	p, s := resourcePageFixture(t)
	for i := range 4200 {
		if err := os.WriteFile(filepath.Join(s.Workspace, fmt.Sprintf("item%04d.txt", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	tester := resourceTester(p, 840, 660)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	tree := p.workspaceActiveFileTree()
	p.indexWorkspaceFiles(p.workspaceActiveResource().ID, tree)
	settleResource(t, p, tester, func() bool { return tree.index != nil })
	if !tree.index.Limited || tree.index.Expanded {
		t.Fatal("idle work exceeded warmup budget")
	}
	connectionClick(t, tester, "Search project files")
	tester.Type("item")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool { return tree.index != nil && tree.index.Expanded && tree.matched == "item" })
	if len(tree.matches) != 4200 {
		t.Fatal("missing results", len(tree.matches))
	}
	tester.Type("4199")
	tester.Advance(160 * time.Millisecond)
	settleResource(t, p, tester, func() bool { return tree.matched == "item4199" })
	if len(tree.matches) != 1 || tree.matches[0].Path != "item4199.txt" {
		t.Fatal("stale results", len(tree.matches))
	}
}
