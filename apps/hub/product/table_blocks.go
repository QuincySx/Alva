// INPUT: encoding/json tokens, sort, strconv, strings, time, unicode and unicode/utf8
// OUTPUT: Table/TableColumn/TableColumnType/TableAlign, ParseTable, TableFromCells, TableOrder, TableNumber, TableMarkdown, TableCSV and TableInstructions
// POS: [L7 Hub product] The one table data-block model: strict JSON parser, Markdown-cell intake, display limits, stable numeric-aware order and copy formats
package product

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// TableInstructions is the only description of the table data block given to
// models. It sits beside ParseTable so the format and its prompt change together.
const TableInstructions = "Tables: small tables may stay Markdown pipe tables; for many rows, numbers or dates, put one JSON object in a fenced code block tagged table. Example:\n" +
	"```table\n" +
	`{"title":"Q1 revenue","columns":["Region",{"name":"Revenue (k)","type":"number"},{"name":"Closed","type":"date"}],"rows":[["East",1200.5,"2026-03-31"],["West",null,"2026-03-30"]]}` + "\n" +
	"```\n" +
	"columns: names, or objects with name and optional type (text, number, date) and align (left, center, right). Each row has one cell per column: string, number or null (empty). " +
	"number cells are JSON numbers (units go in the name); date cells are ISO dates like 2026-03-31 or 2026-03-31T09:30. Optional: title, caption. " +
	"Limits: 64 KiB, 80-byte title and names, 200-byte caption; only 200 rows, 20 columns and 500 characters per cell are shown. No other fields."

// TableColumnType is how a column's cells read, sort and align.
type TableColumnType string

const (
	TableTypeText   TableColumnType = "text"
	TableTypeNumber TableColumnType = "number"
	TableTypeDate   TableColumnType = "date"
)

// TableAlign is a column's alignment; TableAlignAuto aligns numbers right and
// everything else left.
type TableAlign string

const (
	TableAlignAuto   TableAlign = ""
	TableAlignLeft   TableAlign = "left"
	TableAlignCenter TableAlign = "center"
	TableAlignRight  TableAlign = "right"
)

// Format and display limits. A payload over TableMaxBytes or with any
// structural fault is rejected and shown as its original text; rows, columns
// and cell text past the display limits are cut and counted, never hidden
// silently: the original text stays one click away.
const (
	TableMaxBytes        = 64 << 10
	TableMaxRows         = 200
	TableMaxColumns      = 20
	TableMaxCellRunes    = 500
	TableMaxNameBytes    = 80 // title and column names
	TableMaxCaptionBytes = 200
)

// TableColumn is one validated column. Type is never empty.
type TableColumn struct {
	Name  string
	Type  TableColumnType
	Align TableAlign
}

// EffectiveAlign resolves TableAlignAuto by the column's type.
func (c TableColumn) EffectiveAlign() TableAlign {
	if c.Align != TableAlignAuto {
		return c.Align
	}
	if c.Type == TableTypeNumber {
		return TableAlignRight
	}
	return TableAlignLeft
}

// Table is validated table data: short labels and cell text only, nothing
// that could be executed or loaded. Every row has exactly len(Columns) cells;
// "" is an empty cell. Number cells keep the literal text they were given.
type Table struct {
	Title   string
	Caption string
	Columns []TableColumn
	Rows    [][]string
	// TotalRows and TotalColumns count what the source had before the display
	// limits; ClippedCells counts kept cells cut to TableMaxCellRunes.
	TotalRows, TotalColumns int
	ClippedCells            int
}

// Truncated reports whether the display limits cut anything.
func (t Table) Truncated() bool {
	return t.TotalRows > len(t.Rows) || t.TotalColumns > len(t.Columns) || t.ClippedCells > 0
}

// ParseTable is pure: it reads the text of one table code block and returns the
// table or a short, user-readable reason. Unknown and duplicate fields, wrong
// cell types and ragged rows are rejected so that nothing is silently redrawn
// as something else.
func ParseTable(source string) (Table, error) {
	if len(source) > TableMaxBytes {
		return Table{}, errors.New("表格数据超过 64 KiB")
	}
	if !utf8.ValidString(source) {
		return Table{}, errors.New("表格数据不是有效的 UTF-8 文本")
	}
	text := strings.TrimSpace(source)
	if text == "" {
		return Table{}, errors.New("表格数据为空")
	}
	p := tableParser{chartParser{d: json.NewDecoder(strings.NewReader(text))}}
	p.d.UseNumber()
	raw, err := p.object()
	if err != nil {
		return Table{}, err
	}
	if _, err := p.d.Token(); err != io.EOF {
		return Table{}, errors.New("JSON 对象之后还有多余内容")
	}
	return raw.validate()
}

