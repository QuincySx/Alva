// INPUT: ParseTable, TableFromCells, TableOrder, TableNumber, TableMarkdown, TableCSV and TableInstructions with literal table texts
// OUTPUT: Valid payloads, every structural rejection, display-limit truncation, Markdown-cell intake and type inference, stable numeric-aware order and both copy formats
// POS: [L7 Hub product tests] The table format, its limits and its model-facing description stay one checked contract
package product

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestParseTableAcceptsTheDocumentedShapes(t *testing.T) {
	table, err := ParseTable("\n" + `{"title":"季度营收","caption":"单位：万元","columns":["地区",{"name":"营收","type":"number"},{"name":"截止","type":"date","align":"center"},{"name":"备注","type":"text","align":"right"}],"rows":[["华东",1200.50,"2026-03-31","第一\r\n第二"],["华北",null,"2026-03-30T09:30",42],[null,-3e2,null,""]]}` + "\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []TableColumn{{"地区", TableTypeText, TableAlignAuto}, {"营收", TableTypeNumber, TableAlignAuto}, {"截止", TableTypeDate, TableAlignCenter}, {"备注", TableTypeText, TableAlignRight}}
	if table.Title != "季度营收" || table.Caption != "单位：万元" || !reflect.DeepEqual(table.Columns, want) {
		t.Fatal("columns or labels", table)
	}
	// Number cells keep their literal text; null is an empty cell; line breaks are normalized.
	rows := [][]string{{"华东", "1200.50", "2026-03-31", "第一\n第二"}, {"华北", "", "2026-03-30T09:30", "42"}, {"", "-3e2", "", ""}}
	if !reflect.DeepEqual(table.Rows, rows) || table.Truncated() || table.TotalRows != 3 || table.TotalColumns != 4 {
		t.Fatal("rows", table.Rows, table.TotalRows, table.TotalColumns)
	}
	if table.Columns[1].EffectiveAlign() != TableAlignRight || table.Columns[0].EffectiveAlign() != TableAlignLeft || table.Columns[3].EffectiveAlign() != TableAlignRight {
		t.Fatal("effective alignment")
	}
	empty, err := ParseTable(`{"columns":["only"],"rows":[]}`)
	if err != nil || len(empty.Rows) != 0 || len(empty.Columns) != 1 {
		t.Fatal("a table without data rows is valid", empty, err)
	}
}

func TestParseTableRejectsMalformedPayloads(t *testing.T) {
	long := strings.Repeat("a", 81)
	for name, tc := range map[string]struct{ source, reason string }{
		"empty":            {"  \n", "表格数据为空"},
		"not json":         {"| a | b |", "不是有效的 JSON"},
		"incomplete":       {`{"columns":["a"],"rows":[[1]`, "JSON 不完整"},
		"trailing":         {`{"columns":["a"],"rows":[]} {}`, "多余内容"},
		"array top":        {`[["a"]]`, "表格数据应为对象"},
		"unknown field":    {`{"columns":["a"],"rows":[],"style":"x"}`, "不支持的字段 style"},
		"duplicate field":  {`{"columns":["a"],"columns":["b"],"rows":[]}`, "字段 columns 重复"},
		"missing columns":  {`{"rows":[]}`, "缺少 columns"},
		"empty columns":    {`{"columns":[],"rows":[]}`, "columns 不能为空"},
		"missing rows":     {`{"columns":["a"]}`, "缺少 rows"},
		"column number":    {`{"columns":[1],"rows":[]}`, "第 1 列应为名称或对象"},
		"column no name":   {`{"columns":[{"type":"number"}],"rows":[]}`, "第 1 列缺少 name"},
		"column blank":     {`{"columns":["  "],"rows":[]}`, "name 不能为空"},
		"column field":     {`{"columns":[{"name":"a","width":3}],"rows":[]}`, "不支持的字段 width"},
		"column dup field": {`{"columns":[{"name":"a","name":"b"}],"rows":[]}`, "字段 name 重复"},
		"bad type":         {`{"columns":[{"name":"a","type":"money"}],"rows":[]}`, "type 应为 text、number 或 date"},
		"bad align":        {`{"columns":[{"name":"a","align":"justify"}],"rows":[]}`, "align 应为 left、center 或 right"},
		"row object":       {`{"columns":["a"],"rows":[{"a":1}]}`, "第 1 行应为数组"},
		"cell bool":        {`{"columns":["a"],"rows":[[true]]}`, "第 1 行第 1 个单元格应为文字、数字或 null"},
		"cell array":       {`{"columns":["a"],"rows":[[[1]]]}`, "应为文字、数字或 null"},
		"short row":        {`{"columns":["a","b"],"rows":[["x"]]}`, "第 1 行有 1 个单元格，columns 有 2 列"},
		"long row":         {`{"columns":["a"],"rows":[["x","y"]]}`, "第 1 行有 2 个单元格"},
		"number as text":   {`{"columns":[{"name":"n","type":"number"}],"rows":[["12%"]]}`, "第 1 行「n」应为数字或 null"},
		"bad date":         {`{"columns":[{"name":"d","type":"date"}],"rows":[["03/31/2026"]]}`, "应为 ISO 日期"},
		"date as number":   {`{"columns":[{"name":"d","type":"date"}],"rows":[[2026]]}`, "应为 ISO 日期"},
		"infinite":         {`{"columns":["a"],"rows":[[1e400]]}`, "不是有限数"},
		"control char":     {`{"columns":["a"],"rows":[["a\u0007b"]]}`, "不能包含控制字符"},
		"bidi cell":        {`{"columns":["a"],"rows":[["a\u202eb"]]}`, "双向文字控制字符"},
		"title too long":   {`{"title":"` + long + `","columns":["a"],"rows":[]}`, "title 超过 80 字节"},
		"caption too long": {`{"caption":"` + strings.Repeat("c", 201) + `","columns":["a"],"rows":[]}`, "caption 超过 200 字节"},
		"name too long":    {`{"columns":["` + long + `"],"rows":[]}`, "第 1 列的 name 超过 80 字节"},
		"name newline":     {`{"columns":["a\nb"],"rows":[]}`, "不能包含换行"},
		"over 64 KiB":      {`{"columns":["a"],"rows":[["` + strings.Repeat("x", TableMaxBytes) + `"]]}`, "超过 64 KiB"},
		"invalid utf8":     {"{\"columns\":[\"\xff\"],\"rows\":[]}", "UTF-8"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseTable(tc.source)
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("want %q, got %v", tc.reason, err)
			}
		})
	}
	// A fault past the display limit still rejects: limits never hide invalid data.
	rows := make([]string, TableMaxRows+5)
	for i := range rows {
		rows[i] = `["x"]`
	}
	rows[TableMaxRows+3] = `["x","y"]`
	if _, err := ParseTable(`{"columns":["a"],"rows":[` + strings.Join(rows, ",") + `]}`); err == nil || !strings.Contains(err.Error(), "第 204 行") {
		t.Fatal("ragged row past the row limit accepted", err)
	}
}

