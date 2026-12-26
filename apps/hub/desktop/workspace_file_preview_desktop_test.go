//go:build desktop

package hubdesktop

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func assertWorkspaceFileBinaryInHeader(t *testing.T, tester *ui.Tester, label string, selected bool) ui.Rect {
	t.Helper()
	bar, hasBar := tester.Find("Resource path and find")
	actions, hasActions := tester.Find("Resource file actions")
	button, hasButton := tester.AccessByRole(ui.RoleButton, label)
	bounds := button.Bounds
	if !hasBar || !hasActions || !hasButton || button.Checked != selected || bounds.W != theme.ControlIcon || bounds.H != theme.ControlIcon ||
		bounds.Y < bar.Y || bounds.Y+bounds.H > bar.Y+bar.H || bounds.X < actions.X || bounds.X+bounds.W > actions.X+actions.W+.5 || actions.X+actions.W > bar.X+bar.W+.5 {
		t.Fatal("binary icon is missing, clipped or in the wrong state", label, bar, actions, button)
	}
	var matches int
	for _, entry := range tester.AccessAll() {
		if entry.Role == ui.RoleButton && entry.Name == label {
			matches++
		}
	}
	if matches != 1 {
		t.Fatal("the file reader exposes multiple binary buttons", label, matches)
	}
	return bounds
}

func TestWorkspaceFileBinaryAndGitShareNarrowHeader(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	const name = "long-image-filename-for-narrow-workspace-header.png"
	f.write(t, name, string(projectImageFixture(t)))
	f.git(t, "add", "--", name)
	f.git(t, "commit", "-m", "add image fixture")
	f.write(t, name, string(append(projectImageFixture(t), 0)))
	p := f.p
	tester := resourceTester(p, 304, 640)
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) > 0 })
	connectionClick(t, tester, "Open resource "+name)
	observeFileGit(t, p, tester, func() bool {
		return !p.resources.loading && p.resources.page.Body.Title == name && p.workspaceFileChange(name, false).Badge == "M"
	})
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		binary := assertWorkspaceFileBinaryInHeader(t, tester, "查看二进制", false)
		git, found := tester.Find("查看改动")
		if !found || git.W != theme.ControlIcon || git.H != theme.ControlIcon || git.Y != binary.Y || git.X+git.W+theme.Space1 != binary.X || tester.HasText("查看文件结构") {
			t.Fatal("the binary icon is not next to Git in the narrow header", git, binary)
		}
		connectionClick(t, tester, "查看二进制")
		settleResource(t, p, tester, func() bool { return !p.resources.loading && tester.HasText("Actual resource bytes") })
		binary = assertWorkspaceFileBinaryInHeader(t, tester, "返回图片", true)
		structure := assertWorkspaceFileBinaryInHeader(t, tester, "查看文件结构", false)
		git, _ = tester.Find("查看改动")
		tree, _ := tester.Find("项目文件树")
		if git.X+git.W+theme.Space1 != binary.X || binary.X+binary.W+theme.Space1 != structure.X || structure.X+structure.W+theme.Space1 != tree.X || structure.Y != binary.Y {
			t.Fatal("the structure icon is not between binary and the file tree in the narrow header", git, binary, structure, tree)
		}
		if got, want := tester.Image().RGBAAt(int(binary.X+4), int(binary.Y+binary.H/2)), theme.For(dark).Border; got.R != want.R || got.G != want.G || got.B != want.B {
			t.Fatalf("dark=%v selected binary icon uses %v, want neutral %v", dark, got, want)
		}
		bar, _ := tester.Find("Resource path and find")
		surface := theme.For(dark).Surface
		if got := tester.Image().RGBAAt(int(bar.X+4), int(bar.Y+bar.H-1)); got.R == surface.R && got.G == surface.G && got.B == surface.B {
			t.Fatalf("dark=%v file header missing 1px bottom hairline at y=%d: %v", dark, int(bar.Y+bar.H-1), got)
		}
		if got := tester.Image().RGBAAt(int(bar.X+bar.W-4), int(bar.Y+bar.H)); got.R != surface.R || got.G != surface.G || got.B != surface.B {
			t.Fatalf("dark=%v file reader surface shifted at y=%d: %v, want %v", dark, int(bar.Y+bar.H), got, surface)
		}
		connectionClick(t, tester, "查看文件结构")
		if got := assertWorkspaceFileBinaryInHeader(t, tester, "返回十六进制", true); got != structure || !tester.HasText("Binary format fields") {
			t.Fatal("opening the structure lost its selected icon or fields", got, structure, tester.Texts())
		}
		connectionClick(t, tester, "返回十六进制")
		assertWorkspaceFileBinaryInHeader(t, tester, "查看文件结构", false)
		connectionClick(t, tester, "查看改动")
		if !p.workspaceFileDiffOpen() || tester.HasText("返回图片") || tester.HasText("查看文件结构") {
			t.Fatal("Git diff left a byte viewer control active", tester.Texts())
		}
		connectionClick(t, tester, "返回文件")
		assertWorkspaceFileBinaryInHeader(t, tester, "返回图片", true)
		connectionClick(t, tester, "返回图片")
		if !tester.HasText("Project image preview") {
			t.Fatal("the title bar could not return to the image")
		}
	}
}

