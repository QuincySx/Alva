// INPUT: Product TranscriptService pages of table replies (JSON blocks and Markdown pipe tables), the actual NativePage renderer, MyGo's Markdown parser and headless frames
// OUTPUT: Native grid with title/caption, numeric right alignment, click and keyboard sorting, Markdown/CSV copy, load-more rows, truncation notice, invalid/streaming/unclosed fallbacks, pipe-table edge cases through the same renderer, wide/narrow/dark frames, bounded cache, trace raw text and an opt-in scroll frame gate
// POS: [L7 Hub UI tests] Table data blocks in the Message Stream without a model, process or OS window
//go:build desktop

package hubdesktop

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const tableFixture = `{"title":"季度营收","caption":"单位：万元，按地区汇总","columns":["地区",{"name":"营收","type":"number"},{"name":"同比 %","type":"number"},{"name":"截止日期","type":"date"},"负责人"],"rows":[["华东",1200.5,12.3,"2026-03-31","张三"],["华北",980,-4.1,"2026-03-30","李四"],["华南",100,8,"2026-03-29","王五"],["西南",9,null,"2026-03-28","赵六"],["东北",10,2.5,null,"钱七"]]}`

const tableLabel = "attempt/reply#2"

func tableReply(json string) string { return "结果如下：\n\n```table\n" + json + "\n```\n" }

func saveTableScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_TABLE_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

func tablePage(t *testing.T, reply string, streaming bool, width, height int) (*NativePage, *ui.Tester) {
	t.Helper()
	return chartPage(t, func(s string) []hub.HistoryEntry { return chartHistory(s, reply, streaming) }, width, height)
}

// tableInk returns the horizontal extent, in DIPs, of pixels inside r that
// differ clearly from the color at its top-left corner (the cell background).
func tableInk(t *testing.T, tester *ui.Tester, width float32, r ui.Rect) (float32, float32, bool) {
	t.Helper()
	img := tester.Image()
	scale := float32(img.Bounds().Dx()) / width
	bg := img.RGBAAt(int((r.X+1)*scale), int((r.Y+1)*scale))
	lo, hi, found := float32(math.MaxFloat32), float32(0), false
	for y := int(r.Y * scale); y < int((r.Y+r.H)*scale); y++ {
		for x := int(r.X * scale); x < int((r.X+r.W)*scale); x++ {
			p := img.RGBAAt(x, y)
			d := math.Abs(float64(p.R)-float64(bg.R)) + math.Abs(float64(p.G)-float64(bg.G)) + math.Abs(float64(p.B)-float64(bg.B))
			if d > 90 {
				lo, hi, found = min(lo, float32(x)/scale), max(hi, float32(x)/scale), true
			}
		}
	}
	return lo, hi, found
}

func tableTextY(t *testing.T, tester *ui.Tester, text string) float32 {
	t.Helper()
	r, ok := tester.Find(text)
	if !ok {
		t.Fatal("cell missing", text, tester.Texts())
	}
	return r.Y
}

func tableRowOrder(t *testing.T, tester *ui.Tester, cells ...string) {
	t.Helper()
	for i := 1; i < len(cells); i++ {
		if tableTextY(t, tester, cells[i-1]) >= tableTextY(t, tester, cells[i]) {
			t.Fatalf("rows out of order: %q should be above %q (%v)", cells[i-1], cells[i], cells)
		}
	}
}

