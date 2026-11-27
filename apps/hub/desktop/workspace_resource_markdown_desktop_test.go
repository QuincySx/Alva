// INPUT: Real Markdown files, project tree and source controls, and native headless frames.
// OUTPUT: File preview coverage for highlighted and unknown fences, document extensions, charts, tables, and Mermaid.
// POS: [L7 Hub UI test] Exercises the file reader without an OS window, network or model.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestWorkspaceProjectMarkdownRendersNativeExtensions(t *testing.T) {
	const file = "guide.MKDN"
	const code = "export const example = \"颜色\";\n"
	document := "# 阅读示例\n\n" +
		"```TSX example\n" + code + "```\n\n" +
		"```unknown-language\n\t未知格式的源码\n```\n\n" +
		"公式 $a_i + b$。\n\n$$\n\\frac{x}{y}\n$$\n\n" +
		"| 项目 | 值 |\n| --- | ---: |\n| **乙** | 10 |\n| *甲* | 2 |\n\n" +
		"- [x] 完成事项\n\n" +
		"脚注说明[^note]\n\n[^note]: 定义在后面。\n\n" +
		"```mermaid\n" + mermaidFlow + "```\n"
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, map[string]string{file: document})
	tester := resourceTester(p, 900, 1060)
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	connectionClick(t, tester, "Open resource "+file)
	settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == file })
	for _, text := range []string{"阅读示例", "未知格式的源码", "a_i + b", "\\frac{x}{y}", "完成事项", "定义在后面。"} {
		if !tester.HasText(text) {
			t.Fatalf("missing %q from the file document: %q", text, tester.Texts())
		}
	}
	fence, ok := tester.Find("Code, TSX")
	if !ok {
		t.Fatal("the native renderer did not use the fence's language tag")
	}
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		tester.Frame()
		fg := p.resources.markdown.Theme.CodeColors.TokenColor(editor.TokenKeyword)
		if !workspaceFileCodeColorPresent(tester, fence, color.RGBA{R: fg.R, G: fg.G, B: fg.B, A: fg.A}) {
			t.Fatalf("TSX keywords did not paint with the native palette (dark=%v)", dark)
		}
	}
	connectionClick(t, tester, "Copy code")
	if tester.Clipboard() != code {
		t.Fatalf("fence copy = %q, want %q", tester.Clipboard(), code)
	}
	scope := "file:" + p.workspaceActiveFilePreview().ID + ":" + file
	table := fmt.Sprintf("%s@%d", scope, strings.Index(document, "| 项目 |"))
	connectionClick(t, tester, "Table "+table+" column 值")
	connectionClick(t, tester, "Copy table as CSV "+table)
	if got := tester.Clipboard(); !strings.Contains(got, "甲,2\r\n乙,10\r\n") {
		t.Fatalf("file table did not sort and copy numerically: %q", got)
	}
	doc := parser.Parse(document)
	for i := 1; i < doc.Block(0).Next; i++ {
		if doc.Block(i).Language() == "mermaid" {
			waitMermaid(t, tester, fmt.Sprintf("Mermaid diagram %s#%d", scope, i))
			break
		}
	}
	if len(p.mermaid.views) != 1 {
		t.Fatal("the closed file fence did not use the native Mermaid renderer")
	}
	connectionClick(t, tester, "查看源码")
	if code := p.resources.code; code == nil || code.Buffer.String() != document || code.Buffer.Language().Name != "Markdown" {
		t.Fatal("source mode did not preserve the full highlighted Markdown")
	}
	connectionClick(t, tester, "查看预览")
	if _, found := tester.Find("Table grid " + table); !found || p.resources.code != nil {
		t.Fatal("switching back did not restore the rendered file")
	}
}

func workspaceFileCodeColorPresent(tester *ui.Tester, bounds ui.Rect, color color.RGBA) bool {
	image := tester.Image()
	for y := max(0, int(bounds.Y)); y < min(image.Bounds().Dy(), int(bounds.Y+bounds.H)); y++ {
		for x := max(0, int(bounds.X)); x < min(image.Bounds().Dx(), int(bounds.X+bounds.W)); x++ {
			if image.RGBAAt(x, y) == color {
				return true
			}
		}
	}
	return false
}