type tableCell struct {
	text         string
	number, null bool
}

type rawTable struct {
	title, caption      string
	hasColumns, hasRows bool
	columns             []TableColumn
	rows                [][]tableCell
}

// tableParser reuses the chart parser's token helpers and messages.
type tableParser struct{ chartParser }

func (p tableParser) object() (rawTable, error) {
	var raw rawTable
	if err := p.delim('{', "表格数据"); err != nil {
		return raw, err
	}
	seen := map[string]bool{}
	for p.d.More() {
		key, err := p.key(seen)
		if err != nil {
			return raw, err
		}
		switch key {
		case "title":
			raw.title, err = p.str("title")
		case "caption":
			raw.caption, err = p.str("caption")
		case "columns":
			raw.hasColumns = true
			raw.columns, err = p.columns()
		case "rows":
			raw.hasRows = true
			raw.rows, err = p.rows()
		default:
			err = fmt.Errorf("不支持的字段 %s", key)
		}
		if err != nil {
			return raw, err
		}
	}
	if _, err := p.token(); err != nil {
		return raw, err
	}
	return raw, nil
}

func (p tableParser) columns() ([]TableColumn, error) {
	if err := p.delim('[', "columns "); err != nil {
		return nil, err
	}
	var columns []TableColumn
	for p.d.More() {
		index := len(columns) + 1
		token, err := p.token()
		if err != nil {
			return nil, err
		}
		var column TableColumn
		switch value := token.(type) {
		case string:
			column.Name = value
		case json.Delim:
			if value != '{' {
				return nil, fmt.Errorf("第 %d 列应为名称或对象", index)
			}
			hasName := false
			seen := map[string]bool{}
			for p.d.More() {
				key, err := p.key(seen)
				if err != nil {
					return nil, fmt.Errorf("第 %d 列：%w", index, err)
				}
				var text string
				switch key {
				case "name":
					hasName = true
					column.Name, err = p.str(fmt.Sprintf("第 %d 列的 name", index))
				case "type":
					if text, err = p.str(fmt.Sprintf("第 %d 列的 type", index)); err == nil {
						switch TableColumnType(text) {
						case TableTypeText, TableTypeNumber, TableTypeDate:
							column.Type = TableColumnType(text)
						default:
							err = fmt.Errorf("第 %d 列的 type 应为 text、number 或 date", index)
						}
					}
				case "align":
					if text, err = p.str(fmt.Sprintf("第 %d 列的 align", index)); err == nil {
						switch TableAlign(text) {
						case TableAlignLeft, TableAlignCenter, TableAlignRight:
							column.Align = TableAlign(text)
						default:
							err = fmt.Errorf("第 %d 列的 align 应为 left、center 或 right", index)
						}
					}
				default:
					err = fmt.Errorf("第 %d 列有不支持的字段 %s", index, key)
				}
				if err != nil {
					return nil, err
				}
			}
			if _, err := p.token(); err != nil {
				return nil, err
			}
			if !hasName {
				return nil, fmt.Errorf("第 %d 列缺少 name", index)
			}
		default:
			return nil, fmt.Errorf("第 %d 列应为名称或对象", index)
		}
		if column.Type == "" {
			column.Type = TableTypeText
		}
		columns = append(columns, column)
	}
	_, err := p.token()
	return columns, err
}

