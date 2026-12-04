// INPUT: A real project PDF, isolated system decoder and MyGo file panel.
// OUTPUT: Coverage for project selection, native page pixels and returning to raw bytes.
// POS: [L7 Hub UI tests] Exercises the native reader without opening an OS window.
//go:build desktop && darwin

package hubdesktop

import (
	"context"
	"os"
	"testing"

	"github.com/QuincySx/Alva/platform/system/document"
)

func TestProjectPDFReaderAndBinaryView(t *testing.T) {
	p, session := resourcePageFixture(t)
	p.Service.Documents = document.NewProcessor()
	t.Cleanup(func() { _ = p.Service.Documents.Close(context.Background()) })
	writeResourceFiles(t, session.Workspace, map[string]string{"paper.pdf": string(composerSoakPDF())})
	tester := resourceTester(p, 800, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	connectionClick(t, tester, "Open resource paper.pdf")
	settleResource(t, p, tester, func() bool { d := p.resources.document; return d != nil && d.cancel == nil })
	d := p.resources.document
	if d.bitmap == nil || d.pages != 1 || !tester.HasText("1 / 1") {
		t.Fatal(d.problem, tester.Texts())
	}
	connectionClick(t, tester, "查看二进制")
	settleResource(t, p, tester, func() bool { return p.resources.raw && !p.resources.loading })
	if !tester.HasText("Actual resource bytes") {
		t.Fatal(tester.Texts())
	}
}

func TestProjectExcelWorkbookSwitchesSheetAndKeepsCellAddresses(t *testing.T) {
	data, err := os.ReadFile("testdata/quarters.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	p, session := resourcePageFixture(t)
	p.Service.Documents = document.NewProcessor()
	t.Cleanup(func() { _ = p.Service.Documents.Close(context.Background()) })
	writeResourceFiles(t, session.Workspace, map[string]string{"quarters.xlsx": string(data)})
	tester := resourceTester(p, 960, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	connectionClick(t, tester, "Open resource quarters.xlsx")
	settleResource(t, p, tester, func() bool { d := p.resources.document; return d != nil && d.cancel == nil })
	d := p.resources.document
	if len(d.sheets) != 2 || d.sheets[0].Rows[0][2] != "10" {
		t.Fatal(d.problem, d.sheets)
	}
	connectionClick(t, tester, "下一页")
	if !tester.HasText("项目 1-25") {
		t.Fatal(tester.Texts())
	}
	companionSelect(t, tester, "选择工作表", "第二季")
	if !tester.HasText("项目 2-1") || d.rowPage != 0 {
		t.Fatal(tester.Texts())
	}
	connectionClick(t, tester, "A1 项目 2-1")
	if d.cellValue != "项目 2-1" {
		t.Fatal(d.cellAddress, d.cellValue, tester.Texts())
	}
}