func TestWorkspaceFileCompiledOutputsOpenBinary(t *testing.T) {
	p, session := resourcePageFixture(t)
	// A Mach-O arm64 header without an extension, and an ELF with a versioned
	// shared-library name, both model ordinary build outputs.
	mach := "\xcf\xfa\xed\xfe\x0c\x00\x00\x01\x00\x00\x00\x00\x02\x00\x00\x00" + strings.Repeat("\x00", 16)
	elf := "\x7fELF\x02\x01\x01" + strings.Repeat("\x00", 9) + "\x03\x00\x3e\x00\x01" + strings.Repeat("\x00", 43)
	iso := strings.Repeat("\x00", 0x8000) + "\x01CD001\x01"
	writeResourceFiles(t, session.Workspace, map[string]string{"AppBinary": mach, "libsample.so.1": elf, "boot.iso": iso})
	tester := resourceTester(p, 656, 640)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 3 })
	assertBytes := func(name string) {
		t.Helper()
		settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == name })
		if !p.resources.raw || !tester.HasText("Actual resource bytes") || tester.HasText("查看二进制") || tester.HasText("关闭二进制查看") || p.resources.code != nil {
			t.Fatal("the build output did not start in the byte viewer", name, tester.Texts())
		}
		assertWorkspaceFileBinaryInHeader(t, tester, "查看文件结构", false)
	}
	for _, name := range []string{"AppBinary", "libsample.so.1", "boot.iso"} {
		connectionClick(t, tester, "Open resource "+name)
		assertBytes(name)
	}
	doubleClickWorkspaceFile(t, tester, "Open resource AppBinary")
	settleResource(t, p, tester, func() bool { return p.workspaceActiveResource().Kind == "file" })
	assertBytes("AppBinary")
	connectionClick(t, tester, "查看文件结构")
	assertWorkspaceFileBinaryInHeader(t, tester, "返回十六进制", true)
	if !tester.HasText("Binary format fields") || !tester.HasText("CPU") {
		t.Fatal("the build output could not open its structure", tester.Texts())
	}
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-file-compiled-structure.png")
}