func (p tableParser) rows() ([][]tableCell, error) {
	if err := p.delim('[', "rows "); err != nil {
		return nil, err
	}
	var rows [][]tableCell
	for p.d.More() {
		index := len(rows) + 1
		if err := p.delim('[', fmt.Sprintf("第 %d 行", index)); err != nil {
			return nil, err
		}
		var row []tableCell
		for p.d.More() {
			token, err := p.token()
			if err != nil {
				return nil, err
			}
			switch value := token.(type) {
			case nil:
				row = append(row, tableCell{null: true})
			case string:
				row = append(row, tableCell{text: value})
			case json.Number:
				if _, err := chartNumber(value, fmt.Sprintf("第 %d 行第 %d 个单元格", index, len(row)+1)); err != nil {
					return nil, err
				}
				row = append(row, tableCell{text: string(value), number: true})
			default:
				return nil, fmt.Errorf("第 %d 行第 %d 个单元格应为文字、数字或 null", index, len(row)+1)
			}
		}
		if _, err := p.token(); err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	_, err := p.token()
	return rows, err
}

// tableText checks free text: no NUL or other control characters except tab
// and line breaks, and no bidirectional controls that could display a cell
// as different text. Line breaks are normalized to \n.
func tableText(text, what string) (string, error) {
	for _, r := range text {
		if r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%s不能包含控制字符", what)
		}
	}
	if strings.ContainsAny(text, "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069") {
		return "", fmt.Errorf("%s不能包含双向文字控制字符", what)
	}
	if strings.ContainsRune(text, '\r') {
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	}
	return text, nil
}

// tableLabel checks a one-line label: the title, the caption or a column name.
func tableLabel(text, what string, limit int) error {
	if len(text) > limit {
		return fmt.Errorf("%s超过 %d 字节", what, limit)
	}
	if strings.ContainsAny(text, "\x00\r\n") {
		return fmt.Errorf("%s不能包含换行或空字符", what)
	}
	if strings.ContainsAny(text, "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069") {
		return fmt.Errorf("%s不能包含双向文字控制字符", what)
	}
	return nil
}

// tableClip cuts a cell to TableMaxCellRunes characters plus an ellipsis.
func tableClip(text string) (string, bool) {
	if utf8.RuneCountInString(text) <= TableMaxCellRunes {
		return text, false
	}
	end, n := 0, 0
	for i := range text {
		if n == TableMaxCellRunes {
			end = i
			break
		}
		n++
	}
	return text[:end] + "…", true
}

func (raw rawTable) validate() (Table, error) {
	if !raw.hasColumns {
		return Table{}, errors.New("缺少 columns")
	}
	if len(raw.columns) == 0 {
		return Table{}, errors.New("columns 不能为空")
	}
	if !raw.hasRows {
		return Table{}, errors.New("缺少 rows")
	}
	if err := tableLabel(raw.title, "title ", TableMaxNameBytes); err != nil {
		return Table{}, err
	}
	if err := tableLabel(raw.caption, "caption ", TableMaxCaptionBytes); err != nil {
		return Table{}, err
	}
	for i, column := range raw.columns {
		if strings.TrimSpace(column.Name) == "" {
			return Table{}, fmt.Errorf("第 %d 列的 name 不能为空", i+1)
		}
		if err := tableLabel(column.Name, fmt.Sprintf("第 %d 列的 name ", i+1), TableMaxNameBytes); err != nil {
			return Table{}, err
		}
	}
	table := Table{Title: raw.title, Caption: raw.caption, TotalRows: len(raw.rows), TotalColumns: len(raw.columns)}
	table.Columns = append([]TableColumn(nil), raw.columns[:min(len(raw.columns), TableMaxColumns)]...)
	for i, row := range raw.rows {
		if len(row) != len(raw.columns) {
			return Table{}, fmt.Errorf("第 %d 行有 %d 个单元格，columns 有 %d 列", i+1, len(row), len(raw.columns))
		}
		keep := i < TableMaxRows
		var cells []string
		if keep {
			cells = make([]string, len(table.Columns))
		}
		for j, cell := range row {
			column := raw.columns[j]
			where := fmt.Sprintf("第 %d 行「%s」", i+1, column.Name)
			text := cell.text
			switch {
			case cell.null:
				text = ""
			case column.Type == TableTypeNumber && !cell.number:
				return Table{}, fmt.Errorf("%s应为数字或 null", where)
			case column.Type == TableTypeDate && cell.number:
				return Table{}, fmt.Errorf("%s应为 ISO 日期（如 2026-03-31）或 null", where)
			case column.Type == TableTypeDate:
				if _, ok := tableDate(text); !ok {
					return Table{}, fmt.Errorf("%s应为 ISO 日期（如 2026-03-31）或 null", where)
				}
			case !cell.number:
				var err error
				if text, err = tableText(text, where); err != nil {
					return Table{}, err
				}
			}
			if keep && j < len(cells) {
				var clipped bool
				if cells[j], clipped = tableClip(text); clipped {
					table.ClippedCells++
				}
			}
		}
		if keep {
			table.Rows = append(table.Rows, cells)
		}
	}
	return table, nil
}

