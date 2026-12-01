// INPUT: product.ParseTable/TableFromCells/TableOrder/TableMarkdown/TableCSV, the MyGo ui/markdown code-block and block hooks with its parsed pipe tables, and Alva Kit buttons, icon buttons, icons and tokens
// OUTPUT: transcriptTables: a bounded table cache, per-block view state (sort, page, data view, copy feedback) and the one native table renderer for "table" code blocks and Markdown pipe tables
// POS: [L7 Hub UI] Native drawing and interaction for message tables and project Markdown pipe tables.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	tableCacheEntries = 32
	tableCacheBytes   = 8 << 20
	tableViewEntries  = 256
	// A table shows its rows a page of 20 at a time. Only that page is built,
	// inside the transcript's own virtual list, so a visible table never
	// builds more than 20 rows × 20 columns however long it is or the session.
	tablePageRows       = 20
	tableMaxColumnWidth = 320
	tableMinColumnWidth = 40
	tableCellPadX       = theme.Space3
	tableCellPadY       = 6
	tableSortIconRoom   = theme.IconSmall + theme.Space1
	tablePendingHeight  = 96
	tableCopiedFor      = 1500 * time.Millisecond
	// tableCodeFont is the Markdown view's own code font, so code in cells and
	// the original text look as code does elsewhere in the reply.
	tableCodeFont = "monospace"
)

// tableSource tells the two inputs of the one table renderer apart.
type tableSource uint8

const (
	tableFromCode     tableSource = iota // a fenced code block tagged table (JSON)
	tableFromMarkdown                    // a Markdown pipe table
)

type tableEntryKey struct {
	source tableSource
	text   string
}

// tableViewKey names one table within one message of one session: a code
// block by its index, a pipe table by its source offset. Both are stable
// because message text only grows or is replaced.
type tableViewKey struct {
	session, row string
	source       tableSource
	block        int
}

// tableView survives virtual-list recycling: a table scrolled away and back
// keeps its sort, its page, its data view and copy feedback.
type tableView struct {
	raw        bool
	sort       int // column; -1 keeps the source order
	descending bool
	page       int
	copied     string
	copiedAt   time.Time
}

// tableRun is one styled piece of a Markdown cell. Plain cells keep none.
type tableRun struct {
	text, link                     string
	strong, emphasis, code, strike bool
}

func (r tableRun) sameStyle(o tableRun) bool {
	return r.link == o.link && r.strong == o.strong && r.emphasis == o.emphasis && r.code == o.code && r.strike == o.strike
}

type tableEntry struct {
	table product.Table
	err   error
	// Markdown inline styling of kept cells (nil where plain): the header,
	// then rows by index.
	header [][]tableRun
	cells  [][][]tableRun
	// Lazily computed and kept: column widths at one font size and the order
	// of one sort.
	widths    []float32
	widthSize float32
	order     []int
	orderSort int
	orderDesc bool
	used      uint64
	bytes     int
}

// transcriptTables belongs to one page and is used only on the UI thread.
type transcriptTables struct {
	entries   map[tableEntryKey]*tableEntry
	cached    int
	clock     uint64
	parses    int
	views     map[tableViewKey]*tableView
	viewOrder []tableViewKey
	// The document whose Markdown is being built; set only around that call.
	session, row, text string
	streaming          bool
}

func newTranscriptTables() *transcriptTables {
	return &transcriptTables{entries: make(map[tableEntryKey]*tableEntry), views: make(map[tableViewKey]*tableView)}
}

// scope binds the table hooks to one message for the duration of build, as
// transcriptCharts.scope does for charts.
func (t *transcriptTables) scope(session, row, text string, streaming bool, build func()) {
	if t == nil {
		build()
		return
	}
	restore := t.bindScope(MiddleDocumentScope{SessionID: session, RowID: row, Text: text, Streaming: streaming})
	defer restore()
	build()
}