func TestWorkspaceFileBinaryContinuesWithAbsoluteOffsets(t *testing.T) {
	p, session := resourcePageFixture(t)
	const name = "unknown.payload"
	const stamp = "Second range!\nXY"
	const pageBytes = projectfiles.FilePageBytes
	file := "A\x00\xff!" + strings.Repeat("\x00", pageBytes-4) + stamp + strings.Repeat("z", pageBytes-len(stamp)) + "EOF\x00"
	writeResourceFiles(t, session.Workspace, map[string]string{name: file})
	tester := resourceTester(p, 432, 600)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	connectionClick(t, tester, "Open resource "+name)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == name })
	if !tester.HasText("二进制文件") || tester.HasText("Actual resource bytes") || tester.HasText("继续读取") {
		t.Fatal("binary content was presented before the explicit read", tester.Texts())
	}
	assertWorkspaceFileBinaryInHeader(t, tester, "查看二进制", false)
	connectionClick(t, tester, "查看二进制")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.raw })
	view := p.resources.filePages[p.workspaceActiveFilePreview().ID].binary
	first, last := view.hex.Visible()
	path, hasPath := tester.Access("Resource path")
	if first != 0 || last <= first || last >= 100 || !hasPath || !strings.Contains(path.Description, "未知二进制格式") || !tester.HasText("00000000") ||
		!tester.HasText("41 00 ff 21") || tester.HasText("查看文件结构") || p.resources.code != nil {
		t.Fatal("unknown file did not use the virtual hex viewer", first, last, tester.Texts())
	}
	table, foundTable := tester.Find("Actual resource bytes")
	ascii, foundASCII := tester.Find("A..!")
	if !foundTable || !foundASCII || view.hexRowBytes != 4 || ascii.X+ascii.W > table.X+table.W {
		t.Fatal("ASCII must remain visible with the tree open in a 432dp window", table, ascii, view.hexRowBytes)
	}
	asciiWidth := ascii.W
	tester.SetSize(304, 600)
	assertWorkspaceFileBinaryInHeader(t, tester, "关闭二进制查看", true)
	table, foundTable = tester.Find("Actual resource bytes")
	ascii, foundASCII = tester.Find("A..!")
	if !foundTable || foundASCII && ascii.W >= asciiWidth {
		t.Fatal("the smallest fixture must overflow", table, ascii)
	}
	// The smallest pane still exposes all bytes by horizontal scrolling.
	tester.Scroll(table.X+table.W/2, table.Y+table.H/2, 600, 0)
	if ascii, foundASCII = tester.Find("A..!"); !foundASCII || ascii.W < asciiWidth-0.1 || ascii.X < table.X || ascii.X+ascii.W > table.X+table.W {
		t.Fatal("horizontal scrolling did not expose the exact ASCII column", table, ascii)
	}
	tester.Scroll(table.X+table.W/2, table.Y+table.H/2, -600, 0)
	tester.SetSize(432, 600)
	connectionClick(t, tester, "项目文件树")
	if view.hexRowBytes != 8 || !tester.HasText("A..!....") {
		t.Fatal("hiding the tree did not expand the byte rows", view.hexRowBytes, tester.Texts())
	}
	connectionClick(t, tester, "文件操作")
	for _, item := range tester.Menu() {
		if strings.Contains(item, "查找") {
			t.Fatal("the binary viewer exposed text find", tester.Menu())
		}
	}
	tester.Key(0, ui.KeyEscape)
	connectionClick(t, tester, "继续读取")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.NextOffset > pageBytes })
	if p.resources.page.Body.NextOffset != pageBytes*2 || !p.resources.page.Body.Binary || p.resources.filePages[p.workspaceActiveFilePreview().ID].binary != view ||
		!tester.HasText("00010000") || !tester.HasText("53 65 63 6f 6e 64 20 72") || string(p.resources.page.Body.Data[pageBytes:pageBytes+len(stamp)]) != stamp {
		t.Fatal("the next range changed the byte viewer or lost the file's absolute position", p.resources.page.Body.NextOffset, tester.Texts())
	}
	connectionClick(t, tester, "项目文件树")
	if view.hexRowBytes != 4 || !tester.HasText("00010000") || !tester.HasText("53 65 63 6f") {
		t.Fatal("reopening the tree lost the continued range", view.hexRowBytes, tester.Texts())
	}
	connectionClick(t, tester, "继续读取")
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.NextOffset > pageBytes*2 })
	if p.resources.page.Body.HasMore || p.resources.page.Body.NextOffset != int64(len(file)) ||
		!tester.HasText("00020000") || !tester.HasText("45 4f 46 00") || tester.HasText("继续读取") {
		t.Fatal("the partial final row or range progress was wrong", tester.Texts())
	}

	writeResourceFiles(t, session.Workspace, map[string]string{name: "Updated ordinary text."})
	connectionClick(t, tester, "文件操作")
	if err := tester.ChooseMenuItem("刷新当前资料"); err != nil {
		t.Fatal(err)
	}
	settleResource(t, p, tester, func() bool { return !p.resources.loading })
	if p.resources.page.Body.Binary || p.resources.raw || p.resources.code == nil || p.resources.code.Buffer.String() != "Updated ordinary text." ||
		p.resources.filePages[p.workspaceActiveFilePreview().ID].binary != nil {
		t.Fatal("refresh retained a previous revision's binary mode after the file became text", tester.Texts())
	}
}

func openWorkspaceFileFind(t *testing.T, tester *ui.Tester) {
	t.Helper()
	connectionClick(t, tester, "文件操作")
	if err := tester.ChooseMenuItem("在文件中查找…"); err != nil {
		t.Fatal(err)
	}
	if !tester.Focused("Find in currently loaded content") {
		t.Fatal("choosing file find did not focus the loaded-content search")
	}
}