// TableFromCells builds a Table from cells already split as text, as a
// Markdown pipe table's: ragged rows are padded or cut to the header, the
// display limits cut and count, and a column whose non-empty cells all read as
// numbers (or else all as ISO dates) takes that type. aligns may be shorter
// than header; missing entries are TableAlignAuto.
func TableFromCells(header []string, aligns []TableAlign, rows [][]string) Table {
	table := Table{TotalRows: len(rows), TotalColumns: len(header)}
	columns := min(len(header), TableMaxColumns)
	for j := range columns {
		name, clipped := tableClip(header[j])
		if clipped {
			table.ClippedCells++
		}
		column := TableColumn{Name: name, Type: TableTypeText}
		if j < len(aligns) {
			column.Align = aligns[j]
		}
		table.Columns = append(table.Columns, column)
	}
	for _, row := range rows[:min(len(rows), TableMaxRows)] {
		cells := make([]string, columns)
		for j := range cells {
			if j < len(row) {
				var clipped bool
				if cells[j], clipped = tableClip(row[j]); clipped {
					table.ClippedCells++
				}
			}
		}
		table.Rows = append(table.Rows, cells)
	}
	for j := range table.Columns {
		numbers, dates, filled := true, true, false
		for _, row := range table.Rows {
			cell := strings.TrimSpace(row[j])
			if cell == "" {
				continue
			}
			filled = true
			if numbers {
				_, numbers = TableNumber(cell)
			}
			if dates {
				_, dates = tableDate(cell)
			}
			if !numbers && !dates {
				break
			}
		}
		switch {
		case filled && numbers:
			table.Columns[j].Type = TableTypeNumber
		case filled && dates:
			table.Columns[j].Type = TableTypeDate
		}
	}
	return table
}

// TableNumber reads a cell as a number the way people write them in tables:
// an optional sign, an optional currency mark, digits with optional thousands
// separators, a fraction, an exponent and a trailing percent sign
// ("-1,234.5", "$12", "12%", "3e-4"). Anything else is not a number.
func TableNumber(text string) (float64, bool) {
	s := strings.TrimSpace(text)
	negative := false
	sign := func() {
		switch {
		case strings.HasPrefix(s, "-"), strings.HasPrefix(s, "+"):
			negative = negative || s[0] == '-'
			s = s[1:]
		case strings.HasPrefix(s, "\u2212"):
			negative, s = true, s[len("\u2212"):]
		}
	}
	sign()
	for _, mark := range []string{"$", "¥", "￥", "€", "£"} {
		if strings.HasPrefix(s, mark) {
			s = s[len(mark):]
			if !negative {
				sign()
			}
			break
		}
	}
	s = strings.TrimSuffix(s, "%")
	if s == "" || strings.ContainsAny(s, " \t") {
		return 0, false
	}
	// Digits with optional thousands separators: groups of exactly three
	// after the first, only in the integer part.
	var b strings.Builder
	i, digits, group := 0, 0, -1
	for ; i < len(s); i++ {
		ch := s[i]
		if ch >= '0' && ch <= '9' {
			b.WriteByte(ch)
			digits++
			if group >= 0 {
				group++
			}
			continue
		}
		if ch == ',' && digits > 0 && (group < 0 && digits <= 3 || group == 3) {
			group = 0
			continue
		}
		break
	}
	if group >= 0 && group != 3 {
		return 0, false
	}
	if i < len(s) && s[i] == '.' {
		b.WriteByte('.')
		for i++; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			b.WriteByte(s[i])
			digits++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		b.WriteByte('e')
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			b.WriteByte(s[i])
			i++
		}
		start := i
		for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			b.WriteByte(s[i])
		}
		if i == start {
			return 0, false
		}
	}
	if i != len(s) {
		return 0, false
	}
	value, err := strconv.ParseFloat(b.String(), 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
		return 0, false
	}
	if negative {
		value = -value
	}
	return value, true
}