func (t *transcriptTables) bindScope(scope MiddleDocumentScope) func() {
	session, row, text, streaming := scope.SessionID, scope.RowID, scope.Text, scope.Streaming
	previousSession, previousRow, previousText, previousStreaming := t.session, t.row, t.text, t.streaming
	t.session, t.row, t.text, t.streaming = session, row, text, streaming
	return func() {
		t.session, t.row, t.text, t.streaming = previousSession, previousRow, previousText, previousStreaming
	}
}

// entry builds a table once per source text and keeps it, bounded by count
// and estimated bytes, evicting the least recently drawn.
func (t *transcriptTables) entry(key tableEntryKey, build func() *tableEntry) *tableEntry {
	t.clock++
	if e, ok := t.entries[key]; ok {
		e.used = t.clock
		return e
	}
	t.parses++
	e := build()
	e.used, e.orderSort = t.clock, -1
	e.bytes = tableEntryBytes(key.text, e)
	for len(t.entries) > 0 && (len(t.entries) >= tableCacheEntries || t.cached+e.bytes > tableCacheBytes) {
		var oldest tableEntryKey
		stamp := uint64(math.MaxUint64)
		for k, cached := range t.entries {
			if cached.used < stamp {
				oldest, stamp = k, cached.used
			}
		}
		t.cached -= t.entries[oldest].bytes
		delete(t.entries, oldest)
	}
	t.entries[key] = e
	t.cached += e.bytes
	return e
}

// tableEntryBytes estimates what one entry keeps: the key text, the table's
// strings and slices, the Markdown runs, and the widths, order and sort keys
// it grows to once drawn and sorted.
func tableEntryBytes(text string, e *tableEntry) int {
	const header, entry = 24, 256
	n := len(text) + header + entry
	value := e.table
	n += len(value.Title) + len(value.Caption)
	for _, column := range value.Columns {
		n += 48 + len(column.Name)
	}
	for _, row := range value.Rows {
		n += header
		for _, cell := range row {
			n += 16 + len(cell)
		}
	}
	runs := func(runs []tableRun) int {
		m := header
		for _, run := range runs {
			m += 64 + len(run.text) + len(run.link)
		}
		return m
	}
	for _, cell := range e.header {
		n += runs(cell)
	}
	for _, row := range e.cells {
		n += header
		for _, cell := range row {
			n += runs(cell)
		}
	}
	// widths, the order, and TableOrder's per-row keys while sorting.
	n += len(value.Columns)*4 + len(value.Rows)*(8+64)
	return n
}

func (t *transcriptTables) view(key tableViewKey) *tableView {
	if v, ok := t.views[key]; ok {
		return v
	}
	if len(t.viewOrder) >= tableViewEntries {
		delete(t.views, t.viewOrder[0])
		t.viewOrder = t.viewOrder[1:]
	}
	v := &tableView{sort: -1}
	t.views[key] = v
	t.viewOrder = append(t.viewOrder, key)
	return v
}

// renderCode is the Markdown "table" code-block hook.
func (t *transcriptTables) renderCode(c *ui.Context, block *markdown.CodeBlockView) {
	label := fmt.Sprintf("%s#%d", t.row, block.Index)
	if block.Open {
		if t.streaming || !fencedBlockUnclosedAtEnd(block.Code(), t.text, "table") {
			tablePlaceholder(c, label)
			return
		}
		// A stopped, failed or truncated reply that ended inside the block.
		tableInvalid(c, block, label, "代码块未闭合")
		return
	}
	code := block.Code()
	e := t.entry(tableEntryKey{tableFromCode, code}, func() *tableEntry {
		value, err := product.ParseTable(code)
		return &tableEntry{table: value, err: err}
	})
	if e.err != nil {
		if t.streaming {
			// The reply may still be correcting itself; no error until it ends.
			tablePlaceholder(c, label)
			return
		}
		tableInvalid(c, block, label, e.err.Error())
		return
	}
	v := t.view(tableViewKey{t.session, t.row, tableFromCode, block.Index})
	t.build(c, e, v, label, "查看数据", func() { markdown.DefaultCodeBlock(c, block) })
}