func TestWorkspaceReadingMenuRejectsChoiceAfterFilePreviewChanges(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"first.txt": "first body", "second.txt": "second body"})
	tester := resourceTester(p, 700, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 2 })
	connectionClick(t, tester, "Open resource first.txt")
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == "first.txt" })
	connectionClick(t, tester, "文件操作")

	// Both previews reuse the same tree tab and menu trigger. Simulate a view
	// change arriving while the native menu is still open.
	tab := p.workspaceActiveResource()
	p.selectWorkspaceTreeFile(tab, p.workspaceFileTree(tab), "second.txt", false)
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == "second.txt" })
	if err := tester.ChooseMenuItem("查看校验信息"); err != nil {
		t.Fatal(err)
	}
	if p.resources.metadata {
		t.Fatal("first file's reading menu disclosed metadata for the replacement file")
	}
	connectionClick(t, tester, "文件操作")
	if err := tester.ChooseMenuItem("查看校验信息"); err != nil || !p.resources.metadata {
		t.Fatal("the active preview could not disclose its own metadata", err)
	}
}

func TestWorkspaceFileMarkdownModesAtNarrowWidth(t *testing.T) {
	p, session := resourcePageFixture(t)
	const file = "guide.markdown"
	markdown := "# 指南\n\n" + strings.Repeat("正文内容。\n\n", 60)
	writeResourceFiles(t, session.Workspace, map[string]string{file: markdown})
	tester := resourceTester(p, 304, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	projectTab := p.workspaceActiveResource().ID
	connectionClick(t, tester, "Open resource "+file)
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == file })
	assertModes := func() {
		t.Helper()
		reader, read := tester.Find("Project file preview")
		header, hasHeader := tester.Find("Resource path and find")
		source, hasSource := tester.Find("查看源码")
		if !read || !hasHeader || !hasSource || source.W <= 0 || source.Y+source.H > reader.Y ||
			source.X < header.X || source.X+source.W > header.X+header.W || !tester.HasText("指南") {
			t.Fatal("default Markdown preview or its toolbar action is clipped", reader, header, source, tester.Texts())
		}
		if tester.HasText("只读") || tester.HasText("查看改动") || tester.HasText("列出于") || tester.HasText(workspaceByteSize(int64(len(markdown)))) {
			t.Fatal("ordinary preview shows redundant chrome or a Git action", tester.Texts())
		}
		connectionClick(t, tester, "查看源码")
		if p.resources.code == nil || p.resources.code.Buffer.String() != markdown || p.resources.loading {
			t.Fatal("source mode did not use the exact loaded bytes")
		}
		connectionClick(t, tester, "查看预览")
		if _, found := tester.Find("Resource document"); !found || p.resources.code != nil {
			t.Fatal("switching back did not restore rendered Markdown")
		}
	}
	assertModes()
	doubleClickWorkspaceFile(t, tester, "Open resource "+file)
	settleResource(t, p, tester, func() bool { return p.workspaceActiveResource().Kind == "file" && p.resources.page.Body.Title == file })
	assertModes()
	fileTab := p.workspaceActiveResource().ID
	p.closeWorkspaceResource(projectTab)
	tester.Frame()
	connectionClick(t, tester, "查看源码")
	openWorkspaceFileFind(t, tester)
	tester.Type("正文")
	tester.Frame()
	code := p.resources.code
	code.SetScrollY(160)
	tester.Frame()
	connectionClick(t, tester, "项目文件树")
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	if p.workspaceActiveResource().ID != fileTab || p.resources.fileMode != 1 || p.resources.code != code || code.Buffer.String() != markdown ||
		code.ScrollY() < 150 || !p.resources.find || p.resources.findQuery != "正文" {
		t.Fatal("reattaching a project tree reset the fixed file's source view, scroll or find")
	}
}

