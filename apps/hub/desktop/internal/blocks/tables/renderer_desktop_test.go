//go:build desktop

package tables

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func tableRows(n int) string {
	rows := make([]string, n)
	for i := range rows {
		rows[i] = fmt.Sprintf(`["行%03d",%d]`, i, i)
	}
	return `{"columns":["名称",{"name":"序号","type":"number"}],"rows":[` + strings.Join(rows, ",") + `]}`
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

func TestTableCacheBounds(t *testing.T) {
	p := New()
	for i := range 3 * tableCacheEntries {
		p.entry(tableEntryKey{tableFromCode, fmt.Sprint(i)}, func() *tableEntry {
			value, err := product.ParseTable(tableRows(200))
			return &tableEntry{table: value, err: err}
		})
	}
	if len(p.entries) > tableCacheEntries || p.cached > tableCacheBytes {
		t.Fatal("table cache is unbounded", len(p.entries), p.cached)
	}
	for i := range 2 * tableViewEntries {
		p.view(tableViewKey{"s", fmt.Sprint(i), tableFromCode, 1})
	}
	if len(p.views) > tableViewEntries || len(p.viewOrder) > tableViewEntries {
		t.Fatal("table view state is unbounded", len(p.views))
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

func TestSortAndPageAreScopedToOneBlock(t *testing.T) {
	r := New()
	key := tableViewKey{"session", "row", tableFromCode, 2}
	first := r.view(key)
	first.page, first.sort, first.descending = 5, 2, true
	for _, other := range []tableViewKey{{"other", "row", tableFromCode, 2}, {"session", "other", tableFromCode, 2}, {"session", "row", tableFromMarkdown, 2}, {"session", "row", tableFromCode, 3}} {
		if v := r.view(other); v.page != 0 || v.sort != -1 || v.descending {
			t.Fatal("leaked view state", v)
		}
	}
	if v := r.view(key); v.page != 5 || v.sort != 2 || !v.descending {
		t.Fatal("lost view state", v)
	}
}