var tableDateLayouts = []string{
	"2006-01-02", "2006-01", "2006",
	"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04", "2006-01-02 15:04:05",
	"2006-01-02T15:04Z07:00", time.RFC3339, time.RFC3339Nano,
}

// tableDate reads an ISO 8601 date, with an optional time and zone; a date
// without a zone is read as UTC so that cells compare consistently.
func tableDate(text string) (time.Time, bool) {
	s := strings.TrimSpace(text)
	if len(s) < 4 || s[0] < '0' || s[0] > '9' {
		return time.Time{}, false
	}
	for _, layout := range tableDateLayouts {
		if value, err := time.Parse(layout, s); err == nil {
			return value, true
		}
	}
	return time.Time{}, false
}

// TableOrder returns the row indices of t sorted by one column: stable (equal
// cells keep their order in either direction), numbers and dates by value,
// text in natural order (digit runs by value, letters ignoring case). Empty
// cells and cells that do not read as the column's type go last in both
// directions. A column out of range returns the original order.
func TableOrder(t Table, column int, descending bool) []int {
	order := make([]int, len(t.Rows))
	for i := range order {
		order[i] = i
	}
	if column < 0 || column >= len(t.Columns) {
		return order
	}
	type key struct {
		ok     bool
		number float64
		date   time.Time
		text   string
	}
	kind := t.Columns[column].Type
	keys := make([]key, len(t.Rows))
	for i, row := range t.Rows {
		cell := strings.TrimSpace(row[column])
		k := key{text: cell, ok: cell != ""}
		switch {
		case !k.ok:
		case kind == TableTypeNumber:
			k.number, k.ok = TableNumber(cell)
		case kind == TableTypeDate:
			k.date, k.ok = tableDate(cell)
		}
		keys[i] = k
	}
	compare := func(a, b key) int {
		switch kind {
		case TableTypeNumber:
			switch {
			case a.number < b.number:
				return -1
			case a.number > b.number:
				return 1
			}
			return 0
		case TableTypeDate:
			return a.date.Compare(b.date)
		}
		return tableNaturalCompare(a.text, b.text)
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := keys[order[i]], keys[order[j]]
		if a.ok != b.ok {
			return a.ok
		}
		if !a.ok {
			return false
		}
		if descending {
			return compare(a, b) > 0
		}
		return compare(a, b) < 0
	})
	return order
}

// tableNaturalCompare orders "item 2" before "item 10": runs of ASCII digits
// compare by value, other characters by their lower case.
func tableNaturalCompare(a, b string) int {
	for a != "" && b != "" {
		if isASCIIDigit(a[0]) && isASCIIDigit(b[0]) {
			i, j := digitRun(a), digitRun(b)
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return compareInt(len(x), len(y))
			}
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
			a, b = a[i:], b[j:]
			continue
		}
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if la, lb := unicode.ToLower(ra), unicode.ToLower(rb); la != lb {
			return compareInt(int(la), int(lb))
		}
		a, b = a[na:], b[nb:]
	}
	return compareInt(len(a), len(b))
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

func digitRun(s string) int {
	i := 0
	for i < len(s) && isASCIIDigit(s[i]) {
		i++
	}
	return i
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// tableRows lists rows in order, or all rows in their own order when order is nil.
func tableRows(t Table, order []int) [][]string {
	if order == nil {
		return t.Rows
	}
	rows := make([][]string, 0, len(order))
	for _, i := range order {
		if i >= 0 && i < len(t.Rows) {
			rows = append(rows, t.Rows[i])
		}
	}
	return rows
}

// tableDisplayWidth counts terminal columns: East Asian wide and fullwidth
// characters take two, combining marks and zero-width joiners none.
func tableDisplayWidth(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case r == '\u200d' || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r):
		case tableWide(r):
			n += 2
		default:
			n++
		}
	}
	return n
}