// renderBlock is the Markdown block hook: it takes pipe tables, wherever they
// are nested, and leaves every other block to the default renderer.
func (t *transcriptTables) renderBlock(c *ui.Context, d *parser.Document, i int) bool {
	b := d.Block(i)
	if b.Kind != parser.Table {
		return false
	}
	src := d.Source()
	source := src[min(b.Start, len(src)):min(b.End, len(src))]
	e := t.entry(tableEntryKey{tableFromMarkdown, source}, func() *tableEntry { return tableFromDocument(d, i) })
	label := fmt.Sprintf("%s@%d", t.row, b.Start)
	v := t.view(tableViewKey{t.session, t.row, tableFromMarkdown, b.Start})
	t.build(c, e, v, label, "查看原文", func() { tableSourceText(c, source) })
	return true
}

// tableFromDocument reads a parsed pipe table: MyGo's GFM parser has already
// split cells (escaped pipes stay in the cell), padded short rows and dropped
// extra cells; each cell's inlines give its plain text and, when formatted,
// its styled runs.
func tableFromDocument(d *parser.Document, i int) *tableEntry {
	var header []string
	var headerRuns [][]tableRun
	var rows [][]string
	var rowRuns [][][]tableRun
	for r := i + 1; r < d.Block(i).Next; r = d.Block(r).Next {
		var texts []string
		var runs [][]tableRun
		for cell := r + 1; cell < d.Block(r).Next; cell = d.Block(cell).Next {
			text, styled := tableCellContent(d.Inlines(cell))
			texts, runs = append(texts, text), append(runs, styled)
		}
		if d.Block(r).Header && header == nil {
			header, headerRuns = texts, runs
			continue
		}
		rows, rowRuns = append(rows, texts), append(rowRuns, runs)
	}
	aligns := make([]product.TableAlign, len(d.Block(i).Align))
	for j, align := range d.Block(i).Align {
		switch align {
		case parser.AlignLeft:
			aligns[j] = product.TableAlignLeft
		case parser.AlignCenter:
			aligns[j] = product.TableAlignCenter
		case parser.AlignRight:
			aligns[j] = product.TableAlignRight
		}
	}
	e := &tableEntry{table: product.TableFromCells(header, aligns, rows)}
	// Keep styling only where the kept cell is exactly the styled text: a cell
	// cut at the character limit shows plain.
	keep := func(runs [][]tableRun, texts func(j int) string) [][]tableRun {
		var kept [][]tableRun
		for j := range e.table.Columns {
			if j < len(runs) && runs[j] != nil && tableRunsText(runs[j]) == texts(j) {
				if kept == nil {
					kept = make([][]tableRun, len(e.table.Columns))
				}
				kept[j] = runs[j]
			}
		}
		return kept
	}
	e.header = keep(headerRuns, func(j int) string { return e.table.Columns[j].Name })
	for k := range e.table.Rows {
		row := keep(rowRuns[k], func(j int) string { return e.table.Rows[k][j] })
		if row != nil {
			if e.cells == nil {
				e.cells = make([][][]tableRun, len(e.table.Rows))
			}
			e.cells[k] = row
		}
	}
	return e
}

func tableRunsText(runs []tableRun) string {
	var b strings.Builder
	for _, run := range runs {
		b.WriteString(run.text)
	}
	return b.String()
}