func TestWorkspaceGitRestoredMarkdownUsesProjectRenderers(t *testing.T) {
	f := newGitDesktopFixture(t, true, "")
	p := f.p
	const file = "restored.md"
	document := "| 标记 |\n| --- |\n| 恢复后的表格 |\n\n" + "```mermaid\n" + mermaidFlow + "```\n"
	f.write(t, file, document)
	f.git(t, "add", "--", file)
	f.git(t, "commit", "-m", "track Markdown document")
	if err := os.Remove(filepath.Join(f.repo, file)); err != nil {
		t.Fatal(err)
	}
	tester := resourceTester(p, 900, 700)
	openWorkspaceFilesForTest(t, p, tester)
	observeFileGit(t, p, tester, func() bool { return p.workspaceFileChange(file, false).Missing })
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "git-file", BranchID: f.session.ActiveBranchID, URI: file, Title: file})
	observeFileGit(t, p, tester, func() bool { return p.resources.fileChanges.diff.loaded })

	f.write(t, file, document)
	observeFileGit(t, p, tester, func() bool { return !p.workspaceFileChange(file, false).Missing && !p.workspaceFileDiffOpen() })
	p.pollWorkspaceFile(time.Now())
	settleResource(t, p, tester, func() bool { return string(p.resources.page.Body.Data) == document })
	tab := p.workspaceActiveFilePreview()
	if tab == nil || tab.Kind != "git-file" || workspacePreviewPath(tab) != file {
		t.Fatal("the restored document must use its existing Git-file tab")
	}
	scope := "file:" + tab.ID + ":" + file
	if _, found := tester.Find("Table grid " + scope + "@0"); !found {
		t.Fatal("the restored file did not render its native table")
	}
	for d, i := parser.Parse(document), 1; i < d.Block(0).Next; i++ {
		if d.Block(i).Language() == "mermaid" {
			waitMermaid(t, tester, fmt.Sprintf("Mermaid diagram %s#%d", scope, i))
			return
		}
	}
	t.Fatal("the restored document did not contain its expected diagram fence")
}

func TestWorkspaceResourceMarkdownOptionsDropProjectHooks(t *testing.T) {
	p, _ := resourcePageFixture(t)
	source := chartReply(chartFixtures["bar"]) + "\n| Column |\n| --- |\n| value |\n\n" + "```mermaid\n" + mermaidFlow + "```\n"
	tab := hub.WorkspaceTab{Kind: "file", ID: "scope-file", BranchID: "branch"}
	tester := ui.NewTester(func(c *ui.Context) {
		p.buildWorkspaceResourceMarkdown(c, &tab, "same.md", source)
	}, 640, 560)
	table := fmt.Sprintf("Table grid file:scope-file:same.md@%d", strings.Index(source, "| Column |"))
	if _, found := tester.Find(table); !found {
		t.Fatal("expected the file table to use the workspace hook")
	}
	plot := "Chart plot file:scope-file:same.md#2"
	if _, found := tester.Find(plot); !found {
		t.Fatal("expected the file chart to use the workspace hook")
	}
	tab.Kind = "artifact"
	tester.Frame()
	_, artifactPlot := tester.Find(plot)
	_, artifactChartSource := tester.Find("Code, chart")
	if artifactPlot || !artifactChartSource || !tester.HasText("value") || !tester.HasText(strings.TrimSpace(mermaidFlow)) ||
		p.resources.markdown.Code != nil || p.resources.markdown.Block != nil {
		t.Fatalf("artifact Markdown inherited project readers: %v", tester.Texts())
	}
}

func TestWorkspaceProjectMarkdownChartSwitchesSourceAndScopesView(t *testing.T) {
	p, session := resourcePageFixture(t)
	const first, second = "first.md", "second.md"
	json := chartFixtures["bar"]
	document := chartReply(json)
	writeResourceFiles(t, session.Workspace, map[string]string{first: document, second: document})
	tester := resourceTester(p, 900, 760)
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 2 })
	open := func(name string) string {
		t.Helper()
		connectionClick(t, tester, "Open resource "+name)
		settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == name })
		label := "file:" + p.workspaceActiveFilePreview().ID + ":" + name + "#2"
		if bounds, found := tester.Find("Chart plot " + label); !found || bounds.W < 150 || bounds.H < 150 {
			t.Fatalf("expected the native chart in %s, got %v", name, bounds)
		}
		return label
	}
	label := open(first)
	connectionClick(t, tester, "Chart data toggle "+label)
	connectionClick(t, tester, "Copy code")
	if source := tester.Clipboard(); source != json+"\n" {
		t.Fatalf("the chart did not preserve its source data: %q", source)
	}
	connectionClick(t, tester, "查看源码")
	if code := p.resources.code; code == nil || code.Buffer.String() != document {
		t.Fatal("source mode did not show the original document")
	}
	connectionClick(t, tester, "查看预览")
	if _, found := tester.Find("Code, chart"); !found {
		t.Fatal("the chart lost its data view when returning to Markdown preview")
	}
	open(second)
	if _, found := tester.Find("Code, chart"); found || p.charts.parses != 1 {
		t.Fatal("an identical chart shared its view state across files or reparsed its data")
	}
}