func TestWorkspaceFileFindAndMenuKeepTheCurrentPathScope(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{
		"first.md":  "# First document\n\nneedle needle\n",
		"second.md": "# Second document\n\nother text\n",
	})
	var revealed string
	p.data.showItem = func(name string) error { revealed = name; return nil }
	tester := resourceTester(p, 656, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 2 })
	connectionClick(t, tester, "Open resource first.md")
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == "first.md" })
	for _, label := range []string{"Find in loaded resource content", "Find in currently loaded content", "Markdown 阅读模式"} {
		if _, shown := tester.Find(label); shown {
			t.Fatal("unexpected duplicate or unsolicited file control", label)
		}
	}
	openWorkspaceFileFind(t, tester)
	tester.Type("needle")
	if !tester.HasText("当前载入内容：2 处匹配") || p.resources.code == nil || len(p.resources.code.TextBackgrounds) != 2 {
		t.Fatal("find did not highlight the loaded file's two matches")
	}
	tester.Move(1, 1)
	saveChatScreenshot(t, tester, "project-file-find.png")
	tester.SetDark(true)
	saveChatScreenshot(t, tester, "project-file-find-dark.png")
	tester.SetDark(false)
	tester.Key(0, ui.KeyEscape)
	if p.resources.find || p.resources.findQuery != "" || !tester.HasText("First document") || p.resources.code != nil {
		t.Fatal("Escape did not restore Markdown preview and clear the query")
	}
	openWorkspaceFileFind(t, tester)
	tester.Type("needle")
	connectionClick(t, tester, "Close resource find")
	if p.resources.find || p.resources.findQuery != "" {
		t.Fatal("the explicit close did not discard the find state")
	}
	openWorkspaceFileFind(t, tester)
	tester.Type("needle")
	connectionClick(t, tester, "Open resource second.md")
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == "second.md" })
	if p.resources.find || p.resources.findQuery != "" || !tester.HasText("Second document") {
		t.Fatal("changing the temporary preview leaked its previous file's query")
	}
	connectionClick(t, tester, "文件操作")
	if err := tester.ChooseMenuItem("在 Finder 中显示"); err != nil || revealed != filepath.Join(session.Workspace, "second.md") {
		t.Fatal("the preview menu did not reveal its exact current file", revealed, err)
	}
	connectionClick(t, tester, "文件操作")
	if err := tester.ChooseMenuItem("复制相对路径"); err != nil || tester.Clipboard() != "second.md" {
		t.Fatal("the preview menu did not copy its current relative path", tester.Clipboard(), err)
	}
}

func TestWorkspaceFileLongBreadcrumbKeepsMarkdownAndDiffReachable(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	const name = "packages/deeply-nested-configuration-and-development-notes/documentation/guide.md"
	const latest = "# 说明\n\n当前内容。\n"
	writeResourceFiles(t, f.repo, map[string]string{name: "# 说明\n\n原有内容。\n"})
	f.git(t, "add", "--", name)
	f.git(t, "commit", "-m", "add nested Markdown fixture")
	f.write(t, name, latest)
	p := f.p
	tester := ui.NewTester(workspaceStaticView(p), 960, 680)
	settleGit(t, tester, func() bool { s := p.workspaceResourceSession(); return s != nil && s.loaded })
	openWorkspaceFilesForTest(t, p, tester)
	p.selectWorkspaceTreeFile(p.workspaceActiveResource(), p.workspaceActiveFileTree(), name, false)
	observeFileGit(t, p, tester, func() bool {
		return !p.resources.loading && p.resources.page.Body.Title == name && p.workspaceFileChange(name, false).Badge == "M"
	})
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		bar, hasBar := tester.Find("Resource path and find")
		filename, hasFile := tester.Find("guide.md")
		path, hasPath := tester.Find("Resource path")
		actions, hasActions := tester.Find("Resource file actions")
		if !hasBar || !hasFile || !hasPath || !hasActions || filename.W < 50 || filename.X < path.X || filename.X+filename.W > path.X+path.W+.5 ||
			path.X+path.W > actions.X || actions.X+actions.W > bar.X+bar.W-theme.Space3+.5 {
			t.Fatalf("dark=%v long breadcrumb clipped its filename or controls: %v %v %v %v", dark, bar, path, filename, actions)
		}
		first, _ := tester.Find("查看改动")
		x := first.X
		for _, label := range []string{"查看改动", "查看源码", "项目文件树", "文件操作"} {
			control, ok := tester.Find(label)
			if !ok || control.W != theme.ControlIcon || control.H != theme.ControlIcon || control.X != x || control.X+control.W > actions.X+actions.W+.5 {
				t.Fatalf("dark=%v lost toolbar action %s: %v in %v", dark, label, control, actions)
			}
			x += control.W + theme.Space1
		}
		tree, _ := tester.Find("项目文件树")
		if got, want := tester.Image().RGBAAt(int(tree.X+4), int(tree.Y+tree.H/2)), theme.For(dark).Border; got.R != want.R || got.G != want.G || got.B != want.B {
			t.Fatalf("dark=%v selected tree icon is not neutral: %v (want %v)", dark, got, want)
		}
		suffix := ""
		if dark {
			suffix = "-dark"
		}
		reader, _ := tester.Find("Project file preview")
		tester.ClickAt(reader.X+reader.W/2, reader.Y+reader.H-theme.Space4)
		tester.Move(1, 1)
		saveChatScreenshot(t, tester, "project-files-narrow-long-path-markdown"+suffix+".png")
		tester.SetSize(1440, 960)
		saveChatScreenshot(t, tester, "project-files-toolbar-wide"+suffix+".png")
		tester.SetSize(960, 680)
		connectionClick(t, tester, "文件操作")
		if err := tester.ChooseMenuItem("复制路径"); err != nil || tester.Clipboard() != filepath.Join(f.session.Workspace, filepath.FromSlash(name)) {
			t.Fatal("abbreviated breadcrumb lost its complete copy path", tester.Clipboard(), err)
		}
		connectionClick(t, tester, "查看源码")
		if p.resources.code == nil || p.resources.code.Buffer.String() != latest {
			t.Fatal("modified Markdown did not show its exact source")
		}
		connectionClick(t, tester, "查看改动")
		observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.loaded })
		saveChatScreenshot(t, tester, "project-files-narrow-long-path-diff"+suffix+".png")
		connectionClick(t, tester, "返回文件")
		if !tester.HasText("查看预览") || p.resources.fileMode != 1 || p.resources.code == nil || p.resources.code.Buffer.String() != latest {
			t.Fatal("leaving the diff lost the Markdown source mode")
		}
		connectionClick(t, tester, "查看预览")
		if !tester.HasText("当前内容。") {
			t.Fatal("Markdown preview was unreachable after returning from the comparison")
		}
		if !tester.Focused("查看源码") {
			t.Fatal("the icon toggle did not preserve its keyboard stop when changing names")
		}
		tester.Key(0, ui.KeyEnter)
		if p.resources.fileMode != 1 || p.resources.code == nil {
			t.Fatal("the source icon could not be activated from the keyboard")
		}
		tester.Key(0, ui.KeySpace)
		if p.resources.fileMode != 0 || !tester.HasText("当前内容。") {
			t.Fatal("the preview icon could not be activated from the keyboard")
		}
	}
}