func TestWorkspaceTableBlockDrawsNativeGrid(t *testing.T) {
	p, tester := tablePage(t, tableReply(tableFixture), false, 1240, 900)
	block, ok := tester.Find("Table block " + tableLabel)
	if !ok {
		t.Fatal("table block missing", tester.Texts())
	}
	grid, ok := tester.Find("Table grid " + tableLabel)
	if !ok || grid.Y < block.Y || grid.Y+grid.H > block.Y+block.H || grid.H < 150 {
		t.Fatal("grid missing or outside its block", grid, block)
	}
	for _, text := range []string{"季度营收", "单位：万元，按地区汇总", "地区", "营收", "截止日期", "华东", "1200.5", "-4.1", "2026-03-31", "钱七", "5 行 × 5 列", "查看数据", "复制 Markdown", "复制 CSV"} {
		if !tester.HasText(text) {
			t.Fatal("table text missing", text, tester.Texts())
		}
	}
	if tester.HasText("表格数据无效") || tester.HasText("正在生成表格…") || tester.HasText(`"columns"`) || tester.HasText("加载更多") {
		t.Fatal("valid table fell back, stayed pending or paged five rows", tester.Texts())
	}
	// Numbers sit at the right of their column, text at the left.
	region, _ := tester.Find("Table " + tableLabel + " column 地区")
	revenue, _ := tester.Find("Table " + tableLabel + " column 营收")
	nine, _ := tester.Find("9")
	if lo, _, ok := tableInk(t, tester, 1240, ui.Rect{X: region.X, Y: nine.Y, W: region.W, H: nine.H}); !ok || lo > region.X+tableCellPadX+4 {
		t.Fatal("text column is not left aligned", lo, region)
	}
	if _, hi, ok := tableInk(t, tester, 1240, ui.Rect{X: revenue.X, Y: nine.Y, W: revenue.W, H: nine.H}); !ok || hi < revenue.X+revenue.W-tableCellPadX-4 {
		t.Fatal("number column is not right aligned", hi, revenue)
	}
	// The block stays inside the reading column; the grid hugs its columns.
	if grid.W > block.W+1 {
		t.Fatal("a table that fits must not overflow", grid, block)
	}
	saveTableScreenshot(t, tester, "table-json-light.png")
	if p.tables.parses != 1 {
		t.Fatal("one block text parsed more than once across frames", p.tables.parses)
	}
	// The product projection keeps the original text; only the view draws it.
	found := false
	for _, b := range p.transcriptBlocks {
		found = found || strings.Contains(b.Text, "```table\n"+tableFixture)
	}
	if !found {
		t.Fatal("transcript projection lost the original table text")
	}
}

func TestWorkspaceTableBlockFollowsDarkTheme(t *testing.T) {
	_, tester := tablePage(t, tableReply(tableFixture), false, 1240, 900)
	head, ok := tester.Find("Table " + tableLabel + " column 负责人")
	if !ok {
		t.Fatal("header missing")
	}
	pixel := func() (r, g, b uint8) {
		img := tester.Image()
		scale := float32(img.Bounds().Dx()) / 1240
		c := img.RGBAAt(int((head.X+head.W-3)*scale), int((head.Y+2)*scale))
		return c.R, c.G, c.B
	}
	near := func(r, g, b uint8, want theme.Color) bool {
		d := func(a, b uint8) bool { return math.Abs(float64(a)-float64(b)) < 10 }
		return d(r, want.R) && d(g, want.G) && d(b, want.B)
	}
	if r, g, b := pixel(); !near(r, g, b, theme.Light.Subtle) {
		t.Fatal("light header is not the subtle token", r, g, b)
	}
	tester.SetDark(true)
	tester.Frame()
	if r, g, b := pixel(); !near(r, g, b, theme.Dark.Subtle) {
		t.Fatal("dark header is not the dark subtle token", r, g, b)
	}
	saveTableScreenshot(t, tester, "table-json-dark.png")
}

func TestWorkspaceTableBlockSortsByClickAndKeyboard(t *testing.T) {
	p, tester := tablePage(t, tableReply(tableFixture), false, 1240, 900)
	header := "Table " + tableLabel + " column 营收"
	tableRowOrder(t, tester, "华东", "华北", "华南", "西南", "东北")
	if err := tester.Click(header); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	// Numeric, not textual: 9 < 10 < 100 < 980 < 1200.5.
	tableRowOrder(t, tester, "西南", "东北", "华南", "华北", "华东")
	saveTableScreenshot(t, tester, "table-sorted-ascending.png")
	if err := tester.Click(header); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tableRowOrder(t, tester, "华东", "华北", "华南", "东北", "西南")
	// Clicking focused the header: Enter is the third click, back to source order.
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	tableRowOrder(t, tester, "华东", "华北", "华南", "西南", "东北")
	// Empty cells stay last both ways (同比 has a null in 西南).
	other := "Table " + tableLabel + " column 同比 %"
	for _, want := range [][]string{{"华北", "东北", "华南", "华东", "西南"}, {"华东", "华南", "东北", "华北", "西南"}} {
		if err := tester.Click(other); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		tableRowOrder(t, tester, want...)
	}
	for _, v := range p.tables.views {
		if v.sort != 2 || !v.descending {
			t.Fatal("sort state not kept per block", v)
		}
	}
	announced := strings.Join(tester.Announcements(), "|")
	if !strings.Contains(announced, "已按「营收」升序排列") || !strings.Contains(announced, "已按「营收」降序排列") {
		t.Fatal("sorting not announced", announced)
	}
}