// tableCellContent flattens a cell's inlines to its text, and to styled runs
// when any piece is strong, emphasized, code, struck through or a link that
// opens as the Markdown view's own links do (http, https, mailto).
func tableCellContent(in []parser.Inline) (string, []tableRun) {
	var runs []tableRun
	add := func(text string, style tableRun) {
		if text == "" {
			return
		}
		if n := len(runs); n > 0 && runs[n-1].sameStyle(style) {
			runs[n-1].text += text
			return
		}
		style.text = text
		runs = append(runs, style)
	}
	var walk func(from, to int, style tableRun)
	walk = func(from, to int, style tableRun) {
		for k := from; k < to && k < len(in); k = max(in[k].Next, k+1) {
			x := in[k]
			child := style
			switch x.Kind {
			case parser.Text, parser.Math, parser.Mention, parser.Reference:
				// Mentions (@octocat) and references (#12) keep the text as written.
				add(x.Text, style)
			case parser.SoftBreak:
				add(" ", style)
			case parser.LineBreak:
				add("\n", style)
			case parser.Code:
				child.code = true
				add(x.Text, child)
			case parser.HTML:
				switch strings.ToLower(strings.ReplaceAll(x.Text, " ", "")) {
				case "<br>", "<br/>":
					add("\n", style)
				}
			case parser.FootnoteRef:
				add("["+x.Text+"]", style)
			case parser.Emphasis:
				child.emphasis = true
				walk(k+1, x.Next, child)
			case parser.Strong:
				child.strong = true
				walk(k+1, x.Next, child)
			case parser.Strikethrough:
				child.strike = true
				walk(k+1, x.Next, child)
			case parser.Link:
				if dest := strings.ToLower(x.Dest); strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
					child.link = x.Dest
				}
				walk(k+1, x.Next, child)
			case parser.Image:
				walk(k+1, x.Next, style)
			}
		}
	}
	walk(0, len(in), tableRun{})
	text := tableRunsText(runs)
	for _, run := range runs {
		if run.link != "" || run.strong || run.emphasis || run.code || run.strike {
			return text, runs
		}
	}
	return text, nil
}

func (e *tableEntry) headerRuns(column int) []tableRun {
	if column < len(e.header) {
		return e.header[column]
	}
	return nil
}

func (e *tableEntry) cellRuns(row, column int) []tableRun {
	if row < len(e.cells) && column < len(e.cells[row]) {
		return e.cells[row][column]
	}
	return nil
}

// rowOrder sorts once per (column, direction) and keeps the result.
func (e *tableEntry) rowOrder(v *tableView) []int {
	if e.order == nil || e.orderSort != v.sort || e.orderDesc != v.descending {
		e.order = product.TableOrder(e.table, v.sort, v.descending)
		e.orderSort, e.orderDesc = v.sort, v.descending
	}
	return e.order
}

func tableSpan(run tableRun, size float32, weight int) ui.Span {
	span := ui.Span{Text: run.text, Size: size, Weight: weight, Italic: run.emphasis}
	if run.strong {
		span.Weight = theme.FontWeightStrong
	}
	if run.code {
		span.Font = tableCodeFont
	}
	return span
}

// columnWidths measures every kept cell once per font size: a column is as
// wide as its widest cell up to tableMaxColumnWidth, past which cells wrap,
// so columns do not jump while sorting or loading more rows.
func (e *tableEntry) columnWidths(c *ui.Context, size float32) []float32 {
	if e.widths != nil && e.widthSize == size {
		return e.widths
	}
	measure := func(text string, runs []tableRun, weight int) float32 {
		if runs == nil {
			w, _ := c.MeasureText(0, ui.Span{Text: text, Size: size, Weight: weight})
			return w
		}
		spans := make([]ui.Span, len(runs))
		for i, run := range runs {
			spans[i] = tableSpan(run, size, weight)
		}
		w, _ := c.MeasureText(0, spans...)
		return w
	}
	widths := make([]float32, len(e.table.Columns))
	for k, column := range e.table.Columns {
		w := measure(column.Name, e.headerRuns(k), theme.FontWeightStrong) + tableSortIconRoom
		for ri, row := range e.table.Rows {
			if w >= tableMaxColumnWidth {
				break
			}
			w = max(w, measure(row[k], e.cellRuns(ri, k), theme.FontWeightRegular))
		}
		widths[k] = float32(math.Ceil(float64(min(max(w, tableMinColumnWidth), tableMaxColumnWidth)))) + 2*tableCellPadX + 1
	}
	e.widths, e.widthSize = widths, size
	return widths
}