func TestWorkspaceFilePollRefreshesExpandedTextAndRecoversRemovedFile(t *testing.T) {
	p, session := resourcePageFixture(t)
	const file = "readme.md"
	contents := func(heading string) string {
		return "# " + heading + "\n\n" + strings.Repeat("A line of source text.\n", 5100)
	}
	original, replacement := contents("Original"), contents("Updated locally")
	writeResourceFiles(t, session.Workspace, map[string]string{file: original})
	tester := resourceTester(p, 450, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	tab, err := p.Service.WorkspaceFileTab(t.Context(), session.ID, file)
	if err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceResource(tab)
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == file })
	connectionClick(t, tester, "查看源码")
	connectionClick(t, tester, "继续读取")
	settleResource(t, p, tester, func() bool { return string(p.resources.page.Body.Data) == original })
	if p.resources.code == nil {
		t.Fatal("appending reset the source mode")
	}
	p.resources.code.SetScrollY(600)
	tester.Frame()
	writeResourceFiles(t, session.Workspace, map[string]string{file: replacement})
	now := time.Now()
	p.pollWorkspaceFile(now)
	settleResource(t, p, tester, func() bool { return p.resources.fileRefresh.cancel == nil })
	tester.Frame()
	if string(p.resources.page.Body.Data) != replacement || p.resources.page.Body.HasMore || p.resources.code == nil || p.resources.code.ScrollY() < 590 {
		t.Fatal("live refresh lost the loaded extent, source mode or scroll position")
	}
	settleResource(t, p, tester, func() bool { s := p.workspaceResourceSession(); return !s.saving && s.changed == s.saved })
	saved, err := p.Service.WorkspaceViews.Read(t.Context(), session.ID)
	if err != nil || len(saved.Tabs) != 1 || saved.Tabs[0].File == nil || *saved.Tabs[0].File != *p.workspaceActiveResource().File ||
		saved.Tabs[0].File.Revision == tab.File.Revision || saved.Tabs[0].Offset != 0 {
		t.Fatal("live refresh did not save the fixed reading position and verified source", err)
	}
	if err = os.Remove(filepath.Join(session.Workspace, file)); err != nil {
		t.Fatal(err)
	}
	p.pollWorkspaceFile(now.Add(time.Second))
	if p.resources.fileRefresh.cancel != nil || p.resources.problem != "" {
		t.Fatal("polling did not respect its refresh interval")
	}
	now = now.Add(workspaceFileRefreshInterval)
	p.pollWorkspaceFile(now)
	settleResource(t, p, tester, func() bool { return p.resources.fileRefresh.recovering })
	if !tester.HasText("无法读取这个文件") || p.resources.fileMode != 1 {
		t.Fatal("the removed file did not retain its read mode and display its state")
	}
	const restored = "# Restored\n"
	writeResourceFiles(t, session.Workspace, map[string]string{file: restored})
	p.pollWorkspaceFile(now.Add(workspaceFileRefreshInterval))
	settleResource(t, p, tester, func() bool { return p.resources.problem == "" && string(p.resources.page.Body.Data) == restored })
	if p.resources.code == nil || p.resources.code.Buffer.String() != restored || p.resources.fileMode != 1 || p.Service.Runtime.HasActive() {
		t.Fatal("restoring the file did not return its current source")
	}
	p.collapseWorkspaceResources()
	p.pollWorkspaceFile(now.Add(2 * workspaceFileRefreshInterval))
	if p.resources.fileRefresh.cancel != nil || !p.resources.fileRefresh.next.IsZero() {
		t.Fatal("hidden reader scheduled a text refresh")
	}
}