func TestParseTableTruncatesPastTheDisplayLimits(t *testing.T) {
	rows := make([]string, 250)
	for i := range rows {
		rows[i] = fmt.Sprintf(`["r%d",%d]`, i, i)
	}
	table, err := ParseTable(`{"columns":["名称",{"name":"值","type":"number"}],"rows":[` + strings.Join(rows, ",") + `]}`)
	if err != nil || len(table.Rows) != TableMaxRows || table.TotalRows != 250 || !table.Truncated() || table.Rows[199][0] != "r199" {
		t.Fatal("rows past 200 must be cut and counted", len(table.Rows), table.TotalRows, err)
	}
	columns, cells := make([]string, 25), make([]string, 25)
	for i := range columns {
		columns[i], cells[i] = fmt.Sprintf(`"c%d"`, i), fmt.Sprintf(`"v%d"`, i)
	}
	wide, err := ParseTable(`{"columns":[` + strings.Join(columns, ",") + `],"rows":[[` + strings.Join(cells, ",") + `]]}`)
	if err != nil || len(wide.Columns) != TableMaxColumns || wide.TotalColumns != 25 || len(wide.Rows[0]) != TableMaxColumns || wide.Rows[0][19] != "v19" {
		t.Fatal("columns past 20 must be cut and counted", len(wide.Columns), wide.TotalColumns, err)
	}
	// Cells are cut by characters, not bytes: 600 CJK characters keep 500.
	clipped, err := ParseTable(`{"columns":["说明","短"],"rows":[["` + strings.Repeat("表", 600) + `","ok"]]}`)
	if err != nil || clipped.ClippedCells != 1 || !clipped.Truncated() || clipped.Rows[0][0] != strings.Repeat("表", 500)+"…" || clipped.Rows[0][1] != "ok" {
		t.Fatal("long cell not cut at 500 characters", clipped.ClippedCells, len([]rune(clipped.Rows[0][0])), err)
	}
	exact, err := ParseTable(`{"columns":["a"],"rows":[["` + strings.Repeat("表", 500) + `"]]}`)
	if err != nil || exact.ClippedCells != 0 || exact.Truncated() {
		t.Fatal("a 500-character cell is within the limit", err)
	}
}