func tableAlign(column product.TableColumn) ui.Align {
	switch column.EffectiveAlign() {
	case product.TableAlignRight:
		return ui.End
	case product.TableAlignCenter:
		return ui.Center
	}
	return ui.Start
}

// build draws one table block: title and caption, one page of the grid or
// the original text, what the limits cut, and the actions with the pager.
func (t *transcriptTables) build(c *ui.Context, e *tableEntry, v *tableView, label, rawLabel string, raw func()) {
	th := c.Theme()
	value := e.table
	pages := max(1, (len(value.Rows)+tablePageRows-1)/tablePageRows)
	v.page = min(max(v.page, 0), pages-1)
	first, last := v.page*tablePageRows, min((v.page+1)*tablePageRows, len(value.Rows))
	ui.Column(c).Label("Table block " + label).AlignSelf(ui.Stretch).FillWidth().MinWidth(0).Gap(theme.Space2).Children(func() {
		if value.Title != "" || value.Caption != "" {
			ui.Column(c).Label("Table heading " + label).Gap(2).Children(func() {
				if value.Title != "" {
					ui.Text(c, value.Title).FontSize(th.FontSize).FontWeight(theme.FontWeightStrong).TextColor(th.Text)
				}
				if value.Caption != "" {
					ui.Text(c, value.Caption).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(th.TextMuted)
				}
			})
		}
		if v.raw {
			raw()
		} else {
			buildTableGrid(c, e, v, first, last, label)
		}
		if value.Truncated() {
			ui.Row(c).Label("Table truncated " + label).Children(func() {
				ui.Text(c, tableTruncation(value, rawLabel)).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(th.TextMuted)
			})
		}
		// Actions sit at the table's left edge, under a narrow grid as under a
		// wide one.
		ui.Row(c).Label("Table actions " + label).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			toggle := rawLabel
			if v.raw {
				toggle = "查看表格"
			}
			kit.Button(c, toggle, kit.ButtonProps{Kind: kit.Ghost, Key: "table-toggle", OnClick: func() { v.raw = !v.raw }}).
				Label("Table data toggle " + label)
			tableCopyButton(c, v, "markdown", "复制 Markdown", "Copy table as Markdown "+label, func() string {
				return product.TableMarkdown(value, e.rowOrder(v))
			})
			tableCopyButton(c, v, "csv", "复制 CSV", "Copy table as CSV "+label, func() string {
				return product.TableCSV(value, e.rowOrder(v))
			})
			summary := fmt.Sprintf("%d 行 × %d 列", len(value.Rows), len(value.Columns))
			if pages > 1 {
				summary = fmt.Sprintf("第 %d–%d 行，共 %d 行", first+1, last, len(value.Rows))
			}
			ui.Row(c).Label("Table summary " + label).PaddingStart(theme.Space2).Shrink(0).Children(func() {
				ui.Text(c, summary).FontSize(workspaceFontCaption).TextColor(th.TextMuted).SingleLine()
			})
			if pages > 1 && !v.raw {
				kit.IconButton(c, icon.ChevronLeft, "上一页", kit.IconButtonProps{Key: "table-previous", Disabled: v.page == 0, OnClick: func() {
					v.page = max(v.page-1, 0)
				}}).Label("Previous table rows " + label)
				kit.IconButton(c, icon.ChevronRight, "下一页", kit.IconButtonProps{Key: "table-next", Disabled: v.page >= pages-1, OnClick: func() {
					v.page = min(v.page+1, pages-1)
				}}).Label("Next table rows " + label)
			}
		})
	})
}