func TestWorkspaceTableBlockCopiesMarkdownAndCSVInShownOrder(t *testing.T) {
	_, tester := tablePage(t, tableReply(tableFixture), false, 1240, 900)
	if err := tester.Click("Table " + tableLabel + " column 营收"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Copy table as Markdown " + tableLabel); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	markdownCopy := tester.Clipboard()
	lines := strings.Split(strings.TrimSpace(markdownCopy), "\n")
	if len(lines) != 7 || !strings.HasPrefix(lines[0], "| 地区") || !strings.Contains(lines[1], "---:") || !strings.HasPrefix(lines[2], "| 西南") || !strings.HasPrefix(lines[6], "| 华东") {
		t.Fatal("markdown copy is not the sorted table", markdownCopy)
	}
	if !tester.HasText("已复制") {
		t.Fatal("copy gave no visible feedback", tester.Texts())
	}
	saveTableScreenshot(t, tester, "table-copied.png")
	tester.Advance(2 * time.Second)
	tester.Frame()
	if tester.HasText("已复制") {
		t.Fatal("copy feedback did not expire")
	}
	if err := tester.Click("Copy table as CSV " + tableLabel); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	want := "地区,营收,同比 %,截止日期,负责人\r\n西南,9,,2026-03-28,赵六\r\n东北,10,2.5,,钱七\r\n华南,100,8,2026-03-29,王五\r\n华北,980,-4.1,2026-03-30,李四\r\n华东,1200.5,12.3,2026-03-31,张三\r\n"
	if got := tester.Clipboard(); got != want {
		t.Fatalf("csv copy\n%q\nwant\n%q", got, want)
	}
}

func tableRows(n int) string {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf(`["行%03d",%d]`, i, i)
	}
	return `{"columns":["名称",{"name":"序号","type":"number"}],"rows":[` + strings.Join(rows, ",") + `]}`
}