func tableWide(r rune) bool {
	switch {
	case r < 0x1100:
		return false
	case r <= 0x115f, // Hangul Jamo
		r >= 0x2e80 && r <= 0x303e, // CJK radicals, punctuation
		r >= 0x3041 && r <= 0x33ff, // kana, CJK compatibility
		r >= 0x3400 && r <= 0x4dbf, r >= 0x4e00 && r <= 0x9fff,
		r >= 0xa960 && r <= 0xa97f, r >= 0xac00 && r <= 0xd7a3, // Hangul
		r >= 0xf900 && r <= 0xfaff, r >= 0xfe30 && r <= 0xfe4f,
		r >= 0xff00 && r <= 0xff60, r >= 0xffe0 && r <= 0xffe6, // fullwidth forms
		r >= 0x1f300 && r <= 0x1f64f, r >= 0x1f900 && r <= 0x1f9ff, // emoji
		r >= 0x20000 && r <= 0x3fffd:
		return true
	}
	return false
}

// tableMarkdownPad caps the padding of a column: a long cell does not widen
// every other row of the copy.
const tableMarkdownPad = 40

// TableMarkdown writes the table as a GitHub pipe table in the given row
// order (nil: original order): pipes escaped, line breaks as <br>, columns
// padded by display width (CJK counts two) up to 40 columns, and alignment
// markers that keep the effective alignment.
func TableMarkdown(t Table, order []int) string {
	rows := tableRows(t, order)
	cell := func(s string) string {
		s = strings.ReplaceAll(strings.TrimSpace(s), "|", `\|`)
		return strings.ReplaceAll(s, "\n", "<br>")
	}
	widths := make([]int, len(t.Columns))
	for j, column := range t.Columns {
		widths[j] = max(3, tableDisplayWidth(cell(column.Name)))
		for _, row := range rows {
			widths[j] = max(widths[j], tableDisplayWidth(cell(row[j])))
		}
		widths[j] = min(widths[j], tableMarkdownPad)
	}
	var b strings.Builder
	line := func(cells []string, align func(j int) TableAlign) {
		b.WriteByte('|')
		for j, text := range cells {
			pad := max(0, widths[j]-tableDisplayWidth(text))
			b.WriteByte(' ')
			if align(j) == TableAlignRight {
				b.WriteString(strings.Repeat(" ", pad))
				b.WriteString(text)
			} else {
				b.WriteString(text)
				b.WriteString(strings.Repeat(" ", pad))
			}
			b.WriteString(" |")
		}
		b.WriteByte('\n')
	}
	align := func(j int) TableAlign { return t.Columns[j].EffectiveAlign() }
	header := make([]string, len(t.Columns))
	for j, column := range t.Columns {
		header[j] = cell(column.Name)
	}
	line(header, align)
	b.WriteByte('|')
	for j, column := range t.Columns {
		dashes := strings.Repeat("-", widths[j])
		switch {
		case column.Align == TableAlignLeft:
			dashes = ":" + dashes[1:]
		case column.EffectiveAlign() == TableAlignCenter:
			dashes = ":" + dashes[2:] + ":"
		case column.EffectiveAlign() == TableAlignRight:
			dashes = dashes[1:] + ":"
		}
		b.WriteString(" " + dashes + " |")
	}
	b.WriteByte('\n')
	for _, row := range rows {
		cells := make([]string, len(row))
		for j, text := range row {
			cells[j] = cell(text)
		}
		line(cells, align)
	}
	return b.String()
}

// TableCSV writes the table as RFC 4180 CSV in the given row order (nil:
// original order) with CRLF line ends. A text cell that a spreadsheet would
// read as a formula (starting with =, +, -, @, tab or CR and not a number) is
// prefixed with an apostrophe, the usual guard for data from elsewhere.
func TableCSV(t Table, order []int) string {
	var b strings.Builder
	field := func(s string, number bool) {
		if !number && s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
			if _, ok := TableNumber(s); !ok {
				s = "'" + s
			}
		}
		if strings.ContainsAny(s, ",\"\r\n") || strings.TrimSpace(s) != s {
			s = `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
		}
		b.WriteString(s)
	}
	for j, column := range t.Columns {
		if j > 0 {
			b.WriteByte(',')
		}
		field(column.Name, false)
	}
	b.WriteString("\r\n")
	for _, row := range tableRows(t, order) {
		for j, text := range row {
			if j > 0 {
				b.WriteByte(',')
			}
			field(text, t.Columns[j].Type == TableTypeNumber)
		}
		b.WriteString("\r\n")
	}
	return b.String()
}