// tableTruncation says what the display limits cut and where the rest is.
func tableTruncation(value product.Table, rawLabel string) string {
	var parts []string
	if value.TotalRows > len(value.Rows) {
		parts = append(parts, fmt.Sprintf("只显示前 %d 行（共 %d 行）", len(value.Rows), value.TotalRows))
	}
	if value.TotalColumns > len(value.Columns) {
		parts = append(parts, fmt.Sprintf("前 %d 列（共 %d 列）", len(value.Columns), value.TotalColumns))
	}
	if value.ClippedCells > 0 {
		parts = append(parts, fmt.Sprintf("%d 个单元格只显示前 %d 字", value.ClippedCells, product.TableMaxCellRunes))
	}
	return "已截断：" + strings.Join(parts, "，") + "；完整内容见「" + rawLabel + "」"
}

func tableCopyButton(c *ui.Context, v *tableView, kind, text, label string, content func() string) {
	name := icon.Copy
	if v.copied == kind {
		if left := tableCopiedFor - c.Now().Sub(v.copiedAt); left > 0 {
			text, name = "已复制", icon.Check
			c.After(left)
		} else {
			v.copied = ""
		}
	}
	kit.Button(c, text, kit.ButtonProps{Kind: kit.Ghost, Icon: name, Key: "table-copy-" + kind, OnClick: func() {
		c.WriteClipboard(content())
		c.Announce("已复制表格")
		v.copied, v.copiedAt = kind, c.Now()
	}}).Label(label)
}

// tableHeadKey and tableRowKey keep header cells and rows apart by index
// without formatting a string per row every frame.
type (
	tableHeadKey int
	tableRowKey  int
)