func TestTableInstructionsDescribeTheParsedFormat(t *testing.T) {
	if n := len(TableInstructions); n < 400 || n > 900 {
		t.Fatal("model-facing table description should stay compact", n)
	}
	start := strings.Index(TableInstructions, "```table\n")
	end := strings.Index(TableInstructions[start+9:], "\n```")
	if start < 0 || end < 0 {
		t.Fatal("prompt lost its table example")
	}
	example, err := ParseTable(TableInstructions[start+9 : start+9+end])
	if err != nil || len(example.Columns) != 3 || example.Columns[1].Type != TableTypeNumber || example.Columns[2].Type != TableTypeDate {
		t.Fatal("prompt example does not parse into the types it shows", example, err)
	}
	for _, word := range []string{"pipe tables", "columns", "rows", "text, number, date", "left, center, right", "null", "ISO", "title", "caption", "64 KiB", "80-byte", "200-byte", "200 rows", "20 columns", "500 characters", "No other fields"} {
		if !strings.Contains(TableInstructions, word) {
			t.Fatal("prompt omits part of the format", word)
		}
	}
	if !strings.HasPrefix(DataBlockInstructions, ChartInstructions) || !strings.Contains(DataBlockInstructions, "\n\n"+TableInstructions+"\n\n") || !strings.HasSuffix(DataBlockInstructions, HTMLInstructions) {
		t.Fatal("the combined description must carry the chart, table and HTML formats")
	}
}

func TestTableFromCellsPadsInfersAndLimits(t *testing.T) {
	table := TableFromCells(
		[]string{"项目", "金额", "占比", "日期", "混合", "空"},
		[]TableAlign{TableAlignAuto, TableAlignAuto, TableAlignCenter},
		[][]string{
			{"甲", "1,234.5", "12%", "2026-01-02", "3", ""},
			{"乙", "-$5", "7.5%"},                                  // ragged: padded
			{"丙", "42", "", "2026-02-01T08:00", "x", "", "extra"}, // ragged: cut
		})
	if len(table.Rows) != 3 || len(table.Rows[1]) != 6 || table.Rows[1][5] != "" || len(table.Rows[2]) != 6 || table.Rows[2][5] != "" {
		t.Fatal("ragged rows not padded or cut to the header", table.Rows)
	}
	types := []TableColumnType{TableTypeText, TableTypeNumber, TableTypeNumber, TableTypeDate, TableTypeText, TableTypeText}
	for j, want := range types {
		if table.Columns[j].Type != want {
			t.Fatal("inferred type", j, table.Columns[j].Type, want)
		}
	}
	if table.Columns[2].Align != TableAlignCenter || table.Columns[1].EffectiveAlign() != TableAlignRight || table.Columns[5].Align != TableAlignAuto {
		t.Fatal("alignment from the delimiter row or by type", table.Columns)
	}
	many := make([][]string, 230)
	for i := range many {
		many[i] = []string{fmt.Sprint(i)}
	}
	header := make([]string, 24)
	big := TableFromCells(header, nil, many)
	if len(big.Rows) != TableMaxRows || big.TotalRows != 230 || len(big.Columns) != TableMaxColumns || big.TotalColumns != 24 || !big.Truncated() {
		t.Fatal("markdown tables share the display limits", len(big.Rows), len(big.Columns))
	}
}