func TestWorkspaceTableBlockPagesRowsAndAnnouncesTruncation(t *testing.T) {
	p, tester := tablePage(t, tableReply(tableRows(110)), false, 1240, 1500)
	page := func(first, last int, summary string) {
		t.Helper()
		before, lo, hi, after := fmt.Sprintf("行%03d", first-1), fmt.Sprintf("行%03d", first), fmt.Sprintf("行%03d", last), fmt.Sprintf("行%03d", last+1)
		if !tester.HasText(lo) || !tester.HasText(hi) || tester.HasText(before) || tester.HasText(after) || !tester.HasText(summary) {
			t.Fatal("a page must build exactly its rows", lo, hi, summary, tester.Texts())
		}
	}
	page(0, 19, "第 1–20 行，共 110 行")
	if err := tester.Click("Previous table rows " + tableLabel); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	page(0, 19, "第 1–20 行，共 110 行")
	if err := tester.Click("Next table rows " + tableLabel); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	page(20, 39, "第 21–40 行，共 110 行")
	for range 10 {
		if err := tester.Click("Next table rows " + tableLabel); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	page(100, 109, "第 101–110 行，共 110 行")
	for _, v := range p.tables.views {
		if v.page != 5 {
			t.Fatal("page not kept per block or ran past the end", v.page)
		}
	}
	// A new sort starts again at its first page: descending puts 行109 first.
	// The first page is taller than the last, so the header may move: the
	// second press comes from the keyboard focus the click left on it.
	if err := tester.Click("Table " + tableLabel + " column 序号"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	page(90, 109, "第 1–20 行，共 110 行")
	tableRowOrder(t, tester, "行109", "行108", "行090")
	saveTableScreenshot(t, tester, "table-paged-sorted.png")
	// Over the display limit: the first 200 rows, with what was cut and where the rest is.
	_, cut := tablePage(t, tableReply(tableRows(250)), false, 1240, 900)
	if !cut.HasText("已截断：只显示前 200 行（共 250 行）；完整内容见「查看数据」") {
		t.Fatal("truncation not announced", cut.Texts())
	}
	saveTableScreenshot(t, cut, "table-truncated.png")
	if err := cut.Click("Table data toggle " + tableLabel); err != nil {
		t.Fatal(err)
	}
	cut.Frame()
	if _, ok := cut.Find("Table grid " + tableLabel); ok || !cut.HasText("查看表格") || !cut.HasText(`["行249",249]`) {
		t.Fatal("data view must show the complete original text", cut.Texts())
	}
}

func TestWorkspaceTableBlockFallsBackWithoutHidingText(t *testing.T) {
	bad := `{"columns":["a",{"name":"n","type":"number"}],"rows":[["x","12%"]]}`
	_, tester := tablePage(t, tableReply(bad), false, 1240, 900)
	if !tester.HasText("表格数据无效：第 1 行「n」应为数字或 null") || !tester.HasText("table") {
		t.Fatal("invalid table did not fall back to its code with a reason", tester.Texts())
	}
	if _, ok := tester.Find("Table grid " + tableLabel); ok {
		t.Fatal("invalid payload drew a grid")
	}
	saveTableScreenshot(t, tester, "table-invalid-fallback.png")
	// Streaming: open or still invalid is only pending.
	half := "结果如下：\n\n```table\n{\"columns\":[\"a\"],\"rows\":[[\"x\""
	p, streaming := tablePage(t, half, true, 1240, 900)
	streaming.Advance(2 * time.Second)
	streaming.Frame()
	if _, ok := streaming.Find("Table pending " + tableLabel); !ok || streaming.HasText("表格数据无效") {
		t.Fatal("open streaming block did not show the placeholder", streaming.Texts())
	}
	appendTranscript(t, p, hub.HistoryEntry{Sequence: 4, SessionID: p.selected, AttemptID: "attempt", Event: engine.Event{Kind: engine.MessageDelta, ID: "reply", Text: "]]}\n```\n还在写"}})
	p.applyDetail()
	streaming.Advance(2 * time.Second)
	streaming.Frame()
	if _, ok := streaming.Find("Table grid " + tableLabel); !ok {
		t.Fatal("a closed valid block in a streaming reply did not draw", streaming.Texts())
	}
	// A finished reply that ended inside the block never gets its fence.
	_, unclosed := tablePage(t, "结果如下：\n\n```table\n"+tableFixture+"\n", false, 1240, 900)
	unclosed.Advance(2 * time.Second)
	unclosed.Frame()
	if unclosed.HasText("正在生成表格…") || !unclosed.HasText("表格数据无效：代码块未闭合") {
		t.Fatal("finished reply kept an unclosed block pending", unclosed.Texts())
	}
}

func TestWorkspaceTableFromMarkdownEdgeCases(t *testing.T) {
	parse := func(src string) *tableEntry {
		t.Helper()
		d := parser.Parse(src)
		for i := range d.Len() {
			if d.Block(i).Kind == parser.Table {
				return tableFromDocument(d, i)
			}
		}
		t.Fatal("no table parsed", src)
		return nil
	}
	escaped := parse("| 命令 | 说明 |\n|---|---|\n| `a \\| b` | x \\| y |\n| c | **粗** [链接](https://example.com) |\n")
	if got := escaped.table.Rows[0]; !reflect.DeepEqual(got, []string{"a | b", "x | y"}) {
		t.Fatal("escaped pipes must stay inside the cell", got)
	}
	if runs := escaped.cellRuns(0, 0); len(runs) != 1 || !runs[0].code {
		t.Fatal("code span styling lost", runs)
	}
	if runs := escaped.cellRuns(1, 1); len(runs) != 3 || !runs[0].strong || runs[2].link != "https://example.com" || runs[2].text != "链接" {
		t.Fatal("strong and link runs lost", runs)
	}
	if escaped.cellRuns(1, 0) != nil || escaped.cellRuns(0, 1) != nil {
		t.Fatal("plain cells must not carry runs")
	}
	aligned := parse("| a | b | c | d |\n|:--|:-:|--:|---|\n| 1 | 2 | 3 | x |\n")
	var aligns []product.TableAlign
	for _, column := range aligned.table.Columns {
		aligns = append(aligns, column.Align)
	}
	if !reflect.DeepEqual(aligns, []product.TableAlign{product.TableAlignLeft, product.TableAlignCenter, product.TableAlignRight, product.TableAlignAuto}) {
		t.Fatal("alignment row", aligns)
	}
	ragged := parse("| a | b | c |\n|---|---|---|\n| 1 |\n| 1 | 2 | 3 | 4 |\n")
	if !reflect.DeepEqual(ragged.table.Rows, [][]string{{"1", "", ""}, {"1", "2", "3"}}) || ragged.table.Columns[0].Type != product.TableTypeNumber {
		t.Fatal("ragged rows are padded and cut to the header", ragged.table.Rows)
	}
	unsafe := parse("| a |\n|---|\n| [x](javascript:alert(1)) |\n")
	if runs := unsafe.cellRuns(0, 0); runs != nil || unsafe.table.Rows[0][0] != "x" {
		t.Fatal("non-web links must not become clickable", runs)
	}
	headerOnly := parse("| 只有表头 | 数 |\n|---|--:|\n")
	if len(headerOnly.table.Rows) != 0 || len(headerOnly.table.Columns) != 2 {
		t.Fatal("header-only table", headerOnly.table)
	}
	// MyGo's default parser reads GitHub mentions and references as their own
	// inlines; a cell keeps them as the text written.
	mentions := parse("| 负责人 | 关联 |\n|---|---|\n| @octocat | 见 #12 与 **GH-7** |\n")
	if got := mentions.table.Rows[0]; !reflect.DeepEqual(got, []string{"@octocat", "见 #12 与 GH-7"}) {
		t.Fatal("mentions and references must stay in the cell text", got)
	}
	if runs := mentions.cellRuns(0, 1); len(runs) != 2 || runs[0].text != "见 #12 与 " || !runs[1].strong || runs[1].text != "GH-7" {
		t.Fatal("a reference inside strong keeps its styling", runs)
	}
}

func TestWorkspaceMarkdownPipeTableUsesTheSameRenderer(t *testing.T) {
	reply := "对比如下：\n\n| 名称 | 数量 | 说明 |\n|:--|--:|:-:|\n| 中文中文中文中文 | 9 | a \\| b |\n| abcdefgh | 10 | **重点** |\n| 第三 | 100 | `code` |\n\n结尾。"
	label := fmt.Sprintf("attempt/reply@%d", strings.Index(reply, "| 名称"))
	p, tester := tablePage(t, reply, false, 1240, 900)
	if _, ok := tester.Find("Table grid " + label); !ok {
		t.Fatal("pipe table not drawn by the table renderer", tester.Texts())
	}
	for _, text := range []string{"中文中文中文中文", "a | b", "重点", "code", "3 行 × 3 列", "查看原文", "复制 CSV", "结尾。"} {
		if !tester.HasText(text) {
			t.Fatal("pipe table text missing", text, tester.Texts())
		}
	}
	if tester.HasText("|:--|--:|:-:|") || tester.HasText("a \\| b") {
		t.Fatal("pipe table shown as raw Markdown")
	}
	// CJK measures wider than the same number of Latin letters.
	var e *tableEntry
	for key, entry := range p.tables.entries {
		if key.source == tableFromMarkdown {
			e = entry
		}
	}
	if e == nil || e.table.Columns[1].Type != product.TableTypeNumber {
		t.Fatal("markdown entry missing or numeric column not inferred", e)
	}
	cjk, _ := tester.Find("中文中文中文中文")
	latin, _ := tester.Find("abcdefgh")
	if lo, hi, ok := tableInk(t, tester, 1240, cjk); !ok {
		t.Fatal("cjk cell drew nothing")
	} else if llo, lhi, _ := tableInk(t, tester, 1240, latin); hi-lo <= (lhi-llo)*1.3 {
		t.Fatal("CJK cell should measure clearly wider than 8 Latin letters", hi-lo, lhi-llo)
	}
	// Sorting works the same: 9, 10, 100 by value.
	if err := tester.Click("Table " + label + " column 数量"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Table " + label + " column 数量"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tableRowOrder(t, tester, "第三", "abcdefgh", "中文中文中文中文")
	if err := tester.Click("Copy table as Markdown " + label); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if copied := tester.Clipboard(); !strings.Contains(copied, "| a \\| b") || !strings.HasPrefix(strings.Split(copied, "\n")[2], "| 第三") {
		t.Fatal("markdown copy of a pipe table", copied)
	}
	saveTableScreenshot(t, tester, "table-markdown-light.png")
	if err := tester.Click("Table data toggle " + label); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("| 中文中文中文中文 | 9 | a \\| b |") {
		t.Fatal("original Markdown not shown", tester.Texts())
	}
	tester.SetDark(true)
	tester.Frame()
	saveTableScreenshot(t, tester, "table-markdown-source-dark.png")
}

func TestWorkspaceWideTableScrollsSidewaysAtNarrowWidth(t *testing.T) {
	columns, cells := make([]string, 12), make([]string, 12)
	for i := range columns {
		columns[i] = fmt.Sprintf(`"第 %d 列的较长列名"`, i+1)
		cells[i] = fmt.Sprintf(`"单元格内容 %d，有一些说明文字"`, i+1)
	}
	row := "[" + strings.Join(cells, ",") + "]"
	wide := `{"columns":[` + strings.Join(columns, ",") + `],"rows":[` + row + "," + row + "," + row + `]}`
	for _, size := range []struct {
		name          string
		width, height int
	}{{"wide", 1240, 900}, {"narrow", 720, 900}} {
		t.Run(size.name, func(t *testing.T) {
			_, tester := tablePage(t, tableReply(wide), false, size.width, size.height)
			block, okBlock := tester.Find("Table block " + tableLabel)
			scroll, okScroll := tester.Find("Table scroll " + tableLabel)
			_, okGrid := tester.Find("Table grid " + tableLabel)
			if !okBlock || !okScroll || !okGrid {
				t.Fatal("wide table parts missing", tester.Texts())
			}
			if scroll.W > block.W+1 || scroll.X < block.X-1 {
				t.Fatal("the scroll area must stay inside the reading column", scroll, block)
			}
			// Find reports clipped bounds: the twelfth column starts past the
			// scroll area's right edge until the grid scrolls sideways.
			last, _ := tester.Find("Table " + tableLabel + " column 第 12 列的较长列名")
			if last.X < scroll.X+scroll.W {
				t.Fatal("a 12-column table should be wider than its scroll area", last, scroll)
			}
			if size.name == "narrow" {
				for range 40 {
					tester.Scroll(scroll.X+scroll.W/2, scroll.Y+scroll.H/2, 240, 0)
					tester.Frame()
				}
				after, _ := tester.Find("Table " + tableLabel + " column 第 12 列的较长列名")
				if after.X >= last.X || after.W <= 0 || after.X+after.W > scroll.X+scroll.W+1 {
					t.Fatal("wide table did not scroll sideways to its last column", last, after, scroll)
				}
				if moved, _ := tester.Find("Table block " + tableLabel); moved.X != block.X {
					t.Fatal("sideways scroll must stay inside the table", moved, block)
				}
			}
			saveTableScreenshot(t, tester, "table-wide-"+size.name+"-light.png")
			tester.SetDark(true)
			tester.Frame()
			saveTableScreenshot(t, tester, "table-wide-"+size.name+"-dark.png")
		})
	}
}

func TestWorkspaceTableCacheAndTraceStayBounded(t *testing.T) {
	p, _ := tablePage(t, "plain", false, 800, 600)
	for i := range 3 * tableCacheEntries {
		p.tables.entry(tableEntryKey{tableFromCode, fmt.Sprint(i)}, func() *tableEntry {
			value, err := product.ParseTable(tableRows(200))
			return &tableEntry{table: value, err: err}
		})
	}
	if len(p.tables.entries) > tableCacheEntries || p.tables.cached > tableCacheBytes {
		t.Fatal("table cache is unbounded", len(p.tables.entries), p.tables.cached)
	}
	for i := range 2 * tableViewEntries {
		p.tables.view(tableViewKey{"s", fmt.Sprint(i), tableFromCode, 1})
	}
	if len(p.tables.views) > tableViewEntries || len(p.tables.viewOrder) > tableViewEntries {
		t.Fatal("table view state is unbounded", len(p.tables.views))
	}
	if p.trace.markdown == nil || p.trace.markdown.Code["table"] != nil || p.trace.markdown.Block != nil {
		t.Fatal("trace details must keep table blocks and pipe tables as original text")
	}
	// The estimate covers what a drawn, sorted 200-row entry keeps.
	value, _ := product.ParseTable(tableRows(200))
	e := &tableEntry{table: value}
	estimate := tableEntryBytes(tableRows(200), e)
	kept := len(tableRows(200)) + 200*(24+2*16) + 200*8
	for _, row := range value.Rows {
		for _, cell := range row {
			kept += len(cell)
		}
	}
	if estimate < kept {
		t.Fatal("cache byte estimate is below what the entry keeps", estimate, kept)
	}
}

// ALVA_UI_BENCH=1 scrolls a transcript of 60 replies, each a 12-column,
// 200-row table showing its first 20-row page, with several tables on screen;
// it measures headless build, layout and paint CPU only.
func TestWorkspaceTableScrollFrameBudget(t *testing.T) {
	if os.Getenv("ALVA_UI_BENCH") != "1" {
		t.Skip("set ALVA_UI_BENCH=1 to run the table frame-time gate")
	}
	columns := make([]string, 12)
	for i := range columns {
		columns[i] = fmt.Sprintf(`{"name":"列%d","type":"number"}`, i)
	}
	rows := make([]string, 200)
	for r := range rows {
		cells := make([]string, 12)
		for i := range cells {
			cells[i] = fmt.Sprint((r*31 + i*17) % 997)
		}
		rows[r] = "[" + strings.Join(cells, ",") + "]"
	}
	data := `{"columns":[` + strings.Join(columns, ",") + `],"rows":[` + strings.Join(rows, ",") + `]}`
	p, tester := chartPage(t, func(s string) []hub.HistoryEntry {
		var entries []hub.HistoryEntry
		for turn := 0; turn < 60; turn++ {
			attempt := fmt.Sprintf("attempt-%d", turn)
			body := strings.Replace(data, `"列0"`, fmt.Sprintf(`"列0-%d"`, turn), 1)
			entries = append(entries,
				hub.HistoryEntry{Sequence: uint64(2*turn + 1), SessionID: s, TurnID: attempt, AttemptID: attempt, Input: "表"},
				hub.HistoryEntry{Sequence: uint64(2*turn + 2), SessionID: s, AttemptID: attempt, Event: engine.Event{Kind: engine.Message, ID: "reply", Text: "```table\n" + body + "\n```\n"}})
		}
		return entries
	}, 1240, 1900)
	list, ok := tester.Find("Message history")
	if !ok {
		t.Fatal("message list missing")
	}
	visible := func() int {
		n := 0
		for turn := 0; turn < 60; turn++ {
			if _, ok := tester.Find(fmt.Sprintf("Table grid attempt-%d/reply#1", turn)); ok {
				n++
			}
		}
		return n
	}
	if n := visible(); n < 2 {
		t.Fatal("bench screen does not hold several tables", n)
	}
	var frames []time.Duration
	for _, delta := range []float32{-120, 120, -120} {
		for range 150 {
			start := time.Now()
			tester.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, delta)
			tester.Frame()
			frames = append(frames, time.Since(start))
		}
	}
	sort.Slice(frames, func(i, j int) bool { return frames[i] < frames[j] })
	p95 := frames[len(frames)*95/100]
	t.Logf("12-column 200-row tables (20-row pages) headless scroll: p50=%s p95=%s max=%s n=%d parses=%d", frames[len(frames)/2], p95, frames[len(frames)-1], len(frames), p.tables.parses)
	if p95 > 8*time.Millisecond {
		t.Fatal("table scroll frame CPU p95 exceeds 8 ms", p95)
	}
}