// buildTableGrid draws the header and one page of rows [first, last) in the
// current order; a grid wider than the column scrolls sideways on its own.
func buildTableGrid(c *ui.Context, e *tableEntry, v *tableView, first, last int, label string) {
	th := c.Theme()
	pl := theme.Of(c)
	value := e.table
	size := th.FontSize
	widths := e.columnWidths(c, size)
	order := e.rowOrder(v)
	subtle, hover, accent := theme.UI(pl.Subtle), theme.UI(pl.Hover), theme.UI(pl.Accent)
	ui.ScrollHorizontal(c.Key("table-scroll")).Label("Table scroll " + label).AlignSelf(ui.Stretch).Children(func() {
		ui.Column(c).Label("Table grid "+label).Role(ui.RoleTable).Shrink(0).Border(1, th.Border).Radius(theme.RadiusCtrl).Clip().Children(func() {
			ui.Row(c).Role(ui.RoleRow).AlignItems(ui.Stretch).Background(subtle).Children(func() {
				for k, column := range value.Columns {
					cell := ui.Row(c.Key(tableHeadKey(k))).Label(fmt.Sprintf("Table %s column %s", label, column.Name)).
						Role(ui.RoleColumnHeader).Width(widths[k]).Padding(tableCellPadY, tableCellPadX).Gap(theme.Space1).
						AlignItems(ui.Center).Justify(tableAlign(column)).Focusable().FocusRing(false).Cursor(ui.CursorPointer)
					if cell.Clicked() {
						switch {
						case v.sort != k:
							v.sort, v.descending = k, false
						case !v.descending:
							v.descending = true
						default:
							v.sort = -1
						}
						// A new order starts again at its first page.
						v.page, first, last = 0, 0, min(tablePageRows, len(value.Rows))
						order = e.rowOrder(v)
						c.Announce(tableSortState(column.Name, v.sort == k, v.descending))
					}
					sorted := v.sort == k
					cell.Description(tableSortState(column.Name, sorted, v.descending))
					if cell.Hovered() {
						cell.Background(hover)
					}
					focused := cell.FocusVisible()
					cell.DrawOver(func(p *ui.Painter, r ui.Rect) {
						if focused {
							kit.InlineFocus(p, r, theme.RadiusSmall, accent)
						}
					})
					cell.Children(func() {
						tableCellText(c, column.Name, e.headerRuns(k), column, size, th.Text, accent, hover).
							FontWeight(theme.FontWeightStrong).MinWidth(0).Shrink(1)
						if sorted {
							name := icon.ChevronUp
							if v.descending {
								name = icon.ChevronDown
							}
							kit.Icon(c, name, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
						}
					})
				}
			})
			for _, ri := range order[first:last] {
				ui.Row(c.Key(tableRowKey(ri))).Role(ui.RoleRow).AlignItems(ui.Stretch).
					BorderWidth(1, 0, 0, 0).BorderColor(th.Border).Children(func() {
					for k, column := range value.Columns {
						tableCellText(c, value.Rows[ri][k], e.cellRuns(ri, k), column, size, th.Text, accent, hover).
							Role(ui.RoleCell).Width(widths[k]).Padding(tableCellPadY, tableCellPadX)
					}
				})
			}
			if len(value.Rows) == 0 {
				ui.Row(c).BorderWidth(1, 0, 0, 0).BorderColor(th.Border).Padding(tableCellPadY, tableCellPadX).Children(func() {
					ui.Text(c, "没有数据行").FontSize(size).TextColor(th.TextMuted)
				})
			}
		})
	})
}

func tableSortState(name string, sorted, descending bool) string {
	switch {
	case !sorted:
		return "按「" + name + "」排序：点按切换升序、降序、原顺序"
	case descending:
		return "已按「" + name + "」降序排列"
	}
	return "已按「" + name + "」升序排列"
}

// tableCellText draws one cell's text, plain or as its Markdown runs; number
// columns use digits of one width so they line up.
func tableCellText(c *ui.Context, text string, runs []tableRun, column product.TableColumn, size float32, color, link, code ui.Color) ui.Element {
	var el ui.Element
	if runs == nil {
		el = ui.Text(c, text)
	} else {
		el = ui.RichText(c).Children(func() {
			for _, run := range runs {
				var piece ui.Element
				if run.link != "" {
					piece = ui.Link(c, run.text, run.link).TextColor(link)
				} else {
					piece = ui.Text(c, run.text)
				}
				if run.strong {
					piece.FontWeight(theme.FontWeightStrong)
				}
				if run.emphasis {
					piece.Italic()
				}
				if run.strike {
					piece.Strikethrough()
				}
				if run.code {
					piece.Font(tableCodeFont).Background(code)
				}
			}
		})
	}
	el.FontSize(size).LineHeight(theme.LineNormal).TextColor(color).TextAlign(tableAlign(column))
	if column.Type == product.TableTypeNumber {
		el.FontFeatures("tnum")
	}
	return el
}

// tableSourceText shows a pipe table's original Markdown, selectable.
func tableSourceText(c *ui.Context, source string) {
	th := c.Theme()
	ui.ScrollHorizontal(c.Key("table-source")).AlignSelf(ui.Stretch).Children(func() {
		ui.Column(c).Padding(theme.Space3).Radius(theme.RadiusCtrl).Background(theme.UI(theme.Of(c).Subtle)).Shrink(0).Children(func() {
			ui.Text(c, strings.TrimRight(source, "\n")).Font(tableCodeFont).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).
				TextColor(th.Text).NoWrap().Selectable()
		})
	})
}

// tableInvalid keeps the model's original text visible with one short reason.
func tableInvalid(c *ui.Context, block *markdown.CodeBlockView, label, reason string) {
	markdown.DefaultCodeBlock(c, block)
	ui.Row(c).Label("Table invalid " + label).Children(func() {
		ui.Text(c, "表格数据无效："+reason).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(c.Theme().TextMuted)
	})
}

func tablePlaceholder(c *ui.Context, label string) {
	th := c.Theme()
	ui.Column(c).Label("Table pending " + label).AlignSelf(ui.Stretch).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Text(c, "正在生成表格…").FontSize(workspaceFontBody).TextColor(th.TextMuted).SingleLine()
		ui.Box(c).FillWidth().Height(tablePendingHeight).Radius(theme.RadiusCtrl).Background(theme.UI(theme.Of(c).Subtle))
	})
}