func TestTableNumberReadsWhatPeopleWrite(t *testing.T) {
	for text, want := range map[string]float64{"42": 42, "-1,234.5": -1234.5, "+7": 7, "\u22123": -3, "$12": 12, "-$5": -5, "$-5": -5, "¥1,000": 1000, "12%": 12, ".5": 0.5, "3e-4": 3e-4, " 8 ": 8, "1,234,567": 1234567} {
		if got, ok := TableNumber(text); !ok || got != want {
			t.Errorf("%q: got %v %v, want %v", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "abc", "12,34", "1234,567", "1,2345", "1.2.3", "1e", "--5", "12 %", "1.2k", "3万", "Inf", "NaN", "1e400", "$", "%"} {
		if got, ok := TableNumber(text); ok {
			t.Errorf("%q read as number %v", text, got)
		}
	}
}

func TestTableOrderIsStableNumericAwareAndKeepsEmptiesLast(t *testing.T) {
	table := TableFromCells([]string{"name", "n", "date"}, nil, [][]string{
		{"item 10", "10", "2026-03-01"},
		{"Item 2", "9", ""},
		{"item 2", "", "2025-12-31"},
		{"apple", "1,000", "2026-01-15T10:00"},
		{"", "9", "2026-01-15"},
	})
	check := func(column int, descending bool, want []int) {
		t.Helper()
		if got := TableOrder(table, column, descending); !reflect.DeepEqual(got, want) {
			t.Fatalf("column %d desc %v: got %v want %v", column, descending, got, want)
		}
	}
	// Numbers by value (1,000 > 10 > 9), equal 9s keep their order both ways, empty last.
	check(1, false, []int{1, 4, 0, 3, 2})
	check(1, true, []int{3, 0, 1, 4, 2})
	// Natural, case-insensitive text: "Item 2" and "item 2" tie and keep order; empty last.
	check(0, false, []int{3, 1, 2, 0, 4})
	check(0, true, []int{0, 1, 2, 3, 4})
	// Dates by instant.
	check(2, false, []int{2, 4, 3, 0, 1})
	check(2, true, []int{0, 3, 4, 2, 1})
	check(-1, false, []int{0, 1, 2, 3, 4})
	check(9, true, []int{0, 1, 2, 3, 4})
	if tableNaturalCompare("file9", "file10") >= 0 || tableNaturalCompare("a007", "a7") != 0 || tableNaturalCompare("B", "a") <= 0 {
		t.Fatal("natural compare")
	}
}

func TestTableMarkdownEscapesAlignsAndPadsByDisplayWidth(t *testing.T) {
	table := TableFromCells([]string{"名称", "值", "说明"}, []TableAlign{TableAlignLeft, TableAlignAuto, TableAlignCenter}, [][]string{
		{"a|b", "5", "第一行\n第二行"},
		{"中文名称", "10", ""},
	})
	got := TableMarkdown(table, []int{1, 0})
	want := "" +
		"| 名称     |  值 | 说明             |\n" +
		"| :------- | --: | :--------------: |\n" +
		"| 中文名称 |  10 |                  |\n" +
		"| a\\|b     |   5 | 第一行<br>第二行 |\n"
	if got != want {
		t.Fatalf("markdown copy\n%s\nwant\n%s", got, want)
	}
	// Every line's pipes sit at the same display columns, CJK counting two.
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if tableDisplayWidth(line) != tableDisplayWidth(strings.SplitN(got, "\n", 2)[0]) {
			t.Fatal("pipes misaligned by display width", line)
		}
	}
	// nil keeps the source order, which differs from the order asked for above.
	if TableMarkdown(table, nil) == got {
		t.Fatal("order was ignored")
	}
	if n := tableDisplayWidth("表a\u0301"); n != 3 {
		t.Fatal("display width", n)
	}
}

func TestTableCSVQuotesAndGuardsFormulas(t *testing.T) {
	table, err := ParseTable(`{"columns":["name",{"name":"amount","type":"number"},"note"],"rows":[["=HYPERLINK(1)",-5,"a, \"b\""],["@user",1.5,"line\nbreak"],["-12",2," padded "]]}`)
	if err != nil {
		t.Fatal(err)
	}
	got := TableCSV(table, []int{2, 0, 1})
	want := "name,amount,note\r\n" +
		"-12,2,\" padded \"\r\n" +
		"'=HYPERLINK(1),-5,\"a, \"\"b\"\"\"\r\n" +
		"'@user,1.5,\"line\nbreak\"\r\n"
	if got != want {
		t.Fatalf("csv copy\n%q\nwant\n%q", got, want)
	}
}