func TestWorkspaceFilePollDiscardsCanceledReadAfterSwitch(t *testing.T) {
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{"first.txt": "before", "second.txt": "selected"})
	tester := resourceTester(p, 432, 700)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	first, err := p.Service.WorkspaceFileTab(t.Context(), session.ID, "first.txt")
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.Service.WorkspaceFileTab(t.Context(), session.ID, "second.txt")
	if err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceResource(first)
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == "first.txt" })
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
	writeResourceFiles(t, session.Workspace, map[string]string{"first.txt": "changed"})
	p.pollWorkspaceFile(time.Now())
	select {
	case <-store.entered:
	case <-time.After(time.Second):
		t.Fatal("file metadata check did not start")
	}
	p.openWorkspaceResource(second)
	select {
	case <-store.canceled:
	case <-time.After(time.Second):
		t.Fatal("switching the reader did not cancel the previous check")
	}
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == "second.txt" })
	if p.resources.fileRefresh.cancel == nil {
		t.Fatal("reader freed a check that was still running")
	}
	close(store.release)
	settleResource(t, p, tester, func() bool { return p.resources.fileRefresh.cancel == nil })
	if p.resources.problem != "" || string(p.resources.page.Body.Data) != "selected" || workspacePreviewPath(p.workspaceActiveFilePreview()) != "second.txt" {
		t.Fatal("late metadata result replaced the selected file")
	}
}

func TestWorkspaceFileNativeRefreshSameMetadata(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native events unavailable")
	}
	p, s := resourcePageFixture(t)
	writeResourceFiles(t, s.Workspace, map[string]string{"live.txt": "before"})
	path := filepath.Join(s.Workspace, "live.txt")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	tester := resourceTester(p, 500, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	tab, err := p.Service.WorkspaceFileTab(t.Context(), s.ID, "live.txt")
	if err != nil {
		t.Fatal(err)
	}
	p.openWorkspaceResource(tab)
	settleResource(t, p, tester, func() bool { return string(p.resources.page.Body.Data) == "before" })
	now := time.Now()
	p.pollWorkspaceFile(now)
	settleResource(t, p, tester, func() bool { return p.resources.fileRefresh.cancel == nil })
	p.pollWorkspaceFile(now)
	// Freeze the fallback clock and preserve length and mtime on every write.
	// Retry writes until the background subscription is established.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err = os.WriteFile(path, []byte("edited"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(40 * time.Millisecond)
		p.pollWorkspaceFile(now)
		if p.resources.fileRefresh.cancel != nil {
			settleResource(t, p, tester, func() bool { return p.resources.fileRefresh.cancel == nil })
			if string(p.resources.page.Body.Data) == "edited" {
				p.collapseWorkspaceResources()
				if p.resources.fileRefresh.fileWatch.stop != nil {
					t.Fatal("hidden subscription")
				}
				return
			}
		}
	}
	t.Fatal("file notification did not refresh preview")
}
